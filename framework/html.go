package binnenkern

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	syntax "text/template/parse"
)

var source = regexp.MustCompile(`<main[^>]* source="([a-zA-Z0-9_]+)"`)
var binding = regexp.MustCompile(`\{\{([a-zA-Z_][a-zA-Z_0-9]*)\}\}`)
var component = regexp.MustCompile(`<([a-z]+-[a-z-]+)(?: (via|select|record)="([a-zA-Z_0-9]+)")?>\s*</([a-z]+-[a-z-]+)>`)
var repeat = regexp.MustCompile(`<([a-z]+)([^<>]*?)[[:space:]]each="row"[[:space:]]+key="([a-zA-Z_0-9]+)"([^<>]*)>`)

var typed = regexp.MustCompile(`<(data|time)>\{\{([a-zA-Z_0-9]+)\}\}</(data|time)>`)

func (a *Engine) expand(src string) string {
	src = strings.ReplaceAll(src, `<html lang="en">`, `<html lang="{{lang .}}" dir="{{direction .}}">`)
	src = typed.ReplaceAllStringFunc(src, func(raw string) string {
		m := typed.FindStringSubmatch(raw)
		if m[1] != m[3] {
			return raw
		}
		key := m[2]
		for _, r := range a.model {
			f := r.field(key)
			if f == nil {
				continue
			}
			if f.Type == "date" && m[1] == "time" {
				return fmt.Sprintf(`<time datetime="{{.%s}}">{{.%s}}</time>`, key, key)
			}
			if m[1] == "data" && f.CurrencyField != "" {
				return fmt.Sprintf(`<data data-type="money" data-unit="{{.%s}}" value="{{.%s}}">{{if ne .%s nil}}{{measure .%s .%s}}{{end}}</data>`, f.CurrencyField, key, key, f.CurrencyField, key)
			}
			if f.Unit != "" && m[1] == "data" && !isMoney(f.Unit) {
				return fmt.Sprintf(`<data data-type="quantity" value="{{.%s}}">{{measure %q .%s}}</data>`, key, f.Unit, key)
			}
			if isMoney(f.Unit) && m[1] == "data" {
				return fmt.Sprintf(`<data data-type="money" value="{{.%s}}">{{measure %q .%s}}</data>`, key, f.Unit, key)
			}
		}
		return raw
	})
	for _, match := range repeat.FindAllStringSubmatch(src, -1) {
		open, tag, key := match[0], match[1], match[3]
		i := strings.Index(src, open)
		end := "</" + tag + ">"
		closeIndex := strings.Index(src[i+len(open):], end)
		if closeIndex < 0 {
			return "{{unclosed_row}}"
		}
		j := i + len(open) + closeIndex + len(end)
		src = src[:i] + "{{range .rows}}<" + tag + match[2] + match[4] + " data-key=\"{{." + key + "}}\">" + src[i+len(open):j] + "{{end}}" + src[j:]
	}
	src = component.ReplaceAllStringFunc(src, func(raw string) string {
		m := component.FindStringSubmatch(raw)
		if m[1] != m[4] {
			return raw
		}
		call := fmt.Sprintf(`{{template %q .}}`, m[1])
		attr := ""
		if m[2] != "" {
			attr = " " + m[2] + "=\"" + m[3] + "\""
		}
		if m[2] == "via" {
			call = "{{with .links." + m[3] + "}}" + call + "{{end}}"
		}
		return "<" + m[1] + attr + ">" + call + "</" + m[1] + ">"
	})
	return binding.ReplaceAllStringFunc(src, func(raw string) string {
		if raw == "{{end}}" || raw == "{{else}}" || raw == "{{continue}}" || raw == "{{break}}" {
			return raw
		}
		return "{{." + raw[2:len(raw)-2] + "}}"
	})
}
func (a *Engine) context(r Resource, x Row, depth int) Row {
	out := r.project(x, true)
	if c := a.config.Rollup; c != nil && c.Child == r.Route {
		out["onHold"] = a.held(r.Route, x)
	}
	// A page may name a field that this role cannot see. It is then empty.
	var hidden []Field
	if a.policy != nil {
		for _, f := range a.root.resource(r.Route).Fields {
			if r.field(f.Name) == nil {
				hidden = append(hidden, f)
				out[f.Name] = nil
			}
		}
	}
	if depth > 3 {
		return out
	}
	out["links"] = &follow{load: func() Row {
		links := Row{}
		for _, f := range hidden {
			links[f.Name] = nil
		}
		for i := range r.Fields {
			f := &r.Fields[i]
			if f.Ref == "" || f.Managed {
				continue
			}
			links[f.Name] = nil
			if target := a.state.find(f.Ref, num(x[f.Key])); target != nil {
				links[f.Name] = a.context(*a.resource(f.Ref), target, depth+1)
			}
		}
		return links
	}}
	return out
}

// templates loads the components a page can use. The fingerprint names the
// exact text that was used.
func (a *Engine) templates(v *view, ctx Row, fingerprint io.Writer) (*template.Template, error) {
	t := template.New("page").Funcs(v.functions(ctx)).Funcs(template.FuncMap{"plain": plain, "show": a.fieldMeasure, "usd": a.usd, "tr": a.tr, "measure": a.display, "lang": func(any) string { return a.execution().Language }, "direction": func(any) string { return a.execution().Direction }}).Option("missingkey=error")
	if _, err := t.Parse(referenceTemplate); err != nil {
		return nil, fmt.Errorf("reference template error")
	}
	files, _ := filepath.Glob(filepath.Join(a.opt.Dir, "components", "*.html"))
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("template unavailable")
		}
		fingerprint.Write(data)
		if _, err = t.New(strings.TrimSuffix(filepath.Base(path), ".html")).Parse(a.expand(string(data))); err != nil {
			return nil, err
		}
	}
	return t, nil
}
func (a *Engine) page(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) > 2 || !ident.MatchString(parts[0]) {
		http.NotFound(w, r)
		return
	}
	file := parts[0] + ".html"
	v := a.newView(r)
	id := 0
	if len(parts) == 2 {
		var e error
		id, e = strconv.Atoi(parts[1])
		if e != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		file = parts[0] + "/[id].html"
	}
	b, e := os.ReadFile(filepath.Join(a.opt.Dir, "pages", file))
	if os.IsNotExist(e) && id == 0 {
		b, e = os.ReadFile(filepath.Join(a.opt.Dir, "pages", parts[0], "index.html"))
	}
	if os.IsNotExist(e) && r.URL.Path == "/guide" {
		if r.URL.Query().Get("review") == "yes" {
			http.Redirect(w, r, "/feedback", 302)
		} else {
			http.Redirect(w, r, "/help?"+r.URL.Query().Encode(), 302)
		}
		return
	}
	if e != nil {
		http.NotFound(w, r)
		return
	}
	src := string(b)
	if period := r.URL.Query().Get("period"); strings.Contains(src, " live>") && period != "" && period != "unknown" && period != "all" && period != "current" && !a.isPeriod(period) {
		invalidView(w, r)
		return
	}
	fingerprint := sha256.New()
	fingerprint.Write(b)
	m := source.FindStringSubmatch(src)
	ctx := Row{"route": "", "id": 0}
	if m != nil {
		res := a.resource(m[1])
		if res == nil && a.policy != nil {
			http.NotFound(w, r)
			return
		}
		if res == nil {
			http.Error(w, "Invalid source", 500)
			return
		}
		if id != 0 {
			x := a.state.find(res.Route, id)
			if x == nil {
				http.NotFound(w, r)
				return
			}
			ctx = a.context(*res, x, 0)
		} else {
			if next, ok := tidyList(v.args); ok {
				http.Redirect(w, r, address(v.path, next), 303)
				return
			}
			rows, e := v.selected(res)
			if e != nil {
				invalidList(w, r)
				return
			}
			ctx["allRows"] = rows
			ctx["rows"], ctx["prev"], ctx["next"] = v.window(rows, 100)
		}
		ctx["route"] = res.Route
		ctx["id"] = float64(id)
	}
	ctx["database"] = a.db != nil && a.policy == nil
	ctx["pagePath"] = "/" + parts[0]
	if id > 0 {
		ctx["pagePath"] = "/" + parts[0] + "/:id"
	}
	t, e := a.templates(v, ctx, fingerprint)
	if e != nil {
		http.Error(w, e.Error(), 500)
		return
	}
	if _, e = t.Parse(a.expand(src)); e != nil {
		http.Error(w, e.Error(), 500)
		return
	}
	followLinks(t)
	if m, ok := w.(*meterWriter); ok {
		m.obs.Template = fmt.Sprintf("%x", fingerprint.Sum(nil)[:8])
		m.mark("templates")
	}
	var html bytes.Buffer
	if e = t.Execute(&html, ctx); e != nil {
		if strings.Contains(e.Error(), "use a period such as") {
			invalidView(w, r)
			return
		}
		http.Error(w, e.Error(), 500)
		return
	}
	if a.policy != nil {
		closed := a.unlink(html.Bytes())
		html.Reset()
		html.Write(closed)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if strings.Contains(src, " live>") {
		viewer := sha256.Sum256(encode([]any{a.config.Name, a.opt.Tenant, a.actor.Login, a.actor.User}))
		fmt.Fprintf(&html, `<link rel="stylesheet" href="/commands.css"><script defer src="/live.js" data-base="/%s" data-home="%s" data-revision="%d" data-model="%d" data-viewer="%x"></script><script defer src="/observe/capture.js"></script>`, a.opt.AppPrefix, template.HTMLEscapeString(a.home()), a.state.Revision, a.version, viewer[:12])
	}
	if m, ok := w.(*meterWriter); ok {
		m.mark("render")
	}
	w.Write(html.Bytes())
}

// followLinks points .links in a parsed template at the Links method, so a
// linked record loads only when the page shows it.
func followLinks(t *template.Template) {
	for _, part := range t.Templates() {
		if part.Tree != nil {
			directLinks(reflect.ValueOf(part.Tree.Root))
		}
	}
}
func directLinks(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() || v.Type() == reflect.TypeFor[*syntax.Tree]() {
			return
		}
		switch n := v.Interface().(type) {
		case *syntax.FieldNode:
			renameLinks(n.Ident)
		case *syntax.ChainNode:
			renameLinks(n.Field)
		case *syntax.VariableNode:
			renameLinks(n.Ident[1:])
		}
		directLinks(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				directLinks(v.Field(i))
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			directLinks(v.Index(i))
		}
	}
}
func renameLinks(names []string) {
	for i := range names {
		if names[i] == "links" {
			names[i] = "Links"
		}
	}
}

func invalidView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	fmt.Fprintf(w, `<!doctype html><title>Check filters</title><main><h1>Check the reporting period</h1><p>Choose a quarter such as 2026-Q4.</p><a href="%s">Reset filters</a></main>`, template.HTMLEscapeString(r.URL.Path))
}

func invalidList(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	fmt.Fprintf(w, `<!doctype html><title>Check filters</title><main><h1>Check the filters</h1><p>One of them does not fit this list, for example text where a number belongs.</p><a href="%s">Show the whole list</a></main>`, template.HTMLEscapeString(r.URL.Path))
}

//go:embed commands.css
var commandsCSS string

//go:embed live.js
var live string

func formatUSD(n float64) string {
	parts := strings.Split(fmt.Sprintf("%.2f", n), ".")
	s, negative := strings.CutPrefix(parts[0], "-")
	negative = negative && (s != "0" || parts[1] != "00")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if parts[1] != "00" {
		s += "." + parts[1]
	}
	if negative {
		return "-$" + s
	}
	return "$" + s
}
