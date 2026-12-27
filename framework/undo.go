package binnenkern

import (
	"bytes"
	"fmt"
	"maps"
	"net/http"
)

// A page that sends this header learns with the answer how to take the change
// back. Everybody else gets the answer that they always got.
const wantsBack = "X-Undo"

func asksBack(r *http.Request) bool { return r.Header.Get(wantsBack) == "yes" }

// anew is the caller with the records as they are now, after a save.
func (a *Engine) anew() *Engine {
	if a.root != nil {
		return a.root.as(a.actor)
	}
	return a
}

// givesBack tells whether a field can get an earlier value from the caller.
func (a *Engine) givesBack(f Field) bool {
	return f.Key != "id" && f.Key != "version" && !f.Private && !f.Managed && !f.Derived && f.Formula == "" && !a.conceals(f) &&
		(f.Own == nil || a.policy == nil || f.Own.changes(a.actor.Role))
}

func alike(x, y any) bool { return bytes.Equal(encode(x), encode(y)) }

// wayBack lists what a change did to a record, also to the fields that
// followed by themselves. It is nothing when the caller cannot edit the record
// any more.
func (a *Engine) wayBack(route string, before Row) Row {
	b := a.anew()
	r, x := b.resource(route), b.state.find(route, num(before["id"]))
	if x == nil || !b.mayChange(route, true, b.policy == nil) || !b.takesChange(*r, x) {
		return nil
	}
	changes := Row{}
	for _, f := range r.Fields {
		if b.givesBack(f) && !alike(before[f.Key], x[f.Key]) {
			changes[f.Name] = Row{"from": before[f.Key], "to": x[f.Key]}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return Row{"id": x["id"], "changes": changes}
}

// takeBack gives records the values that they had before a change. A record
// that got another value since then keeps it, whoever gave it. Other changes of
// the same record stay as well.
func (a *Engine) takeBack(route string, in Row, editor, again bool) (Row, error) {
	r := a.resource(route)
	if r == nil || !a.mayChange(route, true, editor) {
		return nil, forbidden
	}
	items, _ := in["undo"].([]any)
	if len(in) != 1 || len(items) == 0 || len(items) > maxBatch {
		return nil, fmt.Errorf("expected undo with 1 to %d records", maxBatch)
	}
	all, picks := map[int]map[string]any{}, []any{}
	for _, item := range items {
		x, _ := item.(map[string]any)
		id, ok := x["id"].(float64)
		changes, _ := x["changes"].(map[string]any)
		if !ok || len(x) != 2 || len(changes) == 0 {
			return nil, fmt.Errorf("expected an id and the changes of each record")
		}
		for name, change := range changes {
			f, c := r.field(name), Row{}
			if m, ok := change.(map[string]any); ok {
				c = m
			}
			_, from := c["from"]
			_, to := c["to"]
			if f == nil || !a.givesBack(*f) {
				return nil, fmt.Errorf("unknown or reserved field %s", name)
			}
			if !from || !to || len(c) != 2 {
				return nil, fmt.Errorf("expected from and to for %s", name)
			}
		}
		version := 0.0
		if now := a.state.find(route, int(id)); now != nil {
			version = now["version"].(float64)
		}
		all[int(id)] = changes
		picks = append(picks, map[string]any{"id": id, "version": version})
	}
	var back []Row
	done, failed, e := a.eachOne(route, picks, func(b *Engine, r *Resource, x Row) (string, error) {
		given := Row{r.prefix() + "_version": x["version"]}
		for name, change := range all[num(x["id"])] {
			c := change.(map[string]any)
			if !alike(x[r.field(name).Key], c["to"]) {
				return b.sayWith("{1} changed again since then, so it stays.", r.field(name).Label), nil
			}
			given[name] = c["from"]
		}
		was := maps.Clone(x)
		if _, e := b.write(*r, num(x["id"]), given, ""); e != nil {
			return inPlainWords(e, r, given), nil
		}
		if way := b.wayBack(route, was); again && way != nil {
			back = append(back, way)
		}
		return "", nil
	})
	if e != nil {
		return nil, e
	}
	return withBack(Row{"action": "undo", "label": a.say("Undone"), "done": done, "failed": failed}, route, back), nil
}

// withBack adds the way back to an answer.
func withBack(out Row, route string, rows []Row) Row {
	if len(rows) > 0 {
		out["undo"] = Row{"route": route, "rows": rows}
	}
	return out
}
