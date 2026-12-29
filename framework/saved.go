package binnenkern

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

// SavedViews names the records that keep the views people save: the name, the
// page and the address of a list, who saved it, and whether the team sees it.
// They are ordinary records, so they are stored, moved and backed up with the
// rest. Only this file reads them for a role, which never sees the private
// views of others.
type SavedViews struct {
	Resource, Name, Page, Query, Owner, Shared, Removed string
}

func (a *Engine) checkSavedViews() error {
	c := a.config.SavedViews
	if c == nil {
		return nil
	}
	r := a.resource(c.Resource)
	if r == nil || a.config.IdentityResource == "" {
		return fmt.Errorf("saved views need a resource and people")
	}
	for name, kind := range map[string]string{c.Name: "string", c.Page: "string", c.Query: "string", c.Owner: "integer", c.Shared: "boolean", c.Removed: "boolean"} {
		if f := r.field(name); f == nil || f.Type != kind || f.protected() || name == c.Owner && f.Ref != a.config.IdentityResource {
			return fmt.Errorf("invalid field %q for saved views", name)
		}
	}
	for role, p := range a.config.Policies {
		if p.sees(c.Resource) {
			return fmt.Errorf("role %s sees saved views through its lists only", role)
		}
	}
	return nil
}

// tidyQuery checks the address of a list and puts it in one fixed form.
func (a *Engine) tidyQuery(page, query string) (string, bool) {
	q, e := url.ParseQuery(query)
	if e != nil || len(query) > 2000 || !a.opens(page) {
		return "", false
	}
	q.Del("page")
	text := strings.TrimPrefix(address("", q), "?")
	if r := a.resource(page); r != nil {
		v := &view{a: a, path: "/" + page, args: q}
		if _, e = v.filters(r); e != nil {
			return "", false
		}
	}
	return text, true
}

// seenQuery is a saved address without the columns that the caller does not see.
// An address that names such a field anywhere else is not for this caller.
func (a *Engine) seenQuery(page, query string) (string, bool) {
	q, _ := url.ParseQuery(query)
	changed := false
	for i, list := range q["cols"] {
		names := strings.Split(list, ",")
		seen := slices.DeleteFunc(slices.Clone(names), func(name string) bool { return a.namesHidden(url.Values{"cols": {name}}) })
		if len(seen) != len(names) {
			q["cols"][i], changed = strings.Join(seen, ","), true
		}
	}
	if r := a.resource(page); r != nil && (a.hides(r, q) || !a.tells(r.Route, q.Get("scope"))) || a.namesHidden(q) {
		return "", false
	}
	if !changed {
		return query, true
	}
	if q.Get("cols") == "" {
		q.Del("cols")
	}
	return strings.TrimPrefix(address("", q), "?"), true
}

// savedViews lists what the caller saved and what the team shares, for one
// page or for all of them. A view the caller could not open is left out.
func (v *view) savedViews(page ...string) []Row {
	out := []Row{}
	a, c := v.a, v.a.config.SavedViews
	if c == nil {
		return out
	}
	full := a.writer()
	r := full.resource(c.Resource)
	key := func(name string) string { return r.field(name).Key }
	here, _ := a.tidyQuery(strings.Trim(v.path, "/"), v.args.Encode())
	// What the caller owns and what is shared, in the order it was saved.
	saved := slices.Concat(full.state.where(c.Resource, key(c.Owner), float64(a.actor.User)), full.state.where(c.Resource, key(c.Shared), true))
	inOrder(saved)
	for _, x := range slices.CompactFunc(saved, func(x, y Row) bool { return x["id"] == y["id"] }) {
		at := argString(x, key(c.Page))
		mine := num(x[key(c.Owner)]) == a.actor.User
		if x[key(c.Removed)] == true || !mine && x[key(c.Shared)] != true || len(page) > 0 && page[0] != at {
			continue
		}
		query, ok := a.tidyQuery(at, argString(x, key(c.Query)))
		if ok {
			query, ok = a.seenQuery(at, query)
			if r := a.resource(at); ok && !mine && r != nil {
				q, _ := url.ParseQuery(query)
				ok = !a.typedHidden(r, q)
			}
		}
		if !ok {
			continue
		}
		href := "/" + at
		if query != "" {
			href += "?" + query
		}
		by := ""
		if people := a.resource(a.config.IdentityResource); people != nil {
			if who := a.state.find(people.Route, num(x[key(c.Owner)])); who != nil {
				by = a.recordTitle(*people, who)
			}
		}
		out = append(out, Row{"id": x["id"], "name": argString(x, key(c.Name)), "page": at, "href": href, "shared": x[key(c.Shared)] == true, "mine": mine, "by": by, "active": v.path == "/"+at && query == here})
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(x["name"].(string)), strings.ToLower(y["name"].(string)))
	})
	return out
}

// viewsHTTP saves, shares, renames and removes the views of the caller.
func (a *Engine) viewsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/views")
	c := a.config.SavedViews
	if !ok || rest != "" && rest[0] != '/' || c == nil || !editor && a.policy == nil {
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return true
	}
	x, e := a.saveView(parseID(strings.Trim(rest, "/")), rest != "", r.PostForm)
	if e == nil && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), 303)
		return true
	}
	result(w, x, e)
	return true
}
func (a *Engine) saveView(id int, existing bool, form url.Values) (Row, error) {
	c := a.config.SavedViews
	full := a.writer()
	r := *full.resource(c.Resource)
	key := func(name string) string { return r.field(name).Key }
	in := Row{}
	if form.Has("name") {
		name := strings.TrimSpace(form.Get("name"))
		if name == "" || utf8.RuneCountInString(name) > 60 {
			return nil, fmt.Errorf("give the view a name of up to 60 characters")
		}
		in[c.Name] = name
	}
	if form.Has("shared") {
		in[c.Shared] = slices.Contains(form["shared"], "yes")
	}
	if existing {
		x := full.state.find(c.Resource, id)
		if x == nil || num(x[key(c.Owner)]) != a.actor.User && (a.policy != nil || x[key(c.Shared)] != true) {
			return nil, missing
		}
		if form.Get("remove") == "yes" {
			in[c.Removed] = true
		}
	} else {
		if a.actor.User <= 0 {
			return nil, forbidden
		}
		page := strings.Trim(form.Get("page"), "/")
		query, ok := a.tidyQuery(page, form.Get("query"))
		if !ok || in[c.Name] == nil {
			return nil, fmt.Errorf("this list cannot be saved")
		}
		in[c.Query] = query
		// The same name on the same page replaces the view the caller had.
		for _, x := range full.state.where(c.Resource, key(c.Owner), float64(a.actor.User)) {
			if num(x[key(c.Owner)]) == a.actor.User && x[key(c.Removed)] != true && argString(x, key(c.Page)) == page && strings.EqualFold(argString(x, key(c.Name)), in[c.Name].(string)) {
				id = num(x["id"])
			}
		}
		if id == 0 {
			in[c.Page], in[c.Owner], in[c.Removed] = page, float64(a.actor.User), false
			if in[c.Shared] == nil {
				in[c.Shared] = false
			}
		}
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	s := full.state.clone()
	if id > 0 {
		in[r.prefix()+"_version"] = full.state.find(c.Resource, id)["version"]
	}
	x, e := full.applyDocument(&s, r, id, in, true, "")
	if e != nil {
		return nil, e
	}
	if e = root.commit(s); e != nil {
		return nil, e
	}
	return Row{"id": x["id"], "name": x[key(c.Name)], "shared": x[key(c.Shared)], "removed": x[key(c.Removed)]}, nil
}
