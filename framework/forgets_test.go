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

const forgetTickets = `"Actions":{"wipe":{"Description":"Forget.","Resource":"tickets","Scope":"solved","Set":{"tic_priority":"Low"},"Forgets":{"Fields":["tic_name","tic_text","tic_shp_fk"],"With":{"notes":{"Link":"not_tic_fk","Fields":["not_name"]}}}},`

func forgetApp(t *testing.T, change ...string) string {
	return helpdesk(t, append([]string{`"Actions":{`, forgetTickets, `{"name":"not_shp_fk"`, `{"name":"not_name","label":"Name","type":"string","description":"A field."},{"name":"not_shp_fk"`}, change...)...)
}

func TestActionForgetsAPerson(t *testing.T) {
	o := Options{Dir: forgetApp(t, `"Actions":["answer","unanswer","solve"]`, `"Actions":["answer","unanswer","solve","wipe"]`), DatabaseURL: os.Getenv("BK_PORTAL_TEST_DATABASE"), HoldSchedules: true, FileDirectory: t.TempDir(),
		Now:        func() time.Time { return time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC) },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "ada", User: 1, Role: "helper", Secret: "ada"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	if o.DatabaseURL != "" {
		first := o
		first.InitDatabase = true
		a, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		a.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { a.Close() }()
	d := desk{t, a}
	d.post("boss", "/api/users", `{"usr_name":"Boss"}`, 200)
	d.post("boss", "/api/shops", `{"shp_name":"Acme"}`, 200)
	d.post("boss", "/api/times", `{"tms_name":"Week"}`, 200)
	d.post("boss", "/api/levels", `{"lvl_name":"Plain"}`, 200)
	for _, name := range []string{"Zoe Quill", "Max Ohm"} {
		d.post("boss", "/api/tickets", fmt.Sprintf(`{"tic_name":%q,"tic_text":"About %s","tic_from":"p@x.example","tic_shp_fk":1,"tic_priority":"High"}`, name, name), 200)
		d.post("boss", "/api/notes", fmt.Sprintf(`{"not_tic_fk":%d,"not_name":"%s talks well"}`, a.state.size("tickets"), name), 200)
	}
	d.upload("boss", "tickets/1", 200, "quill.txt", "My life")
	// A server that starts now can leave the history in PostgreSQL.
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	d = desk{t, a}
	version := func() any { return a.state.find("tickets", 1)["version"] }
	// Somebody with a role can do it as well.
	do := func(name string, code int) string {
		return d.post("ada", "/api/actions/"+name, fmt.Sprintf(`{"id":1,"version":%v}`, version()), code)
	}
	do("wipe", 409)
	do("solve", 200)
	do("wipe", 200)
	x, n := a.state.find("tickets", 1), a.state.find("notes", 1)
	if x["name"] != "Removed 1" || x["text"] != nil || x["from"] != nil || x["shp_fk"] != nil || x["priority"] != "Low" || x["status"] != "Solved" || n["name"] != "Removed 1" || num(n["tic_fk"]) != 1 {
		t.Fatal(x, n)
	}
	other, _ := json.Marshal([]Row{a.state.find("tickets", 2), a.state.find("notes", 2)})
	holds(t, string(other), "Max Ohm", "About Max", "p@x.example")
	k := a.filing()
	if f := a.state.find(k.r.Route, 1); f == nil || f[k.removed] != true || strings.Contains(fmt.Sprint(f), "quill") {
		t.Fatal(f)
	}
	if left, _ := filepath.Glob(o.FileDirectory + "/*/*"); len(left) != 0 {
		t.Fatal("the file is still there", left)
	}
	for _, at := range []string{"/tickets/1", "/api/tickets/1", "/tickets"} {
		lacks(t, d.get("boss", at, 200), "Quill", "quill")
	}
	if a.db != nil {
		for _, table := range []string{"record_changes", "commits"} {
			var hits int
			if e := a.db.QueryRow("SELECT count(*) FROM " + a.db.schema + table + " x WHERE x::text ILIKE '%quill%'").Scan(&hits); e != nil || hits != 0 {
				t.Error(table, hits, e)
			}
		}
		var orders int
		if e := a.db.QueryRow("SELECT count(*) FROM " + a.db.schema + "privacy_orders WHERE operation='forget' AND resource='tickets' AND record_id=1").Scan(&orders); e != nil || orders != 1 {
			t.Error(orders, e)
		}
	} else if raw, _ := os.ReadFile(o.File); strings.Contains(string(raw), "Quill") {
		t.Fatal("the file store still has the name")
	}
	// The same again, as a restored backup asks for it.
	if e := a.replayEntry(archiveEntry{Ticket: "00000000-0000-4000-8000-000000000002", Operation: "forget", Resource: "tickets", ID: 2}); a.db != nil && e != nil {
		t.Fatal(e)
	} else if e == nil && a.state.find("notes", 2)["name"] != "Removed 2" {
		t.Fatal(a.state.find("notes", 2))
	}
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	if a.state.find("tickets", 1)["name"] != "Removed 1" {
		t.Fatal(a.state.find("tickets", 1))
	}
}

func TestForgetsIsChecked(t *testing.T) {
	for change, want := range map[string]string{
		`"Fields":["tic_nothing"]`: "cannot forget tic_nothing",
		`"Fields":["tic_status"]`:  "cannot forget tic_status",
		`"Fields":["tic_sold"],"With":{"shops":{"Link":"shp_name","Fields":[]}}`: "does not link",
		`"Fields":["tic_priority"]`:                       "cannot forget tic_priority",
		`"Fields":["tic_text"]},"Set":{"tic_text":"Gone"`: "sets tic_text and forgets it",
	} {
		_, e := Open(Options{Dir: helpdesk(t, `"Actions":{`, `"Actions":{"wipe":{"Description":"Forget.","Resource":"tickets","Forgets":{`+change+`}},`), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil || !strings.Contains(e.Error(), want) {
			t.Errorf("%s: %v", change, e)
		}
	}
}

// The meetings about a person go as well, and nobody else's.
func TestForgottenPersonLeavesTheCalendar(t *testing.T) {
	c := newAgenda(t, `"Actions":{`, `"Actions":{"wipe":{"Description":"Forget.","Resource":"tickets","Forgets":{"Fields":["tic_name"]}},`)
	for _, name := range []string{"Zoe Quill", "Max Ohm"} {
		c.d.post("boss", "/api/tickets", fmt.Sprintf(`{"tic_name":%q}`, name), 200)
		c.do("ben", 200, fmt.Sprintf(`{'do':'plan','title':'Talk to %s','start':'2026-12-22T1%d:00','minutes':30,'about':'tickets/%d','text':'Ask %s','people':[4,{'address':'guest%d@x.example','name':'%s'}],'repeat':'FREQ=DAILY;COUNT=3'}`, name, c.a.state.size("tickets"), c.a.state.size("tickets"), name, c.a.state.size("tickets"), name))
	}
	id := num(c.a.state.where("meetings", "about", "tickets/1")[0]["id"])
	c.do("ben", 200, fmt.Sprintf(`{'do':'cancel','id':%d,'version':%v,'was':%q,'scope':'one'}`, id, c.a.state.find("meetings", id)["version"], strings.Replace(argString(c.a.state.find("meetings", id), "start"), "12-22", "12-23", 1)))
	if c.a.state.size("meeting_changes") != 1 {
		t.Fatal("no change of one day")
	}
	c.d.post("boss", "/api/actions/wipe", fmt.Sprintf(`{"id":1,"version":%v}`, c.a.state.find("tickets", 1)["version"]), 200)
	left, _ := json.Marshal([][]Row{c.a.state.all("meetings"), c.a.state.all("meeting_people"), c.a.state.all("emails"), c.a.state.all("meeting_changes")})
	holds(t, string(left), "Max Ohm", "guest2@x.example")
	lacks(t, string(left), "Quill", "guest1")
	if x := c.a.state.find("meetings", id); x["canceled"] != true || x["name"] != fmt.Sprintf("Removed %d", id) || c.a.state.size("meetings") != 2 {
		t.Fatal(string(left))
	}
	if c.a.db != nil {
		for _, table := range []string{"record_changes", "commits"} {
			var hits int
			if e := c.a.db.QueryRow("SELECT count(*) FROM " + c.a.db.schema + table + " x WHERE x::text ~* 'quill|guest1'").Scan(&hits); e != nil || hits != 0 {
				t.Error(table, hits, e)
			}
		}
	}
	c.a.Close()
	c.start(false)
	c.d.a = c.a
	lacks(t, c.d.get("ben", "/api/calendar?view=week&date=2026-12-21", 200), "Quill")
}
