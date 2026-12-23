package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func valuesFor(res *Resource, form url.Values) (Row, error) {
	vals := Row{}
	for name := range form {
		f := res.field(name)
		if f == nil {
			return nil, fmt.Errorf("unknown field %s", name)
		}
		val := strings.TrimSpace(form.Get(name))
		if val == "" && f.Optional {
			vals[name] = nil
			continue
		}
		if f.Type == "integer" || f.Type == "number" || f.Type == "boolean" {
			var v any
			if json.Unmarshal([]byte(val), &v) != nil || !f.check(v) {
				return nil, fmt.Errorf("invalid %s%s", name, f.because(v))
			}
			vals[name] = v
		} else {
			vals[name] = val
		}
	}
	return vals, nil
}

// leaveUsual takes out the choices a new record's form left empty although the
// field needs a value. The usual one then applies, such as the price of the
// product or the terms of the customer.
func leaveUsual(res *Resource, form url.Values) {
	for name := range form {
		if f := res.field(name); f != nil && !f.Optional && (f.From != "" || f.Default != nil) && strings.TrimSpace(form.Get(name)) == "" {
			form.Del(name)
		}
	}
}
func (a *Engine) form(w http.ResponseWriter, r *http.Request, res *Resource, id int) {
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	form := r.PostForm
	stay := form.Get("_stay") == "yes"
	form.Del("_stay")
	then := form.Get("_then")
	form.Del("_then")
	var e error
	var row Row
	if a.policy != nil && form.Has("_action") {
		result(w, nil, forbidden)
		return
	}
	switch form.Get("_action") {
	case "note":
		text := strings.TrimSpace(form.Get("_text"))
		if id < 1 || a.state.find(res.Route, id) == nil || text == "" || len(text) > 16000 {
			http.Error(w, "Invalid note", 422)
			return
		}
		tag := "Note"
		if form.Get("_type") == "Call" {
			tag = "Call"
		}
		s := a.state.clone()
		s.event(*res, id, text, tag)
		s.Events[len(s.Events)-1]["actor"] = a.actor.User
		if e = a.trigger(&s, *res, nil, s.find(res.Route, id), tag); e == nil {
			e = a.commit(s)
		}
	case "bulk":
		ids := form["_rows"]
		form.Del("_action")
		form.Del("_rows")
		if len(ids) == 0 {
			http.Error(w, "Select at least one record", 422)
			return
		}
		var vals Row
		vals, e = valuesFor(res, form)
		if e == nil {
			s := a.state.clone()
			for _, item := range ids {
				key, version, _ := strings.Cut(item, ":")
				n, _ := strconv.Atoi(key)
				v, _ := strconv.Atoi(version)
				if n <= 0 || v <= 0 {
					e = missing
					break
				}
				vals[res.prefix()+"_version"] = float64(v)
				if _, e = a.apply(&s, *res, n, vals, true); e != nil {
					break
				}
			}
			if e == nil {
				e = a.commit(s)
			}
		}
	default:
		if id == 0 {
			leaveUsual(res, form)
		}
		var vals, lines Row
		lines, _, e = a.lineValues(res, form)
		if e == nil {
			vals, e = valuesFor(res, form)
		}
		if e == nil {
			maps.Copy(vals, lines)
			row, e = a.write(*res, id, vals, then)
		}
	}
	if e != nil {
		result(w, nil, e)
		return
	}
	if r.Header.Get("Accept") == "application/json" {
		reply(w, row)
		return
	}
	back := a.formReturn(r)
	if id == 0 && row != nil && !stay {
		back = "/" + res.Route + "/" + fmt.Sprint(row[res.prefix()+"_id"])
	}
	http.Redirect(w, r, back, 303)
}
func (a *Engine) formReturn(r *http.Request) string {
	back := a.home()
	if u, err := url.Parse(r.Referer()); err == nil && u.Host == r.Host && strings.HasPrefix(u.Path, "/") && !strings.HasPrefix(u.Path, "//") {
		back = u.RequestURI()
	}
	return back
}
