package binnenkern

import (
	"maps"
	"slices"
	"strings"
)

// A condition can look at the lines of a document, as order_lines.sol_discount.
// It holds when one line is like that. Several conditions about the same lines
// that all have to hold are about one and the same line: a discount above 20 on
// a service is not met by a large discount on one line and a service on another.

// linesNamed is the kind of line that the first part of a condition names.
func (a *Engine) linesNamed(r *Resource, name string) *Resource {
	near, _, far := strings.Cut(name, ".")
	if r == nil || !far || r.fieldOrNil(near) != nil || a.config.Lines[near].Parent != r.Route {
		return nil
	}
	return a.resource(near)
}

// lineField is the field of a line that a condition looks at. It is nil when
// there is none, or when nobody can test it.
func (a *Engine) lineField(lines *Resource, name string) *Field {
	_, there, _ := strings.Cut(name, ".")
	l, f := a.config.Lines[lines.Route], lines.fieldOrNil(there)
	if !testable(f) || f.withheld() || f.Key == "id" || f.Name == l.Link || f.Name == l.Position {
		return nil
	}
	return f
}

// linesAt are the lines of a document, or with past those it had when the
// transaction began.
func (a *Engine) linesAt(s *State, lines *Resource, id int, past bool) []Row {
	now := a.lineRows(*s, lines.Route, id)
	touched := s.touched[lines.Route]
	if !past || s.index == nil || len(touched) == 0 {
		return now
	}
	link := lines.field(a.config.Lines[lines.Route].Link).Key
	out := slices.DeleteFunc(slices.Clone(now), func(x Row) bool { _, moved := touched[num(x["id"])]; return moved })
	for at := range touched {
		if x := s.before(lines.Route, at); x != nil && num(x[link]) == id {
			out = append(out, x)
		}
	}
	return out
}

// lineMeets tells whether one line is what all of these conditions ask.
func (a *Engine) lineMeets(lines *Resource, tests []automationTest, x Row) bool {
	return !slices.ContainsFunc(tests, func(t automationTest) bool {
		f := a.lineField(lines, t.Field)
		return f == nil || !a.testHolds(f, t, x)
	})
}

// aboutOneLine gives the conditions that one line has to meet with this one.
func (a *Engine) aboutOneLine(r *Resource, x automation, t automationTest) []automationTest {
	if x.Any {
		return []automationTest{t}
	}
	lines := a.linesNamed(r, t.Field)
	return slices.DeleteFunc(slices.Clone(x.If), func(y automationTest) bool { return a.linesNamed(r, y.Field) != lines })
}

// lineChanged tells whether a transaction made a line what these conditions ask,
// or changed what they ask about a line that was so already.
func (a *Engine) lineChanged(s *State, lines *Resource, tests []automationTest, id int) bool {
	link := lines.field(a.config.Lines[lines.Route].Link).Key
	for at := range s.touched[lines.Route] {
		before, after := s.before(lines.Route, at), s.find(lines.Route, at)
		if after == nil || num(after[link]) != id || !a.lineMeets(lines, tests, after) {
			continue
		}
		if before == nil || !a.lineMeets(lines, tests, before) || slices.ContainsFunc(tests, func(t automationTest) bool {
			f := a.lineField(lines, t.Field)
			return before[f.Key] != after[f.Key] && !a.keptByApp(f)
		}) {
			return true
		}
	}
	return false
}

// changedWithLines lists the documents that a transaction changed, themselves or
// in a line that a condition looks at.
func (a *Engine) changedWithLines(s *State, r *Resource, tests []automationTest) []int {
	ids := maps.Clone(s.touched[r.Route])
	for _, t := range tests {
		lines := a.linesNamed(r, t.Field)
		if lines == nil {
			continue
		}
		link := lines.field(a.config.Lines[lines.Route].Link).Key
		for at := range s.touched[lines.Route] {
			for _, x := range []Row{s.before(lines.Route, at), s.find(lines.Route, at)} {
				if x != nil && num(x[link]) > 0 {
					if ids == nil {
						ids = maps.Clone(s.touched[lines.Route])
						clear(ids)
					}
					ids[num(x[link])] = s.touched[lines.Route][at]
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(ids))
}

// withSuchLines are the documents with a line that could break a rule, or nil
// when the lines do not decide. Asking for the lines of each document one by one
// would take long in a large list.
func (a *Engine) withSuchLines(r *Resource, x automation) map[int]bool {
	if x.Any {
		return nil
	}
	for _, t := range x.If {
		lines := a.linesNamed(r, t.Field)
		if lines == nil {
			continue
		}
		rules := []Condition{}
		tests := a.aboutOneLine(r, x, t)
		for _, t := range tests {
			if f := a.lineField(lines, t.Field); f != nil && narrows(t, f) {
				rules = append(rules, Condition{Field: f.Name, Op: t.Op, Values: t.Values})
			}
		}
		link, out := lines.field(a.config.Lines[lines.Route].Link).Key, map[int]bool{}
		for _, y := range a.narrowedBy(&a.state, lines.Route, rules) {
			if a.lineMeets(lines, tests, y) {
				out[num(y[link])] = true
			}
		}
		return out
	}
	return nil
}

// narrows tells whether a database can test a condition as it is meant here.
func narrows(t automationTest, f *Field) bool {
	return t.Op != "contains" && t.Op != "without" && f.Many == "" && !blank(t, f)
}
