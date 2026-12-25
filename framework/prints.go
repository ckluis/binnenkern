package binnenkern

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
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
	// Paper is A4, Letter, or the roll of a receipt printer: 80mm or 58mm.
	// Without it, pages are A4.
	Paper string `json:"Paper,omitempty"`
	// Name is a field that closes the name of the file, after the number of the record.
	Name string `json:"Name,omitempty"`
	// Page is the page the print belongs to, when that is not the resource's
	// own. A role that opens the page may print.
	Page string `json:"Page,omitempty"`
	// Outside marks paper that goes to the customer or supplier of the record.
	// It is in their language, whoever prints it.
	Outside bool `json:"Outside,omitempty"`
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
var papers = map[string]string{"A4": "210mm", "Letter": "8.5in", "80mm": "80mm", "58mm": "58mm"}

// roll tells whether paper comes from a roll. A document is then one page, as
// long as it needs to be.
func roll(paper string) bool { return strings.HasSuffix(paper, "mm") }

// paperChoices are the sizes a print can switch to. A receipt stays on a roll.
func paperChoices(paper string) []string {
	if roll(paper) {
		return []string{"80mm", "58mm"}
	}
	return []string{"A4", "Letter"}
}

// Several documents in one file have no shared page numbers.
func printStyle(paper string, several bool) string {
	width, ok := papers[paper]
	if !ok {
		paper, width = "A4", papers["A4"]
	}
	if roll(paper) {
		return "@page{size:" + paper + " auto;margin:0}:root{--paper:" + width + "}\n" + strings.Replace(printCSS, "@page{margin:16mm 15mm 18mm}\n", "", 1) + rollCSS
	}
	numbers := "@page{@bottom-right{content:counter(page) \" / \" counter(pages);font:8pt system-ui,sans-serif;color:#6b7080}}"
	if several {
		numbers = ""
	}
	return "@page{size:" + strings.ToLower(paper) + "}" + numbers + ":root{--paper:" + width + "}\n" + printCSS
}

// Receipt printers print black only, and close to the edge.
const rollCSS = `.bk-print{font-size:9pt;line-height:1.35;color:black}.bk-sheet{padding:4mm 3mm 8mm}
@media screen and (max-width:700px){.bk-sheet{padding:4mm 3mm 8mm}}
@media print{.bk-sheet{padding:2mm 3mm 6mm}}
`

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
	first, _, _ := v.windowed(v.listOf(route), 1)
	for _, x := range first {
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
	more := 0
	if one {
		id, e := strconv.Atoi(text)
		if e != nil || a.state.find(route, id) == nil {
			http.NotFound(w, r)
			return true
		}
		ids = []int{id}
	} else {
		rows, e := v.chosen(res)
		if e != nil {
			invalidList(w, r)
			return true
		}
		v.args.Del("page")
		shown, _, _ := v.windowed(rows, mostPrints)
		for _, x := range shown {
			ids = append(ids, num(x[res.prefix()+"_id"]))
		}
		count, _ := length(rows)
		more = max(0, count-mostPrints)
	}
	// Each sheet can be in another language, and one can be asked for in any.
	chosen := r.URL.Query().Get("language")
	if a.config.Regions[chosen].Language == "" {
		chosen = ""
	}
	press, languages := map[string]*printer{}, map[string]bool{}
	var sheets bytes.Buffer
	var e error
	for _, id := range ids {
		b := a.speaking(chosen)
		if chosen == "" && p.Outside {
			b = a.towards(route, id)
		}
		where := b.execution().Locale
		on := press[where]
		if on == nil {
			if on, e = b.printer(b.newView(r), route, 0); e != nil {
				break
			}
			press[where] = on
		}
		languages[b.execution().Language] = true
		fmt.Fprintf(&sheets, `<article class="bk-sheet" lang="%s" dir="%s">`, b.words().code(), b.words().side())
		e = on.sheet(&sheets, id)
		sheets.WriteString("</article>\n")
		if e != nil {
			break
		}
	}
	if e != nil {
		http.Error(w, e.Error(), 500)
		return true
	}
	// Browsers offer the title as the name of the file.
	title := fmt.Sprintf("%s %s", a.labelOf(route), a.day(0))
	if one {
		title = a.printTitle(res, ids[0])
	}
	paper, usual := r.URL.Query().Get("paper"), a.usualPaper(p)
	if len(press) == 1 {
		for _, on := range press {
			usual = on.a.usualPaper(p)
		}
	}
	if !slices.Contains(paperChoices(usual), paper) {
		paper = usual
	}
	if r.URL.Query().Has("pdf") {
		raw, e := makePDF(title, paper, sheets.Bytes())
		if e != nil {
			http.Error(w, e.Error(), 422)
			return true
		}
		a.sendFile(w, r, fileName(title+".pdf"), "application/pdf", raw)
		return true
	}
	back := "/" + p.page(route)
	if one {
		back += "/" + text
	}
	with := r.URL.Query()
	with.Set("pdf", "1")
	pdf := "/print/" + path + "?" + with.Encode()
	var choices []Row
	for _, name := range paperChoices(paper) {
		q := r.URL.Query()
		q.Set("paper", name)
		choices = append(choices, Row{"name": name, "href": "/print/" + path + "?" + q.Encode(), "on": name == paper})
	}
	var others []Row
	if spoken := a.spokenHere(); len(spoken) > 1 && len(ids) > 0 {
		for _, x := range spoken {
			q := r.URL.Query()
			q.Set("language", x.locale)
			others = append(others, Row{"name": x.name, "href": "/print/" + path + "?" + q.Encode(), "on": len(languages) == 1 && languages[x.language]})
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, e = os.Stat(filepath.Join(a.opt.Dir, "public", "print.css"))
	own := e == nil
	html := a.printed(sheets.Bytes())
	if e = printShell.in(a.words()).Execute(w, Row{"PDF": pdf, "Title": title, "Paper": paper, "Papers": choices, "Languages": others, "Back": back, "Count": len(ids), "More": more, "Own": own, "Sheets": template.HTML(html), "Lang": a.execution().Language, "Dir": a.execution().Direction}); e != nil {
		http.Error(w, e.Error(), 500)
	}
	return true
}

// usualPaper is the paper of a print. What goes to a country with A4 is on A4.
func (a *Engine) usualPaper(p Print) string {
	_, country, _ := strings.Cut(a.execution().Locale, "-")
	if p.Paper == "" || p.Outside && p.Paper == "Letter" && !slices.Contains([]string{"US", "CA", "MX", "PH", "CO", "CL"}, country) {
		return "A4"
	}
	return p.Paper
}

func (a *Engine) printRow(r *Resource, id int) Row {
	row := a.context(*r, a.state.find(r.Route, id), 0)
	row["route"], row["id"], row["number"] = r.Route, float64(id), numberOf(r, id)
	return row
}

// printTitle is the name of a printed record: its number, and the field that
// closes the name.
func (a *Engine) printTitle(r *Resource, id int) string {
	title, name := numberOf(r, id), a.config.Prints[r.Route].Name
	x, f := a.state.find(r.Route, id), r.fieldOrNil(name)
	if name == "" || f == nil || x[f.Key] == nil {
		return title
	}
	if f.Ref == "" {
		return title + " " + plain(x[f.Key])
	}
	if to := a.resource(f.Ref); to != nil {
		if y := a.state.find(f.Ref, num(x[f.Key])); y != nil {
			return title + " " + a.recordTitle(*to, y)
		}
	}
	return title
}

// printPDF is the document of one record as the caller sees it, for an email.
func (a *Engine) printPDF(route string, id int) (name string, raw []byte, e error) {
	return a.printWith(route, id, url.Values{})
}

// printWith does the same with what an address can say, such as the period of
// a statement.
func (a *Engine) printWith(route string, id int, args url.Values) (name string, raw []byte, e error) {
	p, known := a.config.Prints[route]
	r := a.resource(route)
	if !known || r == nil || !a.opens(p.page(route)) || a.state.find(route, id) == nil {
		return "", nil, missing
	}
	if p.Outside {
		a = a.towards(route, id)
	}
	on, e := a.printer(&view{a: a, args: args, cache: map[string][]Row{}}, route, id)
	if e != nil {
		return "", nil, e
	}
	var sheet bytes.Buffer
	if e = on.sheet(&sheet, id); e != nil {
		return "", nil, e
	}
	title := a.printTitle(r, id)
	raw, e = makePDF(title, a.usualPaper(p), sheet.Bytes())
	return fileName(title + ".pdf"), raw, e
}

// printer draws the sheets of one kind of record, in the language of its engine.
type printer struct {
	a         *Engine
	route     string
	component string
	view      *view
	set       *templates
}

func (a *Engine) printer(v *view, route string, id int) (*printer, error) {
	t, e := a.templates(v, Row{"route": route, "id": id}, io.Discard)
	if e != nil {
		return nil, e
	}
	name := a.config.Prints[route].Component
	return &printer{a, route, name, v, t}, t.use(name)
}
func (p *printer) sheet(out io.Writer, id int) error {
	p.view.path = "/print/" + joinRecord(p.route, id)
	return p.set.set.ExecuteTemplate(out, p.component, p.a.printRow(p.a.resource(p.route), id))
}

// printed leaves out the links a role may not follow.
func (a *Engine) printed(html []byte) []byte {
	if a.policy == nil {
		return html
	}
	return a.unlink(html)
}

var printShell = &ownPage{name: "print", text: `<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}}</title><link rel="stylesheet" href="/print.css?paper={{.Paper}}{{if gt .Count 1}}&amp;several=yes{{end}}">{{if .Own}}<link rel="stylesheet" href="/static/print.css">{{end}}<script defer src="/print.js"></script></head><body class="bk-print">
<nav class="bk-printbar"><a href="{{.Back}}">Back</a><strong>{{.Title}}{{if gt .Count 1}} · {{.Count}} documents{{end}}</strong>
<span>{{range .Papers}}<a href="{{.href}}" {{if .on}}aria-current="true"{{end}}>{{.name}}</a>{{end}}</span>{{with .Languages}}<span>{{range .}}<a href="{{.href}}" {{if .on}}aria-current="true"{{end}}>{{.name}}</a>{{end}}</span>{{end}}
{{if .Count}}<a href="{{.PDF}}" download>Download PDF</a>{{end}}<button type="button" data-print>Print</button></nav>
{{if .More}}<p class="bk-printnote">Only the first {{.Count}} are here. Narrow the list to print the other {{.More}}.</p>{{end}}
{{if not .Count}}<p class="bk-printnote">Nothing to print. No record fits these filters.</p>{{end}}
{{.Sheets}}</body></html>`}
