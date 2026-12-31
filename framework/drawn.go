package binnenkern

import (
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The application names lists in Drawn that have no page of their own. The
// framework draws a list, a record and a form for each, with every button the
// caller has. An application changes a part of them with a component of the same
// name, and what stands around them with pages/_drawn/index.html and
// pages/_drawn/[id].html, where :list stands for the name of the resource.

//go:embed drawn.html
var drawnParts string

//go:embed drawn_page.html
var drawnPage string

//go:embed drawn.css
var drawnCSS string

// drawnPages is where an application keeps its own frame. No resource can have
// this name.
const drawnPages = "_drawn"

// drawn tells whether the framework draws the pages of a list. It needs no
// lock: requests ask it before they have one, and other companies ask the first.
func (a *Engine) drawn(route string) bool {
	if c := a.announced.Load(); c != nil {
		return slices.Contains(c.Drawn, route)
	}
	return slices.Contains(a.config.Drawn, route)
}

// drawnFile is the text of a page that the framework draws.
func (a *Engine) drawnFile(route string, id int) ([]byte, error) {
	name, part := "index.html", "drawn-list"
	if id > 0 {
		name, part = "[id].html", "drawn-record"
	}
	b, e := os.ReadFile(filepath.Join(a.opt.Dir, "pages", drawnPages, name))
	if os.IsNotExist(e) {
		text := strings.Replace(drawnPage, "drawn-list></drawn-list", part+"></"+part, 1)
		if id > 0 {
			text = strings.Replace(text, `source=":list"`, `source=":list" record=":id"`, 1)
		}
		b, e = []byte(text), nil
	}
	return []byte(strings.ReplaceAll(string(b), ":list", route)), e
}

func (a *Engine) checkDrawn() error {
	for i, route := range a.config.Drawn {
		r := a.resource(route)
		if r == nil || r.Own != nil || a.isLine(route) || reserved(route) || slices.Contains(a.internal(), route) || slices.Contains(a.config.Singles, route) || slices.Contains(a.config.Drawn[:i], route) {
			return fmt.Errorf("the framework cannot draw pages for %s", route)
		}
		for _, file := range []string{route + ".html", route + "/index.html", route + "/[id].html"} {
			if _, e := os.Stat(filepath.Join(a.opt.Dir, "pages", file)); e == nil {
				return fmt.Errorf("%s has a page of its own in pages/%s, so leave it out of Drawn", route, file)
			}
		}
	}
	return nil
}

// createPath is the address of a blank form with some values filled in. It is
// empty when the caller has no page for that.
func (a *Engine) createPath(route string, values url.Values) string {
	q := url.Values{}
	for k, list := range values {
		q[k] = list
	}
	if a.drawn(route) {
		if !a.opens(route) {
			return ""
		}
		q.Set("new", "yes")
		return "/" + route + "?" + q.Encode()
	}
	if !a.opens("create") {
		return ""
	}
	q.Set("resource", route)
	return "/create?" + q.Encode()
}

// drawnLists is what a menu shows: the name of the application and the lists
// that the framework draws.
func (v *view) drawnLists() Row {
	here, _, _ := strings.Cut(strings.Trim(v.path, "/"), "/")
	out := []Row{}
	for _, route := range v.a.config.Drawn {
		if v.a.resource(route) != nil && v.a.opens(route) {
			out = append(out, Row{"route": route, "name": v.a.labelOf(route), "current": route == here})
		}
	}
	return Row{"name": v.a.config.Name, "lists": out}
}

// drawnColumns are the fields of a line, in the order of its form.
func (v *view) drawnColumns(route string) []Field {
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	l := v.a.config.Lines[route]
	shows := func(f *Field) bool {
		return f != nil && f.Key != "id" && f.Key != "version" && f.Name != l.Link && f.Name != l.Position && !f.protected()
	}
	var out []Field
	for _, name := range v.a.config.Presentation[route].Columns {
		if f := r.field(name); shows(f) {
			out = append(out, *f)
		}
	}
	for _, f := range r.Fields {
		if shows(&f) && (len(v.a.config.Presentation[route].Columns) == 0 || (f.Own != nil || f.needsAnswer()) && !slices.ContainsFunc(out, func(x Field) bool { return x.Name == f.Name })) {
			out = append(out, f)
		}
	}
	return out
}

// drawnPicker is a choice of records for an input of a button.
func (v *view) drawnPicker(route, name string, f Field) Row {
	p := v.reference(route, f, f.Default, !f.Optional)
	p["name"], p["from"], p["parent"] = name, "", nil
	return p
}

// drawnAttached names a record that a button can put with another one.
func (v *view) drawnAttached(action string, x Row) Row {
	d := v.a.config.Actions[action]
	if d.Attach == nil || v.a.resource(d.Attach.Each) == nil {
		return nil
	}
	r := v.a.resource(d.Attach.Each)
	id := num(x[r.prefix()+"_id"])
	return Row{"route": r.Route, "id": id, "title": v.a.readTitle(*r, v.a.state.find(r.Route, id))}
}

// connected finds the records of other lists that point at this one, such as
// the visits of a technician.
func (v *view) connected(route string, id any) []Row {
	out := []Row{}
	n := idIn(id)
	hidden := v.a.internal()
	for _, r := range v.a.model {
		if n < 1 || v.a.isLine(r.Route) || slices.Contains(hidden, r.Route) || v.a.recordPath(r.Route, 1) == "" {
			continue
		}
		first := len(out)
		for _, f := range r.Fields {
			if f.Ref != route || f.protected() {
				continue
			}
			rows, total := v.pointing(r, f, n)
			add := ""
			if v.a.mayWrite(r.Route, false, v.a.policy == nil) && !f.Managed && !f.Derived {
				add = v.a.createPath(r.Route, url.Values{f.Name: {fmt.Sprint(n)}})
			}
			if total == 0 && add == "" {
				continue
			}
			list := []Row{}
			for _, x := range rows {
				list = append(list, Row{"id": x["id"], "number": numberOf(&r, num(x["id"])), "title": v.a.readTitle(r, x), "href": v.a.recordPath(r.Route, num(x["id"]))})
			}
			out = append(out, Row{"route": r.Route, "field": f.Name, "name": r.plural(), "label": f.Label, "rows": list, "total": total, "all": "/" + r.Route + "?" + url.Values{f.Name: {fmt.Sprint(n)}}.Encode(), "add": add})
		}
		// Two links from the same list need their own names to tell them apart.
		if len(out) > first+1 {
			for _, x := range out[first:] {
				x["name"] = fmt.Sprintf("%s, %s", x["name"], inside(x["label"].(string)))
			}
		}
	}
	return out
}

// drawnFields are the parts of a record. What the application shows in the list
// or below the lines is there too, also when the system fills it in.
func (v *view) drawnFields(route string) []Row {
	r := v.a.resource(route)
	parts := v.recordParts(route)
	if r == nil {
		return nil
	}
	if len(parts) == 0 {
		// The system fills in all of it.
		parts = []Row{{"name": "", "fields": []Field{}}}
	}
	p := v.a.config.Presentation[route]
	names := append([]string{p.State, p.Due}, p.List...)
	if len(p.List) == 0 {
		for _, c := range (&view{a: v.a}).columns(route) {
			names = append(names, c["name"].(string))
		}
	}
	first, _ := parts[0]["fields"].([]Field)
	for _, name := range append(append(names, p.Totals...), p.Value) {
		f := r.field(name)
		if f == nil || slices.ContainsFunc(parts, func(x Row) bool {
			return slices.ContainsFunc(x["fields"].([]Field), func(y Field) bool { return y.Name == name })
		}) {
			continue
		}
		first = append(first, *f)
		parts[0]["fields"] = first
	}
	return parts
}

// drawnForm are the parts of a form. An application that orders its form with
// Columns asks for those fields, and for what a record cannot do without.
func (v *view) drawnForm(route string, id any) []formPart {
	parts := v.formParts(route, id)
	for i := range parts {
		parts[i].Fields = slices.DeleteFunc(slices.Clone(parts[i].Fields), func(f Field) bool { return !v.answers(route, idIn(id), f) })
	}
	p := v.a.config.Presentation[route]
	if len(p.Columns) == 0 || len(p.Short) > 0 || len(parts) != 1 || parts[0].Laid {
		return parts
	}
	var out []Field
	for _, name := range p.Columns {
		if i := slices.IndexFunc(parts[0].Fields, func(f Field) bool { return f.Name == name }); i >= 0 {
			out = append(out, parts[0].Fields[i])
		}
	}
	for _, f := range parts[0].Fields {
		if (f.Own != nil || f.Key == "version" || f.needsAnswer() || v.args.Get(f.Name) != "") && !slices.Contains(p.Columns, f.Name) {
			out = append(out, f)
		}
	}
	return []formPart{{Fields: out}}
}

// answers tells whether a person can answer a field in a form. What they may
// not read is not theirs to fill in, and a state that only buttons change is not
// a question.
func (v *view) answers(route string, id int, f Field) bool {
	a := v.a
	if a.policy != nil && a.conceals(f) && (id > 0 || !a.enters(route, f.Name)) {
		return false
	}
	if id > 0 && slices.Contains(a.keptBack(route, id), f.Name) {
		return false
	}
	l, ok := a.config.Lifecycles[f.Name]
	if !ok || l.Resource != route {
		return true
	}
	if id > 0 {
		return !l.ActionOnly
	}
	return len(l.Allowed[""]) != 1 || f.Default == nil
}
