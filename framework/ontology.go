package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Relationship struct {
	Source   string `json:"source"`
	Field    string `json:"field"`
	Target   string `json:"target"`
	Role     string `json:"role"`
	Inverse  string `json:"inverse"`
	Many     bool   `json:"many"`
	Optional bool   `json:"optional"`
}
type Edge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}
type Graph struct {
	Version       int64          `json:"version"`
	Nodes         []string       `json:"nodes"`
	Relationships []Relationship `json:"relationships"`
	Edges         []Edge         `json:"edges"`
}

var tokenPattern = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9_]*`)

func (a *Engine) graph(editor bool) Graph {
	if editor && a.compiled != nil {
		return *a.compiled
	}
	g := Graph{Version: a.version}
	nodes := map[string]bool{}
	edges := map[Edge]bool{}
	add := func(from, to, why string) {
		if from != "" && to != "" && from != to {
			nodes[from] = true
			nodes[to] = true
			edges[Edge{from, to, why}] = true
		}
	}
	allowed := map[string]bool{}
	fields := map[string]bool{}
	for _, r := range a.catalog(editor) {
		allowed[r.Route] = true
		nodes["entity:"+r.Route] = true
		for _, f := range r.Fields {
			fields[f.Name] = true
			if p := f.Privacy; p != nil {
				add("field:"+f.Name, "purpose:"+p.Purpose, p.Class+" / "+p.Subject)
			}
			add("entity:"+r.Route, "field:"+f.Name, "contains")
			if f.CurrencyField != "" {
				add("field:"+f.CurrencyField, "field:"+f.Name, "denominated in")
			}
			if f.Unit != "" {
				add("unit:"+f.Unit, "field:"+f.Name, "measured in")
			}
		}
	}
	for _, r := range a.catalog(editor) {
		for _, f := range r.Fields {
			if f.Ref == "" || !allowed[f.Ref] {
				continue
			}
			role := strings.TrimSuffix(strings.TrimPrefix(f.Name, r.prefix()+"_"+a.resource(f.Ref).prefix()+"_"), "_fk")
			if role == "fk" || role == "" {
				role = strings.TrimSuffix(f.Ref, "s")
			}
			rel := Relationship{r.Route, f.Name, f.Ref, role, r.Route + " via " + role, !f.Unique, f.Optional}
			g.Relationships = append(g.Relationships, rel)
			add("entity:"+f.Ref, "field:"+f.Name, "referenced by")
		}
	}
	refs := func(to string, x any) {
		for _, word := range tokenPattern.FindAllString(string(encode(x)), -1) {
			if fields[word] {
				add("field:"+word, to, "uses")
			}
		}
	}
	visibleConcept := func(route, key string) bool {
		if !allowed[route] {
			return false
		}
		for _, c := range a.config.Views[route][key] {
			if !fields[c.Field] {
				return false
			}
		}
		return true
	}
	if editor {
		for _, dep := range a.dependencies() {
			add("field:"+dep.source, "field:"+dep.target, dep.kind)
		}
	}
	for route, l := range a.config.Lines {
		if allowed[route] && allowed[l.Parent] {
			add("entity:"+l.Parent, "entity:"+route, "contains lines")
			for _, key := range l.Balance {
				add("field:"+key, "entity:"+l.Parent, "must balance")
			}
		}
	}
	for _, r := range a.catalog(editor) {
		for _, f := range r.Fields {
			if f.Formula != "" {
				refs("field:"+f.Name, f.Formula)
			}
			for _, from := range f.sources() {
				refs("field:"+f.Name, from)
			}
		}
	}
	for field, l := range a.config.Lifecycles {
		if editor && fields[field] {
			node := "lifecycle:" + field
			add("field:"+field, node, "governs")
			if l.Creator != "" {
				add("field:"+l.Creator, node, "identifies creator")
			}
			for _, key := range l.Frozen {
				add("field:"+key, node, "fixed at creation")
			}
			for _, actions := range l.Via {
				for _, key := range actions {
					add("action:"+key, node, "authorizes transition")
				}
			}
			for _, values := range l.Fixed {
				for field := range values {
					add("field:"+field, node, "constrains")
				}
			}
			for _, list := range l.Required {
				for _, key := range list {
					add("field:"+key, node, "requires")
				}
			}
		}
	}
	for route, views := range a.config.Views {
		for k, conditions := range views {
			if !visibleConcept(route, k) {
				continue
			}
			id := "concept:" + route + "." + k
			for parent, less := range views {
				if len(less) > 0 && len(less) < len(conditions) && containsRules(conditions, less) && visibleConcept(route, parent) {
					add("concept:"+route+"."+parent, id, "specializes")
				}
			}
			add("entity:"+route, id, "classifies")
			refs(id, conditions)
		}
	}
	if editor && a.policy == nil {
		for name, r := range a.config.Rollouts {
			add(r.Target, "rollout:"+name, "controlled by")
		}
		for action, d := range a.config.Evaluations {
			node := "evaluation:" + action
			add("action:"+action, node, "evaluates")
			if d.Scope != "" {
				add("concept:"+a.config.Actions[action].Resource+"."+d.Scope, node, "limits automation")
			}
			for name, c := range d.Criteria {
				id := "criterion:" + action + "." + name
				refs(id, c)
				add(id, node, "requires")
			}
		}
	}
	for name, d := range a.config.Quality {
		if a.visibleQuality(d) {
			add("concept:"+d.Resource+"."+d.Scope, "quality:"+name, "flags")
		}
	}
	for route, p := range a.config.Presentation {
		if allowed[route] {
			node := "presentation:" + route
			add("entity:"+route, node, "presents")
			refs(node, p)
			for _, scope := range p.Views {
				if a.publicScope(route, scope) {
					add("concept:"+route+"."+scope, node, "filters")
				}
			}
		}
	}
	for _, l := range a.config.Locks {
		for _, key := range l.Dates {
			if allowed[l.Resource] && fields[key] {
				add("entity:"+l.Resource, "field:"+key, "closes")
			}
		}
	}
	for name, report := range a.config.Reports {
		if !a.permits(name, false, editor) {
			continue
		}
		for key, c := range report.Collections {
			id := "collection:" + name + "." + key
			add("entity:"+c.Resource, id, "reads")
			refs(id, c)
			if c.Scope != "" && visibleConcept(c.Resource, c.Scope) {
				add("concept:"+c.Resource+"."+c.Scope, id, "filters")
			}
			add(id, "report:"+name, "supplies")
		}
		for key, m := range report.Metrics {
			id := "metric:" + name + "." + key
			add("collection:"+name+"."+m.Left, id, "left operand")
			add("collection:"+name+"."+m.Right, id, "right operand")
			add(id, "report:"+name, "supplies")
		}
	}
	for k, d := range a.config.Actions {
		if !a.permits(k, true, editor) {
			continue
		}
		id := "action:" + k
		add("entity:"+d.Resource, id, "operates on")
		refs(id, d)
		if d.Scope != "" && visibleConcept(d.Resource, d.Scope) {
			add("concept:"+d.Resource+"."+d.Scope, id, "requires")
		}
		if d.Creates != nil && allowed[d.Creates.Create] {
			add("entity:"+d.Creates.Create, id, "creates")
		}
		if d.Event != "" {
			add(id, "event:"+d.Event, "emits")
		}
	}
	if editor {
		for name, f := range a.config.Workflows {
			id := "workflow:" + name
			add("entity:"+f.Resource, id, "watches")
			refs(id, f)
			if f.On != "" {
				kind := "event:"
				if _, ok := a.config.Actions[f.On]; ok {
					kind = "action:"
				}
				add(kind+f.On, id, "triggers")
			}
			for _, step := range f.Steps {
				if step.Action != "" {
					add("action:"+step.Action, id, "schedules")
				}
				if step.Approve != "" {
					add("policy:"+step.Approve, id, "approves")
				}
				if step.WaitFor != "" {
					add("action:"+step.WaitFor, id, "awaits")
				}
				if step.When != "" {
					add("concept:"+a.on(step, f)+"."+step.When, id, "condition")
				}
				refs(id, step.Set)
				if step.Of != "" {
					add("entity:"+a.on(step, f), id, "changes")
				}
				if step.Do != "" {
					add("action:"+step.Do, id, "runs")
				}
				if step.Add != nil {
					add("entity:"+step.Add.Into, id, "creates")
					refs(id, step.Add)
				}
				if step.Create != nil {
					add("entity:"+step.Create.Create, id, "creates")
					refs(id, step.Create.Lines)
					refs(id, step.Create.Values)
				}
			}
		}
		for role, p := range a.config.Policies {
			id := "policy:" + role
			refs(id, p)
			for _, n := range p.Reports {
				add("report:"+n, id, "grants")
			}
			for _, n := range p.Actions {
				add("action:"+n, id, "grants")
				if gate, ok := p.Gates[n]; ok && gate.Scope != "" {
					add("concept:"+a.config.Actions[n].Resource+"."+gate.Scope, id, "limits")
				}
			}
		}
		toolRef := func(tool, id string) {
			if strings.HasPrefix(tool, "report_") {
				add("report:"+strings.TrimPrefix(tool, "report_"), id, "explains")
			}
			if strings.HasPrefix(tool, "act_") {
				add("action:"+strings.TrimPrefix(tool, "act_"), id, "explains")
			}
		}
		for _, t := range a.config.Topics {
			id := "help:" + t.Title
			refs(id, t.Fields)
			refs(id, t.ResultFields)
			if t.Scope != "" {
				add("concept:"+t.Resource+"."+t.Scope, id, "answers")
			}
			toolRef(t.Tool, id)
		}
		for name, c := range a.config.Checks {
			toolRef(c.Tool, "check:"+name)
			toolRef(c.Forbid, "check:"+name)
			if c.Topic != "" {
				add("help:"+c.Topic, "check:"+name, "expects")
			}
		}
		for _, pattern := range []string{"pages/*.html", "pages/*/*.html", "workspace/*.html"} {
			pages, _ := filepath.Glob(filepath.Join(a.opt.Dir, pattern))
			for _, page := range pages {
				content, e := os.ReadFile(page)
				if e != nil {
					continue
				}
				rel, _ := filepath.Rel(a.opt.Dir, page)
				node := "page:" + filepath.ToSlash(rel)
				for _, word := range tokenPattern.FindAllString(string(content), -1) {
					if fields[word] {
						add("field:"+word, node, "template reference")
					}
				}
				for _, m := range component.FindAllSubmatch(content, -1) {
					add("component:"+string(m[1]), node, "includes")
				}
			}
		}
		files, _ := filepath.Glob(filepath.Join(a.opt.Dir, "components", "*.html"))
		for _, file := range files {
			data, e := os.ReadFile(file)
			if e != nil {
				continue
			}
			id := "component:" + strings.TrimSuffix(filepath.Base(file), ".html")
			refs(id, string(data))
			for name := range a.config.Reports {
				if strings.Contains(string(data), `report "`+name+`"`) {
					add("report:"+name, id, "renders")
				}
			}
			for _, m := range component.FindAllSubmatch(data, -1) {
				add("component:"+string(m[1]), id, "includes")
			}
		}
	}
	if editor {
		for key := range a.config.Budgets {
			add(key, "budget:"+key, "measured against")
		}
		for key, s := range a.config.Stewards {
			add("domain:"+s.Domain, key, s.Status+" by "+s.Owner)
		}
		for key, d := range a.config.Deliveries {
			add("action:"+d.Action, "delivery:"+key, "queues")
			add("delivery:"+key, "destination:"+d.Destination, "sends")
		}
		for key, p := range a.config.Offers {
			for feature := range p.Features {
				add(feature, "offer:"+key, "included")
			}
		}
	}
	g.Nodes = slices.Sorted(maps.Keys(nodes))
	g.Edges = slices.SortedFunc(maps.Keys(edges), func(x, y Edge) int {
		return strings.Compare(x.Source+"\x00"+x.Target+"\x00"+x.Reason, y.Source+"\x00"+y.Target+"\x00"+y.Reason)
	})
	return g
}
func (g Graph) impact(id string, reverse bool) []string { return g.reach(reverse)(id) }

// reach prepares the edges once, for whoever asks about many nodes.
func (g Graph) reach(reverse bool) func(id string) []string {
	index, names, next := map[string]int{}, []string{}, [][]int{}
	at := func(n string) int {
		i, ok := index[n]
		if !ok {
			i = len(names)
			index[n], names, next = i, append(names, n), append(next, nil)
		}
		return i
	}
	for _, edge := range g.Edges {
		x, y := at(edge.Source), at(edge.Target)
		if reverse {
			x, y = y, x
		}
		next[x] = append(next[x], y)
	}
	return func(id string) []string {
		if !strings.Contains(id, ":") {
			id = "field:" + id
		}
		start, ok := index[id]
		if !ok {
			return []string{}
		}
		seen, queue := make([]bool, len(names)), []int{start}
		seen[start] = true
		for i := 0; i < len(queue); i++ {
			for _, y := range next[queue[i]] {
				if !seen[y] {
					seen[y] = true
					queue = append(queue, y)
				}
			}
		}
		out := make([]string, 0, len(queue)-1)
		for _, y := range queue[1:] {
			out = append(out, names[y])
		}
		return out
	}
}

// Impact uses the same directed graph as the MCP and HTTP adapters.
func (a *Engine) Impact(node string) (Row, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !strings.Contains(node, ":") {
		node = "field:" + node
	}
	if !slices.Contains(a.graph(true).Nodes, node) {
		return nil, fmt.Errorf("unknown node %s", node)
	}
	return a.ontology(true, node), nil
}
func (a *Engine) ontology(editor bool, id string) Row {
	g := a.graph(editor)
	if id != "" {
		return Row{"version": a.version, "node": id, "dependencies": g.impact(id, true), "impact": g.impact(id, false)}
	}
	concepts := Row{}
	for route, views := range a.config.Views {
		for name, rules := range views {
			if slices.Contains(g.Nodes, "concept:"+route+"."+name) {
				concepts[route+"."+name] = rules
			}
		}
	}
	return Row{"graph": g, "concepts": concepts, "entities": a.catalog(editor), "operations": a.describe(editor)}
}

// Only forward, single-target paths are allowed. A root record contributes at
// most once to a measure, including when many roots share a parent.
func (a *Engine) semanticQuery(in Row, editor bool) (Row, error) {
	route := argString(in, "from")
	r := a.resource(route)
	if r == nil {
		return nil, missing
	}
	concept := strings.TrimPrefix(argString(in, "concept"), route+".")
	if concept != "" {
		conditions, ok := a.config.Views[route][concept]
		if !ok {
			return nil, missing
		}
		for _, rule := range conditions {
			f := r.field(rule.Field)
			if f == nil || f.protected() {
				return nil, missing
			}
		}
	}
	for k, v := range in {
		if !slices.Contains([]string{"from", "concept", "sum", "group", "where"}, k) {
			return nil, fmt.Errorf("unknown query parameter")
		}
		if k != "where" {
			if _, ok := v.(string); !ok {
				return nil, fmt.Errorf("expected a string for %s", k)
			}
		}
	}
	where, ok := in["where"].(map[string]any)
	if _, has := in["where"]; has && !ok {
		return nil, fmt.Errorf("where must contain equality filters")
	}
	sum, group := argString(in, "sum"), argString(in, "group")
	paths := map[string][]Field{}
	for _, path := range append(slices.Sorted(maps.Keys(where)), group, sum) {
		if path == "" || len(paths[path]) > 0 {
			continue
		}
		parts := strings.Split(path, ".")
		if len(parts) > 4 {
			return nil, fmt.Errorf("maximum three joins")
		}
		current := r
		for i, part := range parts {
			f := current.field(part)
			if f == nil || f.protected() {
				return nil, missing
			}
			paths[path] = append(paths[path], *f)
			if i < len(parts)-1 {
				current = a.resource(f.Ref)
				if current == nil {
					return nil, missing
				}
			}
		}
	}
	if sum != "" && (len(paths[sum]) != 1 || !slices.Contains([]string{"integer", "number"}, paths[sum][0].Type) || paths[sum][0].Ref != "" || paths[sum][0].Key == "id" || paths[sum][0].Key == "version") {
		return nil, fmt.Errorf("sum must be a numeric measure at the root grain")
	}
	if sum != "" && paths[sum][0].CurrencyField != "" && group != paths[sum][0].CurrencyField {
		return nil, fmt.Errorf("group %s by %s before combining currencies", sum, paths[sum][0].CurrencyField)
	}
	for k, v := range where {
		if len(paths[k]) == 0 || !paths[k][len(paths[k])-1].check(v) {
			return nil, fmt.Errorf("invalid filter")
		}
	}
	partly := slices.ContainsFunc(slices.Collect(maps.Values(paths)), func(list []Field) bool { return slices.ContainsFunc(list, a.partly) })
	if a.db != nil && !partly {
		result, err := a.querySQL(r, concept, paths, in, where, group, sum)
		if err != conflict || a.readTx != nil {
			return result, err
		}
		// Continue on the consistent, projected state held by this request.
	}
	value := func(x Row, path string) any {
		var v any
		for _, f := range paths[path] {
			v = x[f.Key]
			if f.Ref != "" {
				x = a.state.find(f.Ref, num(v))
			}
		}
		return v
	}
	buckets := map[string]Row{}
	amounts := map[string]*big.Int{}
	count := 0
	view := view{a: a}
	for _, x := range a.state.all(route) {
		if concept != "" && len(view.scope([]Row{r.project(x, editor)}, route, concept)) == 0 {
			continue
		}
		match := true
		for k, want := range where {
			if value(x, k) != want {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		val := value(x, group)
		key := string(encode(val))
		b := buckets[key]
		if b == nil {
			b = Row{"group": val, "count": 0, "known": 0, "total": nil}
			buckets[key] = b
		}
		b["count"] = b["count"].(int) + 1
		count++
		if n, ok := value(x, sum).(float64); ok {
			f := paths[sum][0]
			unit := f.Unit
			if f.CurrencyField != "" {
				unit = fmt.Sprint(val)
			}
			if isMoney(unit) {
				if amounts[key] == nil {
					amounts[key] = new(big.Int)
				}
				minor, ok := minorUnits(n, unit)
				if !ok {
					return nil, fmt.Errorf("invalid monetary amount")
				}
				amounts[key].Add(amounts[key], big.NewInt(minor))
				b["unit"] = unit
			} else {
				total, _ := b["total"].(float64)
				b["total"] = total + n
			}
			b["known"] = b["known"].(int) + 1
		}
	}
	rows := []Row{}
	for _, k := range slices.Sorted(maps.Keys(buckets)) {
		if amount := amounts[k]; amount != nil {
			scale := moneyScale(buckets[k]["unit"].(string))
			v := new(big.Rat).SetFrac(amount, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(scale)), nil))
			buckets[k]["total"] = json.Number(v.FloatString(scale))
		}
		rows = append(rows, buckets[k])
	}
	return Row{"revision": a.state.Revision, "version": a.version, "grain": route, "count": count, "groups": rows, "query": in, "conditions": a.config.Views[route][concept]}, nil
}

// Forward joins use the target primary key. Row policies belong in the JOIN
// condition so a hidden parent behaves exactly like a missing reference.
func (a *Engine) querySQL(r *Resource, scope string, paths map[string][]Field, in Row, where object, group, sum string) (Row, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if m := a.main().glimpse; m != nil {
		ctx = m.ctx // Giving up would close the connection that all others need.
	}
	tx, end, err := a.questions(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	var revision int
	if err = tx.QueryRowContext(ctx, "SELECT revision FROM "+a.db.schema+"registry WHERE id=1").Scan(&revision); err != nil {
		return nil, err
	}
	if revision != a.state.Revision {
		return nil, conflict
	}
	var params []any
	bind := func(x any) string { params = append(params, x); return fmt.Sprintf("$%d", len(params)) }
	from := a.db.schema + q(r.Table) + " x"
	conditions := a.conditionsSQL(r.Route, scope, func(s string) string { return "x." + q(s) }, bind)
	if rule := a.ownerSQL(r, "x", bind); rule != "" {
		conditions = append(conditions, rule)
	}
	columns := map[string]string{}
	joins := map[string]string{}
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		alias := "x"
		for i, f := range paths[path] {
			col := alias + "." + q(f.Name)
			if i == len(paths[path])-1 {
				columns[path] = col
				break
			}
			if joins[col] == "" {
				target := a.resource(f.Ref)
				name := fmt.Sprintf("j%d", len(joins))
				joins[col] = name
				from += " LEFT JOIN " + a.db.schema + q(target.Table) + " " + name + " ON " + name + "." + q(target.prefix()+"_id") + "=" + col
				if rule := a.ownerSQL(target, name, bind); rule != "" {
					from += " AND " + rule
				}
			}
			alias = joins[col]
		}
	}
	for _, k := range slices.Sorted(maps.Keys(where)) {
		conditions = append(conditions, columns[k]+" IS NOT DISTINCT FROM "+bind(where[k]))
	}
	key := "NULL::text"
	measure := "NULL::numeric"
	if group != "" {
		key = columns[group]
	}
	if sum != "" {
		measure = columns[sum]
	}
	query := "SELECT to_jsonb(" + key + "),count(*),count(" + measure + "),sum(" + measure + ") FROM " + from + " WHERE " + strings.Join(conditions, " AND ") + " GROUP BY 1"
	rows, err := tx.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	buckets := map[string]Row{}
	count := 0
	for rows.Next() {
		var raw []byte
		var n, k int
		var total *string
		var val any
		if err = rows.Scan(&raw, &n, &k, &total); err != nil {
			return nil, err
		}
		if raw != nil {
			if err = json.Unmarshal(raw, &val); err != nil {
				return nil, err
			}
		}
		count += n
		b := Row{"group": val, "count": n, "known": k, "total": nil}
		if total != nil {
			b["total"] = json.Number(*total)
			if sum != "" {
				unit := paths[sum][0].Unit
				if paths[sum][0].CurrencyField != "" {
					unit = fmt.Sprint(val)
				}
				if isMoney(unit) {
					v, ok := new(big.Rat).SetString(*total)
					if !ok {
						return nil, fmt.Errorf("invalid numeric total")
					}
					b["total"] = json.Number(v.FloatString(moneyScale(unit)))
					b["unit"] = unit
				}
			}
		}
		buckets[string(encode(val))] = b
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	out := []Row{}
	for _, k := range slices.Sorted(maps.Keys(buckets)) {
		out = append(out, buckets[k])
	}
	return Row{"revision": revision, "version": a.version, "grain": r.Route, "count": count, "groups": out, "query": in, "conditions": a.config.Views[r.Route][scope]}, nil
}
