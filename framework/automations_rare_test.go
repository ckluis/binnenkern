package binnenkern

import (
	"strings"
	"testing"
	"time"
)

// rulingApp has rules on tasks of a firm, made by hand.
func rulingApp() *Engine {
	a := &Engine{opt: Options{Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}, model: []Resource{
		rough("users", "usr", "name"), rough("firms", "frm", "name", "secret?", "born:date?", "usr_fk>users?"),
		rough("tasks", "tsk", "name", "code?", "due:date?", "frm_fk>firms?", "usr_fk>users?", "gone_fk>nothing?"),
		rough("rules", "rul", "name", "on:boolean", "rule", "usr_fk>users?", "since:date?"),
		rough("runs", "run", "rul_fk>rules", "about?", "state=Waiting,Done,Skipped,Failed,Paused", "at", "through?", "detail?", "usr_fk>users?", "until?", "left?"),
	}, config: Config{IdentityResource: "users", Policies: map[string]Policy{"clerk": {Shared: []string{"tasks"}}, "guard": {Shared: []string{"firms"}}},
		Automations: &Automations{Rules: AutomationRules{Resource: "rules", Name: "rul_name", On: "rul_on", Rule: "rul_rule", Person: "rul_usr_fk", Since: "rul_since"},
			Runs:      AutomationRuns{Resource: "runs", Rule: "run_rul_fk", About: "run_about", Status: "run_state", At: "run_at", Through: "run_through", Detail: "run_detail", By: "run_usr_fk", Until: "run_until", Left: "run_left"},
			Resources: []string{"tasks"}, Codes: []string{"tsk_code"}}}}
	a.resource("runs").field("run_about").Any = true
	return a
}

// What automations need and cannot have is found before the server starts.
func TestAutomationsAreChecked(t *testing.T) {
	if e := rulingApp().checkAutomations(); e != nil {
		t.Fatal(e)
	}
	a := rulingApp()
	if a.config.Automations = nil; a.checkAutomations() != nil {
		t.Fatal("an application needs no automations")
	}
	// Without waiting and without buttons there is one state less.
	a = rulingApp()
	c := a.config.Automations
	c.Runs.By, c.Runs.Until, c.Runs.Left, a.resource("runs").field("run_state").Enum = "", "", "", automationStates
	if e := a.checkAutomations(); e != nil {
		t.Fatal(e)
	}
	for name, spoil := range map[string]func(a *Engine, c *Automations){
		"no people":               func(a *Engine, _ *Automations) { a.config.IdentityResource = "" },
		"no list of rules":        func(_ *Engine, c *Automations) { c.Rules.Resource = "gone" },
		"a rule that is no text":  func(_ *Engine, c *Automations) { c.Rules.Rule = "rul_on" },
		"runs of something else":  func(_ *Engine, c *Automations) { c.Runs.Rule = "run_usr_fk" },
		"a button for a rule":     func(_ *Engine, c *Automations) { c.Runs.By = "run_rul_fk" },
		"an end and no steps":     func(_ *Engine, c *Automations) { c.Runs.Left = "" },
		"steps and no end":        func(_ *Engine, c *Automations) { c.Runs.Until = "" },
		"waiting without a state": func(a *Engine, _ *Automations) { a.resource("runs").field("run_state").Enum = automationStates },
		"a state too many":        func(a *Engine, c *Automations) { c.Runs.Until, c.Runs.Left = "", "" },
		"a code nobody has":       func(_ *Engine, c *Automations) { c.Codes = []string{"tsk_gone"} },
		"a code that is a day":    func(_ *Engine, c *Automations) { c.Codes = []string{"tsk_due"} },
		"a code about a person": func(a *Engine, _ *Automations) {
			a.resource("tasks").field("tsk_code").Privacy = &DataPolicy{Class: "text"}
		},
		"a private code":     func(a *Engine, _ *Automations) { a.resource("tasks").field("tsk_code").Private = true },
		"records it has not": func(_ *Engine, c *Automations) { c.Resources = []string{"gone"} },
	} {
		a := rulingApp()
		if spoil(a, a.config.Automations); a.checkAutomations() == nil {
			t.Error(name, "is taken")
		}
	}
}

func TestButtonsAreProved(t *testing.T) {
	button := func(label string, roles ...string) automation {
		return automation{Of: "tasks", When: automationWhen{Kind: "button", Label: label, Roles: roles}, Then: []automationStep{{Do: "set", Values: Row{"tsk_name": "x"}}}}
	}
	for _, x := range []struct {
		x    automation
		want string
	}{
		{button("Call back", "clerk", "admin"), ""}, {button(strings.Repeat("é", 30), "clerk"), ""}, {button(strings.Repeat("é", 31), "clerk"), "up to 30"}, {button("", "clerk"), "up to 30"}, {button("Call  back", "clerk"), "up to 30"},
		{button("Call back"), "who gets"}, {button("Call back", "guard"), "does not see"}, {button("Call back", "nobody"), "does not see"},
	} {
		if e := rulingApp().proveAutomation(x.x); (e == nil) != (x.want == "") || e != nil && !strings.Contains(e.Error(), x.want) {
			t.Errorf("%+v: %v", x.x.When, e)
		}
	}
	a := rulingApp()
	if a.config.Automations.Runs.By = ""; a.proveAutomation(button("Call back", "clerk")) == nil {
		t.Error("a button without somebody who presses it")
	}
}

func TestConditionsLookAtWhatIsThere(t *testing.T) {
	a := rulingApp()
	tasks := a.resource("tasks")
	for name, want := range map[string]bool{"tsk_frm_fk": true, "tsk_usr_fk": false, "tsk_gone_fk": false, "tsk_name": false, "tsk_nothing": false} {
		if got := a.looksThrough(tasks.fieldOrNil(name)); got != want {
			t.Errorf("%s: %v", name, got)
		}
	}
	several := *tasks.field("tsk_frm_fk")
	if several.Many = "firms"; a.looksThrough(&several) {
		t.Error("looks through several at once")
	}
	s := &State{Rows: map[string][]Row{"firms": {{"id": 1.0, "name": "Harbor"}}}}
	through := automation{If: []automationTest{{Field: "tsk_frm_fk.frm_name", Op: "eq", Values: []string{"Harbor"}}}}
	for _, x := range []struct {
		s    *State
		row  Row
		want bool
	}{{s, Row{"frm_fk": 1.0}, true}, {s, Row{"frm_fk": 9.0}, false}, {s, Row{}, false}, {nil, Row{"frm_fk": 1.0}, false}, {s, nil, false}} {
		if got := a.meets(x.s, tasks, through, x.row); got != x.want {
			t.Errorf("%v: %v", x.row, got)
		}
	}
	if a.meets(s, tasks, automation{If: []automationTest{{Field: "tsk_nothing", Op: "missing"}}}, Row{}) {
		t.Error("a field that is not there fits")
	}
	// Only what a rule can see counts as a change.
	tasks.field("tsk_code").Private = true
	before := Row{"id": 1.0, "version": 1.0, "name": "Pump", "code": "a"}
	for _, x := range []struct {
		after Row
		want  bool
	}{{Row{"id": 1.0, "version": 2.0, "name": "Pump", "code": "a"}, false}, {Row{"id": 1.0, "version": 2.0, "name": "Pump", "code": "b"}, false}, {Row{"id": 1.0, "version": 2.0, "name": "Tap", "code": "a"}, true}} {
		if got := moved(tasks, before, x.after); got != x.want {
			t.Errorf("%v: %v", x.after, got)
		}
		if got := a.starts(s, tasks, automation{When: automationWhen{Kind: "any"}}, before, x.after); got != x.want {
			t.Errorf("starts with %v: %v", x.after, got)
		}
	}
	if a.starts(s, tasks, automation{When: automationWhen{Kind: "any"}}, nil, before) {
		t.Error("a new record is no change")
	}
}

// A word in a template shows only what the reader may know.
func TestBlanksOfATemplate(t *testing.T) {
	a := rulingApp()
	a.state = State{Rows: map[string][]Row{"users": {{"id": 1.0, "name": "Ada"}}, "firms": {{"id": 1.0, "name": "Harbor", "secret": "4711", "born": "2026-01-31", "usr_fk": 1.0}}, "tasks": {{"id": 1.0, "name": " Fix \n the pump ", "code": "[masked]", "frm_fk": 1.0}, {"id": 2.0, "name": "Loose"}}}}
	read := func(path, about string) string { return a.blankValue(path, about) }
	for _, x := range [][3]string{
		{"tasks.tsk_name", "tasks/1", "Fix the pump"}, {"tasks.tsk_frm_fk.frm_name", "tasks/1", "Harbor"}, {"tasks.tsk_frm_fk.frm_secret", "tasks/1", "4711"}, {"tasks.tsk_frm_fk", "tasks/1", "Firm #1"},
		{"tasks.tsk_code", "tasks/1", ""}, {"tasks.tsk_nothing", "tasks/1", ""}, {"tasks.tsk_frm_fk.frm_name", "tasks/2", ""}, {"tasks.tsk_name", "firms/1", ""}, {"tasks.tsk_name", "", ""}, {"tasks.tsk_name", "tasks/9", ""}, {"@about", "tasks/9", ""}, {"@about", "firms/1", "Firm #1"}, {"tasks", "tasks/2", "Task #2"},
	} {
		if got := read(x[0], x[1]); got != x[2] {
			t.Errorf("%s of %s: %q", x[0], x[1], got)
		}
	}
	if day := read("tasks.tsk_frm_fk.frm_born", "tasks/1"); !strings.Contains(day, "31") || !strings.Contains(day, "2026") || day == "2026-01-31" {
		t.Error(day)
	}
	secret := a.resource("firms").field("frm_secret")
	for name, hide := range map[string]func(){"private": func() { secret.Private, secret.Privacy = true, nil }, "personal": func() { secret.Private, secret.Privacy = false, &DataPolicy{Class: "personal"} }} {
		if hide(); read("tasks.tsk_frm_fk.frm_secret", "tasks/1") != "" {
			t.Error("shows something", name)
		}
	}
}
