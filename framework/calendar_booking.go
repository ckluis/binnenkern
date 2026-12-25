package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CalendarBooking lets people outside choose a time with somebody here, on a
// page of the portal that needs no sign-in. A page shows free times and never
// what takes the others. Two people cannot get the same time, because the time
// is looked up again in the same transaction that takes it.
type CalendarBooking struct {
	Resource string
	// Person is whose page it is, and Word the last part of its address.
	Person, Word, Title string
	Text, Place, Zone   string
	// Length, Buffer, Notice and Ahead are the minutes of a meeting, the minutes
	// kept free around it, the hours before the first time somebody can choose,
	// and the days that can be chosen.
	Length, Buffer, Notice, Ahead, Active string
	// Hours are lines of the page with a weekday and times such as 09:00.
	Hours struct{ Resource, Day, From, To string }
	// Hourly is how many times all visitors together take in an hour, before
	// the page asks each browser for a little work.
	Hourly int `json:"Hourly,omitempty"`
}

const (
	bookingHourly   = 20
	bookingPerGuest = 3             // in a day, to one address
	bookingWaits    = 2 * time.Hour // for the guest to confirm
	mostBookable    = 180
	bookingDays     = 7 // on one page
)

var (
	bookingWord = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
	webAddress  = regexp.MustCompile(`(?i)://|www\.|\.[a-z]{2,}/`)
)

func (a *Engine) checkBookingPages() error {
	b := a.config.Calendar.Booking
	if b == nil {
		return nil
	}
	if a.config.Portal == nil || a.config.Calendar.Email == "" {
		return fmt.Errorf("booking pages need a Portal and the Email of the calendar")
	}
	if e := a.checkFields("booking pages", b.Resource, []wantedField{
		{b.Person, "integer", a.config.IdentityResource, false, false, ""}, {b.Word, "string", "", false, false, ""}, {b.Title, "string", "", false, false, ""}, {b.Text, "string", "", false, true, ""}, {b.Place, "string", "", false, true, ""}, {b.Zone, "string", "", false, true, ""},
		{b.Length, "integer", "", false, false, ""}, {b.Buffer, "integer", "", false, false, ""}, {b.Notice, "integer", "", false, false, ""}, {b.Ahead, "integer", "", false, false, ""}, {b.Active, "boolean", "", false, false, ""},
	}); e != nil {
		return e
	}
	h := b.Hours
	if !a.resource(b.Resource).field(b.Word).Unique {
		return fmt.Errorf("two booking pages cannot have one address, so %s has to be unique", b.Word)
	}
	if a.config.Lines[h.Resource].Parent != b.Resource {
		return fmt.Errorf("the hours of a booking page are its lines")
	}
	if e := a.checkFields("the hours of a booking page", h.Resource, []wantedField{{h.Day, "string", "", false, false, ""}, {h.From, "string", "", false, false, ""}, {h.To, "string", "", false, false, ""}}); e != nil {
		return e
	}
	if days := a.resource(h.Resource).field(h.Day).Enum; len(days) == 0 || slices.ContainsFunc(days, func(v string) bool { return !slices.Contains(dayNames, v) }) {
		return fmt.Errorf("%s needs the days of the week", h.Day)
	}
	return nil
}

// bookable is a booking page, ready to use.
type bookable struct {
	c                         *planner
	row                       Row
	person                    int
	title, text, place        string
	zone                      *time.Location
	long, buffer              time.Duration
	notice                    time.Duration
	ahead                     int
	hours                     openings
	word                      string
	resource, linesOfResource *Resource
}

// keepsBooking checks a page when it is saved.
func (a *Engine) keepsBooking(s *State, r Resource, before, x Row, create bool, action string) error {
	c := a.config.Calendar
	if c == nil || c.Booking == nil || s.draft != "" {
		return nil
	}
	b := c.Booking
	if r.Route == b.Hours.Resource {
		from, to := argString(x, r.field(b.Hours.From).Key), argString(x, r.field(b.Hours.To).Key)
		if !clockTime.MatchString(from) || !clockTime.MatchString(to) || from >= to {
			return fmt.Errorf("write hours as 09:00 to 12:30")
		}
		return nil
	}
	if r.Route != b.Resource {
		return nil
	}
	k := func(name string) string { return r.field(name).Key }
	if !bookingWord.MatchString(argString(x, k(b.Word))) {
		return fmt.Errorf("%s: use 3 to 40 small letters, digits and dashes", r.field(b.Word).Label)
	}
	if v := argString(x, k(b.Zone)); v != "" {
		if _, e := calendarZone(v); e != nil {
			return e
		}
	}
	for name, limit := range map[string][2]int{b.Length: {5, 480}, b.Buffer: {0, 240}, b.Notice: {0, 24 * 30}, b.Ahead: {1, mostBookable}} {
		if n := num(x[k(name)]); n < limit[0] || n > limit[1] {
			return fmt.Errorf("%s: choose %d to %d", r.field(name).Label, limit[0], limit[1])
		}
	}
	if a.actor.User > 0 && action == "" && a.policy == nil && a.actor.Role != "" && a.actor.Role != "admin" && num(x[k(b.Person)]) != a.actor.User {
		return refused{forbidden, "A booking page is for your own calendar"}
	}
	return nil
}

func (c *planner) bookable(s *State, word string) *bookable {
	b := c.Booking
	if b == nil || !bookingWord.MatchString(word) {
		return nil
	}
	r, h := c.full.resource(b.Resource), c.full.resource(b.Hours.Resource)
	k := func(name string) string { return r.field(name).Key }
	list := s.where(b.Resource, k(b.Word), word)
	if len(list) != 1 || list[0][k(b.Active)] != true {
		return nil
	}
	x := list[0]
	out := &bookable{c: c, row: x, word: word, person: num(x[k(b.Person)]), title: argString(x, k(b.Title)), text: argString(x, k(b.Text)), place: argString(x, k(b.Place)), zone: c.a.location(), resource: r, linesOfResource: h,
		long: time.Duration(num(x[k(b.Length)])) * time.Minute, buffer: time.Duration(num(x[k(b.Buffer)])) * time.Minute, notice: time.Duration(num(x[k(b.Notice)])) * time.Hour, ahead: num(x[k(b.Ahead)])}
	if zone, e := calendarZone(argString(x, k(b.Zone))); e == nil {
		out.zone = zone
	}
	if out.long < 5*time.Minute || !c.stillHere(out.person) {
		return nil
	}
	out.hours = openings{zone: out.zone, closed: c.hoursOf(s, out.person).closed}
	minutes := func(v string) int { hour, minute, _ := strings.Cut(v, ":"); return parseID(hour)*60 + parseID(minute) }
	for _, y := range c.full.lineRows(*s, b.Hours.Resource, num(x["id"])) {
		if day := slices.Index(dayNames, argString(y, h.field(b.Hours.Day).Key)); day >= 0 {
			out.hours.days[day] = append(out.hours.days[day], [2]int{minutes(argString(y, h.field(b.Hours.From).Key)), minutes(argString(y, h.field(b.Hours.To).Key))})
		}
	}
	return out
}

// stillHere tells whether somebody can still come in. Without sign-ins of its
// own, an application cannot know.
func (c *planner) stillHere(user int) bool {
	a := c.a.main()
	if a.state.find(a.config.IdentityResource, user) == nil {
		return false
	}
	return a.open() || a.opt.Federation != nil || a.opt.Password != "" && user == a.actor.User || slices.ContainsFunc(a.signins(), func(x Identity) bool { return x.User == user && (x.Expires == nil || a.now().Before(*x.Expires)) })
}

// slots lists the times that can still be chosen between two days.
func (b *bookable) slots(s *State, from, to time.Time) ([]span, error) {
	now := b.c.a.now()
	soonest := now.Add(b.notice)
	limit := dayOf(now.In(b.zone)).AddDate(0, 0, b.ahead+1)
	latest := wallTime(b.zone, limit.Year(), limit.Month(), limit.Day(), 0, 0, 0)
	if from.Before(soonest) {
		from = soonest
	}
	if to.After(latest) {
		to = latest
	}
	if !to.After(from) {
		return nil, nil
	}
	taken, e := b.c.busy(s, []int{b.person}, from.Add(-b.buffer), to.Add(b.long+b.buffer), 0)
	if e != nil {
		return nil, e
	}
	step := 30 * time.Minute
	if b.long < step {
		step = 15 * time.Minute
	}
	var out []span
	for day := from.In(b.zone); !dayOf(day).After(dayOf(to.In(b.zone))); day = b.hours.next(day) {
		list := b.hours.on(day)
		slices.SortFunc(list, func(x, y [2]time.Time) int { return x[0].Compare(y[0]) })
		for _, x := range list {
			for t := x[0]; !t.Add(b.long).After(x[1]); t = t.Add(step) {
				if t.Before(from) || !t.Before(to) || clash(taken[b.person], t.Add(-b.buffer), t.Add(b.long+b.buffer)) || len(out) > 0 && !t.After(out[len(out)-1].from) {
					continue
				}
				out = append(out, span{t.UTC(), t.Add(b.long).UTC()})
			}
		}
	}
	return out, nil
}

// bookingPath is the address of a page, or nothing when it is closed.
func (v *view) bookingPath(word string) string {
	c := v.a.planner()
	if c == nil || c.Booking == nil || c.bookable(&v.a.main().state, word) == nil {
		return ""
	}
	base := "/" + portalWord
	if company := v.a.main().opt.Company; company != "" {
		base = "/" + company + base
	}
	return base + "/meet/" + word
}

// bookingAsked is a time that somebody chose and still has to confirm from the
// address they typed. Until then nothing is in the calendar, so nobody can fill
// it with addresses that are not theirs.
type bookingAsked struct {
	Word, Zone, Name, Address, Note string
	At                              time.Time
}

const askedKind, bookedKind = "meet", "met"

// asksGuest emails the link that takes the time.
func (a *Engine) asksGuest(ctx context.Context, x bookingAsked, title, person, base string, p *phrases) error {
	key, _ := newToken()
	body, e := json.Marshal(x)
	if e != nil {
		return e
	}
	b, hash := a.lobby.door, tokenHash("meet:"+key)
	if e = b.store.change(ctx, func(t accountTx) error {
		return t.pend(pending{Hash: hash, Kind: askedKind, Address: "meet", Expires: b.time().Add(bookingWaits), Body: string(body)})
	}); e != nil {
		return e
	}
	zone, e := calendarZone(x.Zone)
	if e != nil {
		zone = time.UTC
	}
	// The name and the note stay out: anybody can type this address.
	link := strings.TrimSuffix(a.lobby.opt.Address, "/") + base + "/meet/" + x.Word + "/confirm?key=" + key
	text := p.say("Somebody chose this time with this email address:") + "\r\n\r\n" + p.with("{1}, with {2}", title, person) + "\r\n" + p.when(x.At.In(zone), "Monday 2 January 2006, 15:04") + " (" + strings.ReplaceAll(zone.String(), "_", " ") + ")\r\n\r\n" + p.say("If that was you, confirm it here:") + "\r\n\r\n" + link +
		"\r\n\r\n" + p.say("The link works for two hours. The time is yours once you confirm it. If it was not you, ignore this email and nothing happens.") + "\r\n"
	if e = a.lobby.mailShort(ctx, x.Address, p.with("Confirm your time: {1}", title), text); e != nil {
		log.Print("portal: ", e)
		b.store.change(context.WithoutCancel(ctx), func(t accountTx) error { return t.settle(hash) })
		return refuse("The email to confirm this could not be sent. Try again in a few minutes.")
	}
	return nil
}

// confirms takes the time of a link, once. Following it again shows the same.
func (a *Engine) confirms(r *http.Request, key string) (x *bookingAsked, booked bool, e error) {
	b, hash := a.lobby.door, tokenHash("meet:"+key)
	turn := func(from, to string) (changed bool, e error) {
		e = b.store.change(r.Context(), func(t accountTx) error {
			changed = false
			p, e := t.pending(hash, b.time())
			if e != nil || p == nil || p.Kind != askedKind && p.Kind != bookedKind {
				return e
			}
			x = &bookingAsked{}
			if e = json.Unmarshal([]byte(p.Body), x); e != nil {
				return e
			}
			if booked = p.Kind == bookedKind; p.Kind != from {
				return nil
			}
			if e = t.settle(hash); e != nil {
				return e
			}
			p.Kind, changed = to, true
			return t.pend(*p)
		})
		return changed, e
	}
	if r.Method != "POST" {
		_, e = turn("", "")
		return x, booked, e
	}
	mine, e := turn(askedKind, bookedKind)
	if e != nil || !mine {
		return x, booked, e
	}
	if e = a.takeTime(r, x.Word, x.At, x.Name, x.Address, x.Note, key); e != nil {
		if _, e := turn(bookedKind, askedKind); e != nil {
			log.Print("portal: ", e)
		}
		return x, false, e
	}
	return x, true, nil
}

// portalMeetHTTP shows the free times of somebody and takes one.
func (a *Engine) portalMeetHTTP(w http.ResponseWriter, r *http.Request, c *Portal, word, base string, alone bool) {
	word, step, _ := strings.Cut(word, "/")
	if step != "" && step != "sent" && step != "confirm" {
		word = ""
	}
	if a.announced.Load().Calendar == nil || a.announced.Load().Calendar.Booking == nil || !bookingWord.MatchString(word) {
		a.portalMissing(w, r, c, nil)
		return
	}
	door := a.lobby.door
	var form url.Values
	if r.Method == "POST" {
		var ok bool
		if form, ok = formOf(w, r); !ok {
			return
		}
	}
	query := r.URL.Query()
	page := func(code int, wrong string, more ...Row) {
		release, e := a.acquire(!alone)
		if e != nil {
			a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
			return
		}
		var data Row
		func() {
			// A read that another process overtook leaves here with a panic.
			defer release()
			if b := a.planner().bookable(&a.state, word); b != nil {
				data, e = b.page(query, form, base, textsOf(w))
			}
		}()
		if data == nil || e != nil {
			a.portalMissing(w, r, c, nil)
			return
		}
		data["App"], data["Style"], data["Base"], data["Lang"], data["Dir"], data["Wrong"] = c.Title, c.Style, base, textsOf(w).code(), textsOf(w).side(), wrong
		data["Nonce"], data["Work"], data["Busy"] = fmt.Sprintf("%d-%s", door.time().Unix(), newNonce()), 0, false
		data["Closed"], data["Key"] = !a.lobby.mailsLinks(), ""
		for _, x := range more {
			maps.Copy(data, x)
		}
		if step == "sent" {
			data["Done"] = "Almost done. We sent you an email with a link. Open it within two hours, and this time is yours."
		}
		showPortal(w, code, "meet", data)
	}
	if step == "confirm" {
		key := cmp.Or(form.Get("key"), query.Get("key"))
		x, booked, e := a.confirms(r, key)
		if x == nil || x.Word != word {
			if e != nil {
				log.Print("portal: ", e)
			}
			a.portalStop(w, http.StatusNotFound, "This link no longer works", "It was not used in time. Choose a time again.")
			return
		}
		query = url.Values{"at": {x.At.UTC().Format(momentText)}, "zone": {x.Zone}}
		switch {
		case e != nil:
			page(wrongCode(w, e), toldOutside(e))
		case booked:
			page(200, "", Row{"Done": "Thank you, this time is yours. We sent you an invitation by email. Answer it with No if you cannot come after all."})
		default:
			page(200, "", Row{"Key": key})
		}
		return
	}
	hourly := cmp.Or(a.announced.Load().Calendar.Booking.Hourly, bookingHourly)
	if r.Method != "POST" || step != "" {
		// The browser starts early, so that nobody waits for it later.
		work, e := door.formAsks(r.Context(), "form:meet:"+word, caller(r).address, hourly, nil)
		if e != nil {
			var w waiting
			if !errors.As(e, &w) {
				log.Print("portal: ", e)
			}
		}
		page(200, "", Row{"Work": work})
		return
	}
	stop := func(e error) { page(wrongCode(w, e), toldOutside(e)) }
	at, ok := momentOf(form.Get("at"))
	name, address := cleanLine(form.Get("name")), strings.TrimSpace(form.Get("address"))
	list, e := addresses(address)
	switch {
	case !a.lobby.mailsLinks():
		stop(refuse("This page cannot send emails yet, so it takes no times."))
		return
	case !ok:
		stop(refuse("Choose a time first."))
		return
	case name == "" || len([]rune(name)) > 80 || webAddress.MatchString(name):
		// The name goes into an email to an address that anybody can type here.
		stop(refuse("Write your name, up to 80 letters and without a web address."))
		return
	case e != nil || len(list) != 1:
		stop(refuse("Write one email address, such as name@example.com."))
		return
	}
	address = strings.ToLower(list[0].Address)
	note := cut(cleanText(form.Get("note")), 2000)
	work, e := door.onceOnly(r, "meet:"+word, form, hourly, func() error {
		// A time that is gone does not count as one of the few a guest can take.
		release, e := a.acquire(!alone)
		if e != nil {
			return e
		}
		title, person := "", ""
		func() {
			defer release()
			var b *bookable
			if b, e = a.planner().stillFree(&a.state, word, at); e == nil {
				title, person = b.title, a.named(b.person)
			}
		}()
		if e != nil {
			return e
		}
		if e = door.allow(r.Context(), "meet-guest:"+address, "", 24*time.Hour, bookingPerGuest, 0); e != nil {
			return e
		}
		return a.asksGuest(r.Context(), bookingAsked{word, form.Get("zone"), name, address, note, at}, title, person, base, textsOf(w))
	})
	if e != nil {
		stop(e)
		return
	}
	if work > 0 {
		// Nothing is lost: the browser finds the number and sends it again.
		page(http.StatusUnprocessableEntity, "", Row{"Work": work, "Busy": true, "Nonce": form.Get("form")})
		return
	}
	q := url.Values{"at": {at.UTC().Format(momentText)}, "zone": {form.Get("zone")}}
	http.Redirect(w, r, base+"/meet/"+word+"/sent?"+q.Encode(), http.StatusSeeOther)
}

// stillFree finds a page whose time can still be chosen.
func (c *planner) stillFree(s *State, word string, at time.Time) (*bookable, error) {
	if c == nil {
		return nil, missing
	}
	b := c.bookable(s, word)
	if b == nil {
		return nil, refuse("This page is closed.")
	}
	free, e := b.slots(s, at, at.Add(time.Minute))
	if e == nil && (len(free) == 0 || !free[0].from.Equal(at)) {
		e = refuse("Somebody else has just taken this time. Choose another one.")
	}
	return b, e
}

// takeTime plans the meeting, if the time is still free.
func (a *Engine) takeTime(r *http.Request, word string, at time.Time, name, address, note, nonce string) error {
	done, e := a.commandDecision(r.Context())
	if e != nil {
		return e
	}
	defer done()
	c := a.planner()
	a.principal, a.origin = portalForm, "meet "+word
	who := a.actor
	a.actor = Identity{Role: "admin", Login: portalForm}
	defer func() { a.actor = who }()
	s := a.state.clone()
	b, e := c.stillFree(&s, word, at)
	if e != nil {
		return e
	}
	f, p := c.Meetings, c.People
	with := " with "
	if strings.Contains(strings.ToLower(b.title), with) {
		// Such as Call with Ada.
		with = " and "
	}
	in := Row{f.Title: cut(b.title+with+name, cmp.Or(c.meetings.field(f.Title).Limit, 200)), f.Start: at.UTC().Format(momentText), f.End: at.Add(b.long).UTC().Format(momentText), f.Zone: b.zone.String(), f.Organizer: float64(b.person)}
	if b.place != "" {
		in[f.Place] = b.place
	}
	x, e := c.save(&s, 0, nil, in, []Row{{p.Address: address, p.Name: name}})
	if e != nil {
		return e
	}
	id := num(x["id"])
	// Whoever chose the time comes.
	m := c.load(&s, id)
	if e = c.says(&s, m, m.people[0], answerYes, ""); e != nil {
		return e
	}
	if box := a.mailing(); note != "" && box != nil && box.from != "" {
		// What a visitor writes is for the person here, and never goes into an
		// email to the address that was typed.
		in := Row{box.Emails.About: joinRecord(c.meetings.Route, id), box.Emails.At: a.now().Format(time.RFC3339Nano), box.Emails.From: (&recipient{name: name, address: address}).String(), box.Emails.Key: portalWord + ":meet:" + tokenHash(nonce)[:32], box.Emails.Status: mailReceived, box.Emails.Tries: 0.0,
			box.Emails.To: cut(cmp.Or(a.sender(), a.lobbyName(), "-"), 200), box.Emails.Subject: cut(b.title, 200), box.Emails.Author: float64(b.person)}
		if _, e = box.full.applyDocument(&s, *box.r, 0, withBody(in, box, note), true, keptAction); e != nil {
			return e
		}
	}
	return a.commit(s)
}

// onceOnly guards a form that everybody can send: against programs, against
// many at once, and against the same page sent twice. It returns how much work
// the browser still has to do before the form counts, or nothing.
func (b *book) onceOnly(r *http.Request, name string, form url.Values, free int, take func() error) (int, error) {
	if e := b.fair(form); e != nil {
		return 0, e
	}
	// The limits come before the lock of the records, so a flood does not keep
	// the people who work here waiting.
	from := caller(r).address
	done := workDone(form.Get("form"), form.Get("work"))
	work, e := b.formAsks(r.Context(), "form:"+name, from, free, &done)
	if e != nil {
		return 0, e
	}
	if done < work {
		return work, nil
	}
	// A page works once. Sending it again leads to the same thanks.
	again := false
	hash := tokenHash("form:" + name + ":" + form.Get("form"))
	if e = b.store.change(r.Context(), func(t accountTx) error {
		p, e := t.pending(hash, b.time())
		if e != nil {
			return e
		}
		if again = p != nil; again {
			return nil
		}
		return t.pend(pending{Hash: hash, Kind: "form", Address: "form " + from, Expires: b.time().Add(formOld + time.Hour)})
	}); e != nil || again {
		return 0, e
	}
	if e = take(); e != nil {
		if e := b.store.change(r.Context(), func(t accountTx) error { return t.settle(hash) }); e != nil {
			log.Print("portal: ", e)
		}
	}
	return 0, e
}

// fair tells whether a person can have sent a form.
func (b *book) fair(form url.Values) error {
	if form.Get(trap) != "" {
		return refuse("Leave the last box empty. It only catches programs.")
	}
	stamp, nonce, _ := strings.Cut(form.Get("form"), "-")
	at, e := strconv.ParseInt(stamp, 10, 64)
	age := b.time().Sub(time.Unix(at, 0))
	switch {
	case e != nil || len(nonce) != 24 || age < -time.Minute || age > formOld:
		return refuse("This page was open for a long time. Look at what you wrote and send it again.")
	case age < formQuick:
		return refuse("That was very quick. Look at what you wrote and send it again.")
	}
	return nil
}

type bookingDay struct {
	Name, Label, Date string
	Times             []bookingTime
}
type bookingTime struct{ Text, At, Href string }

// page lists the free times of a week in the zone of the visitor.
func (b *bookable) page(q, form url.Values, base string, p *phrases) (Row, error) {
	zone := b.zone
	get := func(name string) string { return cmp.Or(form.Get(name), q.Get(name)) }
	if z, e := calendarZone(get("zone")); e == nil {
		zone = z
	}
	now := b.c.a.now()
	first := dayOf(now.Add(b.notice).In(zone))
	from := first
	chosen, isChosen := momentOf(get("at"))
	if t, e := time.Parse(time.DateOnly, q.Get("from")); e == nil {
		from = t
	} else if isChosen {
		from = dayOf(chosen.In(zone))
	}
	end := first.AddDate(0, 0, b.ahead)
	if from.Before(first) || from.After(end) {
		from = first
	}
	midnight := func(day time.Time) time.Time { return wallTime(zone, day.Year(), day.Month(), day.Day(), 0, 0, 0) }
	link := func(pairs ...string) string {
		out := url.Values{"zone": {zone.String()}}
		for i := 0; i+1 < len(pairs); i += 2 {
			out.Set(pairs[i], pairs[i+1])
		}
		return base + "/meet/" + b.word + "?" + out.Encode()
	}
	s := &b.c.a.main().state
	next, e := b.slots(s, midnight(from), midnight(from.AddDate(0, 0, bookingDays)))
	if e != nil {
		return nil, e
	}
	if len(next) == 0 && q.Get("from") == "" {
		// Go to the first week with a free time.
		if later, e := b.slots(s, midnight(from), midnight(end.AddDate(0, 0, 1))); e == nil && len(later) > 0 {
			from = dayOf(later[0].from.In(zone))
			next, _ = b.slots(s, midnight(from), midnight(from.AddDate(0, 0, bookingDays)))
		}
	}
	days := []bookingDay{}
	for i := range bookingDays {
		day := from.AddDate(0, 0, i)
		x := bookingDay{Name: p.when(day, "Mon"), Label: p.when(day, "2 January"), Date: day.Format(time.DateOnly)}
		for _, t := range next {
			if dayOf(t.from.In(zone)).Equal(day) {
				at := t.from.Format(momentText)
				x.Times = append(x.Times, bookingTime{t.from.In(zone).Format("15:04"), at, link("at", at) + "#who"})
			}
		}
		days = append(days, x)
	}
	out := Row{"Title": b.title, "Text": b.text, "Person": b.c.a.named(b.person), "Long": spanText(p, b.long), "Place": b.place, "Days": days, "Any": len(next) > 0, "Zone": zone.String(), "ZoneText": strings.ReplaceAll(zone.String(), "_", " "), "Zones": commonZones(zone.String(), b.zone.String()),
		"Before": "", "After": "", "Action": base + "/meet/" + b.word, "At": "", "Name": form.Get("name"), "Address": form.Get("address"), "Note": form.Get("note"), "When": "", "Notes": b.c.a.config.Mail.Incoming != nil, "Done": ""}
	if from.After(first) {
		back := from.AddDate(0, 0, -bookingDays)
		if back.Before(first) {
			back = first
		}
		out["Before"] = link("from", back.Format(time.DateOnly))
	}
	if after := from.AddDate(0, 0, bookingDays); !after.After(end) {
		out["After"] = link("from", after.Format(time.DateOnly))
	}
	if isChosen {
		t := chosen.In(zone)
		out["At"], out["When"] = chosen.UTC().Format(momentText), p.with("{1} to {2}", p.when(t, "Monday 2 January 2006, 15:04"), t.Add(b.long).Format("15:04"))
	}
	return out, nil
}

// usualZones are enough to choose from. The browser adds its own.
var usualZones = []string{"Pacific/Honolulu", "America/Anchorage", "America/Los_Angeles", "America/Denver", "America/Chicago", "America/New_York", "America/Halifax", "America/Sao_Paulo", "UTC", "Europe/London", "Europe/Berlin", "Europe/Athens", "Europe/Istanbul", "Africa/Johannesburg", "Africa/Lagos", "Africa/Nairobi", "Asia/Dubai", "Asia/Karachi", "Asia/Kolkata", "Asia/Dhaka", "Asia/Bangkok", "Asia/Singapore", "Asia/Shanghai", "Asia/Tokyo", "Australia/Sydney", "Pacific/Auckland"}

type zoneChoice struct {
	Name, Text string
	On         bool
}

func commonZones(on string, more ...string) []zoneChoice {
	names := slices.Clone(usualZones)
	for _, name := range append([]string{on}, more...) {
		if !slices.Contains(names, name) {
			names = append([]string{name}, names...)
		}
	}
	out := make([]zoneChoice, len(names))
	for i, name := range names {
		out[i] = zoneChoice{name, strings.ReplaceAll(name, "_", " "), name == on}
	}
	return out
}
