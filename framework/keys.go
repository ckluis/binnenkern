package binnenkern

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

//go:embed keys.js
var keysJS string

// Letters that lists use already: up, down, pick, edit and create.
const takenKeys = "jkxec"

func (a *Engine) validKeys(r *Resource, p Presentation) error {
	names := map[string]bool{}
	for key, name := range p.Keys {
		if len(key) != 1 || key < "a" || key > "z" || strings.Contains(takenKeys, key) || names[name] || !slices.Contains(p.Inline, name) {
			return fmt.Errorf("invalid key %q for %s on %s", key, name, r.Route)
		}
		f := r.field(name)
		if f != nil && f.Ref == "" && f.Many == "" && len(f.Enum) == 0 && !slices.Contains([]string{"date", "number", "integer", "boolean"}, f.Type) {
			return fmt.Errorf("%s of %s has no choices for a key", name, r.Route)
		}
		names[name] = true
	}
	for name, list := range p.Usual {
		if f := r.field(name); f == nil || !numeric(f) || len(list) == 0 {
			return fmt.Errorf("invalid usual numbers for %s on %s", name, r.Route)
		}
	}
	return nil
}

// keys tells a page which letters change something in the records it shows.
func (v *view) keys(route string) (string, error) {
	fields, out := v.a.inlineFields(route), []Row{}
	letters := v.a.config.Presentation[route].Keys
	for _, key := range sortedKeys(letters) {
		if i := slices.IndexFunc(fields, func(f Field) bool { return f.Name == letters[key] }); i >= 0 {
			out = append(out, Row{"key": key, "field": fields[i].Name, "label": fields[i].Label})
		}
	}
	if len(out) == 0 {
		return "", nil
	}
	b, e := json.Marshal(Row{"route": route, "keys": out})
	return string(b), e
}

// puts is what a record gets when somebody drags it to a group of a list, or
// nothing when that group says something that cannot be set that way.
func (v *view) puts(route string, group Row) string {
	name, _ := group["field"].(string)
	r := v.a.resource(route)
	if name == "" || r == nil {
		return ""
	}
	fields := v.a.inlineFields(route)
	f := r.field(name)
	value := group["key"].(string)
	// Without a step the group stands for the kind of step.
	if stage := v.stageOf(r); stage != nil && slices.Contains(stage.Enum, value) {
		f = stage
	}
	if f == nil || f.Type == "date" || !slices.ContainsFunc(fields, func(x Field) bool { return x.Name == f.Name }) || value == "" && !f.Optional || v.a.config.Presentation[route].Asks[f.Name][value] != "" {
		return ""
	}
	return url.Values{f.Name: {value}}.Encode()
}

const mostChoices = 60

// choicesHTTP answers with what a field can become for some records together,
// and how many of them have each value now.
func (a *Engine) choicesHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	route, name, q := r.PostForm.Get("resource"), r.PostForm.Get("field"), strings.ToLower(strings.TrimSpace(r.PostForm.Get("q")))
	res, ids := a.resource(route), several(r.PostForm.Get("rows"))
	fields := a.inlineFields(route)
	i := slices.IndexFunc(fields, func(f Field) bool { return f.Name == name })
	if res == nil || i < 0 || len(q) > 256 {
		http.NotFound(w, r)
		return
	}
	if len(ids) == 0 || len(ids) > maxBatch {
		http.Error(w, fmt.Sprintf("select 1 to %d records", maxBatch), 422)
		return
	}
	var rows []Row
	for _, id := range ids {
		if x := a.state.find(route, id); x != nil {
			rows = append(rows, x)
		}
	}
	if len(rows) == 0 {
		http.NotFound(w, r)
		return
	}
	f, v := fields[i], view{a: a, args: url.Values{}}
	if len(rows) > 1 && f.Unique {
		http.Error(w, f.Label+" differs for every record", 422)
		return
	}
	// The steps of one team mean nothing to another. Together they share the
	// kinds of steps.
	if c := a.config.Stages[route]; c.State == name && c.Group != "" {
		group := res.field(c.Group)
		if group == nil || rows[0][group.Key] == nil || slices.ContainsFunc(rows, func(x Row) bool { return x[group.Key] != rows[0][group.Key] }) {
			if j := slices.IndexFunc(fields, func(f Field) bool { return f.Name == c.Stage }); j >= 0 {
				f = fields[j]
			}
		}
	}
	has := func(match func(any) bool) int {
		n := 0
		for _, x := range rows {
			if match(x[f.Key]) {
				n++
			}
		}
		return n
	}
	is := func(value any) func(any) bool {
		return func(now any) bool {
			return now == nil && value == nil || now != nil && value != nil && plain(now) == plain(value)
		}
	}
	kind, choices, more := "one", []Row{}, false
	add := func(value any, label, hint string, on int) {
		if q != "" && !strings.Contains(strings.ToLower(label), q) {
			return
		}
		if len(choices) == mostChoices {
			more = true
			return
		}
		choices = append(choices, Row{"value": value, "label": label, "hint": hint, "on": on})
	}
	switch {
	case f.Many != "":
		kind = "several"
		options, e := v.severalOptions(route, f.Name, nil)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		for _, o := range options {
			id := num(o["id"])
			add(o["id"], fmt.Sprint(o["name"]), "", has(func(now any) bool { return slices.Contains(several(now), id) }))
		}
	case f.Ref != "":
		to := *a.resource(f.Ref)
		var list []Row
		if c := a.config.Stages[route]; c.State == f.Name {
			var group any
			if g := res.field(c.Group); g != nil {
				group = rows[0][g.Key]
			}
			list = a.statesOf(&a.state, route, group, false)
		} else {
			// A choice that has to agree with another field takes the value of the
			// rows, when they have the same one.
			parent, own := v.dependsOn(route, f), ""
			key := ""
			if parent != nil {
				if at := res.field(parent["own"].(string)); at != nil && rows[0][at.Key] != nil && !slices.ContainsFunc(rows, func(x Row) bool { return x[at.Key] != rows[0][at.Key] }) {
					own, key = plain(rows[0][at.Key]), to.field(parent["ref"].(string)).Key
				}
			}
			for _, x := range v.named(f, q, own, parent) {
				if (key == "" || plain(x[key]) == own) && (f.Fits == "" || a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, x)) {
					list = append(list, x)
				}
			}
			// The viewer is the usual choice for a person, so they come first.
			if f.Ref == a.config.IdentityResource {
				slices.SortStableFunc(list, func(x, y Row) int {
					mine := func(x Row) int {
						if num(x["id"]) == a.actor.User {
							return 0
						}
						return 1
					}
					return mine(x) - mine(y)
				})
			}
		}
		if f.Optional {
			add(nil, a.sayWith("No {1}", strings.ToLower(f.Label)), "", has(is(nil)))
		}
		for _, x := range list {
			hint := ""
			if f.Ref == a.config.IdentityResource && num(x["id"]) == a.actor.User {
				hint = "You"
			}
			add(x["id"], a.called(to, x), hint, has(is(x["id"])))
		}
	case len(f.Enum) > 0:
		asks := a.config.Presentation[route].Asks[f.Name]
		if f.Optional {
			add(nil, a.sayWith("No {1}", strings.ToLower(f.Label)), "", has(is(nil)))
		}
		for _, option := range openChoices(f, rows[0][f.Key]) {
			if slices.ContainsFunc(rows, func(x Row) bool { return !slices.Contains(a.picks(res, f, x, x[f.Key]), option) }) {
				continue
			}
			if asks[option] == "" {
				add(option, a.word(option), "", has(is(option)))
			}
		}
	case f.Type == "boolean":
		add(true, a.say("Yes"), "", has(is(true)))
		add(false, a.say("No"), "", has(func(now any) bool { return now != true }))
	case f.Type == "date":
		kind = "date"
		if f.Optional {
			add(nil, a.sayWith("No {1}", strings.ToLower(f.Label)), "", has(is(nil)))
		}
		today, _ := dated(a.day(0))
		friday := (5 - int(today.Weekday()) + 7) % 7
		for _, day := range []struct {
			name string
			days int
		}{{"Today", 0}, {"Tomorrow", 1}, {"Friday", friday}, {"Next Monday", friday + 3}, {"In two weeks", 14}, {"In a month", 30}} {
			at := today.AddDate(0, 0, day.days)
			if day.name == "Friday" && day.days < 2 {
				continue
			}
			add(dayText(at), a.say(day.name), a.when(at, "Mon 2 Jan"), has(is(dayText(at))))
		}
	default:
		kind = "number"
		if f.Optional {
			add(nil, a.sayWith("No {1}", strings.ToLower(f.Label)), "", has(is(nil)))
		}
		for _, n := range a.config.Presentation[route].Usual[f.Name] {
			add(n, plain(n), "", has(is(n)))
		}
	}
	now := []Row{}
	for _, x := range rows {
		was := x[f.Key]
		if f.Many != "" {
			was = several(was)
		}
		// To take it back, the step itself says more than its kind.
		at := f.Name
		if own := fields[i]; own.Name != at && x[own.Key] != nil {
			at, was = own.Name, x[own.Key]
		}
		now = append(now, Row{"id": x["id"], "version": x["version"], "in": at, "was": was})
	}
	w.Header().Set("Cache-Control", "no-store")
	reply(w, Row{"route": route, "field": f.Name, "label": f.Label, "noun": res.noun(), "kind": kind, "optional": f.Optional, "choices": choices, "more": more, "rows": now})
}
