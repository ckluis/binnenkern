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
	if !ok || d.Resource != r.Route || !d.follows() {
		return forbidden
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
	in := Row{"id": float64(id), "version": x["version"]}
	for _, k := range d.Inputs {
		if d.keeps(k) {
			continue
		}
		if v := b.suggest(d, k, x); v != nil {
			in[k] = v
		} else if !slices.Contains(d.Optional, k) {
			return fmt.Errorf("%s asks for %s. Save first, then run it", d.Label, b.input(d, k).Label)
		}
	}
	_, e := b.act(then, in, editor, s)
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

// follows tells whether an action can come right after a save. The caller has
// not seen the record yet, so each input needs a value the rules can suggest.
func (d Action) follows() bool {
	return d.Event == "" && d.Extension == nil && !d.Attach.asks() && !slices.ContainsFunc(d.Inputs, func(k string) bool {
		_, suggested := d.Suggest[k]
		_, chosen := d.Choices[k]
		return !suggested && !chosen && !slices.Contains(d.Optional, k)
	})
}

// afterSave lists the actions a caller can have follow a save of a resource.
func (a *Engine) afterSave(route string, editor bool) []string {
	var out []string
	for name, d := range a.config.Actions {
		if d.Resource == route && d.follows() && a.permits(name, true, editor) {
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
