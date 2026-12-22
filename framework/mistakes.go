package binnenkern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// Mistake is one deliberate fault in the rules of an application. Rules are
// data, so making one needs no build. If no check or test notices it, nobody
// would notice the same fault made by accident either.
type Mistake struct {
	Kind, Name string
	make       func(map[string]any)
	text       []byte
}

// Rules returns the text of app.json with the mistake in it.
func (m Mistake) Rules() ([]byte, error) {
	rules, e := readRules(m.text)
	if e != nil {
		return nil, e
	}
	m.make(rules)
	return json.MarshalIndent(rules, "", "  ")
}

func readRules(text []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(text))
	d.UseNumber()
	out := map[string]any{}
	return out, d.Decode(&out)
}

// within walks to an object inside the rules.
func within(x any, path ...string) map[string]any {
	for _, name := range path {
		m, _ := x.(map[string]any)
		x = m[name]
	}
	m, _ := x.(map[string]any)
	return m
}
func texts(x any) (out []string) {
	list, _ := x.([]any)
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}
func without(x any, name string) []any {
	list, _ := x.([]any)
	return slices.DeleteFunc(slices.Clone(list), func(v any) bool { return v == name })
}

// Mistakes lists the faults worth trying in the application of a directory: a
// condition, a closed date, a frozen field or a reaction that is gone, and a
// permission too many. With the text of an earlier app.json it lists only those
// in rules that changed since.
func Mistakes(dir string, since []byte) ([]Mistake, error) {
	text, e := os.ReadFile(filepath.Join(dir, "app.json"))
	if e != nil {
		return nil, e
	}
	now, e := readRules(text)
	if e != nil {
		return nil, e
	}
	var old map[string]any
	if since != nil {
		if old, e = readRules(since); e != nil {
			return nil, fmt.Errorf("the earlier rules: %w", e)
		}
	}
	changed := func(path ...string) bool {
		if old == nil {
			return true
		}
		last := len(path) - 1
		return !reflect.DeepEqual(within(now, path[:last]...)[path[last]], within(old, path[:last]...)[path[last]])
	}
	var out []Mistake
	add := func(kind, name string, make func(map[string]any)) {
		out = append(out, Mistake{kind, name, make, text})
	}
	drop := func(kind, name, key string, path ...string) {
		add(kind, name, func(x map[string]any) { delete(within(x, path...), key) })
	}
	names := func(m map[string]any) []string { return slices.Sorted(maps.Keys(m)) }

	actions := within(now, "Actions")
	for _, name := range names(actions) {
		d := within(actions, name)
		view, _ := d["Scope"].(string)
		resource, _ := d["Resource"].(string)
		// A condition of an action also changes when the view it names does.
		if !changed("Actions", name) && (view == "" || !changed("Views", resource, view)) {
			continue
		}
		for _, rule := range []string{"Scope", "Require", "DifferentFrom", "Above", "Limit"} {
			if d[rule] != nil {
				drop("condition", "action "+name+" without "+rule, rule, "Actions", name)
			}
		}
	}
	policies := within(now, "Policies")
	everyone := within(now, "Everyone")
	for _, role := range names(policies) {
		p := within(policies, role)
		may := append(texts(p["Actions"]), texts(everyone["Actions"])...)
		for _, name := range names(actions) {
			if !slices.Contains(may, name) && (changed("Actions", name) || changed("Policies", role, "Actions")) {
				add("permission", "role "+role+" may "+name, func(x map[string]any) {
					p := within(x, "Policies", role)
					list, _ := p["Actions"].([]any)
					p["Actions"] = append(list, name)
				})
			}
		}
		for _, route := range names(within(p, "Hidden")) {
			if !changed("Policies", role, "Hidden", route) {
				continue
			}
			for _, field := range texts(within(p, "Hidden")[route]) {
				add("permission", "role "+role+" sees "+field, func(x map[string]any) {
					hidden := within(x, "Policies", role, "Hidden")
					hidden[route] = without(hidden[route], field)
				})
			}
		}
		for _, route := range names(within(p, "Only")) {
			if changed("Policies", role, "Only", route) {
				drop("permission", "role "+role+" sees all "+route, route, "Policies", role, "Only")
			}
		}
	}
	for _, route := range names(within(everyone, "Hidden")) {
		if !changed("Everyone", "Hidden", route) {
			continue
		}
		for _, field := range texts(within(everyone, "Hidden")[route]) {
			add("permission", "everyone sees "+field, func(x map[string]any) {
				hidden := within(x, "Everyone", "Hidden")
				hidden[route] = without(hidden[route], field)
			})
		}
	}
	for _, name := range names(within(now, "Locks")) {
		if !changed("Locks", name) {
			continue
		}
		before := texts(within(old, "Locks", name)["Dates"])
		for _, field := range texts(within(now, "Locks", name)["Dates"]) {
			if !slices.Contains(before, field) {
				add("closed date", "lock "+name+" without "+field, func(x map[string]any) {
					l := within(x, "Locks", name)
					l["Dates"] = without(l["Dates"], field)
				})
			}
		}
	}
	for _, field := range names(within(now, "Lifecycles")) {
		if !changed("Lifecycles", field) {
			continue
		}
		l := within(now, "Lifecycles", field)
		for _, name := range texts(l["Frozen"]) {
			add("state", "state "+field+" without frozen "+name, func(x map[string]any) {
				l := within(x, "Lifecycles", field)
				l["Frozen"] = without(l["Frozen"], name)
			})
		}
		for _, state := range names(within(l, "Required")) {
			drop("state", "state "+field+" without what "+state+" needs", state, "Lifecycles", field, "Required")
		}
		for _, rule := range []string{"ActionOnly", "WorkflowOnly", "Creator"} {
			if l[rule] != nil {
				drop("state", "state "+field+" without "+rule, rule, "Lifecycles", field)
			}
		}
	}
	for _, name := range names(within(now, "Workflows")) {
		if changed("Workflows", name) {
			drop("reaction", "no workflow "+name, name, "Workflows")
		}
	}
	for i := range out {
		out[i].Name = strings.ReplaceAll(out[i].Name, "\n", " ")
	}
	return out, nil
}
