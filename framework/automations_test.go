package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// bureau is an application where work comes in, with automations and without
// any rule of its own.
func bureau(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	empty := `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("jobs", "job_job", "job", field("job_name", "string", ""), field("job_status", "string", `,"enum":["New","Open","Done"],"default":"New"`), field("job_size", "number", `,"optional":true,"minimum":0,"maximum":100`),
			field("job_usr_fk", "integer", empty), field("job_due", "date", empty), field("job_note", "string", empty)),
		table("visits", "visit_vis", "vis", field("vis_name", "string", ""), field("vis_job_fk", "integer", empty), field("vis_day", "date", empty)),
		table("rules", "rule_rul", "rul", field("rul_name", "string", ""), field("rul_on", "boolean", ""), field("rul_rule", "string", `,"limit":16000`), field("rul_usr_fk", "integer", empty), field("rul_since", "date", empty)),
		table("rule_runs", "rule_run_rrn", "rrn", field("rrn_rul_fk", "integer", ""), field("rrn_about", "string", `,"any":true,"optional":true`), field("rrn_status", "string", `,"enum":["Waiting","Done","Skipped","Failed","Paused"]`),
			field("rrn_at", "string", ""), field("rrn_through", "string", empty), field("rrn_detail", "string", `,"optional":true,"limit":4000`), field("rrn_usr_fk", "integer", empty), field("rrn_until", "string", empty), field("rrn_left", "string", `,"optional":true,"limit":32000`)),
		table("messages", "message_msg", "msg", field("msg_about", "string", `,"any":true`), field("msg_text", "string", `,"limit":4000,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`), field("msg_usr_fk", "integer", ""), field("msg_at", "string", ""), field("msg_edited", "string", empty), field("msg_removed", "boolean", ""), field("msg_rule", "string", empty)),
		table("mentions", "mention_mnt", "mnt", field("mnt_msg_fk", "integer", ""), field("mnt_target", "string", `,"any":true`)),
		table("services", "service_svc", "svc", field("svc_name", "string", ""), field("svc_host", "string", ""), field("svc_secret", "string", `,"private":true,"limit":8000,"privacy":{"class":"restricted","subject":"company","purpose":"security"}`), field("svc_repeats", "boolean", "")),
		table("calls", "call_cll", "cll", field("cll_rrn_fk", "integer", empty), field("cll_svc_fk", "integer", ""), field("cll_status", "string", `,"enum":["Waiting","Calling","Done","Failed","Left"]`), field("cll_at", "string", ""), field("cll_next", "string", empty), field("cll_tries", "integer", ""),
			field("cll_request", "string", `,"optional":true,"limit":16000,"privacy":{"class":"text","subject":"company","purpose":"operations"}`), field("cll_detail", "string", `,"optional":true,"limit":400,"privacy":{"class":"text","subject":"company","purpose":"operations"}`)),
		table("follows", "follow_flw", "flw", field("flw_usr_fk", "integer", ""), field("flw_about", "string", `,"any":true`), field("flw_seen", "integer", ""), field("flw_muted", "boolean", "")),
	}, ",") + "]"
	app := `{"name":"Bureau","home":"/jobs","IdentityResource":"users","DefaultUser":1,
	"Views":{"jobs":{"open":[{"Field":"job_status","Op":"not","Values":["Done"]}]}},
	"Actions":{"finish":{"Description":"Finish a job.","Resource":"jobs","Scope":"open","Refusal":"This job is done already.","Set":{"job_status":"Done"}},
		"plan":{"Description":"Plan a job.","Resource":"jobs","Inputs":["job_due"]}},
	"Discussions":{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed","Rule":"msg_rule"},
		"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},
		"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"},
		"Owners":{"jobs":"job_usr_fk"}},
	"Automations":{"Page":"rules","Resources":["jobs","visits"],
		"Rules":{"Resource":"rules","Name":"rul_name","On":"rul_on","Rule":"rul_rule","Person":"rul_usr_fk","Since":"rul_since"},
		"Runs":{"Resource":"rule_runs","Rule":"rrn_rul_fk","About":"rrn_about","Status":"rrn_status","At":"rrn_at","Through":"rrn_through","Detail":"rrn_detail","By":"rrn_usr_fk","Until":"rrn_until","Left":"rrn_left"},
		"Services":{"Resource":"services","Name":"svc_name","Host":"svc_host","Secret":"svc_secret","Repeats":"svc_repeats"},
		"Calls":{"Resource":"calls","Run":"cll_rrn_fk","Service":"cll_svc_fk","Status":"cll_status","At":"cll_at","Next":"cll_next","Tries":"cll_tries","Request":"cll_request","Detail":"cll_detail"}},
	"Policies":{"clerk":{"Shared":["jobs","visits","users"],"Create":["jobs"],"Edit":["jobs"],"Pages":["jobs"]},"solo":{"Shared":["users"],"Owner":{"jobs":"job_usr_fk"},"Pages":["jobs"]}}}`
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"},{"id":3,"version":1,"name":"Cas"}]}`,
		"pages/jobs/index.html": `<main source="jobs" live>{{len .rows}}{{range automations}}{{.words}}{{end}}</main>`} {
		path := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestAutomations(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: bureau(t), DatabaseURL: os.Getenv("BK_AUTOMATIONS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }, Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}, {Login: "solo", User: 3, Role: "solo", Secret: "solo"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	open := func() desk {
		t.Helper()
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		return desk{t, a}
	}
	d := open()
	defer func() { d.a.Close() }()
	settle := func() {
		t.Helper()
		for n := 0; ; n++ {
			more, e := d.a.runAutomations()
			if e != nil || n > 100 {
				t.Fatal(n, e)
			}
			if !more {
				return
			}
		}
	}
	rules, jobs := 0, 0
	rule := func(name, text string) int {
		t.Helper()
		d.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","name":%q,"rule":%s}`, name, text), 200)
		rules++
		return rules
	}
	do := func(op string, id, status int) {
		t.Helper()
		d.post("boss", "/api/automations", fmt.Sprintf(`{"op":%q,"id":%d}`, op, id), status)
	}
	job := func(more string) int {
		t.Helper()
		d.post("clerk", "/api/jobs", `{"job_name":"Pump"`+more+`}`, 200)
		jobs++
		return jobs
	}
	edit := func(id int, more string) {
		t.Helper()
		if _, e := d.a.write(*d.a.resource("jobs"), id, Row{"job_version": d.a.state.find("jobs", id)["version"], "job_status": more}, ""); e != nil {
			t.Fatal(e)
		}
	}
	is := func(id int, want Row) {
		t.Helper()
		x := d.a.state.find("jobs", id)
		for k, v := range want {
			if got := x[d.a.resource("jobs").field(k).Key]; got != v {
				t.Fatalf("%s of job %d is %v, not %v", k, id, got, v)
			}
		}
	}
	runs := func(id int, status string) []Row {
		var out []Row
		for _, x := range d.a.state.all("rule_runs") {
			if num(x[d.a.resource("rule_runs").field("rrn_rul_fk").Key]) == id && x[d.a.resource("rule_runs").field("rrn_status").Key] == status {
				out = append(out, x)
			}
		}
		return out
	}

	// Only an administrator makes them, and a rule that cannot work is refused.
	d.post("clerk", "/api/automations", `{"op":"save","name":"Mine","rule":{"of":"jobs","when":{"kind":"created"},"then":[{"do":"run","action":"finish"}]}}`, 403)
	for _, bad := range []string{
		`{"of":"users","when":{"kind":"created"},"then":[{"do":"set","values":{"usr_name":"X"}}]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[{"do":"run","action":"plan"}]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[{"do":"set","values":{"job_status":"Lost"}}]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[{"do":"set","values":{"job_id":4}}]}`,
		`{"of":"jobs","when":{"kind":"fits"},"then":[{"do":"run","action":"finish"}]}`,
		`{"of":"jobs","when":{"kind":"date","field":"job_name"},"then":[{"do":"run","action":"finish"}]}`,
		`{"of":"jobs","when":{"kind":"created"},"if":[{"field":"job_size","op":"gt","values":["many"]}],"then":[{"do":"run","action":"finish"}]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[{"do":"turns","field":"job_usr_fk","people":[9]}]}`,
		`{"of":"jobs","when":{"kind":"created"},"then":[{"do":"write","text":"{Colour} is wrong"}]}`,
		`{"when":{"kind":"every","every":"week","on":"funday"},"then":[{"do":"create","create":"visits","values":{"vis_name":"X"}}]}`,
	} {
		d.post("boss", "/api/automations", `{"op":"save","name":"Bad","rule":`+bad+`}`, 422)
	}

	// Large new work goes to two people in turn, and opens.
	turns := rule("Share large work", `{"of":"jobs","when":{"kind":"created"},"if":[{"field":"job_size","op":"gte","values":["10"]}],"then":[{"do":"turns","field":"job_usr_fk","people":[2,3]},{"do":"set","values":{"job_status":"Open","job_due":"in7days"}}]}`)
	for _, size := range []int{20, 5, 30, 40} {
		job(fmt.Sprintf(`,"job_size":%d`, size))
	}
	is(1, Row{"job_status": "New"})
	settle()
	is(1, Row{"job_status": "Open", "job_usr_fk": 2.0, "job_due": "2026-12-30"})
	is(2, Row{"job_status": "New", "job_usr_fk": nil})
	is(3, Row{"job_usr_fk": 3.0})
	is(4, Row{"job_usr_fk": 2.0})
	if len(runs(turns, runDone)) != 3 {
		t.Fatal(d.a.state.all("rule_runs"))
	}

	// One rule starts another, and two that undo each other come to rest.
	back := rule("Back", `{"of":"jobs","when":{"kind":"changed","field":"job_status","to":["Done"]},"then":[{"do":"set","values":{"job_status":"Open"}},{"do":"create","create":"visits","values":{"vis_name":"$job_name","vis_job_fk":"$job_id","vis_day":"$today"}}]}`)
	forth := rule("Forth", `{"of":"jobs","when":{"kind":"changed","field":"job_status","to":["Open"]},"then":[{"do":"run","action":"finish"}]}`)
	edit(2, "Done")
	settle()
	is(2, Row{"job_status": "Done"})
	if len(runs(back, runDone)) != 1 || len(runs(forth, runDone)) != 1 || d.a.state.size("visits") != 1 {
		t.Fatal(d.a.state.all("rule_runs"))
	}
	if x := d.a.state.find("visits", 1); argString(x, "name") != "Pump" && x["vis_name"] != "Pump" {
		t.Fatal(x)
	}
	do("off", back, 200)
	do("off", forth, 200)

	// A rule that fails stops nobody, leaves nothing half done, says why and
	// can go again.
	fails := rule("Fails", `{"of":"jobs","when":{"kind":"changed","field":"job_status","to":["Done"]},"then":[{"do":"set","values":{"job_note":"Half"}},{"do":"run","action":"finish"}]}`)
	edit(3, "Done")
	settle()
	is(3, Row{"job_status": "Done", "job_note": nil})
	failed := runs(fails, runFailed)
	if len(failed) != 1 || !strings.Contains(argString(failed[0], d.a.resource("rule_runs").field("rrn_detail").Key), "done already") {
		t.Fatal(failed)
	}
	if list := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).broken(); len(list) != 1 || list[0]["title"] != "Fails: 1 not done" {
		t.Fatal(list)
	}
	if list := d.a.as(Identity{Login: "clerk", User: 2, Role: "clerk"}).broken(); len(list) != 0 {
		t.Fatal(list)
	}
	do("off", fails, 200)
	edit(3, "Open")
	do("on", fails, 200)
	do("again", num(failed[0]["id"]), 200)
	settle()
	is(3, Row{"job_status": "Done", "job_note": "Half"})
	do("again", num(failed[0]["id"]), 422)
	if list := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).broken(); len(list) != 0 {
		t.Fatal(list)
	}
	do("off", fails, 200)

	// Trying a rule saves nothing.
	before := d.a.state.Revision
	if got := d.post("boss", "/api/automations", `{"op":"try","rule":{"of":"jobs","when":{"kind":"created"},"if":[{"field":"job_size","op":"present"}],"then":[{"do":"set","values":{"job_note":"Seen"}}]}}`, 200); !strings.Contains(got, `"count":4`) {
		t.Fatal(got)
	}
	if d.a.state.Revision != before {
		t.Fatal("a trial saved something")
	}

	// Dates and the calendar run once, also after the server was off.
	soon := rule("Soon due", `{"of":"jobs","when":{"kind":"date","field":"job_due","days":-2},"if":[{"field":"job_status","op":"not","values":["Done"]}],"then":[{"do":"set","values":{"job_note":"Due soon"}}]}`)
	weekly := rule("Weekly", `{"when":{"kind":"every","every":"week","on":"monday"},"then":[{"do":"create","create":"visits","values":{"vis_name":"Round","vis_day":"$today"}}]}`)
	settle()
	if len(runs(soon, runDone))+len(runs(weekly, runDone)) != 0 {
		t.Fatal("a day before the rule existed counted")
	}
	now = now.AddDate(0, 0, 6)
	d.a.Close()
	d = open()
	settle()
	settle()
	is(1, Row{"job_note": "Due soon"})
	is(4, Row{"job_note": "Due soon"})
	if len(runs(soon, runDone)) != 2 || len(runs(weekly, runDone)) != 1 || d.a.state.size("visits") != 2 {
		t.Fatal(d.a.state.all("rule_runs"))
	}

	// Words in a text count in any case, and one of several is enough.
	c := automationTest{Field: "job_name", Op: "contains", Values: []string{"valve, PUMP"}}
	if r := d.a.resource("jobs"); !d.a.meets(&d.a.state, r, automation{If: []automationTest{c}}, d.a.state.find("jobs", 1)) || d.a.meets(&d.a.state, r, automation{If: []automationTest{{Field: "job_name", Op: "without", Values: c.Values}}}, d.a.state.find("jobs", 1)) || d.a.proveAutomation(automation{Of: "jobs", When: automationWhen{Kind: "created"}, If: []automationTest{{Field: "job_name", Op: "contains", Values: []string{","}}}}) == nil {
		t.Fatal("words do not count")
	}

	// A message names the rule that wrote it, fills in values by what people call
	// them, and also reaches whoever made the rule.
	do("off", soon, 200)
	do("off", weekly, 200)
	tell := rule("Watch notes", `{"of":"jobs","when":{"kind":"changed","field":"job_note"},"then":[{"do":"write","text":"@Ada and @Cas: {Name} is {job_status}"}]}`)
	if _, e := d.a.write(*d.a.resource("jobs"), 1, Row{"job_version": d.a.state.find("jobs", 1)["version"], "job_note": "Look"}, ""); e != nil {
		t.Fatal(e)
	}
	settle()
	if len(runs(tell, runDone)) != 1 {
		t.Fatal(runs(tell, runFailed))
	}
	if x := d.a.state.find("messages", 1); x["text"] != "@Ada and @Cas: Pump is Open" || x["rule"] != "Watch notes" {
		t.Fatal(x)
	}
	if got := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).unheard(); len(got) != 1 || got[0]["mentioned"] != true || !strings.HasPrefix(argString(got[0], "detail"), "Watch notes mentioned you") {
		t.Fatal(got)
	}

	// Somebody who sees only their own work hears about it when the same rule
	// gives them the record, and hears nothing about what they still cannot open.
	do("off", turns, 200)
	give := rule("Hand over", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"write","text":"@Cas look at {Name}"},{"do":"set","values":{"job_usr_fk":3}},{"do":"write","text":"This one is yours"}]}`)
	mine := job("")
	settle()
	do("off", give, 200)
	other := rule("Elsewhere", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"write","text":"@Cas look at {Name}"}]}`)
	job("")
	settle()
	do("off", other, 200)
	do("on", turns, 200)
	if got := d.a.as(Identity{Login: "solo", User: 3, Role: "solo"}).unheard(); len(got) != 1 || got[0]["id"] != mine || got[0]["messages"] != 2 {
		t.Fatal(got)
	}

	// What waits when somebody switches a rule off does not happen.
	job(`,"job_size":50`)
	do("off", turns, 200)
	settle()
	is(jobs, Row{"job_status": "New"})
	if len(runs(turns, runSkipped)) != 1 {
		t.Fatal(runs(turns, runSkipped))
	}
	do("delete", turns, 200)
	if len(runs(turns, runDone)) != 0 {
		t.Fatal("runs stayed behind")
	}
	if words := fmt.Sprint(d.a.main().automations()); d.a.policy == nil && strings.Contains(words, "Share large work") {
		t.Fatal(words)
	}
}
