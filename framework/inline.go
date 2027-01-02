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

//go:embed inline.js
var inlineJS string

// changeEach marks the rows that take a new value together.
const changeEach = "-change"

// validInline checks the fields that people change where they see them, and the
// choices that need an action because more has to be known.
func (a *Engine) validInline(r *Resource, p Presentation) error {
	for i, name := range p.Inline {
		f := r.field(name)
		if f == nil || f.Private || f.Managed || f.Derived || f.Formula != "" || f.Any || f.Key == "id" || f.Key == "version" || slices.Contains(p.Inline[:i], name) {
			return fmt.Errorf("invalid or protected field %s to edit in place on %s", name, r.Route)
		}
	}
	if len(p.Inline) > 0 && !a.directWrite(r.Route, true) && !a.isLine(r.Route) {
		return fmt.Errorf("a record of %s cannot be edited in place", r.Route)
	}
	for name, asks := range p.Asks {
		if !slices.Contains(p.Inline, name) {
			return fmt.Errorf("%s of %s asks for an action and is not edited in place", name, r.Route)
		}
		for value, action := range asks {
			if d := a.config.Actions[action]; d.Resource != r.Route || !slices.Contains(r.field(name).Enum, value) || d.Set[name] != value {
				return fmt.Errorf("action %s does not set %s of %s to %s", action, name, r.Route, value)
			}
		}
	}
	return nil
}

// inlineFields are those the caller may change in place on some record.
func (a *Engine) inlineFields(route string) []Field {
	r := a.resource(route)
	if r == nil || !a.mayChange(route, true, a.policy == nil) {
		return nil
	}
	var out []Field
	names := slices.Clone(a.config.Presentation[route].Inline)
	for _, f := range r.Fields {
		if f.Own != nil && f.Formula == "" && (a.policy == nil || f.Own.changes(a.actor.Role)) {
			names = append(names, f.Name)
		}
	}
	for _, name := range names {
		if f := r.field(name); f != nil && !a.conceals(*f) && (f.Ref == "" || a.resource(f.Ref) != nil) {
			out = append(out, *f)
		}
	}
	return out
}

// inlineOn leaves out what this record does not take now.
func (a *Engine) inlineOn(route string, x Row) []Field {
	fields := a.inlineFields(route)
	if len(fields) == 0 || x == nil {
		return nil
	}
	v, open := view{a: a}, a.takesChange(*a.resource(route), x)
	return slices.DeleteFunc(fields, func(f Field) bool {
		if f.Own != nil {
			return !open && !f.Own.Late
		}
		return !open || v.fixed(route, x["id"], f.Name)
	})
}

// edits names the fields of a record that the viewer may change in place.
func (v *view) edits(route string, id any) string {
	r := v.a.resource(route)
	if r == nil || len(v.a.inlineFields(route)) == 0 {
		return ""
	}
	var out []string
	for _, f := range v.a.inlineOn(route, v.a.state.find(route, num(id))) {
		out = append(out, f.Name)
	}
	return strings.Join(out, " ")
}

// changes lists the fields that several records can get at once. A name or a
// value that has to be unique belongs to one record.
func (v *view) changes(route string) []Field {
	title := v.a.config.Presentation[route].Title
	return slices.DeleteFunc(v.a.inlineFields(route), func(f Field) bool { return f.Unique || f.Key == "name" || f.Name == title })
}

const inlineTemplate = `{{define "control"}}{{$f := .field}}{{if .choice}}{{template "reference" .choice}}{{else if .several}}{{template "several" .several}}{{else if .enum}}<select name="{{$f.Name}}" aria-label="{{$f.Label}}">{{if $f.Optional}}<option value="">Not set</option>{{end}}{{$v := .value}}{{range .enum}}<option value="{{.value}}" {{if eq .value $v}}selected{{end}} {{with .ask}}data-ask="{{.}}"{{end}}>{{label .value}}</option>{{end}}</select>{{else if eq $f.Type "boolean"}}<select name="{{$f.Name}}" aria-label="{{$f.Label}}">{{if $f.Optional}}<option value="">Not set</option>{{end}}<option value="false" {{if eq .value "false"}}selected{{end}}>No</option><option value="true" {{if eq .value "true"}}selected{{end}}>Yes</option></select>{{else if .long}}<textarea name="{{$f.Name}}" aria-label="{{$f.Label}}" rows="4" maxlength="{{$f.Limit}}" {{if not $f.Optional}}required{{end}}>{{.value}}</textarea>{{else}}<input name="{{$f.Name}}" aria-label="{{$f.Label}}" value="{{.value}}" type="{{.type}}" {{if $f.Limit}}maxlength="{{$f.Limit}}"{{end}} {{if $f.Pattern}}pattern="{{$f.Pattern}}"{{end}} {{if eq .type "number"}}step="{{$f.Step}}" {{if $f.Minimum}}min="{{$f.Minimum}}"{{else if and $f.Unit (not $f.Signed)}}min="0"{{end}}{{end}} {{if not $f.Optional}}required{{end}} autocomplete="off">{{end}}{{end}}{{if .id}}<form class="bk-inline" action="/actions/{{.route}}/{{.id}}" method="post" data-create="no"><input type="hidden" name="{{.version}}" value="{{.at}}">{{template "control" .}}</form>{{else}}{{template "control" .}}{{end}}`

// inlineForm answers with the control for one field, with the value it has
// now. Without a record it is an empty one, for several records together.
func (a *Engine) inlineForm(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	route, id, name := r.PostForm.Get("resource"), parseID(r.PostForm.Get("id")), r.PostForm.Get("field")
	res, v := a.resource(route), view{a: a, args: url.Values{}}
	var x Row
	var fields []Field
	if r.PostForm.Has("id") {
		if res != nil {
			x = a.state.find(route, id)
		}
		if x == nil {
			http.NotFound(w, r)
			return
		}
		fields = a.inlineOn(route, x)
	} else {
		fields = v.changes(route)
	}
	i := slices.IndexFunc(fields, func(f Field) bool { return f.Name == name })
	if i < 0 {
		http.Error(w, "This cannot be changed here now.", 422)
		return
	}
	f := fields[i]
	item := Row{"field": f, "value": "", "type": "text", "choice": nil, "several": nil, "enum": nil, "long": f.Limit >= 400, "route": route, "id": id, "version": res.prefix() + "_version", "at": 0}
	var value any
	if x != nil {
		value, item["at"] = x[f.Key], x["version"]
		if value != nil {
			item["value"] = plain(value)
		}
	}
	needed := x != nil && a.main().needs(a.main().resource(route), f, a.main().state.find(route, id)) || x == nil && f.Own != nil && f.Own.Required && len(f.Own.When) == 0
	switch {
	case f.Type == "date":
		item["type"] = "date"
	case f.Many != "":
		props, e := v.severalOf(route, f, value)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		item["several"] = props
	case f.Ref != "":
		item["choice"] = v.reference(route, f, value, !f.Optional || needed)
	case f.Type == "number" || f.Type == "integer":
		item["type"] = "number"
	case f.Key == "email" || f.Own != nil && f.Own.Kind == "email":
		item["type"] = "email"
	case f.Own != nil && f.Own.Kind == "phone":
		item["type"] = "tel"
	case f.Own != nil && f.Own.Kind == "web":
		item["type"] = "url"
	}
	if needed {
		// Where nothing is filled in yet, it can stay that way until somebody
		// knows. Once it is there, it cannot be emptied.
		f.Optional = false
		item["field"] = f
	}
	if len(f.Enum) > 0 {
		choices, asks := []Row{}, a.config.Presentation[route].Asks[name]
		for _, option := range a.picks(res, f, x, value) {
			ask := asks[option]
			if ask != "" && (value != nil && plain(value) == option) {
				ask = ""
			} else if ask != "" && (x == nil || a.unavailable(ask, x, a.policy == nil) != "") {
				continue
			}
			choices = append(choices, Row{"value": option, "ask": ask})
		}
		item["enum"] = choices
	}
	t, err := template.New("inline").Funcs(template.FuncMap{"label": a.labelOf}).Parse(a.source(referenceTemplate + inlineTemplate))
	var html bytes.Buffer
	if err == nil {
		err = t.Execute(&html, item)
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(html.Bytes())
}

// changeMany gives several records the same values. Each one is saved by
// itself, with the checks of a single edit.
func (a *Engine) changeMany(route string, in Row, editor, again bool) (Row, error) {
	r := a.resource(route)
	if r == nil || !a.mayChange(route, true, editor) {
		return nil, forbidden
	}
	values, ok := in["values"].(map[string]any)
	if !ok || len(values) == 0 || len(in) != 2 {
		return nil, fmt.Errorf("expected rows and values")
	}
	var labels []string
	for name, value := range values {
		f := r.field(name)
		if f == nil || f.Key == "id" || f.Key == "version" || a.conceals(*f) {
			return nil, fmt.Errorf("unknown or reserved field %s", name)
		}
		if f.Unique {
			return nil, fmt.Errorf("%s differs for every record", f.Label)
		}
		if value != nil {
			if ask := a.config.Presentation[route].Asks[name][plain(value)]; ask != "" {
				return nil, fmt.Errorf("use the action %s for this", ask)
			}
		}
		labels = append(labels, f.Label)
	}
	slices.Sort(labels)
	rows := a.inPlanOrder(route, in["rows"], func(int) Row { return values })
	before := a.asTheyAre(route, rows)
	done, failed, e := a.eachOne(route, rows, func(b *Engine, r *Resource, x Row) (string, error) {
		given := Row{r.prefix() + "_version": x["version"]}
		for name, value := range values {
			if change, ok := value.(map[string]any); ok && r.field(name).Many != "" {
				var e error
				if value, e = severalChanged(x[r.field(name).Key], change); e != nil {
					return "", e
				}
			}
			given[name] = value
		}
		if _, e := b.write(*r, num(x["id"]), given, ""); e != nil {
			return inPlainWords(e, r, values), nil
		}
		return "", nil
	})
	if e != nil {
		return nil, e
	}
	var back []Row
	if again {
		back = a.waysBack(route, before, done)
	}
	return withBack(Row{"action": "change", "label": strings.Join(labels, ", "), "done": done, "failed": failed}, route, back), nil
}

// inPlainWords names the fields of a refusal the way people see them.
func inPlainWords(e error, r *Resource, values Row) string {
	if e == conflict {
		return staleRow
	}
	reason := e.Error()
	for name := range values {
		reason = strings.ReplaceAll(reason, name, r.field(name).Label)
	}
	return reason
}

const staleRow = "This record changed since the list was loaded."

// eachOne visits picked records one by one. Every record is its own decision
// with its own version check, so one that no longer fits does not stop the
// others. The visit answers with a reason when it did not work.
func (a *Engine) eachOne(route string, rows any, visit func(*Engine, *Resource, Row) (string, error)) (done, failed []Row, err error) {
	items, _ := rows.([]any)
	if len(items) == 0 || len(items) > maxBatch {
		return nil, nil, fmt.Errorf("select 1 to %d records", maxBatch)
	}
	// Nobody else saves in between. A record that is another one now was changed
	// by a record before it in the same list, such as the task it waits for.
	type pick struct {
		id    float64
		stale bool
	}
	var picks []pick
	seen := map[float64]bool{}
	for _, item := range items {
		x, _ := item.(map[string]any)
		id, ok := x["id"].(float64)
		version, okay := x["version"].(float64)
		if !ok || !okay || len(x) != 2 || seen[id] {
			return nil, nil, fmt.Errorf("expected an id and a version for each record")
		}
		seen[id] = true
		now := a.state.find(route, int(id))
		picks = append(picks, pick{id, now != nil && now["version"] != version})
	}
	// One receipt covers one commit. Here the versions stop a repeat instead.
	if a.root != nil {
		a.root.commandKey = ""
	}
	a.commandKey = ""
	done, failed = []Row{}, []Row{}
	for _, p := range picks {
		// Read again, because the record before may have changed this one.
		b := a
		if a.root != nil {
			b = a.root.as(a.actor)
		}
		r := b.resource(route)
		x := b.state.find(route, int(p.id))
		title, reason := fmt.Sprintf("%s-%d", r.code(), int(p.id)), ""
		if x == nil {
			reason = "This record is not available."
		} else if title += " " + b.recordTitle(*r, x); p.stale {
			reason = staleRow
		} else if reason, err = visit(b, r, x); err != nil {
			return nil, nil, err
		}
		if reason != "" {
			failed = append(failed, Row{"id": p.id, "title": title, "reason": a.words().message(reason)})
		} else {
			done = append(done, Row{"id": p.id, "title": title})
		}
	}
	return done, failed, nil
}

// changeHTTP takes the picked rows of a list as a form or as JSON.
func (a *Engine) changeHTTP(w http.ResponseWriter, r *http.Request, res *Resource, editor bool) {
	if r.Method != "POST" {
		w.WriteHeader(405)
		return
	}
	form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
	var in Row
	var e error
	if form {
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return
		}
		rows := pickedRows(r.PostForm["_rows"])
		r.PostForm.Del("_rows")
		var values Row
		if values, e = valuesFor(res, r.PostForm); e == nil {
			for name, value := range values {
				// The rows have others already, which stay.
				if res.field(name).Many != "" {
					values[name] = map[string]any{"add": value}
				}
			}
			in = Row{"rows": rows, "values": map[string]any(values)}
		}
	} else {
		in, e = parse(r)
	}
	var out Row
	if e == nil {
		if _, back := in["undo"]; back && !form {
			out, e = a.takeBack(res.Route, in, editor, asksBack(r))
		} else {
			out, e = a.changeMany(res.Route, in, editor, asksBack(r))
		}
	}
	if e == nil && form && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), 303)
		return
	}
	result(w, out, e)
}

// pickedRows reads the ID:VERSION of each checkbox.
func pickedRows(items []string) []any {
	var rows []any
	for _, item := range items {
		id, version, _ := strings.Cut(item, ":")
		rows = append(rows, map[string]any{"id": float64(parseID(id)), "version": float64(parseID(version))})
	}
	return rows
}
