package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// A Load puts the hours of open work next to the hours people have for it, week
// by week. Nothing is saved: leave, shifts, holidays and the work itself are
// read each time, so the plan is right after every change.
type Load struct {
	Label string
	// Work holds records with a Plan. Person links to the user who does it,
	// Planned is how many hours it takes and Spent how many are done.
	Work, Person, Planned string
	Spent                 string `json:"Spent,omitempty"`
	// Scope is the view of work that is still to do, and Free the part of it
	// that nobody has taken.
	Scope string
	Free  string `json:"Free,omitempty"`
	// Hours is what somebody works in a week, on the days of Calendar, between
	// the days Since and Until. Present is the view of people on the plan. All
	// of these are fields of the people.
	Hours    string
	Calendar string `json:"Calendar,omitempty"`
	Since    string `json:"Since,omitempty"`
	Until    string `json:"Until,omitempty"`
	Present  string `json:"Present,omitempty"`
	// Away is a Range that takes days off, and Shifts names Stretches with a
	// roster whose shared hours are taken as well.
	Away   string   `json:"Away,omitempty"`
	Shifts []string `json:"Shifts,omitempty"`
	// Group is a circle to choose people by, and Lead the field with the user
	// who leads it. Roles see everybody. Others see themselves, the people below
	// them and the members of groups they lead.
	Group string   `json:"Group,omitempty"`
	Lead  string   `json:"Lead,omitempty"`
	Roles []string `json:"Roles,omitempty"`
}

func (a *Engine) checkLoads() error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Loads)) {
		c := a.config.Loads[name]
		bad := func(why string) error { return fmt.Errorf("load %s needs %s", name, why) }
		work, p := a.resource(c.Work), a.config.People
		if !ident.MatchString(name) || c.Label == "" || work == nil || p == nil {
			return bad("a label, work and people")
		}
		if _, ok := a.config.Plans[c.Work]; !ok {
			return bad("a plan for " + c.Work)
		}
		if f := work.field(c.Person); f == nil || f.Ref != a.config.IdentityResource || f.protected() {
			return bad("work with a user")
		}
		if !countable(work.field(c.Planned)) || c.Spent != "" && !countable(work.field(c.Spent)) {
			return bad("work with hours")
		}
		if a.config.Views[c.Work][c.Scope] == nil || c.Free != "" && a.config.Views[c.Work][c.Free] == nil {
			return bad("a view of open work")
		}
		who := a.resource(p.Resource)
		if !countable(who.field(c.Hours)) || c.Present != "" && a.config.Views[who.Route][c.Present] == nil {
			return bad("people with hours a week")
		}
		if f := who.field(c.Calendar); c.Calendar != "" && (a.config.Clocks == nil || a.config.Clocks.Hours == nil || f == nil || f.Ref != a.config.Clocks.Hours.Resource) {
			return bad("a link to opening hours")
		}
		for _, key := range []string{c.Since, c.Until} {
			if f := who.field(key); key != "" && (f == nil || f.Type != "date" || f.protected()) {
				return bad("dates for the first and the last day")
			}
		}
		if _, ok := a.config.Ranges[c.Away]; c.Away != "" && !ok {
			return bad("days away that are a range")
		}
		for _, route := range c.Shifts {
			if a.config.Stretches[route].Roster == nil {
				return bad("shifts with a roster")
			}
		}
		if _, ok := a.config.Circles[c.Group]; c.Group != "" && !ok {
			return bad("a group with members")
		}
		if f := a.resource(c.Group); c.Lead != "" && (f == nil || f.field(c.Lead) == nil || f.field(c.Lead).Ref != a.config.IdentityResource) {
			return bad("a user who leads the group")
		}
		for _, role := range c.Roles {
			if _, ok := a.config.Policies[role]; !ok {
				return bad("roles that exist")
			}
		}
	}
	return nil
}

// diary knows how many hours somebody has left for work on any day.
type diary struct {
	open        openings
	day         float64 // hours on a working day
	since       string
	until       string
	today       string
	away, shift map[string]float64
	weeks       map[string][7]float64
}

// week gives the free hours of the seven days from a Monday. Hours of a shift
// that do not fit in the day itself, such as on a Saturday, come off the other
// days: nobody is planned for more than the week has.
func (d *diary) week(start string) [7]float64 {
	if out, ok := d.weeks[start]; ok {
		return out
	}
	var out [7]float64
	first, _ := dated(start)
	over, sum := 0.0, 0.0
	for i := range out {
		t := first.AddDate(0, 0, i)
		on := dayText(t)
		if on >= d.since && (d.until == "" || on <= d.until) && d.open.workday(t) {
			out[i] = d.day * (1 - min(1, d.away[on]))
		}
		left := out[i] - d.shift[on]
		if left < 0 {
			over -= left
		}
		out[i] = max(0, left)
		sum += out[i]
	}
	for i := range out {
		if sum > 0 && over > 0 {
			out[i] *= max(0, 1-over/sum)
		}
		if dayText(first.AddDate(0, 0, i)) < d.today {
			out[i] = 0
		}
	}
	d.weeks[start] = out
	return out
}
func (d *diary) on(t time.Time) float64 {
	return d.week(weekOf(dayText(t)))[(int(t.Weekday())+6)%7]
}

// spread divides hours over the days from one day until another, by the time
// there is on each. Without any time they all fall on the last day, so that the
// week shows as too full. Work that is late is for the next working day.
func (d *diary) spread(hours float64, from, until string) map[string]float64 {
	now, _ := dated(d.today)
	first, ok1 := dated(max(from, d.today))
	last, ok2 := dated(until)
	if !ok1 || !ok2 {
		return nil
	}
	if last.Before(now) {
		first = now
		for range 60 {
			if d.on(first) > 0 {
				break
			}
			first = first.AddDate(0, 0, 1)
		}
		if d.on(first) == 0 {
			first = now
		}
		last = first
	}
	// Beyond a year only the share that falls in it is worked out.
	if days := last.Sub(first).Hours()/24 + 1; days > longestRange {
		hours *= longestRange / days
		last = first.AddDate(0, 0, longestRange-1)
	}
	room := 0.0
	for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
		room += d.on(t)
	}
	out := map[string]float64{}
	if room == 0 {
		out[weekOf(dayText(last))] = hours
		return out
	}
	for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
		if n := d.on(t); n > 0 {
			out[weekOf(dayText(t))] += hours * n / room
		}
	}
	return out
}

// diaryOf reads the contract, leave and shifts of somebody. Without a person it
// is an ordinary week, for work that nobody has taken.
func (a *Engine) diaryOf(c Load, x Row) *diary {
	d := &diary{open: a.openingsOf(&a.state, 0), day: 8, today: a.day(0), away: map[string]float64{}, shift: map[string]float64{}, weeks: map[string][7]float64{}}
	if x == nil {
		return d
	}
	p := a.config.People
	who := a.resource(p.Resource)
	if c.Calendar != "" {
		d.open = a.openingsOf(&a.state, num(x[who.field(c.Calendar).Key]))
	}
	days := 0
	for _, list := range d.open.days {
		if len(list) > 0 {
			days++
		}
	}
	if d.open.always {
		days = 5
	}
	d.day = amountOf(x[who.field(c.Hours).Key]) / float64(max(1, days))
	if c.Since != "" {
		d.since = argString(x, who.field(c.Since).Key)
	}
	if c.Until != "" {
		d.until = argString(x, who.field(c.Until).Key)
	}
	if g, ok := a.config.Ranges[c.Away]; ok {
		r := a.resource(c.Away)
		public := a.inView(r, g.Public)
		for _, y := range a.state.where(c.Away, r.field(g.Person).Key, x["id"]) {
			first, ok1 := dated(y[r.field(g.From).Key])
			last, ok2 := dated(y[r.field(g.Until).Key])
			if !ok1 || !ok2 || dayText(last) < d.today || !public(y) {
				continue
			}
			for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
				d.away[dayText(t)] += a.part(*r, g, y, dayText(t))
			}
		}
	}
	from := weekOf(d.today)
	for _, route := range c.Shifts {
		r := a.resource(route)
		k, _ := a.stretchOf(r)
		shared := a.inView(r, k.Roster.Shared)
		for _, y := range a.state.where(route, k.person, x[who.field(p.User).Key]) {
			if on := argString(y, k.day); on >= from && shared(y) {
				d.shift[on] += amountOf(y[k.hours])
			}
		}
	}
	return d
}

// plannedFor tells whose load the caller may see. Everybody is nil.
func (a *Engine) plannedFor(c Load) map[int]bool {
	if a.policy == nil || slices.Contains(c.Roles, a.actor.Role) {
		return nil
	}
	main, me := a.main(), a.actor.User
	out := map[int]bool{me: me > 0}
	user := main.resource(a.config.People.Resource).field(a.config.People.User).Key
	for _, x := range a.below(me, reachTeam) {
		out[num(x[user])] = true
	}
	if c.Lead != "" && me > 0 {
		g := a.config.Circles[c.Group]
		m := main.resource(g.Members)
		for _, x := range main.state.where(c.Group, main.resource(c.Group).field(c.Lead).Key, float64(me)) {
			for _, y := range main.state.where(g.Members, m.field(g.Of).Key, x["id"]) {
				if g.belongs(m, y) {
					out[num(y[m.field(g.Who).Key])] = true
				}
			}
		}
	}
	return out
}

// load is the plan of a number of weeks from this one: for each person the hours
// they have and the work that falls in them. Work the caller cannot read counts,
// since it takes time all the same, but only as hours without a name.
func (a *Engine) load(name string, group any, weeks int) (Row, error) {
	c, ok := a.main().config.Loads[name]
	if !ok {
		return nil, missing
	}
	main, p := a.main(), a.config.People
	if a.resource(c.Work) == nil || a.resource(p.Resource) == nil {
		return nil, forbidden
	}
	if weeks == 0 {
		weeks = 6
	}
	if weeks < 1 || weeks > ahead/7 {
		return nil, fmt.Errorf("choose 1 to %d weeks", ahead/7)
	}
	team := idIn(group)
	if team > 0 && (c.Group == "" || a.resource(c.Group) == nil || a.state.find(c.Group, team) == nil) {
		return nil, missing
	}
	today := a.day(0)
	monday, _ := dated(weekOf(today))
	starts, head := make([]string, weeks), make([]Row, weeks)
	for i := range starts {
		t := monday.AddDate(0, 0, 7*i)
		_, number := t.ISOWeek()
		starts[i] = dayText(t)
		head[i] = Row{"start": starts[i], "end": dayText(t.AddDate(0, 0, 6)), "number": number, "current": i == 0}
	}
	work, who := main.resource(c.Work), main.resource(p.Resource)
	plan, open := a.config.Plans[c.Work], main.inView(work, c.Scope)
	due, person := work.field(plan.End).Key, work.field(c.Person).Key

	// lay puts work in the weeks of a diary.
	lay := func(d *diary, list []Row) Row {
		cells := make([]Row, weeks)
		for i := range cells {
			room := 0.0
			for _, n := range d.week(starts[i]) {
				room += n
			}
			away, shift := 0.0, 0.0
			first, _ := dated(starts[i])
			for j := range 7 {
				t := first.AddDate(0, 0, j)
				on := dayText(t)
				if on < today {
					continue
				}
				if d.open.workday(t) {
					away += min(1, d.away[on])
				}
				shift += d.shift[on]
			}
			cells[i] = Row{"start": starts[i], "current": i == 0, "room": tidy(room), "hours": 0.0, "away": tidy(away), "shifts": tidy(shift), "works": []Row{}}
		}
		jobs, unplanned, undated, sum := []Row{}, 0, 0.0, 0.0
		for _, x := range list {
			planned := amountOf(x[work.field(c.Planned).Key])
			left := planned
			if c.Spent != "" {
				left = max(0, planned-amountOf(x[work.field(c.Spent).Key]))
			}
			from, until := plan.spanOf(work, x)
			id := num(x["id"])
			job := Row{"id": 0, "title": "", "href": "", "left": tidy(left), "planned": planned, "start": from, "due": argString(x, due), "late": false, "row": nil}
			if a.reads(c.Work, id) {
				job["id"], job["title"], job["href"] = id, main.recordTitle(*work, x), a.recordPath(c.Work, id)
				job["row"] = a.context(*a.resource(c.Work), a.state.find(c.Work, id), 1)
			}
			job["late"] = job["due"] != "" && until < today
			if planned == 0 {
				unplanned++
			}
			if job["due"] == "" {
				undated += left
			} else if left > 0 {
				for at, n := range d.spread(left, from, until) {
					if i := slices.Index(starts, at); i >= 0 {
						cells[i]["hours"] = cells[i]["hours"].(float64) + n
						cells[i]["works"] = append(cells[i]["works"].([]Row), Row{"id": job["id"], "title": job["title"], "href": job["href"], "hours": tidy(n)})
					}
				}
			}
			sum += left
			jobs = append(jobs, job)
		}
		over := 0
		for _, x := range cells {
			hours, room := x["hours"].(float64), x["room"].(float64)
			x["hours"], x["over"], x["free"], x["share"] = tidy(hours), tidy(max(0, hours-room)), tidy(max(0, room-hours)), 0.0
			if room > 0 {
				x["share"] = tidy(hours / room * 100)
			} else if hours > 0 {
				x["share"] = 100.0
			}
			if tidy(max(0, hours-room)) > 0 {
				over++
			}
		}
		// Work without a day comes last.
		slices.SortStableFunc(jobs, func(x, y Row) int {
			day := func(x Row) string {
				if x["due"] == "" {
					return "9"
				}
				return x["due"].(string)
			}
			return strings.Compare(day(x), day(y))
		})
		return Row{"weeks": cells, "works": jobs, "unplanned": unplanned, "undated": tidy(undated), "left": tidy(sum), "over": over}
	}

	var members []int
	if team > 0 {
		g := a.config.Circles[c.Group]
		m := main.resource(g.Members)
		for _, x := range main.state.where(g.Members, m.field(g.Of).Key, float64(team)) {
			if g.belongs(m, x) {
				members = append(members, num(x[m.field(g.Who).Key]))
			}
		}
	}
	sees, people := a.plannedFor(c), []Row{}
	present := func(Row) bool { return true }
	if c.Present != "" {
		present = main.inView(who, c.Present)
	}
	for _, x := range main.state.all(p.Resource) {
		user := num(x[who.field(p.User).Key])
		if user < 1 || !present(x) || sees != nil && !sees[user] || team > 0 && !slices.Contains(members, user) || !a.reads(p.Resource, num(x["id"])) {
			continue
		}
		var list []Row
		for _, y := range main.state.where(c.Work, person, float64(user)) {
			if open(y) {
				list = append(list, y)
			}
		}
		out := lay(main.diaryOf(c, x), list)
		out["id"], out["user"], out["mine"] = num(x["id"]), user, user == a.actor.User
		out["title"], out["href"] = main.recordTitle(*who, x), a.recordPath(p.Resource, num(x["id"]))
		people = append(people, out)
	}
	slices.SortStableFunc(people, func(x, y Row) int { return strings.Compare(x["title"].(string), y["title"].(string)) })
	for i := range head {
		room, hours := 0.0, 0.0
		for _, x := range people {
			w := x["weeks"].([]Row)[i]
			room, hours = room+w["room"].(float64), hours+w["hours"].(float64)
		}
		head[i]["room"], head[i]["hours"] = tidy(room), tidy(hours)
	}
	out := Row{"label": c.Label, "weeks": head, "people": people, "team": team, "everybody": sees == nil, "nobody": nil}
	if c.Free != "" {
		var list []Row
		link := ""
		if team > 0 {
			link = a.config.Circles[c.Group].Records[c.Work]
		}
		for _, x := range a.inScope(c.Work, c.Free) {
			// Only work with hours or a day can be planned. The rest is a wish.
			if team > 0 && (link == "" || num(x[work.field(link).Key]) != team) || !open(x) || amountOf(x[work.field(c.Planned).Key]) == 0 && argString(x, due) == "" {
				continue
			}
			list = append(list, x)
		}
		out["nobody"] = lay(main.diaryOf(c, nil), list)
	}
	return out, nil
}
