package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"time"
)

// A Range is a record that covers days in a row for a person, such as leave.
// The application counts the working days in it, by the opening hours the
// person keeps, or from Monday to Friday without any. Two ranges in the view
// Open cannot cover the same day of one person.
type Range struct {
	Label               string
	Person, From, Until string
	Days                string
	Calendar            string `json:"Calendar,omitempty"`
	// HalfFirst leaves out the morning of the first day, and HalfLast the
	// afternoon of the last one.
	HalfFirst string `json:"HalfFirst,omitempty"`
	HalfLast  string `json:"HalfLast,omitempty"`
	Open      string
	// Public is the view of ranges everyone sees as days away, without the
	// record itself or its reason. Present is the view of people on the page.
	Public  string
	Present string `json:"Present,omitempty"`
}

// An Allowance gives people a right to days of a Range, per kind and period. Its
// key is the resource of the range. A right can build up over the months, and
// what is left moves on to the next period, within the limits of its kind.
type Allowance struct {
	Kind string
	// Counts is the view of ranges that use days. Link is where the
	// application keeps the right they use.
	Counts, Link string
	Rights       struct {
		Resource, Person, Kind, From, Until, Days string
		// Monthly makes the days build up. Carried is what came along from the
		// period before, usable through Lapses if that has a day.
		Monthly, Carried, Lapses string
	}
	// Tracked marks the kinds that need a right. Carry is how many days move
	// on at most, for Months months, and Below how far a balance may go under
	// zero.
	Kinds struct{ Tracked, Carry, Months, Below string }
}

const longestRange = 366

func (a *Engine) checkRanges() error {
	for route, g := range a.config.Ranges {
		r := a.resource(route)
		bad := func(what string) error { return fmt.Errorf("days of %s need %s", route, what) }
		if r == nil || a.isLine(route) || g.Label == "" || a.config.People == nil {
			return bad("a label and people")
		}
		if f := r.field(g.Person); f == nil || f.Ref != a.config.People.Resource || f.Optional || f.protected() {
			return bad("a person")
		}
		for _, name := range []string{g.From, g.Until} {
			if f := r.field(name); f == nil || f.Type != "date" || f.Optional || f.Derived || f.protected() {
				return bad("a first and a last day")
			}
		}
		if f := r.field(g.Days); f == nil || f.Type != "number" || !f.Derived || f.Formula != "" || f.From != "" || f.Follows != "" {
			return bad("a derived number of days")
		}
		if f := r.field(g.Calendar); g.Calendar != "" && (f == nil || a.config.Clocks == nil || a.config.Clocks.Hours == nil || f.Ref != a.config.Clocks.Hours.Resource) {
			return bad("a link to opening hours")
		}
		for _, name := range []string{g.HalfFirst, g.HalfLast} {
			if f := r.field(name); name != "" && (f == nil || f.Type != "boolean") {
				return bad("yes/no fields for half days")
			}
		}
		if a.config.Views[route][g.Open] == nil || a.config.Views[route][g.Public] == nil || g.Present != "" && a.config.Views[a.config.People.Resource][g.Present] == nil {
			return bad("known views")
		}
	}
	for route, b := range a.config.Allowances {
		r, g := a.resource(route), a.config.Ranges[route]
		bad := func(what string) error { return fmt.Errorf("the balance of %s needs %s", route, what) }
		if r == nil || g.Person == "" {
			return bad("ranges of days")
		}
		h, k := b.Rights, b.Kinds
		rights := a.resource(h.Resource)
		if rights == nil || a.isLine(h.Resource) {
			return bad("records with rights")
		}
		kind, link := r.field(b.Kind), r.field(b.Link)
		if kind == nil || kind.Ref == "" || kind.Optional || a.config.Views[route][b.Counts] == nil {
			return bad("a kind and a view that counts")
		}
		if link == nil || link.Ref != h.Resource || !link.Derived || !link.Optional || link.Infer != nil || link.From != "" || link.Follows != "" {
			return bad("a derived link to the right it uses")
		}
		if f, m := rights.field(h.Person), rights.field(h.Kind); f == nil || f.Ref != a.config.People.Resource || f.Optional || m == nil || m.Ref != kind.Ref || m.Optional {
			return bad("rights per person and kind")
		}
		for _, name := range []string{h.From, h.Until} {
			if f := rights.field(name); f == nil || f.Type != "date" || f.Optional || f.protected() {
				return bad("a period for each right")
			}
		}
		for _, name := range []string{h.Days, h.Carried} {
			if f := rights.field(name); !numeric(f) || f.Formula != "" {
				return bad("numbers of days")
			}
		}
		if f := rights.field(h.Monthly); f == nil || f.Type != "boolean" {
			return bad("a yes/no field for building up")
		}
		if f := rights.field(h.Lapses); f == nil || f.Type != "date" || !f.Optional {
			return bad("an optional day on which carried days lapse")
		}
		kinds := a.resource(kind.Ref)
		if f := kinds.field(k.Tracked); f == nil || f.Type != "boolean" {
			return bad("a yes/no field for kinds with a right")
		}
		for _, name := range []string{k.Carry, k.Months, k.Below} {
			if f := kinds.field(name); !numeric(f) || f.protected() {
				return bad("limits per kind")
			}
		}
	}
	return nil
}

// workday tells whether somebody with these opening hours works on a day.
func (o openings) workday(t time.Time) bool {
	if o.always {
		return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday
	}
	y, m, d := t.Date()
	return len(o.on(time.Date(y, m, d, 12, 0, 0, 0, o.zone))) > 0
}

// countDays counts the working days of a range.
func (a *Engine) countDays(s *State, r Resource, before, x Row) error {
	g, ok := a.config.Ranges[r.Route]
	if !ok {
		return nil
	}
	from, until, days := r.field(g.From).Key, r.field(g.Until).Key, r.field(g.Days).Key
	keys := []string{from, until}
	for _, name := range []string{g.Calendar, g.HalfFirst, g.HalfLast} {
		if name != "" {
			keys = append(keys, r.field(name).Key)
		}
	}
	if x[days] != nil && !slices.ContainsFunc(keys, func(k string) bool { return before[k] != x[k] }) {
		return nil
	}
	first, ok1 := dated(x[from])
	last, ok2 := dated(x[until])
	if !ok1 || !ok2 {
		x[days] = 0.0
		return nil
	}
	if last.Before(first) {
		return fmt.Errorf("%s cannot be before %s", r.field(g.Until).Label, strings.ToLower(r.field(g.From).Label))
	}
	if last.Sub(first).Hours()/24 >= longestRange {
		return fmt.Errorf("a period can cover a year at most")
	}
	n := a.workdays(s, r, g, x, first, last)
	if n == 0 {
		return fmt.Errorf("there are no working days from %s to %s", readableDay(argString(x, from)), readableDay(argString(x, until)))
	}
	x[days] = n
	return nil
}
func (a *Engine) hoursFor(s *State, r Resource, g Range, x Row) openings {
	id := 0
	if g.Calendar != "" {
		id = num(x[r.field(g.Calendar).Key])
	}
	return a.openingsOf(s, id)
}

// workdays counts the days of a record between two days of its range.
func (a *Engine) workdays(s *State, r Resource, g Range, x Row, from, until time.Time) float64 {
	hours, n := a.hoursFor(s, r, g, x), 0.0
	for t := from; !t.After(until); t = t.AddDate(0, 0, 1) {
		if hours.workday(t) {
			n += a.part(r, g, x, dayText(t))
		}
	}
	return n
}

// part is how much of a day a range takes: all of it, half or nothing.
func (a *Engine) part(r Resource, g Range, x Row, day string) float64 {
	from, until := argString(x, r.field(g.From).Key), argString(x, r.field(g.Until).Key)
	if day < from || day > until {
		return 0
	}
	if day == from && g.HalfFirst != "" && x[r.field(g.HalfFirst).Key] == true || day == until && g.HalfLast != "" && x[r.field(g.HalfLast).Key] == true {
		return 0.5
	}
	return 1
}

// apart refuses a second range on the same day, and finds the right a range
// uses. It runs once the record itself is complete.
func (a *Engine) apart(s *State, r Resource, before, x Row, create bool) error {
	g, ok := a.config.Ranges[r.Route]
	if !ok {
		return nil
	}
	person, from, until := r.field(g.Person).Key, r.field(g.From).Key, r.field(g.Until).Key
	_, ok1 := dated(x[from])
	_, ok2 := dated(x[until])
	if !ok1 || !ok2 || x[person] == nil {
		return nil
	}
	moved := create || before[person] != x[person] || before[from] != x[from] || before[until] != x[until] || before[r.field(g.Days).Key] != x[r.field(g.Days).Key]
	open := a.inView(&r, g.Open)
	if open(x) && (moved || !open(before)) {
		for _, y := range s.where(r.Route, person, x[person]) {
			if y["id"] == x["id"] || !open(y) || argString(y, from) > argString(x, until) || argString(y, until) < argString(x, from) {
				continue
			}
			first, last := max(argString(x, from), argString(y, from)), min(argString(x, until), argString(y, until))
			if first == last && a.part(r, g, x, first)+a.part(r, g, y, first) <= 1 {
				continue
			}
			return fmt.Errorf("there is a request for %s already", periodText(argString(y, from), argString(y, until)))
		}
	}
	return a.useRight(s, r, g, before, x, moved)
}
func periodText(from, until string) string {
	if from == until {
		return readableDay(from)
	}
	return readableDay(from) + " to " + readableDay(until)
}

func (a *Engine) useRight(s *State, r Resource, g Range, before, x Row, moved bool) error {
	b, ok := a.config.Allowances[r.Route]
	if !ok {
		return nil
	}
	kind, link := r.field(b.Kind), r.field(b.Link).Key
	counts := a.inView(&r, b.Counts)
	entered := counts(x) && !counts(before)
	if !moved && before[kind.Key] == x[kind.Key] && !entered {
		return nil
	}
	kinds := a.resource(kind.Ref)
	of := s.find(kind.Ref, num(x[kind.Key]))
	delete(x, link)
	if of == nil || of[kinds.field(b.Kinds.Tracked).Key] != true {
		return nil
	}
	rights, h := a.resource(b.Rights.Resource), b.Rights
	first, last := argString(x, r.field(g.From).Key), argString(x, r.field(g.Until).Key)
	name := a.recordTitle(*kinds, of)
	var right Row
	for _, y := range s.where(h.Resource, rights.field(h.Person).Key, x[r.field(g.Person).Key]) {
		begins, ends := argString(y, rights.field(h.From).Key), argString(y, rights.field(h.Until).Key)
		if y[rights.field(h.Kind).Key] != x[kind.Key] || first < begins || first > ends {
			continue
		}
		if last > ends {
			return fmt.Errorf("the right to %s runs through %s. Ask for the days after that separately", strings.ToLower(name), readableDay(ends))
		}
		right = y
	}
	if right == nil {
		return fmt.Errorf("there is no right to %s on %s", strings.ToLower(name), readableDay(first))
	}
	x[link] = right["id"]
	if !counts(x) || s.trial && x[r.field(g.Days).Key] == nil {
		return nil
	}
	uses := []Row{x}
	for _, y := range s.where(r.Route, link, right["id"]) {
		if y["id"] != x["id"] && counts(y) {
			uses = append(uses, y)
		}
	}
	below := decimal(of[kinds.field(b.Kinds.Below).Key])
	// Later days that are taken already have to stay covered as well.
	for _, y := range uses {
		day := argString(y, r.field(g.From).Key)
		if day < first {
			continue
		}
		left := a.leftOn(b, g, &r, rights, right, uses, day)
		if new(big.Rat).Add(left, below).Sign() < 0 {
			before := new(big.Rat).Add(left, decimal(x[r.field(g.Days).Key]))
			if before.Sign() < 0 {
				before = new(big.Rat)
			}
			on := readableDay(first)
			if day != first {
				on = readableDay(day) + ", counting what is taken by then"
			}
			return fmt.Errorf("this takes %s of %s, and %s are left on %s", daysText(x[r.field(g.Days).Key]), strings.ToLower(name), daysText(roundDays(before)), on)
		}
	}
	return nil
}
func roundDays(n *big.Rat) float64 {
	v, _ := n.Float64()
	return math.Round(v*100) / 100
}
func daysText(v any) string {
	if v == 1.0 {
		return "1 day"
	}
	return plain(v) + " days"
}

// built is what a right has built up on a day. Each month counts from its
// first day, or from the day the right begins.
func (b Allowance) built(rights *Resource, right Row, day string) *big.Rat {
	h := b.Rights
	all := decimal(right[rights.field(h.Days).Key])
	from, _ := dated(right[rights.field(h.From).Key])
	until, ok := dated(right[rights.field(h.Until).Key])
	now, ok2 := dated(day)
	if right[rights.field(h.Monthly).Key] != true || !ok || !ok2 || !now.Before(until) {
		return all
	}
	if now.Before(from) {
		return new(big.Rat)
	}
	end := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	if end.After(until) {
		end = until
	}
	whole := monthsIn(from, until)
	if whole.Sign() == 0 {
		return all
	}
	return new(big.Rat).Quo(new(big.Rat).Mul(all, monthsIn(from, end)), whole)
}

// leftOn is the balance of a right on a day, after the ranges that began by
// then. Days that lapse are the ones carried along, and they are used first.
func (a *Engine) leftOn(b Allowance, g Range, r, rights *Resource, right Row, uses []Row, day string) *big.Rat {
	from, days := r.field(g.From).Key, r.field(g.Days).Key
	carried, lapses := decimal(right[rights.field(b.Rights.Carried).Key]), argString(right, rights.field(b.Rights.Lapses).Key)
	used, early := new(big.Rat), new(big.Rat)
	for _, y := range uses {
		if argString(y, from) <= day {
			used.Add(used, decimal(y[days]))
		}
		if argString(y, from) <= lapses {
			early.Add(early, decimal(y[days]))
		}
	}
	if lapses != "" && day > lapses && early.Cmp(carried) < 0 {
		carried = early
	}
	out := b.built(rights, right, day)
	return out.Sub(new(big.Rat).Add(out, carried), used)
}

// carryRights counts ranges again when a day was closed, and moves what is left of
// a right on to the next period.
func (a *Engine) carryRights(s *State, all bool) error {
	if c := a.config.Clocks; c != nil && c.Hours != nil && !all && s.touched != nil && len(s.touched[c.Hours.Closed.Resource])+len(s.touched[c.Hours.Days.Resource]) > 0 {
		for _, route := range slices.Sorted(maps.Keys(a.config.Ranges)) {
			g, r := a.config.Ranges[route], a.resource(route)
			days, today := r.field(g.Days).Key, a.day(0)
			if g.Calendar == "" {
				continue
			}
			for _, x := range slices.Clone(a.narrowed(s, route, g.Open)) {
				first, ok1 := dated(x[r.field(g.From).Key])
				last, ok2 := dated(x[r.field(g.Until).Key])
				if !ok1 || !ok2 || dayText(last) < today || !a.inView(r, g.Open)(x) {
					continue
				}
				if n := a.workdays(s, *r, g, x, first, last); n != x[days] {
					if _, e := a.settleRow(s, *r, num(x["id"]), Row{days: n}); e != nil {
						return e
					}
				}
			}
		}
	}
	if all {
		if e := a.completeRanges(s); e != nil {
			return e
		}
	}
	for _, route := range slices.Sorted(maps.Keys(a.config.Allowances)) {
		if e := a.moveOnRights(s, route, all); e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) moveOnRights(s *State, route string, all bool) error {
	b, g, r := a.config.Allowances[route], a.config.Ranges[route], a.resource(route)
	h := b.Rights
	rights, kinds := a.resource(h.Resource), a.resource(r.field(b.Kind).Ref)
	person, kind, from, until := rights.field(h.Person).Key, rights.field(h.Kind).Key, rights.field(h.From).Key, rights.field(h.Until).Key
	link := r.field(b.Link).Key
	type pair struct{ person, kind any }
	touched := map[pair]bool{}
	note := func(x Row) {
		if x != nil {
			touched[pair{x[person], x[kind]}] = true
		}
	}
	if all || s.touched == nil {
		for x := range a.each(s, h.Resource) {
			note(x)
		}
	} else {
		for id := range s.touched[h.Resource] {
			note(s.find(h.Resource, id))
		}
		for id := range s.touched[route] {
			for _, x := range []Row{a.state.find(route, id), s.find(route, id)} {
				if x != nil && x[link] != nil {
					note(s.find(h.Resource, num(x[link])))
				}
			}
		}
	}
	order := slices.Collect(maps.Keys(touched))
	slices.SortFunc(order, func(x, y pair) int {
		return cmp.Or(cmp.Compare(num(x.person), num(y.person)), cmp.Compare(num(x.kind), num(y.kind)))
	})
	counts := a.inView(r, b.Counts)
	for _, p := range order {
		of := s.find(kinds.Route, num(p.kind))
		list := slices.DeleteFunc(slices.Clone(s.where(h.Resource, person, p.person)), func(x Row) bool { return x[kind] != p.kind })
		slices.SortFunc(list, func(x, y Row) int { return cmp.Compare(argString(x, from), argString(y, from)) })
		for i, x := range list {
			if argString(x, until) < argString(x, from) {
				return fmt.Errorf("a right has to end after it begins")
			}
			if i == 0 {
				continue
			}
			last := s.find(h.Resource, num(list[i-1]["id"]))
			if argString(x, from) <= argString(last, until) {
				return fmt.Errorf("there is a right to %s for %s already", strings.ToLower(a.recordTitle(*kinds, of)), periodText(argString(last, from), argString(last, until)))
			}
			ends, _ := dated(last[until])
			if dayText(ends.AddDate(0, 0, 1)) != argString(x, from) || of == nil {
				continue
			}
			var uses []Row
			for _, y := range s.where(route, link, last["id"]) {
				if counts(y) {
					uses = append(uses, y)
				}
			}
			n := max(0, min(roundDays(a.leftOn(b, g, r, rights, last, uses, argString(last, until))), amountOf(of[kinds.field(b.Kinds.Carry).Key])))
			values := Row{rights.field(h.Carried).Key: n, rights.field(h.Lapses).Key: nil}
			if months := num(of[kinds.field(b.Kinds.Months).Key]); months > 0 {
				begin, _ := dated(x[from])
				end, _ := dated((&Span{}).of(begin, months))
				values[rights.field(h.Lapses).Key] = dayText(end.AddDate(0, 0, -1))
			}
			if !slices.ContainsFunc(slices.Collect(maps.Keys(values)), func(k string) bool { return x[k] != values[k] }) {
				continue
			}
			if _, e := a.settleRow(s, *rights, num(x["id"]), values); e != nil {
				return e
			}
		}
	}
	return nil
}

// anyID accepts an id from a record or one written in a template.
func anyID(v any) int {
	if n, ok := v.(int); ok {
		return n
	}
	return num(v)
}
func amountOf(v any) float64 { n, _ := v.(float64); return n }

// allowance describes a right on a day for a page: what it built up, what was
// taken by then, what is planned after, and what is left.
func (a *Engine) allowance(route string, id any, day string) (Row, error) {
	b, ok := a.config.Allowances[route]
	if !ok {
		return nil, fmt.Errorf("%s has no balance", route)
	}
	g, main := a.config.Ranges[route], a.main()
	r, rights := main.resource(route), main.resource(b.Rights.Resource)
	if a.state.find(b.Rights.Resource, anyID(id)) == nil {
		return nil, missing
	}
	right := main.state.find(b.Rights.Resource, anyID(id))
	if _, ok := dated(day); !ok {
		day = a.day(0)
	}
	// Outside its period a right shows how it began or how it ended.
	day = min(max(day, argString(right, rights.field(b.Rights.From).Key)), argString(right, rights.field(b.Rights.Until).Key))
	var uses []Row
	counts := main.inView(r, b.Counts)
	taken, planned := new(big.Rat), new(big.Rat)
	for _, y := range main.state.where(route, r.field(b.Link).Key, right["id"]) {
		if !counts(y) {
			continue
		}
		uses = append(uses, y)
		if n := decimal(y[r.field(g.Days).Key]); argString(y, r.field(g.From).Key) <= day {
			taken.Add(taken, n)
		} else {
			planned.Add(planned, n)
		}
	}
	end := argString(right, rights.field(b.Rights.Until).Key)
	carried := amountOf(right[rights.field(b.Rights.Carried).Key])
	built, left := b.built(rights, right, day), main.leftOn(b, g, r, rights, right, uses, day)
	// What lapsed is the part of the carried days that nobody took in time.
	lapsed := new(big.Rat).Sub(new(big.Rat).Sub(new(big.Rat).Add(built, decimal(carried)), taken), left)
	return Row{"day": day, "all": right[rights.field(b.Rights.Days).Key], "carried": carried, "lapses": argString(right, rights.field(b.Rights.Lapses).Key),
		"built": roundDays(built), "taken": roundDays(taken), "planned": roundDays(planned), "lapsed": roundDays(lapsed), "left": roundDays(left),
		"end": roundDays(main.leftOn(b, g, r, rights, right, uses, end)), "monthly": right[rights.field(b.Rights.Monthly).Key] == true}, nil
}

// complete finds the first day of the week or month for records without one.
func (a *Engine) complete(s *State) error {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if f.Starts == nil || s.idle[r.Route] {
				continue
			}
			for id := range rested(a, s, a.near(s, r.Route, a.lacking(s, *r, f))) {
				if day, ok := dated(s.find(r.Route, id)[r.field(f.Starts.Of).Key]); ok {
					s.edit(r.Route, id)[f.Key] = f.Starts.on(day)
				}
			}
		}
	}
	return nil
}

// completeRanges counts the days of ranges that were seeded without them, and
// ties them to the right they use.
func (a *Engine) completeRanges(s *State) error {
	for _, route := range slices.Sorted(maps.Keys(a.config.Ranges)) {
		r, g := a.resource(route), a.config.Ranges[route]
		b, limited := a.config.Allowances[route]
		// In the order of the days, because what is left of one period moves on
		// to the next.
		days := r.field(g.Days).Key
		without := func(x Row) (loose bool) {
			if limited && a.inView(r, b.Counts)(x) && x[r.field(b.Link).Key] == nil {
				kind := a.resource(r.field(b.Kind).Ref)
				of := s.find(kind.Route, num(x[r.field(b.Kind).Key]))
				loose = of != nil && of[kind.field(b.Kinds.Tracked).Key] == true
			}
			return loose
		}
		var open []Row
		for x := range a.each(s, route) {
			if x[days] == nil || without(x) {
				open = append(open, x)
			}
		}
		for _, x := range orderBy(open, r.field(g.From).Key) {
			loose := without(x)
			y := s.edit(route, num(x["id"]))
			if f := r.field(g.Calendar); f != nil && y[f.Key] == nil {
				if v := a.inherited(*s, *r, *f, y); v != nil {
					y[f.Key] = v
				}
			}
			if e := a.countDays(s, *r, Row{}, y); e != nil {
				return e
			}
			if loose {
				if e := a.moveOnRights(s, route, true); e != nil {
					return e
				}
				if e := a.useRight(s, *r, g, Row{}, y, true); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// daysOff counts the working days somebody is away between two days. It says
// nothing about why.
func (a *Engine) daysOff(route string, person any, from, until string) (float64, error) {
	g, ok := a.config.Ranges[route]
	first, ok1 := dated(from)
	last, ok2 := dated(until)
	if !ok || !ok1 || !ok2 || last.Sub(first).Hours()/24 > longestRange {
		return 0, fmt.Errorf("days off need %s and two days within a year", route)
	}
	main := a.main()
	r, n := main.resource(route), 0.0
	public := main.inView(r, g.Public)
	for _, x := range main.state.where(route, r.field(g.Person).Key, float64(anyID(person))) {
		if public(x) {
			n += main.workdays(&main.state, *r, g, x, first, last)
		}
	}
	return n, nil
}

// openDays counts the days a calendar is open, such as the working days of a
// month. A calendar of 0 counts Monday to Friday.
func (a *Engine) openDays(calendar any, from, until string) int {
	first, ok1 := dated(from)
	last, ok2 := dated(until)
	hours, n := a.main().openingsOf(&a.main().state, anyID(calendar)), 0
	for t := first; ok1 && ok2 && !t.After(last) && last.Sub(first).Hours()/24 <= longestRange; t = t.AddDate(0, 0, 1) {
		if hours.workday(t) {
			n++
		}
	}
	return n
}

// away lays out who is away in a month. Days that are asked for and the reason
// of any day show only to those who can read the record.
func (a *Engine) away(route, month string, people []Row) (Row, error) {
	g, ok := a.config.Ranges[route]
	if !ok {
		return nil, fmt.Errorf("%s are not days in a row", route)
	}
	first, e := time.Parse("2006-01", month)
	if e != nil || first.Year() < 1900 || first.Year() > 2999 {
		now, _ := dated(a.day(0))
		first = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	last := first.AddDate(0, 1, -1)
	main := a.main()
	r, who := main.resource(route), a.resource(a.config.People.Resource)
	if who == nil {
		return nil, forbidden
	}
	if people == nil {
		people = a.inScope(who.Route, g.Present)
	}
	today := a.day(0)
	days := []Row{}
	for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
		days = append(days, Row{"date": dayText(t), "number": t.Day(), "name": firstTwo(a.when(t, "Mon")), "today": dayText(t) == today, "rest": t.Weekday() == time.Saturday || t.Weekday() == time.Sunday, "away": 0})
	}
	public, open := main.inView(r, g.Public), main.inView(r, g.Open)
	calendar := ""
	if g.Calendar != "" {
		calendar = r.field(g.Calendar).Key
	}
	hours := map[int]openings{}
	list, now := []Row{}, 0
	for _, p := range people {
		id := num(p["id"])
		if id == 0 {
			id = num(p[who.prefix()+"_id"])
		}
		x := a.state.find(who.Route, id)
		if x == nil {
			continue
		}
		cells := make([]Row, len(days))
		for i := range days {
			cells[i] = Row{"state": "", "number": days[i]["number"], "half": false, "date": days[i]["date"], "rest": days[i]["rest"], "href": "", "title": "", "start": false, "end": false}
		}
		if f := r.field(g.Calendar); f != nil {
			if at := main.inherited(main.state, *r, *f, Row{r.field(g.Person).Key: float64(id)}); at != nil {
				at := anyID(at)
				if _, known := hours[at]; !known {
					hours[at] = main.openingsOf(&main.state, at)
				}
				for i := range days {
					t, _ := dated(days[i]["date"])
					cells[i]["rest"] = !hours[at].workday(t)
				}
			}
		}
		sum := 0.0
		for _, y := range main.state.where(route, r.field(g.Person).Key, float64(id)) {
			from, until := argString(y, r.field(g.From).Key), argString(y, r.field(g.Until).Key)
			if until < dayText(first) || from > dayText(last) || !open(y) {
				continue
			}
			mine := a.reads(route, num(y["id"]))
			state := "away"
			if !public(y) {
				if state = "asked"; !mine {
					continue
				}
			}
			title, href := "Away", ""
			if mine {
				title, href = main.recordTitle(*r, y), a.recordPath(route, num(y["id"]))
			}
			at := 0
			if calendar != "" {
				at = num(y[calendar])
			}
			if _, known := hours[at]; !known {
				hours[at] = main.openingsOf(&main.state, at)
			}
			for i, day := range days {
				date := day["date"].(string)
				if date < from || date > until {
					continue
				}
				t, _ := dated(date)
				if !hours[at].workday(t) {
					cells[i]["rest"] = true
					continue
				}
				part := main.part(*r, g, y, date)
				if cells[i]["state"] == "" || state == "away" {
					cells[i]["state"] = state
				}
				cells[i]["half"], cells[i]["title"], cells[i]["href"] = part < 1, title+", "+a.words().part(periodText(from, until)), href
				if state == "away" {
					sum += part
					day["away"] = day["away"].(int) + 1
					if date == today {
						now++
					}
				}
			}
		}
		for i, c := range cells {
			if c["state"] == "" {
				continue
			}
			joins := func(j int) bool { return j >= 0 && j < len(cells) && cells[j]["state"] == c["state"] }
			c["start"], c["end"] = !joins(i-1), !joins(i+1)
		}
		list = append(list, Row{"id": id, "title": a.recordTitle(*who, x), "href": a.recordPath(who.Route, id), "row": a.context(*who, x, 1), "days": cells, "sum": sum})
	}
	return Row{"label": g.Label, "month": first.Format("2006-01"), "name": a.when(first, "January 2006"), "before": first.AddDate(0, -1, 0).Format("2006-01"), "next": first.AddDate(0, 1, 0).Format("2006-01"),
		"current": first.Format("2006-01") == today[:7], "days": days, "people": list, "today": now}, nil
}
