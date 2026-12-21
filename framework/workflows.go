package binnenkern

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A trigger starts a transaction-local sequence. WaitFor and After persist the
// next instruction. Internal writes never recursively start another sequence.
type Flow struct {
	Resource, Field, Equals, On string
	Once                        bool
	Steps                       []Step
}
type Step struct {
	Calendar                    string `json:"Calendar,omitempty"`
	Approve                     string `json:"Approve,omitempty"`
	When, Emit, WaitFor, Action string
	After                       int
	Create                      *Rule
}
type Run struct {
	ID, Record, Next, Actor                     int
	Name, Resource, Status, Waiting, Definition string
	Started, Updated                            time.Time
	History                                     []string
}

func (a *Engine) writer() *Engine {
	if a.root == nil {
		return a
	}
	// Keep the actor while writing against the full validated model.
	return &Engine{actor: a.actor, config: a.root.config, model: a.root.model, state: a.root.state}
}
func (a *Engine) creationRules(route string) []*Rule {
	var out []*Rule
	for _, flow := range a.config.Workflows {
		for _, step := range flow.Steps {
			if w := step.Create; w != nil && w.Create == route && w.Marker != "" {
				out = append(out, w)
			}
		}
	}
	return out
}
func (a *Engine) digest(f Flow) string {
	actions := map[string]Action{}
	views := map[string][]Condition{}
	include := func(signal string) {
		if signal == "" {
			return
		}
		for key, d := range a.config.Actions {
			if d.Resource == f.Resource && (key == signal || d.Event == signal) {
				actions[key] = d
				if d.Scope != "" {
					views[d.Scope] = a.config.Views[f.Resource][d.Scope]
				}
			}
		}
	}
	include(f.On)
	for _, step := range f.Steps {
		include(step.Action)
		include(step.WaitFor)
		if step.When != "" {
			views[step.When] = a.config.Views[f.Resource][step.When]
		}
	}
	info := Row{"flow": f, "actions": actions, "views": views}
	for _, s := range f.Steps {
		if s.Calendar != "" {
			info["calendar:"+s.Calendar] = a.config.Calendars[s.Calendar]
		}
	}
	data, _ := json.Marshal(info)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (a *Engine) validateFlows() error {
	for name, f := range a.config.Workflows {
		fail := fmt.Errorf("invalid workflow %s", name)
		r := a.resource(f.Resource)
		if r == nil || !ident.MatchString(name) || len(f.Steps) == 0 || (f.On == "") == (f.Field == "") {
			return fail
		}
		if f.Field != "" && (r.field(f.Field) == nil || r.field(f.Field).protected() || !r.field(f.Field).check(f.Equals)) {
			return fail
		}
		if f.On != "" && !a.hasSignal(r.Route, f.On) {
			return fail
		}
		for _, step := range f.Steps {
			n := 0
			if step.Calendar != "" && (step.After <= 0 || a.config.Calendars[step.Calendar].Zone == "") {
				return fail
			}
			if step.When != "" && a.config.Views[r.Route][step.When] == nil {
				return fail
			}
			if step.Approve != "" {
				n++
				p, ok := a.config.Policies[step.Approve]
				if step.Approve != "admin" && (!ok || p.Owner[f.Resource] == "" && !slices.Contains(p.Shared, f.Resource)) {
					return fail
				}
			}
			if step.Emit != "" {
				n++
			}
			if step.WaitFor != "" {
				n++
				if !a.hasSignal(r.Route, step.WaitFor) {
					return fail
				}
			}
			if step.Action != "" || step.After != 0 {
				n++
				d := a.config.Actions[step.Action]
				if d.Extension != nil || d.DifferentFrom != "" {
					return fail
				}
				if step.After < 1 || step.After > 31536000 || d.Resource != r.Route || d.Event != "" || len(d.Inputs) > 0 || d.After != "" {
					return fail
				}
			}
			if w := step.Create; w != nil {
				n++
				dest := a.resource(w.Create)
				if dest == nil || w.Marker != "" && (!dest.hasKey(w.Marker) || !dest.hasKey(w.ChildParent)) {
					return fail
				}
				for name, value := range w.Values {
					target := dest.field(name)
					if target == nil || target.Managed || target.Key == "id" || target.Key == "version" {
						return fail
					}
					if ref, ok := value.(string); ok && strings.HasPrefix(ref, "$") {
						if (ref == "$tomorrow" || ref == "$today" || ref == "$in30days" || ref == "$in90days") && target.Type == "date" {
							continue
						}
						first, next, related := strings.Cut(ref[1:], ".")
						src := r.field(first)
						if related {
							if src == nil || src.protected() || a.resource(src.Ref) == nil {
								return fail
							}
							src = a.resource(src.Ref).field(next)
						}
						if src == nil || src.protected() || src.Type != target.Type || related && src.Ref != target.Ref {
							return fail
						}
					} else if !target.check(value) {
						return fail
					}
				}
			}
			if n != 1 {
				return fail
			}
		}
	}
	return nil
}
func (a *Engine) hasSignal(resource, name string) bool {
	for key, d := range a.config.Actions {
		if d.Resource == resource && (key == name && d.Event == "" || d.Event == name) {
			return true
		}
	}
	return false
}
func (a *Engine) trigger(s *State, r Resource, before, x Row, signal string) error {
	now := time.Now().UTC()
	id := num(x["id"])
	if signal != "" {
		for i := range s.Runs {
			run := &s.Runs[i]
			if run.Resource != r.Route || run.Record != id || run.Status != "waiting" || run.Waiting != signal {
				continue
			}
			run.History = append(run.History, "received "+signal)
			if err := a.advance(s, run, now); err != nil {
				return err
			}
		}
	}
	flows := a.config.Workflows
	if d := a.config.Actions[signal]; signal != "" && d.After != "" {
		flows = maps.Clone(flows)
		if flows == nil {
			flows = map[string]Flow{}
		}
		key := "after/" + signal
		flows[key] = a.flow(key)
	}
	for _, name := range slices.Sorted(maps.Keys(flows)) {
		f := flows[name]
		if f.Resource != r.Route || f.On != signal {
			continue
		}
		key := fmt.Sprintf("%s/%d/%s", r.Route, id, name)
		if signal == "" {
			k := r.field(f.Field).Key
			if before[k] == f.Equals || x[k] != f.Equals {
				continue
			}
			// Honour keys written by the original single-rule adapter.
			if f.Once && s.Fired[fmt.Sprintf("%s/%d/%s/%s", r.Route, id, f.Field, f.Equals)] {
				continue
			}
		}
		if f.Once {
			if s.Fired[key] {
				continue
			}
			s.Fired[key] = true
		}
		run := Run{ID: len(s.Runs) + 1, Name: name, Resource: r.Route, Record: id, Actor: a.actor.User, Definition: a.digest(f), Started: now}
		if err := a.advance(s, &run, now); err != nil {
			return err
		}
		s.Runs = append(s.Runs, run)
	}
	return nil
}
func (a *Engine) flow(name string) Flow {
	if source, ok := strings.CutPrefix(name, "after/"); ok {
		d := a.config.Actions[source]
		return Flow{Resource: d.Resource, On: source, Steps: []Step{{After: d.Delay, Action: d.After}}}
	}
	return a.config.Workflows[name]
}
func (a *Engine) advance(s *State, run *Run, now time.Time) error {
	f := a.flow(run.Name)
	if run.Definition != a.digest(f) {
		run.Status = "failed"
		run.Waiting = ""
		run.History = append(run.History, "Workflow definition changed")
		run.Updated = now
		return nil
	}
	r := a.resource(run.Resource)
	x := s.find(run.Resource, run.Record)
	run.Updated = now
	run.Waiting = ""
	for run.Next < len(f.Steps) {
		step := f.Steps[run.Next]
		firstEvent := len(s.Events)
		run.Next++
		if step.When != "" && !a.eligible(Action{Resource: r.Route, Scope: step.When}, x) {
			run.History = append(run.History, "skipped "+step.When)
			continue
		}
		switch {
		case step.Emit != "":
			s.event(*r, run.Record, step.Emit, "workflow")
			run.History = append(run.History, step.Emit)
		case step.Create != nil:
			w := step.Create
			exists := false
			if w.Marker != "" {
				for _, item := range s.Rows[w.Create] {
					if num(item[w.ChildParent]) == run.Record && item[w.Marker] != nil {
						exists = true
						break
					}
				}
			}
			if exists {
				run.History = append(run.History, "reused "+w.Create)
				continue
			}
			vals := maps.Clone(w.Values)
			for key, value := range vals {
				if ref, ok := value.(string); ok && strings.HasPrefix(ref, "$") {
					if ref == "$today" || ref == "$in30days" || ref == "$in90days" {
						vals[key] = a.resolveDay(ref[1:])
					} else if ref == "$tomorrow" {
						vals[key] = a.day(1)
					} else {
						first, next, related := strings.Cut(ref[1:], ".")
						f := r.field(first)
						vals[key] = x[f.Key]
						if related {
							row := s.find(f.Ref, num(vals[key]))
							vals[key] = row[a.resource(f.Ref).field(next).Key]
						}
					}
				}
			}
			created, err := a.applyOperation(s, *a.resource(w.Create), 0, vals, false, "@workflow")
			if err != nil {
				return err
			}
			run.History = append(run.History, fmt.Sprintf("created %s #%d", w.Create, num(created["id"])))
		case step.Approve != "":
			run.Status = "approval"
			run.Waiting = step.Approve
			return nil
		case step.WaitFor != "":
			run.Status = "waiting"
			run.Waiting = step.WaitFor
			return nil
		case step.After > 0:
			run.Status = "scheduled"
			run.Waiting = step.Action
			due := now.Add(time.Duration(step.After) * time.Second)
			if step.Calendar != "" {
				var err error
				due, err = a.config.Calendars[step.Calendar].due(now, step.After)
				if err != nil {
					return err
				}
			}
			s.Jobs = append(s.Jobs, Job{Run: run.ID, Action: step.Action, ID: run.Record, Status: "pending", Due: due})
			return nil
		}
		for _, event := range s.Events[firstEvent:] {
			event["workflow"] = run.Name
			event["run"] = run.ID
			event["step"] = run.Next
		}
	}
	run.Status = "done"
	return nil
}
func (a *Engine) validTimer(s *State, j Job) bool {
	if j.Run == 0 {
		// Older persisted standalone timers are accepted only while still bound.
		d := a.config.Actions[j.Action]
		if d.Extension != nil || d.DifferentFrom != "" {
			return false
		}
		for _, parent := range a.config.Actions {
			if parent.After == j.Action && parent.Resource == d.Resource {
				return true
			}
		}
		return false
	}
	if j.Run < 1 || j.Run > len(s.Runs) {
		return false
	}
	run := s.Runs[j.Run-1]
	return run.Status == "scheduled" && run.Waiting == j.Action && run.Record == j.ID && run.Definition == a.digest(a.flow(run.Name)) && a.config.Actions[j.Action].Resource == run.Resource
}
func (a *Engine) appendEvent(name string, d Action, id int, message string, editor bool) (Row, error) {
	message = strings.TrimSpace(message)
	if message == "" || strings.ContainsRune(message, 0) || utf8.RuneCountInString(message) > 4000 {
		return nil, fmt.Errorf("enter 1 to 4000 characters")
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	w := a.writer()
	appendMessage := func(s *State, x Row) (Row, error) {
		x["version"] = float64(num(x["version"]) + 1)
		s.event(*w.resource(d.Resource), id, message, d.Event)
		s.Events[len(s.Events)-1]["actor"] = a.actor.User
		return x, w.trigger(s, *w.resource(d.Resource), nil, x, d.Event)
	}
	if root.actionPlan(name, nil).Mode == "row" {
		return a.rowDecision(*root.resource(d.Resource), id, &actionReceipt{name, id}, appendMessage)
	}
	s := w.state.clone()
	s.receipt = &actionReceipt{name, id}
	x := s.find(d.Resource, id)
	if _, err := appendMessage(&s, x); err != nil {
		return nil, err
	}
	if err := root.commit(s); err != nil {
		return nil, err
	}
	return a.projection(*a.resource(d.Resource), a.resource(d.Resource).project(x, editor), editor, false), nil
}
