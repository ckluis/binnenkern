package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// blindApp lets several people judge a ticket. Each writes down a mark first
// and reads the ones of others afterwards.
func blindApp(t *testing.T, change ...string) string {
	return helpdesk(t, append([]string{
		`{"name":"not_shp_fk"`, `{"name":"not_usr_fk","label":"Who","type":"integer","description":"A field."},{"name":"not_status","label":"Status","type":"string","description":"A field.","enum":["Asked","Given"],"default":"Asked"},{"name":"not_mark","label":"Mark","type":"integer","description":"A field.","optional":true},{"name":"not_words","label":"Words","type":"string","description":"A field.","optional":true},{"name":"not_points","label":"Points","type":"number","description":"A field.","formula":"not_mark + 0"},{"name":"not_shp_fk"`,
		`{"name":"tic_text"`, `{"name":"tic_marks","label":"Marks","type":"number","description":"A field.","formula":"sum(not_points)"},{"name":"tic_text"`,
		`"Views":{`, `"Blind":{"notes":{"Person":"not_usr_fk","About":"not_tic_fk","While":"asked","Fields":["not_mark","not_words","not_points"],"Above":["tic_marks"]}},"Views":{"notes":{"asked":[{"Field":"not_status","Op":"eq","Values":["Asked"]}]},`,
		`"Actions":{`, `"Actions":{"mark":{"Description":"Mark.","Resource":"notes","Scope":"asked","Inputs":["not_mark","not_words"],"Set":{"not_status":"Given"}},`,
		`"Shared":["users",`, `"Shared":["notes","users",`, `"Actions":["answer"`, `"Actions":["mark","answer"`, `"Edit":["tickets"]`, `"Edit":["tickets","notes"]`,
	}, change...)...)
}

// Set BK_PORTAL_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestBlind(t *testing.T) {
	o := Options{Dir: blindApp(t), DatabaseURL: os.Getenv("BK_PORTAL_TEST_DATABASE"), HoldSchedules: true, KeepRows: -1, FileDirectory: t.TempDir(),
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "ada", User: 2, Role: "helper", Secret: "ada"}, {Login: "ben", User: 3, Role: "helper", Secret: "ben"}, {Login: "cy", User: 4, Role: "helper", Secret: "cy"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	// The people have to be there before they can sign in.
	first := o
	first.InitDatabase, first.Identities = o.DatabaseURL != "", o.Identities[:1]
	a, e := Open(first)
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"Cleo", "Dan"} {
		desk{t, a}.post("boss", "/api/users", fmt.Sprintf(`{"usr_name":%q}`, name), 200)
	}
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	for i := 1; i <= 2; i++ {
		d.post("boss", "/api/tickets", fmt.Sprintf(`{"tic_name":"Case %d"}`, i), 200)
		for _, user := range []int{2, 3} {
			d.post("boss", "/api/notes", fmt.Sprintf(`{"not_tic_fk":%d,"not_usr_fk":%d}`, i, user), 200)
		}
	}
	mark := func(who string, id, mark int, words string) {
		d.post(who, "/api/actions/mark", fmt.Sprintf(`{"id":%d,"version":%v,"not_mark":%d,"not_words":%q}`, id, a.state.find("notes", id)["version"], mark, words), 200)
	}
	mark("ada", 1, 4, "Sturdy work")
	mark("boss", 4, 2, "Hasty work")
	places := []string{"/api/notes", "/api/notes/1", "/api/tickets", "/api/tickets/1", "/api/notes?limit=50"}
	who := map[string]Identity{}
	for _, x := range o.Identities {
		who[x.Login] = x
	}
	total := 4
	reads := func(name string, want bool) {
		t.Helper()
		v := &view{a: a.as(who[name])}
		past, _ := json.Marshal([][]Row{v.activity("notes", 1), v.activity("tickets", 1)})
		if strings.Contains(string(past), "Sturdy") != want {
			t.Fatal(name, want, string(past))
		}
		all := ""
		for _, at := range places {
			all += d.get(name, at, 200)
		}
		if strings.Contains(all, "Sturdy") != want || strings.Contains(all, `"not_mark":4`) != want || strings.Contains(all, fmt.Sprintf(`"tic_marks":%d`, total)) != want || strings.Contains(d.post(name, "/query", `{"from":"tickets","sum":"tic_marks","where":{"tic_name":"Case 1"}}`, 200), fmt.Sprintf(`"total":%d`, total)) != want {
			t.Fatal(name, want, all)
		}
	}
	reads("ben", false)
	reads("ada", true)
	reads("cy", true)
	reads("boss", true)
	v := &view{a: a.as(o.Identities[2]), cache: map[string][]Row{}}
	if l := v.lazily("notes"); l != nil && (l.filter("not_mark", "eq", 4.0) != nil || l.sorted("not_mark", "") != nil || strings.Contains(l.mentions(l.r, "t", "sturdy", 0), "not_words")) {
		t.Fatal("PostgreSQL decides by what is kept back")
	}
	if n := len(whereOf(v.listOf("notes"), "not_mark", "eq", 4.0).([]Row)); n != 0 {
		t.Fatal("a filter finds what is kept back")
	}
	mark("ben", 2, 1, "Loose ends")
	total = 5
	reads("ben", true)
	if len(a.as(o.Identities[2]).owes("notes")) != 0 {
		t.Fatal("ben owes nothing any more")
	}
	if x := a.as(o.Identities[1]).state.find("notes", 4); x["mark"] != nil || x["words"] != nil {
		t.Fatal("ada still owes the second one", x)
	}
}

func TestBlindIsChecked(t *testing.T) {
	for change, want := range map[string]string{
		`"Fields":["not_mark","not_words"]`:                "not_points is made of not_mark",
		`"Fields":["not_mark","not_status","not_points"]`:  "cannot keep back not_status",
		`"Fields":["not_mark","not_nothing","not_points"]`: "cannot keep back not_nothing",
	} {
		_, e := Open(Options{Dir: blindApp(t, `"Fields":["not_mark","not_words","not_points"]`, change), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil || !strings.Contains(e.Error(), want) {
			t.Errorf("%s: %v", change, e)
		}
	}
	_, e := Open(Options{Dir: blindApp(t, `,"Above":["tic_marks"]`, ``), File: filepath.Join(t.TempDir(), "s.json")})
	if e == nil || !strings.Contains(e.Error(), "tic_marks is made of not_points") {
		t.Error(e)
	}
}

// A text that somebody still writes is theirs, also for people who owe nothing.
func TestBlindDrafts(t *testing.T) {
	o := Options{Dir: blindApp(t, `"While":"asked",`, `"While":"asked","Drafts":true,`), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true,
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "ada", User: 2, Role: "helper", Secret: "ada"}, {Login: "ben", User: 3, Role: "helper", Secret: "ben"}}}
	first := o
	first.Identities = o.Identities[:1]
	a, e := Open(first)
	if e != nil {
		t.Fatal(e)
	}
	desk{t, a}.post("boss", "/api/users", `{"usr_name":"Cleo"}`, 200)
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("boss", "/api/tickets", `{"tic_name":"Case"}`, 200)
	d.post("boss", "/api/notes", `{"not_tic_fk":1,"not_usr_fk":2,"not_words":"Half a thought"}`, 200)
	reads := func(who string, want bool) {
		t.Helper()
		if got := strings.Contains(d.get(who, "/api/notes", 200)+d.get(who, "/api/notes/1", 200), "Half a thought"); got != want {
			t.Fatal(who, got)
		}
	}
	reads("ada", true)
	reads("ben", false)
	reads("boss", true)
	if b := a.as(o.Identities[2]); !b.partly(*a.resource("notes").field("not_words")) {
		t.Fatal("PostgreSQL searches in a draft")
	}
	d.post("ada", "/api/actions/mark", `{"id":1,"version":1,"not_mark":3,"not_words":"Half a thought more"}`, 200)
	reads("ben", true)
}
