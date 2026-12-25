package binnenkern

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// jobs adds work with hours to the office with shifts.
func jobsApp(change ...string) []string {
	return append([]string{
		`{"route":"users"`, `{"route":"jobs","table":"job_job","fields":[{"name":"job_id","label":"ID","type":"integer","description":"A field."},{"name":"job_version","label":"Version","type":"integer","description":"A field."},{"name":"job_name","label":"Name","type":"string","description":"A field."},
			{"name":"job_usr_fk","label":"Who","type":"integer","description":"A field.","optional":true},{"name":"job_tem_fk","label":"Team","type":"integer","description":"A field.","optional":true},{"name":"job_start","label":"Start","type":"date","description":"A field.","optional":true},{"name":"job_due","label":"Due","type":"date","description":"A field.","optional":true},
			{"name":"job_plan","label":"Planned","type":"number","description":"A field.","minimum":0,"optional":true},{"name":"job_spent","label":"Spent","type":"number","description":"A field.","minimum":0,"default":0},{"name":"job_done","label":"Done","type":"boolean","description":"A field.","default":false}]},{"route":"users"`,
		`{"name":"sta_start"`, `{"name":"sta_week","label":"Hours a week","type":"number","description":"A field.","minimum":0,"default":32},{"name":"sta_start"`,
		`"People":{"Resource"`, `"Plans":{"jobs":{"Start":"job_start","End":"job_due"}},"Loads":{"team":{"Label":"Workload","Work":"jobs","Scope":"open","Free":"free","Person":"job_usr_fk","Planned":"job_plan","Spent":"job_spent","Hours":"sta_week","Calendar":"sta_tbl_fk","Since":"sta_start","Until":"sta_end","Away":"leave","Shifts":["shifts"],"Group":"teams","Lead":"tem_usr_fk","Roles":["personnel"]}},"People":{"Resource"`,
		`"Views":{`, `"Views":{"jobs":{"open":[{"Field":"job_done","Op":"eq","Values":["false"]}],"free":[{"Field":"job_done","Op":"eq","Values":["false"]},{"Field":"job_usr_fk","Op":"missing"}]},`,
		`"Records":{"shifts":"shi_tem_fk"}`, `"Records":{"shifts":"shi_tem_fk","jobs":"job_tem_fk"}`,
		`"Shared":["teams",`, `"Shared":["jobs","teams",`,
	}, change...)
}

func TestLoadsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Label":"Workload"`, `"Label":""`, "a label"},
		{`"Plans":{"jobs":{"Start":"job_start","End":"job_due"}},`, ``, "a plan"},
		{`"Person":"job_usr_fk"`, `"Person":"job_tem_fk"`, "a user"},
		{`"Planned":"job_plan"`, `"Planned":"job_name"`, "with hours"},
		{`"Scope":"open","Free"`, `"Scope":"none","Free"`, "a view of open work"},
		{`"Hours":"sta_week"`, `"Hours":"sta_name"`, "hours a week"},
		{`"Calendar":"sta_tbl_fk","Since"`, `"Calendar":"sta_usr_fk","Since"`, "opening hours"},
		{`"Since":"sta_start"`, `"Since":"sta_name"`, "the first and the last day"},
		{`"Away":"leave","Shifts"`, `"Away":"hours","Shifts"`, "a range"},
		{`"Shifts":["shifts"]`, `"Shifts":["clock"]`, "a roster"},
		{`"Group":"teams"`, `"Group":"tables"`, "a group"},
		{`"Lead":"tem_usr_fk"`, `"Lead":"tem_name"`, "leads the group"},
		{`"Roles":["personnel"]}}`, `"Roles":["nobody"]}}`, "roles that exist"},
	} {
		a, e := Open(Options{Dir: rosterApp(t, jobsApp(x[0], x[1])...), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PEOPLE_TEST_DATABASE to repeat this on PostgreSQL.
func TestLoads(t *testing.T) {
	d, _ := openRoster(t, "Europe/Berlin", jobsApp()...)
	type week struct {
		Room, Hours, Over, Share, Away, Shifts float64
		Works                                  []struct{ Title string }
	}
	type line struct {
		Title           string
		Weeks           []week
		Unplanned, Over int
		Undated, Left   float64
		Works           []struct{ Title, Due string }
	}
	var plan struct {
		People []line
		Nobody line
	}
	read := func(who, more string) {
		t.Helper()
		plan.People, plan.Nobody = nil, line{}
		if e := json.Unmarshal([]byte(d.get(who, "/api/load/team"+more, 200)), &plan); e != nil {
			t.Fatal(e)
		}
	}
	names := func(want string) {
		t.Helper()
		var out []string
		for _, x := range plan.People {
			out = append(out, x.Title)
		}
		if got := strings.Join(out, " "); got != want {
			t.Fatalf("the plan shows %s, not %s", got, want)
		}
	}
	of := func(name string) line {
		t.Helper()
		for _, x := range plan.People {
			if x.Title == name {
				return x
			}
		}
		t.Fatal("nobody called", name)
		return line{}
	}
	is := func(what string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 0.001 {
			t.Fatalf("%s is %v, not %v", what, got, want)
		}
	}

	read("bo", "?days=42")
	names("Bo Lea Out Pat Tim Una")
	if n := len(of("Tim").Weeks); n != 6 {
		t.Fatal("weeks:", n)
	}
	is("a week of four days", of("Tim").Weeks[0].Room, 32)
	is("a week after the last day", of("Out").Weeks[0].Room, 0)
	is("the week of the first day", of("Una").Weeks[5].Room, 3*6.4)

	// Leave, a shift on a working day and one on Saturday take hours. A draft
	// and leave that is only asked for do not.
	d.post("bo", "/api/leave", `{"lea_sta_fk":13,"lea_knd_fk":2,"lea_from":"2027-01-05","lea_until":"2027-01-05","lea_status":"Approved"}`, 200)
	d.post("bo", "/api/leave", `{"lea_sta_fk":13,"lea_knd_fk":2,"lea_from":"2027-01-07","lea_until":"2027-01-07"}`, 200)
	for i, day := range []string{"2027-01-06", "2027-01-09", "2027-01-07"} {
		d.post("lea", "/api/shifts", `{"shi_tem_fk":1,"shi_usr_fk":3,"shi_date":"`+day+`","shi_from":"10:00","shi_to":"`+[]string{"15:00", "14:00", "16:00"}[i]+`"}`, 200)
		if i < 2 {
			d.post("lea", "/api/actions/share", `{"id":`+plain(i+1)+`,"version":1}`, 200)
		}
	}
	read("lea", "")
	names("Lea Tim Una")
	tim := of("Tim").Weeks[0]
	is("the first week", tim.Room, 32-8-5-4)
	is("days away", tim.Away, 1)
	is("hours in shifts", tim.Shifts, 9)

	job := func(body string) { t.Helper(); d.post("bo", "/api/jobs", body, 200) }
	job(`{"job_name":"Long","job_usr_fk":3,"job_start":"2026-12-28","job_due":"2027-01-14","job_plan":40,"job_spent":10}`)
	job(`{"job_name":"Late","job_usr_fk":3,"job_due":"2026-12-30","job_plan":5}`)
	job(`{"job_name":"Someday","job_usr_fk":3,"job_plan":7}`)
	job(`{"job_name":"Guess","job_usr_fk":3,"job_due":"2027-01-06"}`)
	job(`{"job_name":"Ready","job_usr_fk":3,"job_due":"2027-01-06","job_plan":50,"job_done":true}`)
	job(`{"job_name":"Open","job_tem_fk":1,"job_due":"2027-01-08","job_plan":6}`)
	job(`{"job_name":"Wish","job_tem_fk":1}`)
	job(`{"job_name":"Too much","job_usr_fk":3,"job_start":"2027-01-19","job_due":"2027-01-20","job_plan":40}`)
	read("lea", "?id=1")
	names("Lea Tim Una")
	x := of("Tim")
	is("work in the first week", x.Weeks[0].Hours, 30.0*15/47+5)
	is("work in the second week", x.Weeks[1].Hours, 30.0*32/47)
	is("work in the third week", x.Weeks[2].Over, 8)
	is("the share of the third week", x.Weeks[2].Share, 125)
	is("work without a day", x.Undated, 7)
	is("all work", x.Left, 30+5+7+40)
	if x.Unplanned != 1 || x.Over != 1 || len(x.Works) != 5 || x.Works[0].Title != "Late" || x.Works[4].Title != "Someday" {
		t.Fatal(x)
	}
	is("work nobody took", plan.Nobody.Weeks[0].Hours, 6)
	if len(plan.Nobody.Works) != 1 {
		t.Fatal(plan.Nobody.Works)
	}

	// Work in a week without any time shows as too much.
	d.post("bo", "/api/leave", `{"lea_sta_fk":13,"lea_knd_fk":2,"lea_from":"2027-01-18","lea_until":"2027-01-21","lea_status":"Approved"}`, 200)
	read("tim", "")
	names("Tim Una")
	is("a week away", of("Tim").Weeks[2].Room, 0)
	is("work while away", of("Tim").Weeks[2].Over, 40)
	read("una", "")
	names("Una")

	// Work in a private group takes time, but keeps its name.
	d.post("bo", "/api/teams", `{"tem_name":"Secret","tem_private":true}`, 200)
	d.post("bo", "/api/mates", `{"mat_tem_fk":2,"mat_usr_fk":3}`, 200)
	job(`{"job_name":"Hidden","job_usr_fk":3,"job_tem_fk":2,"job_due":"2027-01-26","job_plan":3}`)
	page := d.get("lea", "/api/load/team", 200)
	if strings.Contains(page, "Hidden") {
		t.Fatal("the name of private work shows")
	}
	read("lea", "")
	is("private work", of("Tim").Weeks[3].Hours, 3)
	if !strings.Contains(d.get("tim", "/api/load/team", 200), "Hidden") {
		t.Fatal("somebody does not see their own work")
	}
	d.get("lea", "/api/load/team?id=2", 404)
	d.get("lea", "/api/load/other", 404)
	d.get("lea", "/api/load/team?days=200", 422)
}
