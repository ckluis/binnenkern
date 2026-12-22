package binnenkern

import (
	_ "embed"
	"fmt"
	"net/http"
	"strings"
)

//go:embed references.js
var referencesJS string

// Both renderers consume the same projected rows. Large sets are searched
// without materializing record templates, nested relations or private fields.
const referenceTemplate = `{{define "reference"}}{{if .large}}<span data-picker="{{.route}}" data-key="{{.field.Name}}" data-caption="{{.field.Label}}" data-current="{{or .current .blank}}" {{if .parent}}data-depends="{{.parent.own}}"{{end}}><input type="number" min="1" name="{{.name}}" {{with .from}}data-from="{{.}}"{{end}} value="{{.value}}" placeholder="Record ID" {{if .required}}required{{end}}><small role="status">{{.current}}</small></span>{{else}}<select {{if .required}}required {{end}}name="{{.name}}" aria-label="{{.field.Label}}" {{with .from}}data-from="{{.}}"{{end}} {{if .parent}}data-parent="{{.parent.own}}"{{end}}><option value="">{{.none}}</option>{{range .options}}<option value="{{.id}}" {{if $.parent}}data-ref="{{.parent}}"{{end}} {{if .selected}}selected{{end}}>{{.name}}</option>{{end}}</select>{{end}}{{end}}`

// reference draws a choice of records. The last argument names the empty choice
// where that means something, such as a new account.
func (v *view) reference(route string, f Field, selected any, required bool, none ...string) Row {
	a := v.a
	id := fmt.Sprint(selected)
	if selected == nil {
		id = ""
	}
	parent := v.dependsOn(route, f)
	props := Row{"large": false, "name": f.Name, "from": "", "route": route, "field": f, "value": id, "required": required, "parent": parent, "current": "", "blank": "", "none": "Select…"}
	if f.From != "" {
		props["from"] = v.sourceLinks(f)
	}
	if len(none) > 0 {
		props["none"], props["blank"] = none[0], none[0]
	}
	if a.state.size(f.Ref) > 80 {
		props["large"] = true
		if row := a.state.find(f.Ref, parseID(id)); row != nil {
			props["current"] = a.called(*a.resource(f.Ref), row)
		}
		return props
	}
	choices := []Row{}
	for _, row := range a.state.all(f.Ref) {
		if f.Fits != "" && fmt.Sprint(row["id"]) != id && !a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, row) {
			continue
		}
		item := Row{"id": row["id"], "name": a.called(*a.resource(f.Ref), row), "selected": fmt.Sprint(row["id"]) == id}
		if parent != nil {
			item["parent"] = row[a.resource(f.Ref).field(parent["ref"].(string)).Key]
		}
		choices = append(choices, item)
	}
	props["options"] = choices
	return props
}

// called names a record in a choice: its own name, or its title where it has none.
func (a *Engine) called(r Resource, row Row) string {
	if name, ok := row["name"].(string); ok {
		return name
	}
	return a.recordTitle(r, row)
}

// offered draws only the records an action accepts.
func (v *view) offered(f Field, list []Row, selected any) Row {
	r, options := v.a.resource(f.Ref), []Row{}
	for _, row := range list {
		options = append(options, Row{"id": row["id"], "name": v.a.recordTitle(*r, row), "selected": row["id"] == selected})
	}
	return Row{"large": false, "name": f.Name, "from": "", "none": "Select…", "field": f, "required": true, "parent": nil, "options": options}
}

func (a *Engine) referenceOptions(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid search", 400)
		return
	}
	args := r.PostForm
	route := args.Get("resource")
	res := a.resource(route)
	if res == nil {
		http.NotFound(w, r)
		return
	}
	f := res.field(args.Get("field"))
	if f == nil || f.Ref == "" || a.resource(f.Ref) == nil {
		http.NotFound(w, r)
		return
	}
	q := strings.ToLower(strings.TrimSpace(args.Get("q")))
	if len(q) > 256 {
		http.Error(w, "Search too long", 400)
		return
	}
	v := view{a: a}
	parent := v.dependsOn(route, *f)
	var parentKey string
	if parent != nil && args.Get("parent") != "" {
		parentKey = a.resource(f.Ref).field(parent["ref"].(string)).Key
	}
	choices := []Row{}
	for _, row := range v.named(*f, q, args.Get("parent"), parent) {
		if parentKey != "" && fmt.Sprint(row[parentKey]) != args.Get("parent") {
			continue
		}
		name := a.called(*a.resource(f.Ref), row)
		if (strings.Contains(strings.ToLower(name), q) || fmt.Sprint(row["id"]) == q) && (f.Fits == "" || a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, row)) {
			choices = append(choices, Row{"id": row["id"], "name": name})
			if len(choices) == 25 {
				break
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	reply(w, choices)
}
