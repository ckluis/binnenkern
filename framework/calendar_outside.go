package binnenkern

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CalendarOutside shows a person calendars from elsewhere next to their
// meetings: a private one, or that of another company. A calendar is read from
// its address every half hour and never written to. Only its person sees what is
// in it. For everybody else, and on booking pages, the time is taken.
type CalendarOutside struct {
	Resource, Person, Name string
	// Address is kept encrypted, because it is often the only key to a calendar.
	Address string
	// At is when it was first read or last changed, and Problem why it could not
	// be read.
	At, Problem string
	Events      CalendarEvents
}

// CalendarEvents names the fields of one event or series from elsewhere. Skip
// lists the days on which a series does not take place.
type CalendarEvents struct {
	Resource, Calendar, Key, Title, Place, Start, End, Zone string
	Whole, Free, Repeat, Last, Skip                         string
}

const (
	outsideEvery   = 30 * time.Minute
	outsideAgain   = time.Hour           // after a problem
	outsideBack    = 30 * 24 * time.Hour // how long an event stays after it was
	outsideAhead   = 400 * 24 * time.Hour
	outsideShort   = 15 * time.Minute // an event without a length
	mostOutside    = 5                // calendars of one person
	mostOutsideNow = 1000             // events of one calendar
	mostSkipped    = 150
	mostOutsideRaw = 8 << 20
	mostHops       = 3
)

var errOutsideAddress = refuse("Write the whole address of the calendar, such as https://calendar.example.com/private/basic.ics.")

// resources lists what is kept, the events first.
func (o *CalendarOutside) resources() []string {
	if o == nil {
		return nil
	}
	return []string{o.Events.Resource, o.Resource}
}

func (a *Engine) checkOutsideCalendars() error {
	o := a.config.Calendar.Outside
	if o == nil {
		return nil
	}
	v := o.Events
	if e := a.checkKept("calendars from elsewhere", o.Resource, []wantedField{
		{o.Person, "integer", a.config.IdentityResource, false, false, ""}, {o.Name, "string", "", false, false, ""}, {o.Address, "string", "", false, false, ""}, {o.At, "string", "", false, true, ""}, {o.Problem, "string", "", false, true, ""},
	}); e != nil {
		return e
	}
	return a.checkKept("events from elsewhere", v.Resource, []wantedField{
		{v.Calendar, "integer", o.Resource, false, false, ""}, {v.Key, "string", "", false, false, ""}, {v.Title, "string", "", false, false, ""}, {v.Place, "string", "", false, true, ""}, {v.Start, "string", "", false, false, ""}, {v.End, "string", "", false, false, ""}, {v.Zone, "string", "", false, true, ""},
		{v.Whole, "boolean", "", false, false, ""}, {v.Free, "boolean", "", false, false, ""}, {v.Repeat, "string", "", false, true, ""}, {v.Last, "string", "", false, true, ""}, {v.Skip, "string", "", false, true, ""},
	})
}

// otherCalendars reads and writes calendars from elsewhere. Its keys are those of
// the fields.
type otherCalendars struct {
	*CalendarOutside
	c                                                                                *planner
	calendars, events                                                                *Resource
	person, name, address, at, problem                                               string
	of, key, title, place, start, end, zone, whole, free, repeat, last, skip, prefix string
}

func (c *planner) otherCalendars() *otherCalendars {
	if c == nil || c.Outside == nil {
		return nil
	}
	o, v := c.Outside, c.Outside.Events
	r, x := c.full.resource(o.Resource), c.full.resource(v.Resource)
	k := func(r *Resource, name string) string { return r.field(name).Key }
	return &otherCalendars{CalendarOutside: o, c: c, calendars: r, events: x, person: k(r, o.Person), name: k(r, o.Name), address: k(r, o.Address), at: k(r, o.At), problem: k(r, o.Problem),
		of: k(x, v.Calendar), key: k(x, v.Key), title: k(x, v.Title), place: k(x, v.Place), start: k(x, v.Start), end: k(x, v.End), zone: k(x, v.Zone), whole: k(x, v.Whole), free: k(x, v.Free), repeat: k(x, v.Repeat), last: k(x, v.Last), skip: k(x, v.Skip)}
}

// outsiders lists what takes place in the calendars from elsewhere of some
// people. An event looks like a private meeting of its person, with a number
// below zero because it is no record that can be opened.
func (c *planner) outsiders(s *State, from, to time.Time, users []int) []occurrence {
	o := c.otherCalendars()
	if o == nil {
		return nil
	}
	owner, names, ids := map[int]int{}, map[int]string{}, []int{}
	for _, user := range users {
		for _, x := range s.where(o.Resource, o.person, float64(user)) {
			id := num(x["id"])
			owner[id], names[id], ids = user, argString(x, o.name), append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	start, end := from.Format(momentText), to.Format(momentText)
	fits := func(x Row) bool {
		if owner[num(x[o.of])] == 0 || argString(x, o.start) > end {
			return false
		}
		if x[o.repeat] != nil {
			return x[o.last] == nil || argString(x, o.last) >= start
		}
		return argString(x, o.end) >= start
	}
	var rows []Row
	if h := s.far(o.events.Route); h != nil {
		v := o.Events
		col := func(name string) string { return "t." + q(name) }
		text := func(name string) string { return col(name) + ` COLLATE "C"` }
		rows = s.corrected(o.events.Route, h.read(col(v.Calendar)+"=ANY(string_to_array($3,',')::bigint[]) AND "+text(v.Start)+"<=$2 AND ("+col(v.Repeat)+" IS NULL AND "+text(v.End)+">=$1 OR "+col(v.Repeat)+" IS NOT NULL AND ("+col(v.Last)+" IS NULL OR "+text(v.Last)+">=$1))", start, end, joined(ids)), fits)
	} else {
		for _, id := range ids {
			for _, x := range s.where(o.events.Route, o.of, float64(id)) {
				if fits(x) {
					rows = append(rows, x)
				}
			}
		}
	}
	var out []occurrence
	for _, x := range rows {
		calendar := num(x[o.of])
		y := Row{"id": float64(-num(x["id"])), c.title: x[o.title], c.start: x[o.start], c.end: x[o.end], c.whole: x[o.whole], c.free: x[o.free], c.organizer: float64(owner[calendar]), c.private: true, "outside": names[calendar]}
		for to, from := range map[string]string{c.place: o.place, c.zone: o.zone, c.repeat: o.repeat, c.last: o.last} {
			if x[from] != nil {
				y[to] = x[from]
			}
		}
		m := c.meeting(y, nil, nil)
		if text := argString(x, o.skip); text != "" {
			m.moved = map[string]Row{}
			for day := range strings.SplitSeq(text, ",") {
				m.moved[day] = Row{c.cskipped: true}
			}
		}
		out = append(out, m.during(from, to, mostOutsideNow)...)
	}
	return out
}

// byTime puts occurrences next to those of the meetings.
func byTime(list []occurrence) {
	slices.SortStableFunc(list, func(x, y occurrence) int {
		return cmp.Or(x.start.Compare(y.start), y.end.Compare(x.end), x.id-y.id)
	})
}

// outsideCalendars lists the calendars of the caller.
func (a *Engine) outsideCalendars() (Row, error) {
	c := a.planner()
	o := c.otherCalendars()
	out := Row{"can": false, "list": []Row{}, "full": false}
	if o == nil || a.actor.User <= 0 || !c.joinsIn(false) {
		return out, nil
	}
	list := []Row{}
	s := &a.main().state
	for _, x := range s.where(o.Resource, o.person, float64(a.actor.User)) {
		list = append(list, Row{"id": num(x["id"]), "name": argString(x, o.name), "reading": x[o.at] == nil && x[o.problem] == nil, "problem": a.say(argString(x, o.problem))})
	}
	out["can"], out["list"], out["full"] = true, list, len(list) >= mostOutside
	return out, nil
}

// outsideDo adds or removes a calendar of the caller. A worker reads it, so
// that nobody waits here for another server.
func (a *Engine) outsideDo(in Row) (Row, error) {
	c := a.planner()
	o := c.otherCalendars()
	if o == nil || a.actor.User <= 0 || !c.joinsIn(false) {
		return nil, forbidden
	}
	s := a.main().state.clone()
	mine := s.where(o.Resource, o.person, float64(a.actor.User))
	switch argString(in, "do") {
	case "add":
		if len(mine) >= mostOutside {
			return nil, refuse("You can show up to 5 calendars from elsewhere. Remove one first.")
		}
		u, e := a.calendarAddress(argString(in, "address"))
		if e != nil {
			return nil, e
		}
		for _, x := range mine {
			if was, e := a.openCalendar(o, x); e == nil && was == u.String() {
				return nil, refuse("You show this calendar already.")
			}
		}
		sealed, e := a.seal(a.outsideContext(a.actor.User), u.String())
		if e != nil {
			return nil, e
		}
		name := cut(cmp.Or(cleanLine(argString(in, "name")), u.Hostname()), cmp.Or(o.calendars.field(o.Name).Limit, 80))
		if _, e = c.full.applyOperation(&s, *o.calendars, 0, Row{o.Person: float64(a.actor.User), o.Name: name, o.Address: sealed}, true, keptAction); e != nil {
			return nil, e
		}
	case "remove":
		id := num(in["id"])
		if !slices.ContainsFunc(mine, func(x Row) bool { return num(x["id"]) == id }) {
			return nil, missing
		}
		for _, x := range slices.Clone(s.where(o.events.Route, o.of, float64(id))) {
			s.drop(o.events.Route, num(x["id"]))
		}
		s.drop(o.Resource, id)
	default:
		return nil, badRequest("choose add or remove")
	}
	if e := a.main().commit(s); e != nil {
		return nil, e
	}
	a.main().outsideRead.wake()
	return a.outsideCalendars()
}

// drop removes a record whose number is never given again.
func (s *State) drop(route string, id int) {
	if s.Sequences == nil {
		s.Sequences = map[string]int{}
	}
	s.Sequences[route] = max(s.Sequences[route], id)
	s.remove(route, id)
}

func (a *Engine) outsideContext(user int) []byte {
	return encode([]string{a.config.Name, a.opt.Tenant, a.opt.Company, "calendar", strconv.Itoa(user)})
}
func (a *Engine) openCalendar(o *otherCalendars, x Row) (string, error) {
	var out string
	if a.unseal(a.outsideContext(num(x[o.person])), argString(x, o.address), &out) != nil {
		return "", refuse("The address cannot be read any more. Remove this calendar and add it again.")
	}
	return out, nil
}

// calendarAddress reads an address that somebody typed. It never leads inside
// the network of the server.
func (a *Engine) calendarAddress(text string) (*url.URL, error) {
	text = strings.TrimSpace(text)
	if len(text) > 9 && strings.EqualFold(text[:9], "webcal://") {
		text = "https://" + text[9:]
	}
	u, e := a.serviceAddress(text)
	if e == errInside {
		return nil, refuse("This address is inside the network of the server. Use one that is open to the internet.")
	}
	if e != nil {
		return nil, errOutsideAddress
	}
	return u, nil
}

// The worker.

// outsideReader remembers when each calendar is read next, and what its server
// called the last version of it.
type outsideReader struct {
	mu   sync.Mutex
	next map[int]time.Time
	tags map[int]string
	kick chan struct{}
	stop context.CancelFunc
	done chan struct{}
}

func (r *outsideReader) wake() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (a *Engine) startOutsideCalendars() {
	if a.config.Calendar == nil || a.config.Calendar.Outside == nil || a.opt.ReadAPI {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &a.outsideRead
	r.next, r.tags, r.kick, r.stop, r.done = map[int]time.Time{}, map[int]string{}, make(chan struct{}, 1), cancel, make(chan struct{})
	go func() {
		defer close(r.done)
		wait := time.NewTimer(3 * time.Second)
		defer wait.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-wait.C:
			case <-r.kick:
			}
			steady(func() error { return a.readOutsideCalendars(ctx) })
			wait.Reset(time.Minute)
		}
	}()
}
func (r *outsideReader) close() {
	if r.stop != nil {
		r.stop()
		<-r.done
		r.stop = nil
	}
}

// readOutsideCalendars reads every calendar that is due, a few at a time. It
// holds no lock while it waits for another server.
func (a *Engine) readOutsideCalendars(ctx context.Context) error {
	r := &a.outsideRead
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next == nil {
		r.next, r.tags = map[int]time.Time{}, map[int]string{}
	}
	release, e := a.acquire(true)
	if e != nil {
		return e
	}
	type job struct {
		id, user     int
		address, tag string
		wrong        error
	}
	var due []job
	now, here := a.now(), map[int]bool{}
	func() {
		defer release()
		c := a.planner()
		o := c.otherCalendars()
		if o == nil {
			return
		}
		for _, x := range a.state.all(o.Resource) {
			id, user := num(x["id"]), num(x[o.person])
			here[id] = true
			if now.Before(r.next[id]) || !c.stillHere(user) {
				continue
			}
			j := job{id: id, user: user, tag: r.tags[id]}
			j.address, j.wrong = a.openCalendar(o, x)
			due = append(due, j)
		}
	}()
	maps.DeleteFunc(r.next, func(id int, _ time.Time) bool { return !here[id] })
	maps.DeleteFunc(r.tags, func(id int, _ string) bool { return !here[id] })
	var notes sync.Mutex
	var work sync.WaitGroup
	room := make(chan struct{}, 4)
	for _, j := range due {
		if ctx.Err() != nil {
			break
		}
		room <- struct{}{}
		work.Add(1)
		go func() {
			defer func() { <-room; work.Done() }()
			var raw []byte
			tag, same, e := "", false, j.wrong
			if e == nil {
				raw, tag, same, e = a.fetchCalendar(ctx, j.address, j.tag)
			}
			if ctx.Err() != nil {
				return
			}
			if e == nil && !same {
				e = steady(func() error { return a.takeCalendar(j.id, raw) })
			}
			next := now.Add(outsideEvery + time.Duration(j.id%7)*time.Minute)
			var told *accountFault
			if e != nil {
				next, tag = now.Add(outsideAgain), ""
				if !errors.As(e, &told) {
					// Another save came between, or the store was away.
					next = now.Add(time.Minute)
				} else {
					steady(func() error { return a.outsideNote(j.id, e.Error()) })
				}
			}
			notes.Lock()
			defer notes.Unlock()
			r.next[j.id], r.tags[j.id] = next, tag
		}()
	}
	work.Wait()
	return nil
}

// outsideNote keeps why a calendar could not be read. What was read before
// stays, because it is the best that is known.
func (a *Engine) outsideNote(id int, problem string) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "calendar"
	o := a.planner().otherCalendars()
	s := a.state.clone()
	x := s.find(o.Resource, id)
	if x == nil || argString(x, o.problem) == problem {
		return nil
	}
	x = s.edit(o.Resource, id)
	x[o.problem] = problem
	o.c.full.touch(*o.calendars, x)
	return a.commit(s)
}

// fetchCalendar reads a calendar from its address. A redirect is followed only
// to an address that could have been typed as well.
func (a *Engine) fetchCalendar(ctx context.Context, address, tag string) (raw []byte, newTag string, same bool, e error) {
	u, e := a.calendarAddress(address)
	if e != nil {
		return nil, "", false, e
	}
	away := refuse("The server of this calendar does not answer. We try again every hour.")
	for range mostHops + 1 {
		req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
		if e != nil {
			return nil, "", false, errOutsideAddress
		}
		req.Header.Set("User-Agent", "Binnenkern")
		req.Header.Set("Accept", "text/calendar, */*;q=0.1")
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		res, e := a.serviceClient(u).Do(req)
		if errors.Is(e, errInside) {
			return nil, "", false, refuse("This address is inside the network of the server. Use one that is open to the internet.")
		}
		if e != nil {
			// The error holds the address, which is secret.
			return nil, "", false, away
		}
		switch code := res.StatusCode; {
		case code == 304 && tag != "":
			res.Body.Close()
			return nil, tag, true, nil
		case code == 200:
			raw, e = io.ReadAll(io.LimitReader(res.Body, mostOutsideRaw+1))
			res.Body.Close()
			if e != nil {
				return nil, "", false, away
			}
			if len(raw) > mostOutsideRaw {
				return nil, "", false, refuse("This calendar is too large to show here.")
			}
			return raw, cut(res.Header.Get("ETag"), 200), false, nil
		case code >= 300 && code < 400 && code != 304:
			res.Body.Close()
			next, e := u.Parse(res.Header.Get("Location"))
			if e != nil || res.Header.Get("Location") == "" {
				return nil, "", false, away
			}
			next.Fragment = ""
			if u, e = a.calendarAddress(next.String()); e != nil {
				return nil, "", false, e
			}
		case code == 401 || code == 403 || code == 404 || code == 410:
			res.Body.Close()
			return nil, "", false, refuse("This address does not give a calendar any more. Copy it again from the other calendar.")
		default:
			res.Body.Close()
			return nil, "", false, away
		}
	}
	return nil, "", false, away
}

// takeCalendar brings the events that are kept up to date, and writes only what
// changed.
func (a *Engine) takeCalendar(id int, raw []byte) error {
	head, events, e := readCalendar([]byte(strings.ToValidUTF8(string(raw), "?")), mostOutsideRaw*2, 50000)
	if e != nil {
		return refuse("There is no calendar at this address. It often ends in .ics.")
	}
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "calendar"
	o := a.planner().otherCalendars()
	s := a.state.clone()
	calendar := s.find(o.Resource, id)
	if calendar == nil {
		return nil
	}
	wanted := o.eventsOf(&s, head, events)
	changed := false
	for _, x := range slices.Clone(s.where(o.events.Route, o.of, float64(id))) {
		key := argString(x, o.key)
		in := wanted[key]
		delete(wanted, key)
		if in == nil {
			s.drop(o.events.Route, num(x["id"]))
			changed = true
			continue
		}
		differs := false
		for _, name := range o.told() {
			v := in[name]
			if was := x[o.events.field(name).Key]; was != v && !(v == false && was == nil) {
				differs = true
			}
		}
		if !differs {
			continue
		}
		changed = true
		in[o.events.prefix()+"_version"] = x["version"]
		if _, e := o.c.full.applyOperation(&s, *o.events, num(x["id"]), in, false, keptAction); e != nil {
			return e
		}
	}
	for _, key := range slices.Sorted(maps.Keys(wanted)) {
		in := wanted[key]
		in[o.Events.Calendar], in[o.Events.Key] = float64(id), key
		if _, e := o.c.full.applyOperation(&s, *o.events, 0, in, true, keptAction); e != nil {
			return e
		}
		changed = true
	}
	if !changed && calendar[o.at] != nil && calendar[o.problem] == nil {
		return nil
	}
	x := s.edit(o.Resource, id)
	x[o.at] = a.now().Format(momentText)
	delete(x, o.problem)
	o.c.full.touch(*o.calendars, x)
	return a.commit(s)
}

// told lists the fields that follow from the other calendar.
func (o *otherCalendars) told() []string {
	v := o.Events
	return []string{v.Title, v.Place, v.Start, v.End, v.Zone, v.Whole, v.Free, v.Repeat, v.Last, v.Skip}
}

// eventsOf turns the events of a calendar into records, by their key. What is
// long ago or far away stays out, and so do our own meetings, which come back
// when somebody reads their calendar here from there.
func (o *otherCalendars) eventsOf(s *State, head map[string]string, events [][]icsLine) map[string]Row {
	c, now, v := o.c, o.c.a.now(), o.Events
	usual := c.a.location()
	if zone := icsZone(head["X-WR-TIMEZONE"]); zone != nil {
		usual = zone
	}
	since, until := now.Add(-outsideBack), now.Add(outsideAhead)
	type event struct {
		key    string
		x      Row // with the keys of a meeting
		skip   []string
		start  time.Time
		single bool
	}
	var list []*event
	series, instead := map[string]*event{}, map[string][]string{}
	limit := func(name string) int { return cmp.Or(o.events.field(name).Limit, 200) }
	for _, lines := range events {
		x, uid, day, rule, length := Row{c.whole: false, c.free: false}, "", (*icsLine)(nil), "", ""
		var start, end time.Time
		var off, dated bool
		var skip []icsLine
		for i, line := range lines {
			switch line.name {
			case "UID":
				uid = line.value
			case "SUMMARY":
				x[c.title] = cut(cleanLine(icsPlain(line.value)), limit(v.Title))
			case "LOCATION":
				if text := cut(cleanLine(icsPlain(line.value)), limit(v.Place)); text != "" {
					x[c.place] = text
				}
			case "DTSTART":
				t, ok := line.moment(usual)
				if !ok {
					continue
				}
				start, x[c.whole] = t.UTC(), len(line.value) == len(compactDay)
				zone := usual
				if z := icsZone(line.with["TZID"]); z != nil {
					zone = z
				}
				if x[c.whole] != true {
					x[c.zone] = zone.String()
				}
			case "DTEND":
				if t, ok := line.moment(usual); ok {
					end, dated = t.UTC(), true
				}
			case "DURATION":
				length = line.value
			case "RRULE":
				rule = line.value
			case "RECURRENCE-ID":
				day = &lines[i]
			case "EXDATE":
				for value := range strings.SplitSeq(line.value, ",") {
					skip = append(skip, icsLine{line.name, value, line.with})
				}
			case "STATUS":
				off = strings.EqualFold(line.value, "CANCELLED")
			case "TRANSP":
				x[c.free] = x[c.free] == true || strings.EqualFold(line.value, "TRANSPARENT")
			case "X-MICROSOFT-CDO-BUSYSTATUS":
				x[c.free] = x[c.free] == true || strings.EqualFold(line.value, "FREE")
			}
		}
		if day != nil {
			if t, ok := day.moment(usual); ok {
				instead[uid] = append(instead[uid], t.UTC().Format(momentText))
			}
		}
		if start.IsZero() || off && day != nil || calendarUid.MatchString(uid) && len(s.where(c.meetings.Route, c.uid, uid)) > 0 {
			continue
		}
		switch {
		case dated:
		case length != "":
			end = start.Add(icsLength(length))
		case x[c.whole] == true:
			end = start.AddDate(0, 0, 1)
		}
		if !end.After(start) {
			// It marks a moment, so it takes no time from anybody.
			end = start.Add(outsideShort)
			if x[c.free] = true; x[c.whole] == true {
				end = start.AddDate(0, 0, 1)
			}
		}
		if end.Sub(start) > longestMeeting {
			end = start.Add(longestMeeting)
		}
		if off || start.Year() < earliestYear || end.Year() > latestYear {
			continue
		}
		if argString(x, c.title) == "" {
			x[c.title] = "Busy"
		}
		x[c.start], x[c.end] = start.Format(momentText), end.Format(momentText)
		y := &event{x: x, start: start, single: true}
		if rule != "" && day == nil {
			zone := time.UTC
			if x[c.whole] != true {
				zone, _ = calendarZone(argString(x, c.zone))
			}
			if text := plainRule(rule, start.In(zone)); text != "" {
				z := maps.Clone(x)
				if z[c.repeat] = text; c.settle(z) == nil {
					y.x, y.single = z, false
				}
			}
			for _, line := range skip {
				if t, ok := line.moment(zone); ok {
					y.skip = append(y.skip, t.UTC().Format(momentText))
				}
			}
			series[uid] = y
		}
		name := uid
		if day != nil {
			name += "\x00" + day.value
		}
		if uid == "" {
			name = argString(x, c.title) + "\x00" + argString(x, c.start)
		}
		y.key = tokenHash(name)[:32]
		if y.single && (end.Before(since) || start.After(until)) || !y.single && (start.After(until) || y.x[c.last] != nil && argString(y.x, c.last) < since.Format(momentText)) {
			continue
		}
		list = append(list, y)
	}
	for uid, days := range instead {
		if y := series[uid]; y != nil {
			y.skip = append(y.skip, days...)
		}
	}
	// With too many, those that are next matter most.
	slices.SortStableFunc(list, func(x, y *event) int {
		far := func(z *event) time.Duration {
			if !z.single {
				return 0
			}
			return z.start.Sub(now).Abs()
		}
		return cmp.Compare(far(x), far(y))
	})
	out := map[string]Row{}
	for _, y := range first(list, mostOutsideNow) {
		in := Row{}
		for name, key := range map[string]string{v.Title: c.title, v.Place: c.place, v.Start: c.start, v.End: c.end, v.Zone: c.zone, v.Whole: c.whole, v.Free: c.free, v.Repeat: c.repeat, v.Last: c.last} {
			in[name] = y.x[key]
		}
		if in[v.Whole] == true {
			in[v.Zone] = nil
		}
		in[v.Skip] = nil
		if !y.single {
			days := slices.DeleteFunc(slices.Compact(slices.Sorted(slices.Values(y.skip))), func(day string) bool { return day < since.Format(momentText) })
			if days = first(days, mostSkipped); len(days) > 0 {
				in[v.Skip] = strings.Join(days, ",")
			}
		}
		out[y.key] = in
	}
	return out
}

// plainRule writes a rule of another calendar the way ours are written, or
// gives nothing when it says more than ours can.
func plainRule(rule string, start time.Time) string {
	with := map[string]string{}
	for part := range strings.SplitSeq(strings.ToUpper(rule), ";") {
		if name, value, ok := strings.Cut(part, "="); ok {
			with[name] = strings.ReplaceAll(value, "+", "")
		}
	}
	delete(with, "WKST")
	if with["INTERVAL"] == "1" {
		delete(with, "INTERVAL")
	}
	if text := with["UNTIL"]; text != "" {
		t, e := time.Parse(compactDay, text)
		if e != nil {
			if t, e = time.Parse(compactMoment, text); e == nil {
				t = t.In(start.Location())
			} else if t, e = time.Parse(compactLocal, text); e != nil {
				return ""
			}
			clock := func(t time.Time) int { return t.Hour()*3600 + t.Minute()*60 + t.Second() }
			if clock(t) < clock(start) {
				t = t.AddDate(0, 0, -1)
			}
		}
		with["UNTIL"] = t.Format(compactDay)
	}
	if n, e := strconv.Atoi(with["COUNT"]); e == nil && n > mostTimes {
		delete(with, "COUNT")
	}
	switch with["FREQ"] {
	case "MONTHLY":
		if nth := with["BYSETPOS"]; nth != "" && !strings.Contains(with["BYDAY"], ",") && len(with["BYDAY"]) == 2 {
			with["BYDAY"] = nth + with["BYDAY"]
			delete(with, "BYSETPOS")
		}
	case "YEARLY":
		if with["BYMONTH"] == strconv.Itoa(int(start.Month())) {
			delete(with, "BYMONTH")
		}
		if with["BYMONTHDAY"] == strconv.Itoa(start.Day()) {
			delete(with, "BYMONTHDAY")
		}
	case "DAILY":
		if with["BYDAY"] != "" && with["INTERVAL"] == "" {
			with["FREQ"] = "WEEKLY"
		}
	}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(with)) {
		out = append(out, name+"="+with[name])
	}
	text := strings.Join(out, ";")
	if r, e := readRepeat(text); e != nil {
		return ""
	} else {
		return r.String()
	}
}

// icsLength reads a length such as PT1H30M or P1D.
func icsLength(text string) time.Duration {
	var out time.Duration
	n, clock := 0, false
	for _, c := range strings.TrimPrefix(strings.ToUpper(text), "+") {
		switch {
		case c >= '0' && c <= '9' && n < 1e6:
			n = n*10 + int(c-'0')
			continue
		case c == 'T':
			clock = true
		case c == 'W':
			out += time.Duration(n) * 7 * 24 * time.Hour
		case c == 'D':
			out += time.Duration(n) * 24 * time.Hour
		case c == 'H':
			out += time.Duration(n) * time.Hour
		case c == 'M' && clock:
			out += time.Duration(n) * time.Minute
		case c == 'S':
			out += time.Duration(n) * time.Second
		case c != 'P':
			return 0
		}
		n = 0
	}
	return out
}

// officeZones are names that office programs give to zones.
var officeZones = map[string]string{
	"GMT Standard Time": "Europe/London", "Greenwich Standard Time": "Atlantic/Reykjavik", "W. Europe Standard Time": "Europe/Berlin", "Central Europe Standard Time": "Europe/Budapest", "Central European Standard Time": "Europe/Warsaw", "Romance Standard Time": "Europe/Paris", "E. Europe Standard Time": "Europe/Chisinau", "FLE Standard Time": "Europe/Kyiv", "GTB Standard Time": "Europe/Bucharest", "Turkey Standard Time": "Europe/Istanbul", "Russian Standard Time": "Europe/Moscow",
	"Eastern Standard Time": "America/New_York", "Central Standard Time": "America/Chicago", "Mountain Standard Time": "America/Denver", "US Mountain Standard Time": "America/Phoenix", "Pacific Standard Time": "America/Los_Angeles", "Alaskan Standard Time": "America/Anchorage", "Hawaiian Standard Time": "Pacific/Honolulu", "Atlantic Standard Time": "America/Halifax", "E. South America Standard Time": "America/Sao_Paulo", "Argentina Standard Time": "America/Buenos_Aires", "SA Pacific Standard Time": "America/Bogota",
	"South Africa Standard Time": "Africa/Johannesburg", "Egypt Standard Time": "Africa/Cairo", "Israel Standard Time": "Asia/Jerusalem", "Arab Standard Time": "Asia/Riyadh", "Arabian Standard Time": "Asia/Dubai", "Pakistan Standard Time": "Asia/Karachi", "India Standard Time": "Asia/Kolkata", "SE Asia Standard Time": "Asia/Bangkok", "Singapore Standard Time": "Asia/Singapore", "China Standard Time": "Asia/Shanghai", "Tokyo Standard Time": "Asia/Tokyo", "Korea Standard Time": "Asia/Seoul",
	"AUS Eastern Standard Time": "Australia/Sydney", "E. Australia Standard Time": "Australia/Brisbane", "W. Australia Standard Time": "Australia/Perth", "New Zealand Standard Time": "Pacific/Auckland", "UTC": "UTC",
}

// icsZone finds the zone that a calendar names, or nothing.
func icsZone(name string) *time.Location {
	if name == "" {
		return nil
	}
	list := []string{name, officeZones[name]}
	// Such as /example.org/2026/Europe/Berlin.
	if parts := strings.Split(name, "/"); len(parts) > 2 {
		list = append(list, strings.Join(parts[len(parts)-2:], "/"), strings.Join(parts[len(parts)-3:], "/"))
	}
	for _, x := range list {
		if x == "" {
			continue
		}
		if zone, e := calendarZone(x); e == nil {
			return zone
		}
	}
	return nil
}
