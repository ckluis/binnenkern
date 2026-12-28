package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFollowingDates(t *testing.T) {
	for _, x := range []struct {
		from, step string
		n          int
		want       string
	}{
		{"2026-01-31", "1m", 4, "2026-02-28 2026-03-31 2026-04-30 2026-05-31"},
		{"2027-11-30", "3m", 3, "2028-02-29 2028-05-30 2028-08-30"},
		{"2026-12-28", "7d", 2, "2027-01-04 2027-01-11"},
		{"2028-02-29", "12m", 4, "2029-02-28 2030-02-28 2031-02-28 2032-02-29"},
	} {
		at, _ := dated(x.from)
		var out []string
		for anchor := 0; len(out) < x.n; {
			at, anchor = following(at, x.step, anchor)
			out = append(out, dayText(at))
		}
		if got := strings.Join(out, " "); got != x.want {
			t.Errorf("%s by %s: %s", x.from, x.step, got)
		}
	}
	// A date a person moved counts from then on.
	at, _ := dated("2026-03-15")
	if next, anchor := following(at, "1m", 31); dayText(next) != "2026-04-15" || anchor != 15 {
		t.Error(next, anchor)
	}
	for _, x := range [][4]string{{"week", "monday", "2026-12-22", "2026-12-21"}, {"week", "tuesday", "2026-12-22", "2026-12-22"}, {"month", "31", "2026-02-28", "2026-02-28"}, {"month", "31", "2026-02-27", "2026-01-31"}, {"month", "5", "2026-01-04", "2025-12-05"}, {"day", "", "2026-01-04", "2026-01-04"}} {
		today, _ := dated(x[2])
		if got := dayText(Routine{Every: x[0], On: x[1]}.occurrence(today)); got != x[3] {
			t.Error(x, got)
		}
	}
}

// contracts is an application with a contract that makes a fee every month, a
// notice before a contract ends, and a review of all contracts every week.
func contracts(t *testing.T, on string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("contracts", "contract_ctr", "ctr", field("ctr_name", "string", ""), field("ctr_status", "string", `,"enum":["Active","Paused","Ended"],"default":"Active"`), field("ctr_every", "string", `,"enum":["Week","Month"],"default":"Month"`),
			field("ctr_next", "date", `,"optional":true`), field("ctr_day", "integer", `,"optional":true`), field("ctr_until", "date", `,"optional":true`), field("ctr_amount", "number", `,"minimum":0`)),
		table("fees", "fee_fee", "fee", field("fee_name", "string", ""), field("fee_ctr_fk", "integer", ""), field("fee_date", "date", ""), field("fee_amount", "number", `,"minimum":1`)),
		table("reviews", "review_rev", "rev", field("rev_ctr_fk", "integer", ""), field("rev_kind", "string", ""), field("rev_date", "date", `,"default":"$today"`)),
		table("runs", "run_run", "run", field("run_schedule", "string", ""), field("run_status", "string", `,"enum":["Running","Ran","Paused","Resumed"]`), field("run_day", "date", ""), field("run_at", "string", ""), field("run_usr_fk", "integer", `,"optional":true`), field("run_done", "integer", ""), field("run_failed", "integer", ""), field("run_detail", "string", `,"optional":true,"limit":4000`)),
	}, ",") + "]"
	app := `{"name":"Contracts","home":"/contracts","IdentityResource":"users","DefaultUser":1,
	"Views":{"contracts":{"active":[{"Field":"ctr_status","Op":"eq","Values":["Active"]}],"dated":[{"Field":"ctr_until","Op":"present"}]},"reviews":{"week":[{"Field":"rev_kind","Op":"eq","Values":["week"]}]},"fees":{"lately":[{"Field":"fee_date","Op":"gte","Values":["last14days"]}]}},
	"Actions":{
		"charge":{"Description":"Make the next fee.","Resource":"contracts","Scope":"active","Creates":{"Create":"fees","Values":{"fee_name":"$ctr_name","fee_ctr_fk":"$ctr_id","fee_date":"$ctr_next","fee_amount":"$ctr_amount"}}},
		"close":{"Description":"Let a contract end in thirty days.","Resource":"contracts","Set":{"ctr_until":"$in30days"}},
		"idle":{"Description":"Note that nothing was billed.","Resource":"contracts","Creates":{"Create":"reviews","Values":{"rev_ctr_fk":"$ctr_id","rev_kind":"idle"}}},
		"warn":{"Description":"Note that a contract ends.","Resource":"contracts","Creates":{"Create":"reviews","Values":{"rev_ctr_fk":"$ctr_id","rev_kind":"end"}}},
		"review":{"Description":"Review a contract.","Resource":"contracts","Inputs":["rev_date"],"Creates":{"Create":"reviews","Values":{"rev_ctr_fk":"$ctr_id","rev_kind":"week"}}}},
	"Schedules":{"Page":"schedules","Log":{"Resource":"runs","Schedule":"run_schedule","Status":"run_status","Day":"run_day","At":"run_at","Person":"run_usr_fk","Done":"run_done","Failed":"run_failed","Detail":"run_detail"},"Items":{
		"fees":{"Label":"Fees","Resource":"contracts","Scope":"active","Do":"charge","Date":"ctr_next","Roles":["clerk"],"Repeat":{"Every":"ctr_every","Steps":{"Week":"7d","Month":"1m"},"Day":"ctr_day","Until":"ctr_until","Last":{"ctr_status":"Ended"}}},
		"ending":{"Label":"Ending","Resource":"contracts","Scope":"active","Do":"warn","Date":"ctr_until","Days":-10},
		"unbilled":{"Label":"Unbilled","Resource":"contracts","Do":"idle","Every":"day","Having":{"reviews":"week"},"Without":{"fees":"lately"}},
		"reviews":{"Label":"Reviews","Resource":"contracts","Scope":"active","Do":"review","Every":"week","On":"` + on + `"}}},
	"Policies":{"clerk":{"Shared":["contracts","users"],"Actions":["charge"],"Pages":["contracts","schedules"]},"guest":{"Shared":["contracts"],"Pages":["contracts","schedules"]}}}`
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}]}`,
		"pages/contracts/index.html": `<main source="contracts" live>{{len .rows}}</main>`, "pages/schedules.html": `<main live>{{range schedules}}{{.label}} {{.next}}{{end}}</main>`} {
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

// Set BK_SCHEDULES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestSchedules(t *testing.T) {
	now, _ := dated(time.Now().UTC().Format(time.DateOnly))
	in := func(days int) string { return dayText(now.AddDate(0, 0, days)) }
	o := Options{Dir: contracts(t, weekdays[now.Weekday()]), DatabaseURL: os.Getenv("BK_SCHEDULES_TEST_DATABASE"), Identities: []Identity{
		{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}, {Login: "guest", User: 2, Role: "guest", Secret: "guest"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	if o.DatabaseURL != "" {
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
		a.stopSchedules()
		<-a.schedulesDone
		a.stopSchedules = nil
		return desk{t, a}
	}
	d := open()
	defer func() { d.a.Close() }()
	settle := func() {
		t.Helper()
		for n := 0; ; n++ {
			more, e := d.a.runSchedules()
			if e != nil || n > 100 {
				t.Fatal(n, e)
			}
			if !more {
				return
			}
		}
	}
	add := func(name, more string) {
		t.Helper()
		d.post("boss", "/api/contracts", `{"ctr_name":"`+name+`","ctr_amount":50`+more+`}`, 200)
	}
	fees := func(id int) string {
		var out []string
		for _, x := range d.a.state.where("fees", d.a.resource("fees").field("fee_ctr_fk").Key, float64(id)) {
			out = append(out, argString(x, "date"))
		}
		return strings.Join(out, " ")
	}
	count := func(kind string) (n int) {
		for _, x := range d.a.state.all("reviews") {
			if x["kind"] == kind {
				n++
			}
		}
		return n
	}
	// Dates that passed while the server was off are made up for, once each.
	add("Rent", `,"ctr_every":"Week","ctr_next":"`+in(-15)+`"`)
	add("Lift", `,"ctr_every":"Week","ctr_next":"`+in(-7)+`","ctr_until":"`+in(3)+`"`)
	add("Later", `,"ctr_next":"`+in(5)+`"`)
	add("Free", `,"ctr_every":"Week","ctr_next":"`+in(0)+`","ctr_amount":0`)
	settle()
	if got := fees(1); got != in(-15)+" "+in(-8)+" "+in(-1) {
		t.Fatal(got)
	}
	if x := d.a.state.find("contracts", 1); x["next"] != in(6) || x["day"] == nil {
		t.Fatal(x)
	}
	if x := d.a.state.find("contracts", 2); fees(2) != in(-7)+" "+in(0) || x["next"] != nil || x["status"] != "Ended" {
		t.Fatal(fees(2), x)
	}
	if fees(3) != "" || fees(4) != "" {
		t.Fatal("a fee came too early or without an amount")
	}
	// The weekly review ran for each contract, and once.
	if count("week") != 3 && count("week") != 4 {
		t.Fatal(count("week"))
	}
	reviews := count("week")
	revision := d.a.state.Revision
	settle()
	if d.a.state.Revision != revision {
		t.Fatal("a schedule without work saved something")
	}
	d.a.Close()
	d = open()
	settle()
	if count("week") != reviews || fees(1) != in(-15)+" "+in(-8)+" "+in(-1) {
		t.Fatal("a restart repeated a schedule")
	}

	// A failure is in the log until somebody deals with the record.
	list := d.get("clerk", "/api/schedules", 200)
	holds(t, list, `"label":"Fees"`, `"failing":1`, "CTR-4 Free: invalid fee amount", `"next":"`+in(0)+`"`)
	lacks(t, list, "Reviews")
	if got := d.get("guest", "/api/schedules", 200); got != "[]\n" {
		t.Fatal(got)
	}
	holds(t, d.get("clerk", "/api/inbox", 200), "Fees: 1 not done")
	x := d.a.state.find("contracts", 4)
	d.send("boss", "PATCH", "/api/contracts/4", "application/json", strings.NewReader(fmt.Sprintf(`{"ctr_version":%v,"ctr_amount":20}`, x["version"])), 200)
	settle()
	if fees(4) != in(0) {
		t.Fatal(fees(4))
	}
	lacks(t, d.get("clerk", "/api/schedules", 200), "CTR-4 Free")
	lacks(t, d.get("clerk", "/api/inbox", 200), "Fees: 1 not done")

	// Contracts with a review but without a recent fee.
	for _, x := range d.a.state.all("reviews") {
		if id := num(x[d.a.resource("reviews").field("rev_ctr_fk").Key]); x["kind"] == "idle" && id == 2 {
			t.Fatal(x)
		}
	}
	if count("idle") == 0 {
		t.Fatal("no contract without a fee was found")
	}
	// Whoever makes a fee early moves the date on, so it is not made twice.
	x = d.a.state.find("contracts", 1)
	d.post("clerk", "/api/actions/charge", fmt.Sprintf(`{"id":1,"version":%v}`, x["version"]), 200)
	settle()
	if x = d.a.state.find("contracts", 1); !strings.HasSuffix(fees(1), " "+in(6)) || x["next"] != in(13) {
		t.Fatal(fees(1), x)
	}

	// Paused schedules wait. A repeated date is made up for afterwards.
	d.form("guest", "/api/schedules", 403, "name", "fees", "do", "pause")
	d.form("clerk", "/api/schedules", 403, "name", "reviews", "do", "pause")
	d.form("clerk", "/api/schedules", 200, "name", "fees", "do", "pause")
	d.form("clerk", "/api/schedules", 409, "name", "fees", "do", "pause")
	holds(t, d.form("clerk", "/api/schedules", 422, "name", "fees", "do", "run"), "start the schedule again first")
	d.form("clerk", "/api/schedules", 404, "name", "nothing", "do", "run")
	add("Paused", `,"ctr_next":"`+in(0)+`"`)
	settle()
	if fees(5) != "" {
		t.Fatal("a paused schedule ran")
	}
	d.form("clerk", "/api/schedules", 200, "name", "fees", "do", "resume")
	settle()
	if fees(5) != in(0) {
		t.Fatal(fees(5))
	}
	holds(t, d.get("clerk", "/api/schedules", 200), `"by":"Ben"`, `"status":"Paused"`)

	// A person can run it now, and a new date a few days ahead gives a notice.
	holds(t, d.form("boss", "/api/schedules", 200, "name", "reviews", "do", "run"), `"done":[`)
	if count("week") <= reviews {
		t.Fatal("nothing ran")
	}
	add("Soon over", `,"ctr_until":"`+in(10)+`"`)
	add("Long over", `,"ctr_until":"`+in(-1)+`"`)
	settle()
	settle()
	if count("end") != 1 {
		t.Fatal(count("end"))
	}
	// A first date that lies years back is a mistake.
	add("Old", `,"ctr_every":"Week","ctr_next":"2001-01-01"`)
	settle()
	if fees(8) != "" {
		t.Fatal("years of fees were made")
	}
	holds(t, d.get("boss", "/api/schedules", 200), "more than 60 dates have passed")
	// Nobody writes the log by hand.
	d.post("boss", "/api/runs", `{"run_schedule":"fees","run_status":"Paused","run_day":"2026-01-01","run_at":"x","run_done":0,"run_failed":0}`, 422)

	// An action can set a date relative to today, and a view can ask for any date.
	x = d.a.state.find("contracts", 1)
	d.post("boss", "/api/actions/close", fmt.Sprintf(`{"id":1,"version":%v}`, x["version"]), 200)
	if x = d.a.state.find("contracts", 1); x["until"] != in(30) {
		t.Fatal(x)
	}
	if got := len(d.a.inScope("contracts", "dated")); got != 4 {
		t.Fatal(got)
	}

	// A server can leave its schedules to people.
	d.a.Close()
	o.HoldSchedules = true
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	d.a = a
	if a.stopSchedules != nil {
		t.Fatal("schedules run on a server that holds them")
	}
	holds(t, d.get("boss", "/api/schedules", 200), `"held":true`)
	d.form("boss", "/api/schedules", 200, "name", "reviews", "do", "run")
}

// A schedule names a day that its rhythm has.
func TestCalendarsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{"week", "monday", ""}, {"week", "1", "no"}, {"week", "", "no"},
		{"month", "1", ""}, {"month", "31", ""}, {"month", "0", "no"}, {"month", "32", "no"}, {"month", "monday", "no"}, {"month", "", "no"},
		{"day", "", ""}, {"day", "monday", "no"}, {"day", "1", "no"}, {"year", "1", "no"},
	} {
		dir := contracts(t, x[1])
		path := filepath.Join(dir, "app.json")
		b, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		text := strings.Replace(string(b), `"Every":"week","On"`, `"Every":"`+x[0]+`","On"`, 1)
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
		a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil {
			a.Close()
		}
		if (e == nil) != (x[2] == "") || e != nil && !strings.Contains(e.Error(), "on a weekday or a day of the month") {
			t.Errorf("every %s on %q: %v", x[0], x[1], e)
		}
	}
}
