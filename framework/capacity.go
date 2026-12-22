package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"
)

// Capacity fits open work into the hours of the stations that do it. Nothing
// is saved: the plan is worked out from the open work each time, so it is
// right after every change.
type Capacity struct {
	Label string
	// Station holds the places where work is done. Places is how many jobs one
	// can do side by side, and Calendar links to its opening hours.
	Station  string
	Places   string `json:"Places,omitempty"`
	Calendar string `json:"Calendar,omitempty"`
	// Work holds the steps in Scope. At links to the station, Hours is what is
	// left to do, and Order sorts the steps of one job. A step starts when the
	// one before it has ended.
	Work, At, Hours, Order string
	Scope                  string `json:"Scope,omitempty"`
	// Job links a step to its job. Jobs that are due first go first, and none
	// begins before its Start.
	Job, Start, Due string
}

// ahead limits how many days of load a page can ask for.
const ahead = 92

func (a *Engine) checkCapacity() error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Capacity)) {
		c := a.config.Capacity[name]
		bad := func(why string) error { return fmt.Errorf("capacity %s %s", name, why) }
		station, work := a.resource(c.Station), a.resource(c.Work)
		if !ident.MatchString(name) || c.Label == "" || station == nil || work == nil || c.Scope != "" && a.config.Views[c.Work][c.Scope] == nil {
			return bad("needs a label, stations and work")
		}
		if c.Places != "" && !countable(station.field(c.Places)) {
			return bad("needs a number of places")
		}
		if f := station.field(c.Calendar); c.Calendar != "" && (a.config.Clocks == nil || a.config.Clocks.Hours == nil || f == nil || f.Ref != a.config.Clocks.Hours.Resource) {
			return bad("needs a link to opening hours")
		}
		at, job := work.field(c.At), work.field(c.Job)
		if at == nil || at.Ref != c.Station || job == nil || job.Ref == "" || !countable(work.field(c.Hours)) || !countable(work.field(c.Order)) {
			return bad("needs work with a station, a job, hours and an order")
		}
		for _, key := range []string{c.Start, c.Due} {
			if f := a.resource(job.Ref).field(key); f == nil || f.Type != "date" || f.protected() {
				return bad("needs a start and a due date on each job")
			}
		}
	}
	return nil
}

type slot struct{ from, until time.Time }

// fit finds the first gap that holds this much open time without a break
// for other work, and takes it.
func fit(busy *[]slot, o openings, from time.Time, need time.Duration) (slot, bool) {
	for i := 0; i <= len(*busy); i++ {
		begin, ok := o.begins(from)
		if !ok {
			return slot{}, false
		}
		end, ok := o.after(begin, need)
		if !ok {
			return slot{}, false
		}
		if i == len(*busy) || !end.After((*busy)[i].from) {
			out := slot{begin, end}
			*busy = slices.Insert(*busy, i, out)
			return out, true
		}
		if (*busy)[i].until.After(from) {
			from = (*busy)[i].until
		}
	}
	return slot{}, false
}

// begins is the first open moment from t on.
func (o openings) begins(t time.Time) (time.Time, bool) {
	if o.always {
		return t, true
	}
	for day, n := t, 0; n < farthest; day, n = o.next(day), n+1 {
		for _, x := range o.on(day) {
			if x[1].After(t) {
				if x[0].After(t) {
					return x[0], true
				}
				return t, true
			}
		}
	}
	return time.Time{}, false
}

type plannedStep struct {
	id, station, place int
	hours              float64
	slot
	never bool
}
type plannedJob struct {
	id    int
	due   string
	steps []plannedStep
	until time.Time
	never bool
}

// capacity plans the open work of a whole workshop.
func (a *Engine) capacity(name string) ([]plannedJob, map[int]openings, error) {
	c, ok := a.config.Capacity[name]
	if !ok {
		return nil, nil, fmt.Errorf("unknown capacity %s", name)
	}
	s := &a.state
	work, station := a.resource(c.Work), a.resource(c.Station)
	jobs := a.resource(work.field(c.Job).Ref)
	job, at, hours, order := work.field(c.Job).Key, work.field(c.At).Key, work.field(c.Hours).Key, work.field(c.Order).Key
	start, due := jobs.field(c.Start).Key, jobs.field(c.Due).Key
	counts := a.inView(work, c.Scope)
	steps := map[int][]Row{}
	for _, x := range a.narrowed(s, c.Work, c.Scope) {
		if left, _ := x[hours].(float64); left > 0 && (counts == nil || counts(x)) {
			steps[num(x[job])] = append(steps[num(x[job])], x)
		}
	}
	open := map[int]openings{}
	busy := map[int][][]slot{}
	for _, x := range s.all(c.Station) {
		id := num(x["id"])
		calendar, places := 0, 1
		if c.Calendar != "" {
			calendar = num(x[station.field(c.Calendar).Key])
		}
		if c.Places != "" {
			places = max(1, num(x[station.field(c.Places).Key]))
		}
		open[id], busy[id] = a.openingsOf(s, calendar), make([][]slot, min(places, 100))
	}
	ids := slices.Collect(maps.Keys(steps))
	day := func(id int, key, none string) string {
		return cmp.Or(argString(s.find(jobs.Route, id), key), none)
	}
	slices.SortFunc(ids, func(x, y int) int {
		return cmp.Or(cmp.Compare(day(x, due, "9999"), day(y, due, "9999")), cmp.Compare(day(x, start, "9999"), day(y, start, "9999")), cmp.Compare(x, y))
	})
	now := a.now().Truncate(time.Minute)
	var out []plannedJob
	for _, id := range ids {
		from := now
		if on, e := time.ParseInLocation(time.DateOnly, day(id, start, ""), a.location()); e == nil && on.After(from) {
			from = on
		}
		list := steps[id]
		slices.SortStableFunc(list, func(x, y Row) int { return cmp.Compare(num(x[order]), num(y[order])) })
		p := plannedJob{id: id, due: day(id, due, "")}
		for _, x := range list {
			left, _ := x[hours].(float64)
			step := plannedStep{id: num(x["id"]), station: num(x[at]), hours: left}
			lanes := busy[step.station]
			best, found := slot{}, false
			for i := range lanes {
				// Try each place on a copy and keep the one that ends first.
				lane := slices.Clone(lanes[i])
				if got, ok := fit(&lane, open[step.station], from, durationOf(left)); ok && (!found || got.until.Before(best.until)) {
					best, found, step.place = got, true, i
				}
			}
			if !found {
				step.never, p.never = true, true
				p.steps = append(p.steps, step)
				break
			}
			fit(&lanes[step.place], open[step.station], from, durationOf(left))
			step.slot, from = best, best.until
			p.steps = append(p.steps, step)
			p.until = best.until
		}
		out = append(out, p)
	}
	return out, open, nil
}

// workload is the plan of a workshop for pages and API clients: when each job
// is done, and how full each station is on each day.
func (a *Engine) workload(name string, days int) (Row, error) {
	full := a.main()
	jobs, open, e := full.capacity(name)
	if e != nil {
		return nil, e
	}
	c := full.config.Capacity[name]
	station := a.resource(c.Station)
	to := full.resource(full.resource(c.Work).field(c.Job).Ref).Route
	own := a.resource(to)
	if station == nil || own == nil {
		return nil, forbidden
	}
	days = min(max(days, 1), ahead)
	zone := full.location()
	y, m, d := full.now().In(zone).Date()
	dates := []string{}
	for i := range days {
		dates = append(dates, time.Date(y, m, d+i, 0, 0, 0, 0, zone).Format(time.DateOnly))
	}
	load := map[int][]time.Duration{}
	list := []Row{}
	late := 0
	for _, j := range jobs {
		steps := []Row{}
		for _, step := range j.steps {
			row := Row{"id": step.id, "station": step.station, "place": step.place + 1, "hours": step.hours, "from": "", "until": "", "date": "", "end": ""}
			if !step.never {
				row["from"], row["until"] = step.from.UTC().Format(momentText), step.until.UTC().Format(momentText)
				row["date"], row["end"] = step.from.In(zone).Format(time.DateOnly), lastDay(step.until.In(zone))
				if load[step.station] == nil {
					load[step.station] = make([]time.Duration, days)
				}
				for i := range days {
					first, next := time.Date(y, m, d+i, 0, 0, 0, 0, zone), time.Date(y, m, d+i+1, 0, 0, 0, 0, zone)
					if step.from.After(first) {
						first = step.from
					}
					if step.until.Before(next) {
						next = step.until
					}
					load[step.station][i] += open[step.station].between(first, next)
				}
			}
			steps = append(steps, row)
		}
		x := a.state.find(to, j.id)
		if x == nil {
			continue
		}
		row := Row{"id": j.id, "title": a.recordTitle(*own, x), "href": a.recordPath(to, j.id), "row": a.context(*own, x, 1), "due": j.due, "end": "", "late": 0, "never": j.never, "steps": steps}
		if !j.never {
			end := lastDay(j.until.In(zone))
			row["end"] = end
			if due, ok := dated(j.due); ok {
				done, _ := dated(end)
				row["late"] = max(0, int(math.Round(done.Sub(due).Hours()/24)))
			}
		}
		if j.never || row["late"].(int) > 0 {
			late++
		}
		list = append(list, row)
	}
	stations := []Row{}
	for _, x := range a.state.all(c.Station) {
		id := num(x["id"])
		places := 1.0
		if c.Places != "" {
			places = max(1, float64(num(full.state.find(c.Station, id)[full.resource(c.Station).field(c.Places).Key])))
		}
		cells, free, taken := []Row{}, 0.0, 0.0
		for i := range days {
			first, next := time.Date(y, m, d+i, 0, 0, 0, 0, zone), time.Date(y, m, d+i+1, 0, 0, 0, 0, zone)
			hours, used := hoursOf(open[id].between(first, next))*places, 0.0
			if load[id] != nil {
				used = hoursOf(load[id][i])
			}
			cell := Row{"date": dates[i], "open": hours, "hours": used, "share": 0.0, "closed": hours == 0}
			if hours > 0 {
				cell["share"] = math.Round(100 * used / hours)
			}
			free, taken = free+hours, taken+used
			cells = append(cells, cell)
		}
		row := Row{"id": id, "title": a.recordTitle(*station, x), "href": a.recordPath(c.Station, id), "row": a.context(*station, x, 1), "days": cells, "open": free, "hours": math.Round(taken*1000) / 1000, "share": 0.0}
		if free > 0 {
			row["share"] = math.Round(100 * taken / free)
		}
		stations = append(stations, row)
	}
	return Row{"label": c.Label, "days": dates, "stations": stations, "jobs": list, "late": late}, nil
}

// lastDay is the day a moment closes. Midnight belongs to the day before.
func lastDay(t time.Time) string { return t.Add(-time.Second).Format(time.DateOnly) }
