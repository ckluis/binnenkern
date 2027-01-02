package binnenkern

import (
	"cmp"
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
// next instruction. Internal writes never start another sequence. Only Do does,
// and the definitions may not form a loop.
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
	Set                         Row `json:"Set,omitempty"`
	// Of moves When and Set to another record. A route means the one record that
	// refers to the source, such as the bill of a returned receipt. A reference
	// such as $new.payments.pay_inv_fk names the record itself.
	Of string `json:"Of,omitempty"`
	// Each repeats Set for the record that every line of a document names in Of,
	// such as the invoices one payment covers.
	Each string `json:"Each,omitempty"`
	// Match lets Each name any records, such as the payslips of a pay run. Of
	// is their route, or a link of them.
	Match Row `json:"Match,omitempty"`
	// Split goes further, to the records that belong to each number of those
	// lines. Of is their route then, and the values of Split find them.
	Split *Split `json:"Split,omitempty"`
	// If names a value of the document, or of each line. The step is left out when it is empty,
	// zero or false.
	If string `json:"If,omitempty"`
	// Do runs a named action on the record, with the sequences that action
	// starts. A record the action does not fit is left alone.
	Do string `json:"Do,omitempty"`
	// Here leaves the step out when another company told this one to run the
	// action. What it decides there arrives as a dealing of its own.
	Here bool `json:"Here,omitempty"`
	// With answers what that action asks for, such as the date of the document
	// it makes.
	With Row `json:"With,omitempty"`
	// Add puts more lines on the record itself, behind the ones it has, such as
	// the part of an order line that leaves from another place.
	Add *LineRule `json:"Add,omitempty"`
	// Book books a spread of the record through a day.
	Book *Booking `json:"Book,omitempty"`
}
type Run struct {
	ID, Record, Next, Actor                     int
	Name, Resource, Status, Waiting, Definition string
	Started, Updated                            time.Time
	History                                     []string
	Made                                        map[string]int `json:",omitempty"`
}

func (a *Engine) writer() *Engine {
	if a.root == nil {
		return a
	}
	// Keep the actor while writing against the full validated model.
	return &Engine{asker: a, actor: a.actor, config: a.root.config, model: a.root.model, state: a.root.state, db: a.root.db, echo: a.root.echo, opt: Options{Now: a.root.opt.Now, TimeZone: a.root.opt.TimeZone}}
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
		if step.Do != "" {
			d := a.config.Actions[step.Do]
			actions[step.Do] = d
			if d.Scope != "" {
				views["do:"+step.Do] = a.config.Views[d.Resource][d.Scope]
			}
		}
		if step.When != "" {
			views[strings.TrimPrefix(step.Of+"."+step.When, ".")] = a.config.Views[a.on(step, f)][step.When]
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
		made := []string{}
		if c := a.config.Actions[f.On].Creates; c != nil {
			for _, rule := range c.First {
				if rule.If == "" {
					made = append(made, rule.Create)
				}
			}
			made = append(made, c.Create)
		}
		for _, step := range f.Steps {
			n := 0
			if step.Calendar != "" && (step.After <= 0 || a.config.Calendars[step.Calendar].Zone == "") {
				return fail
			}
			if step.Of != "" && (len(step.Set) == 0 && step.Do == "" || !a.checkOf(step, f, made)) {
				return fail
			}
			if len(step.Match) > 0 && (step.Each == "" || step.Split != nil) {
				return fail
			}
			if step.If != "" && !a.checkIf(step.If, made, a.stepSource(a.resource(f.Resource), step, made)...) {
				return fail
			}
			if (step.Each != "" || step.Split != nil) && (step.Of == "" || len(step.Set) == 0 && (step.Do == "" || step.Split != nil)) {
				return fail
			}
			if step.When != "" && a.config.Views[a.on(step, f)][step.When] == nil {
				return fail
			}
			if step.Approve != "" {
				n++
				p, ok := a.config.Policies[step.Approve]
				if step.Approve != "admin" && (!ok || !p.sees(f.Resource)) {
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
				if d.Extension != nil || d.watched() {
					return fail
				}
				if step.After < 1 || step.After > 31536000 || d.Resource != r.Route || d.Event != "" || len(d.Inputs) > 0 || d.After != "" {
					return fail
				}
			}
			if w := step.Create; w != nil {
				n++
				if len(w.First)+len(w.Same) != 0 || w.Fills != "" || !a.checkCreate(r, w, made) || slices.ContainsFunc(w.Lines, func(x LineRule) bool { return len(x.Inputs) != 0 }) {
					return fail
				}
				// A later step can only refer to a record that always exists.
				if w.Each+w.If == "" {
					made = append(made, w.Create)
				}
			}
			if len(step.Set) > 0 {
				n++
				from := a.stepSource(r, step, made)
				for key, value := range step.Set {
					if f := a.resource(a.on(step, f)).field(key); f == nil || f.Ref != "" && value != nil && !a.names(f, value, from...) && !ofNew(value) || !a.checkValue(f, value, made, from...) {
						return fail
					}
				}
			}
			if step.Add != nil {
				n++
				if step.Of != "" || !a.checkAdd(*step.Add, r, made) {
					return fail
				}
			}
			if b := step.Book; b != nil {
				n++
				if step.Of != "" || !a.checkBooking(b, r, made) {
					return fail
				}
				made = append(made, b.Spread)
			}
			if step.Do != "" {
				n++
				if d, ok := a.config.Actions[step.Do]; !ok || !d.unattended() && !a.supplied(d, step.With, made, a.stepSource(r, step, made)...) || d.Resource != a.on(step, f) {
					return fail
				}
			}
			if len(step.With) > 0 && (step.Do == "" || a.config.Actions[step.Do].unattended()) {
				return fail
			}
			if n != 1 {
				return fail
			}
		}
		if a.loops(name, name, map[string]bool{}) {
			return fmt.Errorf("workflow %s starts itself again", name)
		}
	}
	return nil
}

// names tells whether a value of a step is a link to the same kind of record:
// the source itself, or a record the source links to.
func (a *Engine) names(f *Field, value any, from ...*Resource) bool {
	ref, _ := value.(string)
	if own, ok := strings.CutPrefix(ref, thisRecord); ok {
		return len(from) > 0 && a.names(f, "$"+own, from[len(from)-1])
	}
	ref, ok := strings.CutPrefix(ref, "$")
	first, next, related := strings.Cut(ref, ".")
	for _, r := range from {
		if src := r.field(first); ok && src != nil {
			if related {
				far := a.resource(src.Ref).fieldOrNil(next)
				return far != nil && far.Ref == f.Ref
			}
			return src.Ref == f.Ref || src.Key == "id" && f.Ref == r.Route
		}
	}
	return false
}

// ofNew tells whether a value comes from a document the sequence made. The
// check of the value then compares what both link to.
func ofNew(value any) bool {
	ref, _ := value.(string)
	return strings.HasPrefix(ref, newRecord)
}

// unattended reports whether an action needs nothing from a person.
func (d Action) unattended() bool {
	return d.Event == "" && d.Extension == nil && !d.watched() && d.Creates == nil && len(d.Inputs) == 0
}

// supplied tells whether With has all that an action asks for, so that it can
// run without a person. A list to choose from stays with a person.
func (a *Engine) supplied(d Action, with Row, made []string, from ...*Resource) bool {
	if d.Event != "" || d.Extension != nil || d.watched() || d.Attach != nil || d.Self != "" || d.Forgets != nil || d.Creates != nil && len(d.Creates.First) > 0 {
		return false
	}
	for _, k := range d.Inputs {
		_, given := with[k]
		if _, limited := d.Choices[k]; limited && given || !given && !slices.Contains(d.Optional, k) {
			return false
		}
	}
	for k, v := range with {
		if !slices.Contains(d.Inputs, k) || !a.checkValue(a.input(d, k), v, made, from...) {
			return false
		}
	}
	return true
}

// loops follows the actions a sequence runs into the sequences they start.
func (a *Engine) loops(name, start string, seen map[string]bool) bool {
	for _, step := range a.config.Workflows[name].Steps {
		if step.Do == "" {
			continue
		}
		d := a.config.Actions[step.Do]
		for next, f := range a.config.Workflows {
			if f.Resource != d.Resource || f.On != step.Do && (f.Field == "" || d.Set[f.Field] != f.Equals) {
				continue
			}
			if next == start {
				return true
			}
			if !seen[next] {
				seen[next] = true
				if a.loops(next, start, seen) {
					return true
				}
			}
		}
	}
	return false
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
	now := a.now()
	id := num(x["id"])
	if signal != "" {
		for i := range s.Runs {
			// A step may add runs, so work on a copy and put it back.
			run := s.Runs[i]
			if run.Resource != r.Route || run.Record != id || run.Status != "waiting" || run.Waiting != signal {
				continue
			}
			run.History = append(run.History, "received "+signal)
			if err := a.advance(s, &run, now); err != nil {
				return err
			}
			s.Runs[i] = run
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
		run := Run{ID: len(s.Runs) + 1, Name: name, Resource: r.Route, Record: id, Actor: a.actor.User, Definition: a.digest(f), Started: now, Made: s.made}
		// Keep the place. A step may start runs of its own.
		s.Runs = append(s.Runs, run)
		if err := a.advance(s, &run, now); err != nil {
			return err
		}
		s.Runs[run.ID-1] = run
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
	var x Row
	run.Updated = now
	run.Waiting = ""
	// What the lines share of an amount that just changed is there to be booked.
	divides := a.shares(run.Resource)
	for route := range run.Made {
		divides = divides || a.shares(route)
	}
	if run.Next == 0 && s.touched != nil && divides {
		if err := a.shareOut(s, false); err != nil {
			return err
		}
	}
	for run.Next < len(f.Steps) {
		step := f.Steps[run.Next]
		// An earlier step may have replaced the record it changed.
		x = s.find(run.Resource, run.Record)
		firstEvent := len(s.Events)
		run.Next++
		to, target := r, x
		if step.Here && a.main().echo != "" {
			run.History = append(run.History, "skipped, the other company decides")
			continue
		}
		if step.If != "" && step.Each == "" && !present(a.valueOf(s, step.If, run.Made, record{r, x})) {
			run.History = append(run.History, "skipped, no "+strings.TrimPrefix(step.If, "$"))
			continue
		}
		if step.Each != "" || step.Split != nil {
			done, err := a.setEach(s, step, f, record{r, x}, run.Made)
			if err != nil {
				return err
			}
			run.History = append(run.History, fmt.Sprintf("%s %d %s", cmp.Or(step.Do, "updated"), done, a.on(step, f)))
			continue
		}
		if step.Of != "" {
			to = a.resource(a.on(step, f))
			if target = a.target(s, step, run.Made, record{r, x}); target == nil {
				run.History = append(run.History, "no "+to.Route)
				continue
			}
		}
		if step.When != "" && !a.eligible(Action{Resource: to.Route, Scope: step.When}, target) {
			run.History = append(run.History, "skipped "+step.When)
			continue
		}
		switch {
		case step.Emit != "":
			s.event(*r, run.Record, step.Emit, "workflow")
			run.History = append(run.History, step.Emit)
		case len(step.Set) > 0:
			values := Row{to.prefix() + "_version": target["version"]}
			for k, v := range step.Set {
				values[k] = a.valueOf(s, v, run.Made, record{r, x})
			}
			by := f.by()
			if a.isLine(to.Route) {
				by = "@lines"
			}
			if _, err := a.applyOperation(s, *to, num(target["id"]), values, false, by); err != nil {
				return err
			}
			run.History = append(run.History, "updated "+to.Route)
		case step.Do != "":
			d := a.config.Actions[step.Do]
			if !a.eligible(d, target) || a.held(to.Route, target) {
				run.History = append(run.History, "skipped "+step.Do)
				continue
			}
			with := Row{}
			for k, v := range step.With {
				with[k] = a.valueOf(s, v, run.Made, record{r, x})
			}
			if _, err := a.runOn(s, to, target, step.Do, with); err != nil {
				return err
			}
			run.History = append(run.History, "ran "+step.Do)
		case step.Add != nil:
			added, err := a.addLines(s, *step.Add, record{r, x}, run.Made)
			if err != nil {
				return err
			}
			run.History = append(run.History, fmt.Sprintf("added %d %s", added, step.Add.Into))
		case step.Book != nil:
			id, err := a.book(s, step.Book, r, x, a.valueOf(s, step.Book.Through, run.Made, record{r, x}), a.valueOf(s, step.Book.Amount, run.Made, record{r, x}))
			if err != nil {
				return err
			}
			if step.Book.Reverse {
				run.History = append(run.History, "reversed "+step.Book.Spread)
				continue
			}
			if id == 0 {
				run.History = append(run.History, "nothing to book")
				continue
			}
			run.Made = maps.Clone(run.Made)
			if run.Made == nil {
				run.Made = map[string]int{}
			}
			run.Made[step.Book.Spread] = id
			run.History = append(run.History, fmt.Sprintf("booked %s #%d", step.Book.Spread, id))
		case step.Create != nil:
			w := step.Create
			exists := false
			if w.Marker != "" {
				for _, item := range s.where(w.Create, w.ChildParent, float64(run.Record)) {
					if item[w.Marker] != nil {
						exists = true
						break
					}
				}
			}
			if exists {
				run.History = append(run.History, "reused "+w.Create)
				continue
			}
			created, err := a.createEach(s, w, r, x, run.Made)
			if err != nil {
				return err
			}
			if len(created) != 1 || w.Each != "" {
				run.History = append(run.History, fmt.Sprintf("created %d %s", len(created), w.Create))
				break
			}
			run.Made = maps.Clone(run.Made)
			if run.Made == nil {
				run.Made = map[string]int{}
			}
			run.Made[w.Create] = created[0]
			run.History = append(run.History, fmt.Sprintf("created %s #%d", w.Create, created[0]))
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
			if event["workflow"] != nil {
				continue
			}
			event["workflow"] = run.Name
			// The type that a restarted server reads.
			event["run"] = float64(run.ID)
			event["step"] = float64(run.Next)
		}
	}
	run.Status = "done"
	return nil
}

// runOn runs an action that no person has to look at, with the sequences it
// starts. With holds what the action asks for.
func (a *Engine) runOn(s *State, to *Resource, target Row, name string, with Row) (Row, error) {
	d := a.config.Actions[name]
	for k, v := range with {
		if f := a.input(d, k); v == nil && !slices.Contains(d.Optional, k) || v != nil && !f.check(v) {
			return nil, fmt.Errorf("%s needs a valid %s", strings.ToLower(a.caption(d, name)), strings.ToLower(f.Label))
		}
	}
	values := Row{to.prefix() + "_version": target["version"]}
	if d.Creates == nil {
		maps.Copy(values, with)
	}
	maps.Copy(values, a.effects(d, target))
	// The action starts its own runs. What this one made stays here.
	made := s.made
	s.made = nil
	defer func() { s.made = made }()
	updated, err := a.applyOperation(s, *to, num(target["id"]), values, true, name)
	if err == nil && d.Creates != nil {
		var created Row
		if created, err = a.create(s, d.Creates, to, updated, nil, with, nil); err == nil && created != nil {
			s.made = map[string]int{d.Creates.Create: num(created["id"])}
			updated = s.find(to.Route, num(target["id"]))
		}
	}
	if err == nil {
		err = a.trigger(s, *to, nil, updated, name)
	}
	if err != nil {
		return nil, err
	}
	a.ran(s, *to, num(target["id"]), name)
	return updated, nil
}

// by names the action a lifecycle has to accept for the changes of a sequence.
func (f Flow) by() string {
	if f.On == "" {
		return "@workflow"
	}
	return f.On
}

// stepSource checks what a step repeats over, and stepRecords finds it.
func (a *Engine) stepSource(r *Resource, step Step, made []string) []*Resource {
	each := a.resource(step.Each)
	if len(step.Match) == 0 {
		return a.eachSource(r, step.Each, made)
	}
	if each == nil {
		return nil
	}
	for name, value := range step.Match {
		if f := each.field(name); f == nil || f.protected() || !a.checkValue(f, value, made, r) {
			return nil
		}
	}
	return []*Resource{each, r}
}
func (a *Engine) stepRecords(s *State, source record, step Step, made map[string]int) [][]record {
	if len(step.Match) == 0 {
		return a.eachRecord(s, source, step.Each, made)
	}
	return a.eachOf(s, &Rule{Each: step.Each, Match: step.Match}, source, made)
}

// setEach changes the record each line names, once, when it meets the condition.
func (a *Engine) setEach(s *State, step Step, f Flow, source record, made map[string]int) (int, error) {
	to := a.resource(a.on(step, f))
	seen := map[int]bool{}
	for _, from := range a.stepRecords(s, source, step, made) {
		if step.If != "" && !present(a.valueOf(s, step.If, made, from...)) {
			continue
		}
		if step.Split != nil {
			numbers, e := a.split(s, step.Split, made, from...)
			if e != nil {
				return 0, e
			}
			for _, number := range numbers {
				want := a.valuesOf(s, step.Split, number, made, from...)
				if len(want) != len(step.Split.Values) {
					continue
				}
				for _, target := range a.sameValues(s, to, want) {
					id := num(target["id"])
					if seen[id] || step.When != "" && !a.eligible(Action{Resource: to.Route, Scope: step.When}, target) {
						continue
					}
					seen[id] = true
					values := Row{to.prefix() + "_version": target["version"]}
					for k, v := range step.Set {
						values[k] = a.valueOf(s, v, made, from...)
					}
					if _, e := a.applyOperation(s, *to, id, values, false, f.by()); e != nil {
						return 0, e
					}
				}
			}
			continue
		}
		id := num(from[0].row["id"])
		if step.Of != step.Each {
			id = num(a.valueOf(s, step.Of, made, from...))
		}
		target := s.find(to.Route, id)
		if target == nil || seen[id] || step.When != "" && !a.eligible(Action{Resource: to.Route, Scope: step.When}, target) {
			continue
		}
		if step.Do != "" {
			if d := a.config.Actions[step.Do]; !a.eligible(d, target) || a.held(to.Route, target) {
				continue
			}
			seen[id] = true
			with := Row{}
			for k, v := range step.With {
				with[k] = a.valueOf(s, v, made, from...)
			}
			if _, e := a.runOn(s, to, target, step.Do, with); e != nil {
				return 0, e
			}
			continue
		}
		seen[id] = true
		values := Row{to.prefix() + "_version": target["version"]}
		for k, v := range step.Set {
			values[k] = a.valueOf(s, v, made, from...)
		}
		by := f.by()
		if a.isLine(to.Route) {
			by = "@lines"
		}
		if _, e := a.applyOperation(s, *to, id, values, false, by); e != nil {
			return 0, e
		}
	}
	return len(seen), nil
}

// checkAdd verifies a step that puts lines on the record itself.
func (a *Engine) checkAdd(rule LineRule, r *Resource, made []string) bool {
	into, from := a.resource(rule.Into), a.lineSource(r, rule, made)
	if into == nil || from == nil || a.config.Lines[rule.Into].Parent != r.Route || rule.Each == "" || rule.Nonzero == "" || !numeric(into.field(rule.Nonzero)) || rule.Values[rule.Nonzero] == nil {
		return false
	}
	if len(rule.Inputs)+len(rule.Net)+len(rule.Until)+len(rule.Since)+len(rule.Upto)+len(rule.Less)+len(rule.Adds) > 0 || rule.Merge || rule.Parts != nil || rule.Marks+rule.Spread+rule.Rest+rule.Per+rule.Most+rule.Within != "" {
		return false
	}
	for name, value := range rule.Values {
		if l := a.config.Lines[rule.Into]; name == l.Link || name == l.Position || !a.fillsIn(into, name, value, made, from...) {
			return false
		}
	}
	return true
}

// addLines writes them, and counts how many there were.
func (a *Engine) addLines(s *State, rule LineRule, source record, made map[string]int) (int, error) {
	into, l, last, added := *a.resource(rule.Into), a.config.Lines[rule.Into], 0, 0
	if l.Position != "" {
		for _, line := range a.lineRows(*s, rule.Into, num(source.row["id"])) {
			last = max(last, num(line[into.field(l.Position).Key]))
		}
	}
	for _, from := range a.lineRecords(s, source, rule, made, nil) {
		values := Row{}
		for k, v := range rule.Values {
			values[k] = a.valueOf(s, v, made, from...)
		}
		if n, _ := values[rule.Nonzero].(float64); n == 0 {
			continue
		}
		into.usual(values)
		values[l.Link] = source.row["id"]
		added++
		if l.Position != "" {
			values[l.Position] = float64(last + added)
		}
		x, e := a.applyOperation(s, into, 0, values, false, "@lines")
		if e != nil {
			return 0, e
		}
		for _, f := range into.Fields {
			if s.draft == "" && !f.check(x[f.Key]) {
				return 0, fmt.Errorf("a new line requires %s", f.Name)
			}
		}
	}
	return added, nil
}
func (a *Engine) validTimer(s *State, j Job) bool {
	if j.Run == 0 {
		// Older persisted standalone timers are accepted only while still bound.
		d := a.config.Actions[j.Action]
		if d.Extension != nil || d.watched() {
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
	x := s.edit(d.Resource, id)
	if _, err := appendMessage(&s, x); err != nil {
		return nil, err
	}
	if err := root.commit(s); err != nil {
		return nil, err
	}
	return a.projection(*a.resource(d.Resource), a.resource(d.Resource).project(x, editor), editor, false), nil
}
