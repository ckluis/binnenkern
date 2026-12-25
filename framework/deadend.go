package binnenkern

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// navigates tells whether somebody opens an address in a browser, instead of a
// script or a program that asks for data.
func navigates(r *http.Request) bool {
	mode := r.Header.Get("Sec-Fetch-Mode")
	return mode == "navigate" || mode == "" && strings.Contains(r.Header.Get("Accept"), "text/html")
}

// deadEnd keeps a refusal in plain text back, so the browser gets a page that
// says what happened and where to go.
type deadEnd struct {
	http.ResponseWriter
	code   int
	text   bytes.Buffer
	solved bool
}

func (w *deadEnd) held() bool { return w.code > 0 && !w.solved }
func (w *deadEnd) WriteHeader(code int) {
	if !w.solved && code >= 400 && strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
		w.code = code
		return
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *deadEnd) Write(b []byte) (int, error) {
	if w.held() {
		return w.text.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

// trouble is what a page about a dead end knows.
type trouble struct {
	code int
	text string
	args string
	// reads tells that nothing was sent, so the address can be opened again.
	reads bool
}
type troubleKey struct{}

// kept is the answer of a page that is not sent yet.
type kept struct {
	head http.Header
	code int
	bytes.Buffer
}

func (w *kept) Header() http.Header  { return w.head }
func (w *kept) WriteHeader(code int) { w.code = code }

// explainEnd answers a dead end with pages/problem.html of the application.
func (a *Engine) explainEnd(w http.ResponseWriter, d *deadEnd, r *http.Request) {
	if !d.held() {
		return
	}
	if !a.hasPage(troublePage + ".html") {
		return
	}
	q := r.Clone(context.WithValue(r.Context(), troubleKey{}, &trouble{d.code, d.words(a), r.URL.RawQuery, r.Method == "GET"}))
	q.URL.RawQuery = ""
	out := &kept{head: http.Header{}, code: 200}
	a.page(out, q, []string{troublePage})
	if out.code != 200 {
		log.Printf("page about a problem: %.500s", out.String())
		return
	}
	d.solved = true
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(d.code)
	w.Write(out.Bytes())
}

// words is the message of a refusal. The details of a fault are for whoever
// builds the application.
func (d *deadEnd) words(a *Engine) string {
	text := strings.TrimSpace(d.text.String())
	if d.code == 404 {
		return ""
	}
	if d.code >= 500 && d.code != 503 && !a.develops() {
		return ""
	}
	return text
}

// finish answers with a page of the framework when the application has none, or
// when nobody is signed in.
func (d *deadEnd) finish(a *Engine, r *http.Request) {
	if !d.held() {
		return
	}
	if d.code >= 500 {
		log.Printf("%s %s: %.500s", r.Method, r.URL.Path, d.text.String())
	}
	kind := troubleKind(d.code)
	title := map[string]string{"missing": "This page does not exist", "closed": "You cannot open this", "refused": "That did not work", "broken": "Something went wrong"}[kind]
	text := d.words(a)
	if text == "" {
		text = map[string]string{"missing": "The address may be wrong, or the record is gone.", "broken": "It is not your fault. Try again in a moment."}[kind]
	}
	d.solved = true
	p := textsOf(d.ResponseWriter)
	a.deadPage(d.ResponseWriter, d.code, p.say(title), p.message(text))
}
func troubleKind(code int) string {
	switch {
	case code == 404 || code == 410:
		return "missing"
	case code == 401 || code == 403:
		return "closed"
	case code >= 500:
		return "broken"
	}
	return "refused"
}

// problem describes a dead end for the page about it. A page that the
// application has and the role has not is closed. Nobody learns whether a
// record exists that they cannot see.
func (v *view) problem() (Row, error) {
	t := v.trouble
	if t == nil {
		return nil, errors.New("problem belongs on pages/problem.html")
	}
	kind := troubleKind(t.code)
	out := Row{"code": t.code, "kind": kind, "text": t.text, "id": 0, "record": "", "back": "", "list": "", "others": []Row(nil), "title": "", "facts": []Row(nil)}
	if t.code == 422 && t.args != "" && t.reads {
		out["back"] = v.path
	}
	parts := strings.Split(strings.Trim(v.path, "/"), "/")
	if kind != "missing" || len(parts) > 2 || !ident.MatchString(parts[0]) || parts[0] == troublePage {
		return out, nil
	}
	id := 0
	if len(parts) == 2 {
		if id, _ = strconv.Atoi(parts[1]); id < 1 {
			return out, nil
		}
	}
	main := v.a.main()
	r := main.resource(parts[0])
	if r != nil {
		out["record"] = r.plural()
	}
	out["id"] = id
	if r != nil && v.a.opens(parts[0]) {
		out["list"] = "/" + parts[0]
	}
	if v.a.opens(parts[0]) || !main.designed(parts[0]) {
		return out, nil
	}
	out["kind"] = "closed"
	mine := v.a.resource(parts[0])
	if id < 1 || mine == nil || v.a.state.find(mine.Route, id) == nil {
		return out, nil
	}
	x := v.a.state.find(mine.Route, id)
	out["title"] = v.a.readTitle(*mine, x)
	x = v.a.context(*mine, x, 0)
	var facts []Row
	for _, c := range v.listFields(mine.Route) {
		f := c["field"].(Field)
		if f.Ref != "" && !f.Any && v.a.resource(f.Ref) == nil || x[f.Name] == 0.0 {
			continue
		}
		if text := v.cell(f, x); x[f.Name] != nil && text != "" {
			facts = append(facts, Row{"label": f.Label, "value": text})
		}
	}
	out["facts"] = facts
	// Another page of theirs can show the same record.
	var others []Row
	for _, page := range v.a.policy.Pages {
		b, e := os.ReadFile(filepath.Join(v.a.opt.Dir, "pages", page, "[id].html"))
		if m := source.FindSubmatch(b); e == nil && m != nil && string(m[1]) == mine.Route {
			others = append(others, Row{"page": page, "href": "/" + page + "/" + strconv.Itoa(id)})
		}
	}
	slices.SortFunc(others, func(x, y Row) int { return strings.Compare(x["href"].(string), y["href"].(string)) })
	out["others"] = others
	return out, nil
}

// troublePage is the page of the application about a dead end.
const troublePage = "problem"

func troubleOf(r *http.Request) *trouble {
	t, _ := r.Context().Value(troubleKey{}).(*trouble)
	return t
}

// deadPage is a page of the framework itself, in the style of the sign-in.
func (a *Engine) deadPage(w http.ResponseWriter, code int, title, text string) {
	if a.door != nil {
		a.doorPage(w, code, "dead", Row{"Title": title, "Text": text})
		return
	}
	p := textsOf(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><html lang="%[4]s"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%[1]s</title><main><h1>%[1]s</h1><p>%[2]s</p><p><a href="/%[3]s/">%[5]s</a></p></main></html>`, template.HTMLEscapeString(title), template.HTMLEscapeString(text), a.opt.AppPrefix, p.code(), template.HTMLEscapeString(p.say("Go to the start page")))
}

// shutPage tells whether an address belongs to a page of the application that
// the role has not got. An application with a page about problems says so there,
// others show the plain workspace of the framework. Help and the other addresses
// of the framework itself stay open to every role.
func (a *Engine) shutPage(path string) bool {
	if len(a.policy.Pages) == 0 || !a.hasPage(troublePage+".html") {
		return false
	}
	name, _, _ := strings.Cut(strings.Trim(path, "/"), "/")
	return ident.MatchString(name) && !reserved(name) && !a.opens(name) && a.main().designed(name)
}

// designed tells whether the application has a page of its own by this name.
func (a *Engine) designed(name string) bool {
	return a.hasPage(name+".html") || a.hasPage(name, "index.html") || a.hasPage(name, "[id].html")
}
