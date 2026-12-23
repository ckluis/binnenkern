package binnenkern

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

//go:embed studio.html
var studioHTML string

//go:embed studio.css
var studioCSS string
var studio = template.Must(template.New("studio").Funcs(template.FuncMap{
	"nodeURL": func(id string) string { return "/studio?node=" + url.QueryEscape(id) },
	"short":   func(id string) string { _, s, _ := strings.Cut(id, ":"); return s },
	"kind":    func(id string) string { k, _, _ := strings.Cut(id, ":"); return k },
}).Parse(studioHTML))

func querySchema() Row {
	str := Row{"type": "string"}
	return schema(Row{"from": str, "concept": str, "group": str, "sum": str, "where": Row{"type": "object"}}, "from")
}
func (a *Engine) studioHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if !editor && a.policy == nil {
		return false
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /ontology":
		reply(w, a.ontology(editor, r.URL.Query().Get("node")))
		return true
	case "POST /query":
		in, e := parse(r)
		if e != nil {
			result(w, nil, e)
			return true
		}
		v, e := a.semanticQuery(in, editor)
		result(w, v, e)
		return true
	}
	if !editor {
		return false
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /studio.css":
		w.Header().Set("Content-Type", "text/css")
		fmt.Fprint(w, studioCSS)
	case "GET /studio":
		g := a.graph(true)
		node := r.URL.Query().Get("node")
		if node == "" {
			reach, most := g.reach(false), 0
			for _, n := range g.Nodes {
				if strings.HasPrefix(n, "field:") {
					if count := len(reach(n)); count > most {
						node, most = n, count
					}
				}
			}
		}
		if !slices.Contains(g.Nodes, node) && len(g.Nodes) > 0 {
			node = g.Nodes[0]
		}
		var field *Field
		for _, res := range a.model {
			if f := res.field(strings.TrimPrefix(node, "field:")); f != nil {
				field = f
			}
		}
		history, err := a.history()
		if err != nil {
			result(w, nil, err)
			return true
		}
		filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		nodes := []string{}
		var incoming, outgoing []Edge
		for _, n := range g.Nodes {
			if strings.Contains(strings.ToLower(n), filter) {
				nodes = append(nodes, n)
			}
		}
		for _, e := range g.Edges {
			if e.Source == node {
				outgoing = append(outgoing, e)
			}
			if e.Target == node {
				incoming = append(incoming, e)
			}
		}
		var definition any
		for _, d := range splitConfig(a.config) {
			kind := map[string]string{"Actions": "action", "Reports": "report", "Metrics": "metric", "Collections": "collection", "Workflows": "workflow", "Views": "concept", "Policies": "policy", "Checks": "check", "Lifecycles": "lifecycle", "Lines": "entity"}[d.Kind]
			key := d.Name
			if d.Owner != "" {
				key = d.Owner + "." + key
			}
			if kind != "" && kind+":"+key == node {
				definition = d.Value
				if d.Kind == "Workflows" {
					definition = a.config.Workflows[d.Name]
				}
				if d.Kind == "Reports" {
					definition = a.config.Reports[d.Name]
				}
			}
		}
		if definition == nil && field != nil {
			definition = field
		}
		formatted, _ := json.MarshalIndent(definition, "", "  ")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var buf bytes.Buffer
		if err := studio.Execute(&buf, Row{"Name": a.config.Name, "Graph": g, "Nodes": nodes, "Search": filter, "Node": node, "History": history, "Field": field, "In": incoming, "Out": outgoing, "Impact": g.impact(node, false), "JSON": string(formatted), "Entities": a.model}); err != nil {
			http.Error(w, "Cannot render Studio", 500)
			return true
		}
		buf.WriteTo(w)
	case "POST /studio":
		if root.version == 0 || r.ParseForm() != nil {
			result(w, nil, forbidden)
			return true
		}
		base, _ := strconv.ParseInt(r.PostForm.Get("base"), 10, 64)
		name := r.PostForm.Get("field")
		var next Snapshot
		var e error
		node := "field:" + name
		msg := "Edit " + name
		switch r.PostForm.Get("operation") {
		case "definition":
			node = r.PostForm.Get("node")
			msg = "Edit " + node
			if e = strictJSON(encode(root.snapshotModel()), &next); e == nil {
				e = next.editDefinition(node, []byte(r.PostForm.Get("body")))
			}
		case "restore":
			node = r.PostForm.Get("node")
			target, _ := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
			next, e = root.versionSnapshot(target)
			msg = fmt.Sprintf("Restore version %d", target)
		case "edit":
			e = strictJSON(encode(root.snapshotModel()), &next)
			found := false
			for _, res := range next.Model {
				if f := res.field(name); f != nil {
					found = true
					f.Label = strings.TrimSpace(r.PostForm.Get("label"))
					f.Description = strings.TrimSpace(r.PostForm.Get("description"))
				}
			}
			if !found {
				e = missing
			}
		default:
			e = missing
		}
		who := a.actor.Login
		if who == "" {
			who = "local admin"
		}
		if e == nil {
			_, e = root.publish(next, base, who, msg)
		}
		if e != nil {
			result(w, nil, e)
			return true
		}
		http.Redirect(w, r, "/studio?node="+url.QueryEscape(node), 303)
	default:
		return false
	}
	return true
}

func (s *Snapshot) editDefinition(node string, data []byte) error {
	kind, key, _ := strings.Cut(node, ":")
	parent, name, _ := strings.Cut(key, ".")
	switch kind {
	case "concept":
		views := s.Config.Views[parent]
		if _, ok := views[name]; !ok {
			return missing
		}
		var rules []Condition
		if err := strictJSON(data, &rules); err != nil {
			return err
		}
		if len(rules) == 0 {
			return fmt.Errorf("a concept requires conditions")
		}
		views[name] = rules
	case "metric":
		metrics := s.Config.Reports[parent].Metrics
		if _, ok := metrics[name]; !ok {
			return missing
		}
		var metric Metric
		if err := strictJSON(data, &metric); err != nil {
			return err
		}
		metrics[name] = metric
	default:
		return missing
	}
	return nil
}
