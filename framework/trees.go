package binnenkern

import (
	"fmt"
	"slices"
)

// Tree puts records of one kind below each other, such as the parts of a large
// task. Nothing can end up below itself.
type Tree struct {
	Parent string
	// Upward closes a record when the last one below it is done, and Downward
	// closes what is below a record that is done. Each names a yes or no on the
	// group of the record, so every team can choose. See Stages.
	Upward   string `json:"Upward,omitempty"`
	Downward string `json:"Downward,omitempty"`
	// Same lists fields that a new record takes over from the one above it.
	Same []string `json:"Same,omitempty"`
}

const (
	treeAction  = "@tree"
	deepestTree = 12
)

func (a *Engine) checkTrees() error {
	for route, t := range a.config.Trees {
		r := a.resource(route)
		if r == nil || a.isLine(route) {
			return fmt.Errorf("invalid tree %s", route)
		}
		if f := r.field(t.Parent); f == nil || f.Ref != route || !f.Optional || f.Managed || f.Derived || f.protected() {
			return fmt.Errorf("tree %s needs an optional link to the record above", route)
		}
		c := a.config.Stages[route]
		for _, name := range []string{t.Upward, t.Downward} {
			if name == "" {
				continue
			}
			if c.Group == "" || c.Done == "" {
				return fmt.Errorf("tree %s closes records of a group with stages only", route)
			}
			if f := a.resource(r.field(c.Group).Ref).field(name); f == nil || f.Type != "boolean" {
				return fmt.Errorf("tree %s has no yes or no %q on its group", route, name)
			}
		}
		for _, name := range t.Same {
			if f := r.field(name); f == nil || name == t.Parent || f.Managed || f.Derived || f.Formula != "" || f.Key == "id" || f.Key == "version" {
				return fmt.Errorf("tree %s cannot take over %q", route, name)
			}
		}
	}
	return nil
}

// grows checks the place of a record in its tree, and gives a new one what it
// has in common with the one above.
func (a *Engine) grows(s *State, r Resource, before, x, input Row, create bool) error {
	t, ok := a.config.Trees[r.Route]
	if !ok {
		return nil
	}
	f := r.field(t.Parent)
	above := s.find(r.Route, num(x[f.Key]))
	if above == nil || before[f.Key] == x[f.Key] && !create {
		return nil
	}
	up, seen := above, 1
	for ; up != nil && seen < 1000; up, seen = s.find(r.Route, num(up[f.Key])), seen+1 {
		if num(up["id"]) == num(x["id"]) {
			return fmt.Errorf("%s: %s is below this one already", f.Label, a.recordTitle(r, above))
		}
	}
	// What is below a record that moves comes along.
	if !create {
		seen += s.levels(r.Route, f.Key, num(x["id"]), deepestTree)
	}
	if seen > deepestTree {
		return fmt.Errorf("%s: this goes more than %d levels deep", f.Label, deepestTree)
	}
	if create {
		for _, name := range t.Same {
			g := r.field(name)
			if _, given := input[name]; !given && above[g.Key] != nil {
				x[g.Key] = above[g.Key]
			}
		}
	}
	return nil
}

// levels counts how many levels are below a record, up to a limit.
func (s *State) levels(route, link string, id, most int) (n int) {
	for ids := []int{id}; n <= most; n++ {
		var next []int
		for _, id := range ids {
			for _, y := range s.where(route, link, float64(id)) {
				next = append(next, num(y["id"]))
			}
		}
		if ids = next; len(ids) == 0 {
			break
		}
	}
	return n
}

// branch gives the keys of a record and of everything below it, or only its own
// when its kind has no tree.
func (a *Engine) branch(s *State, route string, key any) []any {
	out := []any{key}
	t, ok := a.config.Trees[route]
	if !ok || key == nil {
		return out
	}
	link := a.resource(route).field(t.Parent).Key
	for i := 0; i < len(out); i++ {
		for _, x := range s.where(route, link, out[i]) {
			if id := float64(num(x["id"])); !slices.Contains(out, any(id)) {
				out = append(out, id)
			}
		}
	}
	return out
}

// above gives the keys over a record in its tree, the nearest first. It stays
// within the given ones, when there are any.
func (a *Engine) above(s *State, route string, key any, within []any) (out []any) {
	t, ok := a.config.Trees[route]
	if !ok || key == nil {
		return nil
	}
	link := a.resource(route).field(t.Parent).Key
	for x := s.find(route, num(key)); x != nil && x[link] != nil && len(out) < deepestTree; x = s.find(route, num(x[link])) {
		if within != nil && !slices.Contains(within, x[link]) {
			break
		}
		out = append(out, x[link])
	}
	return out
}

// closesTree passes on that a record is done, up and down its tree.
func (a *Engine) closesTree(s *State, r Resource, before, x Row) error {
	t, ok := a.config.Trees[r.Route]
	if !ok || t.Upward == "" && t.Downward == "" {
		return nil
	}
	c := a.config.Stages[r.Route]
	done, link, group, stage := r.field(c.Done).Key, r.field(t.Parent).Key, r.field(c.Group), r.field(c.Stage).Key
	if x[done] != true || before[done] == true {
		return nil
	}
	asks := func(of Row, flag string) bool {
		if flag == "" || of == nil || of[group.Key] == nil {
			return false
		}
		y := s.find(group.Ref, num(of[group.Key]))
		return y != nil && y[a.resource(group.Ref).field(flag).Key] == true
	}
	finish := func(id int, kind any) error {
		y := s.find(r.Route, id)
		_, e := a.applyOperation(s, r, id, Row{r.prefix() + "_version": y["version"], c.Stage: kind}, true, treeAction)
		return e
	}
	if asks(x, t.Downward) {
		for _, y := range slices.Clone(s.where(r.Route, link, x["id"])) {
			if y = s.find(r.Route, num(y["id"])); y[done] != true {
				if e := finish(num(y["id"]), x[stage]); e != nil {
					return fmt.Errorf("%s: %w", a.recordTitle(r, y), e)
				}
			}
		}
	}
	above := s.find(r.Route, num(x[link]))
	if above == nil || above[done] == true || !asks(above, t.Upward) {
		return nil
	}
	for _, y := range s.where(r.Route, link, above["id"]) {
		if num(y["id"]) != num(x["id"]) && s.find(r.Route, num(y["id"]))[done] != true {
			return nil
		}
	}
	return finish(num(above["id"]), c.Finished[0])
}

// branches lists what is under a record, level by level in the order given, each
// with how deep it is. A view leaves out the others with all that is below them.
func (v *view) branches(route string, id any, order string, within ...string) ([]Row, error) {
	t, ok := v.a.config.Trees[route]
	r := v.a.resource(route)
	if !ok {
		return nil, fmt.Errorf("%s is no tree", route)
	}
	if r == nil {
		return nil, nil
	}
	link := r.field(t.Parent)
	if link == nil {
		return nil, nil
	}
	for _, name := range within {
		if v.a.config.Views[route][name] == nil {
			return nil, fmt.Errorf("%s has no view %s", route, name)
		}
	}
	var out []Row
	seen := map[int]bool{}
	var walk func(id, deep int)
	walk = func(id, deep int) {
		if deep > deepestTree || seen[id] {
			return
		}
		seen[id] = true
		var rows []Row
		for _, x := range v.a.state.where(route, link.Key, float64(id)) {
			if !slices.ContainsFunc(within, func(name string) bool { return !v.a.eligible(Action{Resource: route, Scope: name}, x) }) {
				rows = append(rows, v.a.context(*r, x, 0))
			}
		}
		for _, x := range orderBy(rows, order) {
			out = append(out, Row{"row": x, "deep": deep, "id": x[r.prefix()+"_id"]})
			walk(num(x[r.prefix()+"_id"]), deep+1)
		}
	}
	walk(idIn(id), 1)
	return out, nil
}

// ancestors lists the records above one, the top first.
func (v *view) ancestors(route string, id any) ([]Row, error) {
	t, ok := v.a.config.Trees[route]
	r := v.a.resource(route)
	if !ok {
		return nil, fmt.Errorf("%s is no tree", route)
	}
	if r == nil || r.field(t.Parent) == nil {
		return nil, nil
	}
	var out []Row
	x := v.a.state.find(route, idIn(id))
	for x != nil && len(out) < deepestTree {
		if x = v.a.state.find(route, num(x[r.field(t.Parent).Key])); x != nil {
			out = append(out, v.a.context(*r, x, 0))
		}
	}
	slices.Reverse(out)
	return out, nil
}
