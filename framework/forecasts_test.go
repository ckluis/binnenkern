package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// Deals of four people in two teams, with goals for some of them.
func aiming(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name[4:], kind, more)
	}
	table := func(route, name, prefix string, fields ...string) string {
		id := `{"name":"` + prefix + `_id","label":"` + strings.ToUpper(name[:1]) + name[1:len(name)-4] + ` ID","type":"integer","description":"Id."}`
		version := `{"name":"` + prefix + `_version","label":"Version","type":"integer","description":"Version."}`
		return `{"route":"` + route + `","table":"` + name + `","alias":"` + route + `","fields":[` + strings.Join(append([]string{id, version}, fields...), ",") + `]}`
	}
	optional := `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("teams", "team_tem", "tem", field("tem_name", "string", ""), field("tem_private", "boolean", "")),
		table("members", "member_mbr", "mbr", field("mbr_tem_fk", "integer", ""), field("mbr_usr_fk", "integer", `,"within":["mbr_tem_fk"]`), field("mbr_active", "boolean", "")),
		table("areas", "area_are", "are", field("are_name", "string", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_are_fk", "integer", optional)),
		table("deals", "deal_dea", "dea", field("dea_name", "string", ""), field("dea_cus_fk", "integer", ""), field("dea_usr_fk", "integer", ""), field("dea_amount", "number", `,"unit":"USD"`), field("dea_due", "date", ""), field("dea_won", "string", optional), field("dea_said", "string", optional+`,"enum":["commit","upside","out"]`), field("dea_cost", "number", `,"unit":"USD","optional":true,"private":true`),
			field("dea_stage", "string", `,"enum":["talk","offer","won","lost"],"probabilities":[20,50,100,0]`)),
		table("goals", "goal_gol", "gol", field("gol_period", "string", `,"within":["gol_usr_fk","gol_tem_fk","gol_are_fk"]`), field("gol_usr_fk", "integer", optional), field("gol_tem_fk", "integer", optional), field("gol_are_fk", "integer", optional), field("gol_amount", "number", `,"unit":"USD"`), field("gol_call", "number", `,"unit":"USD"`+optional)),
	}, ",") + "]"
	app := `{"name":"Aiming","home":"/deals","IdentityResource":"users","DefaultUser":1,
	"Views":{"deals":{"open":[{"Field":"dea_stage","Op":"eq","Values":["talk","offer"]}],"won":[{"Field":"dea_stage","Op":"eq","Values":["won"]}]}},
	"Circles":{"teams":{"Private":"tem_private","Members":"members","Of":"mbr_tem_fk","Who":"mbr_usr_fk","Active":"mbr_active"}},
	"Forecasts":{"sales":{"Label":"Forecast","Resource":"deals","Value":"dea_amount","Open":"open","Won":"won","Due":"dea_due","On":"dea_won","Weight":"dea_stage","Judgment":"dea_said","Sure":["commit"],"Likely":["upside"],"Apart":["out"],
		"Subjects":[{"Name":"person","Label":"Person","Path":"dea_usr_fk","Goal":"gol_usr_fk"},{"Name":"team","Label":"Team","None":"No team","Path":"dea_usr_fk","Circle":"teams","Goal":"gol_tem_fk"},{"Name":"area","Label":"Area","Path":"dea_cus_fk.cus_are_fk","Goal":"gol_are_fk"}],
		"Goals":{"Resource":"goals","Period":"gol_period","Amount":"gol_amount","Call":"gol_call"}}},
	"Policies":{"boss":{"Pages":["deals","forecast"],"Shared":["users","deals"],"Figures":{"sales":""}},
	"seller":{"Pages":["deals","forecast"],"Shared":["users"],"Owner":{"deals":"dea_usr_fk"},"Edit":["deals"],"Figures":{"sales":"person"}},
	"other":{"Pages":["deals"],"Shared":["deals"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	deal := func(id, customer, person, amount int, due, stage, more string) string {
		return fmt.Sprintf(`{"id":%d,"version":1,"name":"Deal %d","cus_fk":%d,"usr_fk":%d,"amount":%d,"due":%q,"stage":%q%s}`, id, id, customer, person, amount, due, stage, more)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"},{"id":3,"version":1,"name":"Cleo"},{"id":4,"version":1,"name":"Dov"}],
	"teams":[{"id":1,"version":1,"name":"East","private":false},{"id":2,"version":1,"name":"Board","private":true},{"id":3,"version":1,"name":"West","private":false}],
	"members":[{"id":1,"version":1,"tem_fk":1,"usr_fk":1,"active":true},{"id":2,"version":1,"tem_fk":1,"usr_fk":2,"active":true},{"id":3,"version":1,"tem_fk":2,"usr_fk":1,"active":true},{"id":4,"version":1,"tem_fk":3,"usr_fk":2,"active":false},{"id":5,"version":1,"tem_fk":3,"usr_fk":3,"active":true}],
	"areas":[{"id":1,"version":1,"name":"Coast"}],
	"customers":[{"id":1,"version":1,"name":"Harbor","are_fk":1},{"id":2,"version":1,"name":"Mill"}],
	"deals":[` + strings.Join([]string{
		deal(1, 1, 1, 100, "2026-10-20", "won", `,"won":"2026-10-21T10:00:00Z"`), deal(2, 1, 1, 200, "2026-12-01", "offer", `,"said":"commit"`),
		deal(3, 2, 2, 400, "2026-11-10", "talk", `,"said":"upside"`), deal(4, 2, 3, 800, "2026-12-31", "talk", ""),
		deal(5, 2, 3, 50, "2026-12-01", "talk", `,"said":"out"`), deal(6, 1, 1, 30, "2026-09-01", "talk", ""),
		deal(7, 1, 2, 70, "2027-01-05", "offer", `,"said":"commit"`), deal(8, 1, 2, 90, "2026-08-01", "won", `,"won":"2026-08-02T10:00:00Z"`)}, ",") + `],
	"goals":[{"id":1,"version":1,"period":"2026-Q4","usr_fk":1,"amount":500,"call":350},{"id":2,"version":1,"period":"2026-10","usr_fk":2,"amount":100},{"id":3,"version":1,"period":"2026-11","usr_fk":2,"amount":150},
		{"id":4,"version":1,"period":"2026-Q4","tem_fk":1,"amount":900},{"id":5,"version":1,"period":"2026-Q4","usr_fk":4,"amount":60},{"id":6,"version":1,"period":"2026-Q1","amount":40},{"id":7,"version":1,"period":"2026-Q3","amount":60}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"pages/deals/index.html": `<p>All</p>`, "pages/deals/[id].html": `<main source="deals" record=":id" live>{{.dea_name}}</main>`,
		"pages/forecast/index.html": `{{with forecast "sales"}}{{.Total.Won}} of {{.Total.Goal}}{{end}}`} {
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

func TestForecastRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Forecasts":{"sales":{"Label":"Forecast"`, `"Forecasts":{"sales":{"Label":""`, "needs a name of its own"},
		{`"Won":"won"`, `"Won":"done"`, "one with what is won"},
		{`"Value":"dea_amount"`, `"Value":"dea_cost"`, "not dea_cost"},
		{`"Due":"dea_due"`, `"Due":"dea_won"`, "expect a deal on"},
		{`"On":"dea_won"`, `"On":"dea_amount"`, "moment a deal was won"},
		{`"Weight":"dea_stage"`, `"Weight":"dea_said"`, "probabilities in dea_said"},
		{`"Judgment":"dea_said"`, `"Judgment":"dea_name"`, "judge a deal by"},
		{`"Likely":["upside"]`, `"Likely":["commit"]`, "cannot judge a deal as commit"},
		{`"Name":"team"`, `"Name":"person"`, "label for every subject"},
		{`"dea_cus_fk.cus_are_fk"`, `"dea_cus_fk.cus_none"`, "cannot tell deals apart"},
		{`"Path":"dea_usr_fk","Circle"`, `"Path":"dea_cus_fk","Circle"`, "needs a person"},
		{`"Goal":"gol_tem_fk"`, `"Goal":"gol_usr_fk"`, "same subject in gol_usr_fk"},
		{`"Amount":"gol_amount"`, `"Amount":"gol_period"`, "goals with an amount"},
		{`"Figures":{"sales":"person"}`, `"Figures":{"sales":"team"}`, "own sales by team"},
		{`"Figures":{"sales":"person"}`, `"Figures":{"sales":"area"}`, "own sales by area"},
	} {
		if a, e := bk.Open(bk.Options{Dir: aiming(t, x[0], x[1]), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestForecasts(t *testing.T) {
	o := bk.Options{Dir: aiming(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }}
	for _, x := range []string{"admin", "boss", "seller", "other"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a, check := bothWays(t, o)
	type figures struct {
		Key, Title                                               string
		Goal, Left, Reached, Cover, Call                         *float64
		Won, Sure, Likely, Rest, Apart, Weighted, Expected, Best float64
		Open, LateAmount                                         float64
		Count, Late                                              int
		Summed                                                   bool
	}
	type answer struct {
		Total  figures
		Rows   []figures
		Before struct{ Count int }
		Gone   float64
		Deals  []struct {
			ID   int
			Part string
			Late bool
		}
		Moved []struct {
			Kind string
			ID   int
			By   float64
		}
		Effect map[string]float64
	}
	ask := func(query string) (out answer) {
		t.Helper()
		if e := json.Unmarshal([]byte(a.get("/api/forecasts/sales"+query)), &out); e != nil {
			t.Fatal(e)
		}
		return
	}
	number := func(n *float64) string {
		if n == nil {
			return "-"
		}
		return fmt.Sprint(*n)
	}
	rows := func(x answer) string {
		var out []string
		for _, r := range x.Rows {
			out = append(out, fmt.Sprintf("%s %s: %v+%v+%v+%v", r.Title, number(r.Goal), r.Won, r.Sure, r.Likely, r.Rest))
		}
		return strings.Join(out, ", ")
	}
	is := func(got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	a.token = "boss"
	x := ask("")
	// The whole has no goal here, so those of the people count.
	is(fmt.Sprintf("%s %v %v %v %v %v %v", number(x.Total.Goal), x.Total.Summed, x.Total.Won, x.Total.Expected, x.Total.Best, x.Total.Open, x.Total.Apart), "810 true 100 300 700 1400 50")
	is(fmt.Sprintf("%v %v %v %s %s", x.Total.Weighted, x.Total.Late, x.Total.LateAmount, number(x.Total.Left), number(x.Total.Reached)), "440 1 400 710 12.345679")
	is(rows(x), "Ada 500: 100+200+0+0, Cleo -: 0+0+0+800, Ben 250: 0+0+400+0, Dov 60: 0+0+0+0")
	is(number(x.Rows[0].Call), "350")
	is(fmt.Sprint(x.Deals), "[{2 Sure false} {3 Likely true} {4 Rest false} {1 Won false} {5 Apart false}]")
	if x.Before.Count != 1 || x.Gone < 49 || x.Gone > 51 {
		t.Error(x.Before, x.Gone)
	}
	// Teams with a goal show, and nobody hears about a private one.
	is(rows(ask("?by=team")), "East 900: 100+200+400+0")
	is(rows(ask("?by=team&period=2026-12")), "East -: 0+200+0+0, West -: 0+0+0+800")
	is(rows(ask("?by=area")), "Coast -: 100+200+0+0, Without area -: 0+0+400+800")
	x = ask("?team=1")
	is(number(x.Total.Goal)+" "+rows(x), "900 Ada -: 100+200+0+0, Ben -: 0+0+400+0")
	is(number(ask("?period=2026").Total.Goal), "100")
	is(number(ask("?period=2026-11&person=2").Total.Goal), "150")
	is(number(ask("?period=2026-12&person=2").Total.Goal), "-")
	a.do("GET", "/api/forecasts/sales?period=soon", "", 422)
	a.do("GET", "/api/forecasts/sales?since=0", "", 422)
	a.do("GET", "/api/forecasts/sales?by=mood", "", 422)
	has(t, a.get("/forecast"), "100 of 810")

	// Somebody who sells sees only what is theirs.
	a.token = "seller"
	x = ask("")
	is(number(x.Total.Goal)+" "+rows(x), "500 Ada 500: 100+200+0+0")
	a.do("GET", "/api/forecasts/sales?person=2", "", 403)
	is(number(ask("?by=team").Rows[0].Goal), "-")
	a.token = "other"
	a.do("GET", "/api/forecasts/sales", "", 403)

	// What changed since last week comes from the history.
	a.token = "admin"
	edit := func(id int, body string) {
		t.Helper()
		version := 0.0
		var y map[string]any
		if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/deals/%d", id))), &y); e != nil {
			t.Fatal(e)
		}
		version = y["dea_version"].(float64)
		a.do("PATCH", fmt.Sprintf("/api/deals/%d", id), fmt.Sprintf(`{"dea_version":%v,%s}`, version, body), 200)
	}
	edit(2, `"dea_amount":250`)
	edit(2, `"dea_amount":260`)
	edit(3, `"dea_stage":"won","dea_won":"2026-11-14T09:00:00Z"`)
	edit(4, `"dea_due":"2027-02-01"`)
	edit(7, `"dea_due":"2026-12-20"`)
	a.do("POST", "/api/deals", `{"dea_name":"Fresh","dea_cus_fk":1,"dea_usr_fk":2,"dea_amount":15,"dea_due":"2026-12-12","dea_stage":"talk"}`, 200)
	edit(9, `"dea_stage":"lost"`)
	a.do("POST", "/api/deals", `{"dea_name":"Fresher","dea_cus_fk":1,"dea_usr_fk":2,"dea_amount":25,"dea_due":"2026-12-12","dea_stage":"talk"}`, 200)
	a.token = "boss"
	x = ask("")
	is(fmt.Sprint(x.Moved), "[{New 10 25} {In 7 70} {Out 4 -800} {Won 3 0} {Up 2 60}]")
	is(fmt.Sprint(x.Effect), "map[In:70 New:25 Out:-800 Total:-645 Up:60 Won:0]")
	is(fmt.Sprint(ask("?period=2027-Q1").Moved), "[{Out 7 -70} {In 4 800}]")
	has(t, a.rpc("tools/list", `{}`), `"forecast"`)
	a.token = "seller"
	is(fmt.Sprint(ask("").Moved), "[{Up 2 60}]")
	check("/api/forecasts/sales", "/api/forecasts/sales?by=team")
}

// A forecast can ask for the quarter of today, a page can offer periods that
// still come, and a refused repeat names everything that two records share.
func TestComingPeriods(t *testing.T) {
	o := bk.Options{Dir: aiming(t), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC) }}
	page := `<main id="content">{{range periods "quarter" -2}}{{.}} {{end}}| {{range periods "month" -2}}{{.}} {{end}}| {{range periods "year" -1}}{{.}} {{end}}</main>`
	if e := os.WriteFile(filepath.Join(o.Dir, "pages/coming.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, o)
	has(t, a.get("/coming"), "2027-Q2 2027-Q1 | 2027-01 2026-12 | 2027 ")
	has(t, a.get("/api/forecasts/sales?period=current"), `"Period":"2026-Q4"`)
	has(t, a.do("POST", "/api/goals", `{"gol_period":"2026-Q4","gol_usr_fk":1,"gol_amount":1}`, 422), "is already used by another goal of this ")
	refused := a.do("POST", "/api/goals", `{"gol_period":"2026-Q1","gol_amount":1}`, 422)
	has(t, refused, "is already used by another goal")
	if strings.Contains(refused, "of this") {
		t.Error("names an empty field: ", refused)
	}
}
