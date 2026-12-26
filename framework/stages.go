package binnenkern

import (
	"fmt"
	"slices"
	"strings"
)

// Stages gives every group of people, such as a team, its own steps for the
// same kind of work. Each step has a kind that all groups share, so a page can
// add up the work of several teams and an application can say what counts as
// done without knowing their words.
//
// State links a record to its step, and Stage holds the kind of that step.
// Records without a group have a stage only. The two, and the yes or no in
// Done, always tell the same.
type Stages struct {
	State, Stage string
	// Group links the record to its team, and Of links a step to that team.
	// Without them everybody shares the same steps.
	Group string `json:"Group,omitempty"`
	Of    string `json:"Of,omitempty"`
	// Name, Kind and Order are fields of a step.
	Name, Kind, Order string
	// Done is yes for the kinds in Finished. The first of them is the usual one,
	// and Opens is where work goes that is new or opened again.
	Done     string   `json:"Done,omitempty"`
	Finished []string `json:"Finished"`
	Opens    string
	// Added is the day a record was made. With it reports can tell how long work
	// waits before somebody starts.
	Added string `json:"Added,omitempty"`
	// Started is the day a record first reached one of the kinds in Active.
	Started string   `json:"Started,omitempty"`
	Active  []string `json:"Active,omitempty"`
	// Ended is the day it was finished, and empty again once it is opened.
	Ended string `json:"Ended,omitempty"`
	// Outside sends work of people who are not in the team to a kind of its own,
	// when the team asks for that in the field Flag.
	Outside *Outside `json:"Outside,omitempty"`
	// First are the steps a new team begins with.
	First []FirstStage `json:"First,omitempty"`
}
type Outside struct {
	Flag, Kind string
	// Owner is the field with who does the work. Whoever sends work to another
	// team does not keep it, so their own name goes out of it.
	Owner string `json:"Owner,omitempty"`
}
type FirstStage struct{ Name, Kind string }

func (c Stages) finished(kind any) bool {
	text, _ := kind.(string)
	return slices.Contains(c.Finished, text)
}

func (a *Engine) checkStages() error {
	for route, c := range a.config.Stages {
		r := a.resource(route)
		if r == nil || a.isLine(route) {
			return fmt.Errorf("invalid stages of %s", route)
		}
		wrong := func(name string) error { return fmt.Errorf("invalid field %q for the stages of %s", name, route) }
		state := r.field(c.State)
		if state == nil || state.Ref == "" || !state.Optional || state.Managed || state.Derived || state.protected() {
			return wrong(c.State)
		}
		stage := r.field(c.Stage)
		if stage == nil || len(stage.Enum) == 0 || stage.Managed || stage.Derived || stage.Optional && stage.Default == nil || stage.protected() {
			return wrong(c.Stage)
		}
		states := a.resource(state.Ref)
		if f := states.field(c.Name); f == nil || f.Type != "string" || len(f.Enum) > 0 {
			return wrong(c.Name)
		}
		if f := states.field(c.Order); f == nil || !numeric(f) || f.Formula != "" {
			return wrong(c.Order)
		}
		kind := states.field(c.Kind)
		if kind == nil || len(kind.Enum) == 0 || kind.Optional {
			return wrong(c.Kind)
		}
		known := func(names ...string) error {
			for _, name := range names {
				if !slices.Contains(kind.Enum, name) || !slices.Contains(stage.Enum, name) {
					return fmt.Errorf("%s has no kind %q", route, name)
				}
			}
			return nil
		}
		if e := known(kind.Enum...); e != nil {
			return e
		}
		if len(c.Finished) == 0 {
			return fmt.Errorf("the stages of %s never finish", route)
		}
		if e := known(slices.Concat(c.Finished, c.Active, []string{c.Opens})...); e != nil {
			return e
		}
		if (c.Group == "") != (c.Of == "") {
			return fmt.Errorf("the stages of %s need both Group and Of", route)
		}
		var group *Resource
		if c.Group != "" {
			f, of := r.field(c.Group), states.field(c.Of)
			if f == nil || f.Ref == "" || !f.Optional || f.protected() {
				return wrong(c.Group)
			}
			if of == nil || of.Ref != f.Ref || of.Optional || of.protected() {
				return wrong(c.Of)
			}
			group = a.resource(f.Ref)
		}
		if c.Done != "" {
			if f := r.field(c.Done); f == nil || f.Type != "boolean" || f.Managed || f.Derived || f.protected() {
				return wrong(c.Done)
			}
		}
		if (c.Started == "") != (len(c.Active) == 0) {
			return fmt.Errorf("the stages of %s need both Started and Active", route)
		}
		if c.Added != "" {
			if f := r.field(c.Added); f == nil || f.Type != "date" || !f.Optional || !f.Derived {
				return wrong(c.Added)
			}
		}
		if c.Started != "" {
			if f := r.field(c.Started); f == nil || f.Type != "date" || !f.Optional || !f.Derived {
				return wrong(c.Started)
			}
		}
		if c.Ended != "" {
			if f := r.field(c.Ended); f == nil || f.Type != "date" || !f.Optional || !f.Derived {
				return wrong(c.Ended)
			}
		}
		if o := c.Outside; o != nil {
			if group == nil || a.config.Circles[group.Route].Members == "" {
				return fmt.Errorf("%s cannot tell who is outside a team", route)
			}
			if f := group.field(o.Flag); f == nil || f.Type != "boolean" {
				return wrong(o.Flag)
			}
			if f := r.field(o.Owner); o.Owner != "" && (f == nil || f.Ref != a.config.IdentityResource || !f.Optional || f.protected()) {
				return wrong(o.Owner)
			}
			if e := known(o.Kind); e != nil {
				return e
			}
		}
		for _, first := range c.First {
			if group == nil || strings.TrimSpace(first.Name) == "" {
				return fmt.Errorf("invalid first stages of %s", route)
			}
			if e := known(first.Kind); e != nil {
				return e
			}
		}
	}
	return nil
}

// statesOf lists the steps of a group in their order. Those that cannot be
// chosen any more are left out, unless all is asked for.
func (a *Engine) statesOf(s *State, route string, group any, all bool) []Row {
	c, r := a.config.Stages[route], a.resource(route)
	state := r.field(c.State)
	states := a.resource(state.Ref)
	var rows []Row
	if c.Of == "" {
		rows = slices.Clone(s.all(states.Route))
	} else if group != nil {
		rows = slices.Clone(s.where(states.Route, states.field(c.Of).Key, group))
	}
	if !all && state.Fits != "" {
		rows = slices.DeleteFunc(rows, func(x Row) bool { return !a.eligible(Action{Resource: states.Route, Scope: state.Fits}, x) })
	}
	kind, order := states.field(c.Kind), states.field(c.Order).Key
	slices.SortStableFunc(rows, func(x, y Row) int {
		if n := kind.rank(x[kind.Key]) - kind.rank(y[kind.Key]); n != 0 {
			return n
		}
		p, _ := x[order].(float64)
		q, _ := y[order].(float64)
		switch {
		case p < q:
			return -1
		case p > q:
			return 1
		}
		return num(x["id"]) - num(y["id"])
	})
	return rows
}

// keepsStage makes the step, its kind and the mark for done agree after one of
// them, or the team, changed.
func (a *Engine) keepsStage(s *State, r Resource, before, x, input Row, create bool) error {
	c, ok := a.config.Stages[r.Route]
	if !ok {
		return nil
	}
	state, stage := r.field(c.State), r.field(c.Stage)
	states := a.resource(state.Ref)
	kind := states.field(c.Kind).Key
	was := func(f *Field) any {
		if _, given := input[f.Name]; create && !given {
			return x[f.Key]
		}
		return before[f.Key]
	}
	var group any
	regrouped := false
	if c.Group != "" {
		f := r.field(c.Group)
		group = x[f.Key]
		regrouped = group != before[f.Key]
	}
	done, closed, turned := "", false, false
	if c.Done != "" {
		f := r.field(c.Done)
		done = f.Key
		closed = x[done] == true
		turned = closed != (was(f) == true)
	}
	moved, staged := x[state.Key] != before[state.Key], x[stage.Key] != was(stage)
	if !create && !regrouped && !turned && !moved && !staged {
		return nil
	}
	at := s.find(state.Ref, num(x[state.Key]))
	fits := func(y Row) bool {
		return y != nil && (c.Of == "" || group != nil && y[states.field(c.Of).Key] == group)
	}
	want, _ := x[stage.Key].(string)
	switch {
	case moved && at != nil:
		if !fits(at) {
			return fmt.Errorf("%s: %s belongs to another %s", state.Label, a.recordTitle(*states, at), strings.ToLower(cmpLabel(r.field(c.Group), "group")))
		}
		want = argString(at, kind)
	case turned && !closed && c.finished(want):
		want = c.Opens
	case done != "" && closed && !staged && !c.finished(want):
		want = c.Finished[0]
	case create && !staged && input[c.Stage] == nil && c.Outside != nil && group != nil && !closed && a.outside(s, r, c, group):
		want = c.Outside.Kind
		if f := r.field(c.Outside.Owner); f != nil && num(x[f.Key]) == a.actor.User {
			delete(x, f.Key)
		}
	}
	if want == "" {
		want = c.Opens
	}
	if c.Outside != nil && group != nil && want != c.Outside.Kind && !c.finished(want) && a.onlyInside(r.Route) && a.outside(s, r, c, group) {
		// Whoever sees work only as a member can ask others for it, not let it in.
		switch {
		case create:
			want = c.Outside.Kind
			if f := r.field(c.Outside.Owner); f != nil && num(x[f.Key]) == a.actor.User {
				delete(x, f.Key)
			}
		case (moved || staged) && before[stage.Key] == c.Outside.Kind:
			return refused{forbidden, a.groupTitle(s, r, c, group) + " decides about this first."}
		}
	}
	if !fits(at) || at[kind] != want {
		at = nil
		rows := a.statesOf(s, r.Route, group, false)
		for _, k := range []string{want, c.Opens} {
			if i := slices.IndexFunc(rows, func(y Row) bool { return y[kind] == k }); at == nil && i >= 0 {
				at = rows[i]
			}
			if at == nil && len(rows) > 0 && (staged || turned) && !regrouped && !create {
				return fmt.Errorf("%s has no step for %s", a.groupTitle(s, r, c, group), strings.ToLower(k))
			}
		}
		if at == nil && len(rows) > 0 {
			at = rows[0]
		}
		if at != nil {
			want = argString(at, kind)
		}
	}
	if at != nil {
		x[state.Key] = at["id"]
	} else {
		delete(x, state.Key)
	}
	x[stage.Key] = want
	if done != "" {
		x[done] = c.finished(want)
	}
	if f := r.field(c.Added); f != nil && create && x[f.Key] == nil {
		x[f.Key] = a.day(0)
	}
	if c.Started != "" {
		if f := r.field(c.Started); x[f.Key] == nil && slices.Contains(c.Active, want) {
			x[f.Key] = a.day(0)
		}
	}
	if c.Ended != "" {
		if f := r.field(c.Ended); !c.finished(want) {
			delete(x, f.Key)
		} else if x[f.Key] == nil {
			x[f.Key] = a.day(0)
		}
	}
	return nil
}

func cmpLabel(f *Field, other string) string {
	if f == nil {
		return other
	}
	return f.Label
}

func (a *Engine) groupTitle(s *State, r Resource, c Stages, group any) string {
	if f := r.field(c.Group); f != nil {
		if y := s.find(f.Ref, num(group)); y != nil {
			return a.recordTitle(*a.resource(f.Ref), y)
		}
	}
	return "This list"
}

// onlyInside tells whether the role takes part in such work as a member only:
// it sees no other, or its actions on it are for members.
func (a *Engine) onlyInside(route string) bool {
	p := a.config.Policies[a.actor.Role]
	if slices.Contains(p.Inside, route) {
		return true
	}
	for name, gate := range p.Gates {
		if gate.Inside && a.config.Actions[name].Resource == route {
			return true
		}
	}
	return false
}

// outside tells whether the caller is not in the team, and the team wants to
// look at such work first.
func (a *Engine) outside(s *State, r Resource, c Stages, group any) bool {
	to := r.field(c.Group).Ref
	y := s.find(to, num(group))
	return y != nil && y[a.resource(to).field(c.Outside.Flag).Key] == true && !a.member(s, to, num(group), a.actor.User)
}

// opensStages gives a new team its first steps.
func (a *Engine) opensStages(s *State, r Resource, x Row) error {
	for _, route := range sortedKeys(a.config.Stages) {
		c := a.config.Stages[route]
		f := a.resource(route).field(c.Group)
		if c.Group == "" || f.Ref != r.Route {
			continue
		}
		states := *a.resource(a.resource(route).field(c.State).Ref)
		for i, first := range c.First {
			if _, e := a.applyOperation(s, states, 0, Row{c.Name: first.Name, c.Kind: first.Kind, c.Of: x["id"], c.Order: float64(i + 1)}, false, keptAction); e != nil {
				return e
			}
		}
	}
	return nil
}

// keepsKind refuses a change that would turn the work in a step into something
// else, such as from open to done.
func (a *Engine) keepsKind(s *State, r Resource, before, x Row) error {
	for route, c := range a.config.Stages {
		work := a.resource(route)
		state := work.field(c.State)
		if state.Ref != r.Route {
			continue
		}
		for _, name := range []string{c.Kind, c.Of} {
			if f := r.field(name); f != nil && before[f.Key] != x[f.Key] && len(s.where(route, state.Key, x["id"])) > 0 {
				return fmt.Errorf("%s has work in it. Move that first, or add another one", a.recordTitle(r, before))
			}
		}
	}
	return nil
}

// states lists the steps a page draws for a group, such as the lanes of a board.
func (v *view) states(route string, group any) ([]Row, error) {
	if _, ok := v.a.config.Stages[route]; !ok || v.a.resource(route) == nil {
		return nil, fmt.Errorf("%s has no stages", route)
	}
	c := v.a.config.Stages[route]
	f := v.a.resource(route).field(c.State)
	if f == nil || v.a.resource(f.Ref) == nil {
		return nil, nil
	}
	if group != nil {
		group = float64(idIn(group))
	}
	var out []Row
	for _, x := range v.a.statesOf(&v.a.state, route, group, false) {
		out = append(out, v.a.context(*v.a.resource(f.Ref), x, 0))
	}
	return out, nil
}

// sameStages gives finished work from before the stage that says so.
func (a *Engine) sameStages(s *State) {
	for _, route := range sortedKeys(a.config.Stages) {
		c, r := a.config.Stages[route], a.resource(route)
		if c.Done == "" || s.idle[route] {
			continue
		}
		stage, done := r.field(c.Stage), r.field(c.Done).Key
		for _, kind := range stage.Enum {
			if c.finished(kind) {
				continue
			}
			for _, x := range slices.Clone(s.where(route, stage.Key, kind)) {
				if x[done] == true && (s.only == nil || s.only[route][num(x["id"])]) {
					s.edit(route, num(x["id"]))[stage.Key] = c.Finished[0]
				}
			}
		}
	}
}
