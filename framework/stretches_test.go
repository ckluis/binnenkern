package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// roster adds teams with shifts, swaps and a clock to the office. Lea looks
// after the shop, where Tim and Una work. Out is in no team.
func rosterApp(t *testing.T, change ...string) string {
	const clock = `"pattern":"^([01][0-9]|2[0-3]):[0-5][0-9]$"`
	f := func(name, kind, more string) string {
		if more != "" {
			more = "," + more
		}
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]},`, route, table, strings.Join(append([]string{f(prefix+"_id", "integer", ""), f(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const derived = `"derived":true,"optional":true`
	model := table("teams", "team_tem", "tem", f("tem_name", "string", ""), f("tem_usr_fk", "integer", `"optional":true`), f("tem_private", "boolean", `"default":false`)) +
		table("mates", "mate_mat", "mat", f("mat_tem_fk", "integer", ""), f("mat_usr_fk", "integer", `"within":["mat_tem_fk"]`)) +
		table("shifts", "shift_shi", "shi", f("shi_tem_fk", "integer", ""), f("shi_usr_fk", "integer", `"optional":true,"key":"who"`), f("shi_usr_lead_fk", "integer", `"key":"lead","follows":"shi_tem_fk.tem_usr_fk",`+derived),
			f("shi_date", "date", ""), f("shi_from", "string", clock), f("shi_to", "string", clock), f("shi_break", "integer", `"default":0,"minimum":0`), f("shi_start", "string", derived), f("shi_end", "string", derived), f("shi_hours", "number", `"minimum":0,`+derived),
			f("shi_state", "string", `"enum":["Draft","Shared","Off"],"default":"Draft"`), f("shi_changed", "boolean", `"default":false,"derived":true`), f("shi_note", "string", `"optional":true`)) +
		table("swaps", "swap_swa", "swa", f("swa_shi_fk", "integer", `"key":"of"`), f("swa_shi_back_fk", "integer", `"key":"back","optional":true`), f("swa_usr_from_fk", "integer", `"key":"from"`), f("swa_usr_to_fk", "integer", `"key":"to","optional":true`),
			f("swa_state", "string", `"enum":["Asked","Taken","Done","Off","Lapsed"],"default":"Asked"`)) +
		table("clock", "clock_clk", "clk", f("clk_usr_fk", "integer", `"default":"$me"`), f("clk_date", "date", `"default":"$today"`), f("clk_from", "string", `"optional":true,`+clock), f("clk_to", "string", `"optional":true,`+clock), f("clk_start", "string", derived), f("clk_end", "string", derived), f("clk_hours", "number", `"minimum":0,`+derived), f("clk_off", "boolean", `"default":false`))
	eq := func(field, value string) string {
		return fmt.Sprintf(`[{"Field":%q,"Op":"eq","Values":[%q]}]`, field, value)
	}
	return office(t, append([]string{
		`{"name":"tbl_name"`, f("tbl_zone", "string", `"optional":true`) + `,{"name":"tbl_name"`,
		`[{"route":"users"`, `[` + model + `{"route":"users"`,
		`"Views":{`, `"Circles":{"teams":{"Private":"tem_private","Members":"mates","Of":"mat_tem_fk","Who":"mat_usr_fk","Records":{"shifts":"shi_tem_fk"},"Shown":{"shifts":"shared"}}},
			"Keepers":{"shifts":{"Person":"shi_usr_lead_fk","Adds":true,"Actions":["seen"],"Roles":["personnel"],"Explanation":"Only the lead plans."}},
			"Lifecycles":{"shi_state":{"Resource":"shifts","Allowed":{"":["Draft"],"Draft":["Shared","Off"],"Shared":["Off"]},"Via":{"Shared":["share"]},"Editable":["Draft","Shared"]}},
			"Stretches":{"clock":{"Label":"Time","Person":"clk_usr_fk","Day":"clk_date","From":"clk_from","To":"clk_to","Start":"clk_start","End":"clk_end","Hours":"clk_hours","Open":"counted","Most":14,"Refusal":"Say when you stopped."},
				"shifts":{"Label":"Shift","Person":"shi_usr_fk","Day":"shi_date","From":"shi_from","To":"shi_to","Start":"shi_start","End":"shi_end","Break":"shi_break","Hours":"shi_hours","Open":"open","Most":16,
				"Roster":{"Team":"shi_tem_fk","Draft":"draft","Shared":"shared","Publish":"share","Changed":"shi_changed","Away":"leave","Rest":11,
				"Swaps":{"Resource":"swaps","Of":"swa_shi_fk","Back":"swa_shi_back_fk","From":"swa_usr_from_fk","To":"swa_usr_to_fk","State":"swa_state","Open":"open","Done":"Done","Lapsed":"Lapsed"}}}},
			"Views":{"clock":{"counted":` + eq("clk_off", "false") + `,"running":[{"Field":"clk_off","Op":"eq","Values":["false"]},{"Field":"clk_end","Op":"missing"}]},"shifts":{"draft":` + eq("shi_state", "Draft") + `,"shared":` + eq("shi_state", "Shared") + `,"open":[{"Field":"shi_state","Op":"eq","Values":["Draft","Shared"]}],"changed":` + eq("shi_changed", "true") + `},"swaps":{"open":[{"Field":"swa_state","Op":"eq","Values":["Asked","Taken"]}]},`,
		`"Actions":{`, `"Actions":{"share":{"Description":"Share it.","Resource":"shifts","Scope":"draft","Set":{"shi_state":"Shared"}},"seen":{"Description":"Seen.","Resource":"shifts","Scope":"changed","Set":{"shi_changed":false}},"finish":{"Description":"Do it.","Resource":"swaps","Scope":"open","Set":{"swa_state":"Done"}},"grab":{"Description":"Mine.","Resource":"swaps","Scope":"open","Set":{"swa_usr_to_fk":"$me"}},
			"begin":{"Description":"In.","Resource":"staff","Creates":{"Create":"clock","Values":{"clk_start":"$now"}}},"end":{"Description":"Out.","Resource":"clock","Scope":"running","Set":{"clk_end":"$now"}},"correct":{"Description":"Correct.","Resource":"clock","Inputs":["clk_date","clk_from","clk_to"]},`,
		`"Everyone":{"Near":{`, `"Everyone":{"Near":{"clock":{"Field":"clk_usr_fk","Reach":"team"},`,
		`"Owner":{"hours":"hou_usr_fk"}`, `"Owner":{"hours":"hou_usr_fk","shifts":"shi_usr_lead_fk"},"Inside":["shifts"],"Gates":{"begin":{"Person":"sta_usr_fk","Explanation":"This is somebody else."},"share":{"Person":"shi_usr_lead_fk","Explanation":"Only the lead plans."}}`,
		`"Shared":["users",`, `"Shared":["teams","mates","swaps","users",`,
		`"Actions":["approve",`, `"Actions":["share","seen","finish","grab","begin","end","correct","approve",`,
		`"Create":["leave","hours"],"Edit":["hours"]`, `"Create":["leave","hours","shifts","swaps"],"Edit":["hours","shifts"]`,
	}, change...)...)
}

func TestStretchesAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Person":"clk_usr_fk"`, `"Person":"clk_date"`, "a link to a user"},
		{`"From":"clk_from"`, `"From":"clk_start"`, "times with a pattern"},
		{`"Start":"clk_start"`, `"Start":"clk_from"`, "derived moments"},
		{`"Hours":"clk_hours"`, `"Hours":"clk_usr_fk"`, "derived number of hours"},
		{`"Most":14`, `"Most":99`, "48 hours at most"},
		{`"Break":"shi_break"`, `"Break":"shi_note"`, "minutes for the break"},
		{`"Team":"shi_tem_fk"`, `"Team":"shi_usr_fk"`, "a team that is a circle"},
		{`"Publish":"share"`, `"Publish":"end"`, "publishes without a question"},
		{`"Changed":"shi_changed"`, `"Changed":"shi_note"`, "derived yes or no"},
		{`"Away":"leave"`, `"Away":"hours"`, "known days away"},
		{`"Back":"swa_shi_back_fk"`, `"Back":"swa_shi_fk"`, "swaps of one stretch"},
		{`"To":"swa_usr_to_fk"`, `"To":"swa_usr_from_fk"`, "swaps between two people"},
		{`"Lapsed":"Lapsed"`, `"Lapsed":"Done"`, "states for swaps"},
		{`"Shown":{"shifts":"shared"}`, `"Shown":{"shifts":"none"}`, "a view of shifts"},
	} {
		a, e := Open(Options{Dir: rosterApp(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func openRoster(t *testing.T, zone string, change ...string) (desk, *atomic.Pointer[time.Time]) {
	t.Helper()
	start, now := time.Date(2027, 1, 4, 7, 2, 40, 0, time.UTC), new(atomic.Pointer[time.Time])
	now.Store(&start)
	o := Options{Dir: rosterApp(t, append([]string{`"DefaultUser":1`, `"DefaultUser":1,"Zone":{"Resource":"tables","Field":"tbl_zone"}`}, change...)...), DatabaseURL: os.Getenv("BK_PEOPLE_TEST_DATABASE"), Now: func() time.Time { return *now.Load() }, HoldSchedules: true}
	for i, name := range []string{"bo", "lea", "tim", "una", "out", "pat"} {
		role := map[string]string{"bo": "admin", "pat": "personnel"}[name]
		if role == "" {
			role = "worker"
		}
		o.Identities = append(o.Identities, Identity{Login: name, User: i + 1, Role: role, Secret: name})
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
	t.Cleanup(a.Close)
	d := desk{t, a}
	d.send("bo", "PATCH", "/api/tables/1", "application/json", strings.NewReader(`{"tbl_version":1,"tbl_zone":"Mars/Base"}`), 422)
	d.send("bo", "PATCH", "/api/tables/1", "application/json", strings.NewReader(`{"tbl_version":1,"tbl_zone":"`+zone+`"}`), 200)
	d.post("bo", "/api/teams", `{"tem_name":"Shop","tem_usr_fk":2}`, 200)
	for _, user := range []int{2, 3, 4} {
		d.post("bo", "/api/mates", fmt.Sprintf(`{"mat_tem_fk":1,"mat_usr_fk":%d}`, user), 200)
	}
	return d, now
}

// Set BK_PEOPLE_TEST_DATABASE to repeat these on PostgreSQL.
func TestClockingIn(t *testing.T) {
	d, now := openRoster(t, "Europe/Berlin")
	row := func(id int) Row { return d.a.state.find("clock", id) }
	is := func(id int, key string, want any) {
		t.Helper()
		if got := row(id)[key]; got != want {
			t.Fatalf("clock %d: %s is %v, wanted %v", id, key, got, want)
		}
	}
	act := func(who, name, route string, id int, more string, want int) string {
		t.Helper()
		return d.post(who, "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, d.a.state.find(route, id)["version"], more), want)
	}
	at := func(text string) {
		x, e := time.Parse("2006-01-02 15:04:05", text)
		if e != nil {
			t.Fatal(e)
		}
		now.Store(&x)
	}
	act("tim", "begin", "staff", 13, "", 200)
	is(1, "date", "2027-01-04")
	is(1, "from", "08:02")
	is(1, "start", "2027-01-04T07:02:00Z")
	is(1, "hours", 0.0)
	// Once is enough, and nobody does it for somebody else.
	holds(t, act("tim", "begin", "staff", 13, "", 422), "time from 08:02 on Jan 4, 2027 still runs")
	holds(t, act("una", "begin", "staff", 13, "", 403), "somebody else")
	at("2027-01-04 11:32:10")
	act("tim", "end", "clock", 1, "", 200)
	is(1, "to", "12:32")
	is(1, "hours", 4.5)
	// Work through midnight belongs to the day it started.
	at("2027-01-04 21:00:00")
	act("tim", "begin", "staff", 13, "", 200)
	at("2027-01-05 01:30:00")
	act("tim", "end", "clock", 2, "", 200)
	is(2, "date", "2027-01-04")
	is(2, "to", "02:30")
	is(2, "hours", 4.5)
	// A clock that was forgotten asks for the time.
	at("2027-01-05 08:00:00")
	act("tim", "begin", "staff", 13, "", 200)
	at("2027-01-06 08:00:00")
	holds(t, act("tim", "end", "clock", 3, "", 422), "Say when you stopped.")
	act("tim", "correct", "clock", 3, `,"clk_date":"2027-01-05","clk_from":"09:00","clk_to":"17:15"`, 200)
	is(3, "hours", 8.25)
	is(3, "end", "2027-01-05T16:15:00Z")
	holds(t, act("tim", "correct", "clock", 3, `,"clk_date":"2027-01-05","clk_from":"03:00","clk_to":"09:00"`, 200), `"clk_hours":6`)
	holds(t, act("tim", "correct", "clock", 3, `,"clk_date":"2027-01-04","clk_from":"12:00","clk_to":"13:00"`, 422), "from 08:02 to 12:32 on Jan 4, 2027 already")
	holds(t, act("tim", "correct", "clock", 3, `,"clk_date":"2027-01-05","clk_from":"09:00","clk_to":"09:00"`, 422), "the same")
	// The night on which the clocks go forward is an hour shorter.
	at("2027-04-01 08:00:00")
	act("tim", "correct", "clock", 3, `,"clk_date":"2027-03-27","clk_from":"22:00","clk_to":"06:00"`, 200)
	is(3, "hours", 7.0)

	// The person and whoever is above them read it, and nobody else.
	for who, n := range map[string]int{"tim": 3, "lea": 3, "una": 0, "out": 0} {
		if got := strings.Count(d.get(who, "/api/clock", 200), `"clk_id"`); got != n {
			t.Errorf("%s reads %d times, wanted %d", who, got, n)
		}
	}
	act("una", "correct", "clock", 3, `,"clk_date":"2027-03-27","clk_from":"22:00","clk_to":"05:00"`, 404)
}

func TestRoster(t *testing.T) {
	d, _ := openRoster(t, "America/New_York")
	shift := func(who string, person any, date, from, to, more string, want int) string {
		t.Helper()
		text, _ := json.Marshal(person)
		return d.post(who, "/api/shifts", fmt.Sprintf(`{"shi_tem_fk":1,"shi_usr_fk":%s,"shi_date":%q,"shi_from":%q,"shi_to":%q%s}`, text, date, from, to, more), want)
	}
	form := func(who, body string, want int) string {
		t.Helper()
		out, _ := d.send(who, "POST", "/api/roster/shifts", "application/x-www-form-urlencoded", strings.NewReader(body), want)
		return out
	}
	row := func(route string, id int) Row { return d.a.state.find(route, id) }
	is := func(route string, id int, key string, want any) {
		t.Helper()
		if got := row(route, id)[key]; got != want {
			t.Fatalf("%s %d: %s is %v, wanted %v", route, id, key, got, want)
		}
	}
	act := func(who, name, route string, id, want int) string {
		t.Helper()
		return d.post(who, "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v}`, id, row(route, id)["version"]), want)
	}
	shift("lea", 3, "2027-01-11", "09:00", "17:30", `,"shi_break":30`, 200)
	is("shifts", 1, "hours", 8.0)
	is("shifts", 1, "start", "2027-01-11T14:00:00Z")
	holds(t, shift("tim", 3, "2027-01-12", "09:00", "17:00", "", 403), "Only the lead plans.")
	holds(t, shift("lea", 3, "2027-01-11", "17:00", "20:00", "", 422), "from 09:00 to 17:30 on Jan 11, 2027 already")
	holds(t, shift("lea", 5, "2027-01-12", "09:00", "17:00", "", 422), "Out is not in this team")
	holds(t, shift("lea", 3, "2027-01-12", "09:00", "10:00", `,"shi_break":90`, 422), "longer than the time")
	// Tim is away on the thirteenth.
	d.post("tim", "/api/leave", `{"lea_sta_fk":13,"lea_knd_fk":2,"lea_from":"2027-01-13","lea_until":"2027-01-13"}`, 200)
	act("lea", "approve", "leave", 2, 200)
	holds(t, shift("lea", 3, "2027-01-13", "09:00", "17:00", "", 422), "Tim is away on Jan 13, 2027")
	shift("lea", 4, "2027-01-11", "17:30", "23:00", "", 200)
	shift("lea", 4, "2027-01-12", "06:00", "12:00", "", 200)
	shift("lea", nil, "2027-01-15", "09:00", "17:00", "", 200)
	shift("pat", 3, "2027-01-12", "09:00", "17:00", "", 403)

	// A draft is between those who plan.
	const week = "team=1&start=2027-01-13"
	if got := strings.Count(d.get("tim", "/api/shifts", 200), `"shi_id"`); got != 0 {
		t.Errorf("tim reads %d drafts", got)
	}
	d.get("tim", "/api/shifts/1", 404)
	page := d.get("lea", "/api/roster/shifts?"+week, 200)
	holds(t, page, `"drafts":4`, `"plans":true`, `"start":"2027-01-11"`, `"tight":7`, `"away":true`, `"name":"Tim"`)
	if page = d.get("tim", "/api/roster/shifts?"+week, 200); !strings.Contains(page, `"drafts":0`) || !strings.Contains(page, `"plans":false`) || strings.Contains(page, "09:00") {
		t.Error("tim sees", page)
	}
	holds(t, form("tim", "do=publish&"+week, 403), "Only the lead plans.")
	form("lea", "do=publish&"+week, 200)
	holds(t, form("lea", "do=publish&"+week, 422), "nothing to publish")
	if got := strings.Count(d.get("tim", "/api/shifts", 200), `"shi_id"`); got != 4 {
		t.Errorf("tim reads %d shifts", got)
	}
	if got := strings.Count(d.get("out", "/api/shifts", 200), `"shi_id"`); got != 0 {
		t.Errorf("out reads %d shifts", got)
	}

	// Another time after that is news for the person.
	is("shifts", 1, "changed", false)
	d.send("lea", "PATCH", "/api/shifts/1", "application/json", strings.NewReader(fmt.Sprintf(`{"shi_version":%v,"shi_to":"17:00"}`, row("shifts", 1)["version"])), 200)
	is("shifts", 1, "changed", true)
	is("shifts", 1, "hours", 7.5)
	act("tim", "seen", "shifts", 1, 200)
	is("shifts", 1, "changed", false)

	// Two shifts change hands, also when each person has one at the same time.
	shift("lea", 4, "2027-01-20", "09:00", "17:00", "", 200)
	shift("lea", 3, "2027-01-20", "10:00", "16:00", "", 200)
	form("lea", "do=publish&team=1&start=2027-01-20", 200)
	swap := func(who string, of, from int, more string, want int) string {
		t.Helper()
		return d.post(who, "/api/swaps", fmt.Sprintf(`{"swa_shi_fk":%d,"swa_usr_from_fk":%d%s}`, of, from, more), want)
	}
	holds(t, swap("tim", 5, 3, "", 422), "no longer the same")
	holds(t, swap("tim", 6, 3, `,"swa_usr_to_fk":3`, 422), "somebody else")
	holds(t, swap("tim", 6, 3, `,"swa_usr_to_fk":5`, 422), "not in this team")
	holds(t, swap("tim", 6, 3, `,"swa_usr_to_fk":4,"swa_shi_back_fk":4`, 422), "one of the person you ask")
	swap("tim", 6, 3, `,"swa_usr_to_fk":4,"swa_shi_back_fk":5`, 200)
	swap("tim", 6, 3, "", 200)
	holds(t, act("lea", "grab", "swaps", 1, 422), "asked of somebody else")
	act("una", "finish", "swaps", 1, 200)
	is("shifts", 5, "who", 3.0)
	is("shifts", 6, "who", 4.0)
	is("shifts", 6, "changed", false)
	is("swaps", 1, "state", "Done")
	is("swaps", 2, "state", "Lapsed")
	// One that nobody took cannot be done, and a change of the plan ends the rest.
	swap("tim", 1, 3, "", 200)
	holds(t, act("una", "finish", "swaps", 3, 422), "nobody takes")
	d.send("lea", "PATCH", "/api/shifts/1", "application/json", strings.NewReader(fmt.Sprintf(`{"shi_version":%v,"shi_from":"08:00"}`, row("shifts", 1)["version"])), 200)
	is("swaps", 3, "state", "Lapsed")
	// Who has work at that time cannot take it.
	swap("tim", 5, 3, `,"swa_usr_to_fk":4`, 200)
	holds(t, act("una", "finish", "swaps", 4, 422), "from 10:00 to 16:00")
	is("shifts", 5, "who", 3.0)

	// The next weeks look the same. Whoever is away leaves an open shift.
	holds(t, form("lea", "do=copy&weeks=2&team=1&start=2027-02-01", 422), "nothing is planned")
	holds(t, form("lea", "do=copy&weeks=9999&"+week, 422), "weeks at most")
	holds(t, form("lea", "do=copy&team=1&start=soon", 422), "choose a week")
	holds(t, form("lea", "do=erase&"+week, 422), "copy or publish")
	form("lea", "do=copy&team=99&start=2027-01-13", 404)
	form("lea", "do=copy&start=2027-01-13", 404)
	d.post("tim", "/api/leave", `{"lea_sta_fk":13,"lea_knd_fk":2,"lea_from":"2027-01-18","lea_until":"2027-01-18"}`, 200)
	act("lea", "approve", "leave", 3, 200)
	holds(t, form("lea", "do=copy&weeks=2&"+week, 200), `"made":8`, `"free":1`)
	holds(t, form("lea", "do=copy&weeks=2&"+week, 200), `"made":0`, `"there":8`)
	is("shifts", 7, "who", nil)
	is("shifts", 7, "state", "Draft")
	is("shifts", 7, "date", "2027-01-18")
	form("tim", "do=copy&"+week, 403)

	// Private teams stay so.
	d.send("bo", "PATCH", "/api/teams/1", "application/json", strings.NewReader(`{"tem_version":1,"tem_private":true}`), 200)
	if got := strings.Count(d.get("pat", "/api/shifts", 200), `"shi_id"`); got != 0 {
		t.Errorf("pat reads %d shifts of a private team", got)
	}
}
