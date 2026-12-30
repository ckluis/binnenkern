package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// strict is the bureau with rules for saving, an import and a role that misses
// a field.
func strict(t *testing.T) string {
	t.Helper()
	dir := bureau(t)
	change := func(name string, pairs ...string) {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		text := string(b)
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(text, pairs[i]) != 1 {
				t.Fatal("not once in ", name, ": ", pairs[i])
			}
			text = strings.Replace(text, pairs[i], pairs[i+1], 1)
		}
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	change("registry.json", `{"route":"services",`, `{"route":"save_rules","table":"save_rule_svr","fields":[{"name":"svr_id","label":"ID","type":"integer","description":"A field."},{"name":"svr_version","label":"Version","type":"integer","description":"A field."},{"name":"svr_say","label":"Sentence","type":"string","description":"A field.","limit":200},{"name":"svr_on","label":"On","type":"boolean","description":"A field."},{"name":"svr_rule","label":"Rule","type":"string","description":"A field.","limit":16000},{"name":"svr_usr_fk","label":"Made by","type":"integer","description":"A field.","optional":true}]},{"route":"services",`)
	change("registry.json", `"name":"job_note",`, `"name":"job_phone","label":"Phone","type":"string","description":"A field.","optional":true,"privacy":{"class":"personal","subject":"customer","purpose":"sales"}},{"name":"job_note",`)
	change("app.json", `"Automations":{"Page":"rules",`, `"SaveRules":{"Resource":"save_rules","Say":"svr_say","On":"svr_on","Rule":"svr_rule","Person":"svr_usr_fk","Resources":["jobs"]},
	"Imports":{"jobs":{"Fields":["job_name","job_size","job_note"],"Key":["job_name"],"Names":{"job_name":["Name"],"job_size":["Size"],"job_note":["Note"]}}},
	"Automations":{"Page":"rules",`,
		`"Policies":{`, `"Policies":{"blind":{"Shared":["jobs","users"],"Create":["jobs"],"Edit":["jobs"],"Pages":["jobs"],"Hidden":{"jobs":["job_size"]}},`)
	change("pages/jobs/index.html", `{{len .rows}}`, `{{len .rows}}{{range saveRules}}[{{.id}} {{.on}} {{.words}} {{.breaking}} {{.problem}}]{{end}}{{with saveRule 1}}({{.say}} {{.breaking}} {{len .records}} {{.unseen}}){{end}}`)
	return dir
}

func TestSaveRules(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: strict(t), DatabaseURL: os.Getenv("BK_AUTOMATIONS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }, Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}, {Login: "worker", User: 3, Role: "blind", Secret: "blind"}}}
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
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	defer func() { d.a.Close() }()
	jobs := 0
	job := func(token, more string) int {
		t.Helper()
		d.post(token, "/api/jobs", `{"job_name":"Pump"`+more+`}`, 200)
		jobs++
		return jobs
	}
	edit := func(token string, id int, more string, status int) string {
		t.Helper()
		out, _ := d.send(token, "PATCH", fmt.Sprintf("/api/jobs/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"job_version":%v,%s}`, d.a.state.find("jobs", id)["version"], more)), status)
		return out
	}
	const large = `{"of":"jobs","if":[{"field":"job_size","op":"gt","values":["50"]},{"field":"job_note","op":"missing"}]}`
	const say = "Large work needs a note"
	old := job("clerk", `,"job_size":80`)

	// Only an administrator makes them, and only ones that can work.
	d.post("clerk", "/api/save-rules", `{"op":"save","say":"No","rule":`+large+`}`, 403)
	d.get("clerk", "/api/save-rules", 403)
	for _, bad := range []string{`{"of":"jobs","if":[]}`, `{"of":"users","if":[{"field":"usr_name","op":"eq","values":["X"]}]}`, `{"of":"jobs","if":[{"field":"job_size","op":"gt","values":["many"]}]}`, `{"of":"jobs","if":[{"field":"job_colour","op":"missing"}]}`} {
		d.post("boss", "/api/save-rules", `{"op":"save","say":"No","rule":`+bad+`}`, 422)
	}
	d.post("boss", "/api/save-rules", `{"op":"save","say":" ","rule":`+large+`}`, 422)

	// Whoever makes one hears first how many break it already.
	says(t, d.post("boss", "/api/save-rules", `{"op":"try","rule":`+large+`}`, 200), `"count":1`, "JOB-1")
	d.post("boss", "/api/save-rules", `{"op":"save","say":"`+say+`.","rule":`+large+`}`, 200)
	says(t, d.get("boss", "/jobs", 200), "[1 true", "is more than 50", " 1 ]", "("+say+" 1 1 [Blind])")
	keepsQuiet(t, d.get("clerk", "/jobs", 200), say)

	// A form, a change of one field and a list of many.
	says(t, d.post("clerk", "/api/jobs", `{"job_name":"Pump","job_size":60}`, 422), say)
	fine := job("clerk", `,"job_size":60,"job_note":"Two people"`)
	says(t, edit("clerk", fine, `"job_note":null`, 422), say)
	small := job("clerk", `,"job_size":5`)
	says(t, edit("boss", small, `"job_size":51`, 422), say)
	edit("clerk", small, `"job_size":50`, 200)

	// What broke it before changes in everything else.
	edit("clerk", old, `"job_name":"Old pump"`, 200)
	says(t, edit("clerk", old, `"job_size":90`, 422), say)
	edit("clerk", old, `"job_note":"Known"`, 200)
	edit("clerk", old, `"job_name":"Older pump"`, 200)

	// Somebody who misses a field of the rule reads nothing about it, also with a
	// login that the application uses for itself.
	out := edit("blind", fine, `"job_note":null`, 422)
	says(t, out, "Ask them about rule 1")
	keepsQuiet(t, out, say, "ize")

	// An import says it at the row, and keeps the others.
	in := `{"text":"Name,Size,Note\nA,70,\nB,70,Yes\nC,3,\n","columns":["job_name","job_size","job_note"]`
	var seen struct {
		Counts map[string]int
		Rows   []struct{ State, Problem string }
	}
	if e := json.Unmarshal([]byte(d.post("clerk", "/import/jobs/preview", in+`}`, 200)), &seen); e != nil {
		t.Fatal(e)
	}
	if seen.Counts["wrong"] != 1 || seen.Counts["new"] != 2 || seen.Rows[0].Problem != say {
		t.Fatal(seen)
	}
	d.post("clerk", "/import/jobs", in+`}`, 200)
	jobs += 2

	// The step of an automation fails, with the reason for who made it.
	d.post("boss", "/api/automations", `{"op":"save","name":"Grow","rule":{"of":"jobs","when":{"kind":"changed","field":"job_due"},"then":[{"do":"set","values":{"job_size":99}}]}}`, 200)
	edit("clerk", small, `"job_due":"2026-12-31"`, 200)
	for more := true; more; {
		if more, e = d.a.runAutomations(); e != nil {
			t.Fatal(e)
		}
	}
	if x := d.a.state.find("jobs", small); x["size"] != 50.0 {
		t.Fatal(x)
	}
	says(t, string(encode(d.a.state.all("rule_runs"))), "Failed", say)

	// What the application does on its own goes through, and the page counts it.
	done, e := d.a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	d.a.principal = "worker"
	s := d.a.state.clone()
	if _, e = d.a.applyDocument(&s, *d.a.resource("jobs"), 0, Row{"job_name": "From an email", "job_size": 70.0}, true, ""); e == nil {
		e = d.a.commit(s)
	}
	done()
	if e != nil {
		t.Fatal(e)
	}
	says(t, d.get("boss", "/jobs", 200), " 1 ]")

	// Customers read a sentence of their own.
	r := d.a.resource("jobs")
	x := d.a.saveRulesOn(&d.a.state)["jobs"][0]
	if e := d.a.refusal(r, x, Identity{}, portalWord+"/contact-4", ""); strings.Contains(e.Error(), say) {
		t.Fatal(e)
	}
	d.post("boss", "/api/save-rules", `{"op":"save","id":1,"say":"`+say+`","outside":"Tell us more","rule":`+large+`}`, 200)
	if e := d.a.refusal(r, d.a.saveRulesOn(&d.a.state)["jobs"][0], Identity{}, portalWord+"/contact-4", ""); e.Error() != "Tell us more" {
		t.Fatal(e)
	}

	// A rule can ask whether a personal field is filled in, and never what it says.
	d.post("boss", "/api/save-rules", `{"op":"save","say":"No","rule":{"of":"jobs","if":[{"field":"job_phone","op":"nonsense","values":["555"]}]}}`, 200)
	says(t, string(encode(d.a.state.find("save_rules", 2))), "missing")
	keepsQuiet(t, string(encode(d.a.state.find("save_rules", 2))), "555")
	says(t, d.post("clerk", "/api/jobs", `{"job_name":"Pump"}`, 422), "about rule 2")
	says(t, d.post("boss", "/api/jobs", `{"job_name":"Pump"}`, 422), "No")
	says(t, d.post("boss", "/api/jobs", `{"job_name":"Pump","job_phone":" "}`, 422), "No")
	d.post("boss", "/api/jobs", `{"job_name":"Pump","job_phone":"555"}`, 200)
	d.post("boss", "/api/save-rules", `{"op":"delete","id":2}`, 200)

	// Off, on again after a restart, and gone.
	d.post("boss", "/api/save-rules", `{"op":"off","id":1}`, 200)
	edit("clerk", fine, `"job_note":null`, 200)
	d.post("boss", "/api/save-rules", `{"op":"on","id":1}`, 200)
	d.a.Close()
	if d.a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	says(t, d.post("clerk", "/api/jobs", `{"job_name":"Pump","job_size":60}`, 422), say)
	d.post("boss", "/api/save-rules", `{"op":"delete","id":1}`, 200)
	d.post("clerk", "/api/jobs", `{"job_name":"Pump","job_size":60}`, 200)
}

func keepsQuiet(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(text, p) {
			t.Fatalf("%q is in %.900s", p, text)
		}
	}
}

func says(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Fatalf("%q is not in %.900s", p, text)
		}
	}
}

// A sentence of an administrator is no text of the application, so no word in it
// gets translated: "of" is another word in Dutch.
func TestRefusalStaysAsWritten(t *testing.T) {
	all, e := readLanguages(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	const say = "Vul een adres of een nummer in"
	ownSentences.Store(say, true)
	const long = "Let op: vul een adres of een nummer in"
	ownSentences.Store(long, true)
	for _, s := range []string{say, "ORD-4: " + say, long, "ORD-4: " + long} {
		if got := all["nl"].message(s); got != s {
			t.Fatal(got)
		}
	}
	if got := all["nl"].message("CON-2: A rule of an administrator does not allow this. Ask them about rule 4"); got != "CON-2: Een regel van een beheerder staat dit niet toe. Vraag naar regel 4" {
		t.Fatal(got)
	}
}
