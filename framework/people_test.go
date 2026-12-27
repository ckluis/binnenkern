package binnenkern

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// office has a boss, a lead with two people, and somebody outside the team.
// They take leave, write hours and get paid by rules.
func office(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived, usd, no = `,"optional":true`, `,"derived":true,"optional":true`, `,"unit":"USD"`, `,"default":false`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("staff", "staff_sta", "sta", field("sta_name", "string", ""), field("sta_usr_fk", "integer", `,"unique":true`+optional), field("sta_sta_boss_fk", "integer", `,"ref":"staff","key":"boss"`+optional),
			field("sta_tbl_fk", "integer", optional), field("sta_paid", "boolean", `,"default":true`), field("sta_start", "date", `,"default":"2026-01-01"`), field("sta_end", "date", optional), field("sta_ready", "date", derived), field("sta_usr_same_fk", "integer", `,"ref":"users","key":"same","infer":{"match":{"usr_name":"sta_name"},"look":true}`+derived), field("sta_wag_fk", "integer", `,"infer":{"match":{"wag_usr_fk":"sta_usr_fk"},"look":true}`+derived)),
		table("tables", "table_tbl", "tbl", field("tbl_name", "string", "")),
		table("opens", "open_opn", "opn", field("opn_tbl_fk", "integer", ""), field("opn_position", "integer", ""), field("opn_day", "string", `,"enum":["Monday","Tuesday","Wednesday","Thursday","Friday","Saturday","Sunday"]`), field("opn_from", "string", `,"pattern":"^([01][0-9]|2[0-3]):[0-5][0-9]$"`), field("opn_to", "string", `,"pattern":"^([01][0-9]|2[0-3]):[0-5][0-9]$"`)),
		table("shut", "shut_shu", "shu", field("shu_tbl_fk", "integer", ""), field("shu_position", "integer", ""), field("shu_date", "date", "")),
		table("kinds", "kind_knd", "knd", field("knd_name", "string", ""), field("knd_tracked", "boolean", `,"default":true`), field("knd_carry", "number", `,"default":5,"minimum":0`), field("knd_months", "integer", `,"default":3,"minimum":0`), field("knd_below", "number", `,"default":0,"minimum":0`)),
		table("rights", "right_rgt", "rgt", field("rgt_sta_fk", "integer", ""), field("rgt_knd_fk", "integer", ""), field("rgt_from", "date", ""), field("rgt_until", "date", ""), field("rgt_days", "number", `,"minimum":0`), field("rgt_monthly", "boolean", no), field("rgt_carried", "number", `,"default":0,"minimum":0`), field("rgt_lapses", "date", optional)),
		table("leave", "leave_lea", "lea", field("lea_sta_fk", "integer", `,"default":"$me"`), field("lea_knd_fk", "integer", ""), field("lea_from", "date", ""), field("lea_until", "date", ""), field("lea_late", "boolean", no), field("lea_early", "boolean", no), field("lea_tbl_fk", "integer", `,"from":"lea_sta_fk.sta_tbl_fk"`+derived),
			field("lea_days", "number", `,"minimum":0`+derived), field("lea_rgt_fk", "integer", derived), field("lea_status", "string", `,"enum":["Asked","Approved","Refused"],"default":"Asked"`), field("lea_why", "string", optional)),
		table("sheets", "sheet_she", "she", field("she_usr_fk", "integer", ""), field("she_week", "date", ""), field("she_status", "string", `,"enum":["Open","Handed in","Approved"],"default":"Open"`), field("she_hours", "number", `,"formula":"sum(hou_hours)"`)),
		table("hours", "hour_hou", "hou", field("hou_usr_fk", "integer", `,"default":"$me"`), field("hou_sta_fk", "integer", `,"infer":{"match":{"sta_usr_fk":"hou_usr_fk"},"always":true,"look":true,"live":true}`+derived), field("hou_date", "date", ""), field("hou_week", "date", `,"starts":{"of":"hou_date","every":"week"}`+derived), field("hou_she_fk", "integer", `,"derived":true,"fits":"open","refusal":"That week is handed in already.","infer":{"match":{"she_usr_fk":"hou_usr_fk","she_week":"hou_week"},"always":true,"past":{"she_status":"Approved"}}`),
			field("hou_hours", "number", `,"minimum":0`), field("hou_wag_fk", "integer", `,"infer":{"match":{"wag_usr_fk":"hou_usr_fk"},"latest":{"wag_from":"hou_date"},"always":true,"look":true}`+derived), field("hou_cost", "number", `,"default":0,"from":"hou_wag_fk.wag_hour","derived":true`+usd)),
		table("wages", "wage_wag", "wag", field("wag_usr_fk", "integer", ""), field("wag_from", "date", ""), field("wag_hour", "number", usd)),
		table("parts", "part_prt", "prt", field("prt_name", "string", ""), field("prt_code", "string", `,"unique":true`), field("prt_rule", "string", `,"limit":400`+optional), field("prt_kind", "string", `,"enum":["Pay","Off","Cost"],"default":"Pay"`), field("prt_all", "boolean", `,"default":true`), field("prt_place", "integer", `,"default":10`), field("prt_used", "boolean", `,"default":true`)),
		table("months", "month_mon", "mon", field("mon_from", "date", ""), field("mon_until", "date", ""), field("mon_status", "string", `,"enum":["Draft","Ready","Paid"],"default":"Draft"`), field("mon_total", "number", `,"formula":"sum(sli_net)"`+usd)),
		table("slips", "slip_sli", "sli", field("sli_mon_fk", "integer", ""), field("sli_sta_fk", "integer", ""), field("sli_status", "string", `,"enum":["Draft","Ready","Paid"],"follows":"sli_mon_fk.mon_status"`+derived), field("sli_day", "date", derived), field("sli_salary", "number", `,"default":3000`+usd),
			field("sli_pay", "number", `,"formula":"sum(slp_amount, pay)"`+usd), field("sli_off", "number", `,"formula":"sum(slp_amount, off)"`+usd), field("sli_net", "number", `,"formula":"sli_pay - sli_off"`+usd)),
		table("slip_parts", "slip_part_slp", "slp", field("slp_sli_fk", "integer", ""), field("slp_position", "integer", ""), field("slp_prt_fk", "integer", ""), field("slp_kind", "string", `,"enum":["Pay","Off","Cost"],"from":"slp_prt_fk.prt_kind"`+derived), field("slp_code", "string", `,"from":"slp_prt_fk.prt_code"`+derived), field("slp_entered", "number", optional), field("slp_amount", "number", `,"default":0,"derived":true,"signed":true`+usd), field("slp_shown", "string", `,"limit":400`+derived), field("slp_kept", "boolean", `,"derived":true`+no)),
	}, ",") + "]"
	app := `{"name":"Office","home":"/staff","IdentityResource":"users","DefaultUser":1,
	"Lines":{"opens":{"Parent":"tables","Link":"opn_tbl_fk","Position":"opn_position"},"shut":{"Parent":"tables","Link":"shu_tbl_fk","Position":"shu_position"},"slip_parts":{"Parent":"slips","Link":"slp_sli_fk","Position":"slp_position"}},
	"Clocks":{"Hours":{"Resource":"tables","Days":{"Resource":"opens","Day":"opn_day","From":"opn_from","To":"opn_to"},"Closed":{"Resource":"shut","Date":"shu_date"}},"Items":{}},
	"People":{"Resource":"staff","User":"sta_usr_fk","Manager":"sta_sta_boss_fk"},
	"Views":{"leave":{"counted":[{"Field":"lea_status","Op":"eq","Values":["Asked","Approved"]}],"approved":[{"Field":"lea_status","Op":"eq","Values":["Approved"]}],"asked":[{"Field":"lea_status","Op":"eq","Values":["Asked"]}]},
		"staff":{"paid":[{"Field":"sta_paid","Op":"eq","Values":["true"]}]},"sheets":{"open":[{"Field":"she_status","Op":"eq","Values":["Open"]}],"handed_in":[{"Field":"she_status","Op":"eq","Values":["Handed in"]}]},
		"parts":{"used":[{"Field":"prt_used","Op":"eq","Values":["true"]}],"always":[{"Field":"prt_used","Op":"eq","Values":["true"]},{"Field":"prt_all","Op":"eq","Values":["true"]}],"pay":[{"Field":"prt_kind","Op":"eq","Values":["Pay"]}]},
		"slip_parts":{"pay":[{"Field":"slp_kind","Op":"eq","Values":["Pay"]}],"off":[{"Field":"slp_kind","Op":"eq","Values":["Off"]}]},
		"slips":{"final":[{"Field":"sli_status","Op":"not","Values":["Draft"]}],"open":[{"Field":"sli_status","Op":"eq","Values":["Draft"]}]},"months":{"draft":[{"Field":"mon_status","Op":"eq","Values":["Draft"]}]}},
	"Ranges":{"leave":{"Label":"Leave","Person":"lea_sta_fk","From":"lea_from","Until":"lea_until","Days":"lea_days","Calendar":"lea_tbl_fk","HalfFirst":"lea_late","HalfLast":"lea_early","Open":"counted","Public":"approved"}},
	"Allowances":{"leave":{"Kind":"lea_knd_fk","Counts":"counted","Link":"lea_rgt_fk","Rights":{"Resource":"rights","Person":"rgt_sta_fk","Kind":"rgt_knd_fk","From":"rgt_from","Until":"rgt_until","Days":"rgt_days","Monthly":"rgt_monthly","Carried":"rgt_carried","Lapses":"rgt_lapses"},"Kinds":{"Tracked":"knd_tracked","Carry":"knd_carry","Months":"knd_months","Below":"knd_below"}}},
	"Rulebooks":{"pay":{"Label":"Pay","Rules":{"Resource":"parts","Code":"prt_code","Rule":"prt_rule","Scope":"used","Always":"always","Sort":"prt_place"},"Lines":{"Resource":"slip_parts","Link":"slp_prt_fk","Amount":"slp_amount","Entered":"slp_entered","Shown":"slp_shown","Kept":"slp_kept","Keeps":{"prt_code":"slp_code","prt_kind":"slp_kind"}},"Open":"open","Names":{"salary":"sli_salary"},"Totals":{"gross":"pay"}}},
	"Actions":{"approve":{"Description":"Approve it.","Resource":"leave","Scope":"asked","Set":{"lea_status":"Approved"},"Above":{"Person":"lea_sta_fk","Also":["personnel"]}},
		"hand_in":{"Description":"Hand it in.","Resource":"sheets","Scope":"open","Set":{"she_status":"Handed in"}},
		"accept":{"Description":"Accept it.","Resource":"sheets","Scope":"handed_in","Set":{"she_status":"Approved"},"Above":{"Person":"she_usr_fk"}},
		"prepare":{"Description":"Make the payslips.","Resource":"months","Scope":"draft"},
		"correct_slip":{"Description":"Work it out again.","Resource":"slips","Scope":"final","Creates":{"Create":"slips","Values":{"sli_mon_fk":2,"sli_sta_fk":"$sli_sta_fk","sli_salary":"$sli_salary"},"Lines":[{"Into":"slip_parts","Each":"slip_parts","Values":{"slp_prt_fk":"$slp_prt_fk","slp_entered":"$slp_entered","slp_shown":"$slp_shown","slp_kind":"$slp_kind","slp_code":"$slp_code","slp_kept":true}}]}},
		"ready":{"Description":"Fix the payslips.","Resource":"months","Scope":"draft","Set":{"mon_status":"Ready"}}},
	"Workflows":{"slips":{"Resource":"months","On":"prepare","Steps":[{"Create":{"Create":"slips","Each":"staff","Scope":"paid","Until":{"sta_start":"mon_until"},"Since":{"sta_end":"mon_from"},"Values":{"sli_mon_fk":"$mon_id","sli_sta_fk":"$sta_id"}}}]},
		"days":{"Resource":"months","On":"ready","Steps":[{"Each":"slips","Match":{"sli_mon_fk":"$mon_id"},"Of":"slips","Set":{"sli_day":"$mon_until"}},{"Each":"slips","Match":{"sli_mon_fk":"$mon_id"},"Of":"$sli_sta_fk","Set":{"sta_ready":"$mon_until"}}]}},
	"Everyone":{"Near":{"leave":{"Field":"lea_sta_fk","Reach":"team","Others":"counted"},"sheets":{"Field":"she_usr_fk","Reach":"team"},"slips":{"Field":"sli_sta_fk","Reach":"self","Scope":"final"}},"Shared":["users","staff","kinds"],"Hidden":{"staff":["sta_paid"]},"Owner":{"hours":"hou_usr_fk"},"Actions":["approve","hand_in","accept"],"Pages":["staff"],"Create":["leave","hours"],"Edit":["hours"]},
	"Policies":{"worker":{"Home":"staff","Pages":["staff"]},"personnel":{"Home":"staff","Pages":["staff"],"Shared":["leave","staff","rights","slips"],"Create":["leave"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	week := []string{}
	for i, day := range []string{"Monday", "Tuesday", "Wednesday", "Thursday"} {
		week = append(week, fmt.Sprintf(`{"id":%d,"version":1,"tbl_fk":1,"position":%d,"day":%q,"from":"09:00","to":"17:00"}`, i+1, i+1, day))
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Bo"},{"id":2,"version":1,"name":"Lea"},{"id":3,"version":1,"name":"Tim"},{"id":4,"version":1,"name":"Una"},{"id":5,"version":1,"name":"Out"},{"id":6,"version":1,"name":"Pat"}],
			"tables":[{"id":1,"version":1,"name":"Four days"}],"opens":[` + strings.Join(week, ",") + `],"shut":[{"id":1,"version":1,"tbl_fk":1,"position":1,"date":"2026-12-24"}],
			"staff":[{"id":11,"version":1,"name":"Bo","usr_fk":1},{"id":12,"version":1,"name":"Lea","usr_fk":2,"boss":11},{"id":13,"version":1,"name":"Tim","usr_fk":3,"boss":12,"tbl_fk":1},{"id":14,"version":1,"name":"Una","usr_fk":4,"boss":13,"start":"2027-02-10"},{"id":15,"version":1,"name":"Out","usr_fk":5,"end":"2026-06-30"},{"id":16,"version":1,"name":"Pat","usr_fk":6,"boss":11,"paid":false}],
			"kinds":[{"id":1,"version":1,"name":"Holiday"},{"id":2,"version":1,"name":"Sick","tracked":false}],
			"rights":[{"id":1,"version":1,"sta_fk":13,"knd_fk":1,"from":"2026-01-01","until":"2026-12-31","days":10},{"id":2,"version":1,"sta_fk":13,"knd_fk":1,"from":"2027-01-01","until":"2027-12-31","days":12,"monthly":true}],
			"leave":[{"id":1,"version":1,"sta_fk":13,"knd_fk":1,"from":"2026-07-06","until":"2026-07-10","status":"Approved"}],
			"hours":[{"id":1,"version":1,"usr_fk":3,"date":"2026-11-04","hours":8}],
			"wages":[{"id":1,"version":1,"usr_fk":3,"from":"2026-01-01","hour":20},{"id":2,"version":1,"usr_fk":3,"from":"2026-12-01","hour":25}],
			"parts":[{"id":1,"version":1,"name":"Salary","code":"base","rule":"salary"},{"id":2,"version":1,"name":"Bonus","code":"bonus","all":false},{"id":3,"version":1,"name":"Pension","code":"pension","kind":"Off","rule":"min(gross, 3500) * 0.05","place":20},{"id":4,"version":1,"name":"Tax","code":"tax","kind":"Off","rule":"max(gross - pension - 1000, 0) * 0.3","place":30},{"id":5,"version":1,"name":"Employer","code":"employer","kind":"Cost","rule":"pension * 2","place":40}],
			"months":[{"id":1,"version":1,"from":"2027-01-01","until":"2027-01-31"},{"id":2,"version":1,"from":"2027-01-01","until":"2027-01-31"}]}`,
		"pages/staff/index.html": `<main live>{{with away "leave" "2027-01"}}{{range .people}}[{{.title}}{{range .days}}{{if .state}} {{.number}}:{{.state}}:{{.title}}{{end}}{{end}} rest{{range .days}}{{if .rest}} {{.number}}{{end}}{{end}}]{{end}}{{end}} team:{{len (below "team")}} off:{{daysOff "leave" 13 "2027-01-01" "2027-01-31"}}</main>`} {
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

func TestPeopleAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"User":"sta_usr_fk"`, `"User":"sta_name"`, "unique link to a user"},
		{`"Manager":"sta_sta_boss_fk"`, `"Manager":"sta_usr_fk"`, "link to their manager"},
		{`"Reach":"team"`, `"Reach":"all"`, "cannot see"},
		{`"Reach":"team","Others":"counted"`, `"Reach":"self","Others":"counted"`, "cannot see"},
		{`"Others":"counted"`, `"Others":"other"`, "cannot see"},
		{`"Each":"slips","Match":{"sli_mon_fk":"$mon_id"},"Of":"slips"`, `"Each":"slips","Match":{"sli_mon_fk":"$mon_from"},"Of":"slips"`, "invalid workflow"},
		{`"Match":{"sli_mon_fk":"$mon_id"},"Of":"$sli_sta_fk"`, `"Match":{"sli_mon_fk":"$mon_id"},"Of":"$sli_mon_fk"`, "invalid workflow"},
		{`"Field":"sli_sta_fk"`, `"Field":"sli_mon_fk"`, "cannot see slips"},
		{`"Person":"she_usr_fk"`, `"Person":"she_week"`, "the person it decides about"},
		{`"Also":["personnel"]`, `"Also":["nobody"]`, "unknown role"},
		{`"Days":"lea_days"`, `"Days":"lea_why"`, "derived number of days"},
		{`"HalfFirst":"lea_late"`, `"HalfFirst":"lea_why"`, "half days"},
		{`"Public":"approved"`, `"Public":"other"`, "known views"},
		{`"Link":"lea_rgt_fk"`, `"Link":"lea_knd_fk"`, "derived link"},
		{`"Carry":"knd_carry"`, `"Carry":"knd_name"`, "limits per kind"},
		{`"Code":"prt_code"`, `"Code":"prt_name"`, "unique short name"},
		{`"Names":{"salary"`, `"Names":{"min"`, "a number for min"},
		{`"Totals":{"gross":"pay"}`, `"Totals":{"gross":"day"}`, "known view for gross"},
		{`"Amount":"slp_amount"`, `"Amount":"slp_position"`, "derived amount"},
		{`"Kept":"slp_kept"`, `"Kept":"slp_entered"`, "keep the rule in Shown"},
		{`"prt_kind":"slp_kind"}`, `"prt_kind":"slp_shown"}`, "like prt_kind"},
		{`"every":"week"`, `"every":"day"`, "week or month"},
		{`"latest":{"wag_from":"hou_date"}`, `"latest":{"wag_from":"hou_hours"}`, "invalid inference"},
		{`"look":true,"live":true`, `"live":true`, "invalid inference"},
		{`"match":{"wag_usr_fk":"sta_usr_fk"},"look":true`, `"match":{"wag_usr_fk":"sta_usr_fk"},"latest":{"wag_from":"sta_start"},"look":true`, "invalid inference"},
		{`"default":0,"minimum":0`, `"default":"many","minimum":0`, "invalid default for knd_below"},
		{`"Since":{"sta_end":"mon_from"}`, `"Since":{"sta_name":"mon_from"}`, "invalid workflow"},
	} {
		a, e := Open(Options{Dir: office(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PEOPLE_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPeople(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: office(t), DatabaseURL: os.Getenv("BK_PEOPLE_TEST_DATABASE"), Now: func() time.Time { return now }, HoldSchedules: true}
	for i, name := range []string{"bo", "lea", "tim", "una", "out", "pat"} {
		role := "worker"
		if name == "bo" {
			role = "admin"
		} else if name == "pat" {
			role = "personnel"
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
	d := desk{t, a}
	defer func() { d.a.Close() }()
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

	// A link that is new finds the one record it can be. Tim has two wages.
	is("staff", 12, "same", 2.0)
	is("staff", 13, "wag_fk", nil)
	// Four working days are counted for a week, because Friday is free.
	is("leave", 1, "days", 4.0)
	is("leave", 1, "rgt_fk", 1.0)
	// Six days are left. Five move on, for three months.
	is("rights", 2, "carried", 5.0)
	is("rights", 2, "lapses", "2027-03-31")

	ask := func(who string, person, kind int, from, until, more string, want int) string {
		t.Helper()
		return d.post(who, "/api/leave", fmt.Sprintf(`{"lea_sta_fk":%d,"lea_knd_fk":%d,"lea_from":%q,"lea_until":%q%s}`, person, kind, from, until, more), want)
	}
	// Christmas Eve is closed, and half of Monday is worked.
	ask("tim", 13, 1, "2026-12-21", "2026-12-24", `,"lea_late":true`, 200)
	is("leave", 2, "days", 2.5)
	is("rights", 2, "carried", 3.5)
	holds(t, ask("tim", 13, 1, "2026-12-23", "2026-12-23", "", 422), "request for Dec 21, 2026 to Dec 24, 2026 already")
	holds(t, ask("tim", 13, 1, "2026-12-30", "2027-01-05", "", 422), "runs through Dec 31, 2026")
	holds(t, ask("tim", 13, 1, "2026-12-25", "2026-12-27", "", 422), "no working days")
	holds(t, ask("tim", 13, 1, "2028-01-03", "2028-01-04", "", 422), "no right to holiday")
	// In January one day is built up, next to what came along.
	holds(t, ask("tim", 13, 1, "2027-01-04", "2027-01-12", "", 422), "takes 6 days of holiday, and 4.5 days are left on Jan 4, 2027")
	ask("tim", 13, 1, "2027-01-04", "2027-01-07", "", 200)
	// A sick day needs no right. Nobody asks for a stranger.
	ask("tim", 13, 2, "2027-01-20", "2027-01-20", "", 200)
	is("leave", 4, "rgt_fk", nil)
	ask("tim", 12, 2, "2027-01-20", "2027-01-20", "", 403)
	ask("lea", 14, 2, "2027-01-20", "2027-01-20", "", 200)

	// Only somebody above decides, at any distance, or personnel.
	act("tim", "approve", "leave", 3, 403)
	act("out", "approve", "leave", 3, 404)
	act("una", "approve", "leave", 3, 404)
	act("lea", "approve", "leave", 3, 200)
	act("lea", "approve", "leave", 5, 200)
	act("pat", "approve", "leave", 4, 200)
	if n := strings.Count(d.get("tim", "/api/leave", 200), `"lea_id"`); n != 5 {
		t.Fatal("Tim sees his own leave and that of Una:", n)
	}
	for who, want := range map[string]int{"una": 1, "out": 0, "lea": 5, "pat": 5} {
		if n := strings.Count(d.get(who, "/api/leave", 200), `"lea_id"`); n != want {
			t.Fatal(who, "sees", n)
		}
	}
	// Everyone sees who is away. The reason stays with those who may read it.
	holds(t, d.get("out", "/staff", 200), "[Tim 4:away:Away, Jan 4, 2027 to Jan 7, 2027", "20:away:Away", "team:1", "off:5")
	// Friday is free for Tim, and Lea has no calendar of her own.
	holds(t, d.get("lea", "/staff", 200), "rest 1 2 3 8 9 10 15", "[Lea rest 2 3 9 10 16")
	holds(t, d.get("lea", "/staff", 200), "team:3")

	// A day that is closed later on gives a day back.
	table := row("tables", 1)
	d.send("bo", "PATCH", "/api/tables/1", "application/json", strings.NewReader(fmt.Sprintf(`{"tbl_version":%v,"shut":[{"shu_date":"2026-12-24"},{"shu_date":"2027-01-05"}]}`, table["version"])), 200)
	is("leave", 3, "days", 3.0)
	is("leave", 1, "days", 4.0)

	b, e := d.a.allowance("leave", 2, "2027-04-10")
	if e != nil || b["built"] != 4.0 || b["taken"] != 3.0 || b["left"] != 4.0 || b["lapsed"] != 0.5 || b["end"] != 12.0 {
		t.Fatal(b, e)
	}
	holds(t, d.post("bo", "/api/rights", `{"rgt_sta_fk":13,"rgt_knd_fk":1,"rgt_from":"2030-06-01","rgt_until":"2030-05-31","rgt_days":3}`, 422), "has to end after it begins")
	// Two rights for one kind cannot cover the same day.
	holds(t, d.post("bo", "/api/rights", `{"rgt_sta_fk":13,"rgt_knd_fk":1,"rgt_from":"2027-06-01","rgt_until":"2028-05-31","rgt_days":3}`, 422), "there is a right to holiday")
	// Nobody reports to someone below them.
	holds(t, d.post("bo", "/api/staff", `{"sta_name":"New","sta_sta_boss_fk":13}`, 200), "New")
	d.send("bo", "PATCH", "/api/staff/12", "application/json", strings.NewReader(`{"sta_version":1,"sta_sta_boss_fk":14}`), 422)

	// Hours of before are approved. New ones open a sheet for their week.
	is("sheets", 1, "status", "Approved")
	is("hours", 1, "cost", 20.0)
	d.post("tim", "/api/hours", `{"hou_date":"2026-12-17","hou_hours":6}`, 200)
	d.post("tim", "/api/hours", `{"hou_date":"2026-12-14","hou_hours":2}`, 200)
	is("hours", 2, "week", "2026-12-14")
	is("hours", 2, "cost", 25.0)
	is("sheets", 2, "hours", 8.0)
	act("tim", "hand_in", "sheets", 2, 200)
	holds(t, d.post("tim", "/api/hours", `{"hou_date":"2026-12-18","hou_hours":1}`, 422), "That week is handed in already.")
	act("tim", "accept", "sheets", 2, 403)
	act("lea", "accept", "sheets", 2, 200)

	// Hours of a login find their person as soon as there is one.
	d.post("bo", "/api/users", `{"usr_name":"Nin"}`, 200)
	d.post("bo", "/api/hours", `{"hou_usr_fk":7,"hou_date":"2026-12-17","hou_hours":1}`, 200)
	is("hours", 1, "sta_fk", 13.0)
	is("hours", 4, "sta_fk", nil)
	d.send("bo", "PATCH", "/api/staff/17", "application/json", strings.NewReader(fmt.Sprintf(`{"sta_version":%v,"sta_usr_fk":7}`, row("staff", 17)["version"])), 200)
	is("hours", 4, "sta_fk", 17.0)
	is("hours", 1, "sta_fk", 13.0)
	// Whoever asks for nobody in particular asks for themselves.
	d.post("lea", "/api/leave", `{"lea_knd_fk":2,"lea_from":"2027-02-01","lea_until":"2027-02-01"}`, 200)
	is("leave", 6, "sta_fk", 12.0)

	// The payslips follow the rules until they are fixed.
	act("bo", "prepare", "months", 1, 200)
	if n := len(d.a.state.all("slips")); n != 4 {
		t.Fatal("payslips:", n) // Una starts later, Out left and Pat is not paid.
	}
	id := 0
	for _, x := range d.a.state.all("slips") {
		if x["sta_fk"] == 13.0 {
			id = num(x["id"])
		}
	}
	is("slips", id, "net", 2295.0) // 3,000 less 150 pension, and 30% of the 1,850 above 1,000
	d.send("bo", "PATCH", fmt.Sprintf("/api/slips/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"sli_version":%v,"slip_parts":[{"slp_prt_fk":2,"slp_entered":1000}]}`, row("slips", id)["version"])), 200)
	is("slips", id, "pay", 4000.0)
	is("slips", id, "off", 1022.5) // the pension stops at 3,500
	is("slips", id, "net", 2977.5)
	rule := func(id int, text string, want int) string {
		t.Helper()
		s, _ := d.send("bo", "PATCH", fmt.Sprintf("/api/parts/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"prt_version":%v,%s}`, row("parts", id)["version"], text)), want)
		return s
	}
	holds(t, rule(1, `"prt_rule":"salary + gross"`, 422), "Salary needs its own result")
	holds(t, rule(3, `"prt_rule":"tax * 2"`, 422), "needs its own result")
	holds(t, rule(3, `"prt_rule":"wages * 2"`, 422), "Pension: there is no amount called wages")
	holds(t, rule(3, `"prt_rule":"sum(gross)"`, 422), "use amounts by their name")
	holds(t, rule(3, `"prt_code":"gross"`, 422), "a meaning already")
	holds(t, rule(3, `"prt_code":"pensions"`, 422), "uses the name pension")
	rule(3, `"prt_rule":"gross * 0.1"`, 200)
	is("slips", id, "off", 1180.0)
	act("bo", "ready", "months", 1, 200)
	is("slips", id, "day", "2027-01-31")
	is("staff", 13, "ready", "2027-01-31")
	is("staff", 14, "ready", nil)
	rule(3, `"prt_rule":"gross * 0.2"`, 200)
	is("slips", id, "off", 1180.0)
	// A correction follows the rules of the payslip it was copied from, and gets
	// none that came later.
	d.post("bo", "/api/parts", `{"prt_name":"Later","prt_code":"later","prt_kind":"Off","prt_rule":"gross * 0.5","prt_place":50}`, 200)
	// Neither does it notice that a rule is something else by now.
	rule(4, `"prt_kind":"Cost","prt_used":false`, 200)
	act("bo", "correct_slip", "slips", id, 200)
	again := num(d.a.state.all("slips")[4]["id"])
	is("slips", again, "off", 1180.0)
	d.send("bo", "PATCH", fmt.Sprintf("/api/slips/%d", again), "application/json", strings.NewReader(fmt.Sprintf(`{"sli_version":%v,"sli_salary":2000}`, row("slips", again)["version"])), 200)
	is("slips", again, "pay", 3000.0)
	is("slips", again, "off", 810.0) // 300 pension, and 30% of the 1,700 above 1,000
	// Its lines keep their rule. A new line uses the names of today, and may have
	// one that an older line had.
	change := func(lines string, want int) string {
		t.Helper()
		out, _ := d.send("bo", "PATCH", fmt.Sprintf("/api/slips/%d", again), "application/json", strings.NewReader(fmt.Sprintf(`{"sli_version":%v,"slip_parts":[%s]}`, row("slips", again)["version"], lines)), want)
		return out
	}
	same, pension := []string{}, 0
	for _, x := range d.a.state.where("slip_parts", "sli_fk", float64(again)) {
		if x["prt_fk"] == 3.0 {
			pension = num(x["id"])
		}
		same = append(same, fmt.Sprintf(`{"slp_id":%v,"slp_prt_fk":%v,"slp_entered":%v}`, x["id"], x["prt_fk"], jsonText(x["entered"])))
	}
	other := strings.Replace(strings.Join(same, ","), fmt.Sprintf(`"slp_id":%d,"slp_prt_fk":3`, pension), fmt.Sprintf(`"slp_id":%d,"slp_prt_fk":2`, pension), 1)
	holds(t, change(other, 422), "Pension was copied")
	rule(4, `"prt_rule":"0"`, 200)
	rule(5, `"prt_rule":"0"`, 200)
	rule(3, `"prt_code":"savings"`, 200)
	d.post("bo", "/api/parts", `{"prt_name":"Fund","prt_code":"pension","prt_kind":"Off","prt_all":false,"prt_rule":"savings * 0.5","prt_place":60}`, 200)
	change(strings.Join(append(same, `{"slp_prt_fk":7}`), ","), 200)
	is("slips", again, "off", 960.0) // half of the 300 that was the pension
	rule(3, `"prt_code":"was_pension"`, 422)
	try, e := d.a.ruleTrial("pay", func(k string) string { return map[string]string{"salary": "2000", "bonus": "500"}[k] })
	if e != nil || try["lines"].([]Row)[2]["amount"] != 500.0 || try["totals"].([]Row)[0]["amount"] != 2500.0 {
		t.Fatal(try, e)
	}
	// Everyone reads their own payslip, and personnel reads them all.
	for who, want := range map[string]int{"tim": 1, "lea": 1, "una": 0, "pat": 5} {
		if n := strings.Count(d.get(who, "/api/slips", 200), `"sli_id"`); n != want {
			t.Fatal(who, "sees", n, "payslips")
		}
	}
	// Leave that was refused stays with the person, and the manager loses it.
	for _, id := range []int{4, 6} {
		d.send("bo", "PATCH", fmt.Sprintf("/api/leave/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"lea_version":%v,"lea_status":"Refused"}`, row("leave", id)["version"])), 200)
	}
	for who, want := range map[string]int{"tim": 5, "lea": 5} {
		if n := strings.Count(d.get(who, "/api/leave", 200), `"lea_id"`); n != want {
			t.Fatal(who, "sees leave", n)
		}
	}
	if strings.Contains(d.get("tim", "/api/staff", 200), "sta_paid") {
		t.Fatal("a hidden field shows")
	}
	if d.a.db != nil {
		// PostgreSQL applies the same limits as memory.
		for _, who := range o.Identities[1:] {
			b := d.a.as(who)
			for _, route := range []string{"leave", "slips", "sheets", "hours", "staff"} {
				r, args := b.resource(route), []any{}
				where := b.ownerSQL(d.a.resource(route), "x", func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) })
				if where == "" {
					where = "true"
				}
				n := 0
				if e := d.a.db.QueryRow("SELECT count(*) FROM "+d.a.db.schema+q(r.Table)+" x WHERE "+where, args...).Scan(&n); e != nil || n != len(b.state.all(route)) {
					t.Fatal(who.Login, route, n, len(b.state.all(route)), e)
				}
			}
		}
	}
	// Everything opens again as it was.
	before := row("slips", id)
	d.a.Close()
	if d.a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	if after := row("slips", id); after["version"] != before["version"] || after["net"] != before["net"] {
		t.Fatal(before, after)
	}
}

// An application can say that no two records cover the same day.
func TestStretchesStayApart(t *testing.T) {
	if a, e := Open(Options{Dir: office(t, `"name":"mon_from"`, `"apart":"mon_status","name":"mon_from"`), CheckOnly: true}); e == nil {
		a.Close()
		t.Fatal("a status is no last day")
	}
	a, e := Open(Options{Dir: office(t, `"name":"mon_from"`, `"apart":"mon_until","name":"mon_from"`), HoldSchedules: true, Identities: []Identity{{Login: "bo", User: 1, Role: "admin", Secret: "bo"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	holds(t, d.post("bo", "/api/months", `{"mon_from":"2027-01-31","mon_until":"2027-02-27"}`, 422), "already covers part of this time")
	d.post("bo", "/api/months", `{"mon_from":"2027-02-01","mon_until":"2027-02-28"}`, 200)
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAllowanceBuildsUp(t *testing.T) {
	b := Allowance{}
	b.Rights.Days, b.Rights.From, b.Rights.Until, b.Rights.Monthly = "r_days", "r_from", "r_until", "r_monthly"
	r := &Resource{Route: "r", Fields: []Field{{Name: "r_days", Key: "days"}, {Name: "r_from", Key: "from"}, {Name: "r_until", Key: "until"}, {Name: "r_monthly", Key: "monthly"}}}
	x := Row{"days": 24.0, "from": "2027-03-16", "until": "2027-12-31", "monthly": true}
	for day, want := range map[string]*big.Rat{"2027-03-01": big.NewRat(0, 1), "2027-12-31": big.NewRat(24, 1), "2028-05-01": big.NewRat(24, 1)} {
		if got := b.built(r, x, day); got.Cmp(want) != 0 {
			t.Fatal(day, got)
		}
	}
	// Half of March counts, so April is a month and a half out of nine and a half.
	if n := roundDays(b.built(r, x, "2027-04-02")); n < 3.8 || n > 3.85 {
		t.Fatal(n)
	}
}

// Hours that were there before the sheets are approved, but this week goes on.
func TestThisWeekStaysOpen(t *testing.T) {
	dir := office(t)
	seed := filepath.Join(dir, "seed.json")
	data, _ := os.ReadFile(seed)
	text := strings.Replace(string(data), `"date":"2026-11-04","hours":8}`, `"date":"2026-11-04","hours":8},{"id":2,"version":1,"usr_fk":3,"date":"2026-12-21","hours":4}`, 1)
	os.WriteFile(seed, []byte(text), 0o600)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	for week, want := range map[string]string{"2026-11-02": "Approved", "2026-12-21": "Open"} {
		if x := a.state.where("sheets", "week", week); len(x) != 1 || x[0]["status"] != want {
			t.Fatal(week, x)
		}
	}
}
