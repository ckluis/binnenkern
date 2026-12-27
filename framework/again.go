package binnenkern

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// renew looks up the links that an action names once more, and copies what
// comes along them. A sale that was parked an hour ago then pays with what is
// on a gift card now, and not with what was on it when somebody scanned it.
//
// A name is a link of the record or of its lines. A link that finds its record
// by itself is looked up again. Everything that was copied along any of them
// follows, also when it came by way of another copied value.
func (a *Engine) renew(s *State, r Resource, id int, names []string) error {
	if len(names) == 0 {
		return nil
	}
	doc := s.find(r.Route, id)
	fresh := a.renewal(s, r, doc, names, "", nil)
	if values := fresh.values(r, doc); len(values) > 1 {
		if _, e := a.applyOperation(s, r, id, values, false, "@workflow"); e != nil {
			return e
		}
	}
	for _, route := range a.linesOf(r.Route) {
		child := *a.resource(route)
		for i, row := range a.lineRows(*s, route, id) {
			values := a.renewal(s, child, row, names, a.config.Lines[route].Link, fresh).values(child, row)
			if len(values) < 2 {
				continue
			}
			if _, e := a.applyOperation(s, child, num(row["id"]), values, false, "@lines"); e != nil {
				return fmt.Errorf("line %d: %w", i+1, e)
			}
			// A guard on a line has to hold before the action writes anything else.
			now := s.find(route, num(row["id"]))
			for _, f := range child.Fields {
				if n, ok := now[f.Key].(float64); ok && f.Formula != "" {
					if e := f.bounds(n); e != nil {
						return fmt.Errorf("line %d: %w", i+1, e)
					}
				}
			}
		}
	}
	return a.checkThese(*s, r, []Row{s.find(r.Route, id)})
}

// renewed are the new values of the fields that were looked at, by name.
type renewed map[string]any

// values are those that differ from the record, with its version.
func (n renewed) values(r Resource, x Row) Row {
	out := Row{r.prefix() + "_version": x["version"]}
	for name, v := range n {
		if x[r.field(name).Key] != v {
			out[name] = v
		}
	}
	return out
}

func (a *Engine) renewal(s *State, r Resource, row Row, names []string, parent string, above renewed) renewed {
	x, out := Row{}, renewed{}
	for k, v := range row {
		x[k] = v
	}
	set := func(f Field, v any) {
		out[f.Name] = v
		if x[f.Key] = v; v == nil {
			delete(x, f.Key)
		}
	}
	for _, f := range r.Fields {
		if !slices.Contains(names, f.Name) {
			continue
		}
		if f.Infer == nil {
			out[f.Name] = x[f.Key]
			continue
		}
		var to any
		if y := a.kept(s, r, f, x); y != nil {
			to = y["id"]
		}
		set(f, to)
	}
	// A copied value can come from another copied one, so go on until nothing
	// new follows.
	for more := true; more; {
		more = false
		for _, f := range r.Fields {
			if _, done := out[f.Name]; done || !f.Derived || f.Formula != "" || f.Follows != "" || !slices.ContainsFunc(f.sources(), func(from string) bool {
				link, theirs, _ := strings.Cut(from, ".")
				_, here := out[link]
				_, there := above[theirs]
				return here || link == parent && there
			}) {
				continue
			}
			set(f, cmp.Or(a.inherited(*s, r, f, x), a.defaultFor(f)))
			more = true
		}
	}
	return out
}

// checkAgain refuses names that an action cannot look up again.
func (a *Engine) checkAgain(d Action) error {
	for _, name := range d.Again {
		known := false
		for _, route := range append([]string{d.Resource}, a.linesOf(d.Resource)...) {
			f := a.resource(route).fieldOrNil(name)
			known = known || f != nil && f.Ref != "" && !f.protected() && (f.Infer == nil || f.Infer.Always && f.Infer.Look)
		}
		if !known {
			return errors.New("Again names links of the record or its lines")
		}
	}
	return nil
}
