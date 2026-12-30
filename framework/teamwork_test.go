package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// studioFiles is an application for people who work in teams: jobs with steps of
// their team, relations, parts and rounds. Changes come in pairs.
func studioFiles(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived = `,"optional":true`, `,"derived":true,"optional":true`
	kinds := `,"enum":["Triage","Backlog","To do","Doing","Done","Dropped"]`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("teams", "team_tem", "tem", field("tem_name", "string", ""), field("tem_private", "boolean", `,"default":false`), field("tem_triage", "boolean", `,"default":false`), field("tem_up", "boolean", `,"default":false`), field("tem_down", "boolean", `,"default":false`),
			field("tem_weeks", "integer", optional), field("tem_day", "string", `,"enum":["Monday","Wednesday"],"default":"Monday"`), field("tem_gap", "integer", optional), field("tem_ahead", "integer", optional)),
		table("members", "member_mem", "mem", field("mem_tem_fk", "integer", ""), field("mem_usr_fk", "integer", `,"within":["mem_tem_fk"]`), field("mem_here", "boolean", `,"default":true`)),
		table("states", "state_sta", "sta", field("sta_name", "string", ""), field("sta_kind", "string", kinds), field("sta_tem_fk", "integer", ""), field("sta_place", "integer", `,"default":0`), field("sta_used", "boolean", `,"default":true`)),
		table("jobs", "job_job", "job", field("job_name", "string", ""), field("job_tem_fk", "integer", optional), field("job_sta_fk", "integer", optional+`,"fits":"used","agrees":{"job_tem_fk":"sta_tem_fk"}`), field("job_stage", "string", kinds+`,"default":"To do"`), field("job_done", "boolean", `,"default":false`), field("job_finished", "date", derived), field("job_started", "date", derived),
			field("job_usr_fk", "integer", optional), field("job_job_above_fk", "integer", optional), field("job_blocked", "boolean", `,"derived":true,"default":false`), field("job_points", "number", optional), field("job_until", "date", optional), field("job_cyc_fk", "integer", optional+`,"agrees":{"job_tem_fk":"cyc_tem_fk"}`)),
		table("ties", "tie_tie", "tie", field("tie_job_from_fk", "integer", ""), field("tie_job_to_fk", "integer", ""), field("tie_kind", "string", `,"enum":["Blocks","Duplicate of","Related to"]`)),
		table("cycles", "cycle_cyc", "cyc", field("cyc_tem_fk", "integer", ""), field("cyc_name", "string", ""), field("cyc_number", "integer", ""), field("cyc_from", "date", ""), field("cyc_until", "date", ""), field("cyc_closed", "boolean", `,"default":false`),
			field("cyc_count", "integer", derived), field("cyc_done", "integer", derived), field("cyc_moved", "integer", derived), field("cyc_points", "number", derived), field("cyc_worth", "number", derived), field("cyc_left", "number", derived)),
	}, ",") + "]"
	app := `{"name":"Studio","home":"/jobs","IdentityResource":"users","DefaultUser":1,
	"Views":{"states":{"used":[{"Field":"sta_used","Op":"eq","Values":["true"]}]},"jobs":{"loose":[{"Field":"job_tem_fk","Op":"missing"}],"mine":[{"Field":"job_usr_fk","Op":"eq","Values":["5"]}],"open":[{"Field":"job_done","Op":"not","Values":["true"]}]}},
	"Presentation":{"jobs":{"Title":"job_name","Inline":["job_name","job_sta_fk","job_stage","job_usr_fk","job_points","job_until"],"Keys":{"s":"job_sta_fk","a":"job_usr_fk","n":"job_points","d":"job_until"},"Usual":{"job_points":[1,2,3,5]}},"cycles":{"Title":"cyc_name"}},
	"Stages":{"jobs":{"State":"job_sta_fk","Stage":"job_stage","Group":"job_tem_fk","Of":"sta_tem_fk","Name":"sta_name","Kind":"sta_kind","Order":"sta_place","Done":"job_done","Finished":["Done","Dropped"],"Opens":"To do","Started":"job_started","Active":["Doing"],"Ended":"job_finished","Outside":{"Flag":"tem_triage","Kind":"Triage","Owner":"job_usr_fk"},
		"First":[{"Name":"Inbox","Kind":"Triage"},{"Name":"Later","Kind":"Backlog"},{"Name":"To do","Kind":"To do"},{"Name":"Doing","Kind":"Doing"},{"Name":"Done","Kind":"Done"},{"Name":"Dropped","Kind":"Dropped"}]}},
	"Circles":{"teams":{"Private":"tem_private","Members":"members","Of":"mem_tem_fk","Who":"mem_usr_fk","Active":"mem_here","Records":{"states":"sta_tem_fk","jobs":"job_tem_fk","cycles":"cyc_tem_fk"},"Creator":true}},
	"Relations":{"jobs":{"List":"ties","From":"tie_job_from_fk","To":"tie_job_to_fk","Kind":"tie_kind","Blocked":"job_blocked","Done":"job_done","Kinds":[{"Name":"Blocks","Inverse":"Blocked by","Straight":true,"Holds":true},{"Name":"Duplicate of","Inverse":"Duplicated by","Stage":"Dropped","Straight":true},{"Name":"Related to"}]}},
	"Trees":{"jobs":{"Parent":"job_job_above_fk","Upward":"tem_up","Downward":"tem_down","Same":["job_tem_fk","job_cyc_fk"]}},
	"Rounds":{"cycles":{"Group":"cyc_tem_fk","Number":"cyc_number","Name":"cyc_name","From":"cyc_from","Until":"cyc_until","Closed":"cyc_closed","Weeks":"tem_weeks","Day":"tem_day","Gap":"tem_gap","Ahead":"tem_ahead","Work":"jobs","Link":"job_cyc_fk","Stay":["Triage","Backlog"],"Points":"job_points","Totals":{"Count":"cyc_count","Done":"cyc_done","Moved":"cyc_moved","Points":"cyc_points","DonePoints":"cyc_worth","MovedPoints":"cyc_left"}}},
	"Policies":{"maker":{"Shared":["users","teams","members","states","jobs","cycles"],"Pages":["jobs"],"Create":["jobs","teams"],"Edit":["jobs","teams"]},"reader":{"Shared":["users","jobs","states"],"Only":{"jobs":"mine loose"},"Pages":["jobs"]},"guest":{"Shared":["users","states"],"Inside":["teams","jobs"],"Owner":{"jobs":"job_usr_fk"},"Pages":["jobs"],"Edit":["jobs"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Bo"},{"id":3,"version":1,"name":"Cy"},{"id":4,"version":1,"name":"Di"},{"id":5,"version":1,"name":"Ed"}]}`,
		"pages/jobs/index.html": `{{$t := query "team"}}<main source="jobs" live>{{range $g := groups "jobs" .rows .allRows}}{{if .field}}group {{.label}}|{{.key}}|{{.count}}|{{len .all}}|{{puts "jobs" .}}|{{range .rows}} {{.job_name}}{{end}};{{end}}{{end}}keys={{keys "jobs"}}{{range rows "jobs"}}[{{.job_name}}{{range relations "jobs" .job_id}} {{.word}}:{{range .rows}}{{.job_name}},{{end}}{{end}}{{range branches "jobs" .job_id "job_name"}} {{.deep}}>{{.row.job_name}}{{end}}{{range ancestors "jobs" .job_id}} <{{.job_name}}{{end}}]{{end}}{{with query "told"}}{{range activity "jobs" .}}({{.text}}){{end}}{{end}}
			{{with $t}}both:{{len (joined (rows "teams") (rows "users"))}} {{range states "jobs" .}}({{.sta_name}}){{end}}{{with roundNow "cycles" .}}now:{{.cyc_number}} {{.cyc_name}}{{with round "cycles" .cyc_id}} {{.state}} {{.count}}/{{.active}}/{{.done}} {{plain .points}}/{{plain .donePoints}} left:{{.left}} days:{{len .days}}{{end}}{{end}}{{end}}</main>`} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// studio opens it with four people: an administrator, two makers and a guest.
// The clock stands on Wednesday 15 July 2026 until a test moves it.
func studio(t *testing.T, change ...string) (a *suite, check func(...string), clock *time.Time) {
	t.Helper()
	at := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	clock = &at
	o := bk.Options{Dir: studioFiles(t, change...), DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return *clock }}
	for i, x := range [][2]string{{"admin", "admin"}, {"bo", "maker"}, {"cy", "maker"}, {"di", "guest"}, {"ed", "reader"}} {
		o.Identities = append(o.Identities, bk.Identity{Login: x[0], User: i + 1, Role: x[1], Secret: x[0]})
	}
	a, check = bothWays(t, o)
	return a, check, clock
}

// set changes a record at the version it has now.
func (a *suite) set(path, values string, status int) string {
	a.t.Helper()
	prefix := map[string]string{"jobs": "job", "teams": "tem", "states": "sta", "cycles": "cyc", "members": "mem"}[strings.Split(path, "/")[0]]
	who := a.token
	a.token = "admin"
	v := a.one(path)[prefix+"_version"]
	a.token = who
	return a.do("PATCH", "/api/"+path, fmt.Sprintf(`{"%s_version":%v,%s`, prefix, v, values[1:]), status)
}
func (a *suite) job(more string) int {
	a.t.Helper()
	return a.made("jobs", "job", more)
}

// all lists the records of a route as an administrator reads them.
func (a *suite) all(path string) (rows []map[string]any) {
	a.t.Helper()
	who := a.token
	a.token = "admin"
	defer func() { a.token = who }()
	if e := json.Unmarshal([]byte(a.get("/api/"+path)), &rows); e != nil {
		a.t.Fatal(e)
	}
	return rows
}

// state finds the step of a team by its name.
func (a *suite) state(team int, name string) int {
	a.t.Helper()
	for _, x := range a.all("states") {
		if num(x["sta_tem_fk"]) == team && x["sta_name"] == name {
			return num(x["sta_id"])
		}
	}
	a.t.Fatal("no state", name)
	return 0
}
func num(v any) int { n, _ := v.(float64); return int(n) }

// The step, its kind and the mark for done tell the same, whichever changes.
func TestStages(t *testing.T) {
	a, _, _ := studio(t)
	north := a.made("teams", "tem", `{"tem_name":"North"}`)
	south := a.made("teams", "tem", `{"tem_name":"South"}`)
	is := func(id int, state, stage string, done bool) {
		t.Helper()
		x := a.one(fmt.Sprintf("jobs/%d", id))
		name := ""
		if x["job_sta_fk"] != nil {
			name = a.one(fmt.Sprintf("states/%d", num(x["job_sta_fk"])))["sta_name"].(string)
		}
		if name != state || x["job_stage"] != stage || x["job_done"] != done || (x["job_finished"] != nil) != done {
			t.Fatalf("%q %v %v %v, wanted %q %s %v", name, x["job_stage"], x["job_done"], x["job_finished"], state, stage, done)
		}
	}
	id := a.job(fmt.Sprintf(`{"job_name":"Paint","job_tem_fk":%d}`, north))
	path := fmt.Sprintf("jobs/%d", id)
	is(id, "To do", "To do", false)
	a.set(path, fmt.Sprintf(`{"job_sta_fk":%d}`, a.state(north, "Doing")), 200)
	is(id, "Doing", "Doing", false)
	if x := a.one(path); x["job_started"] != "2026-07-15" {
		t.Fatal(x)
	}
	a.set(path, `{"job_done":true}`, 200)
	is(id, "Done", "Done", true)
	a.set(path, `{"job_done":false}`, 200)
	is(id, "To do", "To do", false)
	a.set(path, `{"job_stage":"Dropped"}`, 200)
	is(id, "Dropped", "Dropped", true)
	a.set(path, fmt.Sprintf(`{"job_sta_fk":%d}`, a.state(north, "Doing")), 200)
	is(id, "Doing", "Doing", false)
	// A step of another team is refused, and another team has steps of its own.
	has(t, a.set(path, fmt.Sprintf(`{"job_sta_fk":%d}`, a.state(south, "Done")), 422), "belongs to another")
	review := a.made("states", "sta", fmt.Sprintf(`{"sta_name":"Review","sta_kind":"Doing","sta_tem_fk":%d,"sta_place":9}`, north))
	a.set(path, fmt.Sprintf(`{"job_sta_fk":%d}`, review), 200)
	a.set(path, `{"job_name":"Paint it"}`, 200)
	is(id, "Review", "Doing", false)
	a.set(path, fmt.Sprintf(`{"job_tem_fk":%d}`, south), 200)
	is(id, "Doing", "Doing", false)
	a.set(path, fmt.Sprintf(`{"job_tem_fk":%d,"job_sta_fk":%d}`, north, review), 200)
	is(id, "Review", "Doing", false)
	// Without a team only the kind stays.
	a.set(path, `{"job_tem_fk":null}`, 200)
	is(id, "", "Doing", false)
	a.set(path, `{"job_done":true}`, 200)
	is(id, "", "Done", true)
	a.set(path, fmt.Sprintf(`{"job_tem_fk":%d}`, south), 200)
	is(id, "Done", "Done", true)

	// A step that nobody can choose any more is not taken by itself.
	late := a.job(fmt.Sprintf(`{"job_name":"Late","job_tem_fk":%d}`, south))
	for _, name := range []string{"Doing", "Later"} {
		a.set(fmt.Sprintf("states/%d", a.state(south, name)), `{"sta_used":false}`, 200)
	}
	has(t, a.set(fmt.Sprintf("jobs/%d", late), `{"job_stage":"Doing"}`, 422), "South has no step for doing")
	a.set(fmt.Sprintf("jobs/%d", late), fmt.Sprintf(`{"job_sta_fk":%d}`, a.state(south, "Later")), 422)
	is(late, "To do", "To do", false)
	// What a step means stays while work is in it.
	has(t, a.set(fmt.Sprintf("states/%d", a.state(south, "To do")), `{"sta_kind":"Done"}`, 422), "has work in it")
	a.set(fmt.Sprintf("states/%d", a.state(south, "To do")), `{"sta_name":"Next"}`, 200)
	is(late, "Next", "To do", false)
	a.set(fmt.Sprintf("states/%d", a.state(south, "Inbox")), `{"sta_kind":"Backlog"}`, 200)
	page := a.get(fmt.Sprintf("/app/jobs?team=%d", north))
	has(t, page, "(Inbox)(Later)(To do)(Doing)(Review)(Done)(Dropped)", fmt.Sprintf("both:%d ", len(a.all("teams"))+len(a.all("users"))))

	// Work from outside waits in triage when the team wants that.
	a.token = "bo"
	is(a.job(fmt.Sprintf(`{"job_name":"Ask","job_tem_fk":%d}`, north)), "To do", "To do", false)
	a.token = "admin"
	a.set(fmt.Sprintf("teams/%d", north), `{"tem_triage":true}`, 200)
	a.token = "bo"
	asked := a.job(fmt.Sprintf(`{"job_name":"Ask again","job_tem_fk":%d}`, north))
	is(asked, "Inbox", "Triage", false)
	is(a.job(fmt.Sprintf(`{"job_name":"Sure","job_tem_fk":%d,"job_stage":"Doing"}`, north)), "Doing", "Doing", false)
	// Who sends it does not keep it, but can name somebody else.
	for who, want := range map[int]any{2: nil, 3: 3.0} {
		sent := a.job(fmt.Sprintf(`{"job_name":"Sent","job_tem_fk":%d,"job_usr_fk":%d}`, north, who))
		if x := a.one(fmt.Sprintf("jobs/%d", sent)); x["job_usr_fk"] != want {
			t.Fatalf("a sent job is with %v, not %v", x["job_usr_fk"], want)
		}
	}
	a.token = "admin"
	is(a.job(fmt.Sprintf(`{"job_name":"Mine","job_tem_fk":%d}`, north)), "To do", "To do", false)
}

// A private team keeps its records to its members, whatever a role shows.
func TestCircles(t *testing.T) {
	a, check, _ := studio(t)
	a.token = "bo"
	secret := a.made("teams", "tem", `{"tem_name":"Secret","tem_private":true}`)
	public := a.made("teams", "tem", `{"tem_name":"Open"}`)
	hidden := a.job(fmt.Sprintf(`{"job_name":"Hidden work","job_tem_fk":%d}`, secret))
	seen := a.job(fmt.Sprintf(`{"job_name":"Open work","job_tem_fk":%d}`, public))
	loose := a.job(`{"job_name":"Loose work"}`)
	list := []string{"/api/jobs", "/api/teams", "/api/states", "/api/members", "/app/jobs", "/export/jobs", "/export/jobs?q=work", "/api/cycles"}
	reads := func(who, path string, want ...string) {
		t.Helper()
		a.token = who
		text := a.get(path)
		for _, name := range []string{"Hidden work", "Open work", "Loose work", "Secret"} {
			wanted := false
			for _, x := range want {
				wanted = wanted || x == name
			}
			if strings.Contains(text, name) != wanted {
				t.Errorf("%s %s: %s is %v\n%.600s", who, path, name, !wanted, text)
			}
		}
	}
	for _, who := range []string{"bo", "cy"} {
		a.token = who
		check(list...)
	}
	reads("bo", "/api/jobs", "Hidden work", "Open work", "Loose work")
	reads("cy", "/api/jobs", "Open work", "Loose work")
	reads("cy", "/app/jobs", "Open work", "Loose work")
	reads("cy", "/api/teams")
	reads("bo", "/api/teams", "Secret")
	reads("admin", "/api/jobs", "Hidden work", "Open work", "Loose work")
	a.token = "cy"
	a.do("GET", fmt.Sprintf("/api/jobs/%d", hidden), "", 404)
	a.do("GET", fmt.Sprintf("/api/teams/%d", secret), "", 404)
	a.set(fmt.Sprintf("jobs/%d", hidden), `{"job_name":"Mine"}`, 404)
	a.do("POST", "/api/jobs", fmt.Sprintf(`{"job_name":"Let me in","job_tem_fk":%d}`, secret), 422)
	a.set(fmt.Sprintf("jobs/%d", seen), fmt.Sprintf(`{"job_tem_fk":%d}`, secret), 422)
	// A guest sees what is theirs, and the work of the teams they are in.
	a.token = "di"
	check(list[0], list[4], list[5])
	reads("di", "/api/jobs")
	a.token = "admin"
	a.do("POST", "/api/members", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":4}`, public), 200)
	a.do("POST", "/api/members", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":4}`, public), 422)
	a.set(fmt.Sprintf("jobs/%d", loose), `{"job_usr_fk":4}`, 200)
	reads("di", "/api/jobs", "Open work", "Loose work")
	a.token = "di"
	check(list[0], list[1], list[4], list[5])
	a.token = "admin"
	a.do("POST", "/api/members", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":3}`, secret), 200)
	reads("cy", "/api/jobs", "Hidden work", "Open work", "Loose work")
	a.token = "cy"
	check(list...)
	// A role can be shown what is in one of several views.
	reads("ed", "/api/jobs", "Loose work")
	a.token = "admin"
	a.set(fmt.Sprintf("jobs/%d", seen), `{"job_usr_fk":5}`, 200)
	reads("ed", "/api/jobs", "Open work", "Loose work")
	a.token = "admin"
	a.set(fmt.Sprintf("jobs/%d", loose), fmt.Sprintf(`{"job_tem_fk":%d}`, public), 200)
	reads("ed", "/app/jobs", "Open work")
	check(list[0], list[4], list[5])
	// Whoever leaves sees it no longer, and can come back.
	for _, x := range a.all("members") {
		if num(x["mem_usr_fk"]) == 3 {
			a.token = "admin"
			a.set(fmt.Sprintf("members/%d", num(x["mem_id"])), `{"mem_here":false}`, 200)
			reads("cy", "/api/jobs", "Open work", "Loose work")
			check(list...)
			a.token = "admin"
			a.set(fmt.Sprintf("members/%d", num(x["mem_id"])), `{"mem_here":true}`, 200)
			reads("cy", "/app/jobs", "Hidden work", "Open work", "Loose work")
		}
	}
	// Their own work in a private team they are not in stays out of sight.
	a.token = "admin"
	a.set(fmt.Sprintf("jobs/%d", hidden), `{"job_usr_fk":4}`, 200)
	reads("di", "/api/jobs", "Open work", "Loose work")
	a.token = "di"
	check(list[0], list[4], list[5])
}

func (a *suite) relate(status, id int, kind string, other any, more string) string {
	a.t.Helper()
	b, _ := json.Marshal(other)
	return a.do("POST", "/api/relations/jobs", fmt.Sprintf(`{"id":%d,"kind":%q,"other":%s%s}`, id, kind, b, more), status)
}

func TestRelations(t *testing.T) {
	a, check, _ := studio(t)
	one, two, three := a.job(`{"job_name":"One"}`), a.job(`{"job_name":"Two"}`), a.job(`{"job_name":"Three"}`)
	blocked := func(id int, want bool) {
		t.Helper()
		if x := a.one(fmt.Sprintf("jobs/%d", id)); x["job_blocked"] != want {
			t.Fatalf("%v is blocked: %v", x["job_name"], x["job_blocked"])
		}
	}
	a.token = "bo"
	has(t, a.relate(200, one, "Blocks", two, ""), `"word":"Blocks"`, `"job_name":"Two"`)
	a.token = "admin"
	blocked(one, false)
	blocked(two, true)
	a.relate(200, three, "blocked by", "JOB-2", "")
	blocked(three, true)
	has(t, a.relate(422, three, "Blocks", one, ""), "already comes before")
	a.relate(422, one, "Blocks", two, "")
	a.relate(422, two, "Blocked by", one, "")
	a.relate(422, one, "Blocks", one, "")
	a.relate(422, one, "Likes", two, "")
	a.relate(422, one, "Blocks", "TEM-1", "")
	a.relate(404, one, "Blocks", 99, "")
	a.relate(200, one, "Related to", three, "")
	a.relate(422, three, "Related to", one, "")
	check("/app/jobs")
	page := a.get("/app/jobs")
	has(t, page, "[One Blocks:Two, Related to:Three,]", "[Two Blocked by:One, Blocks:Three,]", "[Three Blocked by:Two, Related to:One,]")
	// Done work holds nobody up, until it is opened again.
	a.set(fmt.Sprintf("jobs/%d", one), `{"job_done":true}`, 200)
	blocked(two, false)
	blocked(three, true)
	a.set(fmt.Sprintf("jobs/%d", one), `{"job_stage":"Doing"}`, 200)
	blocked(two, true)
	a.relate(200, two, "Blocked by", one, `,"remove":true`)
	blocked(two, false)
	a.relate(404, two, "Blocked by", one, `,"remove":true`)
	a.relate(200, three, "Related to", one, `,"remove":true`)
	// A duplicate closes.
	a.relate(200, three, "Duplicate of", one, "")
	if x := a.one(fmt.Sprintf("jobs/%d", three)); x["job_stage"] != "Dropped" || x["job_done"] != true {
		t.Fatal(x)
	}
	// The list of ties is written this way only, and roles do not read it.
	a.do("POST", "/api/ties", fmt.Sprintf(`{"tie_job_from_fk":%d,"tie_job_to_fk":%d,"tie_kind":"Blocks"}`, one, two), 422)
	a.token = "bo"
	a.do("GET", "/api/ties", "", 404)
	// A tie with work that somebody cannot see is not shown to them.
	secret := a.made("teams", "tem", `{"tem_name":"Secret","tem_private":true}`)
	quiet := a.job(fmt.Sprintf(`{"job_name":"Quiet","job_tem_fk":%d}`, secret))
	a.relate(200, quiet, "Blocks", two, "")
	check("/app/jobs")
	has(t, a.get("/app/jobs"), "Quiet")
	a.token = "cy"
	check("/app/jobs")
	if text := a.get("/app/jobs") + a.get(fmt.Sprintf("/api/relations/jobs?id=%d", two)); strings.Contains(text, "Quiet") {
		t.Fatal(text)
	}
	a.relate(404, two, "Related to", quiet, "")
	a.token = "di"
	a.relate(404, one, "Related to", two, "")
}

// The other record of a tie is found by its title, by whoever may see it.
func TestFindRelated(t *testing.T) {
	a, check, _ := studio(t)
	find := func(id int, kind, text string, want ...int) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/query/references", strings.NewReader(url.Values{"resource": {"jobs"}, "relates": {fmt.Sprint(id)}, "kind": {kind}, "q": {text}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		var rows []struct{ ID int }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &rows) != nil {
			t.Fatal(w.Code, w.Body)
		}
		got := []int{}
		for _, x := range rows {
			got = append(got, x.ID)
		}
		if !slices.Equal(got, append([]int{}, want...)) {
			t.Fatalf("%q as %s: got %v, want %v: %s", text, a.token, got, want, w.Body)
		}
	}
	secret := a.made("teams", "tem", `{"tem_name":"Secret","tem_private":true}`)
	one, two, three := a.job(`{"job_name":"Paint the door"}`), a.job(`{"job_name":"Order red paint"}`), a.job(`{"job_name":"Paint is dry"}`)
	quiet := a.job(fmt.Sprintf(`{"job_name":"Paint in secret","job_tem_fk":%d}`, secret))
	a.set(fmt.Sprintf("jobs/%d", three), `{"job_done":true}`, 200)
	for range 2 {
		a.token = "admin"
		find(one, "Blocks", "PAINT", quiet, two, three)
		find(one, "Blocks", "paint red", two)
		find(one, "Blocks", "", quiet, two, three)
		find(one, "Blocks", "100%")
		a.token = "cy"
		find(one, "Blocks", "paint", two, three)
		find(one, "Blocks", fmt.Sprintf("job-%d", quiet))
		find(one, "Blocks", fmt.Sprintf("JOB-%d", three), three)
		find(one, "Blocks", fmt.Sprint(two), two)
		find(one, "Blocks", fmt.Sprintf("tem-%d", two))
		find(one, "Blocks", fmt.Sprint(one))
		check("/app/jobs")
	}
	// What is tied like that already is left out, and can be tied otherwise.
	a.relate(200, one, "Blocks", two, "")
	find(one, "Blocks", "red")
	find(one, "Related to", "red", two)
	find(two, "Blocked by", "door")
	for body, status := range map[string]int{fmt.Sprintf("resource=jobs&relates=%d", quiet): 404, "resource=teams&relates=1": 404, "resource=jobs&relates=1&q=" + strings.Repeat("a", 300): 400} {
		r := httptest.NewRequest("POST", "http://localhost/query/references", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer cy")
		w := httptest.NewRecorder()
		if a.h.ServeHTTP(w, r); w.Code != status {
			t.Fatal(body, w.Code, w.Body)
		}
	}
}

func TestTrees(t *testing.T) {
	a, check, _ := studio(t)
	team := a.made("teams", "tem", `{"tem_name":"North"}`)
	below := func(name string, id int) int {
		t.Helper()
		return a.job(fmt.Sprintf(`{"job_name":%q,"job_job_above_fk":%d}`, name, id))
	}
	top := a.job(fmt.Sprintf(`{"job_name":"House","job_tem_fk":%d}`, team))
	roof, wall := below("Roof", top), below("Wall", top)
	tile := below("Tile", roof)
	if x := a.one(fmt.Sprintf("jobs/%d", tile)); num(x["job_tem_fk"]) != team || x["job_stage"] != "To do" || x["job_sta_fk"] == nil {
		t.Fatal(x)
	}
	for _, id := range []int{top, roof, tile} {
		has(t, a.set(fmt.Sprintf("jobs/%d", top), fmt.Sprintf(`{"job_job_above_fk":%d}`, id), 422), "below")
	}
	check("/app/jobs")
	has(t, a.get("/app/jobs"), "[House 1>Roof 2>Tile 1>Wall]", "[Tile &lt;House &lt;Roof]")
	done := func(id int) bool { return a.one(fmt.Sprintf("jobs/%d", id))["job_done"] == true }
	finish := func(id int) { t.Helper(); a.set(fmt.Sprintf("jobs/%d", id), `{"job_done":true}`, 200) }
	// A team that did not ask for it closes everything by hand.
	finish(tile)
	if done(roof) {
		t.Fatal("closed by itself")
	}
	a.set(fmt.Sprintf("jobs/%d", tile), `{"job_done":false}`, 200)
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_up":true}`, 200)
	finish(tile)
	if !done(roof) || done(top) {
		t.Fatal("the roof is done, the house is not")
	}
	finish(wall)
	if !done(top) {
		t.Fatal("the house is done")
	}
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_up":false,"tem_down":true}`, 200)
	shed := a.job(fmt.Sprintf(`{"job_name":"Shed","job_tem_fk":%d}`, team))
	door := below("Door", shed)
	lock := below("Lock", door)
	a.set(fmt.Sprintf("jobs/%d", shed), `{"job_stage":"Dropped"}`, 200)
	if x := a.one(fmt.Sprintf("jobs/%d", lock)); x["job_stage"] != "Dropped" || !done(door) {
		t.Fatal(x)
	}
	deep := top
	for i := 0; i < 11; i++ {
		deep = below("Deeper", deep)
	}
	has(t, a.do("POST", "/api/jobs", fmt.Sprintf(`{"job_name":"Too deep","job_job_above_fk":%d}`, deep), 422), "levels deep")
	// Nor does it get deeper by moving a branch below another one.
	shallow := a.job(`{"job_name":"Branch"}`)
	below("Leaf", below("Twig", shallow))
	up := a.one(fmt.Sprintf("jobs/%d", deep))["job_job_above_fk"]
	has(t, a.set(fmt.Sprintf("jobs/%d", shallow), fmt.Sprintf(`{"job_job_above_fk":%v}`, up), 422), "levels deep")
	for range 2 {
		up = a.one(fmt.Sprintf("jobs/%v", up))["job_job_above_fk"]
	}
	a.set(fmt.Sprintf("jobs/%d", shallow), fmt.Sprintf(`{"job_job_above_fk":%v}`, up), 200)
}

// A total over what is below a record counts every level, and follows a record
// that moves, closes or changes.
func TestTreeTotals(t *testing.T) {
	const old = `{"name":"job_until",`
	total := func(more string) string {
		return `{"name":"job_all","label":"all","type":"number","description":"A field.","formula":"` + more + `"},` + old
	}
	a, check, _ := studio(t, old, total("job_points + sum(job_all, open)"))
	r := rand.New(rand.NewPCG(7, 11))
	type node struct {
		above, points int
		done          bool
	}
	made := map[int]*node{}
	var ids []int
	same := func() {
		t.Helper()
		var all func(int) int
		all = func(id int) int {
			n := made[id].points
			for _, x := range ids {
				if made[x].above == id && !made[x].done {
					n += all(x)
				}
			}
			return n
		}
		for _, x := range a.all("jobs") {
			if got, want := num(x["job_all"]), all(num(x["job_id"])); got != want {
				t.Fatalf("job %v totals %d, wanted %d", x["job_id"], got, want)
			}
		}
	}
	link := func(id int) string {
		if id == 0 {
			return "null"
		}
		return fmt.Sprint(id)
	}
	for i := 0; i < 14; i++ {
		x := &node{points: r.IntN(9)}
		if len(ids) > 0 && r.IntN(4) > 0 {
			x.above = ids[r.IntN(len(ids))]
		}
		id := a.job(fmt.Sprintf(`{"job_name":"J","job_points":%d,"job_job_above_fk":%s}`, x.points, link(x.above)))
		made[id], ids = x, append(ids, id)
	}
	same()
	under := func(id, top int) bool {
		for ; id != 0; id = made[id].above {
			if id == top {
				return true
			}
		}
		return false
	}
	for i := 0; i < 40; i++ {
		id := ids[r.IntN(len(ids))]
		x, path := made[id], fmt.Sprintf("jobs/%d", id)
		switch r.IntN(3) {
		case 0:
			x.points = r.IntN(9)
			a.set(path, fmt.Sprintf(`{"job_points":%d}`, x.points), 200)
		case 1:
			x.done = !x.done
			a.set(path, fmt.Sprintf(`{"job_done":%v}`, x.done), 200)
		default:
			to := 0
			if r.IntN(4) > 0 {
				to = ids[r.IntN(len(ids))]
			}
			status := 200
			if under(to, id) && to != 0 {
				status = 422
			} else {
				x.above = to
			}
			a.set(path, fmt.Sprintf(`{"job_job_above_fk":%s}`, link(to)), status)
		}
		same()
	}
	check("/app/jobs")
	// Only the way down ends somewhere. A total next to itself does not.
	for _, bad := range []string{"job_all + 1", "sum(job_all) + job_all"} {
		if x, e := bk.Open(bk.Options{Dir: studioFiles(t, old, total(bad)), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			x.Close()
			t.Error("accepted", bad)
		}
	}
}

// Totals of a tree that existed before the formula did settle at the start.
func TestTreeTotalsOfBefore(t *testing.T) {
	at := time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)
	file := filepath.Join(t.TempDir(), "state.json")
	o := bk.Options{Dir: studioFiles(t), File: file, HoldSchedules: true, Now: func() time.Time { return at }, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	x, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	a := &suite{t: t, h: x.Handler(), token: "admin"}
	above := 0
	for i := 0; i < 12; i++ {
		more := ""
		if above > 0 {
			more = fmt.Sprintf(`,"job_job_above_fk":%d`, above)
		}
		above = a.job(fmt.Sprintf(`{"job_name":"J","job_points":1%s}`, more))
	}
	x.Close()
	const old = `{"name":"job_until",`
	o.Dir = studioFiles(t, old, `{"name":"job_all","label":"all","type":"number","description":"A field.","formula":"job_points + sum(job_all)"},`+old)
	if x, e = bk.Open(o); e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	a.h = x.Handler()
	for i, row := range a.all("jobs") {
		if num(row["job_all"]) != 12-i {
			t.Fatal(i, row["job_all"])
		}
	}
}

func TestRounds(t *testing.T) {
	a, check, clock := studio(t)
	team := a.made("teams", "tem", `{"tem_name":"North"}`)
	cycles := func() string {
		var out []string
		for _, x := range a.all("cycles") {
			out = append(out, fmt.Sprintf("%v %v %v", x["cyc_number"], x["cyc_from"], x["cyc_until"]))
		}
		return strings.Join(out, "; ")
	}
	is := func(want string) {
		t.Helper()
		if got := cycles(); got != want {
			t.Fatalf("%s\nwanted %s", got, want)
		}
	}
	is("")
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_weeks":2,"tem_gap":1}`, 200)
	is("1 2026-07-20 2026-08-02; 2 2026-08-10 2026-08-23")
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_ahead":3}`, 200)
	is("1 2026-07-20 2026-08-02; 2 2026-08-10 2026-08-23; 3 2026-08-31 2026-09-13")
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_ahead":1}`, 200)
	job := func(name, stage string, points int) int {
		t.Helper()
		return a.job(fmt.Sprintf(`{"job_name":%q,"job_tem_fk":%d,"job_cyc_fk":1,"job_stage":%q,"job_points":%d}`, name, team, stage, points))
	}
	doing, later, done, dropped := job("Doing", "Doing", 3), job("Later", "Backlog", 5), job("Done", "To do", 2), job("Dropped", "To do", 8)
	*clock = clock.AddDate(0, 0, 7)
	a.set(fmt.Sprintf("jobs/%d", done), `{"job_done":true}`, 200)
	a.set(fmt.Sprintf("jobs/%d", dropped), `{"job_stage":"Dropped"}`, 200)
	page := fmt.Sprintf("/app/jobs?team=%d", team)
	check(page)
	has(t, a.get(page), "now:1 Cycle 1 now 3/1/1 10/2 left:12 days:14")
	*clock = clock.AddDate(0, 0, 14)
	a.set("cycles/1", `{"cyc_closed":true}`, 200)
	if x := a.one("cycles/1"); x["cyc_count"] != 3.0 || x["cyc_done"] != 1.0 || x["cyc_moved"] != 2.0 || x["cyc_points"] != 10.0 || x["cyc_worth"] != 2.0 || x["cyc_left"] != 8.0 {
		t.Fatal(x)
	}
	for id, want := range map[int]any{doing: 2.0, later: nil, done: 1.0, dropped: 1.0} {
		if x := a.one(fmt.Sprintf("jobs/%d", id)); x["job_cyc_fk"] != want {
			t.Fatalf("%v is in %v, wanted %v", x["job_name"], x["job_cyc_fk"], want)
		}
	}
	check(page)
	has(t, a.get(page), "now:2 Cycle 2 ahead 1/1/0")
	// Closing the last one makes the next, and nothing is made twice.
	a.set("cycles/2", `{"cyc_closed":true}`, 200)
	a.set("cycles/3", `{"cyc_closed":true}`, 200)
	is("1 2026-07-20 2026-08-02; 2 2026-08-10 2026-08-23; 3 2026-08-31 2026-09-13; 4 2026-09-21 2026-10-04")
	if x := a.one(fmt.Sprintf("jobs/%d", doing)); x["job_cyc_fk"] != 4.0 {
		t.Fatal(x)
	}
	// After a long break the next one starts anew.
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_weeks":0}`, 200)
	*clock = time.Date(2027, 1, 6, 9, 0, 0, 0, time.UTC)
	a.set("cycles/4", `{"cyc_closed":true}`, 200)
	if x := a.one(fmt.Sprintf("jobs/%d", doing)); x["job_cyc_fk"] != nil {
		t.Fatal(x)
	}
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_weeks":1,"tem_day":"Wednesday","tem_gap":null}`, 200)
	if got := cycles(); !strings.HasSuffix(got, "; 5 2027-01-06 2027-01-12; 6 2027-01-13 2027-01-19") {
		t.Fatal(got)
	}
}

// The choices for a letter tell what the records have now, and a group says
// what a record gets that is dragged to it.
func TestKeys(t *testing.T) {
	a, check, _ := studio(t)
	north := a.made("teams", "tem", `{"tem_name":"North"}`)
	south := a.made("teams", "tem", `{"tem_name":"South"}`)
	review := a.made("states", "sta", fmt.Sprintf(`{"sta_name":"Check","sta_kind":"Doing","sta_tem_fk":%d,"sta_place":9}`, north))
	one := a.job(fmt.Sprintf(`{"job_name":"One","job_tem_fk":%d,"job_sta_fk":%d,"job_points":2}`, north, review))
	two := a.job(fmt.Sprintf(`{"job_name":"Two","job_tem_fk":%d,"job_usr_fk":3}`, north))
	other := a.job(fmt.Sprintf(`{"job_name":"Other","job_tem_fk":%d}`, south))
	loose := a.job(`{"job_name":"Loose"}`)
	ask := func(status int, field, q string, ids ...int) string {
		t.Helper()
		return a.do("POST", "/query/choices", fmt.Sprintf("resource=jobs&field=%s&rows=%s&q=%s", field, strings.Trim(strings.ReplaceAll(fmt.Sprint(ids), " ", ","), "[]"), q), status)
	}
	a.token = "bo"
	text := ask(200, "job_sta_fk", "", one, two)
	has(t, text, `"field":"job_sta_fk"`, `"hint":"","label":"Check","on":1`, `"label":"To do","on":1`, `"label":"Inbox","on":0`)
	if strings.Count(text, `"label":"To do"`) != 1 || strings.Index(text, `"Doing"`) > strings.Index(text, `"Check"`) {
		t.Fatal(text)
	}
	// Records of two teams share the kinds.
	text = ask(200, "job_sta_fk", "", one, other)
	has(t, text, `"field":"job_stage"`, `"label":"Doing","on":1`)
	without(t, text, "Check")
	has(t, ask(200, "job_sta_fk", "", loose), `"field":"job_stage"`, `"label":"To do","on":1`)
	text = ask(200, "job_usr_fk", "", one, two)
	has(t, text, `"label":"No usr","on":1`, `"hint":"You","label":"Bo"`, `"label":"Cy","on":1`)
	if strings.Index(text, `"Bo"`) > strings.Index(text, `"Ada"`) {
		t.Fatal(text)
	}
	without(t, ask(200, "job_usr_fk", "cy", one), "Ada")
	has(t, ask(200, "job_points", "", one), `"kind":"number"`, `"label":"2","on":1`, `"label":"5","on":0`)
	has(t, ask(200, "job_until", "", one), `"label":"Today"`, `"hint":"Fri 17 Jul","label":"Friday","on":0,"value":"2026-07-17"`, `"hint":"Mon 20 Jul"`)
	ask(404, "job_stage_", "", one)
	ask(404, "job_tem_fk", "", one)
	ask(422, "job_points", "")
	ask(404, "job_points", "", 99)
	a.do("POST", "/api/jobs/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":1},{"id":%d,"version":1}],"values":{"job_stage":"Doing"}}`, other, loose), 200)
	// Each gets its own step back, and not just one of the same kind.
	had := func(id int) string {
		x := a.one(fmt.Sprintf("jobs/%d", id))
		return fmt.Sprint(x["job_sta_fk"], x["job_stage"], x["job_version"])
	}
	before := had(one)
	back := asked(t, a, "/api/jobs/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":1},{"id":%d,"version":1}],"values":{"job_stage":"Done"}}`, one, two), 200)
	if had(one) == before || back.Undo == nil {
		t.Fatal(had(one))
	}
	if out := asked(t, a, "/api/jobs/each", undo(back.Undo.Rows...), 200); len(out.Failed) > 0 || had(one) != strings.TrimSuffix(before, "1")+"3" {
		t.Fatal(before, had(one), out)
	}
	page := "/app/jobs?group=job_sta_fk"
	check(page, page+"&sort=-job_sta_fk", "/app/jobs?group=job_usr_fk")
	todo, doing := a.state(north, "To do"), a.state(south, "Doing")
	has(t, a.get(page), fmt.Sprintf("group To do|%d|1|1|job_sta_fk=%d| Two;", todo, todo), "group Doing|Doing|1|1|job_stage=Doing| Loose;", fmt.Sprintf("group Doing|%d|1|1|job_sta_fk=%d| Other;", doing, doing), "group Check|", `{&#34;field&#34;:&#34;job_usr_fk&#34;,&#34;key&#34;:&#34;a&#34;,&#34;label&#34;:&#34;usr&#34;}`)
	has(t, a.get("/app/jobs?group=job_usr_fk"), "group Without usr||3|3|job_usr_fk=| One Other Loose;", "group Cy|3|1|1|job_usr_fk=3| Two;")
	// The hidden team and a role that only reads offer nothing.
	secret := a.made("teams", "tem", `{"tem_name":"Secret","tem_private":true}`)
	quiet := a.job(fmt.Sprintf(`{"job_name":"Quiet","job_tem_fk":%d}`, secret))
	a.token = "cy"
	ask(404, "job_sta_fk", "", quiet)
	has(t, ask(200, "job_sta_fk", "", quiet, two), `"on":1`)
	a.token = "di"
	ask(404, "job_sta_fk", "", two)
	broken := func(change ...string) {
		t.Helper()
		if _, e := bk.Open(bk.Options{Dir: studioFiles(t, change...)}); e == nil {
			t.Error("accepted", change)
		}
	}
	broken(`"s":"job_sta_fk"`, `"j":"job_sta_fk"`)
	broken(`"s":"job_sta_fk"`, `"s":"job_name"`)
	broken(`"s":"job_sta_fk"`, `"s":"job_tem_fk"`)
	broken(`"s":"job_sta_fk"`, `"s":"job_usr_fk"`)
}

// Work that was finished before there were stages gets the one that says so.
func TestStagesOfBefore(t *testing.T) {
	dir, file := studioFiles(t), filepath.Join(t.TempDir(), "s.json")
	o := bk.Options{Dir: dir, File: file, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	a := open(t, o)
	a.token = "admin"
	old, now := a.job(`{"job_name":"Old"}`), a.job(`{"job_name":"New","job_stage":"Doing"}`)
	a.set(fmt.Sprintf("jobs/%d", old), `{"job_done":true}`, 200)
	b, e := os.ReadFile(file)
	if e != nil || strings.Count(string(b), `"stage":"Done"`) != 1 {
		t.Fatal(e, string(b))
	}
	if e = os.WriteFile(file, []byte(strings.Replace(string(b), `"stage":"Done"`, `"stage":"To do"`, 1)), 0o600); e != nil {
		t.Fatal(e)
	}
	a = open(t, o)
	a.token = "admin"
	if x := a.one(fmt.Sprintf("jobs/%d", old)); x["job_stage"] != "Done" || x["job_done"] != true || x["job_version"] != 3.0 {
		t.Fatal(x)
	}
	if x := a.one(fmt.Sprintf("jobs/%d", now)); x["job_stage"] != "Doing" || x["job_version"] != 1.0 {
		t.Fatal(x)
	}
}

// A mistake in the settings stops the start and says what is wrong.
func TestTeamworkDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Stages":{"jobs":{`, `"Stages":{"works":{`, `invalid stages of works`},
		{`"State":"job_sta_fk"`, `"State":"job_name"`, `"job_name" for the stages`},
		{`"State":"job_sta_fk"`, `"State":"job_step"`, `"job_step" for the stages`},
		{`"Stage":"job_stage"`, `"Stage":"job_name"`, `"job_name" for the stages`},
		{`"Name":"sta_name"`, `"Name":"sta_kind"`, `"sta_kind" for the stages`},
		{`"Order":"sta_place"`, `"Order":"sta_name"`, `"sta_name" for the stages`},
		{`"Kind":"sta_kind"`, `"Kind":"sta_name"`, `"sta_name" for the stages`},
		{`"Finished":["Done","Dropped"]`, `"Finished":[]`, `never finish`},
		{`"Finished":["Done","Dropped"]`, `"Finished":["Gone"]`, `no kind "Gone"`},
		{`"Opens":"To do"`, `"Opens":"Soon"`, `no kind "Soon"`},
		{`"Active":["Doing"]`, `"Active":["Busy"]`, `no kind "Busy"`},
		{`"Of":"sta_tem_fk",`, ``, `both Group and Of`},
		{`"Group":"job_tem_fk"`, `"Group":"job_name"`, `"job_name" for the stages`},
		{`"Of":"sta_tem_fk"`, `"Of":"sta_place"`, `"sta_place" for the stages`},
		{`"Done":"job_done","Finished"`, `"Done":"job_blocked","Finished"`, `"job_blocked" for the stages`},
		{`"Started":"job_started",`, ``, `both Started and Active`},
		{`"Started":"job_started"`, `"Started":"job_until"`, `"job_until" for the stages`},
		{`"Ended":"job_finished"`, `"Ended":"job_until"`, `"job_until" for the stages`},
		{`"Flag":"tem_triage"`, `"Flag":"tem_name"`, `"tem_name" for the stages`},
		{`"Owner":"job_usr_fk"}`, `"Owner":"job_tem_fk"}`, `"job_tem_fk" for the stages`},
		{`"Kind":"Triage","Owner"`, `"Kind":"Door","Owner"`, `no kind "Door"`},
		{`{"Name":"Later","Kind":"Backlog"}`, `{"Name":" ","Kind":"Backlog"}`, `invalid first stages`},
		{`{"Name":"Later","Kind":"Backlog"}`, `{"Name":"Later","Kind":"Never"}`, `no kind "Never"`},
		{`"Circles":{"teams"`, `"Circles":{"clubs"`, `invalid circle clubs`},
		{`"Members":"members"`, `"Members":"people"`, `invalid circle teams`},
		{`"Private":"tem_private"`, `"Private":"tem_name"`, `yes or no for private`},
		{`"Of":"mem_tem_fk"`, `"Of":"mem_usr_fk"`, `need a link to it`},
		{`"Who":"mem_usr_fk"`, `"Who":"mem_tem_fk"`, `link to a user, once in each`},
		{`,"within":["mem_tem_fk"]`, ``, `link to a user, once in each`},
		{`"Active":"mem_here"`, `"Active":"mem_usr_fk"`, `yes or no for active`},
		{`"Records":{"states"`, `"Records":{"members":"mem_tem_fk","states"`, `invalid records members`},
		{`"jobs":"job_tem_fk"`, `"jobs":"job_usr_fk"`, `no link to teams`},
		{`"Inside":["teams","jobs"]`, `"Inside":["users"]`, `has no circle`},
		{`"Shared":["users","states"],"Inside"`, `"Shared":["users","states","teams"],"Inside"`, `sees all teams already`},
		{`"Relations":{"jobs":{"List":"ties"`, `"Relations":{"jobs":{"List":"knots"`, `invalid relations`},
		{`"From":"tie_job_from_fk"`, `"From":"tie_kind"`, `link "tie_kind"`},
		{`"To":"tie_job_to_fk"`, `"To":"tie_job_from_fk"`, `need a kind`},
		{`"Kind":"tie_kind"`, `"Kind":"tie_sort"`, `need a kind`},
		{`{"Name":"Related to"}`, `{"Name":"Near"}`, `invalid relation "Near"`},
		{`{"Name":"Related to"}`, `{"Name":"Blocks"}`, `invalid relation "Blocks"`},
		{`{"Name":"Related to"}`, `{"Name":"Related to","Straight":true}`, `invalid relation "Related to"`},
		{`{"Name":"Related to"}`, `{"Name":"Related to","Inverse":"Blocked by"}`, `invalid relation "Related to"`},
		{`{"Name":"Related to"}`, `{"Name":"Related to","Inverse":"Related to"}`, `invalid relation "Related to"`},
		{`"Stage":"Dropped","Straight"`, `"Stage":"Doing","Straight"`, `unknown stage`},
		{`"Blocked":"job_blocked","Done":"job_done",`, ``, `need Blocked and Done`},
		{`"Blocked":"job_blocked","Done":"job_done",`, `"Blocked":"job_blocked",`, `need Blocked and Done`},
		{`"Blocked":"job_blocked"`, `"Blocked":"job_done"`, `no derived yes or no`},
		{`"Done":"job_done","Kinds"`, `"Done":"job_name","Kinds"`, `no yes or no "job_name"`},
		{`"Shared":["users","teams","members"`, `"Shared":["ties","users","teams","members"`, `through their records only`},
		{`"Trees":{"jobs"`, `"Trees":{"works"`, `invalid tree works`},
		{`"Parent":"job_job_above_fk"`, `"Parent":"job_usr_fk"`, `link to the record above`},
		{`"Upward":"tem_up"`, `"Upward":"tem_name"`, `no yes or no "tem_name"`},
		{`"Downward":"tem_down"`, `"Downward":"tem_name"`, `no yes or no "tem_name"`},
		{`"Same":["job_tem_fk"`, `"Same":["job_job_above_fk"`, `cannot take over`},
		{`"Same":["job_tem_fk"`, `"Same":["job_blocked"`, `cannot take over`},
		{`"Same":["job_tem_fk"`, `"Same":["job_id"`, `cannot take over`},
		{`"Rounds":{"cycles"`, `"Rounds":{"laps"`, `invalid rounds laps`},
		{`"Work":"jobs"`, `"Work":"works"`, `invalid rounds cycles`},
		{`"Group":"cyc_tem_fk"`, `"Group":"cyc_name"`, `"cyc_name" for the rounds`},
		{`"Number":"cyc_number"`, `"Number":"cyc_name"`, `"cyc_name" for the rounds`},
		{`"From":"cyc_from"`, `"From":"cyc_name"`, `"cyc_name" for the rounds`},
		{`"Until":"cyc_until"`, `"Until":"cyc_name"`, `"cyc_name" for the rounds`},
		{`"Name":"cyc_name","From"`, `"Name":"cyc_number","From"`, `"cyc_number" for the rounds`},
		{`"Closed":"cyc_closed"`, `"Closed":"cyc_from"`, `"cyc_from" for the rounds`},
		{`"Weeks":"tem_weeks",`, ``, `"" for the rounds`},
		{`"Weeks":"tem_weeks","Day":"tem_day","Gap":"tem_gap"`, `"Day":"tem_day"`, `"" for the rounds`},
		{`"Gap":"tem_gap"`, `"Gap":"tem_day"`, `"tem_day" for the rounds`},
		{`"Day":"tem_day"`, `"Day":"tem_weeks"`, `"tem_weeks" for the rounds`},
		{`"enum":["Monday","Wednesday"]`, `"enum":["Monday","Payday"]`, `"tem_day" for the rounds`},
		{`"Link":"job_cyc_fk"`, `"Link":"job_tem_fk"`, `a link to them`},
		{`"Stay":["Triage"`, `"Stay":["Asleep"`, `unknown stage "Asleep"`},
		{`"Points":"job_points"`, `"Points":"job_name"`, `"job_name" for the rounds`},
		{`"Totals":{"Count":"cyc_count"`, `"Totals":{"Count":"cyc_number"`, `"cyc_number" for the rounds`},
		{`"Keys":{"s"`, `"Keys":{"S"`, `invalid key "S"`},
		{`"Keys":{"s"`, `"Keys":{"{"`, `invalid key "{"`},
		{`"Keys":{"s"`, `"Keys":{"st"`, `invalid key "st"`},
		{`"Keys":{"s"`, `"Keys":{"x"`, `invalid key "x"`},
		{`"a":"job_usr_fk"`, `"a":"job_sta_fk"`, `for job_sta_fk`},
		{`"a":"job_usr_fk"`, `"a":"job_name"`, `no choices for a key`},
		{`"a":"job_usr_fk"`, `"a":"job_tem_fk"`, `invalid key "a"`},
		{`"job_points":[1,2,3,5]`, `"job_points":[]`, `invalid usual numbers`},
		{`"job_points":[1,2,3,5]`, `"job_name":[1]`, `invalid usual numbers`},
		{`"Who":"mem_usr_fk"`, `"Who":"mem_here"`, `link to a user, once in each`},
		{`"Records":{"states"`, `"Records":{"teams":"tem_id","states"`, `invalid records teams`},
	} {
		a, e := bk.Open(bk.Options{Dir: studioFiles(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Teams without private ones or people who left keep everything in sight, and
// whoever left a team is outside again.
func TestPlainCircles(t *testing.T) {
	a, check, _ := studio(t, `"Private":"tem_private",`, ``, `"Active":"mem_here",`, ``, `"Creator":true`, `"Creator":false`)
	a.token = "bo"
	team := a.made("teams", "tem", `{"tem_name":"North","tem_private":true,"tem_triage":true}`)
	if n := len(a.all("members")); n != 0 {
		t.Fatal("somebody joined", n)
	}
	work := a.job(fmt.Sprintf(`{"job_name":"Work","job_tem_fk":%d}`, team))
	if x := a.one(fmt.Sprintf("jobs/%d", work)); x["job_stage"] != "Triage" {
		t.Fatal(x)
	}
	a.token = "admin"
	a.do("POST", "/api/members", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":4,"mem_here":false}`, team), 200)
	for _, who := range []string{"cy", "di"} {
		a.token = who
		has(t, a.get("/api/jobs"), "Work")
		check("/api/jobs", "/api/teams", "/app/jobs")
	}
}

// A gate with a person keeps an action for whoever the record names.
func TestGateOfAPerson(t *testing.T) {
	gate := func(person string) string {
		return `"Actions":{"judge":{"Label":"Judge","Resource":"jobs","Set":{"job_name":"Judged"}}},"Everyone":{"Actions":["judge"],"Gates":{"judge":{"Person":"` + person + `","Explanation":"Only whoever does it."}}},"Policies":{`
	}
	a, _, _ := studio(t, `"Policies":{`, gate("job_usr_fk"))
	a.token = "bo"
	team := a.made("teams", "tem", `{"tem_name":"North"}`)
	job := a.job(fmt.Sprintf(`{"job_name":"Hers","job_tem_fk":%d,"job_usr_fk":2}`, team))
	other := a.job(fmt.Sprintf(`{"job_name":"Not hers","job_tem_fk":%d,"job_usr_fk":1}`, team))
	judge := func(id, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/judge", fmt.Sprintf(`{"id":%d,"version":%v}`, id, a.one(fmt.Sprintf("jobs/%d", id))["job_version"]), status)
	}
	has(t, judge(other, 403), "Only whoever does it.")
	judge(job, 200)
}

// Everybody can work in their own team. Outside of it they ask.
func TestInsideOnly(t *testing.T) {
	a, _, _ := studio(t, `"Policies":{`, `"Actions":{"close_cycle":{"Label":"Close","Resource":"cycles","Require":{"cyc_closed":false},"Set":{"cyc_closed":true}},"take":{"Label":"Take in","Resource":"jobs","Require":{"job_stage":"Triage"},"Set":{"job_stage":"To do"}}},
		"Everyone":{"Shared":["cycles"],"Actions":["close_cycle","take"],"Gates":{"close_cycle":{"Inside":true,"Explanation":"Only members close it."},"take":{"Inside":true,"Explanation":"Only members take it in."}}},"Policies":{`,
		`"guest":{"Shared":["users","states"],"Inside":["teams","jobs"],`, `"guest":{"Shared":["users","states","teams","members","cycles"],"Inside":["jobs"],"Create":["jobs"],`,
		`{"name":"job_points"`, `{"name":"job_usr_asked_fk","label":"Asked by","type":"integer","description":"Who asked.","optional":true,"default":"$me"},{"name":"job_points"`,
		`"Owner":{"jobs":"job_usr_fk"}`, `"Owner":{"jobs":"job_usr_asked_fk"}`,
		`"Edit":["jobs","teams"]}`, `"Edit":["jobs","teams"],"Actions":["take"]}`)
	a.token = "bo"
	team := a.made("teams", "tem", `{"tem_name":"North","tem_triage":true,"tem_weeks":1,"tem_day":"Monday","tem_ahead":1}`)
	run := func(who, action, route, prefix string, id, status int) string {
		t.Helper()
		a.token = "admin"
		v := a.one(fmt.Sprintf("%s/%d", route, id))[prefix+"_version"]
		a.token = who
		return a.do("POST", "/api/actions/"+action, fmt.Sprintf(`{"id":%d,"version":%v}`, id, v), status)
	}
	stage := func(id int, want string) {
		t.Helper()
		a.token = "admin"
		if x := a.one(fmt.Sprintf("jobs/%d", id)); x["job_stage"] != want {
			t.Fatal(x["job_stage"], want)
		}
	}
	a.token = "di"
	job := a.job(fmt.Sprintf(`{"job_name":"Asked","job_tem_fk":%d,"job_stage":"To do","job_usr_fk":4}`, team))
	stage(job, "Triage")
	a.token = "admin"
	if x := a.one(fmt.Sprintf("jobs/%d", job)); x["job_usr_fk"] != nil {
		t.Fatal("sending work is not taking it", x)
	}
	a.set(fmt.Sprintf("jobs/%d", job), `{"job_usr_fk":4}`, 200)
	// The record is theirs, but the plan is not.
	a.token = "di"
	has(t, a.set(fmt.Sprintf("jobs/%d", job), `{"job_stage":"To do"}`, 403), "North decides about this first.")
	a.set(fmt.Sprintf("jobs/%d", job), fmt.Sprintf(`{"job_sta_fk":%d}`, a.state(team, "Doing")), 403)
	a.set(fmt.Sprintf("jobs/%d", job), `{"job_name":"Asked again"}`, 200)
	has(t, run("di", "take", "jobs", "job", job, 403), "Only members take it in.")
	stage(job, "Triage")
	a.token = "di"
	a.set(fmt.Sprintf("jobs/%d", job), `{"job_stage":"Dropped"}`, 200)
	stage(job, "Dropped")
	cycle := num(a.all("cycles")[0]["cyc_id"])
	has(t, run("di", "close_cycle", "cycles", "cyc", cycle, 403), "Only members close it.")

	a.token = "admin"
	a.made("members", "mem", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":4}`, team))
	a.token = "bo"
	a.set(fmt.Sprintf("jobs/%d", job), `{"job_stage":"Triage"}`, 200)
	run("di", "take", "jobs", "job", job, 200)
	stage(job, "To do")
	run("di", "close_cycle", "cycles", "cyc", cycle, 200)

	// A role that has the action itself keeps it without the gate of everybody.
	a.token = "bo"
	a.set(fmt.Sprintf("jobs/%d", job), `{"job_stage":"Triage"}`, 200)
	run("cy", "take", "jobs", "job", job, 200)
}

func TestWhoLeftIsOutside(t *testing.T) {
	a, _, _ := studio(t)
	a.token = "bo"
	team := a.made("teams", "tem", `{"tem_name":"North","tem_triage":true}`)
	stage := func(want string) {
		t.Helper()
		a.token = "bo"
		n := a.job(fmt.Sprintf(`{"job_name":"Work","job_tem_fk":%d}`, team))
		if x := a.one(fmt.Sprintf("jobs/%d", n)); x["job_stage"] != want {
			t.Fatal(x["job_stage"], want)
		}
	}
	stage("To do")
	a.token = "admin"
	a.set(fmt.Sprintf("members/%d", num(a.all("members")[0]["mem_id"])), `{"mem_here":false}`, 200)
	stage("Triage")
}

// Who may tie what, and what happens around ties that are there already.
func TestRelationLimits(t *testing.T) {
	a, _, _ := studio(t)
	a.token = "bo"
	one, two, three := a.job(`{"job_name":"One"}`), a.job(`{"job_name":"Two"}`), a.job(`{"job_name":"Three"}`)
	has(t, a.relate(422, one, "Hates", two, ""), "no relation")
	has(t, a.relate(422, one, "Blocks", one, ""), "itself")
	a.relate(404, one, "Blocks", 99, "")
	a.relate(404, 99, "Blocks", one, "")
	has(t, a.relate(422, one, "Blocks", "TEM-1", ""), "no job")
	a.do("PUT", "/api/relations/jobs", `{}`, 405)
	a.do("GET", "/api/relations/teams", "", 404)
	// Somebody who only reads work ties nothing, and a guest only their own.
	a.token = "ed"
	has(t, a.get("/api/jobs"), "One")
	a.relate(403, one, "Blocks", two, "")
	a.token = "admin"
	team := a.made("teams", "tem", `{"tem_name":"North"}`)
	a.do("POST", "/api/members", fmt.Sprintf(`{"mem_tem_fk":%d,"mem_usr_fk":4}`, team), 200)
	theirs, others := a.job(fmt.Sprintf(`{"job_name":"Theirs","job_tem_fk":%d,"job_usr_fk":4}`, team)), a.job(fmt.Sprintf(`{"job_name":"Others","job_tem_fk":%d,"job_usr_fk":2}`, team))
	a.token = "di"
	a.relate(200, theirs, "Related to", others, "")
	a.token = "bo"
	blocked := func(id int, want bool) {
		t.Helper()
		if x := a.one(fmt.Sprintf("jobs/%d", id)); x["job_blocked"] != want {
			t.Fatal(x["job_name"], "blocked:", x["job_blocked"])
		}
	}
	// Both sides tell it in their own words, and take it away in either.
	a.relate(200, one, "Blocks", three, "")
	has(t, a.get(fmt.Sprintf("/app/jobs?told=%d", one)), "(Added blocks ")
	has(t, a.get(fmt.Sprintf("/app/jobs?told=%d", three)), "(Added blocked by ")
	has(t, a.relate(422, one, "Blocks", three, `,"remove":"yes"`), "true or false")
	r := httptest.NewRequest("POST", "http://localhost/api/relations/jobs", strings.NewReader(fmt.Sprintf("id=%d&kind=Blocked+by&other=%d&remove=yes", three, one)))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer bo")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	has(t, a.get(fmt.Sprintf("/app/jobs?told=%d", three)), "(Removed blocked by ")
	// Two records can have more than one tie, and only the named one goes.
	a.relate(200, one, "Blocks", two, "")
	a.relate(200, two, "Related to", one, "")
	has(t, a.relate(422, one, "Related to", two, ""), "already")
	a.relate(200, three, "Blocks", two, "")
	blocked(two, true)
	a.relate(404, two, "Blocks", one, `,"remove":true`)
	a.relate(200, two, "Blocked by", one, `,"remove":true`)
	blocked(two, true)
	has(t, a.get(fmt.Sprintf("/api/relations/jobs?id=%d", two)), "Related to", "Three")
	// Changing something else about what blocks it changes nothing.
	a.set(fmt.Sprintf("jobs/%d", three), `{"job_name":"Third"}`, 200)
	blocked(two, true)
	a.set(fmt.Sprintf("jobs/%d", three), `{"job_done":true}`, 200)
	blocked(two, false)
	// What is done stays done when it turns out to be a duplicate, and taking a
	// tie away does not close anything.
	a.relate(200, three, "Duplicate of", one, "")
	if x := a.one(fmt.Sprintf("jobs/%d", three)); x["job_stage"] != "Done" {
		t.Fatal(x)
	}
	a.relate(200, one, "Duplicated by", three, `,"remove":true`)
	a.relate(200, two, "Duplicate of", one, "")
	a.set(fmt.Sprintf("jobs/%d", two), `{"job_done":false}`, 200)
	a.relate(200, two, "Duplicate of", one, `,"remove":true`)
	if x := a.one(fmt.Sprintf("jobs/%d", two)); x["job_done"] != false {
		t.Fatal(x)
	}
}

// Only the moment something is done closes what is around it.
func TestTreesCloseOnce(t *testing.T) {
	a, _, _ := studio(t)
	team := a.made("teams", "tem", `{"tem_name":"North","tem_up":true,"tem_down":true}`)
	house := a.job(fmt.Sprintf(`{"job_name":"House","job_tem_fk":%d}`, team))
	roof := a.job(fmt.Sprintf(`{"job_name":"Roof","job_job_above_fk":%d}`, house))
	wall := a.job(fmt.Sprintf(`{"job_name":"Wall","job_job_above_fk":%d}`, house))
	done := func(id int, want bool) {
		t.Helper()
		if x := a.one(fmt.Sprintf("jobs/%d", id)); x["job_done"] != want {
			t.Fatal(x["job_name"], "done:", x["job_done"])
		}
	}
	a.set(fmt.Sprintf("jobs/%d", roof), `{"job_done":true}`, 200)
	a.set(fmt.Sprintf("jobs/%d", wall), `{"job_name":"Brick wall"}`, 200)
	done(house, false)
	a.set(fmt.Sprintf("jobs/%d", wall), `{"job_stage":"Dropped"}`, 200)
	done(house, true)
	a.set(fmt.Sprintf("jobs/%d", wall), `{"job_done":false}`, 200)
	a.set(fmt.Sprintf("jobs/%d", house), `{"job_name":"Big house"}`, 200)
	done(wall, false)
	// Work without a team closes nothing.
	shed := a.job(`{"job_name":"Shed"}`)
	door := a.job(fmt.Sprintf(`{"job_name":"Door","job_job_above_fk":%d}`, shed))
	a.set(fmt.Sprintf("jobs/%d", shed), `{"job_done":true}`, 200)
	done(door, false)
}

// A round that is over keeps what it achieved.
func TestRoundsCloseOnce(t *testing.T) {
	a, _, clock := studio(t)
	team := a.made("teams", "tem", `{"tem_name":"North","tem_weeks":1,"tem_ahead":1}`)
	*clock = clock.AddDate(0, 0, 7)
	work := a.job(fmt.Sprintf(`{"job_name":"Work","job_tem_fk":%d,"job_cyc_fk":1}`, team))
	a.set("cycles/1", `{"cyc_closed":true}`, 200)
	a.set("cycles/1", `{"cyc_name":"The first"}`, 200)
	if x := a.one("cycles/1"); x["cyc_count"] != 1.0 || x["cyc_moved"] != 1.0 || x["cyc_name"] != "The first" {
		t.Fatal(x)
	}
	// Another name for the team makes no other rounds.
	n := len(a.all("cycles"))
	a.set(fmt.Sprintf("teams/%d", team), `{"tem_name":"Nord"}`, 200)
	if len(a.all("cycles")) != n {
		t.Fatal("a name made another round")
	}
	if x := a.one(fmt.Sprintf("jobs/%d", work)); x["job_cyc_fk"] != 2.0 {
		t.Fatal(x)
	}
}
