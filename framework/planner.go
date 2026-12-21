package binnenkern

import (
	"context"
	"database/sql"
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
	}
	return result
}
func (a *Engine) planEdit(r Resource, in Row) ExecutionPlan {
	p := ExecutionPlan{"row", "Versioned update to independent fields", slices.Sorted(maps.Keys(in))}
	full := func(reason string) ExecutionPlan { p.Mode = "workspace"; p.Reason = reason; return p }
	if a.db == nil {
		return full("File store")
	}
	if c := a.config.Rollup; c != nil && c.Child == r.Route && c.Phase != nil {
		return full("Parent phase")
	}
	if a.calculated(r) {
		return full("Calculated amounts")
	}
	for _, key := range p.Fields {
		f := r.field(key)
		if f == nil || f.Name != key || f.Managed || f.Key == "id" {
			return full("Requires canonical validation")
		}
		if f.Key == "version" {
			continue
		}
		if f.Ref != "" || f.Unique || f.historyExcluded() {
			return full("Relationship, uniqueness or protected value")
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

// Only called inside the decision lock. Publish the in-memory change after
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
		if listens && slices.ContainsFunc(flow.Steps, func(s Step) bool { return s.Create != nil || len(s.Set) > 0 }) {
			return full("Workflow writes related records")
		}
	}
	if d.Creates != nil || a.calculated(*a.resource(d.Resource)) {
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
	if root.positions == nil {
		root.positions = map[string]map[int]int{}
	}
	index := root.positions[r.Route]
	if index == nil {
		index = map[int]int{}
		for i, x := range root.state.Rows[r.Route] {
			index[num(x["id"])] = i
		}
		root.positions[r.Route] = index
	}
	pos, ok := index[id]
	if !ok {
		return nil, missing
	}
	old := root.state.Rows[r.Route][pos]
	s := root.state
	s.Rows = map[string][]Row{r.Route: {maps.Clone(old)}}
	s.Events = slices.Clip(s.Events)
	s.receipt = receipt
	if receipt != nil {
		// Continuations may update an existing history or schedule future work.
		s.Fired = maps.Clone(s.Fired)
		s.Jobs = slices.Clip(s.Jobs)
		s.Runs = slices.Clone(s.Runs)
		for i := range s.Runs {
			s.Runs[i].History = slices.Clip(s.Runs[i].History)
		}
	}
	x, e := apply(&s, s.Rows[r.Route][0])
	if e != nil {
		return nil, e
	}
	for _, f := range r.Fields {
		if !f.check(x[f.Key]) || !f.currencyValid(r, x) {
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
	root.state.Rows[r.Route][pos] = x
	root.state.Revision = s.Revision
	root.state.Events = s.Events
	root.state.Runs, root.state.Jobs, root.state.Fired = s.Runs, s.Jobs, s.Fired
	if a.policy == nil {
		a.state = root.state
	}
	if receipt != nil {
		view := a.resource(r.Route)
		return a.projection(*view, view.project(x, a.policy == nil), a.policy == nil, false), nil
	}
	return r.project(x, true), nil
}
func (a *Engine) persistDelta(ctx context.Context, tx *sql.Tx, s State) error {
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
	res, err := tx.ExecContext(ctx, "UPDATE "+ns+q(r.Table)+" SET "+strings.Join(sets, ",")+" WHERE "+q(r.prefix()+"_id")+"=$1 AND "+q(r.prefix()+"_version")+"=$2", args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return conflict
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO "+ns+"record_changes VALUES($1,$2,$3,$4)", s.Revision, r.Route, num(d.after["id"]), encode(historyRow(r, d.after)))
	return err
}

type sample struct {
	At                       time.Time
	Surface, Operation, Mode string
	Status                   int
	Micros                   int64
	Version                  int64
}
