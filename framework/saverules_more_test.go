package binnenkern

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// strictDesk is the bureau with rules for saving, for its administrator.
func strictDesk(t *testing.T) desk {
	t.Helper()
	a, e := Open(Options{Dir: strict(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	return desk{t, a}
}

func TestSaveRuleLimits(t *testing.T) {
	d := strictDesk(t)
	rule := func(say, outside string, conditions int) string {
		one := `{"field":"job_note","op":"missing"}`
		return fmt.Sprintf(`{"op":"save","say":%q,"outside":%q,"rule":{"of":"jobs","if":[%s]}}`, say, outside, strings.TrimSuffix(strings.Repeat(one+",", conditions), ","))
	}
	long := strings.Repeat("é", 200)
	d.post("boss", "/api/save-rules", rule(long, long, mostTests), 200)
	says(t, d.post("boss", "/api/save-rules", rule(long+"é", "", 1), 422), "up to 200 characters")
	says(t, d.post("boss", "/api/save-rules", rule("Fine", long+"é", 1), 422), "up to 200 characters")
	says(t, d.post("boss", "/api/save-rules", rule(" . ", "", 1), 422), "up to 200 characters")
	says(t, d.post("boss", "/api/save-rules", rule("Fine", "", mostTests+1), 422), fmt.Sprintf("room for %d conditions", mostTests))
	// What is not there cannot be changed, and a form sends its number as a text.
	for _, op := range []string{"save", "on", "off", "delete"} {
		d.post("boss", "/api/save-rules", `{"op":"`+op+`","id":9,"say":"Fine","rule":{"of":"jobs","if":[{"field":"job_note","op":"missing"}]}}`, 404)
	}
	d.post("boss", "/api/save-rules", `{"op":"on","id":0}`, 404)
	d.post("boss", "/api/save-rules", `{"op":"off","id":"1"}`, 200)
	if x := d.a.state.find("save_rules", 1); x["on"] != false || x["say"] != long {
		t.Fatal(x)
	}
	says(t, d.post("boss", "/api/save-rules", `{"op":"keep","id":1}`, 422), "expected save, try, on, off or delete")

	// A full list takes no more, and the ones there still change.
	done, e := d.a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	s := d.a.state.clone()
	for range mostSaveRules - 1 {
		x := maps.Clone(s.find("save_rules", 1))
		delete(x, "id")
		if _, e = d.a.writer().applyOperation(&s, *d.a.resource("save_rules"), 0, Row{"svr_say": "Fine", "svr_on": false, "svr_rule": x["rule"]}, true, keptAction); e != nil {
			t.Fatal(e)
		}
	}
	e = d.a.commit(s)
	done()
	if e != nil {
		t.Fatal(e)
	}
	says(t, d.post("boss", "/api/save-rules", rule("Fine", "", 1), 422), fmt.Sprintf("room for %d rules", mostSaveRules))
	d.post("boss", "/api/save-rules", strings.Replace(rule("Other", "", 1), `{"op"`, `{"id":1,"op"`, 1), 200)
	if x := d.a.state.find("save_rules", 1); x["say"] != "Other" || x["usr_fk"] != 1.0 {
		t.Fatal(x)
	}
}

// A rule whose field is gone stops, and says so. It refuses nothing until then.
func TestSaveRuleThatStopped(t *testing.T) {
	d := strictDesk(t)
	d.post("boss", "/api/save-rules", `{"op":"save","say":"Write a note","rule":{"of":"jobs","if":[{"field":"job_note","op":"missing"}]}}`, 200)
	d.post("boss", "/api/save-rules", `{"op":"save","say":"Plan the day","rule":{"of":"jobs","if":[{"field":"job_due","op":"missing"}]}}`, 200)
	says(t, d.post("clerk", "/api/jobs", `{"job_name":"Pump","job_due":"2026-12-31"}`, 422), "Write a note")
	s := d.a.state.clone()
	s.edit("save_rules", 1)["rule"] = `{"of":"jobs","if":[{"field":"job_gone","op":"missing"}]}`
	if e := d.a.commit(s); e != nil {
		t.Fatal(e)
	}
	d.post("clerk", "/api/jobs", `{"job_name":"Pump","job_due":"2026-12-31"}`, 200)
	says(t, d.post("clerk", "/api/jobs", `{"job_name":"Pump"}`, 422), "Plan the day")
	d.post("boss", "/api/save-rules", `{"op":"off","id":1}`, 200)
	d.post("boss", "/api/save-rules", `{"op":"on","id":1}`, 422)
	d.post("boss", "/api/save-rules", `{"op":"save","say":"A last one","rule":{"of":"jobs","if":[{"field":"job_size","op":"gt","values":["50"]}]}}`, 200)
	boss := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"})
	list := boss.saveRules()
	if len(list) != 3 || list[0]["say"] != "A last one" || list[1]["say"] != "Plan the day" || list[2]["say"] != "Write a note" || list[2]["problem"] == "" || list[1]["problem"] != "" || list[1]["label"] != "Jobs" || list[1]["by"] != "Ada" {
		t.Fatal(list)
	}
	// Without a page for them the inbox has nothing to send somebody to.
	if got := boss.stoppedRules(); got != nil {
		t.Fatal(got)
	}
	d.a.config.SaveRules.Page = "strict"
	if got := boss.stoppedRules(); len(got) != 0 {
		t.Fatal("one that is off needs nobody:", got)
	}
	s = d.a.state.clone()
	s.edit("save_rules", 1)["on"] = true
	if e := d.a.commit(s); e != nil {
		t.Fatal(e)
	}
	if got := boss.stoppedRules(); len(got) != 1 || got[0]["title"] != "Write a note" || got[0]["href"] != "/strict?id=1" || got[0]["detail"] == "" {
		t.Fatal(got)
	}
	if got := d.a.as(Identity{Login: "clerk", User: 2, Role: "clerk"}).stoppedRules(); got != nil {
		t.Fatal("a clerk repairs rules:", got)
	}
}

// The form of a rule offers only what a rule can ask.
func TestSaveRuleForm(t *testing.T) {
	d := strictDesk(t)
	boss := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"})
	x, e := boss.saveRule(0, "", "jobs")
	if e != nil || x["of"] != "jobs" || x["one"] != "Job" || x["on"] != true || x["problem"] == "" || len(x["lists"].([]Row)) != 1 {
		t.Fatal(x, e)
	}
	if x, e = boss.saveRule(0, "", "users"); e != nil || x["of"] != "" || x["one"] != nil {
		t.Fatal(x, e)
	}
	if _, e = boss.saveRule(9, "", ""); e != missing {
		t.Fatal(e)
	}
	x, e = boss.saveRule(0, `{"of":"jobs","if":[{"field":"job_phone","op":"eq","values":["555"]},{"field":"job_size","op":"gt","values":["50"]}]}`, "")
	if e != nil || x["personal"] != true || strings.Contains(string(encode(x)), "555") || x["problem"] != "" || x["words"] == "" {
		t.Fatal(x, e)
	}
	tests := x["tests"].([]Row)
	ops := func(i int) (out []any) {
		for _, op := range tests[i]["ops"].([]Row) {
			out = append(out, op["value"])
		}
		return out
	}
	if got := ops(0); len(got) != 2 || !slices.Contains(got, any("missing")) || !slices.Contains(got, any("present")) {
		t.Fatal(got)
	}
	if got := ops(1); !slices.Contains(got, any("gt")) {
		t.Fatal(got)
	}
	if got := x["unseen"].([]string); !slices.Equal(got, []string{"Blind"}) {
		t.Fatal(got)
	}
	names := []string{}
	for _, f := range x["fields"].([]Row) {
		names = append(names, fmt.Sprint(f["value"], f["name"]))
	}
	if all := strings.Join(names, " "); !strings.Contains(all, "job_phone") || !strings.Contains(all, "job_size") || strings.Contains(all, "job_version") {
		t.Fatal(all)
	}
	if x, e := d.a.as(Identity{Login: "clerk", User: 2, Role: "clerk"}).saveRule(0, "", "jobs"); x != nil || e != nil {
		t.Fatal(x, e)
	}
}

// A number that the application works out counts only together with something
// that changed in the record itself or in its lines.
func TestSaveRuleAboutAWorkedOutNumber(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.DatabaseURL, o.File = "", filepath.Join(t.TempDir(), "state.json") })
	a := c.a
	c.offer(1, "Bread", false)
	c.offer(2, "Cheese", false)
	r := a.resource("offers")
	r.field("ofr_margin").Derived = true
	rule := saveRule{Of: "offers", If: []automationTest{{Field: "ofr_margin", Op: "gt", Values: []string{"80000"}}}}
	for name, x := range map[string]struct {
		change func(s *State)
		breaks bool
	}{
		"only the number":             {func(*State) {}, false},
		"a field of the offer":        {func(s *State) { s.edit("offers", 1)["name"] = "Rolls" }, true},
		"a line":                      {func(s *State) { s.edit("offer_lines", 1)["price"] = 5.0 }, true},
		"a line of another":           {func(s *State) { s.edit("offer_lines", 2)["price"] = 5.0 }, false},
		"a line that went to another": {func(s *State) { s.edit("offer_lines", 1)["ofr_fk"] = 2.0 }, true},
		"a line that came":            {func(s *State) { s.edit("offer_lines", 2)["ofr_fk"] = 1.0 }, true},
		"a line that is gone":         {func(s *State) { s.remove("offer_lines", 1) }, true},
		"another's line that is gone": {func(s *State) { s.remove("offer_lines", 2) }, false},
	} {
		s := a.state.clone()
		y := s.edit("offers", 1)
		y["margin"], y["version"] = 90000.0, 9.0
		x.change(&s)
		if got := a.breaks(&s, r, rule, s.before("offers", 1), s.find("offers", 1)); got != x.breaks {
			t.Errorf("%s: %v", name, got)
		}
	}
	// One that people fill in with an action is theirs.
	kept := func(name string) bool { return a.keptByApp(r.field(name)) }
	if !kept("ofr_margin") || kept("ofr_price") {
		t.Fatal("whose numbers are these?")
	}
	r.field("ofr_reason").Derived = true
	if kept("ofr_reason") {
		t.Fatal("a text is no number")
	}
	r.field("ofr_price").Managed = true
	if !kept("ofr_price") {
		t.Fatal("the application keeps the price")
	}
	action := a.config.Actions["decline"]
	action.Inputs = []string{"ofr_price"}
	a.config.Actions["decline"] = action
	if kept("ofr_price") {
		t.Fatal("people give the price")
	}
}

// Who reads what, when a rule refuses.
func TestSaveRuleReaders(t *testing.T) {
	d := strictDesk(t)
	a, r := d.a, d.a.resource("jobs")
	as := func(role, principal string) *Engine {
		return &Engine{config: a.config, model: a.model, caller: Identity{Role: role}, principal: principal}
	}
	a.config.Policies["some"] = Policy{Shared: []string{"jobs"}, Only: map[string]string{"jobs": "open"}}
	a.config.Policies["apart"] = Policy{Shared: []string{"jobs"}, apart: []string{"jobs"}}
	a.config.Policies["none"] = Policy{Shared: []string{"users"}}
	for _, x := range []struct {
		role, principal string
		each            bool
	}{{"clerk", "clerk", true}, {"admin", "boss", true}, {"solo", "cas", false}, {"some", "x", false}, {"apart", "x", false}, {"none", "x", false}, {"", portalWord + "/contact-4", false}} {
		if got := as(x.role, x.principal).seesEach(r); got != x.each {
			t.Errorf("%+v", x)
		}
	}
	size := saveRule{id: 4, say: "Smaller, please", If: []automationTest{{Field: "job_size", Op: "gt", Values: []string{"5"}}}}
	phone := saveRule{id: 5, say: "Add a phone", If: []automationTest{{Field: "job_phone", Op: "missing"}}}
	for _, x := range []struct {
		rule saveRule
		who  Identity
		want string
	}{
		{size, Identity{Role: "clerk"}, "JOB-1: Smaller, please"}, {size, Identity{Role: "admin"}, "JOB-1: Smaller, please"}, {size, Identity{Role: "blind"}, "JOB-1: A rule of an administrator does not allow this. Ask them about rule 4"},
		{size, Identity{Role: "none"}, "JOB-1: A rule of an administrator does not allow this. Ask them about rule 4"},
		{phone, Identity{Role: "clerk"}, "JOB-1: A rule of an administrator does not allow this. Ask them about rule 5"}, {phone, Identity{Role: "clerk", Purposes: []string{"sales"}}, "JOB-1: Add a phone"},
	} {
		if got := a.refusal(r, x.rule, x.who, "somebody", "JOB-1").Error(); got != x.want {
			t.Errorf("%+v reads %q", x.who, got)
		}
		if got := a.refusal(r, x.rule, x.who, "somebody", "").Error(); got != strings.TrimPrefix(x.want, "JOB-1: ") {
			t.Errorf("%+v reads %q", x.who, got)
		}
	}
	if got := a.refusal(r, saveRule{say: "Smaller", Outside: "Ask us"}, Identity{}, portalWord+"/contact-4", "JOB-1").Error(); got != "Ask us" {
		t.Error(got)
	}
	// Through a link, every way in which a role can miss the other record counts.
	a.config.Policies["near"] = Policy{Shared: []string{"visits", "jobs"}}
	through := saveRule{If: []automationTest{{Field: "vis_job_fk.job_size", Op: "gt", Values: []string{"5"}}}}
	visits := a.resource("visits")
	if link, _ := a.tested(visits, "vis_job_fk.job_size"); link == nil {
		t.Fatal("no rule looks through this link")
	}
	for role, p := range map[string]Policy{
		"hides the link": {Shared: []string{"visits", "jobs"}, Hidden: map[string][]string{"visits": {"vis_job_fk"}}}, "hides the field": {Shared: []string{"visits", "jobs"}, Hidden: map[string][]string{"jobs": {"job_size"}}},
		"not the list": {Shared: []string{"visits"}}, "some of it": {Shared: []string{"visits", "jobs"}, Only: map[string]string{"jobs": "open"}}, "apart": {Shared: []string{"visits", "jobs"}, apart: []string{"jobs"}},
		"own": {Shared: []string{"visits"}, Owner: map[string]string{"jobs": "job_usr_fk"}},
	} {
		if a.config.Policies["tried"] = p; !a.outOfSight(visits, through, "tried") {
			t.Error(role, "reads the sentence")
		}
	}
	if a.outOfSight(visits, through, "near") {
		t.Error("whoever reads both misses nothing")
	}
}

// What the application does with nobody there goes through. Everything that
// somebody does, also by way of an automation, keeps to the rules.
func TestSaveRulesUnattended(t *testing.T) {
	for _, x := range []struct {
		a    *Engine
		want bool
	}{
		{&Engine{principal: "worker"}, true}, {&Engine{principal: "companies"}, true}, {&Engine{principal: "restore"}, true}, {&Engine{principal: "operator/helen"}, true}, {&Engine{itself: true, principal: "ada"}, true}, {&Engine{echo: "north", principal: "ada"}, true},
		{&Engine{principal: "ada"}, false}, {&Engine{}, false}, {&Engine{principal: "worker", byPerson: true}, false}, {&Engine{principal: "worker", chain: "1"}, false}, {&Engine{principal: "worker", acting: 1}, false}, {&Engine{principal: "worker", caller: Identity{Role: "clerk"}}, false},
	} {
		if got := x.a.unattended(); got != x.want {
			t.Errorf("%s: %v", x.a.principal, got)
		}
	}
	d := strictDesk(t)
	d.post("boss", "/api/save-rules", `{"op":"save","say":"Write a note","rule":{"of":"jobs","if":[{"field":"job_note","op":"missing"}]}}`, 200)
	broken := func(change func(s *State)) int {
		s := d.a.state.clone()
		x, e := d.a.writer().applyOperation(&s, *d.a.resource("jobs"), 0, Row{"job_name": "Pump"}, true, "")
		if e != nil {
			t.Fatal(x, e)
		}
		if change != nil {
			change(&s)
		}
		return len(d.a.breaksRules(&s))
	}
	if broken(nil) != 1 || broken(func(s *State) { s.unruled = true }) != 0 || broken(func(s *State) { s.touched = nil }) != 0 || broken(func(s *State) { s.index = nil }) != 0 {
		t.Fatal("the wrong changes keep to the rules")
	}
}
