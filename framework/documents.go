package binnenkern

import (
	"encoding/json"
	"fmt"
	"slices"
)

// Keep advertised operations consistent with the lifecycle enforced at commit.
func (a *Engine) directWrite(route string, update bool) bool {
	if a.isLine(route) || slices.Contains(a.guarded(), route) || slices.Contains(a.shelved(), route) {
		return false
	}
	if _, kept := a.config.Billings[route]; kept {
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
	x := v.a.state.find(route, idIn(id))
	if x == nil || r == nil {
		return nil
	}
	var out []Row
	// A link can open a form with some of its values filled in.
	given := Row{}
	for _, name := range v.a.actionsOf(route) {
		d := v.a.config.Actions[name]
		if v.a.unavailable(name, x, v.a.policy == nil) != "" {
			continue
		}
		var fields []Field
		self := ""
		choices, pickers := map[string][]Row{}, map[string]Row{}
		for _, k := range d.Inputs {
			if k == d.Self && a.policy != nil {
				self = k
				continue
			}
			f := a.inputIn(d, k, x)
			f.Optional = slices.Contains(d.Optional, k)
			f.Default = a.suggest(d, k, x)
			if value, ok := v.given(f); ok {
				f.Default, given[k] = value, value
			}
			if list, limited := a.chosen(d, k, x); limited {
				for _, row := range list {
					choices[k] = append(choices[k], a.context(*a.resource(f.Ref), row, 0))
				}
			} else if f.Ref != "" && a.resource(f.Ref) != nil {
				// Every record fits, so offer them the way a form does.
				from := route
				if d.Creates != nil {
					from = d.Creates.Create
				}
				pickers[k] = v.reference(from, f, f.Default, !f.Optional)
			}
			fields = append(fields, f)
		}
		out = append(out, Row{"name": name, "label": a.caption(d, name), "description": d.Description, "fields": fields, "choices": choices, "pickers": pickers, "lines": a.choices(d, x, given), "attach": a.attachable(d, x), "event": d.Event, "self": self, "id": id, "version": x["version"]})
	}
	return out
}

// given reads the starting value of an input from the address of the page.
func (v *view) given(f Field) (any, bool) {
	text := v.args.Get(f.Name)
	if text == "" {
		return nil, false
	}
	var value any = text
	if f.Type != "string" && f.Type != "date" && json.Unmarshal([]byte(text), &value) != nil {
		return nil, false
	}
	return value, f.check(value) && (f.Ref == "" || v.a.state.find(f.Ref, num(value)) != nil)
}

// idIn reads the number of a record. Templates pass numbers, a user id or text
// from the address.
func idIn(id any) int {
	if n, ok := id.(float64); ok {
		return int(n)
	}
	return parseID(plain(id))
}

// Read each reverse link once per render from the viewer's projected rows.
// Keys use the catalog column name, so a second reference to the same entity
// (such as bill-to and ship-to) remains unambiguous.
func (v *view) related(key string, id any) (any, error) {
	for i := range v.a.model {
		r := &v.a.model[i]
		f := r.field(key)
		if f != nil && f.Any && !f.protected() {
			// A link to a record of any kind is a text such as orders/9.
			var out []Row
			for _, x := range v.a.state.where(r.Route, f.Key, id) {
				out = append(out, v.a.context(*r, x, 0))
			}
			return out, nil
		}
		if f == nil || f.Ref == "" || f.protected() {
			continue
		}
		k := reference{key, idIn(id)}
		if rows, ok := v.byReference[k]; ok {
			return rows, nil
		}
		if h := v.a.state.distant(r.Route); h != nil && !h.few(f.Key, float64(k.id)) {
			if l := v.lazily(r.Route); l != nil {
				if l = l.filter(f.Name, "eq", k.id); l != nil {
					return l, nil
				}
			}
		}
		var out []Row
		for _, x := range v.a.state.where(r.Route, f.Key, float64(k.id)) {
			out = append(out, v.a.context(*r, x, 0))
		}
		if v.byReference == nil {
			v.byReference = map[reference][]Row{}
		}
		v.byReference[k] = out
		return out, nil
	}
	// Records this role cannot see count as none.
	if v.a.policy != nil {
		for _, r := range v.a.root.model {
			if f := r.field(key); f != nil && (f.Ref != "" || f.Any) {
				return []Row(nil), nil
			}
		}
	}
	return nil, fmt.Errorf("expected a visible reference, got %s", key)
}
