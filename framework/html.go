package binnenkern

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	syntax "text/template/parse"
	"time"
	"weak"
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
				return fmt.Sprintf(`<data data-type="money" data-unit="{{.%s}}" value="{{.%s}}">{{if ne .%s nil}}{{show %q .%s .}}{{end}}</data>`, f.CurrencyField, key, key, f.Name, key)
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
	for _, f := range r.Fields {
		if out[f.Name] != nil && a.closed(f) {
			out[f.Name] = a.maskOf(r, f, num(x["id"]))
		}
	}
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

// componentFile is a component as it was last read.
type componentFile struct {
	name string
	at   time.Time
	data []byte
}

// sources keeps the files of the pages and what was parsed from them, because
// every page can use every component.
type sources struct {
	mu    sync.Mutex
	files []componentFile
	pages map[string]bool
	// parsed holds the outcome by the text itself, so a changed file is parsed.
	parsed    map[string]parsedText
	libraries []library
	// found holds the pages that exist, while the files are fixed.
	found map[string]bool
}
type parsedText struct {
	*parsedTrees
	// varies marks a text that depends on the fields a role sees. The expanded
	// text has its own entry.
	varies bool
}

// parsedTrees never change, so every company on a server that uses the same
// text shares them. When the last one lets go, they are gone.
type parsedTrees struct{ trees map[string]*syntax.Tree }

var sharedTrees struct {
	mu    sync.Mutex
	known map[[sha256.Size]byte]weak.Pointer[parsedTrees]
}

func sharedText(key string, parse func() (*parsedTrees, error)) (*parsedTrees, error) {
	sum, c := sha256.Sum256([]byte(key)), &sharedTrees
	c.mu.Lock()
	p := c.known[sum].Value()
	c.mu.Unlock()
	if p != nil {
		return p, nil
	}
	p, e := parse()
	if e != nil {
		return nil, e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if other := c.known[sum].Value(); other != nil {
		return other, nil
	}
	if c.known == nil {
		c.known = map[[sha256.Size]byte]weak.Pointer[parsedTrees]{}
	}
	c.known[sum] = weak.Make(p)
	runtime.AddCleanup(p, func(sum [sha256.Size]byte) {
		c.mu.Lock()
		defer c.mu.Unlock()
		// Somebody could have parsed the same text again meanwhile.
		if c.known[sum].Value() == nil {
			delete(c.known, sum)
		}
	}, sum)
	return p, nil
}

// hasPage reports whether the application has a file for a page.
func (a *Engine) hasPage(name ...string) bool {
	if a.main().drawn(strings.TrimSuffix(name[0], ".html")) {
		return true
	}
	name[0] = pageFolder(name[0])
	path := filepath.Join(append([]string{a.opt.Dir, "pages"}, name...)...)
	fixed := a.main().opt.FixedPages
	c := &a.main().sources
	if fixed {
		c.mu.Lock()
		defer c.mu.Unlock()
		if found, known := c.found[path]; known {
			return found
		}
	}
	_, e := os.Stat(path)
	if fixed {
		if c.found == nil {
			c.found = map[string]bool{}
		}
		c.found[path] = e == nil
	}
	return e == nil
}

// components returns the component files in the order of their names.
func (a *Engine) components() ([]componentFile, error) {
	c := &a.main().sources
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.files != nil && a.main().opt.FixedPages {
		return c.files, nil
	}
	known := map[string]componentFile{}
	for _, f := range c.files {
		known[f.name] = f
	}
	paths, _ := filepath.Glob(filepath.Join(a.opt.Dir, "components", "*.html"))
	files := make([]componentFile, 0, len(paths))
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		info, e := os.Stat(path)
		if e != nil {
			return nil, fmt.Errorf("template unavailable")
		}
		// Two quick edits can carry the same time, so a fresh file is read again.
		f, ok := known[name]
		if !ok || !f.at.Equal(info.ModTime()) || int64(len(f.data)) != info.Size() || time.Since(f.at) < 3*time.Second {
			data, e := os.ReadFile(path)
			if e != nil {
				return nil, fmt.Errorf("template unavailable")
			}
			f = componentFile{name, info.ModTime(), data}
		}
		files = append(files, f)
	}
	// Unchanged files keep their place, so what was made from them stays valid.
	if !slices.EqualFunc(c.files, files, func(x, y componentFile) bool { return x.name == y.name && bytes.Equal(x.data, y.data) }) {
		c.files = files
	}
	return c.files, nil
}

// parsed expands and parses a text, or finds the outcome of an earlier time.
func (a *Engine) parsed(funcs template.FuncMap, name, text string) (parsedText, error) {
	c := &a.main().sources
	known := func(key string) (parsedText, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		p, ok := c.parsed[key]
		return p, ok
	}
	keep := func(key string, p parsedText) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.parsed == nil || len(c.parsed) > 5000 {
			c.parsed = map[string]parsedText{}
		}
		c.parsed[key] = p
	}
	texts := a.words()
	key := name + "\x00" + text
	if texts != nil {
		// Each language has its own outcome, and so has each edition of a file.
		key = fmt.Sprintf("%s\x02%p\x00%s", name, texts, text)
	}
	p, ok := known(key)
	if texts != nil && (!ok || p.varies) {
		text = texts.pointed(translatePage(text, func(s string) string { to, _ := texts.text(s); return to }, numbersAsRead))
	}
	if !ok {
		p.varies = typed.MatchString(text)
	}
	if p.varies {
		if !ok {
			keep(key, p)
		}
		text = a.expand(text)
		key = name + "\x01" + text
		p, ok = known(key)
	} else if !ok {
		text = a.expand(text)
	}
	if !ok {
		trees, e := sharedText(name+"\x01"+text, func() (*parsedTrees, error) {
			one, e := template.New(name).Funcs(funcs).Parse(text)
			if e != nil {
				return nil, e
			}
			followLinks(one)
			whenNeeded(one)
			p := &parsedTrees{trees: map[string]*syntax.Tree{}}
			for _, part := range one.Templates() {
				if part.Tree != nil {
					p.trees[part.Name()] = part.Tree
				}
			}
			return p, nil
		})
		if e != nil {
			return p, e
		}
		p = parsedText{parsedTrees: trees}
		keep(key, p)
	}
	return p, nil
}

// library is every component as one set of model fields expands it.
type library struct {
	model *Resource
	files *componentFile
	texts *phrases
	trees map[string]*syntax.Tree
}

func (a *Engine) library(funcs template.FuncMap, files []componentFile) (map[string]*syntax.Tree, error) {
	var model *Resource
	var first *componentFile
	if len(a.model) > 0 {
		model = &a.model[0]
	}
	if len(files) > 0 {
		first = &files[0]
	}
	c, texts := &a.main().sources, a.words()
	c.mu.Lock()
	for _, l := range c.libraries {
		if l.model == model && l.files == first && l.texts == texts {
			c.mu.Unlock()
			return l.trees, nil
		}
	}
	c.mu.Unlock()
	trees := map[string]*syntax.Tree{}
	builtin := []componentFile{{name: "reference", data: []byte(referenceTemplate)}}
	if len(a.config.Drawn) > 0 {
		builtin = append(builtin, componentFile{name: "drawn", data: []byte(drawnParts)})
	}
	for _, f := range append(builtin, files...) {
		p, e := a.parsed(funcs, f.name, string(f.data))
		if e != nil {
			return nil, e
		}
		maps.Copy(trees, p.trees)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.libraries) >= 60 {
		c.libraries = c.libraries[1:]
	}
	c.libraries = append(c.libraries, library{model, first, texts, trees})
	return trees, nil
}

// templates is what a page is made with: the components it uses, and no others.
type templates struct {
	a     *Engine
	set   *template.Template
	funcs template.FuncMap
	trees map[string]*syntax.Tree
	// parts tells that one of them marks the parts of a page.
	parts bool
}

// use adds a component with every component inside it.
func (t *templates) use(name string) error {
	if t.trees[name] == nil || t.set.Lookup(name) != nil {
		return nil
	}
	return t.add(name, t.trees[name])
}
func (t *templates) add(name string, tree *syntax.Tree) error {
	// Executing a template rewrites its tree.
	if _, e := t.set.AddParseTree(name, tree.Copy()); e != nil {
		return e
	}
	return t.within(tree.Root)
}
func (t *templates) within(n syntax.Node) error {
	list := func(all ...*syntax.ListNode) error {
		for _, l := range all {
			if l == nil {
				continue
			}
			for _, x := range l.Nodes {
				if e := t.within(x); e != nil {
					return e
				}
			}
		}
		return nil
	}
	switch n := n.(type) {
	case *syntax.ListNode:
		return list(n)
	case *syntax.IfNode:
		return list(n.List, n.ElseList)
	case *syntax.RangeNode:
		return list(n.List, n.ElseList)
	case *syntax.WithNode:
		return list(n.List, n.ElseList)
	case *syntax.TemplateNode:
		return t.use(n.Name)
	case *syntax.TextNode:
		t.parts = t.parts || bytes.Contains(n.Text, []byte(" data-parts"))
	}
	return nil
}

// page adds the text of a page. What it defines goes before a component.
func (t *templates) page(text string) (*template.Template, error) {
	p, e := t.a.parsed(t.funcs, "page", text)
	if e != nil {
		return nil, e
	}
	for name, tree := range p.trees {
		if name != "page" && t.trees[name] != nil {
			t.trees = maps.Clone(t.trees)
			t.trees[name] = tree
		}
	}
	for name, tree := range p.trees {
		if t.set.Lookup(name) == nil || name == "page" {
			if e := t.add(name, tree); e != nil {
				return nil, e
			}
		}
	}
	return t.set.Lookup("page"), nil
}

// templates prepares the components. The fingerprint names their exact text.
func (a *Engine) templates(v *view, ctx Row, fingerprint io.Writer) (*templates, error) {
	funcs := v.functions(ctx)
	if a.actor.Support != nil {
		a.forSupport(funcs)
	}
	takeLists(funcs)
	maps.Copy(funcs, template.FuncMap{"plain": plain, "readable": a.readable, "show": a.fieldMeasure, "usd": a.usd, "tr": a.tr, "measure": a.display, "lang": func(any) string { return a.execution().Language }, "direction": func(any) string { return a.execution().Direction }})
	files, e := a.components()
	if e != nil {
		return nil, e
	}
	for _, f := range files {
		fingerprint.Write(f.data)
	}
	if len(a.config.Drawn) > 0 {
		io.WriteString(fingerprint, drawnParts)
	}
	trees, e := a.library(funcs, files)
	if e != nil {
		return nil, e
	}
	absent := "missingkey=error"
	if a.actor.Support != nil {
		// What support does not see is not there, so a page goes on without it.
		absent = "missingkey=zero"
	}
	return &templates{a: a, set: template.New("").Funcs(funcs).Option(absent), funcs: funcs, trees: trees}, nil
}
func (a *Engine) page(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) > 2 || !ident.MatchString(parts[0]) {
		http.NotFound(w, r)
		return
	}
	folder := pageFolder(parts[0])
	file := folder + ".html"
	v := a.newView(r)
	if parts[0] == troublePage && v.trouble == nil {
		http.NotFound(w, r)
		return
	}
	id := 0
	if len(parts) == 2 {
		var e error
		id, e = strconv.Atoi(parts[1])
		if e != nil || id < 1 {
			http.NotFound(w, r)
			return
		}
		file = folder + "/[id].html"
	}
	// Look before reading, so a file saved in the meantime counts as new.
	var saved savedFiles
	if a.develops() {
		saved = a.savedFiles()
	}
	var b []byte
	var e error
	if a.main().drawn(parts[0]) {
		b, e = a.drawnFile(parts[0], id)
	} else {
		b, e = os.ReadFile(filepath.Join(a.opt.Dir, "pages", file))
	}
	if os.IsNotExist(e) && id == 0 {
		b, e = os.ReadFile(filepath.Join(a.opt.Dir, "pages", folder, "index.html"))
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
	if folder == listPages {
		if own := a.main().resource(parts[0]); own == nil || own.Own.Archived != "" || a.resource(parts[0]) == nil {
			http.NotFound(w, r)
			return
		}
		b = bytes.ReplaceAll(b, []byte(":list"), []byte(parts[0]))
	}
	src := string(b)
	if period := r.URL.Query().Get("period"); strings.Contains(src, " live>") && period != "" && period != "unknown" && period != "all" && period != "current" && !a.isPeriod(period) && !(a.ownReportsPage(folder) && a.isPeriod(a.moving(period))) {
		invalidView(w, r)
		return
	}
	if a.ownReportsPage(folder) {
		if next, ok := a.tidyReport(v.args); ok {
			http.Redirect(w, r, address("/"+parts[0], next), 303)
			return
		}
	}
	fingerprint := sha256.New()
	fingerprint.Write(b)
	m := source.FindStringSubmatch(src)
	ctx := Row{"route": "", "id": 0}
	if m == nil && id > 0 {
		// A page without a source finds its record itself, as that of a meeting.
		if c := a.planner(); c != nil && folder == c.meetings.Route && !c.may(a.main().state.find(folder, id)) {
			http.NotFound(w, r)
			return
		}
		ctx["id"] = float64(id)
	}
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
			rows, e := v.chosen(res)
			if e != nil {
				a.refuseList(w, r, e)
				return
			}
			ctx["allRows"] = rows
			ctx["rows"], ctx["prev"], ctx["next"] = v.pages(res, rows, 100)
		}
		ctx["route"] = res.Route
		ctx["id"] = float64(id)
	}
	ctx["database"] = a.db != nil && a.policy == nil
	ctx["pagePath"] = "/" + parts[0]
	if id > 0 {
		ctx["pagePath"] = "/" + parts[0] + "/:id"
	}
	known, e := a.templates(v, ctx, fingerprint)
	if e != nil {
		http.Error(w, e.Error(), 500)
		return
	}
	t, e := known.page(src)
	if e != nil {
		http.Error(w, e.Error(), 500)
		return
	}
	var placed pageOrder
	if known.takesParts() {
		v.arranges = a.actor.User > 0
		if placed = a.placement(pageName("/"+parts[0], id), v.args.Get("arrange")); placed.kept != nil || placed.arranging {
			if e = known.arranging(); e != nil {
				http.Error(w, e.Error(), 500)
				return
			}
		}
	}
	if m, ok := w.(*meterWriter); ok {
		m.obs.Template = fmt.Sprintf("%x", fingerprint.Sum(nil)[:8])
		m.mark("templates")
	}
	v.arranges = v.arranges && !placed.arranging
	var html bytes.Buffer
	if e = t.Execute(&html, ctx); e != nil {
		if strings.Contains(e.Error(), "use a period such as") {
			invalidView(w, r)
			return
		}
		if errors.Is(e, missing) {
			// The address names a record that is gone or that they may not see.
			http.NotFound(w, r)
			return
		}
		http.Error(w, e.Error(), 500)
		return
	}
	if v.arranges && !hasParts(html.Bytes()) {
		html = *bytes.NewBuffer(v.withoutArrange(html.Bytes()))
	}
	if placed.kept != nil || placed.arranging {
		next, e := v.arrangedPage(html.Bytes(), known, placed, ctx)
		if e != nil {
			http.Error(w, e.Error(), 500)
			return
		}
		html = *bytes.NewBuffer(next)
	}
	if a.policy != nil {
		closed := a.unlink(html.Bytes())
		html.Reset()
		html.Write(closed)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if c := a.config.Assistant; c != nil && c.Panel != "" && folder == pageFolder(c.Panel) {
		// The panel stands beside other pages of this application, and in no
		// page of somebody else.
		w.Header().Set("Content-Security-Policy", strings.Replace(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'", "frame-ancestors 'self'", 1))
	}
	// A page marked still has the scripts and does not renew itself, such as one
	// with a call.
	if strings.Contains(src, " live>") || strings.Contains(src, " still>") {
		html = *bytes.NewBuffer(withEarly(html.Bytes()))
		own := ""
		if a.main().opt.Company != "" {
			own = " data-own"
		}
		viewer := sha256.Sum256(encode([]any{a.config.Name, a.opt.Tenant, a.actor.Login, a.actor.User}))
		fmt.Fprintf(&html, `<link rel="stylesheet" href="/commands.css"><script defer src="/live.js" data-base="/%s"%s data-home="%s" data-revision="%d" data-model="%d" data-viewer="%x"></script><script defer src="/observe/capture.js"%s></script>`, a.opt.AppPrefix, own, template.HTMLEscapeString(a.home()), a.state.Revision, a.version, viewer[:12], own)
		if a.develops() {
			fmt.Fprintf(&html, `<script defer src="/develop.js" data-files="%s"></script>`, template.HTMLEscapeString(string(encode(saved))))
		}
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
	if navigates(r) {
		http.Error(w, "Choose a quarter such as 2026-Q4.", 422)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	fmt.Fprintf(w, `<!doctype html><title>Check filters</title><main><h1>Check the reporting period</h1><p>Choose a quarter such as 2026-Q4.</p><a href="%s">Reset filters</a></main>`, template.HTMLEscapeString(r.URL.Path))
}

// untoldView answers an old link to a view that the caller has not got.
func (a *Engine) untoldView(w http.ResponseWriter, r *http.Request) {
	text := a.say("This view uses something that is not shown to you.")
	if navigates(r) {
		http.Error(w, text, 422)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	fmt.Fprintf(w, `<!doctype html><title>%[1]s</title><main><h1>%[1]s</h1><a href="%[2]s">%[3]s</a></main>`, template.HTMLEscapeString(text), template.HTMLEscapeString(r.URL.Path), template.HTMLEscapeString(a.say("Show the whole list")))
}

// refuseList says why the address of a list gives no records.
func (a *Engine) refuseList(w http.ResponseWriter, r *http.Request, e error) {
	if errors.Is(e, errUntold) {
		a.untoldView(w, r)
		return
	}
	invalidList(w, r)
}

func invalidList(w http.ResponseWriter, r *http.Request) {
	if navigates(r) {
		http.Error(w, "One of the filters does not fit this list, for example text where a number belongs.", 422)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(422)
	fmt.Fprintf(w, `<!doctype html><title>Check filters</title><main><h1>Check the filters</h1><p>One of them does not fit this list, for example text where a number belongs.</p><a href="%s">Show the whole list</a></main>`, template.HTMLEscapeString(r.URL.Path))
}

//go:embed mirror.css
var mirrorCSS string

//go:embed commands.css
var commandsCSS string

//go:embed live.js
var live string

// signs are the marks of currencies in American English. Any other currency
// shows its code.
var signs = map[string]string{"USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥", "CNY": "CN¥", "CAD": "CA$", "AUD": "A$", "NZD": "NZ$", "HKD": "HK$", "MXN": "MX$", "BRL": "R$", "INR": "₹", "KRW": "₩", "ILS": "₪", "TWD": "NT$", "VND": "₫", "PHP": "₱"}

// formatMoney writes an amount the way browsers do in American English. The
// parts of an amount are left out when they are zero, unless all has to show.
func formatMoney(code string, n float64, all bool) string {
	whole, parts, _ := strings.Cut(strconv.FormatFloat(n, 'f', moneyScale(code), 64), ".")
	whole, negative := strings.CutPrefix(whole, "-")
	zero := strings.Trim(parts, "0") == ""
	negative = negative && (whole != "0" || !zero)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if parts != "" && (all || !zero) {
		whole += "." + parts
	}
	sign := signs[code]
	if sign == "" {
		sign = code + "\u00a0"
	}
	if negative {
		sign = "-" + sign
	}
	return sign + whole
}
