package binnenkern

import (
	"fmt"
	"maps"
	"slices"
)

// Keep advertised operations consistent with the lifecycle enforced at commit.
func (a *Engine) directWrite(route string, update bool) bool {
	if a.isLine(route) {
		return false
	}
	for _, l := range a.config.Lifecycles {
		if l.Resource == route && (update && l.ActionOnly && len(l.Editable) == 0 || !update && l.WorkflowOnly) {
			return false
		}
	}
	return true
}

// Select commands against the actual visible record, never a template's
// copy of its fields. The action handler checks again on submission.
func (v *view) commands(route string, id any) []Row {
	a := v.a
	r := v.a.resource(route)
	x := v.a.state.find(route, num(id))
	if x == nil || r == nil {
		return nil
	}
	var out []Row
	for _, name := range slices.Sorted(maps.Keys(v.a.config.Actions)) {
		d := v.a.config.Actions[name]
		if d.Resource != route || v.a.unavailable(name, x, v.a.policy == nil) != "" {
			continue
		}
		var fields []Field
		for _, k := range d.Inputs {
			f := *a.input(d, k)
			f.Default = a.suggest(d, k, x)
			fields = append(fields, f)
		}
		out = append(out, Row{"name": name, "label": d.caption(name), "description": d.Description, "fields": fields, "event": d.Event, "id": id, "version": x["version"]})
	}
	return out
}

// Build each reverse link once per render from the viewer's projected rows.
// Keys use the catalog column name, so a second reference to the same entity
// (such as bill-to and ship-to) remains unambiguous.
func (v *view) related(key string, id any) ([]Row, error) {
	if v.byReference == nil {
		v.byReference = map[string]map[int][]Row{}
	}
	if _, ok := v.byReference[key]; !ok {
		var route string
		for _, r := range v.a.model {
			if f := r.field(key); f != nil && f.Ref != "" && !f.protected() {
				route = r.Route
				break
			}
		}
		if route == "" {
			return nil, fmt.Errorf("expected a visible reference, got %s", key)
		}
		index := map[int][]Row{}
		for _, x := range v.rows(route) {
			if parent := num(x[key]); parent > 0 {
				index[parent] = append(index[parent], x)
			}
		}
		v.byReference[key] = index
	}
	return v.byReference[key][num(id)], nil
}
