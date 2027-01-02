package binnenkern

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
)

// Plan puts records on a timeline from Start to End. With After, a record
// begins once the one it names has ended. When that one is moved later, the
// records behind it move along and keep their length.
type Plan struct {
	Start, End string
	After      string `json:"After,omitempty"`
	// Gap is a number of days that pass between the end of After and the start.
	// A relation has its own, see Relations.
	Gap string `json:"Gap,omitempty"`
	// Ties lets the relations that hold a record up count like After, so a
	// record can wait for several others. See Relations.
	Ties bool `json:"Ties,omitempty"`
	// Whole is a link to what the records make together, such as their project.
	// The critical path is the chain that decides when all of it is ready.
	Whole string `json:"Whole,omitempty"`
	// First names two dates that remember the first plan, to compare with.
	First *PlanFirst `json:"First,omitempty"`
	// Done names a view of finished records. They hold up nothing and stay where
	// they were.
	Done string `json:"Done,omitempty"`
	// Weekdays leaves Saturdays and Sundays out when records are moved along.
	Weekdays bool `json:"Weekdays,omitempty"`
	// Marks are days of their own on the bar, such as the milestones of a
	// project. Group is a link that puts the bars under headings.
	Marks *PlanMarks `json:"Marks,omitempty"`
	Group string     `json:"Group,omitempty"`
	// Due is the day by which the record of a group should be reached.
	Due string `json:"Due,omitempty"`
	// Counted is a view of the groups. What is below another one, such as a
	// cancelled one, stays out of the time and the count of those above it.
	Counted string `json:"Counted,omitempty"`
}

// PlanMarks are records with a day in Date that belong to a planned one by Link.
type PlanMarks struct {
	Resource, Link, Date string
	// Done names a view of those that were reached.
	Done string `json:"Done,omitempty"`
}

const planAction = "@plan"

//go:embed plans.js
var plansJS string

func (a *Engine) checkPlans() error {
	for route, p := range a.config.Plans {
		r := a.resource(route)
		if r == nil || a.isLine(route) {
			return fmt.Errorf("invalid plan %s", route)
		}
		own := func(name, kind string) *Field {
			if f := r.field(name); f != nil && f.Type == kind && !f.Managed && !f.Derived && f.Formula == "" && !f.protected() {
				return f
			}
			return nil
		}
		if own(p.Start, "date") == nil || own(p.End, "date") == nil || p.Start == p.End {
			return fmt.Errorf("plan %s needs a start and an end", route)
		}
		if f := own(p.After, "integer"); p.After != "" && (f == nil || f.Ref != route || !f.Optional) {
			return fmt.Errorf("plan %s needs an optional link to %s to come after", route, route)
		}
		if f := own(p.Gap, "integer"); p.Gap != "" && (p.After == "" || f == nil || f.Ref != "" || !f.Optional) {
			return fmt.Errorf("plan %s needs an optional number of days to come after", route)
		}
		if e := a.checkPlanOrder(route, r, p); e != nil {
			return e
		}
		if p.Done != "" && a.config.Views[route][p.Done] == nil {
			return fmt.Errorf("plan %s needs a view of what is done", route)
		}
		if f := own(p.Group, "integer"); p.Group != "" && (f == nil || f.Ref == "" || f.Ref == route) {
			return fmt.Errorf("plan %s needs a link to group by", route)
		}
		if p.Due != "" {
			if p.Group == "" {
				return fmt.Errorf("plan %s has a day for groups and no groups", route)
			}
			if f := a.resource(r.field(p.Group).Ref).field(p.Due); f == nil || f.Type != "date" || f.protected() {
				return fmt.Errorf("plan %s needs a day of its groups", route)
			}
		}
		if p.Counted != "" && (p.Group == "" || a.config.Views[a.resource(r.field(p.Group).Ref).Route][p.Counted] == nil) {
			return fmt.Errorf("plan %s needs a view of its groups that count", route)
		}
		if m := p.Marks; m != nil {
			on := a.resource(m.Resource)
			if on == nil || on.field(m.Link) == nil || on.field(m.Link).Ref != route || on.field(m.Date) == nil || on.field(m.Date).Type != "date" || m.Done != "" && a.config.Views[m.Resource][m.Done] == nil {
				return fmt.Errorf("invalid marks for the plan %s", route)
			}
		}
	}
	return nil
}

// spanOf gives the days a record takes. One date alone is a single day.
func (p Plan) spanOf(r *Resource, x Row) (from, until string) {
	from, until = argString(x, r.field(p.Start).Key), argString(x, r.field(p.End).Key)
	if from == "" {
		from = until
	}
	if until == "" {
		until = from
	}
	return from, until
}
func (a *Engine) finished(p Plan, r *Resource, x Row) bool {
	return p.Done != "" && x != nil && a.eligible(Action{Resource: r.Route, Scope: p.Done}, x)
}

// mostBetween is how many days can pass between two records.
const mostBetween = 365

// rests gives the last day that has to pass before the next record can begin.
func (p Plan) rests(until string, gap int) string {
	on, ok := dated(until)
	if !ok || gap < 1 {
		return until
	}
	for range min(gap, mostBetween) {
		on = p.workday(on.AddDate(0, 0, 1))
	}
	return dayText(on)
}

// between gives the days that pass after the record in After.
func (p Plan) between(r *Resource, x Row) int {
	if f := r.field(p.Gap); f != nil {
		return num(x[f.Key])
	}
	return 0
}

// keepsPlan checks the dates of a record against each other and against the
// record it comes after.
func (a *Engine) keepsPlan(s *State, r Resource, before, x, input Row) error {
	p, planned := a.config.Plans[r.Route]
	if !planned {
		return nil
	}
	start, end := r.field(p.Start), r.field(p.End)
	gap := p.between(&r, x)
	if gap != p.between(&r, before) && (gap < 0 || gap > mostBetween) {
		return fmt.Errorf("%s: enter 0 to %d days", r.field(p.Gap).Label, mostBetween)
	}
	if from, until := argString(x, start.Key), argString(x, end.Key); from != "" && until != "" && from > until && (before[start.Key] != x[start.Key] || before[end.Key] != x[end.Key]) {
		// Someone who moves one end past the other means a shorter or later one.
		_, first := input[p.Start]
		_, last := input[p.End]
		switch {
		case first && last:
			return fmt.Errorf("%s is after %s", start.Label, strings.ToLower(end.Label))
		case first:
			x[end.Key] = from
		default:
			x[start.Key] = until
		}
	}
	if b := p.First; b != nil && before != nil && p.Whole != "" && before[r.field(p.Whole).Key] != x[r.field(p.Whole).Key] {
		// The first plan is that of the whole it was in.
		delete(x, r.field(b.Start).Key)
		delete(x, r.field(b.End).Key)
	}
	if p.Ties && before != nil && !a.finished(p, &r, x) && (before[start.Key] != x[start.Key] || before[end.Key] != x[end.Key]) {
		from, _ := p.spanOf(&r, x)
		was, _ := p.spanOf(&r, before)
		for _, w := range a.awaits(s, &r, p, x) {
			first := s.find(r.Route, w.id)
			if !w.tie || first == nil || from == "" || !p.bound(&r, x, w) || a.finished(p, &r, first) {
				continue
			}
			// Dates that did not fit before do not have to fit now.
			_, until := p.spanOf(&r, first)
			until = p.rests(until, w.gap)
			if from > until || was != "" && was <= until && p.bound(&r, before, w) {
				continue
			}
			reader := a
			for reader.asker != nil {
				reader = reader.asker
			}
			if !reader.reads(r.Route, w.id) {
				return fmt.Errorf("%s has to be later, because this waits for something that you cannot open", start.Label)
			}
			return tooEarly(start.Label, until, numberOf(&r, w.id), w.gap)
		}
	}
	if p.After == "" {
		return nil
	}
	after := r.field(p.After)
	id := num(x[after.Key])
	if id == 0 || a.finished(p, &r, x) {
		return nil
	}
	if before[after.Key] != x[after.Key] {
		for next, seen := id, 0; next != 0; seen++ {
			if next == num(x["id"]) || seen > 1000 {
				return fmt.Errorf("%s: %s already waits for this one", after.Label, a.recordTitle(r, s.find(r.Route, id)))
			}
			next = num(s.find(r.Route, next)[after.Key])
		}
		if p.Ties && x["id"] != nil && a.waitsFor(s, &r, p, id, num(x["id"])) {
			return fmt.Errorf("%s: %s already waits for this one", after.Label, a.recordTitle(r, s.find(r.Route, id)))
		}
	}
	first := s.find(r.Route, id)
	same := before[after.Key] == x[after.Key] && before[start.Key] == x[start.Key] && before[end.Key] == x[end.Key]
	if first == nil || a.finished(p, &r, first) || same && gap <= p.between(&r, before) {
		return nil
	}
	_, until := p.spanOf(&r, first)
	until = p.rests(until, gap)
	from, last := p.spanOf(&r, x)
	if until == "" || from == "" || from > until {
		return nil
	}
	if !same {
		return tooEarly(start.Label, until, a.openTitle(r, first), gap)
	}
	// Somebody who only enters more days moves the record.
	on, _ := dated(until)
	on = p.workday(on.AddDate(0, 0, 1))
	if x[start.Key] != nil {
		x[start.Key] = dayText(on)
	}
	if x[end.Key] != nil {
		x[end.Key] = dayText(p.ending(on, from, last))
	}
	return nil
}

func tooEarly(start, until, first string, gap int) error {
	if gap > 0 {
		return fmt.Errorf("%s has to be after %s, when the days after %s have passed", start, until, first)
	}
	return fmt.Errorf("%s has to be after %s, when %s ends", start, until, first)
}

// pushPlan moves the records that come after x when x now ends too late.
func (a *Engine) pushPlan(s *State, r Resource, before, x Row, action string) error {
	p, planned := a.config.Plans[r.Route]
	if !planned || action == planAction || p.After == "" && !p.Ties || a.finished(p, &r, x) {
		return nil
	}
	_, until := p.spanOf(&r, x)
	if _, was := p.spanOf(&r, before); until == "" || until <= was && !a.finished(p, &r, before) {
		return nil
	}
	return a.pushBehind(s, r, p, num(x["id"]), 0)
}

// pushBehind moves the records that begin before the one they wait for has
// ended, and then those behind them. Each moves once, after everything that it
// waits for has its place. With only, the first step is that record alone.
func (a *Engine) pushBehind(s *State, r Resource, p Plan, id, only int) error {
	behind := func(id int) (out []int) {
		if p.After != "" {
			for _, x := range s.where(r.Route, r.field(p.After).Key, float64(id)) {
				out = append(out, num(x["id"]))
			}
		}
		if p.Ties {
			for _, next := range a.heldUp(s, r.Route, id, true) {
				if !slices.Contains(out, next.id) {
					out = append(out, next.id)
				}
			}
		}
		return out
	}
	// The order in which they move. Old data could hold a circle, in which
	// each still has one place.
	var order []int
	seen := map[int]bool{id: true}
	var visit func(int)
	visit = func(at int) {
		for _, next := range behind(at) {
			if seen[next] || at == id && only > 0 && next != only {
				continue
			}
			seen[next] = true
			if x := s.find(r.Route, next); x != nil && !a.finished(p, &r, x) {
				visit(next)
			}
		}
		order = append(order, at)
	}
	visit(id)
	slices.Reverse(order)
	waiting := map[int]bool{}
	for _, next := range order {
		waiting[next] = true
	}
	moved := map[int]bool{id: true}
	for _, at := range order {
		delete(waiting, at)
		next := s.find(r.Route, at)
		from, last := p.spanOf(&r, next)
		if at == id || from == "" {
			continue
		}
		until, late := "", false
		for _, w := range a.awaits(s, &r, p, next) {
			other := s.find(r.Route, w.id)
			if other == nil || waiting[w.id] || !p.bound(&r, next, w) || a.finished(p, &r, other) {
				continue
			}
			_, on := p.spanOf(&r, other)
			on = p.rests(on, w.gap)
			until, late = max(until, on), late || moved[w.id] && from <= on
		}
		if !late {
			continue
		}
		start, end := r.field(p.Start).Key, r.field(p.End).Key
		on, _ := dated(until)
		on = p.workday(on.AddDate(0, 0, 1))
		values := Row{r.prefix() + "_version": next["version"]}
		if next[start] != nil {
			values[p.Start] = dayText(on)
		}
		if next[end] != nil {
			values[p.End] = dayText(p.ending(on, from, last))
		}
		if _, e := a.applyOperation(s, r, at, values, false, planAction); e != nil {
			return fmt.Errorf("%s: %w", a.openTitle(r, next), e)
		}
		moved[at] = true
	}
	return nil
}

// openTitle names a record in a message. Whoever reads it may not be able to
// open that record, and then sees only its number.
func (a *Engine) openTitle(r Resource, x Row) string {
	id, reader := num(x["id"]), a
	for reader.asker != nil {
		reader = reader.asker
	}
	if reader.reads(r.Route, id) {
		return reader.recordTitle(*reader.resource(r.Route), reader.state.find(r.Route, id))
	}
	return numberOf(&r, id)
}

// planOrder puts the changes of a batch that move records on a timeline in the
// order of their new days, so that a record moves before those that wait for it.
func (a *Engine) planOrder(changes []any) []any {
	type move struct {
		at   int
		from string
	}
	places, seen := map[string][]move{}, map[string]bool{}
	for i, raw := range changes {
		item, _ := raw.(map[string]any)
		route, _ := item["route"].(string)
		values, _ := item["values"].(map[string]any)
		p, planned := a.config.Plans[route]
		r, id := a.resource(route), num(item["id"])
		key := fmt.Sprint(route, " ", id)
		if id > 0 && seen[key] {
			return changes // Two changes of one record keep their order.
		}
		seen[key] = true
		if !planned || r == nil || id < 1 {
			continue
		}
		_, first := values[p.Start]
		_, last := values[p.End]
		x := maps.Clone(a.state.find(route, id))
		if x == nil || !first && !last {
			continue
		}
		for _, name := range []string{p.Start, p.End} {
			if v, ok := values[name]; ok {
				x[r.field(name).Key] = v
			}
		}
		from, _ := p.spanOf(r, x)
		places[route] = append(places[route], move{i, from})
	}
	out := slices.Clone(changes)
	for _, moves := range places {
		sorted := slices.Clone(moves)
		slices.SortStableFunc(sorted, func(x, y move) int { return cmp.Compare(x.from, y.from) })
		for n, m := range moves {
			out[m.at] = changes[sorted[n].at]
		}
	}
	return out
}

// inPlanOrder puts picked records of a timeline in the order of their new days,
// so that a record moves before those that wait for it.
func (a *Engine) inPlanOrder(route string, rows any, values func(id int) Row) any {
	items, ok := rows.([]any)
	p, planned := a.config.Plans[route]
	if !ok || !planned || len(items) > maxBatch {
		return rows
	}
	var changes []any
	for _, raw := range items {
		x, _ := raw.(map[string]any)
		given := map[string]any{}
		for name, v := range values(num(x["id"])) {
			if name == p.Start || name == p.End {
				given[name] = v
			}
		}
		changes = append(changes, map[string]any{"route": route, "id": x["id"], "values": given, "pick": raw})
	}
	var out []any
	for _, x := range a.planOrder(changes) {
		out = append(out, x.(map[string]any)["pick"])
	}
	return out
}
func (p Plan) workday(t time.Time) time.Time {
	for p.Weekdays && (t.Weekday() == time.Saturday || t.Weekday() == time.Sunday) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// ending keeps the length of a record that now starts on another day.
func (p Plan) ending(on time.Time, from, until string) time.Time {
	t, ok := dated(from)
	last, too := dated(until)
	if !ok || !too {
		return on
	}
	for t = t.AddDate(0, 0, 1); !t.After(last); t = t.AddDate(0, 0, 1) {
		if !p.Weekdays || t.Weekday() != time.Saturday && t.Weekday() != time.Sunday {
			on = p.workday(on.AddDate(0, 0, 1))
		}
	}
	return on
}

// Timeline is a plan laid out in units of an SVG.
type Timeline struct {
	Scale                 string
	From, Until           string
	Day, Width, Height    int
	Row, Head, Rows       int
	Today                 int
	Start, End            string
	Months, Ticks, Breaks []Mark
	Bars                  []Bar
	// Headings are the groups, and Lines everything from top to bottom.
	Headings []PlanHeading
	Lines    []PlanLine
	Paths    []string
	// Ways are the same paths with what they say about the plan.
	Ways []PlanPath
	// Tie is the relation that a person can draw from one bar to another.
	Tie string
	// Chained says that something waits for something, so there is a critical
	// path. Kept says that there is a first plan, and Later how many days the
	// last record ends after that.
	Chained, Kept bool
	Later         int
	Undated       []Row
	// More counts the bars that there is no room for.
	More int
}
type Mark struct {
	X, Width int
	Label    string
}
type Bar struct {
	ID, Version, Index, X, Y, Width, Height, Length int
	Title, From, Until                              string
	// Edge is where the handle at the end of the bar begins. Dot and Middle are
	// the place behind it from which a relation is drawn.
	Edge, Dot, Middle int
	// Free is false when dates of this record cannot change.
	Done, Late, Free bool
	Record           Row
	// Heading starts a group with this bar, and Group is its record.
	Heading string
	Group   int
	Marks   []PlanMark
	// Critical bars decide when everything ends: the last one, and what each
	// waits for the longest. Spare counts the days that one can end later before
	// everything ends later, and is -1 when nothing tells.
	Critical bool
	Spare    int
	First    *FirstPlan
}

// PlanHeading is a group with the time that all work in it takes, also in the
// groups below it when they form a tree. See Trees.
type PlanHeading struct {
	ID, Deep, Index, X, Y, Width, Height int
	Title, From, Until                   string
	// Count is how many bars belong to it. Shut leaves them out.
	Count int
	Shut  bool
	// Due is the day it should be reached, and Over says that its work ends
	// later. It has no place, and -1 for X, when it is far from the work.
	Due  *PlanMark
	Over bool
	// Record is nil for the bars without a group.
	Record Row
}

// PlanLine is one line of a timeline: a heading or a bar.
type PlanLine struct {
	Heading *PlanHeading
	Bar     *Bar
}
type PlanMark struct {
	ID, X, Y   int
	Title, Day string
	Done, Late bool
}

const planRow, planHead, mostPlanned = 36, 46, 400

var planScales = map[string]int{"days": 30, "weeks": 14, "months": 5}

// laidOut lays rows out, the earliest chain first. The scale is days, weeks or months.
// Without one it follows from the time the rows span. More can name groups,
// with commas between them, whose bars stay out, and then the group to begin
// with, which leaves out the ones above it.
func (a *Engine) laidOut(route string, rows []Row, scale string, more ...any) (*Timeline, error) {
	r, p := a.resource(route), a.config.Plans[route]
	if r == nil || p.Start == "" {
		return nil, fmt.Errorf("%s has no plan", route)
	}
	today := a.day(0)
	t := &Timeline{Row: planRow, Head: planHead, Start: p.Start, End: p.End}
	first, last := today, today
	at := map[int]*Bar{}
	for _, row := range rows {
		id := num(row[r.prefix()+"_id"])
		x := a.state.find(route, id)
		if x == nil {
			continue
		}
		from, until := p.spanOf(r, x)
		if from == "" {
			t.Undated = append(t.Undated, row)
			continue
		}
		first, last = min(first, from), max(last, until)
		var marks []PlanMark
		if m := p.Marks; m != nil && a.resource(m.Resource) != nil {
			on := a.resource(m.Resource)
			link, date := on.field(m.Link), on.field(m.Date)
			if link != nil && date != nil {
				for _, y := range a.state.where(m.Resource, link.Key, float64(id)) {
					day := argString(y, date.Key)
					if day == "" {
						continue
					}
					first, last = min(first, day), max(last, day)
					reached := m.Done != "" && a.eligible(Action{Resource: m.Resource, Scope: m.Done}, y)
					marks = append(marks, PlanMark{ID: num(y["id"]), Title: a.recordTitle(*on, y), Day: day, Done: reached, Late: !reached && day < today})
				}
			}
		}
		group := 0
		if f := r.field(p.Group); f != nil {
			if group = num(x[f.Key]); a.resource(f.Ref) == nil || a.state.find(f.Ref, group) == nil {
				group = 0
			}
		}
		done := a.finished(p, r, x)
		t.Bars = append(t.Bars, Bar{ID: id, Version: num(x["version"]), Index: len(t.Bars), Title: a.recordTitle(*r, x), From: from, Until: until, Done: done, Late: !done && until < today,
			Free: a.mayWrite(route, true, a.policy == nil) && a.editable(*r, x), Record: row, Marks: marks, Group: group, Spare: -1, First: p.firstOf(r, x)})
	}
	// What the records wait for, as far as it is here to see.
	holds, shown := map[int][]planWait{}, map[int]bool{}
	for _, b := range t.Bars {
		shown[b.ID] = true
	}
	for _, b := range t.Bars {
		for _, w := range a.awaits(&a.main().state, r, p, a.state.find(route, b.ID)) {
			if shown[w.id] {
				holds[b.ID] = append(holds[b.ID], w)
			}
		}
	}
	nodes := a.critical(r, p, t.Bars)
	planned, ended := "", ""
	for i := range t.Bars {
		b := &t.Bars[i]
		if n := nodes[b.ID]; n != nil && n.known {
			b.Spare, b.Critical, t.Chained = n.spare, n.critical, true
		}
		if b.First != nil {
			t.Kept, planned = true, max(planned, b.First.Until)
			b.First.Days = p.workdays(b.First.Until, b.Until)
			if b.First.From >= nearby(first, -1) && b.First.Until <= nearby(last, 1) {
				first, last = min(first, b.First.From), max(last, b.First.Until)
			}
		}
		ended = max(ended, b.Until)
	}
	if t.Kept {
		t.Later = p.workdays(planned, ended)
	}
	if p.Ties && a.mayWrite(route, true, a.policy == nil) {
		for _, k := range a.config.Relations[route].Kinds {
			if k.Holds && t.Tie == "" {
				t.Tie = k.Name
			}
		}
	}
	// Records that wait for each other stay together, below the first of them.
	where := map[int]Bar{}
	for _, b := range t.Bars {
		where[b.ID] = b
	}
	head := map[int]Bar{}
	for _, b := range t.Bars {
		at := b
		// Old data could hold a circle, which has no first record.
		for n := 0; len(holds[at.ID]) > 0 && n < len(where); n++ {
			at = where[holds[at.ID][0].id]
		}
		head[b.ID] = at
	}
	shut, top := []string{}, 0
	if len(more) > 0 {
		shut = strings.Split(plain(more[0]), ",")
	}
	if len(more) > 1 {
		top = idIn(more[1])
	}
	groups := a.planGroups(r, p, t.Bars, top)
	places := map[int]int{}
	// A day far from the work would leave nothing of it to see.
	soon, late := nearby(first, -1), nearby(last, 2)
	for i, g := range groups {
		places[g.ID] = i
		if g.Due != nil && g.Due.Day >= soon && g.Due.Day <= late {
			if from, until := min(first, g.Due.Day), max(last, g.Due.Day); until < nearby(from, 9) {
				first, last = from, until
			}
		}
	}
	slices.SortStableFunc(t.Bars, func(x, y Bar) int {
		p, q := head[x.ID], head[y.ID]
		if places[x.Group] != places[y.Group] {
			return places[x.Group] - places[y.Group]
		}
		return cmp.Or(strings.Compare(p.From, q.From), p.ID-q.ID, strings.Compare(x.From, y.From), strings.Compare(x.Until, y.Until))
	})
	begin, _ := dated(first)
	end, _ := dated(last)
	days := int(end.Sub(begin).Hours()/24) + 1
	if planScales[scale] == 0 {
		switch {
		case days <= 45:
			scale = "days"
		case days <= 200:
			scale = "weeks"
		default:
			scale = "months"
		}
	}
	t.Scale, t.Day = scale, planScales[scale]
	// Some room on both sides, from a Monday to a Sunday.
	begin = begin.AddDate(0, 0, -2)
	begin = begin.AddDate(0, 0, -(int(begin.Weekday())+6)%7)
	end = end.AddDate(0, 0, max(7, 900/t.Day-days))
	end = end.AddDate(0, 0, (7-int(end.Weekday()))%7)
	days = int(end.Sub(begin).Hours()/24) + 1
	if days > 3700 {
		return nil, fmt.Errorf("these dates span more than ten years")
	}
	x := func(day string) int {
		d, _ := dated(day)
		return int(math.Round(d.Sub(begin).Hours()/24)) * t.Day
	}
	t.From, t.Until = dayText(begin), dayText(end)
	// What is in a closed group stays out, and so do the groups below it.
	hidden, closed := map[int]bool{}, -1
	for i := range groups {
		g := &groups[i]
		if closed >= 0 && g.Deep > closed {
			hidden[g.ID] = true
			continue
		}
		closed = -1
		if g.Shut = g.ID > 0 && slices.Contains(shut, fmt.Sprint(g.ID)); g.Shut {
			hidden[g.ID], closed = true, g.Deep
		}
		t.Headings = append(t.Headings, *g)
	}
	t.Bars = slices.DeleteFunc(t.Bars, func(b Bar) bool { return hidden[b.Group] })
	if t.More = max(0, len(t.Bars)-mostPlanned); t.More > 0 {
		t.Bars = t.Bars[:mostPlanned]
	}
	t.Rows = len(t.Headings)
	t.Rows += len(t.Bars)
	t.Width, t.Height, t.Today = days*t.Day, planHead+max(1, t.Rows)*planRow, x(today)+t.Day/2
	for d := begin; !d.After(end); d = d.AddDate(0, 0, 1) {
		at := x(dayText(d))
		if len(t.Months) == 0 || d.Day() == 1 {
			t.Months = append(t.Months, Mark{X: at, Label: a.when(d, "January 2006")})
		}
		if scale == "days" || d.Weekday() == time.Monday && scale == "weeks" {
			t.Ticks = append(t.Ticks, Mark{X: at, Label: fmt.Sprint(d.Day())})
		}
		if d.Weekday() == time.Saturday && scale != "months" {
			t.Breaks = append(t.Breaks, Mark{X: at, Width: min(2*t.Day, t.Width-at)})
		}
	}
	for i := range t.Months {
		next := t.Width
		if i+1 < len(t.Months) {
			next = t.Months[i+1].X
		}
		if t.Months[i].Width = next - t.Months[i].X; t.Months[i].Width < 70 {
			t.Months[i].Label = strings.Split(t.Months[i].Label, " ")[0][:3]
		}
		if t.Months[i].Width < 26 {
			t.Months[i].Label = ""
		}
	}
	next := 0
	for i := range t.Headings {
		g := &t.Headings[i]
		t.Lines = append(t.Lines, PlanLine{Heading: g})
		for ; next < len(t.Bars) && t.Bars[next].Group == g.ID; next++ {
			if b := &t.Bars[next]; next == 0 || t.Bars[next-1].Group != g.ID {
				b.Heading = g.Title
			}
			t.Lines = append(t.Lines, PlanLine{Bar: &t.Bars[next]})
		}
	}
	for ; next < len(t.Bars); next++ {
		t.Lines = append(t.Lines, PlanLine{Bar: &t.Bars[next]})
	}
	for line, l := range t.Lines {
		if g := l.Heading; g != nil {
			g.Index, g.X, g.Y, g.Height = line, x(g.From), planHead+line*planRow+planRow/2, 6
			g.Width = x(g.Until) + t.Day - g.X
			if g.Due != nil && (g.Due.Day < t.From || g.Due.Day > t.Until) {
				g.Due.X = -1
			} else if g.Due != nil {
				g.Due.X, g.Due.Y = x(g.Due.Day)+t.Day/2, g.Y
			}
			continue
		}
		b := l.Bar
		b.Index = line
		b.X, b.Y, b.Height = x(b.From), planHead+line*planRow+7, planRow-14
		for j := range b.Marks {
			b.Marks[j].X, b.Marks[j].Y = x(b.Marks[j].Day)+t.Day/2, b.Y+b.Height/2
		}
		b.Width = x(b.Until) + t.Day - b.X
		b.Edge, b.Dot, b.Middle = b.X+b.Width-8, b.X+b.Width+7, b.Y+b.Height/2
		b.Length = b.Width / t.Day
		if f := b.First; f != nil {
			f.X, f.Y, f.Width = x(f.From), b.Y+b.Height+2, x(f.Until)+t.Day-x(f.From)
		}
		at[b.ID] = b
	}
	for i := range t.Bars {
		b := &t.Bars[i]
		for _, w := range holds[b.ID] {
			from := at[w.id]
			if from == nil {
				continue
			}
			way := PlanPath{Gap: w.gap, Tight: !from.Done && !b.Done && b.From <= p.rests(from.Until, w.gap)}
			way.Critical = from.Critical && b.Critical && nodes[b.ID].driver == w.id
			x1, y1, x2, y2 := from.X+from.Width, from.Y+from.Height/2, b.X, b.Y+b.Height/2
			bend := max(x1+6, min(x2-8, x1+10))
			if x2 >= x1+12 {
				way.D = fmt.Sprintf("M%d %dH%dV%dH%d", x1, y1, bend, y2, x2-2)
			} else {
				// Around the bar when the next one starts before there is room.
				turn := y2 - planRow/2
				if y2 < y1 {
					turn = y2 + planRow/2
				}
				way.D = fmt.Sprintf("M%d %dH%dV%dH%dV%dH%d", x1, y1, x1+6, turn, x2-8, y2, x2-2)
			}
			t.Ways, t.Paths = append(t.Ways, way), append(t.Paths, way.D)
		}
	}
	return t, nil
}

// planGroups lists the groups of the bars in the order in which their work
// begins, each with the ones below it, and those that only have groups below
// them too. What has no group comes last.
func (a *Engine) planGroups(r *Resource, p Plan, bars []Bar, top int) []PlanHeading {
	f := r.field(p.Group)
	if f == nil || a.resource(f.Ref) == nil {
		return nil
	}
	of := a.resource(f.Ref)
	above := func(int) int { return 0 }
	if up := of.field(a.config.Trees[of.Route].Parent); up != nil {
		above = func(id int) int {
			if id == top {
				return 0
			}
			return num(a.state.find(of.Route, num(a.state.find(of.Route, id)[up.Key]))["id"])
		}
	}
	due := of.field(p.Due)
	all, below := map[int]*PlanHeading{}, map[int][]int{}
	counts := func(int) bool { return true }
	if in := a.inView(of, p.Counted); in != nil {
		counts = func(id int) bool { return in(a.state.find(of.Route, id)) }
	}
	for _, b := range bars {
		child, out := -1, false
		for id, n := b.Group, 0; n < 1000; id, n = above(id), n+1 {
			if id == 0 && n > 0 {
				break
			}
			g := all[id]
			if g == nil {
				g = &PlanHeading{ID: id, From: b.From, Until: b.Until, Title: "Without " + strings.ToLower(f.Label)}
				if y := a.state.find(of.Route, id); y != nil {
					g.Title, g.Record = a.recordTitle(*of, y), a.context(*of, y, 0)
					if due != nil && argString(y, due.Key) != "" {
						g.Due = &PlanMark{ID: id, Title: g.Title, Day: argString(y, due.Key)}
					}
				}
				all[id] = g
			}
			switch {
			case out:
			case g.Count == 0:
				// What it had so far does not count.
				g.From, g.Until, g.Count = b.From, b.Until, 1
			default:
				g.From, g.Until, g.Count = min(g.From, b.From), max(g.Until, b.Until), g.Count+1
			}
			out = out || id > 0 && !counts(id)
			if child > 0 && !slices.Contains(below[id], child) {
				below[id] = append(below[id], child)
			}
			if child = id; id == 0 {
				break
			}
		}
	}
	var out []PlanHeading
	var list func([]int, int)
	list = func(ids []int, deep int) {
		slices.SortFunc(ids, func(x, y int) int {
			if (x == 0) != (y == 0) {
				return cmp.Compare(y, x)
			}
			return cmp.Or(strings.Compare(all[x].From, all[y].From), x-y)
		})
		for _, id := range ids {
			g := all[id]
			g.Deep, g.Over = deep, g.Due != nil && g.Count > 0 && g.Until > g.Due.Day
			out = append(out, *g)
			list(below[id], deep+1)
		}
	}
	var tops []int
	for id := range all {
		if above(id) == 0 {
			tops = append(tops, id)
		}
	}
	list(tops, 0)
	return out
}

func nearby(day string, years int) string {
	d, _ := dated(day)
	return dayText(d.AddDate(years, 0, 0))
}

// weekOf is the Monday of the week of a day.
func weekOf(day string) string {
	t, ok := dated(day)
	if !ok {
		return day
	}
	return dayText(t.AddDate(0, 0, -(int(t.Weekday())+6)%7))
}

// drop removes a record that nothing refers to.
func (a *Engine) drop(s *State, r Resource, id int) error {
	x := s.find(r.Route, id)
	if x == nil {
		return missing
	}
	for _, other := range a.model {
		for _, f := range other.Fields {
			if f.Ref == r.Route && len(s.where(other.Route, f.Key, float64(id))) > 0 {
				return fmt.Errorf("%s is still in use", a.recordTitle(r, x))
			}
		}
	}
	if e := a.lockedRecord(s, r, x, nil); e != nil {
		return e
	}
	old := maps.Clone(x)
	if s.Sequences == nil {
		s.Sequences = map[string]int{}
	}
	s.Sequences[r.Route] = max(s.Sequences[r.Route], id)
	s.remove(r.Route, id)
	return a.carry(s, r, old, nil)
}
