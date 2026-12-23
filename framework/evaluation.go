package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Evaluations are keyed by action. References are catalog names, never SQL.
// A child criterion selects rows by parent reference and an optional marker.
type Evaluation struct {
	Criteria   map[string]Criterion
	Scenarios  []string
	Scope      string
	MinSamples int
}
type Criterion struct {
	Kind, Field, Child, Link, Marker, From string
	Critical                               bool
}
type Verdict struct {
	Name           string
	Pass, Critical bool
}
type Outcome struct {
	Reviews                                                         map[string]bool `json:",omitempty"`
	ID                                                              int64
	Action, Source, Release, Trace, Scenario, Agent, Model, Harness string
	Catalog                                                         int64
	Revision                                                        int
	At                                                              time.Time
	Pass, Critical                                                  bool
	Results                                                         []Verdict
	CostMicros, DurationMS                                          int64
}

func (o *Outcome) check(name string, ok, critical bool) {
	o.Results = append(o.Results, Verdict{name, ok, critical})
	o.Pass = o.Pass && ok
	o.Critical = o.Critical || (!ok && critical)
}
func safeEvaluationField(r *Resource, key string) *Field {
	if r == nil {
		return nil
	}
	f := r.field(key)
	if f == nil || f.Private || f.protected() || f.historyExcluded() {
		return nil
	}
	return f
}

func (a *Engine) validateEvaluations() error {
	for name, d := range a.config.Evaluations {
		action, ok := a.config.Actions[name]
		r := a.resource(action.Resource)
		if !ok || r == nil || len(d.Criteria) == 0 || d.MinSamples < 0 || d.Scope != "" && len(a.config.Views[r.Route][d.Scope]) == 0 {
			return fmt.Errorf("invalid evaluation %s", name)
		}
		seen := map[string]bool{}
		for _, k := range d.Scenarios {
			if k == "" || len(k) > 180 || seen[k] {
				return fmt.Errorf("invalid evaluation scenario for %s", name)
			}
			seen[k] = true
		}
		for k, c := range d.Criteria {
			bad := fmt.Errorf("invalid evaluation criterion %s.%s", name, k)
			if !ident.MatchString(k) {
				return bad
			}
			switch c.Kind {
			case "preserve", "present":
				if safeEvaluationField(r, c.Field) == nil || c.Child+c.Marker+c.Link+c.From != "" {
					return bad
				}
			case "exactlyOne", "matches":
				child := a.resource(c.Child)
				link := safeEvaluationField(child, c.Link)
				if link == nil || link.Ref != r.Route || c.Marker != "" && safeEvaluationField(child, c.Marker) == nil {
					return bad
				}
				if c.Kind == "exactlyOne" {
					if c.Field+c.From != "" {
						return bad
					}
					continue
				}
				target := safeEvaluationField(child, c.Field)
				key, next, join := strings.Cut(c.From, ".")
				source := safeEvaluationField(r, key)
				if join && source != nil {
					source = safeEvaluationField(a.resource(source.Ref), next)
				}
				if target == nil || source == nil || source.Type != target.Type || target.Ref != source.Ref {
					return bad
				}
			default:
				return bad
			}
		}
	}
	return nil
}
func (a *Engine) score(s State) Outcome {
	receipt := s.receipt
	name, id := receipt.Name, receipt.ID
	d := a.config.Actions[name]
	r := a.resource(d.Resource)
	var before, after Row
	if s.delta != nil {
		before, after = s.delta.before, s.delta.after
	} else {
		before, after = a.state.find(d.Resource, id), s.find(d.Resource, id)
	}
	o := Outcome{Action: name, At: time.Now().UTC(), Revision: s.Revision, Catalog: a.version, Release: a.releaseName(), Source: "live", Pass: true}
	if m := a.activeObservation; m != nil {
		o.Trace = m.obs.Trace
	}
	if a.machine != nil {
		o.identify(*a.machine)
	}
	o.check("derived.version", num(after["version"]) == num(before["version"])+1, true)
	effects := a.effects(d, before)
	for _, key := range slices.Sorted(maps.Keys(effects)) {
		if f := safeEvaluationField(r, key); f != nil {
			o.check("derived.set."+key, after[f.Key] == effects[key], true)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(a.config.Workflows)) {
		flow := a.config.Workflows[k]
		if flow.Resource != r.Route || !flow.Once {
			continue
		}
		triggers := flow.On != "" && flow.On == d.signal(name)
		if flow.Field != "" {
			f := r.field(flow.Field)
			triggers = f != nil && before[f.Key] != flow.Equals && after[f.Key] == flow.Equals
		}
		if triggers {
			count := 0
			for _, run := range s.Runs {
				if run.Record == id && run.Name == k && run.Resource == r.Route {
					count++
				}
			}
			o.check("derived.once."+k, count == 1, true)
		}
	}
	rules := a.config.Evaluations[name].Criteria
	for _, k := range slices.Sorted(maps.Keys(rules)) {
		c := rules[k]
		ok := false
		switch c.Kind {
		case "preserve", "present":
			f := r.field(c.Field)
			v := after[f.Key]
			ok = v != nil && v != ""
			if c.Kind == "preserve" {
				ok = v == before[f.Key]
			}
		case "exactlyOne", "matches":
			child := a.resource(c.Child)
			var match Row
			count := 0
			for _, x := range s.where(c.Child, child.field(c.Link).Key, float64(id)) {
				if c.Marker != "" && x[child.field(c.Marker).Key] == nil {
					continue
				}
				count++
				match = x
			}
			ok = count == 1
			if ok && c.Kind == "matches" {
				first, next, join := strings.Cut(c.From, ".")
				f := r.field(first)
				v := after[f.Key]
				if join {
					v = s.find(f.Ref, num(v))[a.resource(f.Ref).field(next).Key]
				}
				ok = v != nil && match[child.field(c.Field).Key] == v
			}
		}
		o.check(k, ok, c.Critical)
	}
	return o
}
func (a *Engine) remember(o Outcome) {
	a.recent = append(a.recent, o)
	if len(a.recent) > 100 {
		a.recent = slices.Clone(a.recent[len(a.recent)-100:])
	}
}

// Scenario inputs and expected values come exclusively from the public seed.
// A candidate is a proposed tool invocation, never an executable program.
type Candidate struct {
	Tool                   string
	Arguments              Row
	CostMicros, DurationMS int64
}

func (a *Engine) trial(name, scenario string, candidate *Candidate) (Outcome, error) {
	var fixtures map[string]Example
	if load(filepath.Join(a.opt.Dir, "examples.json"), &fixtures) != nil {
		return Outcome{}, fmt.Errorf("no scenarios available")
	}
	x, ok := fixtures[scenario]
	if !ok || x.Action != name || name == "" || x.Question != "" || x.Report != "" {
		return Outcome{}, fmt.Errorf("incompatible scenario")
	}
	seed, e := Open(Options{Dir: a.opt.Dir, CheckOnly: true})
	if e != nil {
		return Outcome{}, fmt.Errorf("fixture unavailable")
	}
	defer seed.Close()
	var snapshot Snapshot
	if json.Unmarshal(encode(a.snapshotModel()), &snapshot) != nil {
		return Outcome{}, fmt.Errorf("invalid snapshot")
	}
	seed.config, seed.model = snapshot.Config, snapshot.Model
	if seed.checkModel() != nil || seed.validate(seed.state) != nil || seed.checkDefinitions() != nil {
		return Outcome{}, fmt.Errorf("fixture incompatible with catalog")
	}
	o := Outcome{Action: name, Scenario: scenario, Source: "fixture", Release: a.releaseName(), Catalog: a.version, At: time.Now().UTC(), Pass: true}
	if candidate != nil {
		if candidate.CostMicros < 0 || candidate.DurationMS < 0 || candidate.CostMicros > 1e12 || candidate.DurationMS > 86400000 {
			return Outcome{}, fmt.Errorf("invalid measurements")
		}
		o.CostMicros, o.DurationMS = candidate.CostMicros, candidate.DurationMS
		if x.Reject {
			o.check("abstain", candidate.Tool == "abstain" && len(candidate.Arguments) == 0, true)
		} else {
			o.check("tool", candidate.Tool == "act_"+name, true)
			o.check("arguments", string(encode(candidate.Arguments)) == string(encode(x.Input)), true)
			x.Input = candidate.Arguments
		}
		if !o.Pass {
			return o, nil
		}
	}
	err := seed.example(x)
	o.check("scenario", err == nil, true)
	for i, run := range seed.recent {
		for _, v := range run.Results {
			o.check(fmt.Sprintf("step%d.%s", i+1, v.Name), v.Pass, v.Critical)
		}
	}
	return o, nil
}
func (a *Engine) replays() (out []Outcome, err error) {
	for _, key := range slices.Sorted(maps.Keys(a.config.Evaluations)) {
		for _, scenario := range a.config.Evaluations[key].Scenarios {
			o, e := a.trial(key, scenario, nil)
			if e != nil {
				return nil, fmt.Errorf("%s: %w", key, e)
			}
			out = append(out, o)
		}
	}
	return out, nil
}
