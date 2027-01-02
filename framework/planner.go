package binnenkern

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type change struct {
	resource      Resource
	before, after Row
}
type ExecutionPlan struct {
	Mode   string   `json:"mode"`
	Reason string   `json:"reason"`
	Fields []string `json:"fields"`
}

type dependency struct{ source, target, kind string }

func (a *Engine) dependencies() []dependency {
	var result []dependency
	field := func(route, key string) string {
		if r := a.resource(route); r != nil {
			for _, f := range r.Fields {
				if f.Key == key {
					return f.Name
				}
			}
		}
		return ""
	}
	if c := a.config.Rollup; c != nil {
		if phase := c.Phase; phase != nil {
			for _, target := range []string{c.Link, c.Text, c.Date} {
				result = append(result, dependency{field(c.Parent, phase.ParentField), field(c.Parent, target), "Related projection"}, dependency{field(c.Child, phase.Marker), field(c.Parent, target), "Related projection"})
			}
		}
		for _, key := range []string{c.Foreign, c.Due, c.Title, c.Done} {
			for _, target := range []string{c.Link, c.Text, c.Date} {
				result = append(result, dependency{field(c.Child, key), field(c.Parent, target), "Related projection"})
			}
		}
	}
	for name, l := range a.config.Lifecycles {
		for _, values := range l.Fixed {
			for key := range values {
				result = append(result, dependency{name, key, "State constraint"})
			}
		}
	}
	for _, tr := range a.config.Transitions {
		if tr.Assign != "" {
			result = append(result, dependency{field(tr.Resource, tr.Require), field(tr.Resource, tr.Assign), "Transition assignment"})
		}
		result = append(result, dependency{field(tr.Resource, tr.Key), field(tr.Resource, tr.Stamp), "Transition effects"})
		for _, key := range tr.Clears {
			result = append(result, dependency{field(tr.Resource, tr.Key), field(tr.Resource, key), "Transition effects"})
		}
	}
	return result
}
func (a *Engine) planEdit(r Resource, in Row) ExecutionPlan {
	p := ExecutionPlan{"row", "Versioned update to independent fields", slices.Sorted(maps.Keys(in))}
	full := func(reason string) ExecutionPlan { p.Mode = "workspace"; p.Reason = reason; return p }
	if a.db == nil {
		return full("File store")
	}
	if a.main().follower() && (a.isShared(r.Route) || r.Route == a.config.Companies.Resource) {
		return full("List of all companies")
	}
	if c := a.config.Companies; c != nil && c.Stakes != nil && c.Stakes.Resource == r.Route {
		return full("Shares of companies")
	}
	if a.hasSaveRules(r.Route) {
		return full("Rules for saving")
	}
	if a.followedByRules(r.Route) {
		return full("Automations that follow the record")
	}
	if a.dealsOn(r.Route) {
		return full("Other companies hear of it")
	}
	if c := a.config.Rollup; c != nil && c.Child == r.Route && c.Phase != nil {
		return full("Parent phase")
	}
	if a.billedOn(r.Route) || a.movesOn(r.Route) {
		return full("What the next bill holds")
	}
	if a.spreadOn(r.Route) {
		return full("Amounts spread over time")
	}
	if a.calculated(r) || a.isShared(r.Route) {
		return full("Calculated amounts")
	}
	if a.weighed(r.Route) {
		return full("Amounts that a limit counts")
	}
	if _, planned := a.config.Plans[r.Route]; planned {
		return full("Dates that depend on each other")
	}
	if a.teamwork(r.Route) {
		return full("Work of a team that belongs together")
	}
	if len(a.clocks(r.Route)) > 0 {
		return full("Clocks that follow the record")
	}
	if _, days := a.config.Ranges[r.Route]; days {
		return full("Days in a row")
	}
	if _, _, asks := a.asksProof(r.Route); asks || a.config.Proofs[r.Route].Label != "" {
		return full("Proofs that people need")
	}
	for route, q := range a.config.Queues {
		if route == r.Route || r.field(q.Free) != nil {
			return full("Places that others wait for")
		}
	}
	if a.hasHours(r.Route) {
		return full("Hours that cannot overlap")
	}
	for _, b := range a.config.Allowances {
		if b.Rights.Resource == r.Route {
			return full("Rights that move on")
		}
	}
	for _, b := range a.config.Rulebooks {
		if b.Rules.Resource == r.Route {
			return full("Rules that documents follow")
		}
	}
	for _, t := range a.config.Traces {
		if t.Moves.Resource == r.Route || t.Items.Resource == r.Route && slices.Contains(p.Fields, t.Items.Kind) {
			return full("Numbers that follow the goods")
		}
	}
	for _, key := range p.Fields {
		f := r.field(key)
		if f == nil || f.Name != key || f.Managed || f.Key == "id" {
			return full("Requires canonical validation")
		}
		if f.Key == "version" {
			continue
		}
		if a.followed(r.Route, key) {
			return full("Copied to linked records")
		}
		if f.Ref != "" || f.Unique || len(f.Within) > 0 || f.Derived || f.historyExcluded() {
			return full("Relationship, uniqueness or protected value")
		}
		if r.looksBy(key) {
			return full("Link found by this value")
		}
		for _, dep := range a.dependencies() {
			if f.Name == dep.source || f.Name == dep.target {
				return full(dep.kind)
			}
		}
		for _, d := range a.config.Workflows {
			if r.Route == d.Resource && f.Name == d.Field {
				return full("Workflow trigger")
			}
		}
		for _, d := range a.creationRules(r.Route) {
			if d.Marker == f.Key || d.ChildParent == f.Key {
				return full("Created record invariant")
			}
		}
	}
	return p
}

// looksBy tells whether a link of the record is found by one of its values.
func (r *Resource) looksBy(name string) bool {
	return slices.ContainsFunc(r.Fields, func(f Field) bool {
		j := f.Infer
		if j == nil || !j.Always {
			return false
		}
		if j.If == name {
			return true
		}
		for _, pairs := range []map[string]string{j.Match, j.Latest, j.Until, j.Upto} {
			for _, own := range pairs {
				what, times, by := scaling(own)
				if name == what || name == times || name == by {
					return true
				}
			}
		}
		return false
	})
}

// Only called inside the decision lock. Adopt the change in memory after
// both the SQL version predicate and the journal transaction have committed.
func (a *Engine) patchOne(r Resource, id int, in Row) (Row, error) {
	return a.rowDecision(r, id, nil, func(s *State, x Row) (Row, error) { return a.apply(s, r, id, in, false) })
}

// Decide from the full model, never the caller's narrower projection.
func (a *Engine) actionPlan(name string, values Row) ExecutionPlan {
	d := a.config.Actions[name]
	signal := d.signal(name)
	full := func(why string) ExecutionPlan { return ExecutionPlan{"workspace", why, nil} }
	if a.db == nil {
		return full("File store")
	}
	if a.main().follower() && (a.isShared(d.Resource) || d.Resource == a.config.Companies.Resource) {
		return full("List of all companies")
	}
	for _, rule := range a.config.Evaluations[name].Criteria {
		if rule.Child != "" {
			return full("Related outcome evidence")
		}
	}
	for _, flow := range a.config.Workflows {
		if flow.Resource != d.Resource {
			continue
		}
		listens := flow.On == signal || slices.ContainsFunc(flow.Steps, func(s Step) bool { return s.WaitFor == signal })
		if listens && slices.ContainsFunc(flow.Steps, func(s Step) bool {
			return s.Create != nil || s.Add != nil || s.Book != nil || len(s.Set) > 0 || s.Do != ""
		}) {
			return full("Workflow writes related records")
		}
	}
	if d.Forgets != nil {
		return full("Erase a person")
	}
	if len(d.Again) > 0 {
		return full("Looks at related records again")
	}
	if d.Creates != nil || d.Attach != nil || a.calculated(*a.resource(d.Resource)) {
		return full("Related documents")
	}
	if d.Event != "" {
		return ExecutionPlan{"row", "Record event and workflow metadata together", []string{a.resource(d.Resource).prefix() + "_version"}}
	}
	return a.planEdit(*a.resource(d.Resource), values)
}

func (a *Engine) rowDecision(r Resource, id int, receipt *actionReceipt, apply func(*State, Row) (Row, error)) (Row, error) {
	root := a
	if a.root != nil {
		if a.policy != nil && receipt == nil {
			return nil, forbidden
		}
		root = a.root
	}
	if receipt != nil && !a.permits(receipt.Name, true, a.policy == nil) {
		return nil, forbidden
	}
	old := root.state.find(r.Route, id)
	if old == nil {
		return nil, missing
	}
	s := root.state.clone()
	s.receipt = receipt
	x, e := apply(&s, s.edit(r.Route, id))
	if e != nil {
		return nil, e
	}
	for _, f := range r.Fields {
		if !f.check(x[f.Key]) || !a.currencyValid(r, f, x) {
			return nil, fmt.Errorf("invalid %s", f.Name)
		}
	}
	clean := root.textValue
	if receipt != nil && !root.opt.StrictText {
		clean = root.scrubber(nil)
	}
	for _, event := range s.Events[len(root.state.Events):] {
		event["text"] = clean(argString(event, "text"))
	}
	s.delta = &change{r, old, x}
	s.Revision++
	if e = root.storeSQL(s); e != nil {
		return nil, e
	}
	s.delta, s.receipt, s.retold, s.recast = nil, nil, nil, nil
	root.adopt(s)
	if a.policy == nil {
		a.state = root.state
	}
	if receipt != nil {
		view := a.resource(r.Route)
		return a.projection(*view, view.project(x, a.policy == nil), a.policy == nil, false), nil
	}
	return r.project(x, true), nil
}
func (a *Engine) persistDelta(w *writes, s State) error {
	d := s.delta
	r := d.resource
	if d.before["version"] == d.after["version"] {
		return nil
	}
	var sets []string
	args := []any{d.before["id"], d.before["version"]}
	for _, f := range r.Fields {
		if d.after[f.Key] == d.before[f.Key] {
			continue
		}
		if f.historyExcluded() || f.Ref != "" || f.Unique || f.Key == "id" {
			return forbidden
		}
		args = append(args, d.after[f.Key])
		sets = append(sets, fmt.Sprintf("%s=$%d", q(f.Name), len(args)))
	}
	ns := a.db.schema
	if err := w.only("UPDATE "+ns+q(r.Table)+" SET "+strings.Join(sets, ",")+" WHERE "+q(r.prefix()+"_id")+"=$1 AND "+q(r.prefix()+"_version")+"=$2", args...); err != nil {
		return err
	}
	return w.add("INSERT INTO "+ns+"record_changes VALUES($1,$2,$3,$4)", s.Revision, r.Route, num(d.after["id"]), encode(historyRow(r, d.after)))
}

type sample struct {
	At                       time.Time
	Surface, Operation, Mode string
	Status                   int
	Micros                   int64
	Version                  int64
}
