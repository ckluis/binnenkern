package binnenkern

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Print names the component that draws a record on paper. /print/ROUTE/ID shows
// one record. /print/ROUTE takes the address of a list and shows each record of
// it on its own pages.
type Print struct {
	Component string
	// Paper is A4 or Letter. Without it, pages are A4.
	Paper string `json:"Paper,omitempty"`
	// Name is a field that closes the name of the file, after the number of the record.
	Name string `json:"Name,omitempty"`
	// Page is the page the print belongs to, when that is not the resource's
	// own. A role that opens the page may print.
	Page string `json:"Page,omitempty"`
}

func (p Print) page(route string) string {
	if p.Page != "" {
		return p.Page
	}
	return route
}

const mostPrints = 100

//go:embed print.css
var printCSS string

//go:embed print.js
var printScript string

// Browsers know these names as the size of a page. The screen needs a width.
var papers = map[string]string{"A4": "210mm", "Letter": "8.5in"}

// Several documents in one file have no shared page numbers.
func printStyle(paper string, several bool) string {
	width, ok := papers[paper]
	if !ok {
		paper, width = "A4", papers["A4"]
	}
	numbers := "@page{@bottom-right{content:counter(page) \" / \" counter(pages);font:8pt system-ui,sans-serif;color:#6b7080}}"
	if several {
		numbers = ""
	}
	return "@page{size:" + strings.ToLower(paper) + "}" + numbers + ":root{--paper:" + width + "}\n" + printCSS
}

func (a *Engine) checkPrints() error {
	for route, p := range a.config.Prints {
		r := a.resource(route)
		if r == nil || a.isLine(route) || p.Component == "" || p.Page != "" && !ident.MatchString(p.Page) || p.Paper != "" && papers[p.Paper] == "" {
			return fmt.Errorf("invalid print of %s", route)
		}
		if a.opt.Dir != "" {
			if _, e := os.Stat(filepath.Join(a.opt.Dir, "components", filepath.Base(p.Component)+".html")); e != nil {
				return fmt.Errorf("print of %s has no component %s", route, p.Component)
			}
		}
		if f := r.fieldOrNil(p.Name); p.Name != "" && (f == nil || f.protected()) {
			return fmt.Errorf("invalid or protected name %s in the print of %s", p.Name, route)
		}
	}
	for i, route := range a.config.Singles {
		if a.resource(route) == nil || a.isLine(route) || slices.Contains(a.config.Singles[:i], route) {
			return fmt.Errorf("invalid single record %s", route)
		}
	}
	return nil
}

// single returns the one record of a resource, or nothing before it exists or
// when the caller may not read it.
func (v *view) single(route string) (Row, error) {
	if !slices.Contains(v.a.config.Singles, route) {
		return nil, fmt.Errorf("%s is not a single record", route)
	}
	r := v.a.resource(route)
	if r == nil {
		return nil, nil
	}
	for _, x := range v.rows(route) {
		id := num(x[r.prefix()+"_id"])
		out := v.a.context(*r, v.a.state.find(route, id), 0)
		out["id"], out["route"] = float64(id), route
		return out, nil
	}
	return nil, nil
}

// printHTTP draws records on paper with the rows and fields the caller may
// read, exactly as a page would.
func (a *Engine) printHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path, ok := strings.CutPrefix(r.URL.Path, "/print/")
	if !ok || r.Method != "GET" || !editor && a.policy == nil {
		return false
	}
	route, text, one := strings.Cut(path, "/")
	p, known := a.config.Prints[route]
	res := a.resource(route)
	if !known || res == nil || !a.opens(p.page(route)) {
		http.NotFound(w, r)
		return true
	}
	v := a.newView(r)
	var ids []int
	if one {
		id, e := strconv.Atoi(text)
		if e != nil || a.state.find(route, id) == nil {
			http.NotFound(w, r)
			return true
		}
		ids = []int{id}
	} else {
		rows, e := v.selected(res)
		if e != nil {
			invalidList(w, r)
			return true
		}
		for _, x := range rows {
			ids = append(ids, num(x[res.prefix()+"_id"]))
		}
	}
	more := max(0, len(ids)-mostPrints)
	ids = ids[:len(ids)-more]
	ctx := Row{"route": route, "id": 0}
	t, e := a.templates(v, ctx, io.Discard)
	if e == nil {
		followLinks(t)
	}
	number := func(id int) string { return fmt.Sprintf("%s-%d", strings.ToUpper(res.prefix()), id) }
	var sheets bytes.Buffer
	for _, id := range ids {
		if e != nil {
			break
		}
		row := a.context(*res, a.state.find(route, id), 0)
		row["route"], row["id"], row["number"] = route, float64(id), number(id)
		sheets.WriteString(`<article class="bk-sheet">`)
		e = t.ExecuteTemplate(&sheets, p.Component, row)
		sheets.WriteString("</article>\n")
	}
	if e != nil {
		http.Error(w, e.Error(), 500)
		return true
	}
	// Browsers offer the title as the name of the file.
	title := fmt.Sprintf("%s %s", label(route), a.day(0))
	if one {
		title = number(ids[0])
		if p.Name != "" {
			x := a.state.find(route, ids[0])
			f := res.fieldOrNil(p.Name)
			if f != nil && f.Ref != "" {
				if to := a.resource(f.Ref); to != nil && x[f.Key] != nil {
					if y := a.state.find(f.Ref, num(x[f.Key])); y != nil {
						title += " " + a.recordTitle(*to, y)
					}
				}
			} else if f != nil {
				title += " " + plain(x[f.Key])
			}
		}
	}
	paper := r.URL.Query().Get("paper")
	if papers[paper] == "" {
		if paper = p.Paper; paper == "" {
			paper = "A4"
		}
	}
	back := "/" + p.page(route)
	if one {
		back += "/" + text
	}
	var choices []Row
	for _, name := range []string{"A4", "Letter"} {
		q := r.URL.Query()
		q.Set("paper", name)
		choices = append(choices, Row{"name": name, "href": "/print/" + path + "?" + q.Encode(), "on": name == paper})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, e = os.Stat(filepath.Join(a.opt.Dir, "public", "print.css"))
	own := e == nil
	html := a.printed(sheets.Bytes())
	if e = printShell.Execute(w, Row{"Title": title, "Paper": paper, "Papers": choices, "Back": back, "Count": len(ids), "More": more, "Own": own, "Sheets": template.HTML(html), "Lang": a.execution().Language, "Dir": a.execution().Direction}); e != nil {
		http.Error(w, e.Error(), 500)
	}
	return true
}

// printed leaves out the links a role may not follow.
func (a *Engine) printed(html []byte) []byte {
	if a.policy == nil {
		return html
	}
	return a.unlink(html)
}

var printShell = template.Must(template.New("print").Parse(`<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title><link rel="stylesheet" href="/print.css?paper={{.Paper}}{{if gt .Count 1}}&amp;several=yes{{end}}">{{if .Own}}<link rel="stylesheet" href="/static/print.css">{{end}}<script defer src="/print.js"></script></head><body class="bk-print">
<nav class="bk-printbar"><a href="{{.Back}}">Back</a><strong>{{.Title}}{{if gt .Count 1}} · {{.Count}} documents{{end}}</strong>
<span>{{range .Papers}}<a href="{{.href}}" {{if .on}}aria-current="true"{{end}}>{{.name}}</a>{{end}}</span>
<button type="button" data-print>Print or save as PDF</button></nav>
{{if .More}}<p class="bk-printnote">Only the first {{.Count}} are here. Narrow the list to print the other {{.More}}.</p>{{end}}
{{if not .Count}}<p class="bk-printnote">Nothing to print. No record fits these filters.</p>{{end}}
{{.Sheets}}</body></html>`))
