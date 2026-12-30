package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// ruleDesk is a bureau that is open, with what a test asks of its rules.
type ruleDesk struct {
	desk
	o    Options
	now  *time.Time
	made map[string]int
}

func openRuleDesk(t *testing.T, dir string) *ruleDesk {
	t.Helper()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	w := &ruleDesk{now: &now, made: map[string]int{}}
	w.o = Options{Dir: dir, DatabaseURL: os.Getenv("BK_AUTOMATIONS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return *w.now }, Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}, {Login: "solo", User: 3, Role: "solo", Secret: "solo"}}}
	if w.o.DatabaseURL == "" {
		w.o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := w.o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	w.t = t
	w.again()
	t.Cleanup(func() { w.a.Close() })
	return w
}

// again closes the server and opens it once more.
func (w *ruleDesk) again() {
	w.t.Helper()
	if w.a != nil {
		w.a.Close()
	}
	a, e := Open(w.o)
	if e != nil {
		w.t.Fatal(e)
	}
	w.a = a
}

func (w *ruleDesk) settle() {
	w.t.Helper()
	for n := 0; ; n++ {
		more, e := w.a.runAutomations()
		if e != nil || n > 100 {
			w.t.Fatal(n, e)
		}
		if !more {
			return
		}
	}
}

func (w *ruleDesk) later(d time.Duration) {
	w.t.Helper()
	*w.now = w.now.Add(d)
	w.settle()
}

func (w *ruleDesk) rule(name, text string, status int) int {
	w.t.Helper()
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","name":%q,"rule":%s}`, name, text), status)
	if status == 200 {
		w.made["rules"]++
	}
	return w.made["rules"]
}

func (w *ruleDesk) op(op string, id, status int) {
	w.t.Helper()
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":%q,"id":%d}`, op, id), status)
}

func (w *ruleDesk) add(route, body string) int {
	w.t.Helper()
	w.post("boss", "/api/"+route, body, 200)
	w.made[route]++
	return w.made[route]
}

func (w *ruleDesk) edit(route string, id int, body string) {
	w.t.Helper()
	r := w.a.resource(route)
	w.send("boss", "PATCH", fmt.Sprintf("/api/%s/%d", route, id), "application/json", strings.NewReader(fmt.Sprintf(`{"%s_version":%v,%s}`, r.prefix(), w.a.state.find(route, id)["version"], body)), 200)
}

func (w *ruleDesk) is(route string, id int, name string, want any) {
	w.t.Helper()
	if got := w.a.state.find(route, id)[w.a.resource(route).field(name).Key]; got != want {
		w.t.Fatalf("%s of %s %d is %v, not %v", name, route, id, got, want)
	}
}

// ran lists the runs of a rule as status, detail and moment.
func (w *ruleDesk) ran(rule int) []string {
	r, out := w.a.resource("rule_runs"), []string{}
	for _, x := range w.a.state.all("rule_runs") {
		if num(x[r.field("rrn_rul_fk").Key]) == rule {
			out = append(out, strings.TrimSpace(argString(x, r.field("rrn_status").Key)+"|"+strings.ReplaceAll(argString(x, r.field("rrn_detail").Key), "\n", "|")+"|"+argString(x, r.field("rrn_until").Key)))
		}
	}
	return out
}

func (w *ruleDesk) saw(rule int, want ...string) {
	w.t.Helper()
	got := w.ran(rule)
	if len(got) != len(want) {
		w.t.Fatalf("%d runs, wanted %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			w.t.Fatalf("run %d is %q, not %q", i, got[i], want[i])
		}
	}
}

// A condition can look at the record that a link names.
func TestAutomationsLookThroughLinks(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	for _, field := range []string{"vis_job_fk.job_id", "vis_job_fk.job_version", "vis_job_fk.", "vis_job_fk.job_colour", "vis_job_fk.job_usr_fk.usr_name", "vis_day.job_size", ".job_size"} {
		w.rule("Bad", `{"of":"visits","when":{"kind":"created"},"if":[{"field":"`+field+`","op":"eq","values":["1"]}],"then":[{"do":"set","values":{"vis_name":"X"}}]}`, 422)
	}
	// What is known about people stays out.
	w.rule("Bad", `{"of":"jobs","when":{"kind":"created"},"if":[{"field":"job_usr_fk.usr_name","op":"eq","values":["Ada"]}],"then":[{"do":"run","action":"finish"}]}`, 422)
	// A form in which somebody still chooses is no broken page.
	x, e := w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automation(0, `{"of":"visits","when":{"kind":"created"},"if":[{"field":"vis_job_fk.","op":""}],"then":[{"do":"set"}]}`, "")
	if e != nil || len(x["tests"].([]Row)) != 1 || len(x["tests"].([]Row)[0]["far"].([]Row)) == 0 || len(x["through"].([]Row)) != 1 {
		t.Fatal(e, x["tests"], x["through"])
	}

	large := w.rule("Large", `{"of":"visits","when":{"kind":"created"},"if":[{"field":"vis_job_fk.job_size","op":"gte","values":["10"]},{"field":"vis_job_fk.job_status","op":"not","values":["Done"]}],"then":[{"do":"choose","branches":[{"if":[{"field":"vis_job_fk.job_size","op":"gt","values":["50"]}],"then":[{"do":"set","values":{"vis_name":"Huge"}}]},{"then":[{"do":"set","values":{"vis_name":"Large"}}]}]}]}`, 200)
	empty := w.rule("Empty", `{"of":"visits","when":{"kind":"created"},"if":[{"field":"vis_job_fk.job_note","op":"missing"}],"then":[{"do":"set","values":{"vis_day":"2027-01-01"}}]}`, 200)
	if words := fmt.Sprint(w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automations()); !strings.Contains(words, "Size is at least 10") || !strings.Contains(words, "Job") {
		t.Fatal(words)
	}
	small, big, huge := w.add("jobs", `{"job_name":"A","job_size":5}`), w.add("jobs", `{"job_name":"B","job_size":10,"job_note":"Known"}`), w.add("jobs", `{"job_name":"C","job_size":60}`)
	visit := func(more string) int { return w.add("visits", `{"vis_name":"Visit"`+more+`}`) }
	of := func(job int) int { return visit(fmt.Sprintf(`,"vis_job_fk":%d`, job)) }
	a, b, c, none := of(small), of(big), of(huge), visit("")
	w.settle()
	w.is("visits", a, "vis_name", "Visit")
	w.is("visits", b, "vis_name", "Large")
	w.is("visits", c, "vis_name", "Huge")
	// Nothing is known about a record that is not there, also not that it is empty.
	w.is("visits", none, "vis_name", "Visit")
	w.is("visits", none, "vis_day", nil)
	w.is("visits", a, "vis_day", "2027-01-01")
	w.is("visits", b, "vis_day", nil)
	if len(w.ran(large)) != 2 || len(w.ran(empty)) != 2 {
		t.Fatal(w.ran(large), w.ran(empty))
	}
	// The other record starts nothing.
	w.edit("jobs", small, `"job_size":90`)
	w.settle()
	if len(w.ran(large)) != 2 {
		t.Fatal(w.ran(large))
	}
}

// A button runs a rule for one record, for the roles that its maker chose.
func TestAutomationsByButton(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	button := func(more, then string) string {
		return `{"of":"jobs","when":{"kind":"button"` + more + `},"if":[{"field":"job_status","op":"not","values":["Done"]}],"then":[` + then + `]}`
	}
	const finish = `{"do":"run","action":"finish"}`
	for _, bad := range []string{`,"roles":["clerk"]`, `,"label":"Finish"`, `,"label":" ","roles":["clerk"]`, `,"label":"` + strings.Repeat("x", 31) + `","roles":["clerk"]`, `,"label":"Finish","roles":["nobody"]`} {
		w.rule("Bad", button(bad, finish), 422)
	}
	w.rule("Bad", strings.Replace(button(`,"label":"X","roles":["solo"]`, `{"do":"set","values":{"vis_name":"X"}}`), `"jobs"`, `"visits"`, 1), 422)
	all := w.rule("Finish it", button(`,"label":"Finish","roles":["clerk"]`, finish), 200)
	own := w.rule("Mine", button(`,"label":"Note","roles":["solo"]`, `{"do":"set","values":{"job_note":"Seen"}}`), 200)
	theirs, yours := w.add("jobs", `{"job_name":"A","job_usr_fk":2}`), w.add("jobs", `{"job_name":"B","job_usr_fk":3}`)
	press := func(token string, rule, job, status int) string {
		t.Helper()
		return w.post(token, "/api/automations/press", fmt.Sprintf(`{"id":%d,"record":"jobs/%d"}`, rule, job), status)
	}
	sees := func(role string, user, job int, want string) {
		t.Helper()
		got := ""
		for _, b := range w.a.as(Identity{Login: role, User: user, Role: role}).buttons("jobs", job) {
			got += fmt.Sprintf("%s %v;", b["label"], b["busy"])
		}
		if got != want {
			t.Fatalf("%s sees %q, not %q", role, got, want)
		}
	}
	sees("clerk", 2, theirs, "Finish false;")
	sees("solo", 3, theirs, "")
	sees("solo", 3, yours, "Note false;")
	// An administrator is one of the roles, and not chosen here.
	sees("admin", 1, yours, "")
	press("boss", all, yours, 422)
	press("solo", all, yours, 422)
	press("solo", own, theirs, 422)
	press("clerk", own, yours, 422)
	press("clerk", all, 99, 422)
	w.send("clerk", "GET", "/api/automations/press", "", nil, 405)

	press("clerk", all, theirs, 200)
	sees("clerk", 2, theirs, "Finish true;")
	press("clerk", all, theirs, 422)
	w.settle()
	w.is("jobs", theirs, "job_status", "Done")
	// The record does not fit any more.
	sees("clerk", 2, theirs, "")
	press("clerk", all, theirs, 422)
	press("solo", own, yours, 200)
	w.settle()
	w.is("jobs", yours, "job_note", "Seen")
	rows := w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automationRuns(all, "", 5)
	if len(rows) != 1 || rows[0]["by"] != "Ben" {
		t.Fatal(rows)
	}
	w.op("off", own, 200)
	sees("solo", 3, yours, "")
	press("solo", own, yours, 422)
	w.saw(all, "Done|Finish|")
}

// A rule can wait between two steps. What came before the wait stays.
func TestAutomationsWait(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	const day = 24 * time.Hour
	then := func(when, tests, steps string) string {
		return `{"of":"jobs","when":` + when + `,"if":[` + tests + `],"then":[` + steps + `]}`
	}
	const created, note = `{"kind":"created"}`, `{"do":"set","values":{"job_note":"Later"}}`
	for _, bad := range []string{
		note + `,{"do":"wait","days":1}`, `{"do":"wait"},` + note, `{"do":"wait","days":-1},` + note, `{"do":"wait","days":366},` + note, `{"do":"wait","hours":241},` + note, `{"do":"wait","days":1,"hours":1},` + note,
		`{"do":"wait","field":"job_name"},` + note, `{"do":"wait","field":"job_due","hours":1},` + note, `{"do":"wait","field":"job_due","days":-400},` + note,
		`{"do":"choose","branches":[{"if":[{"field":"job_note","op":"missing"}],"then":[{"do":"wait","days":1},` + note + `]}]}`,
	} {
		w.rule("Bad", then(created, "", bad), 422)
	}

	// It opens new work itself, so that condition does not count after the wait.
	open := w.rule("Open and remind", then(created, `{"field":"job_status","op":"eq","values":["New"]},{"field":"job_size","op":"gt","values":["1"]}`, `{"do":"set","values":{"job_status":"Open"}},{"do":"turns","field":"job_usr_fk","people":[2,3]},{"do":"wait","days":2},`+note+`,{"do":"wait","hours":3},{"do":"run","action":"finish"}`), 200)
	first, second := w.add("jobs", `{"job_name":"A","job_size":5}`), w.add("jobs", `{"job_name":"B","job_size":5}`)
	w.settle()
	const gave = "Paused|Filled in Status|Gave it to "
	w.saw(open, gave+"Ben|2026-12-25T12:00:00Z", gave+"Cas|2026-12-25T12:00:00Z")
	w.is("jobs", first, "job_status", "Open")
	w.is("jobs", first, "job_note", nil)
	// The second one does not fit any more, for a reason of somebody else.
	w.edit("jobs", second, `"job_size":1`)
	w.later(2*day - time.Second)
	w.is("jobs", first, "job_note", nil)
	w.later(time.Second)
	w.is("jobs", first, "job_note", "Later")
	w.is("jobs", second, "job_note", nil)
	w.saw(open, gave+"Ben|Filled in Note|2026-12-25T15:00:00Z", "Skipped|Filled in Status|Gave it to Cas|The record did not meet the conditions any more|")
	// A server that was off makes up for it.
	w.a.Close()
	*w.now = w.now.Add(5 * day)
	w.a = nil
	w.again()
	w.settle()
	w.is("jobs", first, "job_status", "Done")
	w.saw(open, "Done|Filled in Status|Gave it to Ben|Filled in Note|Finish|", w.ran(open)[1])
	w.op("off", open, 200)

	// A wait until a date moves with that date.
	due := w.rule("Before it is due", then(created, "", `{"do":"wait","field":"job_due","days":-2},`+note), 200)
	moves, never, passed := w.add("jobs", `{"job_name":"C","job_due":"2027-01-10"}`), w.add("jobs", `{"job_name":"D"}`), w.add("jobs", `{"job_name":"E","job_due":"2026-12-01"}`)
	w.settle()
	w.is("jobs", passed, "job_note", "Later")
	w.saw(due, "Paused||2027-01-08T00:00:00Z", "Skipped|Due is empty, so there is nothing to wait for|", "Done|Filled in Note|")
	w.edit("jobs", moves, `"job_due":"2027-01-20"`)
	w.saw(due, "Paused||2027-01-18T00:00:00Z", w.ran(due)[1], w.ran(due)[2])
	w.edit("jobs", moves, `"job_due":"2026-12-31"`)
	w.settle()
	w.is("jobs", moves, "job_note", "Later")
	w.is("jobs", never, "job_note", nil)
	gone := w.add("jobs", `{"job_name":"F","job_due":"2027-02-01"}`)
	w.settle()
	w.edit("jobs", gone, `"job_due":null`)
	w.settle()
	if got := w.ran(due); got[3] != "Skipped|Due is empty, so there is nothing to wait for|" {
		t.Fatal(got)
	}
	w.op("off", due, 200)

	// A value that starts a rule has to be there still, and a new start takes
	// the place of the old one.
	quiet := w.rule("Ask again", then(`{"kind":"changed","field":"job_status","to":["Open"]}`, "", `{"do":"wait","days":3},`+note), 200)
	x, y := w.add("jobs", `{"job_name":"G"}`), w.add("jobs", `{"job_name":"H"}`)
	w.edit("jobs", x, `"job_status":"Open"`)
	w.edit("jobs", y, `"job_status":"Open"`)
	w.settle()
	w.later(2 * day)
	w.edit("jobs", x, `"job_status":"New"`)
	w.edit("jobs", x, `"job_status":"Open"`)
	w.edit("jobs", y, `"job_status":"Done"`)
	w.settle()
	w.later(day)
	w.is("jobs", x, "job_note", nil)
	if got := w.ran(quiet); len(got) != 3 || got[0] != "Skipped|Another run for this record took its place|" || got[1] != "Skipped|The record did not meet the conditions any more|" {
		t.Fatal(got)
	}
	w.later(2 * day)
	w.is("jobs", x, "job_note", "Later")

	// A changed rule leaves alone what began, and one that is switched off ends it.
	z := w.add("jobs", `{"job_name":"I"}`)
	w.edit("jobs", z, `"job_status":"Open"`)
	w.settle()
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","id":%d,"name":"Ask again","rule":%s}`, quiet, then(`{"kind":"changed","field":"job_status","to":["Open"]}`, "", `{"do":"wait","days":9},{"do":"run","action":"finish"}`)), 200)
	w.later(3 * day)
	w.is("jobs", z, "job_note", "Later")
	w.is("jobs", z, "job_status", "Open")
	last := w.add("jobs", `{"job_name":"J"}`)
	w.edit("jobs", last, `"job_status":"Open"`)
	w.settle()
	w.op("off", quiet, 200)
	w.op("on", quiet, 200)
	w.later(20 * day)
	w.is("jobs", last, "job_status", "Open")
	if got := w.ran(quiet); got[len(got)-1] != "Skipped|The automation was switched off|" {
		t.Fatal(got)
	}
	w.op("off", quiet, 200)
}

// What fails after a wait goes on from there, and an administrator can end a
// wait or cut it short.
func TestAutomationsWaitByHand(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	fails := w.rule("Fails", `{"of":"jobs","when":{"kind":"button","label":"Go","roles":["clerk"]},"then":[{"do":"create","create":"visits","values":{"vis_name":"One"}},{"do":"wait","field":"job_due"},{"do":"run","action":"finish"}]}`, 200)
	job := w.add("jobs", `{"job_name":"A","job_due":"2027-03-01"}`)
	press := func(status int) {
		t.Helper()
		w.post("clerk", "/api/automations/press", fmt.Sprintf(`{"id":%d,"record":"jobs/%d"}`, fails, job), status)
	}
	press(200)
	w.settle()
	// A button waits with its rule.
	press(422)
	w.saw(fails, "Paused|Added VIS-1|2027-03-01T00:00:00Z")
	rows := w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automationRuns(fails, runPaused, 5)
	if len(rows) != 1 || rows[0]["until"] != "2027-03-01T00:00:00Z" || rows[0]["still"] != "finish" {
		t.Fatal(rows)
	}
	if list := w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automations(); list[0]["paused"] != 1 || list[0]["waiting"] != 0 {
		t.Fatal(list)
	}
	w.op("again", 1, 422)
	w.edit("jobs", job, `"job_status":"Done"`)
	w.op("now", 1, 200)
	w.settle()
	if got := w.ran(fails)[0]; !strings.HasPrefix(got, "Failed|") || !strings.Contains(got, "done already") || !strings.HasSuffix(got, "|Done before that:|Added VIS-1|") {
		t.Fatal(got)
	}
	w.op("now", 1, 422)
	w.edit("jobs", job, `"job_status":"Open"`)
	w.op("again", 1, 200)
	w.settle()
	w.is("jobs", job, "job_status", "Done")
	w.saw(fails, "Done|Added VIS-1|Finish|")
	if n := w.a.state.size("visits"); n != 1 {
		t.Fatal(n, "visits: the first part ran twice")
	}

	press(200)
	w.settle()
	w.op("leave", 2, 200)
	w.op("leave", 2, 422)
	*w.now = w.now.AddDate(1, 0, 0)
	w.settle()
	w.saw(fails, w.ran(fails)[0], "Skipped|Added VIS-2|Somebody stopped it|")

	// Trying a rule shows what comes after the wait, and waits for nothing.
	got := w.post("boss", "/api/automations", `{"op":"try","rule":{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","days":1},{"do":"set","values":{"job_note":"X"}}]}}`, 200)
	if !strings.Contains(got, "Wait 1 day") || !strings.Contains(got, "Filled in Note") {
		t.Fatal(got)
	}
	// A rule without records waits as well.
	round := w.rule("Round", `{"when":{"kind":"every","every":"day"},"then":[{"do":"create","create":"visits","values":{"vis_name":"Start"}},{"do":"wait","hours":2},{"do":"create","create":"visits","values":{"vis_name":"End"}}]}`, 200)
	w.settle()
	w.saw(round, "Paused|Added VIS-3|"+instant(w.now.Add(2*time.Hour)))
	w.later(2 * time.Hour)
	w.saw(round, "Done|Added VIS-3|Added VIS-4|")
}

// A rule for saving can look at the customer of an order as well. Whoever does
// not see every one of those reads only the number of the rule.
func TestSaveRulesLookThroughLinks(t *testing.T) {
	dir := strict(t)
	path := filepath.Join(dir, "app.json")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	text := strings.Replace(string(b), `"Person":"svr_usr_fk","Resources":["jobs"]`, `"Person":"svr_usr_fk","Resources":["jobs","visits"]`, 1)
	text = strings.Replace(text, `"clerk":{"Shared":["jobs","visits","users"],"Create":["jobs"],"Edit":["jobs"],"Pages":["jobs"]},"solo":{"Shared":["users"],"Owner":{"jobs":"job_usr_fk"}`, `"clerk":{"Shared":["jobs","visits","users"],"Create":["visits"],"Edit":["visits"],"Pages":["jobs"]},"solo":{"Shared":["users","visits"],"Create":["visits"],"Edit":["visits"],"Owner":{"jobs":"job_usr_fk"}`, 1)
	if e = os.WriteFile(path, []byte(text), 0o600); e != nil {
		t.Fatal(e)
	}
	w := openRuleDesk(t, dir)
	small, large := w.add("jobs", `{"job_name":"A","job_size":5,"job_usr_fk":3}`), w.add("jobs", `{"job_name":"B","job_size":80,"job_usr_fk":3}`)
	old := w.add("visits", fmt.Sprintf(`{"vis_name":"Old","vis_job_fk":%d}`, large))
	const say, rule = "Plan a day for large work", `{"of":"visits","if":[{"field":"vis_job_fk.job_size","op":"gt","values":["50"]},{"field":"vis_day","op":"missing"}]}`
	// What a personal field says never gets into a rule, also not through a link.
	for _, bad := range []string{`{"field":"vis_job_fk.job_phone","op":"present"}`, `{"field":"vis_job_fk.job_phone","op":"eq","values":["1"]}`, `{"field":"vis_job_fk.job_id","op":"eq","values":["1"]}`} {
		w.post("boss", "/api/save-rules", `{"op":"save","say":"No","rule":{"of":"visits","if":[`+bad+`]}}`, 422)
	}
	says(t, w.post("boss", "/api/save-rules", `{"op":"try","rule":`+rule+`}`, 200), `"count":1`, "VIS-1")
	w.post("boss", "/api/save-rules", `{"op":"save","say":"`+say+`","rule":`+rule+`}`, 200)
	visit := func(token string, job, status int) string {
		t.Helper()
		if status == 200 {
			w.made["visits"]++
		}
		return w.post(token, "/api/visits", fmt.Sprintf(`{"vis_name":"New","vis_job_fk":%d}`, job), status)
	}
	says(t, visit("clerk", large, 422), say)
	out := visit("solo", large, 422)
	says(t, out, "Ask them about rule 1")
	keepsQuiet(t, out, say, "ize")
	visit("solo", small, 200)
	w.post("clerk", "/api/visits", `{"vis_name":"None"}`, 200)
	// Another job for the same visit is a change of what the rule asks.
	edit := func(id int, more string, status int) string {
		t.Helper()
		out, _ := w.send("clerk", "PATCH", fmt.Sprintf("/api/visits/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"vis_version":%v,%s}`, w.a.state.find("visits", id)["version"], more)), status)
		return out
	}
	says(t, edit(2, fmt.Sprintf(`"vis_job_fk":%d`, large), 422), say)
	edit(old, `"vis_name":"Older"`, 200)
	// A job that grows holds nobody up.
	w.edit("jobs", small, `"job_size":90`)
	edit(2, `"vis_name":"Newer"`, 200)
	edit(2, `"vis_day":"2027-01-01"`, 200)
	says(t, edit(2, `"vis_day":null`, 422), say)
	// A field that is needed looks at its own record only.
	w.rule("Bad", `{"of":"visits","when":{"kind":"changed","field":"vis_job_fk.job_size"},"then":[{"do":"set","values":{"vis_name":"X"}}]}`, 422)
}

// A save that fails does not lose a wait. The round after it goes on.
func TestAutomationsWaitAfterAFailedSave(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	if w.o.DatabaseURL != "" {
		t.Skip("this makes a folder read-only")
	}
	w.rule("Later", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","hours":1},{"do":"set","values":{"job_note":"Later"}}]}`, 200)
	job := w.add("jobs", `{"job_name":"A"}`)
	w.settle()
	dir := filepath.Dir(w.o.File)
	if e := os.Chmod(dir, 0o500); e != nil {
		t.Fatal(e)
	}
	*w.now = w.now.Add(2 * time.Hour)
	_, e := w.a.runAutomations()
	if no := os.Chmod(dir, 0o700); no != nil {
		t.Fatal(no)
	}
	if e == nil {
		t.Fatal("the save did not fail")
	}
	w.settle()
	w.is("jobs", job, "job_note", "Later")
}

// One record has one wait of a rule, whatever became of the run that came after
// it.
func TestAutomationsWaitOnce(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	const visit, took = `{"do":"create","create":"visits","values":{"vis_name":"V"}}`, "Skipped|Another run for this record took its place|"
	visits := func(want int) {
		t.Helper()
		if n := w.a.state.size("visits"); n != want {
			t.Fatalf("%d visits, not %d", n, want)
		}
	}
	// The date moves to one that needs no wait.
	due := w.rule("Due", `{"of":"jobs","when":{"kind":"changed","field":"job_due"},"then":[{"do":"wait","field":"job_due","days":-2},`+visit+`]}`, 200)
	a := w.add("jobs", `{"job_name":"A"}`)
	w.edit("jobs", a, `"job_due":"2027-02-01"`)
	w.settle()
	w.edit("jobs", a, `"job_due":"2026-12-24"`)
	w.settle()
	visits(1)
	w.saw(due, took, "Done|Added VIS-1|")
	w.op("off", due, 200)

	// The rule does not wait any more when it starts again.
	size := func(steps string) string {
		return `{"of":"jobs","when":{"kind":"changed","field":"job_size"},"then":[` + steps + `]}`
	}
	sized := w.rule("Size", size(`{"do":"wait","days":5},`+visit), 200)
	b, c := w.add("jobs", `{"job_name":"B"}`), w.add("jobs", `{"job_name":"C"}`)
	w.edit("jobs", b, `"job_size":2`)
	w.settle()
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","id":%d,"name":"Size","rule":%s}`, sized, size(visit)), 200)
	w.edit("jobs", b, `"job_size":3`)
	w.settle()
	w.later(6 * 24 * time.Hour)
	visits(2)
	w.saw(sized, took, "Done|Added VIS-2|")

	// Two records become one, and each brings a wait along.
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","id":%d,"name":"Size","rule":%s}`, sized, size(`{"do":"wait","days":5},`+visit)), 200)
	w.edit("jobs", b, `"job_size":4`)
	w.settle()
	w.later(24 * time.Hour)
	w.edit("jobs", c, `"job_size":4`)
	w.settle()
	done, e := w.a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	s := w.a.state.clone()
	about := w.a.resource("rule_runs").field("rrn_about").Key
	for _, run := range s.where("rule_runs", about, joinRecord("jobs", c)) {
		s.edit("rule_runs", num(run["id"]))[about] = joinRecord("jobs", b)
	}
	e = w.a.commit(s)
	if done(); e != nil {
		t.Fatal(e)
	}
	w.later(20 * 24 * time.Hour)
	visits(3)
	if got := w.ran(sized); len(got) != 4 || got[2] != took || got[3] != "Done|Added VIS-3|" {
		t.Fatal(got)
	}
	w.op("off", sized, 200)

	// An old run that somebody runs again does not end a newer one.
	twice := w.rule("Twice", `{"of":"jobs","when":{"kind":"changed","field":"job_size"},"then":[{"do":"wait","days":1},`+visit+`,{"do":"wait","days":1},{"do":"run","action":"finish"}]}`, 200)
	d := w.add("jobs", `{"job_name":"D"}`)
	w.edit("jobs", d, `"job_size":1`)
	w.settle()
	w.later(24 * time.Hour)
	visits(4)
	w.edit("jobs", d, `"job_status":"Done"`)
	w.later(24 * time.Hour)
	if got := w.ran(twice); !strings.HasPrefix(got[0], "Failed|") {
		t.Fatal(got)
	}
	w.edit("jobs", d, `"job_status":"Open","job_size":2`)
	w.settle()
	w.op("again", 7, 200)
	w.settle()
	w.later(24 * time.Hour)
	w.later(24 * time.Hour)
	visits(5)
	w.saw(twice, "Skipped|Added VIS-4|Another run for this record took its place|", "Done|Added VIS-5|Finish|")
	w.op("off", twice, 200)

	// The calendar starts each run for itself.
	daily := w.rule("Daily", `{"of":"jobs","when":{"kind":"every","every":"day"},"if":[{"field":"job_name","op":"eq","values":["A"]}],"then":[{"do":"wait","days":3},`+visit+`]}`, 200)
	w.settle()
	w.later(24 * time.Hour)
	w.op("off", daily, 200)
	if got := w.ran(daily); len(got) != 2 || strings.Contains(fmt.Sprint(got), "took its place") {
		t.Fatal(got)
	}
}

// What a wait looks at stays the same: the date of a record that the rule is not
// about any more, and the day that a condition meant.
func TestAutomationsWaitKeepsItsMeaning(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	const note, day = `{"do":"set","values":{"job_note":"Later"}}`, 24 * time.Hour
	due := w.rule("Due", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","field":"job_due"},`+note+`]}`, 200)
	job := w.add("jobs", `{"job_name":"A","job_due":"2027-03-01"}`)
	w.settle()
	w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"save","id":%d,"name":"Due","rule":{"of":"visits","when":{"kind":"created"},"then":[{"do":"set","values":{"vis_name":"X"}}]}}`, due), 200)
	w.edit("jobs", job, `"job_due":"2026-12-26"`)
	w.saw(due, "Paused||2026-12-26T00:00:00Z")
	w.later(3 * day)
	w.is("jobs", job, "job_note", "Later")
	w.op("off", due, 200)

	// The first job is due that day too.
	today := w.rule("Today", `{"of":"jobs","when":{"kind":"every","every":"day"},"if":[{"field":"job_due","op":"eq","values":["today"]}],"then":[{"do":"wait","days":1},`+note+`]}`, 200)
	date := w.now.Format(time.DateOnly)
	stays, moves := w.add("jobs", `{"job_name":"B","job_due":"`+date+`"}`), w.add("jobs", `{"job_name":"C","job_due":"`+date+`"}`)
	w.settle()
	w.edit("jobs", moves, `"job_due":"2027-05-01"`)
	w.later(day)
	w.is("jobs", stays, "job_note", "Later")
	w.is("jobs", moves, "job_note", nil)
	if got := strings.Join(w.ran(today), "\n"); strings.Count(got, "Done|Filled in Note|") != 2 || strings.Count(got, "Skipped|The record did not meet") != 1 {
		t.Fatal(got)
	}
}

// A run that lost the database lets the others go first, and what succeeds is
// forgotten.
func TestAutomationsAfterALostDatabase(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	w.rule("Note", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"set","values":{"job_note":"Seen"}}]}`, 200)
	for _, name := range []string{"A", "B", "C"} {
		w.add("jobs", `{"job_name":"`+name+`"}`)
	}
	w.a.lostRuns = map[int]int{1: 2, 2: 1}
	order := ""
	for _, run := range w.a.automating().waitingRuns(&w.a.state) {
		order += fmt.Sprint(num(run["id"]))
	}
	if order != "321" {
		t.Fatal(order)
	}
	w.settle()
	if len(w.a.lostRuns) != 0 {
		t.Fatal(w.a.lostRuns)
	}
	if !tooSlow(fmt.Errorf("a step: %w", &pgconn.PgError{Code: "57014"})) || tooSlow(&pgconn.PgError{Code: "57P01"}) {
		t.Fatal("a step that takes too long is no lost database")
	}
}

// The page of a record says what waits for it: to whoever may change it, and
// what the steps are only to an administrator.
func TestAutomationsPausedOnTheRecord(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	late := w.rule("Late", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","days":9},{"do":"set","values":{"job_note":"Secret"}}]}`, 200)
	press := w.rule("Mine", `{"of":"jobs","when":{"kind":"button","label":"Later","roles":["solo"]},"then":[{"do":"wait","days":1},{"do":"set","values":{"job_note":"Secret"}}]}`, 200)
	w.rule("Soon", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","days":2},{"do":"set","values":{"job_note":"Seen"}}]}`, 200)
	theirs, yours := w.add("jobs", `{"job_name":"A","job_usr_fk":2}`), w.add("jobs", `{"job_name":"B","job_usr_fk":3}`)
	sees := func(role string, user, job int) string {
		t.Helper()
		out := ""
		for _, x := range w.a.as(Identity{Login: role, User: user, Role: role}).pausedFor("jobs", job) {
			out += fmt.Sprintf("%s %.10s %v %s;", x["name"], x["until"], x["rule"], x["still"])
		}
		return out
	}
	if got := sees("admin", 1, theirs); got != "" {
		t.Fatal("before it waits:", got)
	}
	w.settle()
	all := sees("admin", 1, theirs)
	if !strings.HasPrefix(all, "Soon ") || !strings.Contains(all, "Secret") || !strings.Contains(all, fmt.Sprintf(" %d set ", late)) || strings.Count(all, ";") != 2 {
		t.Fatal(all)
	}
	// This role changes no jobs, and has a button.
	if got := sees("solo", 3, yours); got != "" {
		t.Fatal(got)
	}
	w.post("solo", "/api/automations/press", fmt.Sprintf(`{"id":%d,"record":"jobs/%d"}`, press, yours), 200)
	w.settle()
	if got := sees("solo", 3, yours); !strings.HasPrefix(got, "Mine ") || !strings.HasSuffix(got, " 0 ;") || strings.Count(got, ";") != 1 {
		t.Fatal(got)
	}
	solo := w.a.as(Identity{Login: "solo", User: 3, Role: "solo"})
	policy := *solo.policy
	policy.Edit = append([]string{"jobs"}, policy.Edit...)
	solo.policy = &policy
	if got := solo.pausedFor("jobs", yours); len(got) != 3 || got[0]["still"] != "" || got[0]["rule"] != 0 {
		t.Fatal(got)
	}
	// A wait that follows a date tells what that date is.
	due := w.rule("Due", `{"of":"jobs","when":{"kind":"changed","field":"job_size"},"then":[{"do":"wait","field":"job_due"},{"do":"set","values":{"job_note":"Seen"}}]}`, 200)
	w.edit("jobs", yours, `"job_due":"2027-05-19","job_size":4`)
	w.settle()
	until := func() string {
		for _, x := range solo.pausedFor("jobs", yours) {
			if x["name"] == "Due" {
				return "at " + argString(x, "until")
			}
		}
		return "none"
	}
	solo = w.a.as(Identity{Login: "solo", User: 3, Role: "solo"})
	solo.policy = &policy
	if got := until(); !strings.HasPrefix(got, "at 2027-05-1") {
		t.Fatal(got)
	}
	policy.Hidden = map[string][]string{"jobs": {"job_due"}}
	if got := until(); got != "at " {
		t.Fatal(got)
	}
	w.op("off", due, 200)
	// Records of others, the guests of a page and a record that is not there.
	if got := sees("solo", 3, theirs) + sees("admin", 0, theirs) + sees("admin", 1, 99); got != "" {
		t.Fatal(got)
	}
	w.later(2 * 24 * time.Hour)
	if got := sees("admin", 1, theirs); strings.Count(got, ";") != 1 || !strings.HasPrefix(got, "Late ") {
		t.Fatal(got)
	}
	w.op("off", late, 200)
	if got := sees("admin", 1, theirs); got != "" {
		t.Fatal(got)
	}
}

// A page that shows an earlier wait does not skip the next one, and a run that
// goes on cannot be stopped any more.
func TestAutomationsGoOnFromAnOldPage(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	id := w.rule("Two waits", `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait","days":5},{"do":"set","values":{"job_note":"One"}},{"do":"wait","days":30},{"do":"set","values":{"job_note":"Two"}}]}`, 200)
	job := w.add("jobs", `{"job_name":"A"}`)
	w.settle()
	shown := func() string {
		return argString(w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automationRuns(id, "", 5)[0], "until")
	}
	now := func(until string, status int) string {
		return w.post("boss", "/api/automations", fmt.Sprintf(`{"op":"now","id":1,"until":%q}`, until), status)
	}
	first := shown()
	now(first, 200)
	if said := w.post("boss", "/api/automations", `{"op":"leave","id":1}`, 422); !strings.Contains(said, "cannot be stopped") {
		t.Fatal(said)
	}
	w.settle()
	w.is("jobs", job, "job_note", "One")
	now(first, 422)
	w.settle()
	w.is("jobs", job, "job_note", "One")
	now(shown(), 200)
	w.settle()
	w.is("jobs", job, "job_note", "Two")
}
