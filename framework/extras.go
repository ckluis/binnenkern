package binnenkern

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// An Extra pays more for some hours of a person, such as those at night, in a
// weekend, on a closed day or above the contract. Users write the rules, since
// they differ by company and country. The hours come from the stretches of a
// document, such as the clock times of a week. Once the document is in Scope,
// the application writes down how many hours each rule gives, and they stay as
// they are when a rule changes later.
type Extra struct {
	Label string
	Scope string
	// Times are the stretches, and Link their link to the document.
	Times, Link string
	// Person is the link of the document to a person, Gets the yes or no of
	// that person that the rules count for them, Calendar their opening hours
	// with the closed days, and Contract the hours the document expects.
	Person, Gets string
	Calendar     string `json:"Calendar,omitempty"`
	Contract     string `json:"Contract,omitempty"`
	Rules        ExtraRules
	Hours        ExtraHours
}

// ExtraRules are the fields of a rule.
type ExtraRules struct {
	Resource string
	// Scope is the view of rules in use, and Sort their order.
	Scope, Sort string
	// Kind says what a rule looks at, by one of the words in Kinds.
	Kind  string
	Kinds struct{ Clock, Closed, Day, Week string }
	// Days is a choice of days and Weekdays what it means, with 1 for Monday.
	// From and To are times of the clock. Without them the whole day counts.
	Days     string
	Weekdays map[string][]int
	From, To string
	// Above is the number of hours after which overtime begins. A rule for a
	// week without one takes the contract.
	Above string
	// Percent comes on top of the pay for an hour. Of the rules for one hour
	// only the highest counts, unless a rule says Also: it adds to the others.
	Percent, Also string
	// Whole says that the hour itself is not paid yet either.
	Whole string
	// Since and Until are the first and the last day of a rule.
	Since, Until string
}

// ExtraHours are what a rule gives for a document. The application writes them.
type ExtraHours struct {
	Resource, Link, Rule string
	// Percent is copied from the rule. Hours count at that percentage, and Whole
	// are the hours that have to be paid themselves as well.
	Percent, Hours, Whole string
}

const (
	extraAction    = "@extra"
	mostExtraRules = 100
)

func (a *Engine) checkExtras() error {
	for route, p := range a.config.Extras {
		bad := func(what string) error { return fmt.Errorf("extras of %s need %s", route, what) }
		r, times, people := a.resource(route), a.resource(p.Times), a.config.People
		if r == nil || people == nil || p.Label == "" || a.isLine(route) || !a.steady(route, p.Scope) {
			return bad("a document, people and a steady view")
		}
		if _, ok := a.config.Stretches[p.Times]; !ok || times.field(p.Link) == nil || times.field(p.Link).Ref != route {
			return bad("stretches that link to the document")
		}
		who := a.resource(people.Resource)
		if f := r.field(p.Person); f == nil || f.Ref != people.Resource {
			return bad("a link to a person")
		}
		if f := who.field(p.Gets); f == nil || f.Type != "boolean" {
			return bad("a yes or no on the person")
		}
		if f := who.field(p.Calendar); p.Calendar != "" && (f == nil || a.config.Clocks == nil || f.Ref != a.config.Clocks.Hours.Resource) {
			return bad("opening hours with closed days")
		}
		if p.Contract != "" && !numeric(r.field(p.Contract)) {
			return bad("a number of hours in the contract")
		}
		q := p.Rules
		rules := a.resource(q.Resource)
		if rules == nil || a.config.Views[q.Resource][q.Scope] == nil || rules.field(q.Sort) == nil {
			return bad("rules with a view and an order")
		}
		k := q.Kinds
		kinds := []string{k.Clock, k.Closed, k.Day, k.Week}
		f := rules.field(q.Kind)
		if f == nil || f.Optional || len(f.Enum) != len(kinds) || slices.ContainsFunc(kinds, func(s string) bool { return !slices.Contains(f.Enum, s) }) || len(slices.Compact(slices.Sorted(slices.Values(kinds)))) != len(kinds) {
			return bad("four kinds of rules")
		}
		if f = rules.field(q.Days); f == nil || !f.Optional || len(f.Enum) == 0 || len(f.Enum) != len(q.Weekdays) || slices.ContainsFunc(f.Enum, func(s string) bool {
			return len(q.Weekdays[s]) == 0 || slices.ContainsFunc(q.Weekdays[s], func(n int) bool { return n < 1 || n > 7 })
		}) {
			return bad("an optional choice of days")
		}
		for _, name := range []string{q.From, q.To} {
			if f = rules.field(name); f == nil || f.Type != "string" || f.Pattern == "" || !f.Optional {
				return bad("optional times with a pattern")
			}
		}
		if f = rules.field(q.Above); !numeric(f) || !f.Optional || f.Minimum == nil || *f.Minimum < 0 {
			return bad("an optional number of hours")
		}
		if f = rules.field(q.Percent); !numeric(f) || f.Optional || f.Minimum == nil || *f.Minimum < 0 {
			return bad("a percentage")
		}
		for _, name := range []string{q.Also, q.Whole} {
			if f = rules.field(name); f == nil || f.Type != "boolean" {
				return bad("a yes or no on the rules")
			}
		}
		if f, g := rules.field(q.Since), rules.field(q.Until); f == nil || f.Type != "date" || g == nil || g.Type != "date" || !g.Optional {
			return bad("a first and an optional last day")
		}
		h := p.Hours
		out := a.resource(h.Resource)
		if out == nil || out.field(h.Link) == nil || out.field(h.Link).Ref != route || out.field(h.Rule) == nil || out.field(h.Rule).Ref != q.Resource {
			return bad("hours that link to the document and the rule")
		}
		for _, name := range []string{h.Percent, h.Hours, h.Whole} {
			if f = out.field(name); !numeric(f) || f.Formula != "" {
				return bad("numbers for the hours")
			}
		}
	}
	return nil
}

// extraRule is a rule as it is read from its record.
type extraRule struct {
	row         Row
	id          int
	kind        string
	days        []int
	from, to    string
	above       int // minutes
	percent     float64
	also, whole bool
	since       string
	until       string
}

func (r extraRule) counts(day string) bool {
	return day >= r.since && (r.until == "" || day <= r.until)
}

// extraRules reads the rules in use. Expected is the contract, in hours.
func (a *Engine) extraRules(s *State, p Extra, expected float64) []extraRule {
	q := p.Rules
	r := a.resource(q.Resource)
	key := func(name string) string { return r.field(name).Key }
	in, out := a.inView(r, q.Scope), []extraRule{}
	for _, x := range s.all(q.Resource) {
		if !in(x) || len(out) == mostExtraRules {
			continue
		}
		above, given := x[key(q.Above)].(float64)
		if !given {
			above = expected
		}
		percent, _ := x[key(q.Percent)].(float64)
		one := extraRule{row: x, id: num(x["id"]), kind: argString(x, key(q.Kind)), days: q.Weekdays[argString(x, key(q.Days))],
			from: argString(x, key(q.From)), to: argString(x, key(q.To)), above: int(math.Round(above * 60)), percent: percent,
			also: x[key(q.Also)] == true, whole: x[key(q.Whole)] == true, since: argString(x, key(q.Since)), until: argString(x, key(q.Until))}
		if one.kind == q.Kinds.Week && !given && expected <= 0 {
			continue // without a contract nobody can tell what is above it
		}
		if len(one.days) == 0 {
			one.days = []int{1, 2, 3, 4, 5, 6, 7}
		}
		out = append(out, one)
	}
	return out
}

// worked is one stretch. Day is the one it began on.
type worked struct {
	start, end time.Time
	day        string
}

// extraShare is what one rule gives.
type extraShare struct {
	rule        extraRule
	hours, base int // minutes
}

type timeWindow struct{ start, end time.Time }

// extraWindows are the times at which a rule for the clock or for closed days
// counts, around some stretches.
func extraWindows(rule extraRule, kinds struct{ Clock, Closed, Day, Week string }, closed map[string]bool, first, last time.Time, zone *time.Location) []timeWindow {
	out := []timeWindow{}
	if rule.kind != kinds.Clock && rule.kind != kinds.Closed {
		return out
	}
	// The night before the first day can still go on.
	day := time.Date(first.Year(), first.Month(), first.Day()-1, 0, 0, 0, 0, time.UTC)
	for ; dayText(day) <= dayText(last); day = day.AddDate(0, 0, 1) {
		text, week := dayText(day), int(day.Weekday())
		if week == 0 {
			week = 7
		}
		if !rule.counts(text) || rule.kind == kinds.Closed && !closed[text] || rule.kind == kinds.Clock && !slices.Contains(rule.days, week) {
			continue
		}
		next := day.AddDate(0, 0, 1)
		start, end := wallTime(zone, day.Year(), day.Month(), day.Day(), 0, 0, 0), wallTime(zone, next.Year(), next.Month(), next.Day(), 0, 0, 0)
		if rule.kind == kinds.Clock && rule.from != "" {
			start, _ = atClock(day, rule.from, zone)
			end, _ = atClock(day, rule.to, zone)
			if rule.to <= rule.from {
				end, _ = atClock(next, rule.to, zone)
			}
		}
		out = append(out, timeWindow{start, end})
	}
	return out
}

// shareExtras divides the time that somebody worked over the rules. It cuts the
// time at every moment where a rule begins or ends, so that each piece has the
// same rules from start to end.
func shareExtras(rules []extraRule, kinds struct{ Clock, Closed, Day, Week string }, closed map[string]bool, times []worked, before int, zone *time.Location) []extraShare {
	slices.SortFunc(times, func(x, y worked) int { return x.start.Compare(y.start) })
	if len(times) == 0 {
		return nil
	}
	windows := make([][]timeWindow, len(rules))
	last := times[0].end
	for _, t := range times {
		if t.end.After(last) {
			last = t.end
		}
	}
	for i, rule := range rules {
		windows[i] = extraWindows(rule, kinds, closed, times[0].start.In(zone), last.In(zone), zone)
	}
	hours, base := make([]int, len(rules)), make([]int, len(rules))
	week, days := before, map[string]int{}
	for _, t := range times {
		length := int(t.end.Sub(t.start).Minutes())
		cuts := []int{0, length}
		cut := func(n int) {
			if n > 0 && n < length {
				cuts = append(cuts, n)
			}
		}
		for i, rule := range rules {
			for _, w := range windows[i] {
				cut(int(w.start.Sub(t.start).Minutes()))
				cut(int(w.end.Sub(t.start).Minutes()))
			}
			switch rule.kind {
			case kinds.Week:
				cut(rule.above - week)
			case kinds.Day:
				cut(rule.above - days[t.day])
			}
		}
		slices.Sort(cuts)
		cuts = slices.Compact(cuts)
		for n := range len(cuts) - 1 {
			at, minutes := t.start.Add(time.Duration(cuts[n])*time.Minute), cuts[n+1]-cuts[n]
			best, whole := -1, false
			for i, rule := range rules {
				on := false
				switch rule.kind {
				case kinds.Week:
					on = rule.counts(t.day) && week+cuts[n] >= rule.above
				case kinds.Day:
					on = rule.counts(t.day) && days[t.day]+cuts[n] >= rule.above
				default:
					on = slices.ContainsFunc(windows[i], func(w timeWindow) bool { return !at.Before(w.start) && at.Before(w.end) })
				}
				if !on {
					continue
				}
				// The hour itself is paid once, however many rules ask for it.
				if rule.whole && !whole {
					base[i] += minutes
					whole = true
				}
				if rule.also {
					hours[i] += minutes
				} else if best < 0 || rule.percent > rules[best].percent {
					best = i
				}
			}
			if best >= 0 {
				hours[best] += minutes
			}
		}
		week += length
		days[t.day] += length
	}
	out := []extraShare{}
	for i, rule := range rules {
		if hours[i]+base[i] > 0 {
			out = append(out, extraShare{rule, hours[i], base[i]})
		}
	}
	return out
}

func hoursIn(minutes int) float64 { return tidy(float64(minutes) / 60) }

// extrasOf works out what the rules give for a document as it is now.
func (a *Engine) extrasOf(s *State, route string, x Row) []extraShare {
	p := a.config.Extras[route]
	r, people := a.resource(route), a.resource(a.config.People.Resource)
	person := s.find(people.Route, num(x[r.field(p.Person).Key]))
	if person == nil || person[people.field(p.Gets).Key] != true {
		return nil
	}
	expected := 0.0
	if p.Contract != "" {
		expected, _ = x[r.field(p.Contract).Key].(float64)
	}
	rules := a.extraRules(s, p, expected)
	if len(rules) == 0 {
		return nil
	}
	times := a.resource(p.Times)
	k, _ := a.stretchOf(times)
	open, list := a.inView(times, k.Open), []worked{}
	for _, y := range s.where(p.Times, times.field(p.Link).Key, x["id"]) {
		start, end, ok := k.span(y)
		if ok && open(y) && end.After(start) {
			list = append(list, worked{start, end, argString(y, k.day)})
		}
	}
	closed := map[string]bool{}
	if p.Calendar != "" {
		closed = a.closedDays(s, num(person[people.field(p.Calendar).Key]))
	}
	return shareExtras(rules, p.Rules.Kinds, closed, list, 0, a.location())
}

// closedDays are the days on which some opening hours are closed.
func (a *Engine) closedDays(s *State, calendar int) map[string]bool {
	out, h := map[string]bool{}, a.config.Clocks.Hours
	r := a.resource(h.Closed.Resource)
	for _, y := range a.lineRows(*s, r.Route, calendar) {
		out[argString(y, r.field(h.Closed.Date).Key)] = true
	}
	return out
}

// extras keeps the extra hours of a document while it is in the view Scope. It
// runs after the document was saved.
func (a *Engine) extras(s *State, r Resource, before, x Row) error {
	p, ok := a.config.Extras[r.Route]
	if !ok {
		return nil
	}
	in := a.inView(&r, p.Scope)
	now, was := in(x), in(before)
	if now == was {
		return nil
	}
	h := p.Hours
	out := *a.resource(h.Resource)
	for _, y := range slices.Clone(s.where(h.Resource, out.field(h.Link).Key, x["id"])) {
		if s.Sequences == nil {
			s.Sequences = map[string]int{}
		}
		s.Sequences[h.Resource] = max(s.Sequences[h.Resource], num(y["id"]))
		s.remove(h.Resource, num(y["id"]))
		if e := a.carry(s, out, y, nil); e != nil {
			return e
		}
	}
	if !now {
		return nil
	}
	for _, one := range a.extrasOf(s, r.Route, x) {
		values := Row{h.Link: x["id"], h.Rule: float64(one.rule.id), h.Percent: one.rule.percent, h.Hours: hoursIn(one.hours), h.Whole: hoursIn(one.base)}
		if _, e := a.applyOperation(s, out, 0, values, false, extraAction); e != nil {
			return e
		}
	}
	return nil
}

// extraHours tells whether the application writes a list from the rules.
func (a *Engine) extraHours(route string) bool {
	for _, p := range a.config.Extras {
		if p.Hours.Resource == route {
			return true
		}
	}
	return false
}

// fairExtra checks a rule before it counts, and empties what its kind does not
// look at.
func (a *Engine) fairExtra(s *State, r Resource, x Row) error {
	for _, p := range a.config.Extras {
		q := p.Rules
		if q.Resource != r.Route || s.trial {
			continue
		}
		key := func(name string) string { return r.field(name).Key }
		kind, from, to := argString(x, key(q.Kind)), argString(x, key(q.From)), argString(x, key(q.To))
		if kind != q.Kinds.Clock {
			delete(x, key(q.Days))
			delete(x, key(q.From))
			delete(x, key(q.To))
		} else if (from == "") != (to == "") {
			return fmt.Errorf("enter both times, or none for the whole day")
		} else if from != "" && from == to {
			return fmt.Errorf("%s and %s are the same. Leave both empty for the whole day", r.field(q.From).Label, strings.ToLower(r.field(q.To).Label))
		}
		if kind != q.Kinds.Week && kind != q.Kinds.Day {
			delete(x, key(q.Above))
		} else if above, _ := x[key(q.Above)].(float64); kind == q.Kinds.Day && above <= 0 {
			return fmt.Errorf("enter after how many hours a day this counts")
		}
		if until := argString(x, key(q.Until)); until != "" && until < argString(x, key(q.Since)) {
			return fmt.Errorf("%s is before %s", r.field(q.Until).Label, strings.ToLower(r.field(q.Since).Label))
		}
	}
	return nil
}

// extraList shows the extra hours of a document: what was written down when it
// came in the view Scope, or what the rules give as it is now.
func (a *Engine) extraList(route string, id any) (Row, error) {
	p, ok := a.config.Extras[route]
	if !ok {
		return nil, fmt.Errorf("%s has no extras", route)
	}
	out := Row{"label": p.Label, "fixed": false, "gets": false, "lines": []Row{}}
	// Whoever does not see the document and its hours sees no extras either.
	if a.resource(route) == nil || a.resource(p.Hours.Resource) == nil || a.state.find(route, idIn(id)) == nil {
		return out, nil
	}
	main := a.main()
	s := &main.state
	r, x := main.resource(route), main.state.find(route, idIn(id))
	if x == nil {
		return out, nil
	}
	people, lines := main.resource(a.config.People.Resource), []Row{}
	person := s.find(people.Route, num(x[r.field(p.Person).Key]))
	out["gets"] = person != nil && person[people.field(p.Gets).Key] == true
	if main.inView(r, p.Scope)(x) {
		out["fixed"] = true
		h := main.resource(p.Hours.Resource)
		for _, y := range orderBy(slices.Clone(s.where(h.Route, h.field(p.Hours.Link).Key, x["id"])), "id") {
			rule := s.find(p.Rules.Resource, num(y[h.field(p.Hours.Rule).Key]))
			lines = append(lines, extraLine(main.recordTitle(*main.resource(p.Rules.Resource), rule), y[h.field(p.Hours.Percent).Key], y[h.field(p.Hours.Hours).Key], y[h.field(p.Hours.Whole).Key]))
		}
	} else {
		for _, one := range main.extrasOf(s, route, x) {
			lines = append(lines, extraLine(main.recordTitle(*main.resource(p.Rules.Resource), one.rule.row), one.rule.percent, hoursIn(one.hours), hoursIn(one.base)))
		}
	}
	out["lines"] = lines
	return out, nil
}
func extraLine(name string, percent, hours, whole any) Row {
	p, _ := percent.(float64)
	n, _ := hours.(float64)
	w, _ := whole.(float64)
	return Row{"name": name, "percent": p, "hours": n, "whole": w, "worth": tidy(n * p / 100)}
}

// extraTrial tries the rules on one stretch that somebody makes up.
func (a *Engine) extraTrial(route string, given func(string) string) (Row, error) {
	p, ok := a.config.Extras[route]
	if !ok || a.resource(p.Rules.Resource) == nil {
		return nil, fmt.Errorf("%s has no extras", route)
	}
	number := func(name string, otherwise float64) float64 {
		n, e := strconv.ParseFloat(strings.TrimSpace(given(name)), 64)
		if e != nil || math.IsNaN(n) || n < 0 || n > 168 {
			return otherwise
		}
		return n
	}
	clock := func(name, otherwise string) string {
		if _, e := time.Parse("15:04", given(name)); e != nil || len(given(name)) != 5 {
			return otherwise
		}
		return given(name)
	}
	day, known := dated(given("day"))
	if !known {
		day, _ = dated(a.day(0))
	}
	from, to, before, contract := clock("from", "14:00"), clock("to", "23:00"), number("before", 0), number("contract", 40)
	out := Row{"day": dayText(day), "from": from, "to": to, "before": before, "contract": contract, "closed": given("closed") != "", "tried": given("from") != "", "problem": "", "hours": 0.0, "lines": []Row{}}
	main := a.main()
	zone := main.location()
	start, _ := atClock(day, from, zone)
	end, _ := atClock(day, to, zone)
	if to <= from {
		end, _ = atClock(day.AddDate(0, 0, 1), to, zone)
	}
	if from == to {
		out["problem"] = a.say("Choose two different times.")
		return out, nil
	}
	closed := map[string]bool{}
	if given("closed") != "" {
		closed[dayText(day)] = true
	}
	rules := main.extraRules(&main.state, p, contract)
	lines := []Row{}
	for _, one := range shareExtras(rules, p.Rules.Kinds, closed, []worked{{start, end, dayText(day)}}, int(math.Round(before*60)), zone) {
		lines = append(lines, extraLine(main.recordTitle(*main.resource(p.Rules.Resource), one.rule.row), one.rule.percent, hoursIn(one.hours), hoursIn(one.base)))
	}
	out["hours"], out["lines"] = tidy(hoursOf(end.Sub(start))), lines
	return out, nil
}
