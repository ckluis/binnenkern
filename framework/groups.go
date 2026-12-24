package binnenkern

import (
	"slices"
	"strings"
	"time"
)

// A list can be put in groups with ?group=field in its address: by a choice, a
// linked record, yes or no, or the month of a day. The groups come in the order
// of the choices, of the names or of the months.

// groupField is the field a list is grouped by, or nil.
func (v *view) groupField(r *Resource) *Field {
	f := r.listedField(v.args.Get("group"))
	if f == nil || !groupable(*f) || f.historyExcluded() {
		return nil
	}
	return f
}

func groupable(f Field) bool {
	return !f.Any && slices.Contains([]string{"link", "choice", "yesno", "date"}, f.kind())
}

// stageOf is the kind of step that comes with the step a list is grouped by.
func (v *view) stageOf(r *Resource) *Field {
	c, f := v.a.config.Stages[r.Route], v.groupField(r)
	if f == nil || c.State != f.Name {
		return nil
	}
	return r.field(c.Stage)
}

// orders are the fields a list is sorted by, the most important first. A minus
// in front turns a field around. The groups come before the rest.
func (v *view) orders(r *Resource) []string {
	order := v.args.Get("sort")
	if order == "" {
		order = v.a.config.DefaultSort[r.Route][v.args.Get("scope")]
	}
	var out []string
	for _, key := range strings.Split(order, ",") {
		if key != "" && !slices.ContainsFunc(out, func(had string) bool { return strings.TrimPrefix(had, "-") == strings.TrimPrefix(key, "-") }) {
			out = append(out, key)
		}
	}
	if f := v.groupField(r); f != nil {
		first := f.Name
		if slices.Contains(out, "-"+f.Name) {
			first = "-" + f.Name
		}
		out = slices.Insert(slices.DeleteFunc(out, func(key string) bool { return strings.TrimPrefix(key, "-") == f.Name }), 0, first)
	}
	return out
}

// rank is the place of a choice among the others. What is empty comes last.
func (f Field) rank(v any) int {
	if i := slices.Index(f.Enum, plain(v)); i >= 0 {
		return i
	}
	return len(f.Enum)
}

// inOrder sorts by the place of a choice in its list.
func (l *list) inOrder(f Field, down bool) *list {
	if !l.plain(f) {
		return nil
	}
	c := l.with()
	var words []string
	for _, word := range f.Enum {
		words = append(words, c.bind(word)+"::text")
	}
	return c.by("array_position(ARRAY["+strings.Join(words, ",")+"],t."+q(f.Name)+"::text)", down, false)
}

// groupsOf divides the rows of one page of a list. All has every record of the
// group, also those on other pages, so a page can count and add them up.
// Without groups it answers with one that has no field.
func (v *view) groupsOf(route string, rows []Row, all any) ([]Row, error) {
	whole := Row{"field": "", "key": "", "label": "", "count": 0, "rows": rows, "all": all}
	r := v.a.resource(route)
	if r == nil {
		return []Row{whole}, nil
	}
	f := v.groupField(r)
	if f == nil || len(rows) == 0 {
		return []Row{whole}, nil
	}
	total, e := length(all)
	if e != nil {
		return nil, e
	}
	keyOf := func(x Row) any {
		if day, ok := x[f.Name].(string); ok && f.Type == "date" && len(day) >= 7 {
			return day[:7]
		}
		return x[f.Name]
	}
	// Work without a team has no step of its own, so the kind of step divides it.
	stage := v.stageOf(r)
	stageIn := func(x Row) any {
		if stage == nil || x[f.Name] != nil {
			return nil
		}
		return x[stage.Name]
	}
	var out []Row
	for start := 0; start < len(rows); {
		key, kind, end := keyOf(rows[start]), stageIn(rows[start]), start+1
		for end < len(rows) && keyOf(rows[end]) == key && stageIn(rows[end]) == kind {
			end++
		}
		x := Row{"field": f.Name, "key": plain(key), "label": v.groupLabel(*f, rows[start], key), "count": end - start, "rows": rows[start:end], "all": rows[start:end]}
		if kind != nil {
			x["key"], x["label"] = plain(kind), v.cell(*stage, rows[start])
		}
		// Only the first and the last group of a page can go on elsewhere.
		if len(rows) < total && (start == 0 || end == len(rows)) {
			switch {
			case key == nil:
				x["all"] = whereOf(all, f.Name, "missing")
				if kind != nil {
					x["all"] = whereOf(x["all"], stage.Name, "eq", kind)
				}
			case f.Type == "date":
				x["all"] = v.periodOf(all, f.Name, key.(string))
			default:
				x["all"] = whereOf(all, f.Name, "eq", key)
			}
			if x["count"], e = length(x["all"]); e != nil {
				return nil, e
			}
		}
		out = append(out, x)
		start = end
	}
	return out, nil
}

func (v *view) groupLabel(f Field, x Row, key any) string {
	if key == nil {
		return "Without " + strings.ToLower(f.Label)
	}
	switch f.kind() {
	case "date":
		if d, e := time.Parse("2006-01", key.(string)); e == nil {
			return d.Format("January 2006")
		}
	case "yesno":
		return f.Label + ": " + strings.ToLower(v.cell(f, x))
	}
	return v.cell(f, x)
}

// sorting describes the order of a list for its menu: each field with the
// address that turns it around and the one that leaves it out.
func (v *view) sorting(route string) []Row {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	group, keys := v.groupField(r), v.orders(r)
	var out []Row
	for i, key := range keys {
		name, down := strings.CutPrefix(key, "-")
		f := r.field(name)
		if f == nil {
			continue
		}
		turned := slices.Clone(keys)
		if turned[i] = "-" + name; down {
			turned[i] = name
		}
		out = append(out, Row{"name": name, "label": f.Label, "down": down, "group": group != nil && group.Name == name, "turn": v.url("sort", strings.Join(turned, ",")), "without": v.url("sort", strings.Join(slices.Delete(slices.Clone(keys), i, i+1), ","))})
	}
	return out
}

// sortedBy is the head of a column: where a click leads, where a click with
// Shift leads that keeps the other fields, and its place in the order now.
func (v *view) sortedBy(route, name string) Row {
	out := Row{"href": v.url("sort", name), "also": v.url("sort", name), "at": 0, "down": false, "many": false}
	r := v.a.resource(route)
	if r == nil {
		return out
	}
	list := v.sorting(route)
	keys := v.orders(r)
	for i, x := range list {
		if x["name"] == name {
			out["at"], out["down"], out["also"], out["many"] = i+1, x["down"], x["turn"], len(list) > 1
			if x["down"] == false {
				out["href"] = v.url("sort", "-"+name)
			}
			return out
		}
	}
	out["also"] = v.url("sort", strings.Join(append(keys, name), ","))
	return out
}

// groupBy lists the fields a list can be grouped by.
func (v *view) groupBy(route string) []Row {
	var out []Row
	now := v.args.Get("group")
	// The lanes of a board are its groups.
	lanes, board := []Field(nil), false
	if r := v.a.resource(route); r != nil && v.shows(r) == "board" {
		lanes, board = v.a.laneFields(r), true
	}
	for _, c := range v.listFields(route) {
		if f := c["field"].(Field); groupable(f) && !f.historyExcluded() && (!board || slices.ContainsFunc(lanes, func(g Field) bool { return g.Name == f.Name })) {
			out = append(out, Row{"name": f.Name, "label": f.Label, "active": f.Name == now, "href": v.url("group", f.Name)})
		}
	}
	return out
}
