package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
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
		if f.Many != "" {
			// Each ticked box sends one number, next to an empty value.
			val = strings.Trim(strings.Join(form[name], ","), ", ")
		}
		if val == "" && (f.Optional || f.Chosen) {
			vals[name] = nil
			continue
		}
		if f.Type == "integer" || f.Type == "number" || f.Type == "boolean" {
			var v any
			if json.Unmarshal([]byte(val), &v) != nil {
				v = val
			}
			if !f.check(v) {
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
	leaves := form.Get("_action") == "remove" && a.isLine(res.Route) && id > 0
	if a.policy != nil && form.Has("_action") && form.Get("_action") != "note" && !leaves {
		result(w, nil, forbidden)
		return
	}
	switch form.Get("_action") {
	case "remove":
		form.Del("_action")
		var vals Row
		if vals, e = valuesFor(res, form); e == nil && !leaves {
			e = forbidden
		} else if e == nil {
			row, e = a.writeLine(*res, id, vals, true)
		}
	case "note":
		e = a.note(*res, id, form.Get("_text"), form.Get("_type"))
	case "bulk":
		ids := form["_rows"]
		form.Del("_action")
		form.Del("_rows")
		if len(ids) == 0 {
			http.Error(w, "Select at least one record", 422)
			return
		}
		var vals Row
		vals, e = valuesFor(a.withEntered(res), form)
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
			vals, e = valuesFor(a.withEntered(res), form)
		}
		if e == nil {
			var was Row
			if id > 0 && then == "" && len(lines) == 0 && asksBack(r) {
				was = maps.Clone(a.state.find(res.Route, id))
			}
			maps.Copy(vals, lines)
			if row, e = a.write(*res, id, vals, then); e == nil && was != nil {
				if way := a.wayBack(res.Route, was); way != nil {
					row = withBack(maps.Clone(row), res.Route, []Row{way})
				}
			}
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

// note keeps what somebody writes about a record, or what was said in a call.
func (a *Engine) note(r Resource, id int, text, kind string) error {
	if !a.notes(r.Route) {
		return forbidden
	}
	if a.policy != nil && !a.reads(r.Route, id) {
		return missing
	}
	text = strings.TrimSpace(text)
	if id < 1 || a.state.find(r.Route, id) == nil || text == "" || len(text) > 16000 {
		return fmt.Errorf("write what happened, in at most 16000 characters")
	}
	if kind != "Call" {
		kind = "Note"
	}
	full := a.writer()
	to, s := full.resource(r.Route), full.state.clone()
	s.event(*to, id, text, kind)
	s.Events[len(s.Events)-1]["actor"] = a.actor.User
	if e := full.trigger(&s, *to, nil, s.find(r.Route, id), kind); e != nil {
		return e
	}
	return a.main().commit(s)
}

// notes tells whether the caller writes and reads the notes on these records.
func (a *Engine) notes(route string) bool {
	return a.resource(route) != nil && (a.policy == nil || slices.Contains(a.policy.Notes, route))
}
