package binnenkern

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// A field with Many holds any number of records of one kind, such as the labels
// of a task. It is kept and sent as their numbers in order, such as 3,7, so it
// is one value for a form, a file and a version check.

const mostSeveral = 50

// checkSeveral checks a field that holds several records.
func (a *Engine) checkSeveral(r *Resource, f Field) error {
	if f.Many == "" {
		return nil
	}
	if to := a.resource(f.Many); to == nil || a.isLine(f.Many) || f.Type != "string" || f.Ref != "" || f.Any || !f.Optional || f.Limit > 0 && f.Limit < 400 || len(f.Enum) > 0 || f.Pattern != "" || f.Formula != "" || f.Managed || f.Derived || f.protected() || f.Unique || f.Default != nil || f.From != "" {
		return fmt.Errorf("invalid choice of several records %s on %s", f.Name, r.Route)
	}
	for name, rules := range a.config.Views[r.Route] {
		for _, rule := range rules {
			if rule.Field == f.Name && rule.Op != "missing" && rule.Op != "present" {
				return fmt.Errorf("view %s of %s can only ask whether %s is empty", name, r.Route, f.Name)
			}
		}
	}
	return nil
}

// several reads the numbers of a value.
func several(v any) []int {
	text, _ := v.(string)
	var out []int
	for _, part := range strings.Split(text, ",") {
		if n := parseID(strings.TrimSpace(part)); n > 0 {
			out = append(out, n)
		}
	}
	return out
}

// joinSeveral writes numbers in the one way they are kept.
func joinSeveral(ids []int) any {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return nil
	}
	return joined(ids)
}

// severalIn accepts a list of numbers and a text with them. Anything else stays
// as it is, and the check refuses it.
func severalIn(v any) (any, error) {
	var ids []int
	switch v := v.(type) {
	case nil:
		return nil, nil
	case string:
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			n := parseID(part)
			if n < 1 {
				return nil, errors.New("must be numbers such as 3,7")
			}
			ids = append(ids, n)
		}
	case []any:
		for _, x := range v {
			n := num(x)
			if x != float64(n) || n < 1 {
				return nil, errors.New("must be numbers such as 3,7")
			}
			ids = append(ids, n)
		}
	default:
		return nil, errors.New("must be numbers such as 3,7")
	}
	out := joinSeveral(ids)
	if len(several(out)) > mostSeveral {
		return nil, fmt.Errorf("can have %d at most", mostSeveral)
	}
	return out, nil
}

// severalShown gives the chosen records that the viewer can read.
func (v *view) severalShown(f Field, value any) []Row {
	to := v.a.resource(f.Many)
	if to == nil {
		return nil
	}
	var out []Row
	for _, id := range several(value) {
		if x := v.a.state.find(f.Many, id); x != nil {
			out = append(out, Row{"id": id, "name": v.a.readTitle(*to, x), "row": v.a.context(*to, x, 0)})
		}
	}
	return out
}

func severalNames(rows []Row) string {
	var names []string
	for _, x := range rows {
		names = append(names, plain(x["name"]))
	}
	return strings.Join(names, ", ")
}

// chosen gives the records of a field with their name and their own row, for a
// template that draws them.
func (v *view) severalChosen(route, name string, value any) ([]Row, error) {
	r := v.a.resource(route)
	if r == nil || r.field(name) == nil || r.field(name).Many == "" {
		return nil, fmt.Errorf("%s of %s does not hold several records", name, route)
	}
	return v.severalShown(*r.field(name), value), nil
}

// severalOptions lists what can be chosen. What is chosen already stays in the
// list, also when it can no longer be picked.
func (v *view) severalOptions(route, name string, value any) ([]Row, error) {
	r := v.a.resource(route)
	if r == nil || r.field(name) == nil || r.field(name).Many == "" {
		return nil, fmt.Errorf("%s of %s does not hold several records", name, route)
	}
	f, on := r.field(name), several(value)
	to := v.a.resource(f.Many)
	if to == nil {
		return nil, nil
	}
	out := []Row{}
	for _, x := range v.a.state.all(f.Many) {
		id := num(x["id"])
		picked := slices.Contains(on, id)
		if picked || f.Fits == "" || v.a.eligible(Action{Resource: f.Many, Scope: f.Fits}, x) {
			out = append(out, Row{"id": id, "name": v.a.readTitle(*to, x), "on": picked, "row": v.a.context(*to, x, 0)})
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(plain(x["name"])), strings.ToLower(plain(y["name"])))
	})
	return out, nil
}

// holdsSeveral filters rows by the records they hold.
func holdsSeveral(rows []Row, key, op string, values []string) []Row {
	want := map[int]bool{}
	for _, v := range values {
		want[parseID(v)] = true
	}
	var out []Row
	for _, x := range rows {
		if slices.ContainsFunc(several(x[key]), func(id int) bool { return want[id] }) == (op == "eq") {
			out = append(out, x)
		}
	}
	return out
}

// severalList is a value as PostgreSQL looks into it.
func severalList(col string) string { return "string_to_array(" + col + ",',')" }

// severalSQL is the same test in PostgreSQL.
func severalSQL(col, op string, values []string, bind func(any) string) string {
	var either []string
	for _, v := range values {
		either = append(either, severalList(col)+" @> ARRAY["+bind(strconv.Itoa(parseID(v)))+"::text]")
	}
	text := "(" + strings.Join(either, " OR ") + ")"
	if op == "not" {
		text = "NOT coalesce(" + text + ",false)"
	}
	return text
}

// severalTemplate draws the choice of several records. The empty value goes
// along with every form, because a list with nothing chosen sends nothing.
const severalTemplate = `{{define "several"}}<input type="hidden" name="{{.name}}" value=""><select multiple data-several name="{{.name}}" aria-label="{{.field.Label}}" size="4"{{with .add}} data-add="{{.route}}" data-noun="{{.noun}}"{{end}}>{{range .options}}<option value="{{.id}}" {{if .on}}selected{{end}}>{{.name}}</option>{{end}}</select>{{end}}`

// severalOf gives that template what it draws.
func (v *view) severalOf(route string, f Field, value any) (Row, error) {
	options, e := v.severalOptions(route, f.Name, value)
	if e != nil {
		return nil, e
	}
	props := Row{"name": f.Name, "field": f, "options": options, "add": nil}
	if f.Fits == "" && len(v.a.quickFields(f.Many)) > 0 {
		props["add"] = Row{"route": f.Many, "noun": strings.ToLower(v.a.resource(f.Many).noun())}
	}
	return props, nil
}

// severalChanged adds and takes away records, for rows that differ in the rest.
func severalChanged(before any, change map[string]any) (any, error) {
	ids := several(before)
	for name, list := range change {
		text, e := severalIn(list)
		if e != nil {
			return nil, e
		}
		switch name {
		case "add":
			ids = append(ids, several(text)...)
		case "remove":
			ids = slices.DeleteFunc(ids, func(id int) bool { return slices.Contains(several(text), id) })
		default:
			return nil, errors.New("use add and remove")
		}
	}
	return joinSeveral(ids), nil
}

// holding is holdsSeveral. An index on the numbers of the field serves it.
func (l *list) holding(f Field, op string, values []string) *list {
	if !l.plain(f) {
		return nil
	}
	c := l.with()
	c.add(severalSQL("t."+q(f.Name), op, values, c.bind))
	return c
}

// keepUnseen puts back the records that a role cannot see in a field, because
// its form could not send them.
func (a *Engine) keepUnseen(r Resource, id int, in Row) Row {
	old := a.state.find(r.Route, id)
	for name, value := range in {
		f := r.field(name)
		if f == nil || f.Many == "" || old == nil {
			continue
		}
		sent, e := severalIn(value)
		if e != nil {
			continue
		}
		ids := several(sent)
		for _, had := range several(old[f.Key]) {
			if a.state.find(f.Many, had) == nil {
				ids = append(ids, had)
			}
		}
		in = maps.Clone(in)
		in[name] = joinSeveral(ids)
	}
	return in
}
