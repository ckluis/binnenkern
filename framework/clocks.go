package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Clocks measure how long something takes against a promise, such as the first
// answer to a customer. A clock runs from the moment a record is added. It
// counts opening hours only, stands still while the record waits for somebody
// else, and stops once the record is where it has to be.
type Clocks struct {
	// Hours are the opening hours people keep as records.
	Hours *OpeningHours `json:"Hours,omitempty"`
	Items map[string]Clock
}

// Clock names the views and fields of one clock. The application sets every
// field but Target and Calendar.
type Clock struct {
	Label, Resource string
	// Done is the view of records that reached the target. Paused is the view
	// of those that wait for somebody else.
	Done   string
	Paused string `json:"Paused,omitempty"`
	// Target is the number of hours allowed. Calendar links to the opening
	// hours, and without it every hour counts.
	Target   string
	Calendar string `json:"Calendar,omitempty"`
	// Since is when the clock last started, and Spent the hours before then.
	// Due is when the target ends, while the clock runs.
	Since, Spent, Due, Stopped, State string
}

// OpeningHours are records with a line for each opening and each closed day.
type OpeningHours struct {
	Resource string
	Days     struct{ Resource, Day, From, To string }
	Closed   struct{ Resource, Date string }
}

const (
	clockRunning = "Running"
	clockPaused  = "Paused"
	clockMet     = "Met"
	clockMissed  = "Missed"
	clockDone    = "Done"

	// momentText sorts in the order of time.
	momentText = "2006-01-02T15:04:05Z"
	// farthest is how many days ahead a target is looked for.
	farthest = 800
)

var (
	clockStates = []string{clockRunning, clockPaused, clockMet, clockMissed, clockDone}
	dayNames    = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	clockTime   = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$|^24:00$`)
	hoursAhead  = regexp.MustCompile(`^in([1-9][0-9]{0,2})hours$`)
	hoursBack   = regexp.MustCompile(`^last([1-9][0-9]{0,2})hours$`)
)

// now is the present moment. Tests can set it.
func (a *Engine) now() time.Time {
	if at := a.main().opt.Now; at != nil {
		return at().UTC()
	}
	return time.Now().UTC()
}

// timed tells whether a value in a view changes with the time of the day.
func timed(v string) bool { return v == "now" || hoursAhead.MatchString(v) || hoursBack.MatchString(v) }

func (a *Engine) checkClocks() error {
	c := a.config.Clocks
	if c == nil {
		return nil
	}
	if h := c.Hours; h != nil {
		text := func(route, name string) bool {
			f := a.resource(route).fieldOrNil(name)
			return f != nil && f.Type == "string" && !f.Optional && !f.protected()
		}
		day, off := a.resource(h.Days.Resource).fieldOrNil(h.Days.Day), a.resource(h.Closed.Resource).fieldOrNil(h.Closed.Date)
		if a.resource(h.Resource) == nil || a.config.Lines[h.Days.Resource].Parent != h.Resource || a.config.Lines[h.Closed.Resource].Parent != h.Resource {
			return fmt.Errorf("opening hours need a resource with lines for the days and for the closed days")
		}
		if day == nil || len(day.Enum) == 0 || slices.ContainsFunc(day.Enum, func(v string) bool { return !slices.Contains(dayNames, v) }) || !text(h.Days.Resource, h.Days.From) || !text(h.Days.Resource, h.Days.To) || off == nil || off.Type != "date" || off.Optional {
			return fmt.Errorf("opening hours need a weekday with a time from and to, and a date for closed days")
		}
	}
	taken := map[string]bool{}
	for name, x := range c.Items {
		bad := func(why string) error { return fmt.Errorf("clock %s %s", name, why) }
		r := a.resource(x.Resource)
		if !ident.MatchString(name) || x.Label == "" || r == nil || a.isLine(x.Resource) {
			return bad("needs a label and a resource")
		}
		for _, view := range []string{x.Done, x.Paused} {
			if view == "" && x.Done != "" {
				continue
			}
			rules := a.config.Views[x.Resource][view]
			if len(rules) == 0 {
				return bad(fmt.Sprintf("names unknown view %q", view))
			}
			for _, rule := range rules {
				if f := r.field(rule.Field); f == nil || f.Managed || f.Formula != "" || slices.ContainsFunc(rule.Values, func(v string) bool { return a.resolveDay(v) != v }) {
					return bad("needs views of stored values that do not change with the day")
				}
			}
		}
		if f := r.field(x.Target); f == nil || f.Type != "number" || f.Formula != "" || f.Managed || f.protected() {
			return bad("needs a number of hours as its target")
		}
		if f := r.field(x.Calendar); x.Calendar != "" && (c.Hours == nil || f == nil || f.Ref != c.Hours.Resource) {
			return bad("needs a link to opening hours")
		}
		for _, name := range []string{x.Since, x.Due, x.Stopped, x.Spent, x.State} {
			f := r.field(name)
			kind := "string"
			if name == x.Spent {
				kind = "number"
			}
			if f == nil || f.Type != kind || !f.Derived || !f.Optional || f.From != "" || f.Follows != "" || f.protected() || taken[name] {
				return bad(fmt.Sprintf("needs an optional derived field of its own instead of %q", name))
			}
			taken[name] = true
		}
		if !slices.Equal(r.field(x.State).Enum, clockStates) {
			return bad(fmt.Sprintf("needs the states %s", strings.Join(clockStates, ", ")))
		}
	}
	return nil
}

// openings are the hours of one calendar, ready to count with.
type openings struct {
	always bool
	zone   *time.Location
	days   [7][][2]int
	closed map[string]bool
}

func (a *Engine) openingsOf(s *State, id int) openings {
	out := openings{always: true, zone: a.location()}
	c := a.config.Clocks
	if c == nil || c.Hours == nil || id == 0 {
		return out
	}
	h := c.Hours
	out.always, out.closed = false, map[string]bool{}
	r := a.resource(h.Days.Resource)
	minutes := func(v string) int {
		return parseID(strings.TrimPrefix(v[:2], "0"))*60 + parseID(strings.TrimPrefix(v[3:], "0"))
	}
	for _, x := range a.lineRows(*s, r.Route, id) {
		from, to := argString(x, r.field(h.Days.From).Key), argString(x, r.field(h.Days.To).Key)
		if day := slices.Index(dayNames, argString(x, r.field(h.Days.Day).Key)); day >= 0 && clockTime.MatchString(from) && clockTime.MatchString(to) {
			out.days[day] = append(out.days[day], [2]int{minutes(from), minutes(to)})
		}
	}
	for i, list := range out.days {
		slices.SortFunc(list, func(x, y [2]int) int { return cmp.Compare(x[0], y[0]) })
		joined := [][2]int{}
		for _, x := range list {
			// Hours that overlap count once.
			if n := len(joined) - 1; n >= 0 && x[0] <= joined[n][1] {
				joined[n][1] = max(joined[n][1], x[1])
			} else if x[1] > x[0] {
				joined = append(joined, x)
			}
		}
		out.days[i] = joined
	}
	r = a.resource(h.Closed.Resource)
	for _, x := range a.lineRows(*s, r.Route, id) {
		out.closed[argString(x, r.field(h.Closed.Date).Key)] = true
	}
	return out
}

// on gives the times that are open on the day of t.
func (o openings) on(t time.Time) [][2]time.Time {
	y, m, d := t.In(o.zone).Date()
	if o.closed[time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)] {
		return nil
	}
	var out [][2]time.Time
	for _, x := range o.days[time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Weekday()] {
		out = append(out, [2]time.Time{time.Date(y, m, d, 0, x[0], 0, 0, o.zone), time.Date(y, m, d, 0, x[1], 0, 0, o.zone)})
	}
	return out
}
func (o openings) next(t time.Time) time.Time {
	y, m, d := t.In(o.zone).Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, o.zone)
}

// between counts the open time from one moment to another.
func (o openings) between(from, until time.Time) time.Duration {
	if !until.After(from) {
		return 0
	}
	if o.always {
		return until.Sub(from)
	}
	var sum time.Duration
	for t, n := from, 0; t.Before(until) && n < 20*farthest; t, n = o.next(t), n+1 {
		for _, x := range o.on(t) {
			start, end := x[0], x[1]
			if start.Before(from) {
				start = from
			}
			if end.After(until) {
				end = until
			}
			if end.After(start) {
				sum += end.Sub(start)
			}
		}
	}
	return sum
}

// after is the moment at which that much open time has passed.
func (o openings) after(from time.Time, left time.Duration) (time.Time, bool) {
	if o.always || left <= 0 {
		return from.Add(left), true
	}
	for t, n := from, 0; n < farthest; t, n = o.next(t), n+1 {
		for _, x := range o.on(t) {
			start := x[0]
			if start.Before(from) {
				start = from
			}
			if open := x[1].Sub(start); open >= left {
				return start.Add(left), true
			} else if open > 0 {
				left -= open
			}
		}
	}
	return time.Time{}, false
}

func hoursOf(d time.Duration) float64 { return math.Round(d.Hours()*1000) / 1000 }
func durationOf(v any) time.Duration {
	n, _ := v.(float64)
	return time.Duration(n * float64(time.Hour)).Round(time.Second)
}
func momentOf(v any) (time.Time, bool) {
	text, _ := v.(string)
	t, e := time.Parse(time.RFC3339, text)
	return t, e == nil
}

type clockKeys struct {
	Clock
	name, target, calendar, since, spent, due, stopped, state string
}

// clocks lists the clocks of a resource in a fixed order.
func (a *Engine) clocks(route string) []clockKeys {
	if a.config.Clocks == nil {
		return nil
	}
	var out []clockKeys
	for _, name := range slices.Sorted(maps.Keys(a.config.Clocks.Items)) {
		x := a.config.Clocks.Items[name]
		if x.Resource != route {
			continue
		}
		r := a.resource(route)
		k := func(name string) string {
			if f := r.field(name); f != nil {
				return f.Key
			}
			return ""
		}
		out = append(out, clockKeys{x, name, k(x.Target), k(x.Calendar), k(x.Since), k(x.Spent), k(x.Due), k(x.Stopped), k(x.State)})
	}
	return out
}

// retime brings the clocks of a record up to date after a change to it.
func (a *Engine) retime(s *State, r Resource, before, x Row) {
	for _, c := range a.clocks(r.Route) {
		now := a.now().Truncate(time.Second)
		done := a.inView(&r, c.Done)(x)
		paused := !done && c.Paused != "" && a.inView(&r, c.Paused)(x)
		since, running := momentOf(x[c.since])
		if (done || paused) && running {
			// The hours up to now count with the calendar that was in force.
			spent := durationOf(x[c.spent]) + a.openingsOf(s, num(before[c.calendar])).between(since, now)
			x[c.spent] = hoursOf(spent)
			delete(x, c.since)
		}
		if x[c.spent] == nil {
			x[c.spent] = 0.0
		}
		switch {
		case done:
			if x[c.stopped] == nil {
				x[c.stopped] = now.Format(momentText)
			}
			delete(x, c.due)
			x[c.state] = clockDone
			if x[c.target] != nil {
				if x[c.state] = clockMet; x[c.spent].(float64) > x[c.target].(float64) {
					x[c.state] = clockMissed
				}
			}
		case paused:
			delete(x, c.stopped)
			delete(x, c.due)
			x[c.state] = clockPaused
		default:
			delete(x, c.stopped)
			if !running {
				x[c.since] = now.Format(momentText)
			}
			x[c.state] = clockRunning
			a.promise(s, c, x)
		}
	}
}

// promise works out when the target of a running clock ends.
func (a *Engine) promise(s *State, c clockKeys, x Row) {
	delete(x, c.due)
	since, ok := momentOf(x[c.since])
	if x[c.target] == nil || !ok {
		return
	}
	if due, found := a.openingsOf(s, num(x[c.calendar])).after(since, durationOf(x[c.target])-durationOf(x[c.spent])); found {
		x[c.due] = due.UTC().Format(momentText)
	}
}

// wind gives records from before a clock existed, and examples, what they
// lack. Whatever happened before is not measured.
func (a *Engine) wind(s *State) {
	if a.config.Clocks == nil {
		return
	}
	for i := range a.model {
		r := a.model[i]
		clocks := a.clocks(r.Route)
		if len(clocks) == 0 {
			continue
		}
		for x := range rested(a, s, a.each(s, r.Route)) {
			for _, c := range clocks {
				if x[c.target] == nil && x[c.state] == nil {
					if v := a.inherited(*s, r, *r.field(c.Target), x); v != nil {
						x = s.edit(r.Route, num(x["id"]))
						x[c.target] = v
					}
				}
				switch {
				case x[c.state] == nil:
					y := s.edit(r.Route, num(x["id"]))
					a.retime(s, r, maps.Clone(x), y)
				case x[c.state] == clockRunning && x[c.due] == nil && x[c.target] != nil:
					a.promise(s, c, s.edit(r.Route, num(x["id"])))
				}
			}
		}
	}
}

// reset moves the targets of running clocks after a change to opening hours.
func (a *Engine) reset(s *State, r Resource, id int) {
	c := a.config.Clocks
	if c == nil || c.Hours == nil || c.Hours.Resource != r.Route || s.draft != "" {
		return
	}
	for i := range a.model {
		for _, k := range a.clocks(a.model[i].Route) {
			if k.calendar == "" {
				continue
			}
			for _, x := range slices.Clone(s.where(k.Resource, k.calendar, float64(id))) {
				if x[k.state] != clockRunning {
					continue
				}
				y := maps.Clone(x)
				a.promise(s, k, y)
				if y[k.due] != x[k.due] {
					z := s.edit(k.Resource, num(x["id"]))
					delete(z, k.due)
					maps.Copy(z, y)
					a.touch(a.model[i], z)
				}
			}
		}
	}
}

// clocksOf describes the clocks of a record for a page.
func (a *Engine) clocksOf(route string, x Row) []Row {
	r := a.resource(route)
	if r == nil || x == nil {
		return nil
	}
	// A page has the id of its record, and a row of a list only its own field.
	full, id, out := a.writer(), num(cmp.Or(x["id"], x[r.prefix()+"_id"])), []Row{}
	for _, c := range full.clocks(route) {
		if r.field(c.State) == nil || r.field(c.Spent) == nil {
			continue
		}
		stored := full.state.find(route, id)
		if stored == nil || a.state.find(route, id) == nil {
			return nil
		}
		o, now := full.openingsOf(&full.state, num(stored[c.calendar])), a.now()
		state, spent := argString(stored, c.state), durationOf(stored[c.spent])
		if since, ok := momentOf(stored[c.since]); ok {
			spent += o.between(since, now)
		}
		y := Row{"name": c.name, "label": a.say(c.Label), "state": state, "spent": spanText(a.words(), spent), "due": argString(stored, c.due), "stopped": argString(stored, c.stopped), "target": "", "left": "", "share": 0, "late": false, "close": false, "tone": ""}
		if v := stored[c.target]; v != nil {
			target := durationOf(v)
			left := target - spent
			y["target"], y["left"] = spanText(a.words(), target), spanText(a.words(), max(left, -left))
			if target > 0 {
				y["share"] = int(min(100, 100*spent/target))
			}
			due, ok := momentOf(stored[c.due])
			open := state == clockRunning || state == clockPaused
			late := left < 0 || ok && !due.After(now)
			y["late"] = open && late
			y["close"] = open && !late && left*4 <= target
		}
		switch {
		case y["late"] == true || state == clockMissed:
			y["tone"] = "late"
		case state == clockMet || state == clockDone:
			y["tone"] = "met"
		case state == clockPaused:
			y["tone"] = "paused"
		case y["close"] == true:
			y["tone"] = "close"
		}
		out = append(out, y)
	}
	return out
}

// spanText writes a length of time the way people say it.
func spanText(p *phrases, d time.Duration) string {
	m := int(d.Round(time.Minute).Minutes())
	switch {
	case m < 60:
		return p.with("{1} min", strconv.Itoa(m))
	case m%60 == 0 || m >= 24*60:
		return p.with("{1} h", strconv.Itoa((m+30)/60))
	}
	return p.with("{1} h {2} min", strconv.Itoa(m/60), strconv.Itoa(m%60))
}

// hoursSince is how long ago a moment was, or 0 for one that is still to come.
func (a *Engine) hoursSince(v any) float64 {
	at, ok := momentOf(v)
	if !ok {
		return 0
	}
	return hoursOf(max(0, a.now().Sub(at)))
}
