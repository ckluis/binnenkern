package binnenkern

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReportSends lets people send a report or a dashboard by email at fixed times.
// A schedule is a record, so it is backed up with the rest. What waits to go out
// holds no numbers: they are worked out when the email leaves, once for every
// receiver and with the rights that this person has at that moment. Nobody gets
// a number that they could not have opened themselves.
type ReportSends struct {
	Resource, Owner string
	// What is the report or dashboard, Rule says when it goes to whom, and Next
	// and Last hold a time.
	What, Rule, Next, Last, Removed string
	// Detail says why a schedule stopped.
	Detail string
}

// sendRule is a schedule as it is stored.
type sendRule struct {
	// Every is day, workday, week or month. On is monday, or the day of a month.
	Every  string   `json:"every"`
	On     string   `json:"on,omitempty"`
	At     string   `json:"at"`
	People []int    `json:"people,omitempty"`
	Roles  []string `json:"roles,omitempty"`
	// Not lists who does not want it any more.
	Not []int `json:"not,omitempty"`
	// File adds the numbers as files, and Some leaves out an email without any.
	File bool `json:"file,omitempty"`
	Some bool `json:"some,omitempty"`
}

const (
	mostSends     = 30
	mostReceivers = 200
	workdays      = "workday"
)

var errNothing = errors.New("There was nothing to show")

func (a *Engine) checkSends() error {
	c := a.config.OwnReports.Sends
	if c == nil {
		return nil
	}
	if a.config.Mail == nil {
		return fmt.Errorf("sending reports needs Mail")
	}
	return a.checkKept("schedules of reports", c.Resource, []wantedField{
		{c.Owner, "integer", a.config.IdentityResource, false, false, ""}, {c.What, "string", "", false, false, ""}, {c.Rule, "string", "", false, false, ""},
		{c.Next, "string", "", false, true, ""}, {c.Last, "string", "", false, true, ""}, {c.Removed, "boolean", "", false, false, ""}, {c.Detail, "string", "", false, true, ""},
	})
}

// after is the first time of the schedule that comes later than now.
func (x sendRule) after(now time.Time, zone *time.Location) (time.Time, bool) {
	at, e := time.Parse("15:04", x.At)
	if e != nil {
		return time.Time{}, false
	}
	local := now.In(zone)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	for i := range 63 {
		day := today.AddDate(0, 0, i)
		if x.Every == workdays && (day.Weekday() == time.Saturday || day.Weekday() == time.Sunday) || !(Routine{Every: x.Every, On: x.On}).occurrence(day).Equal(day) {
			continue
		}
		if t := time.Date(day.Year(), day.Month(), day.Day(), at.Hour(), at.Minute(), 0, 0, zone); t.After(now) {
			return t, true
		}
	}
	return time.Time{}, false
}

func (x sendRule) words(p *phrases) string {
	text := p.say("Every day")
	switch x.Every {
	case workdays:
		text = p.say("Every working day")
	case "week":
		text = p.with("Every {1}", p.say(strings.ToUpper(x.On[:1])+x.On[1:]))
	case "month":
		if text = p.with("On day {1} of the month", x.On); x.On == "31" {
			text = p.say("On the last day of the month")
		}
	}
	return p.with("{1} at {2}", text, x.At)
}

// sending reads and writes the schedules.
type sending struct {
	*ReportSends
	full                                               *Engine
	r                                                  *Resource
	owner, what, rule, next, last, removed, detail, at string
}

func (a *Engine) sending() *sending {
	if a.config.OwnReports == nil || a.config.OwnReports.Sends == nil {
		return nil
	}
	c, full := a.config.OwnReports.Sends, a.writer()
	r := full.resource(c.Resource)
	k := func(name string) string { return r.field(name).Key }
	return &sending{ReportSends: c, full: full, r: r, owner: k(c.Owner), what: k(c.What), rule: k(c.Rule), next: k(c.Next), last: k(c.Last), removed: k(c.Removed), detail: k(c.Detail)}
}
func (c *sending) read(x Row) (sendRule, bool) {
	var out sendRule
	return out, json.Unmarshal([]byte(argString(x, c.rule)), &out) == nil
}

// thing is a report or a dashboard, such as report/12 or board/start.
func (a *Engine) thing(what string) (keptReport, bool) {
	kind, id, _ := strings.Cut(what, "/")
	if kind == "report" {
		k, ok := a.ownReport(id)
		return k, ok && !k.Broken
	}
	all := a.ownBoards()
	i := slices.IndexFunc(all, func(k keptReport) bool { return k.ID == id })
	if kind != "board" || i < 0 {
		return keptReport{}, false
	}
	return all[i], !all[i].Broken
}

// pageOf is the page that shows it.
func (a *Engine) pageOf(what string) string {
	c := a.config.OwnReports
	if strings.HasPrefix(what, "board/") && c.Boards != nil {
		return c.Boards.Page
	}
	return c.Page
}

// sees tells whether a report, or anything on a dashboard, counts what the
// caller can see.
func (a *Engine) sees(what string, k keptReport) bool {
	if strings.HasPrefix(what, "report/") {
		return a.canAsk(k.Query)
	}
	return slices.ContainsFunc(k.Tiles, func(t BoardTile) bool {
		if t.Card != nil {
			return (&view{a: a, cache: map[string][]Row{}}).cardRow(*t.Card, "", Row{}) != nil
		}
		x, ok := a.onBoard(t.Report)
		return ok && a.canAsk(x.Query)
	})
}

// readers lists the sign-ins that open a page, those of a role before those of
// an administrator. Only what somebody can open themselves goes to them.
func (a *Engine) readers(page string) []Identity {
	root := a.main()
	if root.open() {
		var out []Identity
		for _, x := range root.state.all(a.config.IdentityResource) {
			out = append(out, Identity{Role: "admin", User: num(x["id"])})
		}
		return out
	}
	out := slices.DeleteFunc(slices.Clone(root.signins()), func(who Identity) bool {
		policy, known := a.config.Policies[who.Role]
		return who.User <= 0 || who.Automation != nil || who.Role == "delivery" || who.Expires != nil && !root.now().Before(*who.Expires) ||
			who.Role != "admin" && (!known || !slices.Contains(policy.Pages, page)) || !root.works(who) || root.state.find(a.config.IdentityResource, who.User) == nil
	})
	slices.SortStableFunc(out, func(x, y Identity) int {
		return cmp.Compare(map[bool]int{true: 1}[x.Role == "admin"], map[bool]int{true: 1}[y.Role == "admin"])
	})
	return out
}

// receivers gives everybody a schedule goes to, each with one sign-in. A role
// that was chosen says which one.
func (x sendRule) receivers(readers []Identity) map[int]Identity {
	out := map[int]Identity{}
	for _, chosen := range []func(who Identity) bool{
		func(who Identity) bool { return slices.Contains(x.Roles, who.Role) },
		func(who Identity) bool { return slices.Contains(x.People, who.User) },
	} {
		for _, who := range readers {
			if _, there := out[who.User]; !there && chosen(who) && !slices.Contains(x.Not, who.User) {
				out[who.User] = who
			}
		}
	}
	return out
}

// reached is the address of somebody: the one they sign in with, or the one at
// work.
func (a *Engine) reached(who Identity) (recipient, bool) {
	to := recipient{name: a.named(who.User)}
	single := func(text string) bool {
		list, e := addresses(text)
		if e != nil || len(list) != 1 {
			return false
		}
		to.address = list[0].Address
		return true
	}
	if strings.Contains(who.Login, "@") && single(who.Login) {
		return to, true
	}
	if c := a.main().planner(); c != nil && c.Address != "" {
		p := a.config.People
		r := c.full.resource(p.Resource)
		for _, x := range a.main().state.where(r.Route, r.field(p.User).Key, float64(who.User)) {
			if single(argString(x, r.field(c.Address).Key)) {
				return to, true
			}
		}
	}
	return to, false
}

// queueReport writes the email for one person. It says what will be in it, and
// no numbers.
func (a *Engine) queueReport(s *State, m *mailing, id, author int, k keptReport, who Identity) error {
	to, ok := a.reached(who)
	if !ok {
		return fmt.Errorf("%s has no email address", to.name)
	}
	now := a.now().UTC().Format(time.RFC3339Nano)
	f := m.Emails
	_, e := m.full.applyDocument(s, *m.r, 0, Row{
		f.About: joinRecord(a.config.OwnReports.Sends.Resource, id), f.Author: float64(author), f.At: now, f.Next: now, f.To: to.String(),
		f.Subject: cut(cleanLine(k.Name)+", "+a.readableDay(a.day(0)), cmp.Or(m.r.field(f.Subject).Limit, 250)),
		f.Body:    a.sayWith("The numbers are worked out for {1} when this email leaves. They are not kept here.", to.name),
		f.Status:  mailQueued, f.Tries: 0.0}, true, keptAction)
	return e
}

// dueSends lists what has to go out now.
func (c *sending) dueSends(s *State, now time.Time) []Row {
	var out []Row
	for _, x := range s.all(c.r.Route) {
		if at, e := time.Parse(time.RFC3339, argString(x, c.next)); x[c.removed] != true && e == nil && !now.Before(at) {
			out = append(out, x)
		}
	}
	return out
}

// runSends puts what is due in the queue for email, and tells whether there is
// more. The emails and the next time are saved at once, so nothing goes twice.
// What was missed while the server was off goes once.
func (a *Engine) runSends() (bool, error) {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return false, e
	}
	c := a.sending()
	idle := c == nil || len(c.dueSends(&a.state, a.now())) == 0
	release()
	if idle {
		return false, nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return false, e
	}
	defer done()
	who := a.actor
	a.actor, a.principal, a.origin = Identity{Role: "admin", Login: "reports"}, "worker", "reports"
	defer func() { a.actor = who }()
	c = a.sending()
	now := a.now()
	due := c.dueSends(&a.state, now)
	if len(due) == 0 {
		return false, nil
	}
	x := due[0]
	s, id := a.state.clone(), num(x["id"])
	in := Row{c.Last: now.UTC().Format(time.RFC3339), c.Next: nil, c.Detail: nil}
	left, stop := a.sendOut(&s, c, x)
	if rule, ok := c.read(x); stop == nil && ok {
		if next, ok := rule.after(now, a.location()); ok {
			in[c.Next] = next.UTC().Format(time.RFC3339)
		}
	}
	if stop != nil {
		in[c.Detail] = stop.Error()
	} else if len(left) > 0 {
		in[c.Detail] = strings.Join(left, ". ") + "."
	}
	if text, ok := in[c.Detail].(string); ok {
		in[c.Detail] = cut(text, cmp.Or(c.r.field(c.Detail).Limit, 1000))
	}
	in[c.r.prefix()+"_version"] = x["version"]
	if _, e = c.full.applyDocument(&s, *c.r, id, in, true, keptAction); e != nil {
		return false, e
	}
	return len(due) > 1, a.commit(s)
}

// sendOut writes the emails of one schedule. It says who gets none and why, or
// why the whole schedule stops.
func (a *Engine) sendOut(s *State, c *sending, x Row) ([]string, error) {
	rule, ok := c.read(x)
	what, owner := argString(x, c.what), num(x[c.owner])
	readers := a.readers(a.pageOf(what))
	i := slices.IndexFunc(readers, func(who Identity) bool { return who.User == owner })
	if !ok || i < 0 {
		return nil, fmt.Errorf("Stopped, because whoever made this cannot sign in here any more")
	}
	k, ok := a.byMaker(readers, owner, what)
	if !ok {
		return nil, fmt.Errorf("Stopped, because this was removed or can no longer be shown")
	}
	to, left := rule.receivers(readers), []string{}
	for _, user := range rule.People {
		if _, ok := to[user]; !ok && !slices.Contains(rule.Not, user) {
			left = append(left, a.sayWith("{1} cannot open this page", a.named(user)))
		}
	}
	m, sent := a.mailing(), 0
	for _, user := range slices.Sorted(maps.Keys(to)) {
		if !a.as(to[user]).sees(what, k) {
			left = append(left, a.sayWith("{1} cannot see what it counts", a.named(user)))
			continue
		}
		if sent == mostReceivers {
			left = append(left, a.sayWith("Only the first {1} people got it", strconv.Itoa(mostReceivers)))
			break
		}
		if e := a.queueReport(s, m, num(x["id"]), owner, k, to[user]); e != nil {
			left = append(left, e.Error())
			continue
		}
		sent++
	}
	return left, nil
}

// byMaker finds a report the way whoever made the schedule sees it. Somebody can
// have several sign-ins.
func (a *Engine) byMaker(readers []Identity, owner int, what string) (keptReport, bool) {
	for _, who := range readers {
		if who.User == owner {
			if k, ok := a.as(who).thing(what); ok {
				return k, true
			}
		}
	}
	return keptReport{}, false
}

// keepSend makes, changes, stops or tries a schedule for the caller.
func (a *Engine) keepSend(id string, form url.Values) (Row, error) {
	c := a.sending()
	if c == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	s, n, in := c.full.state.clone(), parseID(id), Row{}
	var x Row
	what, rule := "", sendRule{}
	if id != "" {
		if x = s.find(c.r.Route, n); x == nil || x[c.removed] == true {
			return nil, missing
		}
		what = argString(x, c.what)
		rule, _ = c.read(x)
		in[c.r.prefix()+"_version"] = x["version"]
	} else {
		for _, kind := range []string{"report", "board"} {
			if form.Has(kind) {
				what = kind + "/" + form.Get(kind)
			}
		}
	}
	page := a.pageOf(what)
	if !a.opens(page) {
		return nil, missing
	}
	readers := a.readers(page)
	_, gets := rule.receivers(readers)[a.actor.User]
	mine := x == nil || num(x[c.owner]) == a.actor.User
	if !mine && !gets && a.policy != nil {
		return nil, missing
	}
	href := address("/"+page, url.Values{strings.Split(what, "/")[0]: {strings.TrimPrefix(what[strings.Index(what, "/")+1:], "/")}})
	switch {
	case x != nil && form.Get("stop") == "yes" && gets:
		// Whoever gets an email can always end it, whoever sends it.
		rule.Not = append(rule.Not, a.actor.User)
		in[c.Rule] = string(encode(rule))
		if !mine {
			href = "/" + page
		}
	case x != nil && form.Get("remove") == "yes" && (mine || a.policy == nil):
		in[c.Removed], in[c.Next] = true, nil
	case !mine:
		return nil, forbidden
	case x != nil && form.Get("now") == "yes":
		k, ok := a.thing(what)
		if !ok {
			return nil, missing
		}
		i := slices.IndexFunc(readers, func(who Identity) bool { return who.User == a.actor.User && who.Role == cmp.Or(a.actor.Role, "admin") })
		if i < 0 {
			return nil, forbidden
		}
		m := a.mailing()
		for _, y := range s.where(m.r.Route, m.about, joinRecord(c.r.Route, n)) {
			if at, ok := momentOf(y[m.at]); ok && num(y[m.author]) == a.actor.User && a.now().Sub(at) < time.Minute && argString(y, m.status) != mailCanceled {
				return nil, fmt.Errorf("one just left. Try again in a minute")
			}
		}
		if e := a.queueReport(&s, m, n, a.actor.User, k, readers[i]); e != nil {
			return nil, e
		}
		if e := a.main().commit(s); e != nil {
			return nil, e
		}
		return Row{"id": n, "href": href}, nil
	default:
		k, ok := a.thing(what)
		if !ok {
			return nil, errReport
		}
		if x == nil {
			many := 0
			for _, y := range s.where(c.r.Route, c.owner, float64(a.actor.User)) {
				if y[c.removed] != true {
					many++
				}
			}
			if many >= mostSends {
				return nil, fmt.Errorf("you have %d schedules already. Remove one first", many)
			}
			in[c.Owner], in[c.What], in[c.Removed] = float64(a.actor.User), what, false
		}
		next, e := a.readSend(form, readers, page)
		if e != nil {
			return nil, e
		}
		for _, user := range rule.Not {
			// Whoever stopped it does not get it back because of another change.
			next.Not = append(next.Not, user)
		}
		if slices.Contains(next.People, a.actor.User) {
			next.Not = slices.DeleteFunc(next.Not, func(user int) bool { return user == a.actor.User })
		}
		at, ok := next.after(a.now(), a.location())
		if !ok || !a.sees(what, k) {
			return nil, errReport
		}
		in[c.Rule], in[c.Next], in[c.Detail] = string(encode(next)), at.UTC().Format(time.RFC3339), nil
	}
	y, e := c.full.applyDocument(&s, *c.r, n, in, true, "")
	if e != nil {
		return nil, e
	}
	if e = a.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"id": y["id"], "href": href}, nil
}

// readSend reads the form of a schedule.
func (a *Engine) readSend(form url.Values, readers []Identity, page string) (sendRule, error) {
	x := sendRule{Every: form.Get("every"), At: form.Get("at"), File: form.Get("file") == "yes", Some: form.Get("some") == "yes"}
	if t, e := time.Parse("15:04", x.At); e != nil {
		return x, fmt.Errorf("choose a time, such as 07:00")
	} else {
		x.At = t.Format("15:04")
	}
	switch x.Every {
	case "day", workdays:
	case "week":
		if x.On = form.Get("weekday"); !slices.Contains(weekdays, x.On) {
			return x, fmt.Errorf("choose a day of the week")
		}
	case "month":
		n := parseID(form.Get("monthday"))
		if n < 1 || n > 31 {
			return x, fmt.Errorf("choose a day from 1 to 31")
		}
		x.On = strconv.Itoa(n)
	default:
		return x, fmt.Errorf("choose how often it goes")
	}
	for _, to := range form["to"] {
		if role, ok := strings.CutPrefix(to, "role:"); ok {
			if !slices.ContainsFunc(a.shareWith(page, ""), func(e reportEntry) bool { return e.Key == role }) {
				return x, fmt.Errorf("unknown role %s", role)
			}
			x.Roles = append(x.Roles, role)
		} else if user := parseID(to); slices.ContainsFunc(readers, func(who Identity) bool { return who.User == user }) {
			x.People = append(x.People, user)
		} else if to != "" {
			return x, fmt.Errorf("choose people who can open this page")
		}
	}
	slices.Sort(x.People)
	slices.Sort(x.Roles)
	x.People, x.Roles = slices.Compact(x.People), slices.Compact(x.Roles)
	if len(x.People)+len(x.Roles) == 0 {
		return x, fmt.Errorf("choose who gets it")
	}
	if len(x.People) > mostReceivers {
		return x, fmt.Errorf("choose up to %d people, or a role", mostReceivers)
	}
	return x, nil
}

// shownSend is a schedule as a page shows it.
type shownSend struct {
	ID, Name, Href, By, When, Next, Last string
	// Mine may change it, and Gets tells that the reader receives it.
	Mine, Gets bool
	To         []string
	Rule       sendRule
	// People and Roles are the choices of the form.
	People, Roles []reportEntry
	Detail        string
	Stopped       bool
	// These count the emails of the last time.
	Sent, Waiting, Failed, Kept int
	what                        string
}

// sends lists the schedules that the caller made or gets. What is one report or
// dashboard, or empty for all.
func (a *Engine) sends(what string) []shownSend {
	c := a.sending()
	if c == nil || a.actor.User <= 0 {
		return nil
	}
	readers := map[string][]Identity{}
	out := []shownSend{}
	for _, x := range c.full.state.all(c.r.Route) {
		at := argString(x, c.what)
		rule, ok := c.read(x)
		if !ok || x[c.removed] == true || what != "" && at != what {
			continue
		}
		page := a.pageOf(at)
		if !a.opens(page) {
			continue
		}
		if readers[page] == nil {
			readers[page] = a.readers(page)
		}
		y := shownSend{ID: plain(x["id"]), Mine: num(x[c.owner]) == a.actor.User, By: a.named(num(x[c.owner])), When: rule.words(a.words()), Rule: rule, Detail: argString(x, c.detail), what: at}
		if _, y.Gets = rule.receivers(readers[page])[a.actor.User]; !y.Mine && !y.Gets {
			continue
		}
		k, there := a.thing(at)
		if !there {
			k, there = a.main().byMaker(readers[page], num(x[c.owner]), at)
			// It is not shared with them, so there is no page to go to.
		} else {
			y.Href = k.Href
		}
		if y.Name = k.Name; !there {
			y.Name = a.say("Something that was removed")
		}
		if y.Mine {
			y.People, y.Roles = a.sendTo(readers[page], page, rule)
			for _, e := range slices.Concat(y.Roles, y.People) {
				if e.Active {
					y.To = append(y.To, e.Label)
				}
			}
		} else {
			y.Detail, y.Rule = "", sendRule{}
		}
		if t, ok := momentOf(x[c.next]); ok {
			y.Next = a.readableDay(t.In(a.location()).Format(time.DateOnly))
		} else {
			y.Stopped = true
		}
		if t, ok := momentOf(x[c.last]); ok && y.Mine {
			y.Last = a.readableDay(t.In(a.location()).Format(time.DateOnly))
			a.count(&y, num(x["id"]), t)
		}
		out = append(out, y)
	}
	slices.SortStableFunc(out, func(x, y shownSend) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	return out
}

// count looks what became of the emails of the last time.
func (a *Engine) count(y *shownSend, id int, since time.Time) {
	m := a.mailing()
	for _, x := range m.full.state.where(m.r.Route, m.about, joinRecord(a.config.OwnReports.Sends.Resource, id)) {
		if at, ok := momentOf(x[m.at]); !ok || at.Before(since) {
			continue
		}
		switch argString(x, m.status) {
		case mailSent:
			y.Sent++
		case mailQueued, mailSending:
			y.Waiting++
		case mailFailed:
			y.Failed++
		case mailKept:
			y.Kept++
		}
	}
}

// sendTo lists the people and roles that a schedule can go to.
func (a *Engine) sendTo(readers []Identity, page string, rule sendRule) (people, roles []reportEntry) {
	for _, who := range readers {
		key := strconv.Itoa(who.User)
		if !slices.ContainsFunc(people, func(e reportEntry) bool { return e.Key == key }) {
			people = append(people, reportEntry{Key: key, Label: a.named(who.User), Active: slices.Contains(rule.People, who.User)})
		}
	}
	me := strconv.Itoa(a.actor.User)
	slices.SortStableFunc(people, func(x, y reportEntry) int {
		if (x.Key == me) != (y.Key == me) {
			return map[bool]int{true: -1, false: 1}[x.Key == me]
		}
		return strings.Compare(x.Label, y.Label)
	})
	if len(people) > 0 && people[0].Key == me {
		people[0].Label = a.sayWith("{1} (you)", people[0].Label)
	}
	return people, a.shareWith(page, strings.Join(rule.Roles, ","))
}

// sendForm is what a page needs to send what it shows.
type sendForm struct {
	// Kind is report or board, and ID which one.
	Kind, ID string
	Sends    []shownSend
	New      shownSend
	Zone     string
	// Post tells whether the server has a mail server to send with.
	Post bool
}

// zoneWords names a time zone, such as New York time.
func zoneWords(zone string) string {
	if at := strings.LastIndex(zone, "/"); at >= 0 {
		return strings.ReplaceAll(zone[at+1:], "_", " ") + " time"
	}
	return zone
}

func (a *Engine) sendForm(kind string, k keptReport) *sendForm {
	what := kind + "/" + k.ID
	if a.sending() == nil || a.actor.User <= 0 || k.ID == "" {
		return nil
	}
	if _, ok := a.thing(what); !ok {
		return nil
	}
	out := &sendForm{Kind: kind, ID: k.ID, Sends: a.sends(what), Zone: zoneWords(a.location().String()), Post: a.main().opt.Mailer != nil}
	page := a.pageOf(what)
	out.New = shownSend{Rule: sendRule{Every: "week", On: "monday", At: "07:00", People: []int{a.actor.User}}}
	out.New.People, out.New.Roles = a.sendTo(a.readers(page), page, out.New.Rule)
	return out
}

// unsentReports tells the maker about a schedule that stopped or did not reach
// anybody's mailbox. It ends with the next time that goes well.
func (a *Engine) unsentReports() []Row {
	var out []Row
	for _, x := range a.sends("") {
		if !x.Mine || !x.Stopped && x.Failed == 0 {
			continue
		}
		detail := x.Detail
		if !x.Stopped {
			detail = a.sayWith("{1} of {2} emails did not go out", strconv.Itoa(x.Failed), strconv.Itoa(x.Failed+x.Sent+x.Waiting))
		}
		out = append(out, Row{"key": "sends/" + x.ID + "-" + x.Last, "resource": a.config.OwnReports.Sends.Resource, "id": 0, "title": x.Name, "number": "", "detail": detail, "value": "", "due": "", "href": cmpOr(x.Href, "/"+a.pageOf(x.what)), "actions": []Row{}})
	}
	return out
}
