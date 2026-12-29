package binnenkern

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// unanswered stands in for a text the caller has not typed yet. It only
// passes inside a trial, which is never saved.
const unanswered = "…"

func isPreview(path string) bool {
	return strings.HasPrefix(path, "/api/actions/") && strings.HasSuffix(path, "/preview")
}

// assume fills in inputs that are still empty, so a half finished form already
// shows its amounts.
func (a *Engine) assume(d Action, in Row) (Row, error) {
	in = maps.Clone(in)
	for _, k := range d.Inputs {
		if v, given := in[k]; given && v != nil && v != "" {
			continue
		}
		if slices.Contains(d.Optional, k) {
			delete(in, k)
			continue
		}
		switch f := a.input(d, k); {
		case f.Type == "date":
			in[k] = a.day(0)
		case f.Type == "string" && len(f.Enum) == 0:
			in[k] = unanswered
		default:
			return nil, fmt.Errorf("enter %s", f.Label)
		}
	}
	return in, nil
}

// previewAction runs an action with its workflow on a copy of the workspace.
// It returns the record and the documents the action would make, as far as the
// caller may read them. Nothing is saved, and no number is used up.
func (a *Engine) previewAction(name string, in Row, editor bool) (Row, error) {
	root := a
	if a.root != nil {
		root = a.root
	}
	s := root.state.clone()
	s.trial = true
	runs := len(s.Runs)
	_, e := a.act(name, in, editor, &s)
	if e == nil {
		e = root.settle(&s, false, false)
	}
	if e == nil {
		e = root.checkDocuments(s)
	}
	if e == nil && !slices.ContainsFunc(slices.Collect(maps.Values(in)), func(v any) bool { return v == unanswered }) {
		// What saving would refuse is better said while the form is still open.
		e = root.validate(s)
	}
	if errors.Is(e, forbidden) || errors.Is(e, missing) || errors.Is(e, conflict) {
		return nil, e
	}
	d := a.config.Actions[name]
	suggested := a.amounts(d, in)
	if e != nil {
		return Row{"problem": e.Error(), "suggested": suggested}, nil
	}
	made := maps.Clone(s.made)
	if made == nil {
		made = map[string]int{}
	}
	for _, run := range s.Runs[runs:] {
		maps.Copy(made, run.Made)
	}
	documents := Row{}
	for route, id := range made {
		r := a.resource(route)
		if r == nil || a.policy != nil && (!slices.Contains(a.policy.Shared, route) || a.state.find(route, id) == nil && slices.Contains(a.policy.apart, route)) {
			continue
		}
		documents[route] = a.written(*r, s.find(route, id))
	}
	r := a.resource(d.Resource)
	return Row{"problem": "", "suggested": suggested, "record": a.written(*r, s.find(d.Resource, num(in["id"]))), "made": documents}, nil
}

// amounts names the suggestions that follow an input, such as what is free in
// the place somebody picked. The dialog replaces those nobody has changed.
func (a *Engine) amounts(d Action, in Row) Row {
	out := Row{}
	if !slices.ContainsFunc(d.lineRules(), func(rule LineRule) bool { return len(rule.Beside)+len(rule.Follows) > 0 }) {
		return out
	}
	for _, group := range a.choices(d, a.state.find(d.Resource, num(in["id"])), in) {
		for _, line := range group["rows"].([]Row) {
			for _, x := range line["fields"].([]Row) {
				if f := x["field"].(Field); numeric(&f) {
					out[x["name"].(string)] = f.Default
				}
			}
		}
	}
	return out
}
