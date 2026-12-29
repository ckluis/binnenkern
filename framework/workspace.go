package binnenkern

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

//go:embed workspace.html
var workPage string

//go:embed employee.css
var employeeCSS string

func (a *Engine) displayMeasure(r Resource, key string, total float64) string {
	unit := r.field(key).Unit
	if unit != "" {
		return a.display(unit, total)
	}
	return strings.TrimSpace(fmt.Sprintf("%g %s", total, unit))
}

// Resolve a file's source without running its administrator template.
// Only the projected model, projected rows and permitted actions enter this renderer.
func (a *Engine) workspace(w http.ResponseWriter, req *http.Request) bool {
	path := req.URL.Path
	if path == "/employee.js" {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, referencesJS, "\n", `document.addEventListener('keydown',e=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();const field=document.querySelector('aside input[type=search]');field.focus();field.select()}})`)
		return true
	}
	if path == "/employee.css" {
		w.Header().Set("Content-Type", "text/css")
		fmt.Fprint(w, employeeCSS)
		return true
	}
	if path == "/guide" {
		http.Redirect(w, req, "/help?"+req.URL.Query().Encode(), 302)
		return true
	}
	v := a.newView(req)
	route := v.args.Get("resource")
	id := 0
	if path == "/" {
		path = a.config.Home
		if a.policy.Home != "" {
			path = "/" + a.policy.Home
		}
		if a.resource(strings.TrimPrefix(path, "/")) == nil && a.config.ReportPages[strings.TrimPrefix(path, "/")] == "" {
			for route, page := range a.config.ReportPages {
				if page == path && a.resource(route) != nil {
					path = "/" + route
				}
			}
		}
	}
	if path != "/work" && path != "/search" {
		parts := strings.Split(strings.Trim(path, "/"), "/")
		if len(parts) > 2 || !ident.MatchString(parts[0]) || reserved(parts[0]) {
			return false
		}
		route = parts[0]
		if routePath := a.resource(route); routePath == nil {
			b, _ := os.ReadFile(filepath.Join(a.opt.Dir, "pages", route, "index.html"))
			m := source.FindStringSubmatch(string(b))
			if m == nil && req.URL.Path == "/" {
				req.URL.Path = "/work"
				return a.workspace(w, req)
			}
			if m == nil {
				return false
			}
			route = m[1]
		}
		if a.resource(route) == nil {
			if req.URL.Path == "/" {
				req.URL.Path = "/work"
				return a.workspace(w, req)
			}
			return false
		}
		if len(parts) == 2 {
			id = parseID(parts[1])
			if id <= 0 || a.state.find(route, id) == nil {
				http.NotFound(w, req)
				return true
			}
		}
	}
	lists, nav := []Row{}, []Row{}
	for _, r := range a.model {
		if a.isLine(r.Route) {
			continue
		}
		if queue, ok := a.policy.Queue[r.Route]; ok {
			n := 0
			f := r.field(queue.Field)
			for _, x := range a.queued(r, queue) {
				if x[f.Key] == queue.Value && !a.held(r.Route, x) {
					n++
				}
			}
			nav = append(nav, Row{"name": v.a.sayWith("To claim · {1}", strconv.Itoa(n)), "url": v.a.sayWith("/{1}?queue=1", r.Route), "current": route == r.Route && v.args.Get("queue") == "1"})
		}
		nav = append(nav, Row{"name": r.plural(), "url": "/" + r.Route, "current": route == r.Route && v.args.Get("queue") != "1"})
		if v.args.Get("report") != "" || route != "" && route != r.Route {
			continue
		}
		if scope := v.args.Get("scope"); scope != "" {
			for _, c := range a.config.Views[r.Route][scope] {
				if r.field(c.Field) == nil {
					http.NotFound(w, req)
					return true
				}
			}
		}
		var rows any
		if id > 0 {
			rows = []Row{a.context(r, a.state.find(route, id), 0)}
		} else {
			var e error
			if rows, e = v.chosen(&r); e != nil {
				a.refuseList(w, req, e)
				return true
			}
			if v.args.Get("queue") == "1" {
				if queue, ok := a.policy.Queue[r.Route]; ok {
					rows = slices.DeleteFunc(slices.Clone(rowsOf(whereOf(rows, queue.Field, "eq", queue.Value))), func(row Row) bool { return row[queue.Field] != queue.Value || row["onHold"] == true })
				} else {
					rows = []Row(nil)
				}
			}
		}
		count, _ := length(rows)
		shown, prev, next := v.windowed(rows, 40)
		items := []Row{}
		for _, row := range shown {
			key := r.prefix() + "_id"
			x := a.state.find(r.Route, num(row[key]))
			actions := []Row{}
			for _, name := range a.policy.Actions {
				d := a.config.Actions[name]
				if d.Resource != r.Route || a.unavailable(name, x, false) != "" {
					continue
				}
				inputs := []Row{}
				for _, k := range d.Inputs {
					if k == d.Self {
						continue
					}
					f := a.input(d, k)
					if f == nil {
						continue
					}
					input := Row{"field": f, "value": a.suggest(d, k, x)}
					if f.Ref != "" {
						reference := v.reference(r.Route, *f, nil, true)
						if list, limited := a.chosen(d, k, x); limited {
							reference = v.offered(*f, list, input["value"])
						}
						input["reference"] = reference
					}
					inputs = append(inputs, input)
				}
				actions = append(actions, Row{"name": a.caption(d, name), "description": d.Description, "path": "/api/actions/" + name, "inputs": inputs, "lines": a.choices(d, x, nil), "event": d.Event, "self": d.Self})
			}
			title := a.recordTitle(r, x)
			var sheets []Row
			if id > 0 {
				sheets = a.sheets(r, id)
			}
			items = append(items, Row{"sheets": sheets, "name": title, "noun": r.noun(), "highlights": a.highlights(r, x), "resource": r.Route, "user": a.actor.User, "record": row, "id": x["id"], "version": x["version"], "path": fmt.Sprintf("/%s/%d", r.Route, num(x["id"])), "actions": actions})
		}
		list := Row{"route": r.plural(), "items": items, "count": count, "prev": prev, "next": next}
		list["url"] = "/" + r.Route
		if id > 0 {
			list["talk"], list["mentions"] = a.discussion(r.Route, id, 0), a.mentionedIn(r.Route, id)
		}
		if id == 0 && route != "" {
			p := a.config.Presentation[r.Route]
			views := []Row{}
			for _, scope := range append([]string{""}, p.Views...) {
				if scope != "" && !a.publicScope(r.Route, scope) {
					continue
				}
				name := a.word(scope)
				if scope == "" {
					name = "All"
				}
				views = append(views, Row{"name": name, "url": v.url("scope", scope, "queue", ""), "current": scope == v.args.Get("scope") && v.args.Get("queue") == ""})
			}
			list["views"] = views
			// Amounts of several currencies add up by their value in the books.
			worth := r.homeOf(p.Value)
			if f := r.field(worth); f == nil || f.CurrencyField != "" {
				worth = ""
			}
			if worth != "" {
				if total, e := v.totalOf(rows, worth); e == nil {
					list["total"] = a.displayMeasure(r, worth, total)
				} else {
					list["total"] = a.displayMeasure(r, worth, v.total(rowsOf(rows), worth))
				}
			}
			columns := []Row{}
			for _, key := range []string{p.Title, p.State, p.Value, p.Due} {
				if key == "" {
					continue
				}
				f := r.field(key)
				if f == nil {
					continue
				}
				sort := key
				dir := ""
				if v.args.Get("sort") == key {
					sort = "-" + key
					dir = " ↑"
				} else if v.args.Get("sort") == "-"+key {
					dir = " ↓"
				}
				columns = append(columns, Row{"label": f.Label + dir, "url": v.url("sort", sort)})
			}
			list["columns"] = columns
			for _, f := range r.Fields {
				if len(f.Enum) == 0 || p.State != "" && f.Name != p.State || p.State == "" && len(f.Probabilities) == 0 && a.config.Lifecycles[f.Name].Resource != r.Route {
					continue
				}
				list["isBoard"] = v.args.Get("mode") == "board"
				list["table"] = v.url("mode", "")
				list["board"] = v.url("mode", "board")
				if v.args.Get("mode") == "board" {
					lanes := []Row{}
					values := slices.Clone(f.Enum)
					if f.Optional {
						values = append(values, "")
					}
					for _, value := range values {
						var group []Row
						for _, it := range items {
							if argString(it["record"].(Row), f.Name) == value {
								group = append(group, it)
							}
						}
						name := a.word(value)
						if value == "" {
							name = "Unassigned"
						}
						lane := Row{"title": name, "items": group}
						if len(group) == 0 {
							list["hasEmpty"] = true
						}
						if len(group) > 0 && worth != "" {
							records := make([]Row, 0, len(group))
							for _, it := range group {
								records = append(records, it["record"].(Row))
							}
							lane["total"] = a.displayMeasure(r, worth, v.total(records, worth))
						}
						lanes = append(lanes, lane)
					}
					list["lanes"] = lanes
				}
				break
			}
		}
		lists = append(lists, list)
	}
	reports := []Row{}
	showingReport := false
	for _, op := range a.describe(false) {
		if op["kind"] == "report" {
			if req.URL.Query().Get("report") == op["name"] {
				report, err := a.runReport(op["name"].(string), v.args.Get("period"), false)
				if err != nil {
					invalidView(w, req)
					return true
				}
				op["result"] = report
				showingReport = true
			}
			reports = append(reports, op)
		}
	}
	if v.args.Get("report") != "" && !showingReport {
		http.NotFound(w, req)
		return true
	}
	t, err := template.New("work").Funcs(template.FuncMap{"label": a.labelOf, "plain": plain, "show": a.fieldMeasure, "usd": a.usd, "tr": a.tr, "measure": a.display, "lang": func(any) string { return a.execution().Language }, "direction": func(any) string { return a.execution().Direction }}).Parse(a.source(referenceTemplate + strings.ReplaceAll(workPage, `<html lang="en">`, `<html lang="{{lang .}}" dir="{{direction .}}">`)))
	if err == nil {
		if data, e := os.ReadFile(filepath.Join(a.opt.Dir, "workspace", "record.html")); e == nil {
			_, err = t.New("summary").Parse(a.expand(a.source(string(data))))
			followLinks(t)
		}
	}
	// The first page of a role starts with what waits for the person.
	var waiting Row
	if req.URL.Path == "/work" && req.URL.RawQuery == "" && a.config.Inbox != nil {
		waiting = a.inbox()
		items := waiting["items"].([]Row)
		waiting["items"] = items[:min(len(items), 8)]
	}
	var buf bytes.Buffer
	if err == nil {
		err = t.Execute(&buf, Row{"Mine": v.signin()["mine"], "People": v.signin()["people"], "Inbox": waiting, "Name": a.config.Name, "Quality": a.quality(v), "Login": a.actor.Login, "Role": a.actor.Role, "User": a.actor.User, "Reports": reports, "Lists": lists, "Nav": nav, "Search": v.args.Get("q")})
	}
	if err != nil {
		http.Error(w, "Workspace template error", 500)
		return true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(buf.Bytes())
	return true
}
