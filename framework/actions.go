package binnenkern

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
)

type Action struct {
	Label   string `json:"Label,omitempty"`
	Creates *Rule  `json:"Creates,omitempty"`
	// Refusal says why a record outside Scope or Require cannot have this action,
	// in words a person can act on.
	Refusal string `json:"Refusal,omitempty"`
	// Refusals says it for one of the fields that Scope or Require look at.
	Refusals map[string]string `json:"Refusals,omitempty"`
	Suggest  Row               `json:"Suggest,omitempty"`
	// Early starts an input with a lower amount until a day.
	Early                              map[string]EarlyAmount `json:"Early,omitempty"`
	Choices                            map[string]Choice      `json:"Choices,omitempty"`
	Percent                            *int                   `json:"Percent,omitempty"`
	Extension                          *Extension             `json:"Extension,omitempty"`
	DifferentFrom                      string                 `json:"DifferentFrom,omitempty"`
	Event                              string
	Description, Resource, Scope, Self string
	Inputs                             []string
	// Optional names the inputs a caller can leave out.
	Optional []string `json:"Optional,omitempty"`
	// Assumes gives an optional input that a caller leaves out the value in
	// Suggest. A form that sends it empty leaves it empty.
	Assumes bool `json:"Assumes,omitempty"`
	// Amount asks for more than zero in at least one of these inputs.
	Amount       *SomeAmount `json:"Amount,omitempty"`
	Require, Set Row
	After        string
	Delay        int
	// Batch lets people run the action on several records of a list at once.
	Batch bool `json:"Batch,omitempty"`
	// Again names links of the record and its lines that are looked up once more
	// before the action runs, together with what was copied along them.
	Again []string `json:"Again,omitempty"`
	// Attach ties records that exist already to this one.
	Attach *Attach `json:"Attach,omitempty"`
	// Above keeps the action for the manager of the person a record is about.
	Above *Above `json:"Above,omitempty"`
	// Limit keeps the action for those who may decide on this amount.
	Limit *Limit `json:"Limit,omitempty"`
	// Told keeps the action for what another company tells, so nobody here
	// starts it by hand.
	Told bool `json:"Told,omitempty"`
	// Email sends the standard email about the record that Creates makes, such
	// as a question to a customer. Without an address nothing is made either.
	Email bool `json:"Email,omitempty"`
	// Without holds the action back while a record of another list, in this view,
	// refers to the same one, such as a customer who was asked something lately.
	// Of names the link to look at instead of the record itself.
	Without map[string]string `json:"Without,omitempty"`
	Of      string            `json:"Of,omitempty"`
	// Forgets erases what the record says about a person.
	Forgets *Forgets `json:"Forgets,omitempty"`
}

// SomeAmount names inputs that cannot all be zero, and says so in words. With
// While that holds as long as this field of the record is above zero.
type SomeAmount struct {
	Of      []string
	While   string `json:"While,omitempty"`
	Refusal string
}

// watched tells that it matters who runs the action, so nothing does it alone.
func (d Action) watched() bool { return d.DifferentFrom != "" || d.Above != nil || d.Limit != nil }

func (a *Engine) caption(d Action, name string) string {
	if d.Label != "" {
		return d.Label
	}
	return a.word(strings.ReplaceAll(name, "_", " "))
}

// heading is the caption as the text of a button or a menu.
func (a *Engine) heading(d Action, name string) string {
	if d.Label != "" {
		return d.Label
	}
	return a.word(name)
}
func (d Action) signal(name string) string {
	if d.Event != "" {
		return d.Event
	}
	return name
}

type Job struct {
	Run                   int
	Action, Status, Error string
	ID, Attempts          int
	Due                   time.Time
}

func (a *Engine) blockedBy(name string, x Row) string {
	if d := a.config.Actions[name]; d.Told && a.main().echo == "" {
		return "This happens by itself when the other company does it."
	}
	if why := a.notTheirs(a.config.Actions[name], x); why != "" {
		return why
	}
	if d := a.config.Actions[name]; d.DifferentFrom != "" {
		source := a
		if a.root != nil {
			source = a.root
		}
		field := source.resource(d.Resource).field(d.DifferentFrom)
		record := source.state.find(d.Resource, num(x["id"]))
		if field == nil || record == nil || a.actor.User <= 0 || num(record[field.Key]) == a.actor.User {
			return "A different user must perform this action."
		}
	}
	if d := a.config.Actions[name]; d.Above != nil {
		if why := a.notAbove(d, x); why != "" {
			return why
		}
	}
	if d := a.config.Actions[name]; d.Limit != nil {
		if why := a.aboveLimit(d, x); why != "" {
			return why
		}
	}
	if a.policy != nil {
		if gate, ok := a.policy.Gates[name]; ok {
			route := a.config.Actions[name].Resource
			if gate.Inside && !a.belongsTo(route, x) || !a.eligible(Action{Resource: route, Scope: gate.Scope}, x) {
				return gate.Explanation
			}
			if f := a.writer().resource(route).field(gate.Person); f != nil && (a.actor.User <= 0 || num(x[f.Key]) != a.actor.User) {
				return gate.Explanation
			}
		}
	}
	return ""
}
func (a *Engine) eligible(d Action, x Row) bool {
	if x == nil {
		return false
	}
	r := a.resource(d.Resource)
	row := r.project(x, false)
	for key, want := range d.Require {
		if row[key] != want {
			return false
		}
	}
	return len((&view{a: a}).holding([]Row{row}, d.Resource, d.Scope)) > 0
}

// refusalOf names the first condition of an action that a record does not meet,
// in the words of the screen. It stays vague about what the caller cannot see.
func (a *Engine) refusalOf(d Action, x Row) string {
	r, v := a.resource(d.Resource), &view{a: a}
	row := r.project(x, false)
	var f *Field
	for _, key := range sortedKeys(d.Require) {
		if row[key] != d.Require[key] && f == nil {
			f = r.field(key)
		}
	}
	for _, rule := range a.config.Views[d.Resource][d.Scope] {
		if f == nil && len(v.scopeRule([]Row{row}, rule)) == 0 {
			f = r.field(rule.Field)
		}
	}
	if f != nil && d.Refusals[f.Name] != "" {
		return d.Refusals[f.Name]
	}
	if d.Refusal != "" {
		return d.Refusal
	}
	if f != nil {
		return "Not possible while " + strings.ToLower(f.Label) + " is " + cmp.Or(v.cell(*f, row), a.say("empty")) + "."
	}
	return "This is not possible for the record as it is now."
}

func (a *Engine) actionSchema(d Action) Row {
	id := Row{"type": "integer", "minimum": 1}
	props := Row{"id": id, "version": id}
	required := []string{"id", "version"}
	for _, name := range d.Inputs {
		f := *a.input(d, name)
		f.Optional = a.clears(d, name)
		props[name] = f.schema()
		a.markRetired("field:"+f.Name, props[name].(Row))
		if !slices.Contains(d.Optional, name) {
			required = append(required, name)
		}
		if name == d.Self && a.policy != nil {
			props[name].(Row)["const"] = a.actor.User
		}
	}
	if d.Event != "" {
		props["message"] = Row{"type": "string", "minLength": 1, "maxLength": 4000}
		required = append(required, "message")
	}
	source := a
	if a.root != nil {
		source = a.root
	}
	for _, rule := range d.lineRules() {
		into, key := source.resource(rule.Into), source.lineKey(rule)
		fields := Row{key: Row{"type": "integer", "minimum": 1, "description": "Identifies a line in " + rule.Each + " of this record."}}
		needs := []string{key}
		for _, k := range rule.Inputs {
			f := *into.field(k)
			f.Default = nil
			fields[k] = f.schema()
			a.markRetired("field:"+f.Name, fields[k].(Row))
			if !f.Optional {
				needs = append(needs, k)
			}
		}
		props[rule.Into] = Row{"type": "array", "maxItems": a.config.Lines[rule.Into].limit(), "items": schema(fields, needs...),
			"description": "The lines to include. Leave it out to accept every suggested value. A line you do not name is not included."}
	}
	if t := d.Attach; t.asks() {
		props[t.Each] = Row{"type": "array", "minItems": 1, "maxItems": mostAttached, "items": id, "description": t.about()}
		if t.Suggest == "" {
			required = append(required, t.Each)
		}
	}
	return schema(props, required...)
}

// clears tells whether an action can empty one of the fields of its record.
func (a *Engine) clears(d Action, name string) bool {
	f := a.input(d, name)
	return d.Creates == nil && f != nil && f.Optional && slices.Contains(d.Optional, name)
}

// keeps tells whether an input keeps the value of its record when nobody gives
// one. The default of its field is for new records.
func (d Action) keeps(name string) bool {
	return d.Creates == nil && d.Suggest[name] == nil && slices.Contains(d.Optional, name)
}

func (a *Engine) actionValues(d Action, x, in Row) (Row, error) {
	expected := 2 + len(d.Inputs)
	for _, k := range d.Optional {
		if _, given := in[k]; !given {
			expected--
		}
	}
	if len(in) != expected {
		return nil, fmt.Errorf("expected id, version and %v", d.Inputs)
	}
	r := a.resource(d.Resource)
	values := Row{r.prefix() + "_version": x["version"]}
	for _, k := range d.Inputs {
		f := *a.input(d, k)
		f.Optional = false
		v, given := in[k]
		if !given && slices.Contains(d.Optional, k) {
			if v = nil; d.Assumes && d.Suggest[k] != nil {
				v = a.suggest(d, k, x)
			}
			if v == nil {
				continue
			}
		}
		if k == d.Self && a.policy != nil && v != float64(a.actor.User) {
			return nil, forbidden
		}
		if v == unanswered {
			values[k] = v
			continue
		}
		if v == nil && a.clears(d, k) {
			values[k] = nil
			continue
		}
		if v == nil || !f.check(v) {
			if _, number := v.(float64); number && f.Refusal != "" {
				return nil, errors.New(f.Refusal)
			}
			return nil, fmt.Errorf("invalid %s%s", k, f.because(v))
		}
		if f.Ref != "" && a.state.find(f.Ref, num(v)) == nil {
			return nil, forbidden
		}
		if list, limited := a.chosen(d, k, x); limited && !slices.ContainsFunc(list, func(c Row) bool { return c["id"] == v }) {
			return nil, fmt.Errorf("%s does not fit this record", f.Label)
		}
		values[k] = v
	}
	above := func(v any) bool { n, ok := v.(float64); return ok && n > 0 }
	if d.Amount != nil && (d.Amount.While == "" || above(x[r.field(d.Amount.While).Key])) && !slices.ContainsFunc(d.Amount.Of, func(k string) bool { return above(values[k]) }) {
		return nil, errors.New(d.Amount.Refusal)
	}
	return values, nil
}
func (a *Engine) runAction(name string, in Row, editor bool) (Row, error) {
	observer := a
	if a.root != nil {
		observer = a.root
	}
	if a.permits(name, true, editor) {
		observer.lastOperation = "action:" + name
	}
	return a.act(name, in, editor, nil)
}

// act runs an action. With a trial it works on that copy of the workspace and
// saves nothing.
func (a *Engine) act(name string, in Row, editor bool, trial *State) (Row, error) {
	d, ok := a.config.Actions[name]
	if !ok || !a.permits(name, true, editor) {
		return nil, forbidden
	}
	id := num(in["id"])
	if id <= 0 || in["id"] != float64(id) {
		return nil, missing
	}
	x := a.state.find(d.Resource, id)
	if x == nil {
		return nil, missing
	}
	if why := a.blockedBy(name, x); why != "" {
		return nil, refused{forbidden, why}
	}
	if x["version"] != in["version"] {
		return nil, conflict
	}
	if why := a.unavailable(name, x, editor); why != "" {
		return nil, refused{conflict, why}
	}
	if d.Event != "" {
		if trial != nil {
			return nil, fmt.Errorf("a message has no preview")
		}
		if len(in) != 3 {
			return nil, fmt.Errorf("expected id, version and message")
		}
		return a.appendEvent(name, d, id, argString(in, "message"), editor)
	}
	in, picks, e := a.pickLines(d, x, in)
	if e != nil {
		return nil, e
	}
	in, attached, e := a.pickAttached(d, x, in)
	if e != nil {
		return nil, e
	}
	if trial != nil {
		if in, e = a.assume(d, in); e != nil {
			return nil, e
		}
	}
	values, e := a.actionValues(d, x, in)
	if e != nil {
		return nil, e
	}
	r := a.resource(d.Resource)
	if e := a.compute(d, r, x, values); e != nil {
		return nil, e
	}
	var inputs Row
	if d.Creates != nil {
		inputs = Row{}
		for _, k := range d.Inputs {
			if v, given := values[k]; given {
				inputs[k] = v
				delete(values, k)
			}
		}
	}
	for k, v := range a.effects(d, x) {
		values[k] = v
	}
	root := a
	if a.root != nil {
		root = a.root
	}
	receipt := &actionReceipt{name, id}
	full := *root.resource(d.Resource)
	execute := func(state *State, _ Row) (Row, error) {
		if err := a.writer().renew(state, full, id, d.Again); err != nil {
			return nil, err
		}
		if now := state.find(d.Resource, id); len(d.Again) > 0 {
			if !a.writer().eligible(d, now) {
				return nil, refused{conflict, a.writer().refusalOf(d, now)}
			}
			values = maps.Clone(values)
			values[full.prefix()+"_version"] = now["version"]
		}
		updated, err := a.writer().applyOperation(state, full, id, values, true, name)
		if err != nil {
			return nil, err
		}
		later := d.Attach != nil && d.Attach.Detach
		if !later {
			if err = a.writer().attach(state, d, name, id, attached); err != nil {
				return nil, err
			}
		}
		if d.Creates != nil {
			before, err := a.writer().createFirst(state, d.Creates, &full, updated, inputs)
			if err != nil {
				return nil, err
			}
			made, err := a.writer().create(state, d.Creates, &full, updated, before, inputs, picks)
			if err != nil {
				return nil, err
			}
			// A repeated submission must meet a newer version.
			root.touch(full, updated)
			if made != nil {
				before[d.Creates.Create] = num(made["id"])
			}
			updated = state.find(d.Resource, id)
			state.made = before
			if trial == nil {
				defer func() { state.made = nil }()
			}
		}
		// A step that a person takes counts as much as what they write, as long
		// as the record is open for what is missing.
		if a.writer().editable(full, x) {
			if err = a.writer().needsOwn(state, full, a.main().state.find(d.Resource, id), updated, Row{}); err != nil {
				return nil, err
			}
		}
		if err = a.writer().trigger(state, full, nil, updated, name); err != nil {
			return nil, err
		}
		if d.Email {
			if err = a.emailMade(state, d.Creates.Create, state.made[d.Creates.Create]); err != nil {
				return nil, err
			}
		}
		if err = a.writer().booksOffline(state, name, id); err != nil {
			return nil, err
		}
		if later {
			// The steps can still work with the records that come loose.
			if err = a.writer().attach(state, d, name, id, attached); err != nil {
				return nil, err
			}
			updated = state.find(d.Resource, id)
		}
		// The date moves on as well when a person is ahead of the schedule.
		if moved, err := a.writer().moveOn(state, name, id); err != nil {
			return nil, err
		} else if moved {
			updated = state.find(d.Resource, id)
		}
		if root.also != nil {
			if err = root.also(state); err != nil {
				return nil, err
			}
		}
		if d.Forgets != nil {
			c, err := a.writer().erase(state, d.Resource, id, d.Forgets)
			if err != nil {
				return nil, err
			}
			if trial == nil {
				state.pendingCleanup = c
			}
			updated = state.find(d.Resource, id)
		}
		a.ran(state, *r, id, name)
		return updated, nil
	}
	if trial != nil {
		_, e = execute(trial, nil)
		return nil, e
	}
	if root.also == nil && !d.Email && root.actionPlan(name, values).Mode == "row" {
		return a.rowDecision(full, id, receipt, execute)
	}
	state := root.state.clone()
	state.receipt = receipt
	updated, e := execute(&state, nil)
	if e != nil {
		return nil, e
	}
	if e = root.commit(state); e != nil {
		return nil, e
	}
	return a.projection(*r, r.project(updated, editor), editor, false), nil
}

// The effects and the terminal job status commit together. No external side effects.
func (a *Engine) startJobs() {
	a.announce()
	active := len(a.state.Jobs) > 0 || a.version != 0
	for _, flow := range a.config.Workflows {
		for _, step := range flow.Steps {
			active = active || step.After > 0
		}
	}
	for _, d := range a.config.Actions {
		active = active || d.After != ""
	}
	if !active {
		return
	}
	a.stop = make(chan struct{})
	a.stopped = make(chan struct{})
	go func() {
		defer close(a.stopped)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		lastMaintenance := int64(-1)
		for {
			select {
			case <-a.stop:
				return
			case now := <-t.C:
				steady(func() error { return a.tick(now) })
				if a.db != nil && now.Unix()%5 == 0 {
					steady(func() error { a.backgroundEvaluations(); return nil })
				}
				if a.db != nil && now.Unix()/60 != lastMaintenance {
					lastMaintenance = now.Unix() / 60
					steady(func() error { return a.maintain(now) })
				}
			}
		}
	}()
}
func (a *Engine) tick(now time.Time) error {
	release, e := a.acquire(true)
	if e != nil {
		return e
	}
	due := slices.ContainsFunc(a.state.Jobs, func(j Job) bool { return j.Status == "pending" && !now.Before(j.Due) })
	release()
	if !due {
		return nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal = "worker"
	a.origin = "timer"
	if len(a.state.Jobs) == 0 {
		return nil
	}
	for i, j := range a.state.Jobs {
		if j.Status != "pending" || now.Before(j.Due) {
			continue
		}
		started := time.Now()
		a.origin = fmt.Sprintf("timer %s · run %d", j.Action, j.Run)
		d, ok := a.config.Actions[j.Action]
		s := a.state.clone()
		j.Attempts++
		if !ok || d.watched() || d.Extension != nil || d.After != "" || d.Event != "" || len(d.Inputs) != 0 || !a.validTimer(&s, j) {
			j.Status = "failed"
			j.Error = "scheduled action unavailable or workflow definition changed"
		} else if x := s.find(d.Resource, j.ID); a.held(d.Resource, x) || !a.eligible(d, x) {
			j.Status = "skipped"
		} else {
			r := a.resource(d.Resource)
			values := Row{r.prefix() + "_version": x["version"]}
			for k, v := range a.effects(d, x) {
				values[k] = v
			}
			_, err := a.applyOperation(&s, *r, j.ID, values, j.Run == 0 || j.Run > 0 && strings.HasPrefix(s.Runs[j.Run-1].Name, "after/"), j.Action)
			if err == nil && j.Run != 0 {
				run := s.Runs[j.Run-1]
				run.History = append(run.History, "completed "+j.Action)
				err = a.advance(&s, &run, now)
				s.Runs[j.Run-1] = run
			}
			if err == nil {
				if err = a.settle(&s, false, false); err == nil {
					a.refreshLinks(&s, false)
					err = a.validate(s)
				}
			}
			if err != nil {
				s = a.state.clone()
				j.Error = err.Error()
				if j.Attempts >= 4 {
					j.Status = "failed"
				} else {
					j.Due = now.Add(time.Second << j.Attempts)
				}
			} else {
				j.Status = "done"
				j.Error = ""
			}
		}
		if j.Run > 0 && j.Run <= len(s.Runs) && (j.Status == "failed" || j.Status == "skipped") {
			s.Runs[j.Run-1].Status = j.Status
			s.Runs[j.Run-1].Updated = now
			s.Runs[j.Run-1].Waiting = ""
		}
		s.Jobs[i] = j
		if err := a.commit(s); err != nil {
			return err
		}
		outcome := "ok"
		if j.Status == "failed" || j.Status == "pending" {
			outcome = "job_" + j.Status
		}
		a.sendObservation(Observation{sample: sample{time.Now().UTC(), "worker", "action:" + j.Action, "timer", 200, time.Since(started).Microseconds(), a.version}, Revision: a.state.Revision, Release: a.releaseName(), Outcome: outcome})
	}
	return nil
}
func (a *Engine) describe(editor bool) []Row {
	out := []Row{}
	for k, d := range a.config.Reports {
		if a.permits(k, false, editor) {
			conditions := Row{}
			for key, c := range d.Collections {
				if c.Scope != "" {
					conditions[key] = a.config.Views[c.Resource][c.Scope]
				}
			}
			out = append(out, Row{"conditions": conditions, "kind": "report", "name": k, "path": "/api/reports/" + k, "tool": "report_" + k, "description": d.Description, "input": schema(Row{"period": Row{"type": "string", "description": "all, current, a month such as 2026-11, a quarter such as 2026-Q4, a year such as 2026, or two days such as 2026-11-01..2026-11-15"}}), "definition": d})
		}
	}
	for k, d := range a.config.Actions {
		if a.permits(k, true, editor) {
			out = append(out, Row{"kind": "action", "label": a.caption(d, k), "name": k, "path": "/api/actions/" + k, "batch": d.Batch, "attaches": d.Attach, "tool": "act_" + k, "description": d.Description, "input": a.actionSchema(d), "resource": d.Resource, "requires": d.Require, "creates": d.Creates, "choices": d.Choices, "scope": d.Scope, "effects": d.Set, "extension": d.Extension, "percent": d.Percent, "differentFrom": d.DifferentFrom, "above": d.Above, "limit": d.Limit, "event": d.Event, "after": d.After, "delaySeconds": d.Delay, "self": d.Self, "conditions": a.config.Views[d.Resource][d.Scope]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["path"].(string) < out[j]["path"].(string) })
	return out
}
func (a *Engine) searchOperations(editor bool, q string) []Row {
	found := []Row{}
	linked := map[string]bool{}
	for _, topic := range a.topics(q) {
		linked[topic.Tool] = true
	}
	for _, x := range a.describe(editor) {
		if a.operationAlias(x, q) || linked[x["tool"].(string)] || termMatch(fmt.Sprint(x["name"], " ", x["description"]), q) {
			found = append(found, x)
		}
	}
	return found
}
func (a *Engine) operationTools(editor bool) []Row {
	var tools []Row
	for _, x := range a.describe(editor) {
		tools = append(tools, tool(x["tool"].(string), x["description"].(string), x["input"].(Row)))
	}
	if len(tools) > 0 {
		tools = append(tools, tool("describe_operations", "Discover available metrics, collections, actions and requirements.", schema(Row{})))
	}
	return tools
}
func (a *Engine) describeOperations(paths Row, editor bool) {
	for _, x := range a.describe(editor) {
		op := Row{"operationId": x["tool"], "description": x["description"], "responses": Row{"200": Row{"description": "Result"}}}
		a.markRetired(x["kind"].(string)+":"+x["name"].(string), op)
		method := "get"
		if x["kind"] == "action" {
			method = "post"
			op["requestBody"] = Row{"required": true, "content": Row{"application/json": Row{"schema": x["input"]}}}
		} else {
			op["parameters"] = []Row{{"in": "query", "name": "period", "schema": Row{"type": "string"}}}
		}
		paths[x["path"].(string)] = Row{method: op}
	}
}
func (a *Engine) handleOperations(w http.ResponseWriter, r *http.Request, editor bool) bool {
	path := r.URL.Path
	if editor && a.reviewHTTP(w, r) {
		return true
	}
	if path == "/api/capabilities" && r.Method == "GET" && (editor || a.policy != nil) {
		q := r.URL.Query()
		v, e := a.capabilities(q.Get("resource"), parseID(q.Get("id")), editor)
		result(w, v, e)
		return true
	}
	if path == "/api/operations" && r.Method == "GET" {
		reply(w, a.describe(editor))
		return true
	}
	if path == "/api/jobs" && r.Method == "GET" && editor && a.resource("jobs") == nil {
		reply(w, a.state.Jobs)
		return true
	}
	if strings.HasPrefix(path, "/api/reports/") && r.Method == "GET" {
		v, e := a.runReport(strings.TrimPrefix(path, "/api/reports/"), r.URL.Query().Get("period"), editor)
		result(w, v, e)
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/api/statements/"); ok && r.Method == "GET" {
		name, id, _ := strings.Cut(rest, "/")
		v, e := a.statement(name, parseID(id), r.URL.Query().Get("period"), editor, parseID(r.URL.Query().Get("newest")))
		result(w, v, e)
		return true
	}
	if rest, ok := strings.CutPrefix(path, "/api/suggestions/"); ok && r.Method == "GET" {
		name, id, _ := strings.Cut(rest, "/")
		v, e := a.suggestionsFor(name, parseID(id), editor)
		result(w, v, e)
		return true
	}
	if name, ok := strings.CutPrefix(path, "/api/suggestions/"); ok && r.Method == "POST" && strings.HasSuffix(name, "/follow") {
		var in, out Row
		var e error
		form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
		if form {
			if e = r.ParseForm(); e == nil {
				in = Row{"rows": pickedRows(r.PostForm["_rows"])}
			}
		} else {
			in, e = parse(r)
		}
		if e == nil {
			out, e = a.followRules(strings.TrimSuffix(name, "/follow"), in["rows"], false, editor)
		}
		if e == nil && form && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, out, e)
		return true
	}
	if name, ok := strings.CutPrefix(path, "/api/numbers/"); ok && r.Method == "GET" {
		q := r.URL.Query()
		if from := q.Get("reach"); from != "" {
			by, id := reachPath(from)
			v, e := a.numberReach(name, by, id)
			result(w, v, e)
			return true
		}
		if id := parseID(q.Get("id")); id > 0 {
			follow := a.numberHistory
			if q.Get("trail") != "" {
				follow = a.numberTrail
			}
			v, e := follow(name, id)
			result(w, v, e)
			return true
		}
		v, e := a.numbersFor(name, parseID(q.Get("item")), parseID(q.Get("place")), q.Get("with"), q.Get("way"), q.Get("among"), quantityOf(q.Get("quantity")))
		result(w, v, e)
		return true
	}
	if path == "/api/codes" && r.Method == "GET" {
		result(w, a.scanned(r.URL.Query().Get("code")), nil)
		return true
	}
	if a.figuresHTTP(w, r, editor) {
		return true
	}
	if kind, name, ok := planningPath(path); ok && r.Method == "GET" {
		q := r.URL.Query()
		v, e := a.planning(kind, name, parseID(q.Get("id")), parseID(q.Get("days")), quantityOf(q.Get("quantity")))
		result(w, v, e)
		return true
	}
	if !strings.HasPrefix(path, "/api/actions/") || r.Method != "POST" {
		return false
	}
	name, preview := strings.CutSuffix(strings.TrimPrefix(path, "/api/actions/"), "/preview")
	name, each := strings.CutSuffix(name, "/each")
	d, ok := a.config.Actions[name]
	if !ok || !a.permits(name, true, editor) {
		result(w, nil, forbidden)
		return true
	}
	var in Row
	var err error
	form := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
	if form {
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		in = Row{}
		if each {
			in["rows"] = pickedRows(r.PostForm["_rows"])
			r.PostForm.Del("_rows")
		} else if len(d.lineRules()) != 0 {
			root := a
			if a.root != nil {
				root = a.root
			}
			lines, _, e := root.lineValues(root.resource(d.Creates.Create), r.PostForm)
			if e != nil {
				result(w, nil, e)
				return true
			}
			in = lines
		}
		if t := d.Attach; t != nil && !each && r.PostForm.Has(t.Each) {
			list := []any{}
			for _, v := range r.PostForm[t.Each] {
				if v != "" {
					list = append(list, float64(parseID(v)))
				}
			}
			in[t.Each] = list
			r.PostForm.Del(t.Each)
		}
		for _, k := range d.Optional {
			if r.PostForm.Has(k) && strings.TrimSpace(r.PostForm.Get(k)) == "" {
				r.PostForm.Del(k)
				// The form showed the value it has, and somebody emptied it.
				if (d.Suggest[k] == "$"+k || d.Assumes) && !preview && a.clears(d, k) {
					in[k] = nil
				}
			}
		}
		for k, v := range r.PostForm {
			if len(v) != 1 || k != "id" && k != "version" && !(d.Event != "" && k == "message") && !slices.Contains(d.Inputs, k) {
				http.Error(w, "Unexpected input", 422)
				return true
			}
			if preview && v[0] == "" {
				continue
			}
			f := a.input(d, k)
			if k == "message" || f != nil && (f.Type == "string" || f.Type == "date") {
				in[k] = v[0]
			} else {
				var value any
				if json.Unmarshal([]byte(v[0]), &value) != nil {
					// Say which field it is, as for a value that does not fit.
					said := "Invalid input"
					if f != nil {
						said = "invalid " + k + f.because(v[0])
					}
					http.Error(w, said, 422)
					return true
				}
				in[k] = value
			}
		}
	} else {
		in, err = parse(r)
	}
	if preview {
		var shown Row
		if err == nil {
			shown, err = a.previewAction(name, in, editor)
		}
		result(w, shown, err)
		return true
	}
	var out Row
	if err == nil && each {
		out, err = a.runEach(name, in, editor)
	} else if err == nil {
		out, err = a.runAction(name, in, editor)
	}
	if err == nil && form && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), 303)
		return true
	}
	result(w, out, err)
	return true
}

func (a *Engine) registeredTool(tool string) bool {
	for name := range a.config.Actions {
		if tool == "act_"+name {
			return true
		}
	}
	for name := range a.config.Reports {
		if tool == "report_"+name {
			return true
		}
	}
	return false
}

func (a *Engine) unavailable(name string, x Row, editor bool) string {
	d, ok := a.config.Actions[name]
	if !ok || !a.permits(name, true, editor) {
		return "Not available for this role or subscription."
	}
	if c := a.config.Rollup; c != nil && c.Child == d.Resource && c.Phase != nil && c.Phase.Pending != "" && x[c.Phase.Marker] == c.Phase.Pending {
		for key, value := range d.Set {
			if f := a.resource(d.Resource).field(key); f != nil && f.Key == c.Done && value == true {
				return "Accept the assignment before completing it."
			}
		}
	}
	if a.held(d.Resource, x) {
		return "On hold until the parent returns to the matching phase."
	}
	if reason := a.blockedBy(name, x); reason != "" {
		return reason
	}
	if !a.eligible(d, x) {
		return a.refusalOf(d, x)
	}
	if len(d.Without) > 0 && !a.main().linkedAs(Routine{Resource: d.Resource, Of: d.Of, Without: d.Without}, x) {
		return cmp.Or(d.Refusal, "This was done lately.")
	}
	for _, k := range d.Inputs {
		if list, limited := a.chosen(d, k, x); limited && len(list) == 0 && !slices.Contains(d.Optional, k) {
			return "There is no " + strings.ToLower(a.input(d, k).Label) + " to choose."
		}
	}
	if d.Creates != nil {
		root := a
		if a.root != nil {
			root = a.root
		}
		// Rules that take over open records share a document. One of them is enough.
		taken, left := 0, ""
		for _, rule := range d.Creates.Lines {
			// A number that nobody bought can be called back too.
			if rule.Link == "" || rule.Rest != "" || rule.Trail != nil && rule.Each != root.config.Traces[rule.Trail.Of].Numbers.Resource {
				continue
			}
			empty := len(root.lineRecords(&root.state, record{root.resource(d.Resource), x}, rule, nil, root.planned(d, x, nil))) == 0
			reason := "There are no " + strings.ToLower(a.word(rule.Each)) + " to include."
			switch {
			case empty && rule.Marks == "":
				return reason
			case empty && left == "":
				left = reason
			case !empty && rule.Marks != "":
				taken++
			}
		}
		if taken == 0 && left != "" && !d.Creates.Filled {
			return left
		}
	}
	return ""
}
