package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An event tells another system what somebody chose, and nothing else.
func TestOutgoingEvents(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	outer := newStandIn(t)
	at, _ := url.Parse(outer.URL)
	dir := bureau(t)
	change := func(name string, pairs ...string) {
		t.Helper()
		path := filepath.Join(dir, name)
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		text := string(raw)
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(text, pairs[i]) != 1 {
				t.Fatal(pairs[i])
			}
			text = strings.Replace(text, pairs[i], pairs[i+1], 1)
		}
		if e = os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	field := func(name, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":"string","description":"A field.","optional":true%s},`, name, name[4:], more)
	}
	change("registry.json", `{"name":"job_due",`, field("job_mail", `,"privacy":{"class":"personal","subject":"customer","purpose":"sales"}`)+field("job_code", `,"limit":40`)+field("job_serials", `,"limit":8000`)+field("job_words", `,"privacy":{"class":"text","subject":"customer","purpose":"sales"}`)+field("job_pin", `,"private":true,"privacy":{"class":"restricted","subject":"company","purpose":"security"}`)+`{"name":"job_due",`,
		fmt.Sprintf(`{"name":"vis_job_fk","label":%q,"type":"integer","description":"A field.","optional":true}`, label("job_fk")), `{"name":"vis_job_fk","label":"Job","type":"integer","description":"A field."}`,
		`{"name":"vis_day",`, field("vis_phone", `,"privacy":{"class":"personal","subject":"customer","purpose":"sales"}`)+`{"name":"vis_day",`)
	change("app.json", `"Automations":{`, `"Lines":{"visits":{"Parent":"jobs","Link":"vis_job_fk","Maximum":50}},"Automations":{"Codes":["job_serials"],`, `"Resources":["jobs","visits"]`, `"Resources":["jobs"]`, `"Shared":["jobs","visits","users"]`, `"Shared":["jobs","users"]`)
	o := Options{Dir: dir, DatabaseURL: os.Getenv("BK_AUTOMATIONS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }, FileDirectory: t.TempDir(), InsideServices: []string{at.Host},
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "chief", User: 3, Role: "admin", Secret: "chief"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}}}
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
	runs := func() {
		t.Helper()
		for more, e := true, error(nil); more; {
			if more, e = d.a.runAutomations(); e != nil {
				t.Fatal(e)
			}
		}
	}
	calls := func() {
		t.Helper()
		for more, e := true, error(nil); more; {
			if more, e = d.a.makeCalls(context.Background()); e != nil {
				t.Fatal(e)
			}
		}
	}
	ask := func(who, body string, status int) string {
		t.Helper()
		return d.post(who, "/api/automations", body, status)
	}
	got := func() Row {
		t.Helper()
		list := outer.take()
		if len(list) != 1 {
			t.Fatal("wanted one event", list)
		}
		var x Row
		if e := json.Unmarshal([]byte(list[0]["body"]), &x); e != nil {
			t.Fatal(e, list)
		}
		return x
	}
	rule := func(when, event string) string {
		return fmt.Sprintf(`{"op":"save","name":"Tell the shop","rule":{"of":"jobs","when":%s,"then":[{"do":"event","service":1,"event":%s}]}}`, when, event)
	}
	ask("boss", fmt.Sprintf(`{"op":"service-save","name":"The shop","address":%q,"sign":"short"}`, outer.URL), 422)
	ask("boss", fmt.Sprintf(`{"op":"service-save","name":"The shop","address":%q,"sign":"a key of both sides"}`, outer.URL), 200)

	// Personal data needs a choice of its own, and secrets never go.
	for event, words := range map[string]string{
		`{"fields":["job_mail"]}`:                                       "personal data",
		`{"fields":["job_words"]}`:                                      "personal data",
		`{"fields":["job_pin"]}`:                                        "cannot hold",
		`{"personal":["job_pin"]}`:                                      "cannot hold",
		`{"fields":["job_none"]}`:                                       "cannot hold",
		`{"fields":["job_name","job_name"]}`:                            "only once",
		`{"lines":[{"of":"users","fields":["usr_name"]}]}`:              "no such lines",
		`{"lines":[{"of":"visits","fields":["vis_name","vis_phone"]}]}`: "personal data",
		`null`: "choose what goes along",
	} {
		if said := ask("boss", rule(`{"kind":"created"}`, event), 422); !strings.Contains(strings.ToLower(said), strings.ToLower(words)) {
			t.Fatal(event, said)
		}
	}
	ask("clerk", rule(`{"kind":"created"}`, `{"fields":["job_name"]}`), 403)
	ask("boss", rule(`{"kind":"any"}`, `{"fields":["job_name","job_size","job_usr_fk","job_note","job_code","job_serials"],"lines":[{"of":"visits","fields":["vis_name"]}]}`), 200)
	if words := fmt.Sprint(d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automations()[0]["words"]); !strings.Contains(words, "anything changes") || !strings.Contains(words, "The shop with 7 fields") {
		t.Fatal(words)
	}
	d.post("boss", "/api/jobs", `{"job_name":"Pump","job_size":4,"job_usr_fk":2,"job_mail":"ann@pump.example","job_note":"First","job_code":"8712345678906","job_serials":"8712345678906, 8712345678913","visits":[{"vis_name":"Look","vis_phone":"555-0100"}]}`, 200)
	runs()
	calls()
	if list := outer.take(); len(list) != 0 {
		t.Fatal("a new one is no change", list)
	}
	edit := func(id int, values string) {
		t.Helper()
		v := num(d.a.state.find("jobs", id)["version"])
		d.patch("clerk", fmt.Sprintf("/api/jobs/%d", id), fmt.Sprintf(`{"job_version":%d,%s}`, v, values))
	}
	edit(1, `"job_note":"Ask Ann at ann@pump.example"`)
	runs()
	// What waits is encrypted, and says nothing about who it is about.
	waiting := argString(d.a.automating().dialing().full.state.all("calls")[0], "request")
	if !strings.Contains(waiting, "sealed") || strings.Contains(waiting, "Pump") || strings.Contains(waiting, "redacted") {
		t.Fatal(waiting)
	}
	calls()
	x := got()
	record := x["record"].(map[string]any)
	if x["event"] != "any" || x["type"] != "jobs" || x["name"] != "Tell the shop" || record["job_name"] != "Pump" || record["job_size"] != 4.0 || fmt.Sprint(record["job_usr_fk"]) != "map[id:2 name:Ben number:USR-2]" || fmt.Sprint(record["visits"]) != "[map[id:1 number:VIS-1 vis_name:Look]]" {
		t.Fatal(x)
	}
	// A barcode looks like a telephone number and is none.
	if record["job_code"] != "8712345678906" || record["job_serials"] != "8712345678906, 8712345678913" {
		t.Fatal(record)
	}
	// Nor does personal data slip out in the words of somebody.
	if raw := string(encode(x)); strings.Contains(raw, "ann@") || strings.Contains(raw, "job_mail") || strings.Contains(raw, "555") || !strings.Contains(raw, "Ask Ann") {
		t.Fatal(raw)
	}

	// With the choice it goes along as it is, also in the lines.
	ask("boss", strings.Replace(rule(`{"kind":"changed","field":"job_status","to":["Done"]}`, `{"fields":["job_status"],"personal":["job_mail"],"lines":[{"of":"visits","personal":["vis_phone"]}]}`), `"op":"save"`, `"op":"save","id":1`, 1), 200)
	if words := fmt.Sprint(d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automations()[0]["words"]); !strings.Contains(words, "also personal data: mail, phone") {
		t.Fatal(words)
	}
	if said := ask("boss", strings.Replace(rule(`{"kind":"any"}`, `{"personal":["job_mail"]}`), `"op":"save"`, `"op":"try"`, 1), 200); !strings.Contains(said, "ann@pump.example") {
		t.Fatal(said)
	}
	outer.say(503)
	ask("boss", `{"op":"service-save","id":1,"name":"The shop","repeats":true}`, 200)
	edit(1, `"job_status":"Done"`)
	runs()
	calls()
	now = now.Add(2 * time.Minute)
	calls()
	list := outer.take()
	if len(list) != 2 || list[0]["key"] != list[1]["key"] || list[0]["body"] != list[1]["body"] || !strings.Contains(list[0]["body"], "ann@pump.example") || !strings.Contains(list[0]["body"], "555-0100") {
		t.Fatal(list)
	}
	if want := signature("a key of both sides", list[1]["stamp"], list[1]["body"]); list[1]["stamp"] == "" || list[1]["signed"] != want {
		t.Fatal(list[1], want)
	}
	if call := d.a.automating().dialing().full.state.all("calls"); call[len(call)-1]["request"] != nil {
		t.Fatal("what was sent stays here", call)
	}

	// Somebody who is erased is not sent any more.
	edit(1, `"job_status":"Open"`)
	edit(1, `"job_status":"Done"`)
	runs()
	s := d.a.state.clone()
	d.a.forgetCalls(&s, "jobs/1")
	all := s.all("calls")
	if y := all[len(all)-1]; y["status"] != callLeft || y["request"] != nil {
		t.Fatal(y)
	}
	calls()
	outer.take()

	// Whoever made it has to be an administrator still when it goes out.
	d.a.opt.Identities[0].Role = "clerk"
	edit(1, `"job_status":"Open"`)
	edit(1, `"job_status":"Done"`)
	runs()
	calls()
	if list := outer.take(); len(list) != 0 {
		t.Fatal(list)
	}
	if broken := fmt.Sprint(d.a.as(Identity{Login: "chief", User: 3, Role: "admin"}).automationRuns(1, runFailed, 5)); !strings.Contains(broken, "no longer an administrator") {
		t.Fatal(broken)
	}

	// Another administrator saves it again, and then it is theirs.
	again := strings.Replace(rule(`{"kind":"changed","field":"job_status","to":["Done"]}`, `{"personal":["job_mail"]}`), `"op":"save"`, `"op":"save","id":1`, 1)
	ask("chief", again, 200)
	done := func(events int) {
		t.Helper()
		edit(1, `"job_status":"Open"`)
		edit(1, `"job_status":"Done"`)
		runs()
		calls()
		if list := outer.take(); len(list) != events {
			t.Fatal(list)
		}
	}
	done(1)
	d.a.opt.Identities[0].Role, d.a.opt.Identities[1].Role = "admin", "clerk"
	done(0)
}
