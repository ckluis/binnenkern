package binnenkern

import (
	"errors"
	"fmt"
	"slices"
)

// thenRun runs an action on a record that this same transaction has just saved,
// such as a sale that is written down and paid at once. The caller needs the
// right to save the record and the right to run the action. When the action
// refuses, nothing of the record is saved either.
func (a *Engine) thenRun(s *State, r Resource, id int, then string) error {
	if then == "" {
		return nil
	}
	root := a.main()
	d, ok := a.config.Actions[then]
	if !ok || d.Resource != r.Route {
		return forbidden
	}
	// The caller has not seen the saved record yet, so there is nothing to ask.
	if d.Event != "" || d.Attach.asks() || slices.ContainsFunc(d.Inputs, func(k string) bool { return !slices.Contains(d.Optional, k) }) {
		return fmt.Errorf("%s asks for more. Save first, then run it", d.Label)
	}
	saved := root.state
	root.state = *s
	defer func() { root.state = saved }()
	b := a
	if a.root != nil {
		b = root.as(a.actor)
	}
	editor := b.policy == nil
	if !b.permits(then, true, editor) {
		return forbidden
	}
	x := b.state.find(r.Route, id)
	if x == nil {
		return forbidden
	}
	if reason := b.unavailable(then, x, editor); reason != "" {
		return errors.New(d.Label + ": " + reason)
	}
	_, e := b.act(then, Row{"id": float64(id), "version": x["version"]}, editor, s)
	s.made = nil
	s.receipt = &actionReceipt{then, id}
	return e
}

// takeThen separates the action that follows a save from the values to save.
func takeThen(in Row) (string, error) {
	v, given := in["then"]
	if !given {
		return "", nil
	}
	delete(in, "then")
	then, ok := v.(string)
	if !ok || !ident.MatchString(then) {
		return "", fmt.Errorf("invalid then")
	}
	return then, nil
}

// afterSave lists the actions a caller can have follow a save of a resource.
func (a *Engine) afterSave(route string, editor bool) []string {
	var out []string
	for name, d := range a.config.Actions {
		if d.Resource == route && d.Event == "" && !d.Attach.asks() && a.permits(name, true, editor) && !slices.ContainsFunc(d.Inputs, func(k string) bool { return !slices.Contains(d.Optional, k) }) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// withThen describes that choice to an assistant.
func (a *Engine) withThen(shape Row, route string, editor bool) Row {
	if names := a.afterSave(route, editor); len(names) > 0 {
		shape["properties"].(Row)["then"] = Row{"type": "string", "enum": names, "description": "An action to run on the record in the same step. Nothing is saved when it refuses."}
	}
	return shape
}
