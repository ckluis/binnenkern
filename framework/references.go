package binnenkern

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

//go:embed references.js
var referencesJS string

// Both renderers consume the same projected rows. Large sets are searched
// without materializing record templates, nested relations or private fields.
const referenceTemplate = severalTemplate + `{{define "reference"}}{{if .large}}<span data-picker="{{.route}}" data-key="{{.field.Name}}" data-caption="{{.field.Label}}" data-current="{{or .current .blank}}" {{with .add}}data-add="{{.route}}" data-noun="{{.noun}}"{{end}} {{if .parent}}data-depends="{{.parent.own}}"{{end}} {{with .relates}}data-relates="{{.}}" data-none="{{$.none}}"{{end}}><input {{if .relates}}type="text" autocomplete="off" aria-label="{{.field.Label}}"{{else}}type="number" min="1"{{end}} name="{{.name}}" {{with .from}}data-from="{{.}}"{{end}} value="{{.value}}" placeholder="{{or .example "Record ID"}}" {{if .required}}required{{end}}><small role="status">{{.current}}</small></span>{{else}}<select {{if .required}}required {{end}}{{if .combo}}data-combo {{end}}{{with .add}}data-add="{{.route}}" data-noun="{{.noun}}" {{end}}name="{{.name}}" aria-label="{{.field.Label}}" {{with .from}}data-from="{{.}}"{{end}} {{if .parent}}data-parent="{{.parent.own}}"{{end}}><option value="">{{.none}}</option>{{range .options}}<option value="{{.id}}" {{if index . "kept"}}data-kept{{else if $.parent}}data-ref="{{.parent}}"{{end}} {{if .selected}}selected{{end}}>{{.name}}</option>{{end}}</select>{{end}}{{end}}`

// shortChoice is the longest list that needs no search.
const shortChoice = 7

// reference draws a choice of records. The last argument names the empty choice
// where that means something, such as a new account.
func (v *view) reference(route string, f Field, selected any, required bool, none ...string) Row {
	a := v.a
	id := fmt.Sprint(selected)
	if selected == nil {
		id = ""
	}
	parent := v.dependsOn(route, f)
	props := Row{"large": false, "name": f.Name, "from": "", "route": route, "field": f, "value": id, "required": required, "parent": parent, "current": "", "blank": "", "none": v.a.say("Select…"), "combo": false, "add": nil, "relates": nil, "example": ""}
	// A field that only takes some records cannot promise to take a new one.
	if f.Fits == "" && len(a.quickFields(f.Ref)) > 0 {
		props["add"], props["combo"] = Row{"route": f.Ref, "noun": strings.ToLower(a.resource(f.Ref).noun())}, true
	}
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
	// Saving a form does not empty a link to a record that this person cannot see.
	// A number in the address is no such link.
	if a.policy != nil && parseID(id) > 0 && v.args.Get(f.Name) == "" && !slices.ContainsFunc(choices, func(x Row) bool { return x["selected"] == true }) {
		choices = append(choices, Row{"id": parseID(id), "name": a.say("You cannot open this"), "selected": true, "kept": true})
	}
	props["options"] = choices
	// A short list is quicker as it is.
	if len(choices) > shortChoice {
		props["combo"] = true
	}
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
		options = append(options, Row{"id": row["id"], "name": v.a.readTitle(*r, row), "selected": row["id"] == selected})
	}
	return Row{"large": false, "name": f.Name, "from": "", "none": v.a.say("Select…"), "field": f, "required": true, "parent": nil, "options": options, "combo": len(options) > shortChoice, "add": nil}
}

// quickFields are what a small form asks to add a record on the way, such as a
// customer who is new while their order is written. It is empty when the
// application names none or the caller cannot create these records.
func (a *Engine) quickFields(route string) []Field {
	r := a.resource(route)
	if r == nil || !a.mayChange(route, false, a.policy == nil) {
		return nil
	}
	var out []Field
	for _, name := range a.config.Presentation[route].Quick {
		if f := r.field(name); f != nil {
			out = append(out, *f)
		}
	}
	for _, f := range r.Fields {
		if len(out) > 0 && f.Own != nil && f.Own.Required && f.Formula == "" && (a.policy == nil || f.Own.changes(a.actor.Role)) {
			f.Optional = false
			out = append(out, f)
		}
	}
	return out
}

// validQuick checks that the small form asks for all that a new record needs.
// The person it belongs to is whoever adds it.
func (a *Engine) validQuick(r *Resource, quick []string) error {
	if len(quick) == 0 {
		return nil
	}
	if !a.directWrite(r.Route, false) && !a.isLine(r.Route) || len(a.linesOf(r.Route)) > 0 {
		return fmt.Errorf("a record of %s cannot be added with a small form", r.Route)
	}
	for _, name := range quick {
		if f := r.field(name); f == nil || f.Private || f.Managed || f.Derived || f.Formula != "" || f.Any || f.Key == "id" || f.Key == "version" {
			return fmt.Errorf("invalid or protected field %s in the small form of %s", name, r.Route)
		}
	}
	for _, f := range r.Fields {
		if f.Optional || f.Managed || f.Derived || f.Formula != "" || f.Default != nil || f.From != "" || f.Key == "id" || f.Key == "version" || f.Ref != "" && f.Ref == a.config.IdentityResource || f.Name == a.config.Lines[r.Route].Link || f.Name == a.config.Lines[r.Route].Position {
			continue
		}
		if !slices.Contains(quick, f.Name) {
			return fmt.Errorf("the small form of %s does not ask for %s", r.Route, f.Name)
		}
	}
	return nil
}

// needsAnswer tells whether a new record cannot do without an answer to a field.
func (f Field) needsAnswer() bool {
	return !f.Optional && !f.Managed && !f.Derived && f.Formula == "" && f.Default == nil && f.From == "" && f.Key != "id" && f.Key != "version" && f.Own == nil
}

// validShort checks that nothing a new record needs is out of sight.
func (a *Engine) validShort(r *Resource, short []string) error {
	if len(short) == 0 {
		return nil
	}
	for i, name := range short {
		if f := r.field(name); f == nil || f.Managed || f.Derived || f.Formula != "" || f.Key == "id" || f.Key == "version" || slices.Contains(short[:i], name) {
			return fmt.Errorf("invalid field %s at the start of the form of %s", name, r.Route)
		}
	}
	for _, f := range r.Fields {
		if f.needsAnswer() && !slices.Contains(short, f.Name) {
			return fmt.Errorf("the form of %s has to start with %s, which every record needs", r.Route, f.Name)
		}
	}
	return nil
}

// formPart is a part of a form. More holds the fields that can wait. Laid is
// set when an administrator arranged the form. Then Headings has the text above
// a field, and added fields stand between the others.
type formPart struct {
	More     bool
	Fields   []Field
	Laid     bool
	Headings map[string]string
}

// formParts divides the fields of a form. A new record starts with the few that
// Short names and those that the address fills in already. A record that is
// there shows all its fields.
func (v *view) formParts(route string, id any) []formPart {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	p := v.a.config.Presentation[route]
	if l, laid := v.laid(route); laid || r.Own != nil {
		return v.laidParts(r, l, idIn(id) == 0)
	}
	fields := slices.DeleteFunc(slices.Clone(r.Fields), func(f Field) bool {
		return v.args.Get(f.Name) == "" && (slices.Contains(p.Unasked, f.Name) || idIn(id) == 0 && slices.Contains(p.Later, f.Name))
	})
	if len(p.Short) == 0 || idIn(id) > 0 {
		return []formPart{{Fields: fields}}
	}
	var first, more []Field
	for _, name := range p.Short {
		if f := r.field(name); f != nil {
			first = append(first, *f)
		}
	}
	for _, f := range fields {
		switch {
		case slices.Contains(p.Short, f.Name):
		case v.args.Get(f.Name) != "" || f.Own != nil:
			first = append(first, f)
		case v.a.asked(r, f):
			more = append(more, f)
		}
	}
	parts := []formPart{{Fields: first}}
	if len(more) > 0 {
		parts = append(parts, formPart{More: true, Fields: more})
	}
	return parts
}

// laidParts are the parts of a form that an administrator arranged.
func (v *view) laidParts(r *Resource, l Layout, fresh bool) []formPart {
	needed, later := v.a.needed(r), v.a.config.Presentation[r.Route].Later
	first, more := formPart{Laid: true, Headings: map[string]string{}}, formPart{Laid: true, More: true, Headings: map[string]string{}}
	if !fresh {
		// A page sends the revision along with an existing record.
		first.Fields = append(first.Fields, *r.byKey("version"))
	}
	for _, part := range v.a.arranged(r, l) {
		told := map[bool]bool{}
		for _, name := range part.Fields {
			f := *r.field(name)
			if f.Formula != "" || fresh && slices.Contains(later, name) && v.args.Get(name) == "" {
				continue
			}
			waits := fresh && len(l.Short) > 0 && !slices.Contains(l.Short, name) && !slices.Contains(needed, name) && v.args.Get(name) == ""
			to := &first
			if waits {
				to = &more
			}
			if !told[waits] {
				told[waits] = true
				if part.Name != "" {
					to.Headings[name] = part.Name
				}
			}
			to.Fields = append(to.Fields, f)
		}
	}
	for _, name := range v.a.config.Presentation[r.Route].Unasked {
		if f := r.field(name); f != nil && v.args.Get(name) != "" {
			first.Fields = append(first.Fields, *f)
		}
	}
	if len(more.Fields) == 0 {
		return []formPart{first}
	}
	return []formPart{first, more}
}

const quickTemplate = `<form action="/actions/{{.route}}" method="post" data-create="yes" data-once data-title="{{.title}}">
<h2>New {{.noun}}</h2><p data-error role="alert" hidden></p>
{{range .hidden}}<input type="hidden" name="{{.name}}" value="{{.value}}">{{end}}
{{range .fields}}{{$f := .field}}<label><span>{{$f.Label}}</span>{{if .choice}}{{template "reference" .choice}}{{else if $f.Enum}}<select name="{{$f.Name}}" data-label="{{$f.Label}}">{{if $f.Optional}}<option value="">Not set</option>{{end}}{{$v := .value}}{{range $f.Enum}}<option value="{{.}}" {{if eq . $v}}selected{{end}}>{{label .}}</option>{{end}}</select>{{else if eq $f.Type "boolean"}}<select name="{{$f.Name}}" data-label="{{$f.Label}}"><option value="false">No</option><option value="true" {{if eq .value "true"}}selected{{end}}>Yes</option></select>{{else}}<input name="{{$f.Name}}" data-label="{{$f.Label}}" value="{{.value}}" type="{{.type}}" {{if $f.Limit}}maxlength="{{$f.Limit}}"{{end}} {{if $f.Pattern}}pattern="{{$f.Pattern}}"{{end}} {{if eq .type "number"}}step="{{$f.Step}}" {{if $f.Minimum}}min="{{$f.Minimum}}"{{else if and $f.Unit (not $f.Signed)}}min="0"{{end}}{{end}} {{if and (not $f.Optional) (not $f.From)}}required{{end}} autocomplete="off">{{end}}</label>
{{end}}<footer><button type="button" data-cancel>Cancel</button><button class="primary">Add {{.noun}}</button></footer></form>`

// quickForm answers with the small form for one kind of record. The rest can
// be filled in later on its own page.
func (a *Engine) quickForm(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	args := r.PostForm
	route := args.Get("resource")
	fields := a.quickFields(route)
	if len(fields) == 0 {
		http.NotFound(w, r)
		return
	}
	res, v := a.resource(route), view{a: a, args: url.Values{}}
	title := cmpOr(a.config.Presentation[route].Title, res.prefix()+"_name")
	given := map[string]string{title: args.Get("name")}
	if link := a.config.Lines[route].Link; link != "" {
		// A new line belongs to a document that takes it now.
		given[link] = args.Get("value")
		if !a.takesChange(*res, Row{res.field(link).Key: float64(parseID(given[link]))}) {
			http.Error(w, "This cannot be changed here now.", 422)
			return
		}
	}
	// The new contact of an order belongs to the customer of that order.
	if from := args.Get("value"); from != "" {
		for _, f := range res.Fields {
			if f.Ref == "" || !strings.HasSuffix(args.Get("parent"), f.Name[len(res.prefix()):]) {
				continue
			}
			if a.state.find(f.Ref, parseID(from)) != nil {
				given[f.Name] = from
			}
		}
	}
	shown, asked := []Row{}, map[string]bool{}
	for _, f := range fields {
		asked[f.Name] = true
	}
	// What has to be there and is not asked comes from another record, so that
	// one has to be chosen, such as the product that names a line.
	leads := map[string]bool{}
	for _, f := range res.Fields {
		if !f.Optional && !asked[f.Name] && f.Default == nil {
			for _, from := range f.sources() {
				link, _, _ := strings.Cut(from, ".")
				leads[link] = true
			}
		}
	}
	for _, f := range fields {
		f.Optional = f.Optional && !leads[f.Name]
		value := given[f.Name]
		if value == "" && f.Default != nil {
			value = plain(a.defaultFor(f))
		}
		if value == "" && f.Type == "date" && !f.Optional {
			value = a.day(0)
		}
		kind := map[string]string{"date": "date", "number": "number", "integer": "number"}[f.Type]
		if kind == "" {
			kind = "text"
			if f.Key == "email" {
				kind = "email"
			}
		}
		item := Row{"field": f, "value": value, "type": kind, "choice": nil}
		if f.Ref != "" {
			choice := v.reference(route, f, value, !f.Optional)
			choice["add"] = nil
			item["choice"] = choice
		}
		shown = append(shown, item)
	}
	hidden := []Row{}
	for _, f := range res.Fields {
		if asked[f.Name] {
			continue
		}
		if value := given[f.Name]; value != "" {
			hidden = append(hidden, Row{"name": f.Name, "value": value})
		} else if f.Ref != "" && f.Ref == a.config.IdentityResource && !f.Optional && a.actor.User > 0 {
			hidden = append(hidden, Row{"name": f.Name, "value": a.actor.User})
		}
	}
	t, err := template.New("quick").Funcs(template.FuncMap{"label": a.labelOf}).Parse(a.source(referenceTemplate + quickTemplate))
	var html bytes.Buffer
	if err == nil {
		err = t.Execute(&html, Row{"route": route, "noun": strings.ToLower(res.noun()), "title": title, "fields": shown, "hidden": hidden})
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(html.Bytes())
}

func (a *Engine) referenceOptions(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid search", 400)
		return
	}
	args := r.PostForm
	route := args.Get("resource")
	if id := parseID(args.Get("relates")); id > 0 {
		a.relatable(w, r, route, id)
		return
	}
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
