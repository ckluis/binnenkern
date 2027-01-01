package binnenkern

import (
	"fmt"
	"slices"
	"strings"
)

// Dimensions say what the lines of a made document belong to, such as the cost
// centre of every amount in the books. A step that makes such lines does not
// have to name it: the value comes from the record that the line is about.
type Dimensions struct {
	// When names the lines that have them, such as those on accounts of income
	// and cost. A field can be one of a linked record.
	When []Condition `json:"When,omitempty"`
	// Fields has for every field of the line where its value comes from.
	Fields map[string]Dimension
}

// Dimension has for each kind of record the ways to a value, divided by
// commas. The first one that leads to something counts.
type Dimension struct {
	From map[string]string
}

func (a *Engine) checkDimensions() error {
	for _, route := range sortedKeys(a.config.Dimensions) {
		d, r := a.config.Dimensions[route], a.resource(route)
		bad := func(why string) error { return fmt.Errorf("dimensions of %s %s", route, why) }
		if r == nil || a.config.Lines[route].Parent == "" || len(d.Fields) == 0 {
			return bad("need the lines of a document and a field")
		}
		for _, c := range d.When {
			if _, f, _ := a.way(r, c.Field); f == nil || !slices.Contains([]string{"missing", "present", "eq", "not", "gt", "lt", "gte", "lte"}, c.Op) || len(c.Values) == 0 && c.Op != "missing" && c.Op != "present" {
				return bad("cannot look at " + c.Field)
			}
		}
		for _, name := range sortedKeys(d.Fields) {
			f := r.fieldOrNil(name)
			if f == nil || !f.Optional || f.Formula != "" || f.protected() || f.Ref == "" && len(f.Enum) == 0 || len(d.Fields[name].From) == 0 {
				return bad("need an optional link or choice and where it comes from for " + name)
			}
			for _, route := range sortedKeys(d.Fields[name].From) {
				for _, path := range choices(d.Fields[name].From[route]) {
					_, g, _ := a.way(a.resource(route), path)
					if g == nil || g.Type != f.Type || g.Ref != f.Ref || len(f.Enum) > 0 && len(g.Enum) == 0 || slices.ContainsFunc(g.Enum, func(x string) bool { return !slices.Contains(f.Enum, x) }) {
						return bad("cannot take " + name + " from " + path + " of " + route)
					}
				}
			}
		}
	}
	return nil
}

// valueAlong reads a field of a record or of one that it leads to, as it is inside
// the change that is being made.
func (a *Engine) valueAlong(s *State, r *Resource, x Row, path string) any {
	name, next, linked := strings.Cut(path, ".")
	f := r.fieldOrNil(name)
	if f == nil || x == nil {
		return nil
	}
	if !linked {
		return x[f.Key]
	}
	return a.valueAlong(s, a.resource(f.Ref), s.find(f.Ref, num(x[f.Key])), next)
}

// belongs fills in what a line belongs to, as far as the rule does not say so.
func (a *Engine) belongs(s *State, into *Resource, line Row, made map[string]int, from ...record) {
	d, ok := a.config.Dimensions[into.Route]
	if !ok {
		return
	}
	stored := Row{}
	for k, v := range line {
		if f := into.fieldOrNil(k); f != nil {
			stored[f.Key] = v
		}
	}
	for _, c := range d.When {
		if !c.holds(a.valueAlong(s, into, stored, c.Field)) {
			return
		}
	}
	// Something that this booking just made knows better than the document it is
	// about, such as an hour of work than the whole work order.
	last := max(0, len(from)-1)
	sources := slices.Clone(from[:last])
	for _, route := range sortedKeys(made) {
		if x := s.find(route, made[route]); x != nil {
			sources = append(sources, record{a.resource(route), x})
		}
	}
	sources = append(sources, from[last:]...)
	for name, one := range d.Fields {
		if _, said := line[name]; said {
			continue // The rule says it, also when that is nothing.
		}
		// A line that belongs to nothing says so, or it would be added to one
		// that does.
		line[name] = nil
		for _, src := range sources {
			if line[name] != nil {
				break
			}
			if paths := one.From[src.resource.Route]; paths != "" {
				for _, path := range choices(paths) {
					if v := a.valueAlong(s, src.resource, src.row, path); v != nil {
						line[name] = v
						break
					}
				}
			}
		}
	}
}
