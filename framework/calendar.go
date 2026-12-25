package binnenkern

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Calendar makes a list of an application a calendar. A meeting is an ordinary
// record and the people in it are its lines, so both are saved, checked and
// backed up with the rest.
//
// Whoever is in a meeting reads it. A meeting about a record is read by
// everybody who reads that record, and one about nothing by whom the policy of
// the role shows it to. A private meeting is read by the people in it alone.
// Everybody else sees that somebody is busy, and nothing more.
type Calendar struct {
	Meetings CalendarMeetings
	People   CalendarPeople
	// Changes keeps what differs on one day of a series: another time, none at
	// all, or another answer of one person.
	Changes CalendarChanges
	// Feeds keeps the secret address at which a calendar program reads the
	// meetings of a person.
	Feeds *CalendarFeeds `json:"Feeds,omitempty"`
	// Booking lets people outside choose a time.
	Booking *CalendarBooking `json:"Booking,omitempty"`
	// Outside shows calendars from elsewhere.
	Outside *CalendarOutside `json:"Outside,omitempty"`
	// Email names the field of an email that keeps its invitation. Guests get
	// invitations when it is there.
	Email string `json:"Email,omitempty"`
	// Hours names the field with the opening hours of a person, on the record
	// that People ties to the user. Usual is the number of the opening hours for
	// everybody without.
	Hours string `json:"Hours,omitempty"`
	Usual int    `json:"Usual,omitempty"`
	// Address names the field with the address at work, on the same record.
	Address string `json:"Address,omitempty"`
	// Away names a list of Ranges, such as leave. Nobody is free on those days.
	Away string `json:"Away,omitempty"`
	// Remind is how many minutes before it starts a meeting is in the inbox.
	Remind int `json:"Remind,omitempty"`
	// Page shows the calendar.
	Page string `json:"Page,omitempty"`
}

// CalendarMeetings names the fields of a meeting. Start and End are moments in
// UTC. A meeting of whole days has midnight there, and End is the day after the
// last one. Zone is where its clock hangs.
type CalendarMeetings struct {
	Resource, Title, Start, End, Zone, Whole string
	Place, Text, About, Organizer, Private   string
	// Free marks a meeting that leaves the time free, such as a birthday.
	Free string
	// Repeat holds the rule of a series, and Last the end of its last meeting.
	Repeat, Last string
	// Uid is the name calendar programs know it by, and Sequence counts the
	// changes that matter to guests.
	Uid, Sequence, Canceled string
	// Online is a yes or no. With yes, guests get a link of their own to the call
	// of the meeting. It needs Calls on the meetings and a Portal.
	Online string `json:"Online,omitempty"`
}

// CalendarPeople names the fields of somebody in a meeting: a colleague, a
// contact, or an address alone. For is the time an answer was given for. When
// the meeting moves, the answer no longer counts.
type CalendarPeople struct {
	Resource, Meeting, User, Contact, Address, Name, Answer, For string
}
type CalendarChanges struct {
	Resource, Meeting, Was, Start, End, Skipped, Person, Answer string
}
type CalendarFeeds struct{ Resource, Person, Hash, At string }

const (
	answerOpen  = "Open"
	answerYes   = "Yes"
	answerNo    = "No"
	answerMaybe = "Maybe"
	// mostMeetings is how many meetings and series one answer goes through.
	mostMeetings = 5000
	mostGuests   = 200
)

var (
	calendarAnswers = []string{answerOpen, answerYes, answerNo, answerMaybe}
	calendarUid     = regexp.MustCompile(`^[0-9a-f]{32}$`)
	seriesEnd       = regexp.MustCompile(`;(UNTIL|COUNT)=[^;]*`)
	zoneText        = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+\-/]{0,63}$`)
)

// planner reads and writes the calendar with the whole model. Its keys are
// those of the fields.
type planner struct {
	*Calendar
	a, full             *Engine
	meetings, people, c *Resource
	title, start, end, zone, whole, place, text, about, organizer, private, free, repeat, last,
	uid, sequence, canceled, online string
	of, user, contact, address, name, answer, answered  string
	cof, cwas, cstart, cend, cskipped, cperson, canswer string
}

func (a *Engine) planner() *planner {
	c := a.config.Calendar
	if c == nil {
		return nil
	}
	full := a.writer()
	k := func(r *Resource, name string) string { return r.field(name).Key }
	m, p, x := full.resource(c.Meetings.Resource), full.resource(c.People.Resource), full.resource(c.Changes.Resource)
	f, g, h := c.Meetings, c.People, c.Changes
	out := &planner{Calendar: c, a: a, full: full, meetings: m, people: p, c: x,
		title: k(m, f.Title), start: k(m, f.Start), end: k(m, f.End), zone: k(m, f.Zone), whole: k(m, f.Whole), place: k(m, f.Place), text: k(m, f.Text), about: k(m, f.About), organizer: k(m, f.Organizer),
		private: k(m, f.Private), free: k(m, f.Free), repeat: k(m, f.Repeat), last: k(m, f.Last), uid: k(m, f.Uid), sequence: k(m, f.Sequence), canceled: k(m, f.Canceled),
		of: k(p, g.Meeting), user: k(p, g.User), contact: k(p, g.Contact), address: k(p, g.Address), name: k(p, g.Name), answer: k(p, g.Answer), answered: k(p, g.For),
		cof: k(x, h.Meeting), cwas: k(x, h.Was), cstart: k(x, h.Start), cend: k(x, h.End), cskipped: k(x, h.Skipped), cperson: k(x, h.Person), canswer: k(x, h.Answer)}
	if f.Online != "" {
		out.online = k(m, f.Online)
	}
	return out
}

// resources lists what keeps the calendar. Kept are the lists nobody opens.
func (c *Calendar) resources() []string {
	if c == nil {
		return nil
	}
	return []string{c.Meetings.Resource, c.People.Resource}
}
func (c *Calendar) kept() []string {
	if c == nil {
		return nil
	}
	out := []string{c.Changes.Resource}
	if c.Feeds != nil {
		out = append(out, c.Feeds.Resource)
	}
	return append(out, c.Outside.resources()...)
}

func (a *Engine) checkCalendar() error {
	c := a.config.Calendar
	if c == nil {
		return nil
	}
	who := a.config.IdentityResource
	if who == "" || a.resource("calendar") != nil {
		return fmt.Errorf("a calendar needs people, and the name calendar for itself")
	}
	m, p, x := c.Meetings, c.People, c.Changes
	if e := a.checkFields("a calendar", m.Resource, []wantedField{
		{m.Title, "string", "", false, false, ""}, {m.Start, "string", "", false, false, ""}, {m.End, "string", "", false, false, ""}, {m.Zone, "string", "", false, true, ""}, {m.Whole, "boolean", "", false, false, ""},
		{m.Place, "string", "", false, true, ""}, {m.Text, "string", "", false, true, ""}, {m.About, "string", "", true, true, ""}, {m.Organizer, "integer", who, false, true, ""}, {m.Private, "boolean", "", false, false, ""}, {m.Free, "boolean", "", false, false, ""},
		{m.Repeat, "string", "", false, true, ""}, {m.Last, "string", "", false, true, ""}, {m.Uid, "string", "", false, true, ""}, {m.Sequence, "integer", "", false, false, ""}, {m.Canceled, "boolean", "", false, false, ""},
	}); e != nil {
		return e
	}
	if m.Online != "" {
		if e := a.checkFields("a calendar", m.Resource, []wantedField{{m.Online, "boolean", "", false, false, ""}}); e != nil {
			return e
		}
		if a.config.Portal == nil || a.config.Calls == nil || !slices.Contains(a.config.Calls.On, m.Resource) || c.Email == "" {
			return fmt.Errorf("calls with guests need Calls on the meetings, a Portal and the Email of the calendar")
		}
	}
	contacts := ""
	if f := a.resource(p.Resource).fieldOrNil(p.Contact); f != nil {
		contacts = f.Ref
	}
	if a.config.Mail == nil || a.config.Mail.People == nil || contacts != a.config.Mail.People.Resource {
		return fmt.Errorf("a calendar invites the people that Mail.People names")
	}
	if a.config.Lines[p.Resource].Parent != m.Resource || a.config.Lines[p.Resource].Link != p.Meeting {
		return fmt.Errorf("the people of a calendar are lines of its meetings")
	}
	if e := a.checkFields("people of a calendar", p.Resource, []wantedField{
		{p.User, "integer", who, false, true, ""}, {p.Contact, "integer", contacts, false, true, ""}, {p.Address, "string", "", false, true, "personal"}, {p.Name, "string", "", false, true, "personal"},
		{p.Answer, "string", "", false, false, ""}, {p.For, "string", "", false, true, ""},
	}); e != nil {
		return e
	}
	if e := a.checkKept("changes of a calendar", x.Resource, []wantedField{
		{x.Meeting, "integer", m.Resource, false, false, ""}, {x.Was, "string", "", false, false, ""}, {x.Start, "string", "", false, true, ""}, {x.End, "string", "", false, true, ""},
		{x.Skipped, "boolean", "", false, false, ""}, {x.Person, "integer", p.Resource, false, true, ""}, {x.Answer, "string", "", false, true, ""},
	}); e != nil {
		return e
	}
	if f := a.resource(x.Resource).field(x.Person); !f.Cleared {
		return fmt.Errorf("%s has to be cleared with the line it points at", x.Person)
	}
	for route, names := range map[string][]string{m.Resource: {m.Last, m.Uid, m.Sequence, m.Canceled}, p.Resource: {p.Answer, p.For}} {
		for _, name := range names {
			if !a.resource(route).field(name).Derived {
				return fmt.Errorf("%s follows from the calendar and has to be derived", name)
			}
		}
	}
	for route, name := range map[string]string{p.Resource: p.Answer, x.Resource: x.Answer} {
		if !slices.Equal(a.resource(route).field(name).Enum, calendarAnswers) {
			return fmt.Errorf("%s needs the values %s", name, strings.Join(calendarAnswers, ", "))
		}
	}
	if f := c.Feeds; f != nil {
		if e := a.checkKept("feeds of a calendar", f.Resource, []wantedField{{f.Person, "integer", who, false, false, ""}, {f.Hash, "string", "", false, true, ""}, {f.At, "string", "", false, false, ""}}); e != nil {
			return e
		}
		if !a.resource(f.Resource).field(f.Person).Unique {
			return fmt.Errorf("a person has one feed, so %s has to be unique", f.Person)
		}
	}
	if e := a.checkOutsideCalendars(); e != nil {
		return e
	}
	if c.Email != "" {
		f := a.resource(a.config.Mail.Emails.Resource).field(c.Email)
		if f == nil || f.Type != "string" || !f.Optional || f.Private || !f.personal() {
			return fmt.Errorf("%s has to be an optional personal text of an email", c.Email)
		}
	}
	for what, name := range map[string]string{"hours": c.Hours, "address": c.Address} {
		if name == "" {
			continue
		}
		if a.config.People == nil {
			return fmt.Errorf("the %s of a calendar need People", what)
		}
		f := a.resource(a.config.People.Resource).field(name)
		if f == nil || what == "hours" && (a.config.Clocks == nil || a.config.Clocks.Hours == nil || f.Ref != a.config.Clocks.Hours.Resource) || what == "address" && f.Type != "string" {
			return fmt.Errorf("invalid field %q for the %s of a calendar", name, what)
		}
	}
	if _, ok := a.config.Ranges[c.Away]; c.Away != "" && !ok {
		return fmt.Errorf("a calendar can show the Ranges of a list as days away, not %q", c.Away)
	}
	if c.Remind < 0 || c.Remind > 24*60 || c.Usual < 0 {
		return fmt.Errorf("a calendar reminds up to a day before")
	}
	for _, route := range c.resources() {
		if a.config.Tied[route] != "" || a.isRoom(route) {
			return fmt.Errorf("%s cannot follow another rule about who reads it", route)
		}
		if home, _ := a.circleOf(route); home != "" {
			return fmt.Errorf("%s cannot belong to a group", route)
		}
	}
	return a.checkBookingPages()
}

// checkFields checks the fields of a list by name, kind and privacy class.
func (a *Engine) checkFields(what, route string, fields []wantedField) error {
	r := a.resource(route)
	if r == nil {
		return fmt.Errorf("%s name unknown resource %q", what, route)
	}
	for _, x := range fields {
		f := r.field(x.name)
		if f == nil || f.Type != x.kind || f.Ref != x.ref || f.Any != x.any || f.Optional != x.optional || f.Managed || f.Private {
			return fmt.Errorf("invalid field %q for %s", x.name, what)
		}
		class := ""
		if f.Privacy != nil {
			class = f.Privacy.Class
		}
		if class != x.class && !(x.class == "" && class == "internal") {
			return fmt.Errorf("%s needs the privacy class %q", x.name, x.class)
		}
	}
	return nil
}

// Who reads what.

// has tells whether somebody is in a meeting.
func (c *planner) has(s *State, x Row, user int) bool {
	if user <= 0 || x == nil {
		return false
	}
	return num(x[c.organizer]) == user || slices.ContainsFunc(s.where(c.people.Route, c.of, x["id"]), func(y Row) bool { return num(y[c.user]) == user })
}

// openTo replaces the rule of a role for meetings.
func (c *planner) openTo(user int, visible map[string]func(Row) bool, scope *scoped) {
	rules := visible[c.meetings.Route]
	if rules == nil {
		return
	}
	root := &c.a.main().state
	visible[c.meetings.Route] = func(x Row) bool {
		if c.has(root, x, user) {
			return true
		}
		if x[c.private] == true {
			return false
		}
		if x[c.about] == nil {
			return rules(x)
		}
		to, id := splitRecord(x[c.about])
		return c.canBeAbout(to) && visible[to] != nil && scope.find(to, id) != nil
	}
}

// openSQL is the same rule for PostgreSQL.
func (c *planner) openSQL(a *Engine, alias, rules string, bind func(any) string) string {
	col := func(name string) string { return alias + "." + q(name) }
	f, g := c.Meetings, c.People
	me := bind(a.actor.User)
	mine := col(f.Organizer) + "=" + me + " OR EXISTS(SELECT FROM " + a.db.schema + q(c.people.Table) + " cp WHERE cp." + q(g.Meeting) + "=" + col(c.meetings.prefix()+"_id") + " AND cp." + q(g.User) + "=" + me + ")"
	return "(" + mine + " OR NOT " + col(f.Private) + " AND (" + col(f.About) + " IS NULL AND (" + cmp.Or(rules, "true") + ") OR " + a.aboutSQL(col(f.About), c.canBeAbout, bind) + "))"
}

// canBeAbout tells whether a meeting can be about this kind of record.
func (c *planner) canBeAbout(route string) bool {
	a := c.a.main()
	return a.resource(route) != nil && !a.isLine(route) && route != c.meetings.Route && a.config.Tied[route] == "" && !slices.Contains(a.internal(), route) && !a.isRoom(route) && (a.config.Calendar.Booking == nil || a.config.Calendar.Booking.Resource != route)
}

// may tells whether the caller reads a meeting.
func (c *planner) may(x Row) bool {
	a := c.a
	if x == nil {
		return false
	}
	if a.policy == nil {
		// Also an administrator sees no more of a private meeting than that
		// somebody is busy.
		return x[c.private] != true || c.has(&a.main().state, x, a.actor.User)
	}
	return a.resource(c.meetings.Route) != nil && a.state.find(c.meetings.Route, num(x["id"])) != nil
}

// steers tells whether the caller changes a meeting. Only the organizer does.
func (c *planner) steers(x Row) bool {
	return x != nil && c.a.actor.User > 0 && num(x[c.organizer]) == c.a.actor.User
}

// joinsIn tells whether the role of the caller plans meetings.
func (c *planner) joinsIn(edit bool) bool {
	return c.a.actor.User > 0 && (c.a.policy == nil || c.a.resource(c.meetings.Route) != nil && c.a.mayWrite(c.meetings.Route, edit, false))
}

// keepsCalendar keeps a meeting and its people in order, whoever saves them.
func (a *Engine) keepsCalendar(s *State, r Resource, before, x Row, create bool, action string) error {
	if a.config.Calendar == nil || s.draft != "" {
		return nil
	}
	if e := a.keepsBooking(s, r, before, x, create, action); e != nil {
		return e
	}
	c := a.planner()
	switch r.Route {
	case c.people.Route:
		return c.keepPerson(s, before, x, create, action)
	case c.meetings.Route:
		return c.keepMeeting(s, r, before, x, create, action)
	}
	return nil
}

func (c *planner) keepMeeting(s *State, r Resource, before, x Row, create bool, action string) error {
	a := c.a
	if action != keptAction && a.config.IdentityResource != "" && a.actor.User > 0 && (a.policy != nil || a.actor.Login != "" || a.actor.Role != "admin") {
		if create && x[c.organizer] == nil {
			x[c.organizer] = float64(a.actor.User)
		}
		if num(x[c.organizer]) != a.actor.User || !create && num(before[c.organizer]) != a.actor.User {
			return refused{forbidden, "Only the organizer changes a meeting"}
		}
	}
	if x[c.organizer] == nil && a.actor.User > 0 {
		x[c.organizer] = float64(a.actor.User)
	}
	if x[c.organizer] == nil {
		return fmt.Errorf("a meeting needs an organizer")
	}
	if x[c.about] != nil {
		if to, _ := splitRecord(x[c.about]); !c.canBeAbout(to) {
			return fmt.Errorf("%s: choose another kind of record", r.field(c.Meetings.About).Label)
		}
	}
	if e := c.settle(x); e != nil {
		return e
	}
	if x[c.uid] == nil {
		id := make([]byte, 16)
		rand.Read(id)
		x[c.uid] = hex.EncodeToString(id)
	}
	if x[c.sequence] == nil {
		x[c.sequence] = 0.0
	}
	if create {
		return nil
	}
	if timeOf(c, before) != timeOf(c, x) || before[c.repeat] != x[c.repeat] {
		// Days that were moved or left out stay so, where the series still has them.
		if e := c.rebase(s, before, x); e != nil {
			return e
		}
	}
	for _, key := range []string{c.title, c.start, c.end, c.zone, c.whole, c.place, c.text, c.repeat, c.canceled, c.online} {
		if before[key] != x[key] {
			x[c.sequence] = float64(num(before[c.sequence]) + 1)
			break
		}
	}
	return nil
}

// settle brings the times of a meeting into their one form.
func (c *planner) settle(x Row) error {
	if x[c.zone] == nil {
		x[c.zone] = c.a.location().String()
	}
	zone, e := calendarZone(argString(x, c.zone))
	if e != nil {
		return e
	}
	start, ok := momentOf(x[c.start])
	end, ok2 := momentOf(x[c.end])
	if !ok || !ok2 {
		return fmt.Errorf("a meeting needs a start and an end")
	}
	start, end = start.UTC().Truncate(time.Minute), end.UTC().Truncate(time.Minute)
	if x[c.whole] == true {
		zone = time.UTC
		if start.Hour()+start.Minute()+end.Hour()+end.Minute() > 0 {
			return fmt.Errorf("a meeting of whole days starts and ends at midnight")
		}
	}
	if start.Year() < earliestYear || end.Year() > latestYear {
		return fmt.Errorf("choose a day between %d and %d", earliestYear, latestYear)
	}
	long := end.Sub(start)
	if long <= 0 {
		return fmt.Errorf("a meeting ends after it starts")
	}
	if long > longestMeeting {
		return fmt.Errorf("a meeting takes up to 31 days")
	}
	delete(x, c.last)
	if text := argString(x, c.repeat); text != "" {
		r, e := readRepeat(text)
		if e != nil {
			return e
		}
		r.settle(start.In(zone))
		first, found := time.Time{}, false
		for t := range r.starts(start, zone, start) {
			first, found = t, true
			break
		}
		if !found {
			return fmt.Errorf("this series has no meeting. Choose a later last day")
		}
		start, end = first, first.Add(long)
		x[c.repeat] = r.String()
		if last, ok := r.ends(start, zone, long); ok {
			x[c.last] = last.Format(momentText)
		}
	} else {
		delete(x, c.repeat)
	}
	x[c.start], x[c.end] = start.Format(momentText), end.Format(momentText)
	return nil
}

func calendarZone(name string) (*time.Location, error) {
	if zoneText.MatchString(name) && name != "Local" {
		if zone, e := time.LoadLocation(name); e == nil {
			return zone, nil
		}
	}
	return nil, fmt.Errorf("unknown time zone %q", cut(name, 60))
}

// timeOf is what an answer was given for. It stays good when a series only
// goes on for longer or shorter.
func timeOf(c *planner, x Row) string {
	return argString(x, c.start) + " " + argString(x, c.end) + " " + seriesEnd.ReplaceAllString(argString(x, c.repeat), "")
}

func (c *planner) keepPerson(s *State, before, x Row, create bool, action string) error {
	meeting := s.find(c.meetings.Route, num(x[c.of]))
	user, contact, address := num(x[c.user]), num(x[c.contact]), strings.TrimSpace(argString(x, c.address))
	if user > 0 && (contact > 0 || address != "") || user == 0 && contact == 0 && address == "" {
		return fmt.Errorf("choose a colleague, a contact or an email address")
	}
	if user > 0 && meeting != nil && num(meeting[c.organizer]) == user {
		return fmt.Errorf("%s is in this meeting already", c.a.named(user))
	}
	if contact > 0 && (create || before[c.contact] != x[c.contact]) {
		people := c.full.config.Mail.People
		r := c.full.resource(people.Resource)
		y := s.find(people.Resource, contact)
		if y == nil {
			return missing
		}
		if own := argString(y, r.field(people.Address).Key); address == "" || address == argString(before, c.address) {
			address = own
		}
		if x[c.name] == nil {
			// Titles leave out what is personal. An invitation does not have to.
			if f := r.fieldOrNil(cmp.Or(c.full.config.Presentation[r.Route].Title, r.prefix()+"_name")); f != nil && y[f.Key] != nil {
				x[c.name] = cut(cleanLine(argString(y, f.Key)), cmp.Or(c.people.field(c.People.Name).Limit, 120))
			}
		}
	}
	if user == 0 {
		list, e := addresses(address)
		if e != nil {
			return e
		}
		if len(list) != 1 {
			return fmt.Errorf("give one email address for each guest")
		}
		x[c.address] = list[0].Address
		if x[c.name] == nil && list[0].Name != "" {
			x[c.name] = cut(list[0].Name, cmp.Or(c.people.field(c.People.Name).Limit, 120))
		}
	}
	if x[c.answer] == nil {
		x[c.answer] = answerOpen
	}
	if !create && (before[c.user] != x[c.user] || before[c.address] != x[c.address]) {
		// It is somebody else now, who has not answered.
		x[c.answer] = answerOpen
		delete(x, c.answered)
	}
	for _, y := range s.where(c.people.Route, c.of, x[c.of]) {
		if y["id"] != x["id"] && (user > 0 && num(y[c.user]) == user || user == 0 && strings.EqualFold(argString(y, c.address), argString(x, c.address))) {
			return fmt.Errorf("somebody is in this meeting twice")
		}
	}
	return nil
}

// meeting is one meeting or series, ready to lay out.
type meeting struct {
	call       string // the link of the guest who gets this
	c          *planner
	id         int
	row        Row
	start, end time.Time
	zone       *time.Location
	repeat     *recurrence
	people     []Row
	// moved holds the days of a series that differ, by when they would start.
	moved map[string]Row
	// said holds the answers to one day of a series, by day and person.
	said map[string]string
}

// occurrence is one time a meeting takes place. Was is when the series has it.
type occurrence struct {
	*meeting
	was, start, end time.Time
}

func (c *planner) meeting(x Row, people, changes []Row) *meeting {
	m := &meeting{c: c, id: num(x["id"]), row: x, people: people, zone: time.UTC}
	m.start, _ = momentOf(x[c.start])
	m.end, _ = momentOf(x[c.end])
	if x[c.whole] != true {
		if zone, e := calendarZone(argString(x, c.zone)); e == nil {
			m.zone = zone
		}
	}
	if text := argString(x, c.repeat); text != "" {
		m.repeat, _ = readRepeat(text)
	}
	for _, y := range changes {
		was := argString(y, c.cwas)
		if y[c.cperson] != nil && y[c.canswer] != nil {
			if m.said == nil {
				m.said = map[string]string{}
			}
			m.said[was+" "+strconv.Itoa(num(y[c.cperson]))] = argString(y, c.canswer)
		} else if y[c.cskipped] == true || y[c.cstart] != nil {
			if m.moved == nil {
				m.moved = map[string]Row{}
			}
			m.moved[was] = y
		}
	}
	return m
}

// load reads one meeting with everything that belongs to it.
func (c *planner) load(s *State, id int) *meeting {
	x := s.find(c.meetings.Route, id)
	if x == nil {
		return nil
	}
	return c.meeting(x, c.full.lineRows(*s, c.people.Route, id), s.where(c.c.Route, c.cof, float64(id)))
}

func (m *meeting) whole() bool    { return m.row[m.c.whole] == true }
func (m *meeting) canceled() bool { return m.row[m.c.canceled] == true }

// answerOf is what somebody said about one time of the meeting. An answer to a
// time that has changed since counts for nothing.
func (m *meeting) answerOf(p Row, was time.Time) string {
	if v := m.said[was.Format(momentText)+" "+strconv.Itoa(num(p["id"]))]; v != "" {
		return v
	}
	if argString(p, m.c.answered) != timeOf(m.c, m.row) {
		return answerOpen
	}
	return cmp.Or(argString(p, m.c.answer), answerOpen)
}

// answerFrom is the answer of a colleague. The organizer comes.
func (o occurrence) answerFrom(user int) (answer string, in bool) {
	if num(o.row[o.c.organizer]) == user {
		return answerYes, true
	}
	for _, p := range o.people {
		if num(p[o.c.user]) == user {
			return o.answerOf(p, o.was), true
		}
	}
	return "", false
}

// during lists the times a meeting takes place between two moments, in order.
func (m *meeting) during(from, to time.Time, most int) []occurrence {
	if m.canceled() {
		return nil
	}
	var out []occurrence
	add := func(was, start, end time.Time) {
		if start.Before(to) && end.After(from) {
			out = append(out, occurrence{m, was, start, end})
		}
	}
	long := m.end.Sub(m.start)
	if m.repeat == nil {
		add(m.start, m.start, m.end)
		return out
	}
	for t := range m.repeat.starts(m.start, m.zone, from.Add(-long)) {
		if !t.Before(to) || len(out) >= most {
			break
		}
		if m.moved[t.Format(momentText)] == nil {
			add(t, t, t.Add(long))
		}
	}
	for was, y := range m.moved {
		if y[m.c.cskipped] == true {
			continue
		}
		at, _ := momentOf(was)
		start, _ := momentOf(y[m.c.cstart])
		end, _ := momentOf(y[m.c.cend])
		add(at, start, end)
	}
	slices.SortFunc(out, func(x, y occurrence) int { return x.start.Compare(y.start) })
	return out
}

// at finds one time of a meeting by when the series has it.
func (m *meeting) at(was string) (occurrence, bool) {
	t, ok := momentOf(was)
	if m.repeat == nil {
		return occurrence{m, m.start, m.start, m.end}, was == "" || ok && t.Equal(m.start)
	}
	if !ok || !m.repeat.falls(m.start, m.zone, t) {
		return occurrence{}, false
	}
	if y := m.moved[t.UTC().Format(momentText)]; y != nil {
		start, _ := momentOf(y[m.c.cstart])
		end, _ := momentOf(y[m.c.cend])
		return occurrence{m, t.UTC(), start, end}, y[m.c.cskipped] != true
	}
	return occurrence{m, t.UTC(), t.UTC(), t.UTC().Add(m.end.Sub(m.start))}, true
}

// between finds the meetings and series of some people that can take place
// between two moments. Without people it finds those of everybody.
func (c *planner) between(s *State, from, to time.Time, users []int) ([]*meeting, error) {
	if to.Sub(from) > mostCalendarSpan || !to.After(from) {
		return nil, fmt.Errorf("choose a time of up to %d days", int(mostCalendarSpan.Hours()/24))
	}
	since, start, end := from.Add(-longestMeeting).Format(momentText), from.Format(momentText), to.Format(momentText)
	// A moment that is not on a whole second still finds what touches it.
	single := func(x Row) bool {
		at := argString(x, c.start)
		return x[c.repeat] == nil && at >= since && at <= end && argString(x, c.end) >= start
	}
	series := func(x Row) bool {
		return x[c.repeat] != nil && argString(x, c.start) <= end && (x[c.last] == nil || argString(x, c.last) >= start)
	}
	member := func(x Row) bool {
		return users == nil || slices.ContainsFunc(users, func(u int) bool { return c.has(s, x, u) })
	}
	found := map[int]Row{}
	use := func(x Row) {
		if x != nil && x[c.canceled] != true {
			found[num(x["id"])] = x
		}
	}
	route := c.meetings.Route
	if h := s.far(route); h != nil {
		f, g := c.Meetings, c.People
		col := func(name string) string { return "t." + q(name) }
		text := func(name string) string { return col(name) + ` COLLATE "C"` }
		who, args := "", []any{start, end}
		if users != nil {
			args = append(args, joined(users))
			// The numbers are bound once and used twice.
			list := "=ANY(string_to_array($3,',')::bigint[])"
			who = " AND (" + col(f.Organizer) + list + " OR EXISTS(SELECT FROM " + h.a.db.schema + q(c.people.Table) + " cp WHERE cp." + q(g.Meeting) + "=" + h.id() + " AND cp." + q(g.User) + list + "))"
		}
		limit := " LIMIT " + strconv.Itoa(mostMeetings+1)
		since := "'" + since + "'" // written by this program
		one := h.read(col(f.Repeat)+" IS NULL AND NOT "+col(f.Canceled)+" AND "+text(f.Start)+">="+since+" AND "+text(f.Start)+"<=$2 AND "+text(f.End)+">=$1"+who+limit, args...)
		many := h.read(col(f.Repeat)+" IS NOT NULL AND NOT "+col(f.Canceled)+" AND "+text(f.Start)+"<=$2 AND ("+col(f.Last)+" IS NULL OR "+text(f.Last)+">=$1)"+who+limit, args...)
		for _, x := range s.corrected(route, slices.Concat(one, many), func(x Row) bool { return (single(x) || series(x)) && member(x) }) {
			use(x)
		}
	} else {
		for _, x := range s.all(route) {
			if (single(x) || series(x)) && member(x) {
				use(x)
			}
		}
	}
	// A day that was moved can lie outside its series.
	changed := func(x Row) bool {
		return x[c.cstart] != nil && argString(x, c.cstart) <= end && argString(x, c.cend) >= start
	}
	var moved []Row
	if h := s.far(c.c.Route); h != nil {
		moved = s.corrected(c.c.Route, h.read("t."+q(c.Changes.Start)+` COLLATE "C">='`+since+`' AND t.`+q(c.Changes.Start)+` COLLATE "C"<=$2 AND t.`+q(c.Changes.End)+` COLLATE "C">=$1 LIMIT `+strconv.Itoa(4*mostMeetings), start, end), changed)
	} else {
		moved = s.all(c.c.Route)
	}
	for _, y := range moved {
		if id := num(y[c.cof]); changed(y) && found[id] == nil {
			if x := s.find(route, id); member(x) {
				use(x)
			}
		}
	}
	if len(found) > mostMeetings {
		return nil, fmt.Errorf("there are more than %d meetings. Choose fewer people or a shorter time", mostMeetings)
	}
	ids := slices.Sorted(maps.Keys(found))
	people, changes := c.grouped(s, c.people, c.of, ids), c.grouped(s, c.c, c.cof, ids)
	out := make([]*meeting, len(ids))
	for i, id := range ids {
		out[i] = c.meeting(found[id], people[id], changes[id])
	}
	return out, nil
}

// grouped reads the records that belong to some meetings, all at once.
func (c *planner) grouped(s *State, r *Resource, key string, ids []int) map[int][]Row {
	out := map[int][]Row{}
	if h := s.far(r.Route); h != nil && len(ids) > 0 {
		wanted := map[int]bool{}
		for _, id := range ids {
			wanted[id] = true
		}
		rows := h.read("t."+q(h.byKey(key).Name)+"=ANY(string_to_array($1,',')::bigint[]) ORDER BY "+h.id(), joined(ids))
		for _, x := range s.corrected(r.Route, rows, func(x Row) bool { return wanted[num(x[key])] }) {
			out[num(x[key])] = append(out[num(x[key])], x)
		}
		return out
	}
	for _, id := range ids {
		if list := s.where(r.Route, key, float64(id)); len(list) > 0 {
			out[id] = list
		}
	}
	return out
}

// taking lists what takes place between two moments, in order.
func (c *planner) taking(s *State, from, to time.Time, users []int) ([]occurrence, error) {
	list, e := c.between(s, from, to, users)
	if e != nil {
		return nil, e
	}
	var out []occurrence
	for _, m := range list {
		out = append(out, m.during(from, to, mostOccurrences)...)
		if len(out) > mostOccurrences {
			return nil, fmt.Errorf("there are more than %d meetings. Choose fewer people or a shorter time", mostOccurrences)
		}
	}
	byTime(out)
	return out, nil
}

// calendarIndexes find the meetings of a week among very many.
func (a *Engine) calendarIndexes(r Resource) (out [][2]string) {
	c := a.config.Calendar
	if c == nil {
		return nil
	}
	switch r.Route {
	case c.Meetings.Resource:
		m := c.Meetings
		return [][2]string{
			{"when_" + r.Table, " (" + q(m.Start) + ` COLLATE "C") WHERE ` + q(m.Repeat) + " IS NULL"},
			{"last_" + r.Table, " (" + q(m.Last) + ` COLLATE "C") WHERE ` + q(m.Repeat) + " IS NOT NULL"},
			{"who_" + r.Table, " (" + q(m.Organizer) + "," + q(m.Start) + ` COLLATE "C")`},
			{"about_" + r.Table, " (" + q(m.About) + "," + q(m.Start) + ` COLLATE "C") WHERE ` + q(m.About) + " IS NOT NULL"},
		}
	case c.Changes.Resource:
		return [][2]string{{"when_" + r.Table, " (" + q(c.Changes.Start) + ` COLLATE "C") WHERE ` + q(c.Changes.Start) + " IS NOT NULL"}}
	}
	return nil
}
