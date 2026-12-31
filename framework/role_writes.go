package binnenkern

import (
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// mayWrite reports whether the caller may create or edit records of a
// resource without a named action. A role needs its own permission for that.
func (a *Engine) mayWrite(route string, update, editor bool) bool {
	if !a.directWrite(route, update) {
		return false
	}
	if a.policy == nil {
		return editor
	}
	if a.resource(route) == nil {
		return false
	}
	if update {
		return slices.Contains(a.policy.Edit, route)
	}
	return slices.Contains(a.policy.Create, route)
}

// roleWritePath recognizes the two direct write forms of a role's request.
// The write itself checks the permission.
func (a *Engine) roleWritePath(r *http.Request) bool {
	if a.policy == nil || len(a.policy.Create)+len(a.policy.Edit)+len(a.policy.Notes) == 0 || r.Method != "POST" && r.Method != "PATCH" {
		return false
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	return len(parts) >= 2 && len(parts) <= 3 && (parts[0] == "api" || parts[0] == "actions") && a.resource(parts[1]) != nil
}

// conceals tells whether a value is hidden from the caller. A role with the
// purpose of a personal field reads it, and so may write it.
func (a *Engine) conceals(f Field) bool {
	return f.protected() && (f.Private || !f.personal() || !slices.Contains(a.actor.Purposes, f.Privacy.Purpose))
}

// enters tells whether the caller fills in a field that it never reads back.
func (a *Engine) enters(route, name string) bool {
	return a.policy != nil && slices.Contains(a.policy.Enters[route], name)
}

// withEntered is a resource with the fields that the caller fills in without ever
// reading them back.
func (a *Engine) withEntered(r *Resource) *Resource {
	if a.policy == nil || len(a.policy.Enters[r.Route]) == 0 {
		return r
	}
	x := *r
	x.Fields = slices.Clone(r.Fields)
	for _, name := range a.policy.Enters[r.Route] {
		if f := a.root.resource(r.Route).field(name); f != nil {
			x.Fields = append(x.Fields, *f)
		}
	}
	return &x
}

// keepEntered leaves out the empty value of a field that the caller cannot
// read back, because its form could not show what is there.
func (a *Engine) keepEntered(r Resource, in Row) Row {
	if a.policy == nil || len(a.policy.Enters) == 0 {
		return in
	}
	clean := func(route string, x Row) Row {
		for _, name := range a.policy.Enters[route] {
			if v, sent := x[name]; sent && (v == nil || v == "") {
				x = maps.Clone(x)
				delete(x, name)
			}
		}
		return x
	}
	in = clean(r.Route, in)
	_, lines, e := a.splitLines(r, in)
	if e != nil {
		return in
	}
	for route, list := range lines {
		if len(a.policy.Enters[route]) == 0 {
			continue
		}
		var out []Row
		for _, x := range list {
			out = append(out, clean(route, x))
		}
		in = maps.Clone(in)
		in[route] = out
	}
	return in
}

// checkRoleInput refuses anything the caller could not have read: a hidden or
// masked field, and a link to a record outside the role's own view. The
// current value of a link may stay.
func (a *Engine) checkRoleInput(r Resource, id int, in Row) error {
	var old Row
	if id > 0 {
		if old = a.state.find(r.Route, id); old == nil {
			return missing
		}
	}
	check := func(r Resource, old, values Row) error {
		for k, v := range values {
			f := r.field(k)
			if f == nil && a.enters(r.Route, k) {
				continue
			}
			if f == nil || a.conceals(*f) || old != nil && slices.Contains(a.keptBack(r.Route, num(old["id"])), k) {
				return fmt.Errorf("unknown or reserved field %s", k)
			}
			if f.Own != nil && !f.Own.changes(a.actor.Role) && (old == nil && v != nil || old != nil && old[f.Key] != v) {
				return fmt.Errorf("%s is for others to fill in", f.Label)
			}
			if f.Any && v != nil {
				if route, id := splitRecord(a.recordLink(v)); (old == nil || old[f.Key] != v) && a.state.find(route, id) == nil {
					return fmt.Errorf("%s: %w", f.Label, missing)
				}
			}
			if f.Many != "" && v != nil {
				list, e := severalIn(v)
				if e != nil {
					return fmt.Errorf("invalid %s: %w", k, e)
				}
				for _, id := range several(list) {
					if a.state.find(f.Many, id) == nil && (old == nil || !slices.Contains(several(old[f.Key]), id)) {
						return fmt.Errorf("%s: %w", f.Label, missing)
					}
				}
			}
			if f.Ref == "" || v == nil || f.None != "" && v == 0.0 || old != nil && old[f.Key] == v {
				continue
			}
			// Leaving the field out gives a new record the same link.
			if (old == nil || old["id"] == nil) && !f.Optional && f.From == "" && f.Default != nil && fmt.Sprint(f.Default) == fmt.Sprint(v) {
				continue
			}
			if n := num(v); v != float64(n) || a.state.find(f.Ref, n) == nil {
				return fmt.Errorf("%s: %w", f.Label, missing)
			}
		}
		return nil
	}
	values, lines, e := a.splitLines(r, in)
	if e != nil {
		return e
	}
	if e = check(r, old, values); e != nil {
		return e
	}
	for route, list := range lines {
		child := *a.resource(route)
		link := child.field(a.config.Lines[route].Link).Key
		for _, item := range list {
			before := Row{link: float64(id)}
			if v := item[child.prefix()+"_id"]; v != nil {
				if x := a.state.find(route, num(v)); x != nil && x[link] == float64(id) {
					before = x
				}
			}
			if e = check(child, before, item); e != nil {
				return e
			}
		}
	}
	return nil
}

// roleWrite saves a record for a role. Rules, totals and workflows run on the
// full workspace, and the caller gets back what the role may read.
func (a *Engine) roleWrite(r Resource, id int, in Row, then string) (Row, error) {
	if !a.mayWrite(r.Route, id > 0, false) {
		return nil, forbidden
	}
	if e := a.checkRoleInput(r, id, in); e != nil {
		return nil, e
	}
	in = a.keepUnseen(r, id, a.keepEntered(r, in))
	full := a.writer()
	s := full.state.clone()
	x, e := full.applyDocument(&s, *full.resource(r.Route), id, in, true, "")
	if e != nil {
		return nil, e
	}
	// A role cannot create a record for someone else or give one away.
	if a.state.scope.show(r.Route, x) == nil {
		return nil, forbidden
	}
	id = num(x["id"])
	if e = a.thenRun(&s, r, id, then); e != nil {
		return nil, e
	}
	if e = a.root.commit(s); e != nil {
		return nil, e
	}
	b := a.root.as(a.actor)
	return b.embed(r, id, b.projection(r, r.project(b.state.find(r.Route, id), false), false, false), false), nil
}

// opens reports whether the caller may visit a page of the application.
func (a *Engine) opens(page string) bool {
	if a.policy != nil && !slices.Contains(a.policy.Pages, page) {
		return false
	}
	if !ident.MatchString(page) {
		return false
	}
	if isOwnList(page) {
		if r := a.main().resource(page); r == nil || r.Own.Archived != "" {
			return false
		}
		page = listPages
	}
	if a.main().drawn(page) {
		return true
	}
	c := &a.main().sources
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pages == nil || !a.main().opt.FixedPages {
		c.pages = map[string]bool{}
	}
	found, known := c.pages[page]
	if !known {
		for _, file := range []string{page + ".html", page + "/index.html"} {
			if _, e := os.Stat(filepath.Join(a.opt.Dir, "pages", file)); e == nil {
				found = true
			}
		}
		c.pages[page] = found
	}
	return found
}

var roleLink = regexp.MustCompile(`<a\b[^>]*?\shref="/([a-zA-Z0-9_]+)(?:[/?#][^"]*)?"[^>]*>`)
var linkTarget = regexp.MustCompile(`\s(?:href="[^"]*"|data-open\b)`)

// unlink turns a link to an application page this role cannot open into plain
// text, so shared components need no condition around every reference.
func (a *Engine) unlink(html []byte) []byte {
	open := map[string]bool{}
	return roleLink.ReplaceAllFunc(html, func(tag []byte) []byte {
		page := string(roleLink.FindSubmatch(tag)[1])
		if reserved(page) {
			return tag
		}
		may, known := open[page]
		if !known {
			may = a.opens(page)
			open[page] = may
		}
		if may {
			return tag
		}
		return linkTarget.ReplaceAll(tag, nil)
	})
}

// may answers a template that wants to leave out what the caller cannot do.
// The server checks every request again.
func (a *Engine) may(verb, name string) (bool, error) {
	switch verb {
	case "open":
		return a.opens(name), nil
	case "create", "edit":
		return a.mayWrite(name, verb == "edit", a.policy == nil), nil
	case "note":
		return a.notes(name), nil
	}
	return false, fmt.Errorf("expected open, create, edit or note, got %s", verb)
}

// home is the page a caller starts on.
func (a *Engine) home() string {
	if a.policy != nil && a.policy.Home != "" {
		return "/" + a.policy.Home
	}
	return a.config.Home
}

// rolePage renders a page of the application for a role that may open it. The
// page sees the projected model and rows of this engine, never the full ones.
func (a *Engine) rolePage(w http.ResponseWriter, r *http.Request) bool {
	if len(a.policy.Pages) == 0 {
		return false
	}
	path := strings.Trim(r.URL.Path, "/")
	if path == "" {
		if !a.opens(strings.Trim(a.home(), "/")) {
			return false
		}
		http.Redirect(w, r, a.home(), 302)
		return true
	}
	parts := strings.Split(path, "/")
	if !a.opens(parts[0]) {
		return false
	}
	a.page(w, r, parts)
	return true
}

func (a *Engine) checkRoleAccess(role string, p Policy, visible func(string) bool) error {
	for _, page := range p.Pages {
		if !ident.MatchString(page) || reserved(page) || a.resource(page) != nil && !visible(page) {
			return fmt.Errorf("role %s cannot open page %s", role, page)
		}
	}
	for _, route := range p.Notes {
		if a.resource(route) == nil || !visible(route) || a.isLine(route) {
			return fmt.Errorf("role %s cannot write notes on %s", role, route)
		}
	}
	for i, list := range [][]string{p.Create, p.Edit} {
		for _, route := range list {
			if a.resource(route) == nil || !visible(route) || !a.directWrite(route, i == 1) {
				return fmt.Errorf("role %s cannot write %s directly", role, route)
			}
		}
	}
	return nil
}
