package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// trips adds trips with a number of seats to the office, and people who ask
// for one.
func trips() []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	return []string{
		`[{"route":"users"`, `[{"route":"trips","table":"trip_tri","fields":[` + strings.Join([]string{f("tri_id", "integer", ""), f("tri_version", "integer", ""), f("tri_name", "string", ""), f("tri_seats", "integer", ""),
			f("tri_left", "number", `,"minimum":0,"formula":"tri_seats - sum(sea_taken)","refusal":"No seat is left."`)}, ",") + `]},` +
			`{"route":"seats","table":"seat_sea","fields":[` + strings.Join([]string{f("sea_id", "integer", ""), f("sea_version", "integer", ""), f("sea_tri_fk", "integer", ""), f("sea_sta_fk", "integer", `,"within":["sea_tri_fk"]`),
			f("sea_since", "string", `,"optional":true`), f("sea_status", "string", `,"enum":["Waiting","Going","Not going"],"default":"Waiting"`), f("sea_news", "boolean", `,"default":false`), f("sea_taken", "number", `,"formula":"is(sea_status, Going)"`)}, ",") + `]},{"route":"users"`,
		`"People":{`, `"Queues":{"seats":{"Under":"sea_tri_fk","Free":"tri_left","Do":"seat","Since":"sea_since","News":"sea_news"}},"People":{`,
		`"Views":{`, `"Views":{"seats":{"waiting":[{"Field":"sea_status","Op":"eq","Values":["Waiting"]}],"going":[{"Field":"sea_status","Op":"eq","Values":["Going"]}],"off":[{"Field":"sea_status","Op":"eq","Values":["Not going"]}]},`,
		`"Actions":{`, `"Actions":{"seat":{"Description":"Take a seat.","Resource":"seats","Scope":"waiting","Set":{"sea_status":"Going"}},"cancel":{"Description":"Do not go.","Resource":"seats","Scope":"going","Set":{"sea_status":"Not going","sea_news":false}},
			"again":{"Description":"Ask again.","Resource":"seats","Scope":"off","Set":{"sea_status":"Waiting","sea_since":"$now"}},
			"join":{"Description":"Go along.","Resource":"trips","Creates":{"Create":"seats","Values":{"sea_tri_fk":"$tri_id","sea_sta_fk":"$myself","sea_since":"$now"}}},`,
		`"Everyone":{`, `"Everyone":{"Extra":0,`,
		`"Extra":0,`, ``,
		`"Shared":["users","staff","kinds"]`, `"Shared":["users","staff","kinds","trips","seats"]`,
		`"Actions":["approve","hand_in","accept"]`, `"Actions":["approve","hand_in","accept","join","cancel","again"]`,
	}
}

func TestQueuesAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Under":"sea_tri_fk"`, `"Under":"sea_since"`, "a link to the record with the places"},
		{`"Free":"tri_left"`, `"Free":"tri_seats"`, "a calculated number"},
		{`"Do":"seat"`, `"Do":"hand_in"`, "an action that takes a place"},
		{`"Since":"sea_since"`, `"Since":"sea_taken"`, "the moment"},
		{`"News":"sea_news"`, `"News":"sea_since"`, "a yes or no"},
		{`"sea_sta_fk":"$myself"`, `"sea_tri_fk":"$myself"`, "join"},
	} {
		a, e := Open(Options{Dir: office(t, append(trips(), x[0], x[1])...), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PEOPLE_TEST_DATABASE to repeat it on PostgreSQL.
func TestQueues(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: office(t, trips()...), DatabaseURL: os.Getenv("BK_PEOPLE_TEST_DATABASE"), Now: func() time.Time { return now }, HoldSchedules: true}
	for i, name := range []string{"bo", "lea", "tim", "una", "out", "pat"} {
		role := "worker"
		if name == "bo" {
			role = "admin"
		}
		o.Identities = append(o.Identities, Identity{Login: name, Secret: name, User: i + 1, Role: role})
	}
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
	defer a.Close()
	d := desk{t, a}
	state := func(want ...string) {
		t.Helper()
		var got []string
		for _, x := range d.a.state.all("seats") {
			mark := ""
			if x["news"] == true {
				mark = "!"
			}
			got = append(got, fmt.Sprint(num(x["sta_fk"]), " ", x["status"], mark))
		}
		if strings.Join(got, ", ") != strings.Join(want, ", ") {
			t.Fatalf("got %v, wanted %v", got, want)
		}
	}
	run := func(who, action, route string, id, want int) string {
		t.Helper()
		now = now.Add(time.Minute)
		return d.post(who, "/api/actions/"+action, fmt.Sprintf(`{"id":%d,"version":%v}`, id, d.a.state.find(route, id)["version"]), want)
	}
	d.post("bo", "/api/trips", `{"tri_name":"Harbour","tri_seats":1}`, 200)
	run("lea", "join", "trips", 1, 200)
	state("12 Going")
	run("tim", "join", "trips", 1, 200)
	run("una", "join", "trips", 1, 200)
	run("pat", "join", "trips", 1, 200)
	state("12 Going", "13 Waiting", "14 Waiting", "16 Waiting")

	// Whoever waits longest moves up, and hears of it.
	run("lea", "cancel", "seats", 1, 200)
	state("12 Not going", "13 Going!", "14 Waiting", "16 Waiting")
	// Somebody who asks again starts at the end.
	run("lea", "again", "seats", 1, 200)
	x := d.a.state.find("trips", 1)
	d.send("bo", "PATCH", "/api/trips/1", "application/json", strings.NewReader(fmt.Sprintf(`{"tri_version":%v,"tri_seats":3}`, x["version"])), 200)
	state("12 Waiting", "13 Going!", "14 Going!", "16 Going!")
	x = d.a.state.find("trips", 1)
	d.send("bo", "PATCH", "/api/trips/1", "application/json", strings.NewReader(fmt.Sprintf(`{"tri_version":%v,"tri_seats":2}`, x["version"])), 422)
	run("bo", "seat", "seats", 1, 422)
	run("lea", "cancel", "seats", 3, 200)
	state("12 Going!", "13 Going!", "14 Not going", "16 Going!")

	// Somebody without a record of their own cannot be the one it is for.
	d.send("bo", "PATCH", "/api/staff/15", "application/json", strings.NewReader(`{"sta_version":1,"sta_usr_fk":null}`), 200)
	holds(t, run("out", "join", "trips", 1, 422), "you are not in the list of staff")
}
