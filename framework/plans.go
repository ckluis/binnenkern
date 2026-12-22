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
	// Done names a view of finished records. They hold up nothing and stay where
	// they were.
	Done string `json:"Done,omitempty"`
	// Weekdays leaves Saturdays and Sundays out when records are moved along.
	Weekdays bool `json:"Weekdays,omitempty"`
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
		if p.Done != "" && a.config.Views[route][p.Done] == nil {
			return fmt.Errorf("plan %s needs a view of what is done", route)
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

// keepsPlan checks the dates of a record against each other and against the
// record it comes after.
func (a *Engine) keepsPlan(s *State, r Resource, before, x, input Row) error {
	p, planned := a.config.Plans[r.Route]
	if !planned {
		return nil
	}
	start, end := r.field(p.Start), r.field(p.End)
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
	}
	first := s.find(r.Route, id)
	if first == nil || a.finished(p, &r, first) || before[after.Key] == x[after.Key] && before[start.Key] == x[start.Key] && before[end.Key] == x[end.Key] {
		return nil
	}
	_, until := p.spanOf(&r, first)
	if from, _ := p.spanOf(&r, x); until != "" && from != "" && from <= until {
		return fmt.Errorf("%s has to be after %s, when %s ends", start.Label, until, a.recordTitle(r, first))
	}
	return nil
}

// pushPlan moves the records that come after x when x now ends too late.
func (a *Engine) pushPlan(s *State, r Resource, before, x Row) error {
	p, planned := a.config.Plans[r.Route]
	if !planned || p.After == "" || a.finished(p, &r, x) {
		return nil
	}
	_, until := p.spanOf(&r, x)
	if _, was := p.spanOf(&r, before); until == "" || until <= was && !a.finished(p, &r, before) {
		return nil
	}
	start, end := r.field(p.Start).Key, r.field(p.End).Key
	for _, next := range slices.Clone(s.where(r.Route, r.field(p.After).Key, x["id"])) {
		from, last := p.spanOf(&r, next)
		if a.finished(p, &r, next) || from == "" || from > until {
			continue
		}
		on, _ := dated(until)
		on = p.workday(on.AddDate(0, 0, 1))
		values := Row{r.prefix() + "_version": next["version"]}
		if next[start] != nil {
			values[p.Start] = dayText(on)
		}
		if next[end] != nil {
			values[p.End] = dayText(p.ending(on, from, last))
		}
		if _, e := a.applyOperation(s, r, num(next["id"]), values, false, planAction); e != nil {
			return fmt.Errorf("%s: %w", a.recordTitle(r, next), e)
		}
	}
	return nil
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
	Paths                 []string
	Undated               []Row
}
type Mark struct {
	X, Width int
	Label    string
}
type Bar struct {
	ID, Version, Index, X, Y, Width, Height, Length int
	Title, From, Until                              string
	// Edge is where the handle at the end of the bar begins.
	Edge int
	// Free is false when dates of this record cannot change.
	Done, Late, Free bool
	Record           Row
}

const planRow, planHead, mostPlanned = 36, 46, 400

var planScales = map[string]int{"days": 30, "weeks": 14, "months": 5}

// laidOut lays rows out, the earliest chain first. The scale is days, weeks or months.
// Without one it follows from the time the rows span.
func (a *Engine) laidOut(route string, rows []Row, scale string) (*Timeline, error) {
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
		if from == "" || len(t.Bars) == mostPlanned {
			t.Undated = append(t.Undated, row)
			continue
		}
		first, last = min(first, from), max(last, until)
		done := a.finished(p, r, x)
		t.Bars = append(t.Bars, Bar{ID: id, Version: num(x["version"]), Index: len(t.Bars), Title: a.recordTitle(*r, x), From: from, Until: until, Done: done, Late: !done && until < today,
			Free: a.mayWrite(route, true, a.policy == nil) && a.editable(*r, x), Record: row})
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
		for n := 0; p.After != "" && n < len(where); n++ {
			before, ok := where[num(a.state.find(route, at.ID)[r.field(p.After).Key])]
			if !ok {
				break
			}
			at = before
		}
		head[b.ID] = at
	}
	slices.SortStableFunc(t.Bars, func(x, y Bar) int {
		p, q := head[x.ID], head[y.ID]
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
	t.Rows, t.Width, t.Height, t.Today = len(t.Bars), days*t.Day, planHead+max(1, len(t.Bars))*planRow, x(today)+t.Day/2
	for d := begin; !d.After(end); d = d.AddDate(0, 0, 1) {
		at := x(dayText(d))
		if len(t.Months) == 0 || d.Day() == 1 {
			t.Months = append(t.Months, Mark{X: at, Label: d.Format("January 2006")})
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
	for i := range t.Bars {
		b := &t.Bars[i]
		b.Index = i
		b.X, b.Y, b.Height = x(b.From), planHead+i*planRow+7, planRow-14
		b.Width = x(b.Until) + t.Day - b.X
		b.Edge = b.X + b.Width - 8
		b.Length = b.Width / t.Day
		at[b.ID] = b
	}
	if p.After != "" {
		key := r.field(p.After).Key
		for i := range t.Bars {
			b := &t.Bars[i]
			from := at[num(a.state.find(route, b.ID)[key])]
			if from == nil {
				continue
			}
			x1, y1, x2, y2 := from.X+from.Width, from.Y+from.Height/2, b.X, b.Y+b.Height/2
			bend := max(x1+6, min(x2-8, x1+10))
			if x2 >= x1+12 {
				t.Paths = append(t.Paths, fmt.Sprintf("M%d %dH%dV%dH%d", x1, y1, bend, y2, x2-2))
				continue
			}
			// Around the bar when the next one starts before there is room.
			turn := y2 - planRow/2
			if y2 < y1 {
				turn = y2 + planRow/2
			}
			t.Paths = append(t.Paths, fmt.Sprintf("M%d %dH%dV%dH%dV%dH%d", x1, y1, x1+6, turn, x2-8, y2, x2-2))
		}
	}
	return t, nil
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
	if e := a.lockedRecord(s, r, x); e != nil {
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
