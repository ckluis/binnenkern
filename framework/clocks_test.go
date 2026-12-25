package binnenkern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const helpSecret = "a secret that only the two of us know"

// helpdesk is an application with tickets, two clocks on each, service levels
// by priority, opening hours, and email that opens and continues tickets.
func helpdesk(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	const own = `,"privacy":{"class":"personal","subject":"contact","purpose":"help"}`
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	kept, states := `,"optional":true,"derived":true`, `,"optional":true,"derived":true,"enum":["Running","Paused","Met","Missed","Done"]`
	clock := func(p string) []string {
		return []string{field("tic_"+p+"_since", "string", kept), field("tic_"+p+"_spent", "number", kept), field("tic_"+p+"_due", "string", kept), field("tic_"+p+"_stopped", "string", kept), field("tic_"+p+"_state", "string", states)}
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("shops", "shop_shp", "shp", field("shp_name", "string", ""), field("shp_email", "string", `,"optional":true`)),
		table("times", "time_tms", "tms", field("tms_name", "string", "")),
		table("openings", "opening_opn", "opn", field("opn_tms_fk", "integer", ""), field("opn_position", "integer", ""), field("opn_day", "string", `,"enum":["Monday","Tuesday","Wednesday","Thursday","Friday"]`), field("opn_from", "string", ""), field("opn_to", "string", "")),
		table("closings", "closing_cls", "cls", field("cls_tms_fk", "integer", ""), field("cls_position", "integer", ""), field("cls_date", "date", "")),
		table("levels", "level_lvl", "lvl", field("lvl_name", "string", ""), field("lvl_tms_fk", "integer", `,"optional":true`)),
		table("promises", "promise_prm", "prm", field("prm_lvl_fk", "integer", ""), field("prm_position", "integer", ""), field("prm_priority", "string", `,"enum":["High","Low"]`), field("prm_answer", "number", `,"optional":true`), field("prm_solve", "number", `,"optional":true`)),
		table("tickets", "ticket_tic", "tic", append(append([]string{field("tic_name", "string", `,"limit":40`), field("tic_text", "string", `,"optional":true`), field("tic_from", "string", `,"optional":true`+own),
			field("tic_shp_fk", "integer", `,"optional":true`), field("tic_psn_fk", "integer", `,"optional":true`), field("tic_usr_fk", "integer", `,"optional":true`),
			field("tic_status", "string", `,"enum":["Open","Waiting","Solved"],"default":"Open"`), field("tic_answered", "boolean", `,"default":false`), field("tic_late", "boolean", `,"default":false`), field("tic_priority", "string", `,"enum":["High","Low"],"default":"Low"`),
			field("tic_lvl_fk", "integer", `,"default":1`), field("tic_tms_fk", "integer", `,"optional":true,"derived":true,"from":"tic_lvl_fk.lvl_tms_fk"`),
			field("tic_prm_fk", "integer", `,"optional":true,"derived":true,"infer":{"match":{"prm_lvl_fk":"tic_lvl_fk","prm_priority":"tic_priority"},"always":true,"look":true}`),
			field("tic_answer_hours", "number", `,"optional":true,"derived":true,"from":"tic_prm_fk.prm_answer"`), field("tic_solve_hours", "number", `,"optional":true,"derived":true,"from":"tic_prm_fk.prm_solve"`),
			field("tic_sold", "date", `,"optional":true`), field("tic_months", "integer", `,"optional":true`), field("tic_until", "date", kept+`,"ends":{"from":"tic_sold","months":"tic_months"}`)}, clock("answer")...), clock("solve")...)...),
		table("notes", "note_not", "not", field("not_tic_fk", "integer", `,"optional":true,"unless":"not_shp_fk"`), field("not_shp_fk", "integer", `,"optional":true`)),
		table("persons", "person_psn", "psn", field("psn_name", "string", own), field("psn_email", "string", own), field("psn_shp_fk", "integer", "")),
		table("files", "file_fil", "fil", field("fil_about", "string", `,"any":true`), field("fil_usr_fk", "integer", `,"optional":true`), field("fil_at", "string", ""), field("fil_title", "string", own), field("fil_type", "string", ""), field("fil_size", "integer", ""), field("fil_store", "string", `,"optional":true`), field("fil_key", "string", `,"optional":true`+own), field("fil_removed", "boolean", "")),
		table("emails", "email_eml", "eml", field("eml_about", "string", `,"any":true`), field("eml_usr_fk", "integer", `,"optional":true`), field("eml_at", "string", ""), field("eml_from", "string", `,"optional":true`+own), field("eml_key", "string", `,"optional":true`), field("eml_to", "string", own), field("eml_copy", "string", `,"optional":true`+own),
			field("eml_subject", "string", `,"limit":250`+own), field("eml_body", "string", `,"limit":2000`+own), field("eml_styled", "string", `,"optional":true,"limit":4000`+own), field("eml_files", "string", `,"optional":true`), field("eml_status", "string", `,"enum":["queued","sending","sent","kept","failed","canceled","received","read"],"default":"queued"`), field("eml_detail", "string", `,"optional":true`+own), field("eml_tries", "integer", ""), field("eml_next", "string", `,"optional":true`), field("eml_then", "string", `,"optional":true`)),
		table("letters", "letter_ltr", "ltr", field("ltr_name", "string", ""), field("ltr_for", "string", `,"enum":["tickets"],"default":"tickets"`), field("ltr_subject", "string", ""), field("ltr_body", "string", "")),
		table("runs", "run_run", "run", field("run_schedule", "string", ""), field("run_status", "string", `,"enum":["Running","Ran","Paused","Resumed"]`), field("run_day", "date", ""), field("run_at", "string", ""), field("run_usr_fk", "integer", `,"optional":true`), field("run_done", "integer", ""), field("run_failed", "integer", ""), field("run_detail", "string", `,"optional":true,"limit":4000`)),
	}, ",") + "]"
	app := `{"name":"Help","home":"/tickets","IdentityResource":"users","DefaultUser":1,"TimeZone":"Europe/Berlin",
	"Views":{"tickets":{"open":[{"Field":"tic_status","Op":"eq","Values":["Open"]}],"solved":[{"Field":"tic_status","Op":"eq","Values":["Solved"]}],"waiting":[{"Field":"tic_status","Op":"eq","Values":["Waiting"]}],"unsolved":[{"Field":"tic_status","Op":"not","Values":["Solved"]}],
		"answered":[{"Field":"tic_answered","Op":"eq","Values":["true"]}],"calm":[{"Field":"tic_late","Op":"eq","Values":["false"]}],"late":[{"Field":"tic_answer_due","Op":"lt","Values":["now"]}],"near":[{"Field":"tic_answer_due","Op":"lt","Values":["in4hours"]}]}},
	"Lines":{"openings":{"Parent":"times","Link":"opn_tms_fk","Position":"opn_position"},"closings":{"Parent":"times","Link":"cls_tms_fk","Position":"cls_position"},"promises":{"Parent":"levels","Link":"prm_lvl_fk","Position":"prm_position"}},
	"Clocks":{"Hours":{"Resource":"times","Days":{"Resource":"openings","Day":"opn_day","From":"opn_from","To":"opn_to"},"Closed":{"Resource":"closings","Date":"cls_date"}},"Items":{
		"answer":{"Label":"First answer","Resource":"tickets","Done":"answered","Target":"tic_answer_hours","Calendar":"tic_tms_fk","Since":"tic_answer_since","Spent":"tic_answer_spent","Due":"tic_answer_due","Stopped":"tic_answer_stopped","State":"tic_answer_state"},
		"solve":{"Label":"Solution","Resource":"tickets","Done":"solved","Paused":"waiting","Target":"tic_solve_hours","Calendar":"tic_tms_fk","Since":"tic_solve_since","Spent":"tic_solve_spent","Due":"tic_solve_due","Stopped":"tic_solve_stopped","State":"tic_solve_state"}}},
	"Files":{"Resource":"files","About":"fil_about","Author":"fil_usr_fk","At":"fil_at","Title":"fil_title","Type":"fil_type","Size":"fil_size","Store":"fil_store","Key":"fil_key","Removed":"fil_removed","MaxMegabytes":1},
	"Mail":{"Emails":{"Resource":"emails","About":"eml_about","Author":"eml_usr_fk","At":"eml_at","From":"eml_from","Key":"eml_key","To":"eml_to","Copy":"eml_copy","Subject":"eml_subject","Body":"eml_body","Files":"eml_files","Status":"eml_status","Detail":"eml_detail","Tries":"eml_tries","Next":"eml_next","Then":"eml_then","Styled":"eml_styled"},
		"Templates":{"Resource":"letters","Name":"ltr_name","For":"ltr_for","Subject":"ltr_subject","Body":"ltr_body"},
		"Addresses":{"shops":"shp_email"},"People":{"Resource":"persons","Address":"psn_email","Parties":{"shops":"psn_shp_fk"}},
		"Records":{"tickets":{"Party":"tic_shp_fk","Then":"answer","Back":"unanswer","Subject":"Re: {title} [{number}]","Body":"Hello {first name},\n\n{me}"},"shops":{"Subject":"About you","Body":"Hello"}},
		"Incoming":{"Opens":"tickets","Values":{"tic_name":"{subject}","tic_text":"{text}","tic_from":"{address}"},"Party":"tic_shp_fk","Person":"tic_psn_fk","Then":{"tickets":"hear"},"Subject":"We have your question [{number}]","Body":"Thank you. The number is {number}."}},
	"Schedules":{"Page":"schedules","Log":{"Resource":"runs","Schedule":"run_schedule","Status":"run_status","Day":"run_day","At":"run_at","Person":"run_usr_fk","Done":"run_done","Failed":"run_failed","Detail":"run_detail"},"Items":{
		"late":{"Label":"Late answers","Resource":"tickets","Scope":"calm","Do":"raise","Date":"tic_answer_due"}}},
	"Inbox":{"Sources":[{"Name":"due","Label":"Answers due","Resource":"tickets","Scope":"near","Due":"tic_answer_due","Roles":["helper"]}]},
	"Actions":{"answer":{"Description":"Answered.","Resource":"tickets","Scope":"unsolved","Set":{"tic_status":"Waiting","tic_answered":true}},"unanswer":{"Description":"The answer did not go out.","Resource":"tickets","Scope":"waiting","Set":{"tic_status":"Open","tic_answered":false}},"hear":{"Description":"The customer wrote.","Resource":"tickets","Set":{"tic_status":"Open"}},
		"solve":{"Description":"Solved.","Resource":"tickets","Scope":"unsolved","Set":{"tic_status":"Solved","tic_answered":true}},"raise":{"Description":"Late.","Resource":"tickets","Scope":"calm","Set":{"tic_late":true}}},
	"Policies":{"helper":{"Shared":["users","shops","persons","tickets","times","levels"],"Create":["tickets"],"Edit":["tickets"],"Email":["tickets","shops"],"Actions":["answer","unanswer","solve"],"Pages":["tickets"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],"shops":[{"id":1,"version":1,"name":"Acme","email":"office@acme.example"}],"persons":[{"id":1,"version":1,"name":"Zoe Ash","email":"zoe@acme.example","shp_fk":1}],
			"times":[{"id":1,"version":1,"name":"Office"}],"openings":[` + strings.Join([]string{opening(1, "Monday", "09:00", "12:00"), opening(2, "Monday", "13:00", "17:00"), opening(3, "Tuesday", "09:00", "17:00"), opening(4, "Wednesday", "09:00", "17:00"), opening(5, "Thursday", "09:00", "17:00"), opening(6, "Friday", "09:00", "17:00")}, ",") + `],
			"closings":[{"id":1,"version":1,"tms_fk":1,"position":1,"date":"2026-12-25"}],"levels":[{"id":1,"version":1,"name":"Standard","tms_fk":1},{"id":2,"version":1,"name":"Always"}],
			"promises":[{"id":1,"version":1,"lvl_fk":1,"position":1,"priority":"High","answer":2,"solve":8},{"id":2,"version":1,"lvl_fk":1,"position":2,"priority":"Low","answer":8,"solve":24},{"id":3,"version":1,"lvl_fk":2,"position":1,"priority":"High","answer":1}]}`,
		"pages/tickets/index.html": `<main source="tickets" live>{{len .rows}}</main>`,
		"pages/tickets/[id].html":  `<main source="tickets" record=":id" live>{{tic_name}} {{range clocks "tickets" .}}[{{.label}} {{.state}} {{.spent}} {{.left}} {{.tone}}]{{end}}</main>`,
		"pages/schedules.html":     `<main live>{{range schedules}}{{.label}} {{.next}}{{end}}</main>`} {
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
func opening(id int, day, from, to string) string {
	return fmt.Sprintf(`{"id":%d,"version":1,"tms_fk":1,"position":%d,"day":%q,"from":%q,"to":%q}`, id, id, day, from, to)
}

func TestClocksAndIncomingMailAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Done":"answered"`, `"Done":"other"`, "unknown view"},
		{`"Done":"answered"`, `"Done":"late"`, "do not change with the day"},
		{`"Paused":"waiting"`, `"Paused":""`, ""},
		{`"Target":"tic_answer_hours"`, `"Target":"tic_name"`, "number of hours"},
		{`"Calendar":"tic_tms_fk"`, `"Calendar":"tic_shp_fk"`, "link to opening hours"},
		{`"Since":"tic_answer_since"`, `"Since":"tic_text"`, "derived field of its own"},
		{`"State":"tic_answer_state"`, `"State":"tic_answer_stopped"`, "derived field of its own"},
		{`"Day":"opn_day"`, `"Day":"opn_from"`, "opening hours need a weekday"},
		{`"look":true`, `"look":false`, "invalid inference"},
		{`"months":"tic_months"`, `"months":"tic_name"`, "number of months"},
		{`"unless":"not_shp_fk"`, `"unless":"not_id"`, "cannot depend on"},
		{`"Date":"tic_answer_due"`, `"Date":"tic_name"`, "follows no date"},
		{`"Due":"tic_answer_due","Roles"`, `"Due":"tic_name","Roles"`, "inbox source due"},
		{`"Opens":"tickets"`, `"Opens":"persons"`, "cannot answer by email"},
		{`"tic_text":"{text}"`, `"tic_text":"{body}"`, "unknown word"},
		{`"tic_text":"{text}"`, `"tic_status":"{text}"`, "cannot set tic_status"},
		{`"Party":"tic_shp_fk","Person"`, `"Party":"tic_usr_fk","Person"`, "the party"},
		{`"Then":{"tickets":"hear"}`, `"Then":{"shops":"hear"}`, "invalid action"},
		{`"Subject":"We have your question [{number}]",`, ``, "a subject and a text"},
		{`"received","read"`, `"received"`, "needs the values"},
	} {
		a, e := Open(Options{Dir: helpdesk(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if (e == nil) != (x[2] == "") || e != nil && !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
	if (&Mailer{Folder: "/tmp", From: "a@b.example", Incoming: "short"}).check() == nil {
		t.Error("a short secret is accepted")
	}
}

func TestOpeningHours(t *testing.T) {
	zone, _ := time.LoadLocation("Europe/Berlin")
	o := openings{zone: zone, closed: map[string]bool{"2026-12-25": true}}
	for day := 1; day < 6; day++ {
		o.days[day] = [][2]int{{9 * 60, 12 * 60}, {13 * 60, 17 * 60}}
	}
	at := func(v string) time.Time {
		x, e := time.ParseInLocation("2006-01-02 15:04", v, zone)
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	for _, x := range []struct {
		from  string
		hours float64
		until string
	}{
		{"2026-12-21 10:00", 1, "2026-12-21 11:00"}, {"2026-12-21 10:00", 2, "2026-12-21 12:00"}, {"2026-12-21 10:00", 3, "2026-12-21 14:00"}, {"2026-12-21 07:00", 1, "2026-12-21 10:00"},
		{"2026-12-24 16:00", 2, "2026-12-28 10:00"}, {"2026-12-26 12:00", 7, "2026-12-28 17:00"}, {"2026-12-21 12:30", 0.5, "2026-12-21 13:30"},
		// The clocks change on 25 October, and a working day stays as long.
		{"2026-10-23 16:00", 8, "2026-10-26 17:00"},
	} {
		got, ok := o.after(at(x.from), time.Duration(x.hours*float64(time.Hour)))
		if !ok || !got.Equal(at(x.until)) {
			t.Errorf("%s + %v: %v", x.from, x.hours, got)
		}
		if back := o.between(at(x.from), at(x.until)); back.Hours() != x.hours {
			t.Errorf("%s to %s: %v", x.from, x.until, back)
		}
	}
	if _, ok := (openings{zone: zone}).after(at("2026-12-21 10:00"), time.Hour); ok {
		t.Error("closed hours end")
	}
	if got, _ := (openings{always: true}).after(at("2026-12-25 23:00"), 3*time.Hour); !got.Equal(at("2026-12-26 02:00")) {
		t.Error(got)
	}
	for d, want := range map[time.Duration]string{0: "0 min", 59 * time.Minute: "59 min", 90 * time.Minute: "1 h 30 min", 8 * time.Hour: "8 h", 50*time.Hour + 40*time.Minute: "51 h"} {
		if spanText(nil, d) != want {
			t.Error(spanText(nil, d), want)
		}
	}
}

func TestAnswersWithoutQuotes(t *testing.T) {
	for in, want := range map[string]string{
		"Yes, please.\n\nOn Mon, 21 Dec 2026 at 10:00, Desk\n<desk@shop.example> wrote:\n> Hello\n> again": "Yes, please.",
		"Ja.\n\nAm 21.12.2026 um 10:00 schrieb Desk:\n> Hallo":                                             "Ja.",
		"Fine\n-----Original Message-----\nFrom: Desk\nHello":                                              "Fine",
		"On Monday Desk wrote:\n> Hello\n\nThis is below.":                                                 "This is below.",
		"On Monday Desk wrote:\n> First?\nYes.\n> Second?\nNo.":                                            "Yes.\n> Second?\nNo.",
		"> only a quote": "> only a quote",
		"It broke.\n> E-12 on the display\nWhat now?": "It broke.\n> E-12 on the display\nWhat now?",
	} {
		if got := answerOf(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if got := plainOf("<html><head><title>x</title></head><style>p{}</style><p>One &amp; two</p><p>Three<br>four</p></html>"); got != "One & two\nThree\nfour" {
		t.Errorf("%q", got)
	}
}

// Set BK_CLOCKS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestClocksAndIncomingMail(t *testing.T) {
	var now atomic.Pointer[time.Time]
	set := func(v string) {
		at, e := time.Parse("2006-01-02 15:04", v)
		if e != nil {
			t.Fatal(e)
		}
		now.Store(&at)
	}
	// 9:00 on a Monday in Berlin.
	set("2026-12-21 08:00")
	o := Options{Dir: helpdesk(t), DatabaseURL: os.Getenv("BK_CLOCKS_TEST_DATABASE"), HoldSchedules: true, FileDirectory: t.TempDir(), Now: func() time.Time { return *now.Load() },
		Mailer:     &Mailer{Folder: t.TempDir(), From: "help@shop.example", Incoming: helpSecret},
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "ben", User: 2, Role: "helper", Secret: "ben", Purposes: []string{"help"}}, {Login: "eve", User: 1, Role: "helper", Secret: "eve"}}}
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
	defer func() { a.Close() }()
	d := desk{t, a}
	ticket := func(id int) Row { return a.state.find("tickets", id) }
	is := func(id int, pairs ...any) {
		t.Helper()
		x := ticket(id)
		for i := 0; i < len(pairs); i += 2 {
			key := a.resource("tickets").field("tic_" + pairs[i].(string)).Key
			if x[key] != pairs[i+1] {
				t.Fatalf("%s is %v, not %v: %v", key, x[key], pairs[i+1], x)
			}
		}
	}
	act := func(who, name string, id, want int) {
		t.Helper()
		d.post(who, "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v}`, id, ticket(id)["version"]), want)
	}

	// A low priority gives eight hours for the answer: until 17:00 without the
	// lunch break, so one of them is on Tuesday.
	d.post("ben", "/api/tickets", `{"tic_name":"Broken lamp","tic_shp_fk":1}`, 200)
	is(1, "answer_state", clockRunning, "answer_due", "2026-12-22T09:00:00Z", "solve_due", "2026-12-24T09:00:00Z", "answer_hours", 8.0)
	// A higher priority shortens what is left, and the hours that passed count.
	set("2026-12-21 09:00")
	d.send("ben", "PATCH", "/api/tickets/1", "application/json", strings.NewReader(fmt.Sprintf(`{"tic_priority":"High","tic_version":%v}`, ticket(1)["version"])), 200)
	is(1, "answer_due", "2026-12-21T10:00:00Z", "solve_due", "2026-12-22T09:00:00Z", "answer_hours", 2.0)
	holds(t, d.get("ben", "/tickets/1", 200), "[First answer Running 1 h 1 h ]", "[Solution Running 1 h 7 h ]")
	d.post("ben", "/api/tickets", `{"tic_name":"x","tic_answer_state":"Met"}`, 422)

	// What comes close is in the inbox with its time, and late once it passed.
	set("2026-12-21 09:45")
	holds(t, d.get("ben", "/api/inbox", 200), `"title":"Broken lamp"`, `"time":"`)
	holds(t, d.get("ben", "/tickets/1", 200), " 15 min close]")
	if a.tally("tickets", "late") != 0 || a.tally("tickets", "near") != 1 {
		t.Fatal("wrong views")
	}
	set("2026-12-21 10:06")
	if a.tally("tickets", "late") != 1 {
		t.Fatal("not late")
	}
	holds(t, d.get("ben", "/tickets/1", 200), "6 min late]")

	// The schedule follows the minute, not the day, and runs once.
	run := func() {
		t.Helper()
		for {
			if more, e := a.runSchedules(); e != nil {
				t.Fatal(e)
			} else if !more {
				return
			}
		}
	}
	// It started today and is about moments since then.
	run()
	is(1, "late", true)
	holds(t, d.get("boss", "/api/schedules", 200), `"name":"late"`)

	// The answer stops the first clock and pauses the other one.
	act("ben", "answer", 1, 200)
	is(1, "answer_state", clockMissed, "answer_spent", 2.1, "answer_due", nil, "solve_state", clockPaused, "solve_spent", 2.1, "solve_due", nil, "solve_since", nil)
	set("2026-12-22 08:00")

	// An answer by email joins the ticket, and the clock goes on.
	send := func(raw string, want int) string {
		t.Helper()
		body := []byte(strings.ReplaceAll(raw, "\n", "\r\n"))
		stamp, sign := Sign(helpSecret, body, time.Now())
		r := httptest.NewRequest("POST", "http://localhost"+receivePath, bytes.NewReader(body))
		r.Header.Set("X-BK-Time", stamp)
		r.Header.Set("X-BK-Signature", sign)
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%d, wanted %d: %s", w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	d.form("ben", "/api/emails", 200, "about", "tickets/1", "to", "zoe@acme.example", "subject", "Re: Broken lamp [TIC-1]", "body", "Which lamp?")
	mine := a.state.find("emails", 1)
	at, _ := time.Parse(time.RFC3339Nano, argString(mine, "at"))
	first := fmt.Sprintf("From: Zoe Ash <zoe@acme.example>\nTo: help@shop.example\nSubject: Re: Broken lamp\nMessage-ID: <1@acme.example>\nIn-Reply-To: <%d.1@shop.example>\nMIME-Version: 1.0\nContent-Type: multipart/mixed; boundary=x\n\n--x\nContent-Type: multipart/alternative; boundary=y\n\n--y\nContent-Type: text/plain; charset=iso-8859-1\nContent-Transfer-Encoding: quoted-printable\n\nThe gr=FCn one.\n\nOn Tue, Ben wrote:\n> Which lamp?\n--y\nContent-Type: text/html\n\n<p>The other text</p>\n--y--\n--x\nContent-Type: image/png\nContent-Disposition: attachment; filename=\"=?utf-8?Q?gr=C3=BCn.png?=\"\nContent-Transfer-Encoding: base64\n\niVBORw0KGgoAAAANSUhEUgAA\n--x--\n", at.UnixNano())
	holds(t, send(first, 200), `"about":"tickets/1"`, `"opened":false`)
	is(1, "status", "Open", "solve_state", clockRunning, "solve_since", "2026-12-22T08:00:00Z", "solve_due", "2026-12-22T13:54:00Z", "answer_state", clockMissed)
	x := a.state.find("emails", 2)
	if x["body"] != "The grün one." || x["status"] != mailRead || num(x["usr_fk"]) != 2 || a.state.find("files", 1)["title"] != "grün.png" || a.state.find("files", 1)["usr_fk"] != nil {
		t.Fatal(x, a.state.find("files", 1))
	}
	// The same email again changes nothing.
	revision := a.state.Revision
	holds(t, send(first, 200), `"repeated":true`)
	if a.state.Revision != revision {
		t.Fatal("saved twice")
	}
	// Only who may see addresses sees who wrote.
	holds(t, fmt.Sprint(a.as(Identity{User: 2, Role: "helper", Purposes: []string{"help"}}).emails("tickets", 1)["items"]), "by:Zoe Ash", "incoming:true")
	if s := fmt.Sprint(a.as(Identity{User: 1, Role: "helper"}).emails("tickets", 1)["items"]); strings.Contains(s, "zoe@") || !strings.Contains(s, "someone at acme.example") || strings.Contains(s, "The grün one") || !strings.Contains(s, "closed:true") {
		t.Fatal(s)
	}
	d.get("ben", "/attachment/1", 200)
	holds(t, d.get("ben", "/api/emails/2", 200), "From: \"Zoe Ash\" <zoe@acme.example>")

	// A number in the subject counts from somebody who took part, not from a
	// stranger. A stranger gets a ticket of their own and an answer.
	holds(t, send("From: zoe@acme.example\nSubject: [TIC-1] one more thing\nMessage-ID: <2@acme.example>\n\nHello", 200), `"about":"tickets/1"`)
	holds(t, send("From: Max <max@bolt.example>\nSubject: TIC-1 "+strings.Repeat("long ", 20)+"\nMessage-ID: <3@bolt.example>\n\nLet me in", 200), `"about":"tickets/2"`, `"opened":true`)
	is(2, "from", "max@bolt.example", "shp_fk", nil, "text", "Let me in")
	if n := len([]rune(argString(ticket(2), "name"))); n != 40 {
		t.Fatal(n)
	}
	last := a.state.last("emails")
	x = a.state.find("emails", last)
	if x["subject"] != "We have your question [TIC-2]" || x["usr_fk"] != nil || x["status"] != mailQueued {
		t.Fatal(x)
	}
	l, e := a.writeLetter(a.mailing(), x)
	if e != nil {
		t.Fatal(e)
	}
	holds(t, string(l.raw), "Auto-Submitted: auto-replied", "In-Reply-To: <3@bolt.example>")
	if to := a.as(Identity{User: 2, Role: "helper", Purposes: []string{"help"}}).recipients("tickets", 2); len(to) != 1 || to[0].address != "max@bolt.example" {
		t.Fatal(to)
	}
	// A known company is recognized by its general address.
	holds(t, send("From: OFFICE@acme.example\nSubject: Invoice?\n\nHello", 200), `"about":"tickets/3"`)
	is(3, "shp_fk", 1.0, "psn_fk", nil)
	// Programs open nothing, and neither do our own emails.
	holds(t, send("From: max@bolt.example\nAuto-Submitted: auto-replied\nSubject: Away\nMessage-ID: <4@bolt.example>\n\nAway", 200), `"ignored"`)
	holds(t, send("From: help@shop.example\nSubject: Loop\nMessage-ID: <5@bolt.example>\n\nLoop", 200), `"ignored"`)
	act("ben", "answer", 2, 200)
	holds(t, send("From: max@bolt.example\nAuto-Submitted: auto-replied\nSubject: Away\nIn-Reply-To: <3@bolt.example>\nMessage-ID: <6@bolt.example>\n\nAway", 200), `"about":"tickets/2"`)
	is(2, "status", "Waiting", "solve_state", clockPaused)

	// Whoever takes an answer back still has to answer, so the clock goes on.
	act("ben", "unanswer", 2, 200)
	answer := []string{"about", "tickets/2", "to", "max@bolt.example", "subject", "Re: [TIC-2]", "body", "Try again", "then", "answer"}
	d.form("ben", "/api/emails", 200, answer...)
	is(2, "status", "Waiting", "answered", true, "solve_state", clockPaused)
	taken := fmt.Sprint(a.state.last("emails"))
	d.form("ben", "/api/emails", 200, "do", "cancel", "id", taken)
	is(2, "status", "Open", "answered", false, "solve_state", clockRunning)
	d.form("ben", "/api/emails", 200, "do", "retry", "id", taken)
	is(2, "status", "Waiting", "answered", true)
	d.form("ben", "/api/emails", 200, "do", "cancel", "id", taken)
	// An email without the action leaves the ticket alone, also when it is
	// taken back.
	act("ben", "answer", 2, 200)
	d.form("ben", "/api/emails", 200, answer[:8]...)
	d.form("ben", "/api/emails", 200, "do", "cancel", "id", fmt.Sprint(a.state.last("emails")))
	is(2, "status", "Waiting")
	act("ben", "unanswer", 2, 200)
	// Without a mail server nothing goes out, so nothing counts as answered.
	mailer := a.opt.Mailer
	a.opt.Mailer = nil
	d.form("ben", "/api/emails", 200, answer...)
	is(2, "status", "Open", "answered", false, "solve_state", clockRunning)
	kept := fmt.Sprint(a.state.last("emails"))
	for range 20 {
		if _, e := a.claimMail(time.Now().Add(time.Hour)); e != nil {
			t.Fatal(e)
		}
	}
	if x := a.state.find("emails", parseID(kept)); x["status"] != mailKept {
		t.Fatal(x)
	}
	a.opt.Mailer = mailer
	d.form("ben", "/api/emails", 200, "do", "retry", "id", kept)
	is(2, "status", "Waiting", "answered", true, "solve_state", clockPaused)
	d.form("ben", "/api/emails", 200, "do", "cancel", "id", kept)
	act("ben", "answer", 2, 200)

	// An answer about another kind of record waits for whoever wrote.
	d.form("ben", "/api/emails", 200, "about", "shops/1", "to", "office@acme.example", "subject", "About you", "body", "Hello")
	wrote := a.state.last("emails")
	at, _ = time.Parse(time.RFC3339Nano, argString(a.state.find("emails", wrote), "at"))
	send(fmt.Sprintf("From: office@acme.example\nSubject: Re: About you\nReferences: <%d.%d@shop.example>\n\nThanks", at.UnixNano(), wrote), 200)
	holds(t, d.get("ben", "/api/inbox", 200), `"source":"answers"`)
	lacks(t, d.get("eve", "/api/inbox", 200), `"source":"answers"`)
	d.form("ben", "/api/emails", 200, "do", "read", "id", fmt.Sprint(wrote+1))
	lacks(t, d.get("ben", "/api/inbox", 200), `"source":"answers"`)

	// Nobody gets in without the secret.
	for _, bad := range []struct {
		secret string
		at     time.Time
		body   string
	}{{"another secret", time.Now(), "x"}, {helpSecret, time.Now().Add(-time.Hour), "x"}, {helpSecret, time.Now(), "y"}} {
		stamp, sign := Sign(bad.secret, []byte("x"), bad.at)
		r := httptest.NewRequest("POST", "http://localhost"+receivePath, strings.NewReader(bad.body))
		r.Header.Set("X-BK-Time", stamp)
		r.Header.Set("X-BK-Signature", sign)
		w := httptest.NewRecorder()
		if a.Handler().ServeHTTP(w, r); w.Code != 401 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	send("nothing", 422)

	// Longer opening hours move the targets of what still runs.
	due := ticket(3)["answer_due"]
	d.send("boss", "PATCH", "/api/times/1", "application/json", strings.NewReader(`{"tms_version":1,"openings":[{"opn_day":"Tuesday","opn_from":"09:00","opn_to":"10:00"},{"opn_day":"Wednesday","opn_from":"00:00","opn_to":"24:00"}]}`), 200)
	if ticket(3)["answer_due"] == due || ticket(3)["answer_due"] != "2026-12-23T06:00:00Z" {
		t.Fatal(due, ticket(3)["answer_due"])
	}
	// A level without opening hours counts every hour, and one that promises
	// nothing for a priority has no target.
	d.send("ben", "PATCH", "/api/tickets/3", "application/json", strings.NewReader(fmt.Sprintf(`{"tic_lvl_fk":2,"tic_priority":"High","tic_version":%v}`, ticket(3)["version"])), 200)
	is(3, "tms_fk", nil, "answer_due", "2026-12-22T09:00:00Z", "solve_due", nil, "solve_hours", nil)
	act("ben", "solve", 3, 200)
	is(3, "answer_state", clockMet, "solve_state", clockDone)
	act("ben", "solve", 3, 409)

	// The end of a period follows its start, to the last day of a short month.
	d.send("ben", "PATCH", "/api/tickets/3", "application/json", strings.NewReader(fmt.Sprintf(`{"tic_sold":"2026-08-31","tic_months":6,"tic_version":%v}`, ticket(3)["version"])), 200)
	is(3, "until", "2027-02-28")
	holds(t, d.post("boss", "/api/notes", `{}`, 422), "fill in")
	d.post("boss", "/api/notes", `{"not_shp_fk":1}`, 200)

	// Everything is the same after a restart.
	tickets := func() string {
		// The mail worker may still be at work.
		a.mu.RLock()
		defer a.mu.RUnlock()
		text, _ := json.Marshal(a.state.all("tickets"))
		return string(text)
	}
	before := tickets()
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	d.a = a
	if after := tickets(); after != before {
		t.Fatalf("%s\n%s", before, after)
	}
}
