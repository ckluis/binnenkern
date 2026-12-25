package binnenkern

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// span is a stretch of time.
type span struct{ from, to time.Time }

// personOf finds the record about a user, such as an employee.
func (c *planner) personOf(s *State, user int) Row {
	p := c.full.config.People
	if p == nil {
		return nil
	}
	list := s.where(p.Resource, c.full.resource(p.Resource).field(p.User).Key, float64(user))
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

// hoursOf are the hours in which somebody works. Without any, the days from
// Monday to Friday count from nine to five.
func (c *planner) hoursOf(s *State, user int) openings {
	id := c.Usual
	if x := c.personOf(s, user); x != nil && c.Hours != "" {
		if n := num(x[c.full.resource(c.full.config.People.Resource).field(c.Hours).Key]); n > 0 {
			id = n
		}
	}
	o := c.full.openingsOf(s, id)
	if o.always {
		o.always = false
		for day := time.Monday; day <= time.Friday; day++ {
			o.days[day] = [][2]int{{9 * 60, 17 * 60}}
		}
	}
	return o
}

// absence is a day somebody is away. Nobody else learns why.
type absence struct {
	day         time.Time
	first, last bool // only the first half of the day, or only the last
}

// awayOn lists the days in some time on which a person is away.
func (c *planner) awayOn(s *State, user int, from, to time.Time) []absence {
	g, ok := c.full.config.Ranges[c.Away]
	x := c.personOf(s, user)
	if !ok || x == nil {
		return nil
	}
	r := c.full.resource(c.Away)
	key := func(name string) string {
		if f := r.field(name); f != nil {
			return f.Key
		}
		return ""
	}
	public := c.full.inView(r, g.Public)
	first, last := dayOf(from), dayOf(to)
	var out []absence
	for _, y := range s.where(c.Away, key(g.Person), x["id"]) {
		start, e := dated(y[key(g.From)])
		end, e2 := dated(y[key(g.Until)])
		if !e || !e2 || end.Before(first) || start.After(last) || !public(y) {
			continue
		}
		for t := start; !t.After(end); t = t.AddDate(0, 0, 1) {
			if t.Before(first) || t.After(last) {
				continue
			}
			z := absence{day: t}
			z.last = g.HalfFirst != "" && t.Equal(start) && y[key(g.HalfFirst)] == true
			z.first = g.HalfLast != "" && t.Equal(end) && y[key(g.HalfLast)] == true
			if z.first && z.last {
				z.first, z.last = false, false
			}
			out = append(out, z)
		}
	}
	return out
}

func (x absence) span(zone *time.Location) span {
	at := func(day time.Time, hour int) time.Time {
		return wallTime(zone, day.Year(), day.Month(), day.Day(), hour, 0, 0)
	}
	out := span{at(x.day, 0), at(x.day.AddDate(0, 0, 1), 0)}
	if x.first {
		out.to = at(x.day, 12)
	}
	if x.last {
		out.from = at(x.day, 12)
	}
	return out
}

// takes is the time an occurrence takes from a person who looks from a zone. A
// whole day is a day wherever somebody is.
func (o occurrence) takes(zone *time.Location) span {
	if !o.whole() {
		return span{o.start, o.end}
	}
	day := func(t time.Time) time.Time { return wallTime(zone, t.Year(), t.Month(), t.Day(), 0, 0, 0) }
	return span{day(o.start.UTC()), day(o.end.UTC())}
}

// busy lists when some people cannot come, in order. Why stays out of it.
func (c *planner) busy(s *State, users []int, from, to time.Time, not int) (map[int][]span, error) {
	zone := c.a.location()
	list, e := c.taking(s, from.Add(-26*time.Hour), to.Add(26*time.Hour), users)
	if e != nil {
		return nil, e
	}
	list = append(list, c.outsiders(s, from.Add(-26*time.Hour), to.Add(26*time.Hour), users)...)
	out := map[int][]span{}
	for _, user := range users {
		for _, o := range list {
			if o.id == not || o.row[c.free] == true {
				continue
			}
			if answer, in := o.answerFrom(user); !in || answer == answerNo {
				continue
			}
			if t := o.takes(zone); t.from.Before(to) && t.to.After(from) {
				out[user] = append(out[user], t)
			}
		}
		for _, x := range c.awayOn(s, user, from.In(zone), to.In(zone)) {
			out[user] = append(out[user], x.span(zone))
		}
		slices.SortFunc(out[user], func(x, y span) int { return x.from.Compare(y.from) })
	}
	return out, nil
}

// clash tells whether a time touches one of those that are taken.
func clash(list []span, from, to time.Time) bool {
	return slices.ContainsFunc(list, func(x span) bool { return x.from.Before(to) && x.to.After(from) })
}

const (
	mostFreeDays  = 60
	mostSuggested = 12
)

// suggest finds times when everybody can, in the hours they all work.
func (c *planner) suggest(s *State, users []int, from time.Time, days, minutes, most, not int) ([]span, error) {
	if len(users) == 0 || len(users) > mostGuests || days < 1 || days > mostFreeDays || minutes < 5 || minutes > 12*60 {
		return nil, badRequest("ask for 5 minutes to 12 hours in the next %d days", mostFreeDays)
	}
	zone := c.a.location()
	if now := c.a.now(); from.Before(now) {
		from = now
	}
	first := dayOf(from.In(zone))
	until := wallTime(zone, first.Year(), first.Month(), first.Day()+days, 0, 0, 0)
	taken, e := c.busy(s, users, from, until, not)
	if e != nil {
		return nil, e
	}
	var all []span
	for _, list := range taken {
		all = append(all, list...)
	}
	hours := make([]openings, len(users))
	for i, user := range users {
		hours[i] = c.hoursOf(s, user)
	}
	long, step := time.Duration(minutes)*time.Minute, 30*time.Minute
	if minutes < 30 {
		step = 15 * time.Minute
	}
	var out []span
	for i := 0; i < days && len(out) < most; i++ {
		day := time.Date(first.Year(), first.Month(), first.Day()+i, 12, 0, 0, 0, zone)
		open := hours[0].on(day)
		for _, o := range hours[1:] {
			open = bothOpen(open, o.on(day))
		}
		found := 0
		for _, x := range open {
			for t := x[0]; !t.Add(long).After(x[1]) && found < max(2, most/4) && len(out) < most; t = t.Add(step) {
				if t.Before(from) || clash(all, t, t.Add(long)) {
					continue
				}
				out = append(out, span{t.UTC(), t.Add(long).UTC()})
				found++
				// A few times spread over the day help more than four in a row.
				t = t.Add(max(long, 90*time.Minute) - step)
			}
		}
	}
	return out, nil
}

func bothOpen(x, y [][2]time.Time) (out [][2]time.Time) {
	for _, p := range x {
		for _, r := range y {
			from, to := p[0], p[1]
			if r[0].After(from) {
				from = r[0]
			}
			if r[1].Before(to) {
				to = r[1]
			}
			if from.Before(to) {
				out = append(out, [2]time.Time{from, to})
			}
		}
	}
	return out
}

// Pages.

const (
	calendarCookie = "bk-zone"
	mostShown      = 8 // people side by side
	dayQuarters    = 96
)

var calendarViews = []string{"day", "week", "month", "list"}

// zone is the zone the caller looks from: chosen on the page, or their own.
func (v *view) zone() *time.Location {
	for _, name := range []string{v.args.Get("zone"), v.chosenZone, v.a.execution().ViewerZone} {
		if name != "" {
			if zone, e := calendarZone(name); e == nil {
				return zone
			}
		}
	}
	return time.UTC
}

// colleagues lists who has a calendar: everybody with a name, and those who
// work here first when the application knows.
func (c *planner) colleagues() []Row {
	a := c.a
	r := c.full.resource(a.config.IdentityResource)
	out := []Row{}
	for _, x := range a.main().state.all(r.Route) {
		if name := c.full.recordTitle(*r, x); name != "" {
			out = append(out, Row{"id": num(x["id"]), "name": name, "me": num(x["id"]) == a.actor.User})
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		if x["me"] != y["me"] {
			if x["me"] == true {
				return -1
			}
			return 1
		}
		return strings.Compare(x["name"].(string), y["name"].(string))
	})
	return out
}

// chosen reads whose calendars to show.
func (c *planner) chosen(text string) []int {
	out := []int{}
	r := c.a.config.IdentityResource
	for part := range strings.SplitSeq(text, ",") {
		if id := parseID(part); id > 0 && !slices.Contains(out, id) && len(out) < mostShown && c.a.main().state.find(r, id) != nil {
			out = append(out, id)
		}
	}
	if len(out) == 0 && c.a.actor.User > 0 {
		out = append(out, c.a.actor.User)
	}
	return out
}

func initials(name string) string {
	out := ""
	for _, part := range strings.Fields(name) {
		if out += string([]rune(part)[0]); len([]rune(out)) == 2 {
			break
		}
	}
	return strings.ToUpper(out)
}

// calendar lays out a day, a week, a month or a list.
func (v *view) calendar(name, date, people string) (Row, error) {
	c := v.a.planner()
	if c == nil || v.a.actor.User <= 0 {
		return nil, forbidden
	}
	if !slices.Contains(calendarViews, name) {
		name = "week"
	}
	zone, now := v.zone(), v.a.now()
	today := dayOf(now.In(zone))
	at, e := time.Parse(time.DateOnly, date)
	if e != nil || at.Year() < earliestYear || at.Year() >= latestYear {
		at = today
	}
	var from, until, before, after time.Time
	title := ""
	switch name {
	case "day":
		from, until = at, at.AddDate(0, 0, 1)
		before, after = at.AddDate(0, 0, -1), at.AddDate(0, 0, 1)
		title = v.a.when(at, "Monday 2 January 2006")
	case "month":
		first := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
		from = first.AddDate(0, 0, -mondayFirst(first.Weekday()))
		until = first.AddDate(0, 1, 0)
		until = until.AddDate(0, 0, (7-mondayFirst(until.Weekday()))%7)
		before, after = first.AddDate(0, -1, 0), first.AddDate(0, 1, 0)
		title = v.a.when(at, "January 2006")
	case "list":
		from, until = at, at.AddDate(0, 0, 14)
		before, after = at.AddDate(0, 0, -14), until
		title = v.a.datesText(from, until.AddDate(0, 0, -1))
	default:
		from = at.AddDate(0, 0, -mondayFirst(at.Weekday()))
		until = from.AddDate(0, 0, 7)
		before, after = at.AddDate(0, 0, -7), at.AddDate(0, 0, 7)
		title = v.a.datesText(from, until.AddDate(0, 0, -1))
	}
	users := c.chosen(people)
	shown := make([]string, len(users))
	for i, id := range users {
		shown[i] = strconv.Itoa(id)
	}
	link := func(pairs ...string) string {
		q := url.Values{"view": {name}, "date": {at.Format(time.DateOnly)}}
		if len(users) != 1 || users[0] != v.a.actor.User {
			q.Set("people", strings.Join(shown, ","))
		}
		for i := 0; i+1 < len(pairs); i += 2 {
			q.Set(pairs[i], pairs[i+1])
		}
		if q.Get("people") == "" {
			q.Del("people")
		}
		return v.path + "?" + q.Encode()
	}
	midnight := func(day time.Time) time.Time { return wallTime(zone, day.Year(), day.Month(), day.Day(), 0, 0, 0) }
	s := &v.a.main().state
	list, e := c.taking(s, midnight(from).Add(-26*time.Hour), midnight(until).Add(26*time.Hour), users)
	if e != nil {
		return nil, e
	}
	list = append(list, c.outsiders(s, midnight(from).Add(-26*time.Hour), midnight(until).Add(26*time.Hour), users)...)
	byTime(list)
	folk := []Row{}
	for _, p := range c.colleagues() {
		i := slices.Index(users, p["id"].(int))
		p["shown"], p["color"], p["initials"] = i >= 0, i+1, initials(p["name"].(string))
		next := slices.Clone(shown)
		if i >= 0 {
			next = slices.Delete(next, i, i+1)
		} else {
			next = append(next, strconv.Itoa(p["id"].(int)))
		}
		p["href"], p["full"] = link("people", strings.Join(next, ",")), i < 0 && len(users) >= mostShown
		folk = append(folk, p)
	}
	color := map[int]int{}
	names := map[int]string{}
	for i, id := range users {
		color[id], names[id] = i+1, v.a.named(id)
	}
	// One column is a day of everybody, or one person on one day.
	column := func(day time.Time, who []int) Row {
		start, end := midnight(day), midnight(day.AddDate(0, 0, 1))
		whole, timed := []Row{}, []Row{}
		for _, o := range list {
			t := o.takes(zone)
			if !t.from.Before(end) || !t.to.After(start) {
				continue
			}
			with := []Row{}
			first, answer := 0, ""
			for _, id := range who {
				if said, in := o.answerFrom(id); in && (said != answerNo || id == v.a.actor.User) {
					if with = append(with, Row{"name": names[id], "color": color[id], "initials": initials(names[id])}); first == 0 {
						first, answer = id, said
					}
				}
			}
			if first == 0 {
				continue
			}
			item := c.item(o, zone, day)
			item["color"], item["with"], item["said"] = color[first], with, answer
			if item["whole"] == true || !t.from.After(start) && !t.to.Before(end) {
				item["whole"] = true
				whole = append(whole, item)
				continue
			}
			begin, stop := t.from, t.to
			if begin.Before(start) {
				begin = start
			}
			if stop.After(end) {
				stop = end
			}
			// Quarters count on the clock on the wall, also when it is changed.
			quarter := func(t time.Time, up int) int {
				if !t.Before(end) {
					return dayQuarters
				}
				w := t.In(zone)
				return (w.Hour()*60 + w.Minute() + up) / 15
			}
			first15 := min(quarter(begin, 0), dayQuarters-1)
			item["from"] = first15
			item["long"] = min(max(1, quarter(stop, 14)-first15), dayQuarters-first15)
			timed = append(timed, item)
		}
		sideBySide(timed)
		gone := []Row{}
		for _, id := range who {
			for _, x := range c.awayOn(s, id, day, day) {
				text := v.a.sayWith("{1} is away", names[id])
				if x.first {
					text = v.a.sayWith("{1} is away in the morning", names[id])
				} else if x.last {
					text = v.a.sayWith("{1} is away in the afternoon", names[id])
				}
				gone = append(gone, Row{"name": names[id], "text": text, "color": color[id], "half": x.first || x.last})
			}
		}
		work := []Row{}
		if len(who) == 1 {
			for _, x := range c.hoursOf(s, who[0]).on(time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, v.a.location())) {
				a, b := x[0].In(zone), x[1].In(zone)
				if dayOf(a).Equal(day) && dayOf(b).Equal(day) {
					work = append(work, Row{"from": a.Hour()*4 + a.Minute()/15, "long": max(1, int(b.Sub(a).Minutes()/15))})
				}
			}
		}
		out := Row{"date": day.Format(time.DateOnly), "name": v.a.when(day, "Mon"), "number": day.Day(), "label": v.a.when(day, "Monday 2 January"), "today": day.Equal(today), "rest": day.Weekday() == time.Saturday || day.Weekday() == time.Sunday,
			"other": name == "month" && day.Month() != at.Month(), "whole": whole, "items": timed, "away": gone, "work": work, "person": Row{"id": 0, "name": "", "color": 0}, "href": link("view", "day", "date", day.Format(time.DateOnly)), "count": len(whole) + len(timed), "now": -1}
		if day.Equal(today) {
			w := now.In(zone)
			out["now"] = (w.Hour()*60 + w.Minute()) / 15
		}
		return out
	}
	days, weeks := []Row{}, [][]Row{}
	if name == "day" && len(users) > 1 {
		for _, id := range users {
			x := column(at, []int{id})
			x["person"] = Row{"id": id, "name": names[id], "color": color[id]}
			days = append(days, x)
		}
	} else {
		for day := from; day.Before(until); day = day.AddDate(0, 0, 1) {
			days = append(days, column(day, users))
		}
	}
	if name == "month" {
		for week := range slices.Chunk(days, 7) {
			weeks = append(weeks, week)
		}
		for _, day := range days {
			// A cell has room for three.
			all := slices.Concat(day["whole"].([]Row), day["items"].([]Row))
			day["short"], day["more"] = all[:min(3, len(all))], max(0, len(all)-3)
		}
	}
	hours := []Row{}
	for h := range 24 {
		hours = append(hours, Row{"at": h * 4, "text": fmt.Sprintf("%02d:00", h)})
	}
	views := []Row{}
	for _, x := range calendarViews {
		views = append(views, Row{"name": x, "label": v.a.say(map[string]string{"day": "Day", "week": "Week", "month": "Month", "list": "List"}[x]), "href": link("view", x), "current": x == name})
	}
	return Row{"view": name, "date": at.Format(time.DateOnly), "title": title, "today": today.Format(time.DateOnly), "days": days, "weeks": weeks, "hours": hours, "views": views, "people": folk, "several": len(users) > 1,
		"previous": link("date", before.Format(time.DateOnly)), "next": link("date", after.Format(time.DateOnly)), "now": link("date", today.Format(time.DateOnly)), "here": link(), "zone": zone.String(), "city": strings.ReplaceAll(zone.String()[strings.LastIndex(zone.String(), "/")+1:], "_", " "), "usual": v.a.location().String(), "shown": strings.Join(shown, ","), "plans": c.joinsIn(false)}, nil
}

func (a *Engine) datesText(from, until time.Time) string {
	switch {
	case from.Year() != until.Year():
		return a.sayWith("{1} to {2}", a.when(from, "2 January 2006"), a.when(until, "2 January 2006"))
	case from.Month() != until.Month():
		return a.sayWith("{1} to {2}", a.when(from, "2 January"), a.when(until, "2 January 2006"))
	}
	return a.sayWith("{1} to {2}", from.Format("2"), a.when(until, "2 January 2006"))
}

// item is an occurrence for the caller. Of a meeting they cannot read, it says
// that the time is taken and nothing else.
func (c *planner) item(o occurrence, zone *time.Location, day time.Time) Row {
	x := o.row
	start, end := o.start.In(zone), o.end.In(zone)
	if o.whole() {
		start, end = o.start.UTC(), o.end.UTC()
	}
	out := Row{"id": 0, "was": "", "key": "", "version": nil, "title": c.a.say("Busy"), "busy": true, "place": "", "whole": o.whole(), "start": o.start.Format(momentText), "end": o.end.Format(momentText), "time": "", "answer": "", "steers": false, "repeats": false, "moved": false, "private": false, "free": x[c.free] == true, "href": "", "label": "", "on": day.Format(time.DateOnly), "about": "", "in": false}
	if !o.whole() {
		out["time"] = c.a.sayWith("{1} to {2}", start.Format("15:04"), end.Format("15:04"))
		if !dayOf(start).Equal(dayOf(end)) {
			out["time"] = c.a.sayWith("{1} to {2}", c.a.when(start, "2 Jan 15:04"), c.a.when(end, "2 Jan 15:04"))
		}
	}
	// The clocks of the zone somebody looks from, for the script that moves it.
	last := end
	if o.whole() {
		last = end.AddDate(0, 0, -1)
	}
	out["day"], out["clock"], out["lastDay"], out["until"] = start.Format(time.DateOnly), start.Format("15:04"), last.Format(time.DateOnly), end.Format("15:04")
	out["outside"] = ""
	if name, from := x["outside"].(string); from {
		// Only its person sees more than that the time is taken, and nobody opens
		// it here.
		if steersOwn(c, x) && c.a.actor.User > 0 {
			out["title"], out["busy"], out["place"], out["outside"], out["repeats"] = argString(x, c.title), false, argString(x, c.place), name, o.repeat != nil
		}
	} else if c.may(x) {
		out["id"], out["version"], out["title"], out["busy"], out["place"] = o.id, x["version"], argString(x, c.title), false, argString(x, c.place)
		out["key"] = strconv.Itoa(o.id)
		if o.repeat != nil {
			out["was"], out["repeats"] = o.was.Format(momentText), true
			out["key"] = out["key"].(string) + "." + o.was.Format(compactMoment)
			out["moved"] = !o.start.Equal(o.was)
		}
		out["answer"], out["in"] = o.answerFrom(c.a.actor.User)
		out["steers"], out["private"] = c.steers(x) && c.joinsIn(true), x[c.private] == true
		out["about"] = argString(x, c.about)
		out["href"] = c.path(o.id, argString(out, "was"))
	}
	label := []string{out["title"].(string), cmp.Or(out["time"].(string), c.a.say("the whole day")), c.a.when(day, "Monday 2 January")}
	for _, v := range []string{argString(out, "place"), argString(out, "outside"), map[string]string{answerOpen: c.a.say("not answered"), answerMaybe: c.a.say("maybe"), answerNo: c.a.say("you do not come")}[argString(out, "answer")]} {
		if v != "" {
			label = append(label, v)
		}
	}
	out["label"] = strings.Join(label, ", ")
	return out
}

// path is where a meeting is shown.
func (c *planner) path(id int, was string) string {
	out := c.a.recordPath(c.meetings.Route, id)
	if out == "" && c.Page != "" {
		out = "/" + c.Page + "?meeting=" + strconv.Itoa(id)
		if was != "" {
			out += "&was=" + url.QueryEscape(was)
		}
		return out
	}
	if out != "" && was != "" {
		out += "?was=" + url.QueryEscape(was)
	}
	return out
}

// sideBySide puts meetings at the same time next to each other.
func sideBySide(items []Row) {
	from := func(x Row) int { return x["from"].(int) }
	till := func(x Row) int { return x["from"].(int) + x["long"].(int) }
	slices.SortStableFunc(items, func(x, y Row) int { return cmp.Or(from(x)-from(y), till(y)-till(x)) })
	for i := 0; i < len(items); {
		j, end := i, till(items[i])
		var lanes []int
		for ; j < len(items) && (j == i || from(items[j]) < end); j++ {
			end = max(end, till(items[j]))
			lane := slices.IndexFunc(lanes, func(free int) bool { return free <= from(items[j]) })
			if lane < 0 {
				lane = len(lanes)
				lanes = append(lanes, 0)
			}
			lanes[lane] = till(items[j])
			items[j]["lane"] = lane
		}
		for ; i < j; i++ {
			// More than six share the last lane, and the list shows them all.
			items[i]["lanes"], items[i]["lane"] = min(len(lanes), 6), min(items[i]["lane"].(int), 5)
		}
	}
}

// meeting describes one time of a meeting for its page and its panel.
func (v *view) meeting(id any, was string) (Row, error) {
	c := v.a.planner()
	n, e := strconv.Atoi(plain(id))
	if c == nil || e != nil || v.a.actor.User <= 0 {
		return nil, nil
	}
	m := c.load(&v.a.main().state, n)
	if m == nil || !c.may(m.row) {
		return nil, nil
	}
	return c.describe(m, was, v.zone()), nil
}

func (c *planner) describe(m *meeting, was string, zone *time.Location) Row {
	x, a := m.row, c.a
	o, there := m.at(was)
	if o.meeting == nil || was == "" && m.repeat != nil {
		o, there = occurrence{m, m.start, m.start, m.end}, true
		// The next one is what people look for.
		if m.repeat != nil && was == "" {
			now := a.now()
			if list := m.during(now, now.AddDate(1, 0, 0), 1); len(list) > 0 {
				o = list[0]
			}
		}
	}
	start, end := o.start.In(zone), o.end.In(zone)
	last := end
	if m.whole() {
		start, end = o.start.UTC(), o.end.UTC()
		last = end.AddDate(0, 0, -1)
	}
	look := *m
	look.zone = zone
	if m.whole() {
		look.zone = time.UTC
	}
	steers := c.steers(x)
	out := Row{"id": m.id, "version": x["version"], "was": "", "title": argString(x, c.title), "when": look.when(o.start, o.end, c.a.words()), "whole": m.whole(), "canceled": m.canceled() || !there, "off": m.canceled(), "skipped": !there && !m.canceled(),
		"date": start.Format(time.DateOnly), "from": start.Format("15:04"), "lastDate": last.Format(time.DateOnly), "until": end.Format("15:04"), "start": o.start.Format(momentText), "end": o.end.Format(momentText), "minutes": int(o.end.Sub(o.start).Minutes()),
		"zone": zone.String(), "home": argString(x, c.zone), "place": argString(x, c.place), "text": argString(x, c.text), "private": x[c.private] == true, "free": x[c.free] == true, "online": c.guestCalls() && x[c.online] == true, "calls": c.guestCalls(), "repeat": argString(x, c.repeat), "repeats": m.repeat != nil, "words": "", "moved": there && !o.start.Equal(o.was),
		"steers": steers && c.joinsIn(true), "about": nil, "answer": "", "in": false, "over": !o.end.After(a.now()), "href": c.path(m.id, ""), "link": "", "elsewhere": ""}
	if m.repeat != nil {
		out["was"], out["words"] = o.was.Format(momentText), m.repeat.words(c.a.words())
		out["href"] = c.path(m.id, o.was.Format(momentText))
	}
	if m.zone.String() != zone.String() && !m.whole() {
		out["elsewhere"] = m.when(o.start, o.end, c.a.words())
	}
	if u, e := url.Parse(argString(x, c.place)); e == nil && u.Scheme == "https" && u.Host != "" {
		out["link"] = u.String()
	}
	if about := c.aboutRow(argString(x, c.about)); about != nil {
		out["about"] = about
	}
	out["rule"], out["me"] = m.repeat.fields(start), a.actor.User
	answer, in := o.answerFrom(a.actor.User)
	out["answer"], out["in"] = answer, in && !steersOwn(c, x)
	organizer := num(x[c.organizer])
	people := []Row{{"id": 0, "user": organizer, "contact": 0, "address": "", "name": a.named(organizer), "detail": a.say("Organizer"), "answer": answerYes, "me": organizer == a.actor.User, "initials": initials(a.named(organizer))}}
	count := map[string]int{answerYes: 1}
	for _, p := range m.people {
		said := o.answerOf(p, o.was)
		count[said]++
		y := Row{"id": num(p["id"]), "user": num(p[c.user]), "contact": num(p[c.contact]), "address": "", "name": "", "detail": "", "answer": said, "me": num(p[c.user]) == a.actor.User && a.actor.User > 0, "initials": ""}
		if user := num(p[c.user]); user > 0 {
			y["name"] = a.named(user)
		} else {
			address := argString(p, c.address)
			_, domain, _ := strings.Cut(address, "@")
			// Only the organizer sees the whole address of a guest.
			if y["name"] = argString(p, c.name); y["name"] == "" {
				y["name"] = a.sayWith("Someone at {1}", domain)
			}
			y["detail"] = domain
			if steers {
				y["address"], y["detail"], y["name"] = address, address, cmp.Or(argString(p, c.name), address)
			}
		}
		y["initials"] = initials(y["name"].(string))
		people = append(people, y)
	}
	out["people"], out["organizer"] = people, a.named(organizer)
	parts := []string{}
	for _, x := range []struct{ answer, text string }{{answerYes, "{1} coming"}, {answerMaybe, "{1} maybe"}, {answerNo, "{1} not coming"}, {answerOpen, "{1} not answered"}} {
		if n := count[x.answer]; n > 0 {
			parts = append(parts, a.sayWith(x.text, strconv.Itoa(n)))
		}
	}
	out["count"] = strings.Join(parts, ", ")
	return out
}

// aboutRow names the record a meeting is about, when the caller may read it.
func (c *planner) aboutRow(record string) Row {
	a := c.a
	to, id := splitRecord(record)
	if id <= 0 || !a.reads(to, id) {
		return nil
	}
	r := a.resource(to)
	return Row{"record": record, "title": a.recordTitle(*r, a.state.find(to, id)), "number": numberOf(r, id), "href": a.recordPath(to, id), "kind": r.noun()}
}
func steersOwn(c *planner, x Row) bool { return num(x[c.organizer]) == c.a.actor.User }

// meetingsOf lists the meetings about a record: the next ones, and the last
// ones that were.
func (v *view) meetingsOf(route string, id any) (Row, error) {
	c := v.a.planner()
	n, e := strconv.Atoi(plain(id))
	out := Row{"next": []Row{}, "past": []Row{}, "plans": false}
	if c == nil || e != nil || v.a.actor.User <= 0 || !c.canBeAbout(route) || !v.a.reads(route, n) {
		return out, nil
	}
	out["plans"] = c.joinsIn(false)
	zone, now := v.zone(), v.a.now()
	s := &v.a.main().state
	rows := c.aboutRecord(s, joinRecord(route, n), now)
	next, past := []occurrence{}, []occurrence{}
	for _, x := range rows {
		m := c.load(s, num(x["id"]))
		if m == nil || !c.may(m.row) {
			continue
		}
		next = append(next, first(m.during(now, now.AddDate(1, 0, 0), 5), 5)...)
		back := m.during(now.AddDate(-1, 0, 0), now, 400)
		for _, o := range slices.Backward(back) {
			if !o.end.After(now) {
				past = append(past, o)
				break
			}
		}
	}
	slices.SortFunc(next, func(x, y occurrence) int { return x.start.Compare(y.start) })
	slices.SortFunc(past, func(x, y occurrence) int { return y.start.Compare(x.start) })
	show := func(list []occurrence) []Row {
		out := []Row{}
		for _, o := range list[:min(5, len(list))] {
			look := *o.meeting
			look.zone = zone
			if o.whole() {
				look.zone = time.UTC
			}
			y := c.item(o, zone, dayOf(o.start.In(look.zone)))
			y["when"], y["organizer"] = shortWhen(v.a.words(), o, zone, now), v.a.named(num(o.row[c.organizer]))
			out = append(out, y)
		}
		return out
	}
	out["next"], out["past"] = show(next), show(past)
	return out, nil
}

func first[T any](list []T, n int) []T { return list[:min(n, len(list))] }

// shortWhen is a time the way a list says it.
func shortWhen(p *phrases, o occurrence, zone *time.Location, now time.Time) string {
	form := "Mon 2 Jan"
	t := o.start.In(zone)
	if o.whole() {
		t = o.start.UTC()
	}
	if t.Year() != now.In(zone).Year() {
		form = "Mon 2 Jan 2006"
	}
	if o.whole() {
		return p.when(t, form)
	}
	return p.when(t, form) + ", " + t.Format("15:04")
}

const mostAbout = 50

// aboutRecord finds the meetings about a record that are nearest to now: the
// next ones, the last ones, and every series that goes on.
func (c *planner) aboutRecord(s *State, record string, now time.Time) []Row {
	at := now.Format(momentText)
	if h := s.far(c.meetings.Route); h != nil {
		col := func(name string) string { return "t." + q(name) }
		start, last := col(c.Meetings.Start)+` COLLATE "C"`, col(c.Meetings.Last)+` COLLATE "C"`
		where, limit := col(c.Meetings.About)+"=$1 AND NOT "+col(c.Meetings.Canceled)+" AND ", " LIMIT "+strconv.Itoa(mostAbout)
		single := col(c.Meetings.Repeat) + " IS NULL AND "
		return slices.Concat(
			h.read(where+single+start+">=$2 ORDER BY "+start+limit, record, at),
			h.read(where+single+start+"<$2 ORDER BY "+start+" DESC"+limit, record, at),
			h.read(where+col(c.Meetings.Repeat)+" IS NOT NULL ORDER BY coalesce("+last+",'9')>=$2 DESC,"+start+" DESC"+limit, record, at))
	}
	var next, past, series []Row
	for _, x := range s.where(c.meetings.Route, c.about, record) {
		switch {
		case x[c.canceled] == true:
		case x[c.repeat] != nil:
			series = append(series, x)
		case argString(x, c.start) >= at:
			next = append(next, x)
		default:
			past = append(past, x)
		}
	}
	up := func(x, y Row) int { return strings.Compare(argString(x, c.start), argString(y, c.start)) }
	slices.SortStableFunc(next, up)
	slices.SortStableFunc(past, func(x, y Row) int { return up(y, x) })
	return slices.Concat(first(next, mostAbout), first(past, mostAbout), series)
}

// agenda is what the caller has on a day.
func (v *view) agenda(date string) ([]Row, error) {
	c := v.a.planner()
	if c == nil || v.a.actor.User <= 0 {
		return []Row{}, nil
	}
	zone := v.zone()
	day, e := time.Parse(time.DateOnly, date)
	if e != nil {
		day = dayOf(v.a.now().In(zone))
	}
	from := wallTime(zone, day.Year(), day.Month(), day.Day(), 0, 0, 0)
	to := wallTime(zone, day.Year(), day.Month(), day.Day()+1, 0, 0, 0)
	list, e := c.taking(&v.a.main().state, from.Add(-26*time.Hour), to.Add(26*time.Hour), []int{v.a.actor.User})
	if e != nil {
		return nil, e
	}
	list = append(list, c.outsiders(&v.a.main().state, from.Add(-26*time.Hour), to.Add(26*time.Hour), []int{v.a.actor.User})...)
	byTime(list)
	out := []Row{}
	for _, o := range list {
		t := o.takes(zone)
		if said, in := o.answerFrom(v.a.actor.User); !in || said == answerNo || !t.from.Before(to) || !t.to.After(from) {
			continue
		}
		x := c.item(o, zone, day)
		x["over"], x["running"] = !t.to.After(v.a.now()), !t.from.After(v.a.now()) && t.to.After(v.a.now())
		out = append(out, x)
	}
	return out, nil
}
