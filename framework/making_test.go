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

// bakery is an application with recipes on several levels, ovens with opening
// hours, sales to plan for, and batches that copy the lines of their recipe.
func bakery(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const zero, optional = `,"default":0,"minimum":0`, `,"optional":true`
	money := `,"unit":"USD","default":0`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("times", "time_tms", "tms", field("tms_name", "string", "")),
		table("openings", "opening_opn", "opn", field("opn_tms_fk", "integer", ""), field("opn_position", "integer", ""), field("opn_day", "string", `,"enum":["Monday","Tuesday","Wednesday","Thursday","Friday"]`), field("opn_from", "string", ""), field("opn_to", "string", "")),
		table("closings", "closing_cls", "cls", field("cls_tms_fk", "integer", ""), field("cls_position", "integer", ""), field("cls_date", "date", "")),
		table("goods", "good_goo", "goo", field("goo_name", "string", ""), field("goo_stock", "number", zero), field("goo_least", "number", zero), field("goo_lot", "number", zero), field("goo_days", "integer", zero), field("goo_made", "boolean", `,"default":false`), field("goo_price", "number", money), field("goo_rcp_usual_fk", "integer", optional)),
		table("recipes", "recipe_rcp", "rcp", field("rcp_name", "string", ""), field("rcp_goo_made_fk", "integer", ""), field("rcp_makes", "number", `,"default":1,"minimum":0.001`), field("rcp_share", "number", zero), field("rcp_extra", "number", money), field("rcp_status", "string", `,"enum":["Draft","Used"],"default":"Draft"`)),
		table("parts", "part_prt", "prt", field("prt_rcp_fk", "integer", ""), field("prt_position", "integer", ""), field("prt_goo_fk", "integer", ""), field("prt_quantity", "number", `,"minimum":0.001`), field("prt_waste", "number", zero), field("prt_whole", "boolean", `,"default":false`)),
		table("steps", "step_stp", "stp", field("stp_rcp_fk", "integer", ""), field("stp_position", "integer", ""), field("stp_name", "string", ""), field("stp_ovn_fk", "integer", ""), field("stp_setup", "number", zero), field("stp_minutes", "number", zero)),
		table("ovens", "oven_ovn", "ovn", field("ovn_name", "string", ""), field("ovn_rate", "number", money), field("ovn_overhead", "number", money), field("ovn_places", "integer", `,"default":1,"minimum":1`), field("ovn_tms_fk", "integer", optional)),
		table("batches", "batch_bat", "bat", field("bat_name", "string", ""), field("bat_goo_made_fk", "integer", ""), field("bat_rcp_fk", "integer", `,"default":1,"from":"bat_goo_made_fk.goo_rcp_usual_fk"`), field("bat_quantity", "number", `,"minimum":0`), field("bat_start", "date", `,"default":"$today"`), field("bat_due", "date", `,"default":"$in7days"`), field("bat_status", "string", `,"enum":["Open","Done"],"default":"Open"`)),
		table("ingredients", "ingredient_ing", "ing", field("ing_bat_fk", "integer", ""), field("ing_position", "integer", ""), field("ing_goo_fk", "integer", ""), field("ing_per", "number", zero), field("ing_units", "number", `,"optional":true,"derived":true,"follows":"ing_bat_fk.bat_quantity"`), field("ing_used", "number", zero), field("ing_needed", "number", `,"formula":"up(ing_per * ing_units)"`), field("ing_spare", "number", `,"formula":"max(ing_used - ing_needed, 0)"`)),
		table("jobs", "job_job", "job", field("job_bat_fk", "integer", ""), field("job_position", "integer", ""), field("job_name", "string", ""), field("job_ovn_fk", "integer", ""), field("job_day", "date", optional), field("job_minutes", "number", zero), field("job_units", "number", `,"optional":true,"derived":true,"follows":"job_bat_fk.bat_quantity"`), field("job_left", "number", `,"formula":"job_minutes * job_units / 60"`)),
		table("shifts", "shift_shf", "shf", field("shf_bat_fk", "integer", ""), field("shf_started", "string", `,"default":"$now"`), field("shf_stopped", "string", optional), field("shf_hours", "number", `,"optional":true,"minimum":0,"maximum":24,"refusal":"Longer than a day. Enter the hours.","lasts":{"from":"shf_started","until":"shf_stopped"}`)),
		table("sales", "sale_sal", "sal", field("sal_name", "string", ""), field("sal_goo_fk", "integer", ""), field("sal_quantity", "number", zero), field("sal_due", "date", optional)),
		table("returns", "return_ret", "ret", field("ret_name", "string", ""), field("ret_bat_fk", "integer", "")),
		table("return_lines", "return_line_rtl", "rtl", field("rtl_ret_fk", "integer", ""), field("rtl_position", "integer", ""), field("rtl_ing_fk", "integer", ""), field("rtl_quantity", "number", zero)),
	}, ",") + "]"
	app := `{"name":"Bakery","home":"/goods","IdentityResource":"users","DefaultUser":1,"TimeZone":"Europe/Berlin",
	"Views":{"batches":{"open":[{"Field":"bat_status","Op":"eq","Values":["Open"]}]},"shifts":{"running":[{"Field":"shf_stopped","Op":"missing"}]}},
	"Lines":{"openings":{"Parent":"times","Link":"opn_tms_fk","Position":"opn_position"},"closings":{"Parent":"times","Link":"cls_tms_fk","Position":"cls_position"},
		"parts":{"Parent":"recipes","Link":"prt_rcp_fk","Position":"prt_position","Minimum":1},"steps":{"Parent":"recipes","Link":"stp_rcp_fk","Position":"stp_position"},
		"ingredients":{"Parent":"batches","Link":"ing_bat_fk","Position":"ing_position","Fill":{"From":"bat_rcp_fk","Each":"parts","Values":{"ing_goo_fk":"$prt_goo_fk","ing_per":"$prt_quantity"}}},
		"jobs":{"Parent":"batches","Link":"job_bat_fk","Position":"job_position","Fill":{"From":"bat_rcp_fk","Each":"steps","Values":{"job_name":"$stp_name","job_ovn_fk":"$stp_ovn_fk","job_minutes":"$stp_minutes"}}},
		"return_lines":{"Parent":"returns","Link":"rtl_ret_fk","Position":"rtl_position","Minimum":1}},
	"Clocks":{"Hours":{"Resource":"times","Days":{"Resource":"openings","Day":"opn_day","From":"opn_from","To":"opn_to"},"Closed":{"Resource":"closings","Date":"cls_date"}},"Items":{}},
	"Structures":{"recipe":{"Label":"Recipe","Resource":"recipes","Item":"rcp_goo_made_fk","Makes":"rcp_makes","Usual":"goo_rcp_usual_fk","Lines":"parts","Part":"prt_goo_fk","Quantity":"prt_quantity","Extra":"prt_waste","Whole":"prt_whole","Price":"goo_price","Stock":"goo_stock","Share":"rcp_share","Unit":"rcp_extra","Work":{"Lines":"steps","Station":"stp_ovn_fk","Rate":"ovn_rate","Overhead":"ovn_overhead","Setup":"stp_setup","Each":"stp_minutes"}}},
	"Supply":{"week":{"Label":"To bake","Structure":"recipe","Stock":"goo_stock","Least":"goo_least","Lot":"goo_lot","Days":"goo_days","Made":"goo_made","Together":2,"Needs":[{"Resource":"sales","Item":"sal_goo_fk","Quantity":"sal_quantity","Date":"sal_due"}],"Coming":[{"Resource":"batches","Scope":"open","Item":"bat_goo_made_fk","Quantity":"bat_quantity","Date":"bat_due"}]}},
	"Capacity":{"ovens":{"Label":"Ovens","Station":"ovens","Places":"ovn_places","Calendar":"ovn_tms_fk","Work":"jobs","At":"job_ovn_fk","Hours":"job_left","Order":"job_position","Day":"job_day","Job":"job_bat_fk","Start":"bat_start","Due":"bat_due"}},
	"Actions":{"use":{"Description":"Use this recipe.","Resource":"recipes","Set":{"rcp_status":"Used"}},"stop":{"Description":"Stop.","Resource":"shifts","Scope":"running","Inputs":["shf_hours"],"Optional":["shf_hours"],"Set":{"shf_stopped":"$now"}},
		"bake":{"Description":"Plan a batch.","Resource":"sales","Creates":{"Create":"batches","Values":{"bat_name":"$sal_name","bat_goo_made_fk":"$sal_goo_fk","bat_quantity":"$sal_quantity","bat_due":"$sal_due"}}},
		"give_back":{"Description":"Give back.","Resource":"batches","Creates":{"Create":"returns","Values":{"ret_name":"$bat_name","ret_bat_fk":"$bat_id"},"Lines":[{"Into":"return_lines","Each":"ingredients","Inputs":["rtl_quantity"],"Nonzero":"rtl_quantity","Most":"$ing_used","Values":{"rtl_ing_fk":"$ing_id","rtl_quantity":"$ing_spare"}}]}}},
	"Workflows":{"used":{"Resource":"recipes","On":"use","Steps":[{"Of":"$rcp_goo_made_fk","Set":{"goo_rcp_usual_fk":"$rcp_id","goo_made":true}}]}},
	"Policies":{"baker":{"Shared":["users","goods","recipes","batches","ovens","times"],"Hidden":{"goods":["goo_price"],"ovens":["ovn_rate"]},"Create":["recipes","batches"],"Edit":["recipes","batches"],"Actions":["use"],"Pages":["goods"]},
		"clerk":{"Shared":["users","sales"],"Pages":["sales"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}],"times":[{"id":1,"version":1,"name":"Day"}],"openings":[` + strings.Join([]string{opening(1, "Monday", "09:00", "17:00"), opening(2, "Tuesday", "09:00", "17:00"), opening(3, "Wednesday", "09:00", "17:00"), opening(4, "Thursday", "09:00", "17:00"), opening(5, "Friday", "09:00", "17:00")}, ",") + `],
			"closings":[{"id":1,"version":1,"tms_fk":1,"position":1,"date":"2026-12-25"}],
			"goods":[{"id":1,"version":1,"name":"Cake","days":2},{"id":2,"version":1,"name":"Dough","days":1},{"id":3,"version":1,"name":"Flour","price":2,"stock":10,"least":8,"lot":25,"days":3},{"id":4,"version":1,"name":"Egg","price":0.5,"stock":4,"days":1},{"id":5,"version":1,"name":"Box","price":1}],
			"ovens":[{"id":1,"version":1,"name":"Oven","rate":60,"places":2,"tms_fk":1},{"id":2,"version":1,"name":"Mixer","rate":30,"tms_fk":1}],
			"recipes":[{"id":1,"version":1,"name":"Cake","goo_made_fk":1},{"id":2,"version":1,"name":"Dough","goo_made_fk":2,"makes":2}],
			"parts":[{"id":1,"version":1,"rcp_fk":1,"position":1,"goo_fk":2,"quantity":0.5,"waste":10},{"id":2,"version":1,"rcp_fk":1,"position":2,"goo_fk":5,"quantity":1,"whole":true},{"id":3,"version":1,"rcp_fk":2,"position":1,"goo_fk":3,"quantity":1},{"id":4,"version":1,"rcp_fk":2,"position":2,"goo_fk":4,"quantity":3,"whole":true}],
			"steps":[{"id":1,"version":1,"rcp_fk":2,"position":1,"name":"Mix","ovn_fk":2,"minutes":10},{"id":2,"version":1,"rcp_fk":1,"position":1,"name":"Decorate","ovn_fk":2,"minutes":12},{"id":3,"version":1,"rcp_fk":1,"position":2,"name":"Bake","ovn_fk":1,"setup":30,"minutes":6}]}`,
		"pages/sales/index.html": `<main source="sales" live>{{len .rows}}</main>`,
		"pages/goods/index.html": `<main source="goods" live>{{$t := exploded "recipe" 1 (query "n")}}{{$t.quantity}} {{len $t.rows}} {{len (usedIn "recipe" 4)}} {{len (proposals "week").rows}} {{len (workload "ovens" 3).stations}} {{ratio 1.0 0.0}} {{times 2.0 3.0}}</main>`} {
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

func TestMakingIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Item":"rcp_goo_made_fk"`, `"Item":"rcp_name"`, "structure recipe"},
		{`"Usual":"goo_rcp_usual_fk"`, `"Usual":"goo_price"`, "structure recipe"},
		{`"Part":"prt_goo_fk"`, `"Part":"prt_rcp_fk"`, "a part and a quantity"},
		{`"Whole":"prt_whole"`, `"Whole":"prt_waste"`, "whole units"},
		{`"Price":"goo_price"`, `"Price":"goo_name"`, "unknown price"},
		{`"Rate":"ovn_rate"`, `"Rate":"ovn_name"`, "its rate"},
		{`"Structure":"recipe","Stock"`, `"Structure":"other","Stock"`, "a structure"},
		{`"Stock":"goo_stock","Least"`, `"Stock":"goo_name","Least"`, "the stock"},
		{`"Date":"sal_due"`, `"Date":"sal_name"`, "needs a date"},
		{`"Scope":"open","Item"`, `"Scope":"gone","Item"`, "cannot read batches"},
		{`"Calendar":"ovn_tms_fk"`, `"Calendar":"ovn_rate"`, "opening hours"},
		{`"Hours":"job_left"`, `"Hours":"job_name"`, "needs work"},
		{`"Start":"bat_start"`, `"Start":"bat_name"`, "start and a due date"},
		{`"Fill":{"From":"bat_rcp_fk","Each":"parts"`, `"Fill":{"From":"bat_goo_made_fk","Each":"parts"`, "lines to copy"},
		{`"ing_per":"$prt_quantity"`, `"ing_per":"$prt_name"`, "cannot copy ing_per"},
		{`"Most":"$ing_used"`, `"Most":"$ing_nothing"`, "give_back"},
		{`"goo_rcp_usual_fk":"$rcp_id"`, `"goo_rcp_usual_fk":"$rcp_goo_made_fk"`, "used"},
		{`"until":"shf_stopped"`, `"until":"shf_bat_fk"`, "two moments"},
		{`up(ing_per * ing_units)`, `up(ing_per, ing_units)`, "up takes one amount"},
	} {
		a, e := Open(Options{Dir: bakery(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_MAKING_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestMaking(t *testing.T) {
	var now atomic.Pointer[time.Time]
	set := func(v string) {
		at, e := time.Parse("2006-01-02 15:04", v)
		if e != nil {
			t.Fatal(e)
		}
		now.Store(&at)
	}
	// 9:00 on a Monday in Berlin.
	set("2026-12-21 08:00")
	o := Options{Dir: bakery(t), DatabaseURL: os.Getenv("BK_MAKING_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return *now.Load() },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "baker", User: 1, Role: "baker", Secret: "baker"}, {Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}}}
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
	defer func() { a.Close() }()
	d := desk{t, a}
	read := func(who, path string) (out Row) {
		t.Helper()
		if e := json.Unmarshal([]byte(d.get(who, path, 200)), &out); e != nil {
			t.Fatal(e)
		}
		return out
	}
	is := func(x Row, pairs ...any) {
		t.Helper()
		for i := 0; i < len(pairs); i += 2 {
			if fmt.Sprint(x[pairs[i].(string)]) != fmt.Sprint(pairs[i+1]) {
				t.Fatalf("%s is %v, not %v: %v", pairs[i], x[pairs[i].(string)], pairs[i+1], x)
			}
		}
	}
	list := func(x any) []Row {
		var out []Row
		b, _ := json.Marshal(x)
		json.Unmarshal(b, &out)
		return out
	}
	act := func(who, route, prefix, name string, id int, more string, want int) string {
		t.Helper()
		return d.post(who, "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, read("boss", fmt.Sprintf("/api/%s/%d", route, id))[prefix+"_version"], more), want)
	}

	// Without a usual recipe the dough is bought. Using one works it in.
	is(read("boss", "/api/structures/recipe?id=1&quantity=10"), "levels", 1, "cost", 160)
	act("baker", "recipes", "rcp", "use", 1, "", 200)
	act("baker", "recipes", "rcp", "use", 2, "", 200)
	is(read("boss", "/api/goods/2"), "goo_rcp_usual_fk", 2, "goo_made", true)
	x := read("boss", "/api/structures/recipe?id=1&quantity=10")
	// 5.5 dough take 2.75 flour, 9 whole eggs and 55 minutes. Ten boxes, two
	// hours of decorating and an hour and a half in the oven come on top.
	is(x, "levels", 2, "quantity", 10, "material", 20, "labor", 177.5, "cost", 197.5, "each", 19.75, "short", 2)
	is(x, "overhead", 0)
	rows := list(x["rows"])
	is(rows[0], "title", "Dough", "level", 1, "quantity", 5.5, "short", 5.5, "cost", 37.5)
	is(rows[1], "title", "Flour", "level", 2, "quantity", 2.75, "short", 0)
	is(rows[2], "title", "Egg", "quantity", 9, "short", 5)
	d.get("boss", "/api/structures/recipe?id=99", 404)
	d.get("boss", "/api/structures/other?id=1", 422)
	holds(t, d.get("boss", "/goods?n=2", 200), "2 4 1 0 2 0 6")
	holds(t, d.get("boss", "/goods?n=1e99", 200), "1 4 1 0 2 0 6")

	// A recipe never leads back to what it makes.
	d.post("boss", "/api/recipes", `{"rcp_name":"Odd","rcp_goo_made_fk":3,"parts":[{"prt_goo_fk":3,"prt_quantity":1}]}`, 422)
	holds(t, d.post("boss", "/api/recipes", `{"rcp_name":"Odd","rcp_goo_made_fk":3,"parts":[{"prt_goo_fk":1,"prt_quantity":1}]}`, 422), "Cake cannot be a part here, because it is made of Flour")

	// Ten cakes for Monday. Everything below them is due before they start.
	d.post("boss", "/api/sales", `{"sal_name":"Party","sal_goo_fk":1,"sal_quantity":10,"sal_due":"2026-12-28"}`, 200)
	want := map[string][]any{
		"Cake": {"kind", "make", "quantity", 10, "start", "2026-12-26", "due", "2026-12-28", "late", false}, "Dough": {"kind", "make", "quantity", 5.5, "start", "2026-12-25", "due", "2026-12-26"},
		"Flour": {"kind", "buy", "quantity", 25, "start", "2026-12-22", "due", "2026-12-25"}, "Egg": {"kind", "buy", "quantity", 5, "start", "2026-12-24"}, "Box": {"kind", "buy", "quantity", 10, "start", "2026-12-26"},
	}
	rows = list(read("boss", "/api/supply/week")["rows"])
	if len(rows) != len(want) {
		t.Fatal(rows)
	}
	for _, x := range rows {
		is(x, want[x["title"].(string)]...)
	}
	set("2026-12-24 08:00")
	for _, x := range list(read("boss", "/api/supply/week")["rows"]) {
		if x["title"] == "Flour" {
			is(x, "late", true, "start", "2026-12-24", "ready", "2026-12-27")
		}
	}
	set("2026-12-21 08:00")

	// A batch copies the recipe. Without a due date it takes the usual one.
	act("boss", "sales", "sal", "bake", 1, "", 200)
	d.post("boss", "/api/sales", `{"sal_name":"Some day","sal_goo_fk":1,"sal_quantity":40}`, 200)
	act("boss", "sales", "sal", "bake", 2, "", 200)
	is(read("boss", "/api/batches/2"), "bat_due", "2026-12-28", "bat_rcp_fk", 1)
	x = read("baker", "/api/batches/1")
	is(list(x["ingredients"])[0], "ing_goo_fk", 2, "ing_per", 0.5, "ing_needed", 5)
	is(list(x["jobs"])[1], "job_name", "Bake", "job_left", 1)
	d.send("baker", "PATCH", "/api/batches/1", "application/json", strings.NewReader(`{"bat_version":1,"bat_quantity":15}`), 200)
	x = read("baker", "/api/batches/1")
	is(list(x["ingredients"])[0], "ing_needed", 8)
	d.send("baker", "PATCH", "/api/batches/1", "application/json", strings.NewReader(fmt.Sprintf(`{"bat_version":%v,"bat_rcp_fk":2,"bat_quantity":10}`, x["bat_version"])), 200)
	x = read("baker", "/api/batches/1")
	if list := list(x["jobs"]); len(list) != 1 || list[0]["job_name"] != "Mix" {
		t.Fatal(x)
	}
	d.send("baker", "PATCH", "/api/batches/1", "application/json", strings.NewReader(fmt.Sprintf(`{"bat_version":%v,"bat_rcp_fk":1}`, x["bat_version"])), 200)
	// Lines that come with a batch stay as they are.
	x = Row{}
	json.Unmarshal([]byte(d.post("baker", "/api/batches", `{"bat_name":"Own","bat_goo_made_fk":2,"bat_quantity":1,"bat_due":"2027-01-08","ingredients":[{"ing_goo_fk":3,"ing_per":1}],"jobs":[]}`, 200)), &x)
	if len(list(x["ingredients"])) != 1 || len(list(x["jobs"])) != 0 {
		t.Fatal(x)
	}

	// The mixer takes one batch after the other, in its opening hours: two
	// hours for the first and eight for the second.
	x = read("boss", "/api/capacity/ovens?days=3")
	jobs := list(x["jobs"])
	is(jobs[0], "id", 1, "end", "2026-12-21", "late", 0)
	is(list(jobs[0]["steps"])[0], "from", "2026-12-21T08:00:00Z", "until", "2026-12-21T10:00:00Z")
	is(list(jobs[0]["steps"])[1], "from", "2026-12-21T10:00:00Z", "until", "2026-12-21T11:00:00Z")
	is(list(jobs[1]["steps"])[0], "from", "2026-12-21T10:00:00Z", "until", "2026-12-22T10:00:00Z")
	is(list(jobs[1]["steps"])[1], "until", "2026-12-22T14:00:00Z")
	stations := list(x["stations"])
	is(list(stations[1]["days"])[0], "open", 8, "hours", 8, "share", 100)
	is(list(stations[1]["days"])[1], "hours", 2, "share", 25)
	is(list(stations[0]["days"])[0], "open", 16, "hours", 1)

	// Somebody moves work by hand. It goes first on the day that was chosen,
	// and the rest of the plan goes around it.
	move := func(batch, step int, day string) {
		t.Helper()
		x, lines := read("boss", fmt.Sprintf("/api/batches/%d", batch)), []Row{}
		for i, job := range list(x["jobs"]) {
			row := Row{}
			for k, v := range job {
				if v != nil && k != "job_version" && k != "job_left" && k != "job_units" && k != "job_bat_fk" && k != "job_position" {
					row[k] = v
				}
			}
			if i == step {
				row["job_day"] = nil
				if day != "" {
					row["job_day"] = day
				}
			}
			lines = append(lines, row)
		}
		b, _ := json.Marshal(Row{"bat_version": x["bat_version"], "jobs": lines})
		d.send("boss", "PATCH", fmt.Sprintf("/api/batches/%d", batch), "application/json", strings.NewReader(string(b)), 200)
	}
	steps := func(job int) []Row {
		return list(list(read("boss", "/api/capacity/ovens?days=3")["jobs"])[job]["steps"])
	}
	move(2, 0, "2026-12-21")
	is(steps(1)[0], "from", "2026-12-21T08:00:00Z", "until", "2026-12-21T16:00:00Z", "day", "2026-12-21", "kept", true)
	is(steps(0)[0], "from", "2026-12-22T08:00:00Z", "until", "2026-12-22T10:00:00Z", "day", "", "kept", false)
	move(1, 0, "2026-12-23")
	is(steps(0)[0], "from", "2026-12-23T08:00:00Z", "title", "Decorate")
	// A day before the step in front of it has ended cannot be kept.
	move(1, 1, "2026-12-21")
	is(steps(0)[1], "from", "2026-12-23T10:00:00Z", "day", "2026-12-21", "kept", false)
	cells := list(list(read("boss", "/api/capacity/ovens?days=3")["stations"])[1]["days"])
	is(list(cells[0]["work"])[0], "job", 2, "name", "Decorate", "hours", 8, "first", true, "last", true)
	is(list(cells[2]["work"])[0], "job", 1, "hours", 2)
	move(2, 0, "")
	move(1, 0, "")
	move(1, 1, "")
	if got := read("boss", "/api/capacity/ovens?days=3"); fmt.Sprint(got["stations"]) != fmt.Sprint(x["stations"]) {
		t.Fatalf("the plan did not come back: %v", got["stations"])
	}

	// The clock of a shift, and hours that somebody corrects.
	d.post("boss", "/api/shifts", `{"shf_bat_fk":1}`, 200)
	d.post("boss", "/api/shifts", `{"shf_bat_fk":1}`, 200)
	set("2026-12-21 10:30")
	// Work that still runs has no hours yet.
	holds(t, d.get("boss", "/api/shifts/1", 200), `"shf_hours":null`)
	act("boss", "shifts", "shf", "stop", 1, "", 200)
	is(read("boss", "/api/shifts/1"), "shf_started", "2026-12-21T08:00:00Z", "shf_stopped", "2026-12-21T10:30:00Z", "shf_hours", 2.5)
	set("2026-12-23 08:00")
	holds(t, act("boss", "shifts", "shf", "stop", 2, "", 422), "Longer than a day. Enter the hours.")
	act("boss", "shifts", "shf", "stop", 2, `,"shf_hours":3`, 200)
	is(read("boss", "/api/shifts/2"), "shf_hours", 3)

	// What was used can come back, although the suggestion is nothing.
	x = read("boss", "/api/batches/1")
	first := list(x["ingredients"])[0]
	d.send("boss", "PATCH", "/api/batches/1", "application/json", strings.NewReader(fmt.Sprintf(`{"bat_version":%v,"ingredients":[{"ing_id":%v,"ing_goo_fk":2,"ing_per":0.5,"ing_used":4}]}`, x["bat_version"], first["ing_id"])), 200)
	offered := list(a.choices(a.config.Actions["give_back"], a.state.find("batches", 1), Row{}))[0]
	is(list(offered["rows"])[0], "most", 4)
	act("boss", "batches", "bat", "give_back", 1, "", 422)
	holds(t, act("boss", "batches", "bat", "give_back", 1, fmt.Sprintf(`,"return_lines":[{"rtl_ing_fk":%v,"rtl_quantity":1}]`, first["ing_id"]), 200), "bat_id")
	is(list(read("boss", "/api/returns/1")["return_lines"])[0], "rtl_quantity", 1)

	// Overhead comes on top: ten boxes with 0.50 each, and a tenth of what the
	// parts cost, the work on them included.
	was := read("boss", "/api/structures/recipe?id=1&quantity=10")
	more := func(share, extra float64) {
		t.Helper()
		d.send("boss", "PATCH", "/api/recipes/1", "application/json", strings.NewReader(fmt.Sprintf(`{"rcp_version":%v,"rcp_share":%v,"rcp_extra":%v}`, read("boss", "/api/recipes/1")["rcp_version"], share, extra)), 200)
	}
	more(10, 0.5)
	parts := 0.0
	for _, row := range list(was["rows"]) {
		if row["level"] == 1.0 {
			parts += row["cost"].(float64)
		}
	}
	x = read("boss", "/api/structures/recipe?id=1&quantity=10")
	is(x, "material", was["material"], "labor", was["labor"], "overhead", parts/10+5, "cost", was["cost"].(float64)+parts/10+5)
	d.send("boss", "PATCH", "/api/ovens/1", "application/json", strings.NewReader(fmt.Sprintf(`{"ovn_version":%v,"ovn_overhead":12}`, read("boss", "/api/ovens/1")["ovn_version"])), 200)
	if hourly := read("boss", "/api/structures/recipe?id=1&quantity=10"); hourly["overhead"].(float64) <= parts/10+5 || hourly["labor"] != was["labor"] {
		t.Fatal(hourly)
	}

	// A baker sees no prices, and a clerk sees none of it.
	text := d.get("baker", "/api/structures/recipe?id=1", 200)
	lacks(t, text, `"cost"`, `"price"`, `"material"`, `"labor"`, `"overhead"`, `"goo_price":2`, `"goo_price":0.5`)
	holds(t, text, `"title":"Dough"`, `"short"`)
	holds(t, d.get("baker", "/api/supply/week", 200), `"need":"2026-12-23"`, `"number":"BAT-1"`)
	lacks(t, d.get("baker", "/api/capacity/ovens", 200), `"ovn_rate":30`)
	d.get("clerk", "/api/structures/recipe?id=1", 404)
	d.get("clerk", "/api/supply/week", 403)
	d.get("clerk", "/api/capacity/ovens", 403)
	rpc := func(who, method, params string) string {
		return d.post(who, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`, 200)
	}
	holds(t, rpc("baker", "tools/list", `{}`), `"name":"structure"`, `"name":"supply"`, `"name":"capacity"`)
	lacks(t, rpc("clerk", "tools/list", `{}`), `"name":"structure"`, `"name":"supply"`, `"name":"capacity"`)
	holds(t, rpc("boss", "tools/call", `{"name":"structure","arguments":{"name":"recipe","id":1,"quantity":10}}`), "225.25")
	holds(t, rpc("boss", "tools/call", `{"name":"capacity","arguments":{"name":"ovens","days":2}}`), "Mixer")
	lacks(t, rpc("clerk", "tools/call", `{"name":"supply","arguments":{"name":"week"}}`), "Flour")

	// All of it is there after a restart.
	before := d.get("boss", "/api/capacity/ovens?days=3", 200)
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	d.a = a
	if got := d.get("boss", "/api/capacity/ovens?days=3", 200); got != before {
		t.Fatal(got)
	}
}
