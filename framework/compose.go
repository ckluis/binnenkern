package binnenkern

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// LineRule writes lines of a created document. Each names a line resource of
// the source record and repeats the rule for every one of its lines. Merge
// adds up amounts of lines that otherwise agree. A line whose Nonzero amount
// is zero is left out, such as tax on an untaxed sale.
type LineRule struct {
	Into    string `json:"Into"`
	Each    string `json:"Each,omitempty"`
	Nonzero string `json:"Nonzero,omitempty"`
	Merge   bool   `json:"Merge,omitempty"`
	Values  Row    `json:"Values"`
}
type record struct {
	resource *Resource
	row      Row
}

const newRecord = "$new."

// checkValue verifies a constant or a $reference against its target field.
func (a *Engine) checkValue(target *Field, value any, made []string, from ...*Resource) bool {
	if target == nil || target.Managed || target.Key == "id" || target.Key == "version" {
		return false
	}
	ref, ok := value.(string)
	if !ok || !strings.HasPrefix(ref, "$") {
		return target.check(value)
	}
	if relativeDay(*target, ref) {
		return true
	}
	if route, ok := strings.CutPrefix(ref, newRecord); ok {
		route, key, field := strings.Cut(route, ".")
		if !slices.Contains(made, route) {
			return false
		}
		if !field {
			return target.Ref == route
		}
		src := a.resource(route).field(key)
		return src != nil && !src.protected() && src.Type == target.Type && src.Ref == target.Ref
	}
	first, next, related := strings.Cut(ref[1:], ".")
	for _, r := range from {
		src := r.field(first)
		if src == nil {
			continue
		}
		if src.protected() {
			return false
		}
		if related {
			next := a.resource(src.Ref).fieldOrNil(next)
			return next != nil && !next.protected() && next.Type == target.Type && next.Ref == target.Ref
		}
		return src.Type == target.Type
	}
	return false
}
func (r *Resource) fieldOrNil(name string) *Field {
	if r == nil {
		return nil
	}
	return r.field(name)
}
func (a *Engine) valueOf(s *State, value any, made map[string]int, from ...record) any {
	ref, ok := value.(string)
	if !ok || !strings.HasPrefix(ref, "$") {
		return value
	}
	if slices.Contains([]string{"$today", "$tomorrow", "$in30days", "$in90days"}, ref) {
		return a.relative(ref)
	}
	if route, ok := strings.CutPrefix(ref, newRecord); ok {
		route, key, field := strings.Cut(route, ".")
		if !field {
			return float64(made[route])
		}
		return s.find(route, made[route])[a.resource(route).field(key).Key]
	}
	first, next, related := strings.Cut(ref[1:], ".")
	for _, src := range from {
		f := src.resource.field(first)
		if f == nil {
			continue
		}
		v := src.row[f.Key]
		if related {
			return s.find(f.Ref, num(v))[a.resource(f.Ref).field(next).Key]
		}
		return v
	}
	return nil
}

func (a *Engine) checkCreate(r *Resource, w *Rule, made []string) bool {
	dest := a.resource(w.Create)
	if dest == nil || a.isLine(w.Create) || w.Marker != "" && (!dest.hasKey(w.Marker) || !dest.hasKey(w.ChildParent)) {
		return false
	}
	for name, value := range w.Values {
		if !a.checkValue(dest.field(name), value, made, r) {
			return false
		}
	}
	for _, rule := range w.Lines {
		into := a.resource(rule.Into)
		if into == nil || a.config.Lines[rule.Into].Parent != w.Create || len(rule.Values) == 0 {
			return false
		}
		from := []*Resource{r}
		if rule.Each != "" {
			if a.config.Lines[rule.Each].Parent != r.Route {
				return false
			}
			from = []*Resource{a.resource(rule.Each), r}
		}
		if f := into.field(rule.Nonzero); rule.Nonzero != "" && !numeric(f) {
			return false
		}
		for name, value := range rule.Values {
			if name == a.config.Lines[rule.Into].Link || !a.checkValue(into.field(name), value, made, from...) {
				return false
			}
		}
	}
	return true
}

// create writes a document from a rule inside the caller's transaction.
func (a *Engine) create(s *State, w *Rule, r *Resource, x Row, made map[string]int, inputs Row) (Row, error) {
	source := record{r, x}
	values := Row{}
	for k, v := range w.Values {
		values[k] = a.valueOf(s, v, made, source)
	}
	maps.Copy(values, inputs)
	lines := map[string][]Row{}
	for _, rule := range w.Lines {
		into := a.resource(rule.Into)
		sources := [][]record{{source}}
		if rule.Each != "" {
			sources = nil
			for _, line := range a.lineRows(*s, rule.Each, num(x["id"])) {
				sources = append(sources, []record{{a.resource(rule.Each), line}, source})
			}
		}
		var added []Row
		for _, from := range sources {
			line := Row{}
			for k, v := range rule.Values {
				line[k] = a.valueOf(s, v, made, from...)
			}
			if rule.Merge && merge(into, added, line) {
				continue
			}
			added = append(added, line)
		}
		for _, line := range added {
			if n, _ := line[rule.Nonzero].(float64); rule.Nonzero == "" || n != 0 {
				lines[rule.Into] = append(lines[rule.Into], line)
			}
		}
	}
	for route, list := range lines {
		values[route] = list
	}
	return a.applyDocument(s, *a.resource(w.Create), 0, values, false, "@workflow")
}
func merge(r *Resource, lines []Row, line Row) bool {
	for _, x := range lines {
		same := true
		for k, v := range line {
			same = same && (numeric(r.field(k)) || x[k] == v)
		}
		if !same {
			continue
		}
		for k, v := range line {
			if f := r.field(k); numeric(f) {
				x[k] = f.round(new(big.Rat).Add(decimal(x[k]), decimal(v)))
			}
		}
		return true
	}
	return false
}

// input finds the definition of an action input. An action that creates a
// record asks for fields of that record.
func (a *Engine) input(d Action, key string) *Field {
	root := a
	if a.root != nil {
		root = a.root
	}
	route := d.Resource
	if d.Creates != nil {
		route = d.Creates.Create
	}
	return root.resource(route).fieldOrNil(key)
}

// suggest offers a starting value for an input, such as the amount still due.
func (a *Engine) suggest(d Action, key string, x Row) any {
	if v, ok := d.Suggest[key]; ok {
		return a.valueOf(&a.state, v, nil, record{a.resource(d.Resource), x})
	}
	if f := a.input(d, key); f != nil && f.Default != nil {
		return a.defaultFor(*f)
	}
	return nil
}
func (a *Engine) checkCreates(name string, d Action) error {
	bad := fmt.Errorf("invalid record created by action %s", name)
	if d.Creates == nil {
		if len(d.Suggest) > 0 && len(d.Inputs) == 0 {
			return bad
		}
	} else if d.Event != "" || d.Extension != nil || d.After != "" || d.Self != "" || !a.checkCreate(a.resource(d.Resource), d.Creates, nil) {
		return bad
	}
	for key, value := range d.Suggest {
		if !slices.Contains(d.Inputs, key) || !a.checkValue(a.input(d, key), value, nil, a.resource(d.Resource)) {
			return bad
		}
	}
	if d.Creates != nil {
		for _, key := range d.Inputs {
			if _, ok := d.Creates.Values[key]; ok {
				return bad
			}
		}
	}
	return nil
}

// flowSets lets a lifecycle name an action whose workflow moves the state.
func (a *Engine) flowSets(action, field, value string) bool {
	for _, flow := range a.config.Workflows {
		if flow.On != action {
			continue
		}
		for _, step := range flow.Steps {
			if step.Set[field] == value {
				return true
			}
		}
	}
	return false
}
