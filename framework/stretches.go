package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// A Stretch is a record that covers hours of a person on a day, such as a
// shift that is planned or the time somebody was clocked in. People read and
// write it by the clock on the wall, and the application keeps the moments
// next to it, so that hours come out right on a day when the clocks change.
// Two stretches in the view Open cannot cover the same time of one person.
type Stretch struct {
	Label string
	// Person links to a user. Without one, the stretch is still free.
	Person string
	// Day, From and To are the day and the times of the clock. A stretch that
	// ends before it starts ends on the next day.
	Day, From, To string
	// Start and End are the same as moments. An action can set them to now,
	// and the day and the times follow. One without an end still runs.
	Start, End string
	// Break is a number of minutes that does not count, and Hours what is left.
	Break string `json:"Break,omitempty"`
	Hours string
	Open  string
	// Most is how many hours a stretch can take. A clock that ran longer was
	// probably forgotten, and Refusal says so in the words of the screen.
	Most    float64 `json:"Most,omitempty"`
	Refusal string  `json:"Refusal,omitempty"`
	// Roster is for stretches that are planned ahead for a team.
	Roster *Roster `json:"Roster,omitempty"`
	// Door is for a clock that several people use from one device.
	Door *Door `json:"Door,omitempty"`
}

// A Roster plans the stretches of a team week by week.
type Roster struct {
	// Team links to the group of a circle, and only its members can be planned.
	Team string
	// Draft is the view of what is not published yet, and Shared of what is.
	// Publish is the action between the two.
	Draft, Shared, Publish string
	// Changed is a yes or no that turns yes when somebody else changes a shared
	// stretch. An action of the person turns it off.
	Changed string `json:"Changed,omitempty"`
	// Away names ranges of days, such as leave. Nobody is planned on those.
	Away string `json:"Away,omitempty"`
	// Rest is how many hours belong between two stretches of a person. Less is
	// allowed, and the page says so.
	Rest  float64    `json:"Rest,omitempty"`
	Swaps *SwapRules `json:"Swaps,omitempty"`
}

// SwapRules let people hand a stretch to each other, or exchange two.
type SwapRules struct {
	Resource string
	// Of is the stretch that somebody gives away, and Back an optional one they
	// get for it. From and To are the two people.
	Of, Back, From, To string
	// State says where it stands. In Done the stretches change hands. One in the
	// view Open becomes Lapsed when a stretch in it changes.
	State, Open, Done, Lapsed string
}

const (
	swapAction    = "@swap"
	mostCopies    = 12
	longestBreak  = 24 * 60
	mostRosterDay = 500
)

func (a *Engine) checkStretches() error {
	doors := 0
	for route, g := range a.config.Stretches {
		r := a.resource(route)
		bad := func(what string) error { return fmt.Errorf("the hours of %s need %s", route, what) }
		if r == nil || a.isLine(route) || g.Label == "" || g.Most < 0 || g.Most > 48 {
			return bad("a label, and 48 hours at most")
		}
		if f := r.field(g.Person); f == nil || f.Ref == "" || f.Ref != a.config.IdentityResource || f.protected() {
			return bad("a link to a user")
		}
		if f := r.field(g.Day); f == nil || f.Type != "date" || f.Optional || f.protected() {
			return bad("a day")
		}
		for _, name := range []string{g.From, g.To} {
			if f := r.field(name); f == nil || f.Type != "string" || f.Pattern == "" || f.Formula != "" || f.protected() {
				return bad("times with a pattern")
			}
		}
		for _, name := range []string{g.Start, g.End} {
			if f := r.field(name); f == nil || f.Type != "string" || !f.Derived || !f.Optional || f.Formula != "" || f.protected() {
				return bad("derived moments")
			}
		}
		if f := r.field(g.Hours); f == nil || f.Type != "number" || !f.Derived || f.Formula != "" || f.From != "" || f.Follows != "" {
			return bad("a derived number of hours")
		}
		if f := r.field(g.Break); g.Break != "" && (!numeric(f) || f.protected()) {
			return bad("a number of minutes for the break")
		}
		if !a.steady(route, g.Open) {
			return bad("a view of what counts that does not change with the day")
		}
		if g.Door != nil {
			if doors++; doors > 1 {
				return bad("no second clock at the door")
			}
			if e := a.checkDoor(route, r, g.Door); e != nil {
				return e
			}
		}
		if g.Roster == nil {
			continue
		}
		if e := a.checkRoster(route, r, g); e != nil {
			return e
		}
	}
	return nil
}

func (a *Engine) checkRoster(route string, r *Resource, g Stretch) error {
	p := g.Roster
	bad := func(what string) error { return fmt.Errorf("the roster of %s needs %s", route, what) }
	home, link := a.circleOf(route)
	if f := r.field(p.Team); f == nil || home == "" || link != p.Team || f.Optional {
		return bad("a team that is a circle")
	}
	if f := r.field(g.Person); !f.Optional {
		return bad("a person that can be left open")
	}
	if !a.steady(route, p.Draft) || !a.steady(route, p.Shared) {
		return bad("views of what is a draft and what is shared")
	}
	if d, ok := a.config.Actions[p.Publish]; !ok || d.Resource != route || !d.follows() || len(d.Inputs) > 0 {
		return bad("an action that publishes without a question")
	}
	if f := r.field(p.Changed); p.Changed != "" && (f == nil || f.Type != "boolean" || !f.Derived) {
		return bad("a derived yes or no for changes")
	}
	if _, ok := a.config.Ranges[p.Away]; p.Away != "" && !ok {
		return bad("known days away")
	}
	if p.Rest < 0 || p.Rest > 24 {
		return bad("a rest of a day at most")
	}
	w := p.Swaps
	if w == nil {
		return nil
	}
	t := a.resource(w.Resource)
	if t == nil || a.isLine(w.Resource) || w.Resource == route {
		return bad("a list of swaps")
	}
	for i, name := range []string{w.Of, w.Back} {
		if f := t.field(name); f == nil || f.Ref != route || f.Optional != (i == 1) || f.protected() {
			return bad("swaps of one stretch, for another one if they like")
		}
	}
	for i, name := range []string{w.From, w.To} {
		if f := t.field(name); f == nil || f.Ref != a.config.IdentityResource || f.Optional != (i == 1) || f.protected() {
			return bad("swaps between two people")
		}
	}
	if f := t.field(w.State); f == nil || !slices.Contains(f.Enum, w.Done) || !slices.Contains(f.Enum, w.Lapsed) || w.Done == w.Lapsed || !a.steady(w.Resource, w.Open) {
		return bad("states for swaps that are open, done and lapsed")
	}
	return nil
}

type stretchKeys struct {
	Stretch
	person, day, from, to, start, end, pause, hours string
}

func (a *Engine) stretchOf(r *Resource) (k stretchKeys, ok bool) {
	if k.Stretch, ok = a.config.Stretches[r.Route]; !ok {
		return k, false
	}
	key := func(name string) string {
		if f := r.field(name); f != nil {
			return f.Key
		}
		return ""
	}
	g := k.Stretch
	k.person, k.day, k.from, k.to, k.start, k.end, k.pause, k.hours = key(g.Person), key(g.Day), key(g.From), key(g.To), key(g.Start), key(g.End), key(g.Break), key(g.Hours)
	return k, true
}

func wallClock(t time.Time) string { return t.Format("15:04") }

// atClock is a time of the clock on a day.
func atClock(day time.Time, text string, zone *time.Location) (time.Time, bool) {
	t, e := time.Parse("15:04", text)
	if e != nil {
		return time.Time{}, false
	}
	return wallTime(zone, day.Year(), day.Month(), day.Day(), t.Hour(), t.Minute(), 0), true
}

// readClock takes the day and the times from moments that an action set. It
// comes first, because other fields follow from the day.
func (a *Engine) readClock(r Resource, before, x Row) {
	k, ok := a.stretchOf(&r)
	if !ok || before[k.start] == x[k.start] && before[k.end] == x[k.end] {
		return
	}
	zone := a.location()
	if start, ok := momentOf(x[k.start]); ok {
		start = start.Truncate(time.Minute)
		x[k.start], x[k.day], x[k.from] = start.UTC().Format(time.RFC3339), dayText(start.In(zone)), wallClock(start.In(zone))
	}
	delete(x, k.to)
	if end, ok := momentOf(x[k.end]); ok {
		end = end.Truncate(time.Minute)
		x[k.end], x[k.to] = end.UTC().Format(time.RFC3339), wallClock(end.In(zone))
	}
}

// countHours sets the moments of a stretch and the hours between them.
func (a *Engine) countHours(s *State, r Resource, before, x Row) error {
	k, ok := a.stretchOf(&r)
	if !ok {
		return nil
	}
	clocked := before[k.start] != x[k.start] || before[k.end] != x[k.end]
	written := x[k.start] == nil || slices.ContainsFunc([]string{k.day, k.from, k.to}, func(key string) bool { return before[key] != x[key] })
	if !clocked && !written && before[k.pause] == x[k.pause] && x[k.hours] != nil {
		return nil
	}
	x[k.hours] = 0.0
	if !clocked && written {
		delete(x, k.start)
		delete(x, k.end)
		day, known := dated(x[k.day])
		start, begins := atClock(day, argString(x, k.from), a.location())
		if !known || !begins {
			if s.trial {
				return nil
			}
			return fmt.Errorf("%s is missing", r.field(k.From).Label)
		}
		x[k.start] = start.UTC().Format(time.RFC3339)
		if end, ends := atClock(day, argString(x, k.to), a.location()); ends {
			if !end.After(start) {
				end, _ = atClock(day.AddDate(0, 0, 1), argString(x, k.to), a.location())
			}
			if argString(x, k.to) == argString(x, k.from) {
				return fmt.Errorf("%s and %s are the same", r.field(k.From).Label, strings.ToLower(r.field(k.To).Label))
			}
			x[k.end] = end.UTC().Format(time.RFC3339)
		}
	}
	start, begun := momentOf(x[k.start])
	end, ended := momentOf(x[k.end])
	if !begun || !ended {
		return nil
	}
	if end.Before(start) {
		return fmt.Errorf("%s cannot be before %s", r.field(k.To).Label, strings.ToLower(r.field(k.From).Label))
	}
	n := end.Sub(start)
	if k.Most > 0 && n.Hours() > k.Most {
		return fmt.Errorf("%s", cmp.Or(k.Refusal, fmt.Sprintf("This takes %s hours, and %s is the most", plain(hoursOf(n)), plain(k.Most))))
	}
	if pause, _ := x[k.pause].(float64); k.pause != "" && pause > 0 {
		if n -= time.Duration(min(pause, longestBreak) * float64(time.Minute)); n < 0 {
			return fmt.Errorf("%s is longer than the time from %s to %s", r.field(k.Break).Label, argString(x, k.from), argString(x, k.to))
		}
	}
	x[k.hours] = tidy(hoursOf(n))
	return nil
}

// span is what a stretch covers. One that still runs has no end.
func (k stretchKeys) span(x Row) (start, end time.Time, ok bool) {
	start, ok = momentOf(x[k.start])
	end, _ = momentOf(x[k.end])
	return start, end, ok
}

// meeting lists the stretches of the same person that can touch the time of x.
// Moments are texts in UTC, so they compare as they are.
func (k stretchKeys) meeting(s *State, r Resource, x Row) []Row {
	begins, ends := argString(x, k.start), argString(x, k.end)
	at := func(name string) string { return "coalesce(t." + q(r.field(name).Name) + `,'') COLLATE "C"` }
	return s.narrowed(r.Route, k.person, x[k.person], func(y Row) bool {
		from, to := argString(y, k.start), argString(y, k.end)
		return (to == "" || to > begins) && (ends == "" || from < ends)
	}, "("+at(k.End)+"='' OR "+at(k.End)+">$2) AND ($3='' OR "+at(k.Start)+"<$3)", begins, ends)
}

// planned lists the stretches on some days that link to a person or a team.
func (k stretchKeys) planned(s *State, r *Resource, key string, id int, first, last string) []Row {
	day := "t." + q(r.field(k.Day).Name)
	return s.narrowed(r.Route, key, float64(id), func(x Row) bool {
		on := argString(x, k.day)
		return on >= first && on <= last
	}, day+">=$2::text::date AND "+day+"<=$3::text::date", first, last)
}

// clash says why a person cannot have a stretch: another one at that time, a
// team they are not in, or a day away.
func (a *Engine) clash(s *State, r Resource, k stretchKeys, x Row) error {
	start, end, ok := k.span(x)
	if !ok || x[k.person] == nil {
		return nil
	}
	open := a.inView(&r, k.Open)
	for _, y := range k.meeting(s, r, x) {
		from, to, ok := k.span(y)
		if !ok || y["id"] == x["id"] || !open(y) || !end.IsZero() && !from.Before(end) || !to.IsZero() && !start.Before(to) {
			continue
		}
		if to.IsZero() {
			return fmt.Errorf("%s from %s on %s still runs", strings.ToLower(k.Label), argString(y, k.from), readableDay(argString(y, k.day)))
		}
		return fmt.Errorf("there is one from %s to %s on %s already", argString(y, k.from), argString(y, k.to), readableDay(argString(y, k.day)))
	}
	if k.Roster == nil {
		return nil
	}
	user := num(x[k.person])
	who := a.recordTitle(*a.resource(a.config.IdentityResource), s.find(a.config.IdentityResource, user))
	home, link := a.circleOf(r.Route)
	if !a.member(s, home, num(x[r.field(link).Key]), user) {
		return fmt.Errorf("%s is not in this team", who)
	}
	if a.awayAllDay(s, k.Roster.Away, user, argString(x, k.day)) {
		return fmt.Errorf("%s is away on %s", who, readableDay(argString(x, k.day)))
	}
	return nil
}

// awayAllDay tells whether somebody has the whole day off. Who works half of it
// can still be planned.
func (a *Engine) awayAllDay(s *State, route string, user int, day string) bool {
	g, ok := a.config.Ranges[route]
	p := a.config.People
	if !ok || p == nil {
		return false
	}
	main := a.main()
	r, people := main.resource(route), main.resource(p.Resource)
	public := main.inView(r, g.Public)
	for _, person := range s.where(p.Resource, people.field(p.User).Key, float64(user)) {
		for _, y := range s.where(route, r.field(g.Person).Key, person["id"]) {
			if public(y) && main.part(*r, g, y, day) == 1 {
				return true
			}
		}
	}
	return false
}

// apartHours refuses a second stretch at the same time, once the record itself
// is complete.
func (a *Engine) apartHours(s *State, r Resource, before, x Row, create bool, action string) error {
	k, ok := a.stretchOf(&r)
	if !ok {
		return nil
	}
	open := a.inView(&r, k.Open)
	moved := create || k.moved(before, x)
	if !open(x) || !moved && open(before) {
		return nil
	}
	if e := a.clash(s, r, k, x); e != nil {
		return e
	}
	if p := k.Roster; p != nil && p.Changed != "" {
		shared, key := a.inView(&r, p.Shared), r.field(p.Changed).Key
		if shared(x) && shared(before) && !create {
			x[key] = action != swapAction && x[k.person] != nil && num(x[k.person]) != a.actor.User
		}
	}
	return nil
}
func (k stretchKeys) moved(before, x Row) bool {
	return slices.ContainsFunc([]string{k.person, k.start, k.end}, func(key string) bool { return before[key] != x[key] })
}

// swaps keeps what people hand to each other in line with the roster. It runs
// after a stretch or a swap was saved.
func (a *Engine) swaps(s *State, r Resource, before, x Row, create bool, action string) error {
	for _, route := range sortedKeys(a.config.Stretches) {
		p := a.config.Stretches[route].Roster
		if p == nil || p.Swaps == nil || action == swapAction {
			continue
		}
		w := p.Swaps
		if r.Route == route && !create {
			k, _ := a.stretchOf(&r)
			if !k.moved(before, x) && a.inView(&r, p.Shared)(x) {
				continue
			}
			if e := a.lapse(s, w, x["id"]); e != nil {
				return e
			}
		}
		if r.Route == w.Resource {
			if e := a.changeHands(s, r, *a.resource(route), w, before, x, create); e != nil {
				return e
			}
		}
	}
	return nil
}

// lapse ends the open swaps about a stretch, since it is no longer the one that
// was offered.
func (a *Engine) lapse(s *State, w *SwapRules, id any) error {
	t := *a.resource(w.Resource)
	open := a.inView(&t, w.Open)
	for _, name := range []string{w.Of, w.Back} {
		for _, y := range s.where(w.Resource, t.field(name).Key, id) {
			if !open(y) {
				continue
			}
			if _, e := a.applyOperation(s, t, num(y["id"]), Row{t.prefix() + "_version": y["version"], w.State: w.Lapsed}, false, swapAction); e != nil {
				return e
			}
		}
	}
	return nil
}

// changeHands checks what somebody offers or takes, and gives the stretches to the
// other person when it is done.
func (a *Engine) changeHands(s *State, r, of Resource, w *SwapRules, before, x Row, create bool) error {
	state := r.field(w.State).Key
	done := x[state] == w.Done && before[state] != w.Done
	if !done && !create && !a.inView(&r, w.Open)(x) {
		return nil
	}
	k, _ := a.stretchOf(&of)
	shared := a.inView(&of, k.Roster.Shared)
	from, to := x[r.field(w.From).Key], x[r.field(w.To).Key]
	give := s.find(of.Route, num(x[r.field(w.Of).Key]))
	var back Row
	if id := num(x[r.field(w.Back).Key]); id > 0 {
		if back = s.find(of.Route, id); back == nil {
			return missing
		}
	}
	label := strings.ToLower(k.Label)
	if give == nil || !shared(give) || from == nil || give[k.person] != from {
		return fmt.Errorf("this %s is no longer the same. Ask again", label)
	}
	if from == to {
		return fmt.Errorf("choose somebody else")
	}
	if asked := before[r.field(w.To).Key]; !create && asked != nil && asked != to {
		return fmt.Errorf("this was asked of somebody else")
	}
	if back != nil && (!shared(back) || to == nil || back[k.person] != to) {
		return fmt.Errorf("the %s in return has to be one of the person you ask", label)
	}
	now := a.now().Format(time.RFC3339)
	for _, y := range []Row{give, back} {
		if y != nil && argString(y, k.start) <= now {
			return fmt.Errorf("a %s that has begun cannot change hands", label)
		}
	}
	home, link := a.circleOf(of.Route)
	if to != nil && !a.member(s, home, num(give[of.field(link).Key]), num(to)) {
		return fmt.Errorf("%s is not in this team", a.recordTitle(*a.resource(a.config.IdentityResource), s.find(a.config.IdentityResource, num(to))))
	}
	if to != nil && !done {
		// Whoever asks does not hear what the other person cannot show.
		for _, one := range []struct {
			x    Row
			user any
		}{{give, to}, {back, from}} {
			if one.x == nil {
				continue
			}
			y := maps.Clone(one.x)
			if y[k.person] = one.user; a.lacksProof(s, of, y) != "" {
				return fmt.Errorf("%s cannot take this %s", a.userTitle(s, num(one.user)), label)
			}
		}
	}
	if !done {
		return nil
	}
	if to == nil {
		return fmt.Errorf("nobody takes this %s yet", label)
	}
	hand := func(id any, person any) error {
		y := s.find(of.Route, num(id))
		_, e := a.applyOperation(s, of, num(id), Row{of.prefix() + "_version": y["version"], k.Person: person}, false, swapAction)
		return e
	}
	// The first one is nobody's for a moment, so that two at the same time can
	// change places.
	if back != nil {
		if e := hand(give["id"], nil); e != nil {
			return e
		}
		if e := hand(back["id"], from); e != nil {
			return e
		}
	}
	if e := hand(give["id"], to); e != nil {
		return e
	}
	// Whoever was asked as well is too late.
	for _, y := range []Row{give, back} {
		if y != nil {
			if e := a.lapse(s, w, y["id"]); e != nil {
				return e
			}
		}
	}
	return nil
}

// plansFor tells whether the caller may plan for a team.
func (a *Engine) plansFor(route string, team int) bool {
	if !a.mayWrite(route, false, a.policy == nil) || !a.mayWrite(route, true, a.policy == nil) {
		return false
	}
	main := a.main()
	r := main.resource(route)
	k, bound := a.config.Keepers[route]
	x := Row{r.field(a.config.Stretches[route].Roster.Team).Key: float64(team)}
	if f := r.field(k.Person); bound && f != nil && f.Follows != "" {
		x[f.Key] = main.copied(main.state, *r, f.Follows, x)
	}
	return a.mayKeep(&main.state, route, x)
}

// roster lays out the week of a team around a day: a line for each member with
// a cell per day, and the stretches that nobody has yet.
func (a *Engine) roster(route string, team any, day string) (Row, error) {
	r := a.resource(route)
	if _, planned := a.config.Stretches[route]; planned && r == nil {
		return nil, nil // a role that does not see them
	}
	if r == nil || a.config.Stretches[route].Roster == nil {
		return nil, fmt.Errorf("%s has no roster", route)
	}
	k, _ := a.stretchOf(r)
	p, group := k.Roster, idIn(team)
	if _, ok := dated(day); !ok {
		day = a.day(0)
	}
	start := weekOf(day)
	first, _ := dated(start)
	at := func(n int) string { return dayText(first.AddDate(0, 0, n)) }
	out := Row{"team": group, "start": start, "end": at(6), "before": at(-7), "next": at(7), "current": start == weekOf(a.day(0)), "plans": group > 0 && a.plansFor(route, group), "drafts": 0, "hours": 0.0}
	home, link := a.circleOf(route)
	days := make([]Row, 7)
	for i := range days {
		d := first.AddDate(0, 0, i)
		days[i] = Row{"date": at(i), "name": a.when(d, "Mon"), "number": d.Day(), "today": at(i) == a.day(0), "rest": i > 4, "hours": 0.0, "count": 0}
	}
	out["days"] = days
	if group < 1 || a.state.find(home, group) == nil {
		out["people"], out["free"] = []Row{}, []Row{}
		return out, nil
	}
	draft := a.inView(r, p.Draft)
	open := a.inView(r, k.Open)
	shifts := map[int][]Row{}
	for _, x := range orderBy(k.planned(&a.state, r, r.field(link).Key, group, at(0), at(6)), k.start) {
		if open(x) {
			shifts[num(x[k.person])] = append(shifts[num(x[k.person])], x)
		}
	}
	main, c := a.main(), a.config.Circles[home]
	members, users := main.resource(c.Members), a.resource(a.config.IdentityResource)
	var ids []int
	for _, x := range main.state.where(c.Members, members.field(c.Of).Key, float64(group)) {
		if user := num(x[members.field(c.Who).Key]); c.belongs(members, x) || len(shifts[user]) > 0 {
			ids = append(ids, user)
		}
	}
	for user := range maps.Keys(shifts) {
		if user > 0 && !slices.Contains(ids, user) {
			ids = append(ids, user)
		}
	}
	line := func(user int) Row {
		cells, sum := make([]Row, 7), 0.0
		for i := range cells {
			cells[i] = Row{"date": at(i), "today": days[i]["today"], "rest": days[i]["rest"], "away": user > 0 && a.awayAllDay(&main.state, p.Away, user, at(i)), "shifts": []Row{}}
		}
		var all []Row
		if user > 0 {
			// Work for another team counts for the rest in between as well.
			all = orderBy(slices.DeleteFunc(k.planned(&a.state, r, k.person, user, at(-2), at(8)), func(x Row) bool { return !open(x) }), k.start)
		}
		for _, x := range shifts[user] {
			on, _ := dated(x[k.day])
			i := int(on.Sub(first).Hours() / 24)
			y := a.context(*r, x, 0)
			y["draft"], y["tight"] = draft(x), a.tight(k, all, x)
			if y["lacks"] = ""; user > 0 && (out["plans"] == true || user == a.actor.User) {
				y["lacks"] = main.lacksProof(&main.state, *main.resource(route), main.state.find(route, num(x["id"])))
			}
			if draft(x) {
				out["drafts"] = out["drafts"].(int) + 1
			}
			cells[i]["shifts"] = append(cells[i]["shifts"].([]Row), y)
			n, _ := x[k.hours].(float64)
			sum += n
			days[i]["hours"] = tidy(days[i]["hours"].(float64) + n)
			days[i]["count"] = days[i]["count"].(int) + 1
		}
		out["hours"] = tidy(out["hours"].(float64) + sum)
		return Row{"id": user, "days": cells, "hours": tidy(sum), "mine": user > 0 && user == a.actor.User}
	}
	people := []Row{}
	for _, user := range ids {
		x := line(user)
		if x["name"] = ""; users != nil {
			x["name"] = a.recordTitle(*users, main.state.find(users.Route, user))
		}
		people = append(people, x)
	}
	slices.SortStableFunc(people, func(x, y Row) int { return strings.Compare(fmt.Sprint(x["name"]), fmt.Sprint(y["name"])) })
	out["people"], out["free"] = people, []Row{line(0)}
	return out, nil
}

// tight is how many hours of rest somebody has before a stretch when that is
// less than it should be, and nothing otherwise.
func (a *Engine) tight(k stretchKeys, all []Row, x Row) any {
	start, _, ok := k.span(x)
	if !ok || k.Roster.Rest == 0 {
		return nil
	}
	var last time.Time
	for _, y := range all {
		if _, end, ok := k.span(y); ok && y["id"] != x["id"] && !end.IsZero() && !end.After(start) && end.After(last) {
			last = end
		}
	}
	// Two parts of one day have a pause between them, and no night.
	if last.IsZero() || dayText(last.In(a.location())) == dayText(start.In(a.location())) || start.Sub(last).Hours() >= k.Roster.Rest {
		return nil
	}
	return tidy(hoursOf(start.Sub(last)))
}

// hasHours tells whether a record has to be saved with others in mind.
func (a *Engine) hasHours(route string) bool {
	if a.config.Stretches[route].Label != "" {
		return true
	}
	for _, g := range a.config.Stretches {
		if g.Roster != nil && g.Roster.Swaps != nil && g.Roster.Swaps.Resource == route {
			return true
		}
	}
	return false
}
