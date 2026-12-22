package binnenkern_test

import (
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// places is a small app that keeps goods in sheds. A stock record belongs to
// one good in one shed, and requests put goods aside.
func places(t *testing.T, change func(model, app string) (string, string)) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name, "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	n := `,"minimum":0`
	state := `,"enum":["Draft","Open","Dropped"],"default":"Draft"`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("sheds", "shed_shd", "shd", field("shd_name", "string", ""), field("shd_road", "boolean", `,"default":false`)),
		table("goods", "good_gds", "gds", field("gds_name", "string", ""), field("gds_kept", "boolean", `,"default":true`), field("gds_wanted", "number", n+`,"formula":"sum(ask_left, active)"`), field("gds_most", "number", n+`,"formula":"highest(ask_left, active)"`)),
		table("spots", "spot_spt", "spt", field("spt_gds_fk", "integer", ""), field("spt_shd_fk", "integer", ""), field("spt_onhand", "number", n+`,"formula":"sum(mvt_in) - sum(mvt_out)"`), field("spt_aside", "number", n+`,"formula":"sum(ask_aside)"`), field("spt_free", "number", n+`,"formula":"spt_onhand - spt_aside"`)),
		table("moves", "move_mvt", "mvt", field("mvt_gds_fk", "integer", ""), field("mvt_shd_from_fk", "integer", `,"optional":true,"differs":"mvt_shd_fk"`), field("mvt_shd_fk", "integer", `,"default":1`), field("mvt_day", "date", ""), field("mvt_in", "number", n+`,"default":0`), field("mvt_out", "number", n+`,"default":0`),
			field("mvt_spt_fk", "integer", `,"derived":true,"infer":{"match":{"spt_gds_fk":"mvt_gds_fk","spt_shd_fk":"mvt_shd_fk"},"always":true}`)),
		table("requests", "request_req", "req", field("req_name", "string", ""), field("req_status", "string", state), field("req_shd_fk", "integer", `,"default":1,"fits":"built"`)),
		table("asks", "ask_ask", "ask", field("ask_req_fk", "integer", ""), field("ask_gds_fk", "integer", ""), field("ask_state", "string", state+`,"derived":true,"from":"ask_req_fk.req_status"`), field("ask_shd_fk", "integer", `,"default":1,"derived":true,"from":"ask_req_fk.req_shd_fk"`), field("ask_kept", "boolean", `,"default":false,"derived":true,"from":"ask_gds_fk.gds_kept"`),
			field("ask_spt_fk", "integer", `,"optional":true,"derived":true,"infer":{"match":{"spt_gds_fk":"ask_gds_fk","spt_shd_fk":"ask_shd_fk"},"always":true,"if":"ask_kept"}`), field("ask_left", "number", n), field("ask_aside", "number", n+`,"formula":"sum(pln_count)"`), field("ask_open", "number", n+`,"formula":"ask_left - ask_aside"`)),
		table("plans", "plan_pla", "pla", field("pla_req_fk", "integer", "")),
		table("plan_lines", "plan_line_pln", "pln", field("pln_pla_fk", "integer", ""), field("pln_ask_fk", "integer", `,"optional":true,"cleared":true`), field("pln_count", "number", "")),
	}, ",") + "]"
	app := `{"name":"Places","home":"/requests","IdentityResource":"users","DefaultUser":1,
	"Lines":{"asks":{"Parent":"requests","Link":"ask_req_fk"},"plan_lines":{"Parent":"plans","Link":"pln_pla_fk"}},
	"Presentation":{"spots":{"Named":"{spt_gds_fk} in {spt_shd_fk}"}},
	"Views":{"sheds":{"built":[{"Field":"shd_road","Op":"eq","Values":["false"]}]},"asks":{"active":[{"Field":"ask_state","Op":"eq","Values":["Open"]}]}},
	"Actions":{
		"open_request":{"Description":"Open it.","Resource":"requests","Require":{"req_status":"Draft"},"Set":{"req_status":"Open"}},
		"reopen_request":{"Description":"Back to a draft.","Resource":"requests","Require":{"req_status":"Open"},"Set":{"req_status":"Draft"}},
		"relocate":{"Description":"Use another shed.","Resource":"requests","Require":{"req_status":"Open"},"Inputs":["req_shd_fk"]},
		"put_aside":{"Description":"Keep goods.","Resource":"requests","Require":{"req_status":"Open"},"Creates":{"Create":"plans","Values":{"pla_req_fk":"$req_id"},"Lines":[{"Into":"plan_lines","Each":"asks","Inputs":["pln_count"],"Nonzero":"pln_count","Upto":["$ask_spt_fk.spt_free"],"Values":{"pln_ask_fk":"$ask_id","pln_count":"$ask_open"}}]}},
		"give_back":{"Description":"Stop keeping goods.","Resource":"requests","Creates":{"Create":"plans","Values":{"pla_req_fk":"$req_id"},"Lines":[{"Into":"plan_lines","Each":"asks","Nonzero":"pln_count","Values":{"pln_ask_fk":"$ask_id","pln_count":"-$ask_aside"}}]}}},
	"Lifecycles":{"req_status":{"Resource":"requests","Allowed":{"":["Draft"],"Draft":["Open"],"Open":["Draft"]},"Via":{"Open":"open_request","Draft":"reopen_request"},"ActionOnly":true,"Editable":["Draft"]}},
	"Policies":{"clerk":{"Shared":["users","sheds","goods","spots","moves","requests"],"Actions":["put_aside"],"Reports":["stand"]}},
	"Reports":{"stand":{"Description":"Goods on a day.","Metrics":{},"Collections":{"units":{"Resource":"moves","Date":"mvt_day","Until":true,"Sum":"mvt_in","Less":"mvt_out","Groups":["mvt_spt_fk"],"NetBy":["mvt_spt_fk"]}}}}}`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"}],"sheds":[{"id":1,"version":1,"name":"North","road":false},{"id":2,"version":1,"name":"Truck","road":true},{"id":3,"version":1,"name":"South","road":false}],
	"goods":[{"id":1,"version":1,"name":"Bolt"},{"id":2,"version":1,"name":"Advice","kept":false}],
	"moves":[{"id":1,"version":1,"gds_fk":1,"day":"2026-01-05","in":10},{"id":2,"version":1,"gds_fk":1,"shd_fk":3,"day":"2026-02-05","in":4},{"id":3,"version":1,"gds_fk":1,"day":"2026-03-05","out":3}]}`
	if change != nil {
		model, app = change(model, app)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// Set BK_PLACES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPlaces(t *testing.T) {
	o := bk.Options{Dir: places(t, nil), DatabaseURL: os.Getenv("BK_PLACES_TEST_DATABASE")}
	o.InitDatabase = o.DatabaseURL != ""
	o.Identities = []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}, {Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}}
	a := open(t, o)
	a.token = "clerk"
	has(t, a.get("/work?resource=spots"), "Bolt in North")
	a.token = "admin"
	// The seed names no stock records. They are added once per good and shed.
	has(t, a.get("/api/spots/1"), `"spt_onhand":7`, `"spt_free":7`)
	has(t, a.get("/api/spots/2"), `"spt_onhand":4`, `"spt_shd_fk":3`)
	a.do("GET", "/api/spots/3", "", 404)

	// The report adds up quantities on a day.
	has(t, a.get("/api/reports/stand?period=2026-02-28..2026-02-28"), `"Net":10`, `"Net":4`)
	has(t, a.get("/api/reports/stand"), `"Net":7`)

	// A new move finds the record of its shed, or makes one.
	has(t, a.do("POST", "/api/moves", `{"mvt_gds_fk":1,"mvt_shd_fk":2,"mvt_day":"2026-03-06","mvt_in":1}`, 200), `"mvt_spt_fk":3`)
	a.do("POST", "/api/moves", `{"mvt_gds_fk":1,"mvt_shd_fk":2,"mvt_day":"2026-03-06","mvt_out":2}`, 422)
	has(t, a.do("POST", "/api/moves", `{"mvt_gds_fk":1,"mvt_shd_fk":3,"mvt_shd_from_fk":3,"mvt_day":"2026-03-06"}`, 422), "have to be different")

	// A link only takes records that fit.
	has(t, a.do("POST", "/api/requests", `{"req_name":"Road","req_shd_fk":2}`, 422), "Truck cannot be used as")
	r := httptest.NewRequest("POST", "http://localhost/query/references", strings.NewReader("resource=requests&field=req_shd_fk&q="))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer admin")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	list := w.Body.String()
	if has(t, list, "South"); strings.Contains(list, "Truck") {
		t.Fatal("offered a shed that does not fit")
	}

	// A view limits what a total counts, and a change of state moves it.
	has(t, a.do("POST", "/api/requests", `{"req_name":"First","asks":[{"ask_gds_fk":1,"ask_left":5},{"ask_gds_fk":1,"ask_left":4},{"ask_gds_fk":2,"ask_left":9}]}`, 200), `"ask_spt_fk":1`, `"ask_spt_fk":null`)
	has(t, a.get("/api/goods/1"), `"gds_wanted":0`, `"gds_most":0`)
	a.do("POST", "/api/actions/open_request", `{"id":1,"version":1}`, 200)
	has(t, a.get("/api/goods/1"), `"gds_wanted":9`, `"gds_most":5`)

	// Two lines share seven free units, and the advice has no limit.
	a.do("POST", "/api/actions/put_aside", `{"id":1,"version":2}`, 200)
	has(t, a.get("/api/plans/1"), `"pln_count":5`, `"pln_count":2`, `"pln_count":9`)
	has(t, a.get("/api/spots/1"), `"spt_aside":7`, `"spt_free":0`)
	a.do("POST", "/api/moves", `{"mvt_gds_fk":1,"mvt_day":"2026-03-07","mvt_out":1}`, 422)
	has(t, a.do("POST", "/api/actions/put_aside", `{"id":1,"version":3}`, 422), "nothing for")
	has(t, a.do("POST", "/api/actions/relocate", `{"id":1,"version":3,"req_shd_fk":3}`, 422), "cannot go below zero")
	a.do("POST", "/api/actions/give_back", `{"id":1,"version":3}`, 200)
	has(t, a.get("/api/plans/2"), `"pln_count":-5`)
	has(t, a.get("/api/spots/1"), `"spt_aside":0`)

	// The lines follow an action on their document, and so do their links.
	a.do("POST", "/api/actions/relocate", `{"id":1,"version":4,"req_shd_fk":3}`, 200)
	has(t, a.get("/api/requests/1"), `"ask_shd_fk":3`, `"ask_spt_fk":2`)
	a.do("POST", "/api/actions/reopen_request", `{"id":1,"version":5}`, 200)
	has(t, a.get("/api/goods/1"), `"gds_wanted":0`)

	// Removing a line empties the links to it, and keeps the plans.
	a.do("PATCH", "/api/requests/1", `{"req_version":6,"asks":[]}`, 200)
	has(t, a.get("/api/plans/1"), `"pln_ask_fk":null`, `"pln_count":5`)
	o.InitDatabase = false
	if o.DatabaseURL != "" {
		a = open(t, o)
		a.token = "admin"
		has(t, a.get("/api/spots/1"), `"spt_onhand":7`)
	}
}

func TestPlaceDefinitions(t *testing.T) {
	for name, pair := range map[string][2]string{
		"unknown view in a total":      {`sum(ask_left, active)`, `sum(ask_left, idle)`},
		"no view in a total":           {`sum(ask_left, active)`, `sum(ask_left, )`},
		"two views in a total":         {`sum(ask_left, active)`, `sum(ask_left, active, active)`},
		"unknown view for a link":      {`"fits":"built"`, `"fits":"open"`},
		"differs from another kind":    {`"differs":"mvt_shd_fk"`, `"differs":"mvt_gds_fk"`},
		"cleared but required":         {`"optional":true,"cleared":true`, `"cleared":true`},
		"kept link people can set":     {`"derived":true,"infer":{"match":{"spt_gds_fk":"mvt_gds_fk"`, `"infer":{"match":{"spt_gds_fk":"mvt_gds_fk"`},
		"condition without kept":       {`"always":true,"if"`, `"if"`},
		"condition that is a number":   {`"if":"ask_kept"`, `"if":"ask_left"`},
		"limit without a dollar sign":  {`"Upto":["$ask_spt_fk`, `"Upto":["ask_spt_fk`},
		"limit without an input":       {`"Inputs":["pln_count"],"Nonzero":"pln_count","Upto"`, `"Nonzero":"pln_count","Upto"`},
		"title from an unknown field":  {`{spt_gds_fk} in`, `{spt_good} in`},
		"negative into a positive one": {`"name":"pln_count","label":"pln count","type":"number","description":"A field."`, `"name":"pln_count","label":"pln count","type":"number","description":"A field.","minimum":0`},
	} {
		found := false
		dir := places(t, func(model, app string) (string, string) {
			found = strings.Contains(model+app, pair[0])
			return strings.Replace(model, pair[0], pair[1], 1), strings.Replace(app, pair[0], pair[1], 1)
		})
		if a, e := bk.Open(bk.Options{Dir: dir}); !found || e == nil {
			if a != nil {
				a.Close()
			}
			t.Errorf("%s was accepted (found %v)", name, found)
		}
	}
	// A total cannot follow the calendar.
	dir := places(t, func(model, app string) (string, string) {
		return strings.Replace(model, "sum(mvt_in)", "sum(mvt_in, recent)", 1), strings.Replace(app, `"Views":{`, `"Views":{"moves":{"recent":[{"Field":"mvt_day","Op":"lte","Values":["today"]}]},`, 1)
	})
	if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
		a.Close()
		t.Error("a total over a relative day was accepted")
	}
}
