package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// stall is a small shop with tills, sessions, prices by quantity and packs.
func stall(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived, usd, yes = `,"optional":true`, `,"derived":true`, `,"unit":"USD","minimum":0`, `,"default":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("firm", "firm_frm", "frm", field("frm_name", "string", "")),
		table("desks", "desk_dsk", "dsk", field("dsk_name", "string", ""), field("dsk_most", "number", `,"default":10`)),
		table("turns", "turn_trn", "trn", field("trn_name", "string", ""), field("trn_dsk_fk", "integer", ""), field("trn_usr_fk", "integer", `,"default":"$me"`), field("trn_status", "string", `,"enum":["Open","Closed"],"default":"Open"`)),
		table("goods", "good_god", "god", field("god_name", "string", ""), field("god_code", "string", optional), field("god_price", "number", usd), field("god_rate", "number", `,"default":10`), field("god_sold", "boolean", yes), field("god_had", "number", `,"default":100`), field("god_unit", "string", `,"default":"piece"`),
			field("god_left", "number", `,"formula":"god_had - sum(sln_units, paid)","minimum":0,"refusal":"There is not enough of this."`)),
		table("packs", "pack_pck", "pck", field("pck_name", "string", ""), field("pck_god_fk", "integer", ""), field("pck_size", "number", ""), field("pck_code", "string", optional)),
		table("steps", "step_stp", "stp", field("stp_god_fk", "integer", ""), field("stp_least", "number", ""), field("stp_price", "number", usd)),
		table("ways", "way_way", "way", field("way_name", "string", ""), field("way_cash", "boolean", ""), field("way_alone", "boolean", "")),
		table("sales", "sale_sal", "sal", field("sal_key", "string", `,"unique":true`+optional), field("sal_dsk_fk", "integer", ""), field("sal_trn_fk", "integer", optional+derived), field("sal_usr_fk", "integer", `,"default":"$me"`+derived), field("sal_day", "date", `,"default":"$today"`+derived), field("sal_paid_at", "string", optional+derived),
			field("sal_status", "string", `,"enum":["Draft","Paid"],"default":"Draft"`), field("sal_most", "number", `,"default":0,"from":"sal_dsk_fk.dsk_most"`+derived), field("sal_late", "boolean", `,"default":false`+derived), field("sal_off", "number", `,"default":0,"minimum":0`),
			field("sal_amount", "number", `,"formula":"sum(sln_amount) + sum(sln_tax)"`+usd), field("sal_given", "number", `,"formula":"sum(spm_amount)"`+usd), field("sal_short", "number", `,"formula":"max(sal_amount - sal_given, 0)"`+usd)),
		table("sale_lines", "sale_line_sln", "sln", field("sln_sal_fk", "integer", ""), field("sln_position", "integer", ""), field("sln_status", "string", `,"enum":["Draft","Paid"],"follows":"sln_sal_fk.sal_status"`+derived+optional), field("sln_god_fk", "integer", `,"fits":"sold"`), field("sln_pck_fk", "integer", `,"agrees":{"sln_god_fk":"pck_god_fk"},"none":"sln_god_fk.god_unit"`+optional), field("sln_count", "number", `,"default":1,"minimum":0`),
			field("sln_size", "number", `,"default":1,"from":"sln_pck_fk.pck_size"`+derived), field("sln_units", "number", `,"formula":"sln_count * sln_size"`),
			field("sln_stp_fk", "integer", `,"infer":{"match":{"stp_god_fk":"sln_god_fk"},"upto":{"stp_least":"sln_count * sln_size"},"always":true,"look":true}`+derived+optional),
			field("sln_price", "number", `,"from":"sln_stp_fk.stp_price * sln_size, sln_god_fk.god_price * sln_size"`+usd+derived), field("sln_rate", "number", `,"default":0,"from":"sln_god_fk.god_rate"`+derived), field("sln_off", "number", `,"default":0,"minimum":0,"maximum":100,"from":"sln_sal_fk.sal_off"`),
			field("sln_most", "number", `,"default":0,"from":"sln_sal_fk.sal_most"`+derived), field("sln_room", "number", `,"formula":"sln_most - sln_off","minimum":0,"refusal":"That discount is too high."`),
			field("sln_amount", "number", `,"formula":"sln_count * sln_price * (100 - sln_off) / 100"`+usd), field("sln_tax", "number", `,"formula":"sln_amount * sln_rate / 100"`+usd)),
		table("sale_pays", "sale_pay_spm", "spm", field("spm_sal_fk", "integer", ""), field("spm_position", "integer", ""), field("spm_way_fk", "integer", ""), field("spm_cash", "boolean", `,"default":false,"from":"spm_way_fk.way_cash"`+derived), field("spm_amount", "number", usd)),
		table("arrivals", "arrival_arr", "arr", field("arr_key", "string", `,"unique":true`+derived), field("arr_status", "string", `,"enum":["Waiting","Booked","Aside"]`+derived), field("arr_at", "string", derived), field("arr_reason", "string", derived+optional), field("arr_note", "string", derived+optional), field("arr_data", "string", derived), field("arr_amount", "number", usd+derived), field("arr_cash", "number", `,"default":0`+usd+derived),
			field("arr_trn_fk", "integer", derived+optional), field("arr_usr_fk", "integer", derived+optional), field("arr_sal_fk", "integer", derived+optional), field("arr_day", "date", optional), field("arr_after", "boolean", `,"default":false`+derived)),
		table("devices", "device_dev", "dev", field("dev_key", "string", `,"unique":true`+derived), field("dev_name", "string", derived), field("dev_trn_fk", "integer", derived), field("dev_usr_fk", "integer", derived), field("dev_heard", "string", derived), field("dev_waiting", "integer", derived), field("dev_amount", "number", `,"unit":"USD","derived":true`)),
	}, ",") + "]"
	app := `{"name":"Stall","home":"/sales","IdentityResource":"users","DefaultUser":1,"Singles":["firm"],"Companies":{"Resource":"firm","Name":"frm_name","Shared":["users"],"Start":"company.json"},
	"Lines":{"sale_lines":{"Parent":"sales","Link":"sln_sal_fk","Position":"sln_position","Minimum":1},"sale_pays":{"Parent":"sales","Link":"spm_sal_fk","Position":"spm_position"}},
	"Codes":[{"Resource":"goods","Field":"god_code"},{"Resource":"packs","Field":"pck_code","About":"pck_god_fk"}],
	"Views":{"sales":{"payable":[{"Field":"sal_status","Op":"eq","Values":["Draft"]},{"Field":"sal_short","Op":"eq","Values":["0"]}]},"sale_lines":{"paid":[{"Field":"sln_status","Op":"eq","Values":["Paid"]}]},"goods":{"sold":[{"Field":"god_sold","Op":"eq","Values":["true"]}]},"ways":{"alone":[{"Field":"way_alone","Op":"eq","Values":["true"]}]},"turns":{"open":[{"Field":"trn_status","Op":"eq","Values":["Open"]}]},"arrivals":{"waiting":[{"Field":"arr_status","Op":"eq","Values":["Waiting"]}]}},
	"Lifecycles":{"sal_status":{"Resource":"sales","Allowed":{"":["Draft"],"Draft":["Paid"]},"Via":{"Paid":"pay"},"ActionOnly":true,"Editable":["Draft"]},"arr_status":{"Resource":"arrivals","Allowed":{"":["Waiting","Booked"],"Waiting":["Booked","Aside"]},"Via":{"Booked":"book","Aside":"leave"},"WorkflowOnly":true,"ActionOnly":true}},
	"Offline":{"stall":{"Resource":"sales","Page":"stall","Key":"sal_key","Action":"pay","Total":"sal_amount","Days":3,"Asks":["sal_off"],"Keeps":["sal_most"],
		"Session":{"Link":"sal_trn_fk","Open":"open","Owner":"trn_usr_fk","Gives":{"sal_dsk_fk":"trn_dsk_fk"}},
		"Lines":{"Resource":"sale_lines","Item":"sln_god_fk","Quantity":"sln_count","Scope":"sold","Unit":"sln_pck_fk","Size":"sln_size","Asks":["sln_off"],"Keeps":["sln_price","sln_rate","sln_size","sln_most"]},
		"Payments":{"Resource":"sale_pays","Way":"spm_way_fk","Amount":"spm_amount","Scope":"alone","Keeps":["spm_cash"],"Cash":"spm_cash"},
		"Kept":{"Resource":"arrivals","Key":"arr_key","Status":"arr_status","At":"arr_at","Reason":"arr_reason","Note":"arr_note","Data":"arr_data","Amount":"arr_amount","Cash":"arr_cash","Session":"arr_trn_fk","Person":"arr_usr_fk","Record":"arr_sal_fk","Waiting":"Waiting","Booked":"Booked","Aside":"Aside","Book":"book","Day":"arr_day","Late":"sal_late","After":"arr_after","Allow":{"sln_most":100}},"Devices":{"Resource":"devices","Key":"dev_key","Name":"dev_name","Session":"dev_trn_fk","Person":"dev_usr_fk","Heard":"dev_heard","Waiting":"dev_waiting","Amount":"dev_amount"}}},
	"Actions":{
		"pay":{"Description":"Pay.","Resource":"sales","Scope":"payable","Refusal":"It is not paid yet.","Inputs":["sal_trn_fk"],"Choices":{"sal_trn_fk":{"Scope":"open","First":true}},"Set":{"sal_status":"Paid","sal_usr_fk":"$me","sal_day":"$today","sal_paid_at":"$now"}},
		"shut":{"Description":"Close.","Resource":"turns","Scope":"open","Set":{"trn_status":"Closed"}},
		"book":{"Description":"Book it.","Resource":"arrivals","Scope":"waiting","Inputs":["arr_day"],"Optional":["arr_day"],"Set":{"arr_status":"Booked"}},
		"leave":{"Description":"Set aside.","Resource":"arrivals","Scope":"waiting","Set":{"arr_status":"Aside"}}},
	"Policies":{"seller":{"Home":"sales","Shared":["sales","goods","packs","steps","ways","desks","users"],"Owner":{"turns":"trn_usr_fk"},"Create":["sales"],"Actions":["pay"]},"boss":{"Home":"sales","Shared":["sales","goods","packs","steps","ways","desks","users","turns","arrivals"],"Actions":["book","leave","shut"]},"guest":{"Home":"goods","Shared":["goods"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Bo"},{"id":3,"version":1,"name":"Cy"},{"id":4,"version":1,"name":"Di"},{"id":5,"version":1,"name":"Ed"}],
	"firm":[{"id":1,"version":1,"name":"Stall"}],
	"desks":[{"id":1,"version":1,"name":"Front","most":10},{"id":2,"version":1,"name":"Back","most":50}],
	"turns":[{"id":1,"version":1,"name":"Morning","dsk_fk":1,"usr_fk":2,"status":"Open"},{"id":2,"version":1,"name":"Back","dsk_fk":2,"usr_fk":3,"status":"Open"}],
	"goods":[{"id":1,"version":1,"name":"Tea","code":"T1","price":3.33,"rate":10,"sold":true,"had":100,"unit":"bag"},{"id":2,"version":1,"name":"Cup","code":"C1","price":5,"rate":0,"sold":true,"had":3,"unit":"piece"},{"id":3,"version":1,"name":"Old","price":1,"rate":0,"sold":false,"had":5,"unit":"piece"}],
	"packs":[{"id":1,"version":1,"name":"Box","god_fk":1,"size":6,"code":"T6"}],"steps":[{"id":1,"version":1,"god_fk":1,"least":12,"price":3}],
	"ways":[{"id":1,"version":1,"name":"Cash","cash":true,"alone":true},{"id":2,"version":1,"name":"Voucher","cash":false,"alone":false}]}`
	dir := t.TempDir()
	start := seed[:strings.Index(seed, `"users"`)] + seed[strings.Index(seed, `"firm"`):]
	for name, text := range map[string]string{"app.json": app, "registry.json": model, "seed.json": seed, "company.json": start} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

type stallTest struct {
	*suite
	o  bk.Options
	at time.Time
	// firm is the path of another company.
	firm string
}

func opensStall(t *testing.T, change ...string) *stallTest {
	t.Helper()
	x := &stallTest{at: time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC)}
	x.o = bk.Options{Dir: stall(t, change...), DatabaseURL: os.Getenv("BK_OFFLINE_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return x.at }, FileDirectory: t.TempDir()}
	for i, role := range []string{"admin", "seller", "seller", "boss", "guest"} {
		login := []string{"ada", "bo", "cy", "di", "ed"}[i]
		x.o.Identities = append(x.o.Identities, bk.Identity{Login: login, User: i + 1, Role: role, Secret: login, Companies: []string{"first", "north"}})
	}
	if x.o.DatabaseURL == "" {
		x.o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := x.o
		first.InitDatabase = true
		y, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		y.Close()
	}
	x.suite = open(t, x.o)
	return x
}

type offlineDoc map[string]any

// sell makes what the page sends: products by code, how many and a discount.
func (x *stallTest) sell(list map[string]any, key string, total float64, given float64, lines ...[]any) offlineDoc {
	x.t.Helper()
	out := offlineDoc{"key": "sale-" + key + strings.Repeat("0", 16), "at": x.at.Format(time.RFC3339), "head": list["head"], "total": total}
	var rows []any
	for _, l := range lines {
		for _, item := range list["items"].([]any) {
			i := item.(map[string]any)
			codes, _ := i["codes"].([]any)
			for _, c := range codes {
				code := c.(map[string]any)
				if code["code"] != l[0] {
					continue
				}
				var row map[string]any
				for _, p := range i["prices"].([]any) {
					y := p.(map[string]any)
					if y["unit"] == code["unit"] && y["from"].(float64) <= float64(l[1].(int)) {
						row = maps.Clone(y)
					}
				}
				row["title"], row["quantity"] = i["title"], l[1]
				if len(l) > 2 {
					row["asks"] = map[string]any{"sln_off": l[2]}
				}
				rows = append(rows, row)
			}
		}
	}
	way := maps.Clone(list["ways"].([]any)[0].(map[string]any))
	way["amount"] = given
	out["lines"], out["payments"] = rows, []any{way}
	return out
}
func (x *stallTest) list(who string) map[string]any {
	x.t.Helper()
	x.token = who
	var out map[string]any
	if e := json.Unmarshal([]byte(x.do("GET", x.firm+"/api/offline/stall", "", 200)), &out); e != nil {
		x.t.Fatal(e)
	}
	return out
}
func (x *stallTest) send(s offlineDoc, status string) map[string]any {
	x.t.Helper()
	raw, _ := json.Marshal(s)
	var out map[string]any
	if e := json.Unmarshal([]byte(x.do("POST", x.firm+"/api/offline/stall", string(raw), 200)), &out); e != nil {
		x.t.Fatal(e)
	}
	if out["status"] != status {
		x.t.Fatalf("%v instead of %s", out, status)
	}
	return out
}
func (x *stallTest) change(path, prefix, values string) {
	x.t.Helper()
	x.do("PATCH", "/api/"+path, fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, x.one(path)[prefix+"_version"], values), 200)
}
func (x *stallTest) rows(route string) []map[string]any {
	x.t.Helper()
	var out []map[string]any
	if e := json.Unmarshal([]byte(x.do("GET", "/api/"+route, "", 200)), &out); e != nil {
		x.t.Fatal(e)
	}
	return out
}
func (x *stallTest) count(route string) int {
	x.t.Helper()
	token := x.token
	x.token = "ada"
	defer func() { x.token = token }()
	var out []any
	if e := json.Unmarshal([]byte(x.do("GET", "/api/"+route, "", 200)), &out); e != nil {
		x.t.Fatal(e)
	}
	return len(out)
}

// Set BK_OFFLINE_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestOffline(t *testing.T) {
	x := opensStall(t)
	x.token = "ed"
	x.do("GET", "/api/offline/stall", "", 403)
	x.do("POST", "/api/offline/stall", `{}`, 403)
	if x.token = "ada"; x.list("ada")["open"] != false {
		t.Fatal("no session")
	}
	list := x.list("bo")
	text := x.do("GET", "/api/offline/stall", "", 200)
	has(t, text, `"title":"Tea"`, `"T6"`, `"from":12`, `"title":"Cash"`)
	for _, s := range []string{`"Old"`, "Voucher", "god_had"} {
		if strings.Contains(text, s) {
			t.Fatal("the page gets", s)
		}
	}

	// Seven bags, a box of six and a cup, with a discount on the bags.
	made := x.at
	x.at = x.at.Add(5 * time.Minute)
	first := x.sell(list, "a", 51.33, 60, []any{"T1", 7, 5}, []any{"T6", 1}, []any{"C1", 1})
	x.at = x.at.Add(9 * time.Hour)
	out := x.send(first, "Booked")
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/1", "", 200), `"sal_amount":51.33`, `"sal_day":"2026-07-15"`, `"sal_paid_at":"2026-07-15T12:05:00Z"`, `"sal_usr_fk":2`, `"sal_trn_fk":1`, `"sal_late":false`)
	// The same one again, from whoever, counts once.
	for _, who := range []string{"bo", "cy", "di"} {
		x.token = who
		if again := x.send(first, "Booked"); again["record"] != out["record"] {
			t.Fatal(again)
		}
	}
	if x.count("sales") != 1 || x.count("arrivals") != 1 {
		t.Fatal("it counts twice")
	}

	// An online sale of which the answer got lost.
	x.token = "bo"
	x.do("POST", "/api/sales?then=pay", `{"sal_key":"sale-b0000000000000000","sal_dsk_fk":1,"sale_lines":[{"sln_god_fk":2,"sln_count":1}],"sale_pays":[{"spm_way_fk":1,"spm_amount":5}]}`, 200)
	x.send(x.sell(list, "b", 5, 5, []any{"C1", 1}), "Booked")
	// The other way around, the server refuses the second one.
	x.send(x.sell(list, "c", 3.66, 5, []any{"T1", 1}), "Booked")
	x.do("POST", "/api/sales?then=pay", `{"sal_key":"sale-c0000000000000000","sal_dsk_fk":1,"sale_lines":[{"sln_god_fk":1,"sln_count":1}],"sale_pays":[{"spm_way_fk":1,"spm_amount":5}]}`, 422)
	if x.count("sales") != 3 {
		t.Fatal("it counts twice")
	}

	// Another price and an item that is not sold any more change nothing about
	// what somebody paid. The note says so.
	x.token = "ada"
	x.change("goods/1", "god", `"god_price":4`)
	x.token = "bo"
	x.send(x.sell(list, "d", 3.66, 5, []any{"T1", 1}), "Booked")
	x.token = "ada"
	has(t, x.do("GET", "/api/arrivals/3", "", 200), "The price of Tea was 3.33, and is 4 now.")
	has(t, x.do("GET", "/api/sales/4", "", 200), `"sal_amount":3.66`)

	// One cup is left.
	x.token = "bo"
	wait := x.send(x.sell(list, "e", 10, 10, []any{"C1", 2}), "Waiting")
	has(t, fmt.Sprint(wait["reason"]), "not enough")
	if x.list("bo")["waiting"] != 1.0 {
		t.Fatal("the till does not know")
	}
	x.do("POST", "/api/actions/book", `{"id":4,"version":1}`, 403)
	x.token = "di"
	x.do("POST", "/api/actions/book", `{"id":4,"version":1}`, 422)
	x.token = "ada"
	x.change("goods/2", "god", `"god_had":9`)
	x.token = "di"
	x.do("POST", "/api/actions/book", `{"id":4,"version":1}`, 200)
	x.do("POST", "/api/actions/book", `{"id":4,"version":2}`, 409)
	x.token = "ada"
	has(t, x.do("GET", "/api/arrivals/4", "", 200), `"arr_status":"Booked"`, `"arr_sal_fk":5`)
	has(t, x.do("GET", "/api/sales/5", "", 200), `"sal_usr_fk":2`, `"sal_day":"2026-07-15"`)

	// Nothing the browser makes up is booked by itself.
	raw, _ := json.Marshal(list)
	fresh := func() map[string]any {
		var y map[string]any
		json.Unmarshal(raw, &y)
		return y
	}
	head := func(s offlineDoc) map[string]any { return s["head"].(map[string]any) }
	line := func(s offlineDoc) map[string]any { return s["lines"].([]any)[0].(map[string]any) }
	keeps := func(m map[string]any) map[string]any { return m["keeps"].(map[string]any) }
	for i, c := range []struct {
		change func(offlineDoc)
		why    string
	}{
		{func(s offlineDoc) { keeps(line(s))["sln_price"] = 1 }, "did not come from this server"},
		{func(s offlineDoc) { line(s)["from"] = 0; line(s)["unit"] = 1 }, "did not come from this server"},
		{func(s offlineDoc) { keeps(head(s))["sal_most"] = 90 }, "for this session"},
		{func(s offlineDoc) { head(s)["session"] = 2 }, "for this session"},
		{func(s offlineDoc) { head(s)["user"] = 3 }, "for this session"},
		{func(s offlineDoc) { head(s)["made"] = x.at.Format(time.RFC3339) }, "for this session"},
		{func(s offlineDoc) { head(s)["mark"] = "" }, "for this session"},
		{func(s offlineDoc) { line(s)["asks"] = map[string]any{"sln_off": 11} }, "too high"},
		{func(s offlineDoc) { s["total"] = 3 }, "works out 3.66"},
		{func(s offlineDoc) { s["payments"].([]any)[0].(map[string]any)["id"] = 2 }, "not possible without a connection"},
		{func(s offlineDoc) { s["payments"].([]any)[0].(map[string]any)["amount"] = 1 }, "not paid yet"},
		{func(s offlineDoc) { s["at"] = x.at.Add(time.Hour).Format(time.RFC3339) }, "time"},
		{func(s offlineDoc) { s["at"] = made.Add(-time.Hour).Format(time.RFC3339) }, "time"},
		{func(s offlineDoc) { s["at"] = "yesterday" }, "time"},
		{func(s offlineDoc) { line(s)["quantity"] = 0 }, "did not come"},
		{func(s offlineDoc) { line(s)["id"] = 99 }, "did not come"},
	} {
		s := x.sell(fresh(), fmt.Sprintf("odd%d", i), 3.66, 5, []any{"T1", 1})
		c.change(s)
		x.token = "bo"
		has(t, fmt.Sprint(x.send(s, "Waiting")["reason"]), c.why)
	}
	// The price from twelve pieces is not one for a single piece.
	cheap := x.sell(fresh(), "step", 3.3, 5, []any{"T1", 12})
	line(cheap)["quantity"] = 1
	x.send(cheap, "Waiting")
	// A price of one till is worth nothing at another.
	mixed := x.sell(fresh(), "mix", 3.66, 5, []any{"T1", 1})
	mixed["head"] = x.list("cy")["head"]
	x.send(mixed, "Waiting")
	if x.count("sales") != 5 {
		t.Fatal("something odd was booked")
	}
	x.do("POST", "/api/offline/stall", `{"key":"x"}`, 422)
	x.do("POST", "/api/offline/nothing", `{}`, 404)

	// Somebody who looked at it books it as it happened, at what was paid.
	x.token = "ada"
	for _, y := range x.rows("arrivals") {
		if y["arr_status"] == "Waiting" && strings.Contains(fmt.Sprint(y["arr_reason"]), "too high") {
			x.token = "di"
			x.do("POST", "/api/actions/book", fmt.Sprintf(`{"id":%v,"version":1}`, y["arr_id"]), 200)
		}
	}
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/6", "", 200), `"sal_usr_fk":2`, `"sal_amount":3.26`)

	// A device says what it still has, and is known once for a session.
	x.token = "bo"
	for _, many := range []int{0, 2} {
		x.do("POST", "/api/offline/stall/device", fmt.Sprintf(`{"device":"abcdefghijklmnopqrst","waiting":%d,"amount":%d.5}`, many, many), 200)
	}
	x.do("POST", "/api/offline/stall/device", `{"device":"short","waiting":0}`, 422)
	x.token = "ed"
	x.do("POST", "/api/offline/stall/device", `{"device":"abcdefghijklmnopqrst","waiting":0}`, 403)
	x.token = "ada"
	if list := x.rows("devices"); len(list) != 1 || list[0]["dev_waiting"] != 2.0 || list[0]["dev_amount"] != 2.5 || list[0]["dev_trn_fk"] != 1.0 {
		t.Fatal(list)
	}

	// A closed session, a restart and three days.
	x.token = "di"
	x.do("POST", "/api/actions/shut", `{"id":1,"version":1}`, 200)
	x.suite = open(t, x.o)
	x.token = "di"
	x.send(x.sell(list, "late", 3.66, 5, []any{"T1", 1}), "Booked")
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/7", "", 200), `"sal_late":true`, `"sal_trn_fk":1`)
	x.at = made.AddDate(0, 0, 3).Add(time.Hour)
	x.token = "cy"
	has(t, fmt.Sprint(x.send(x.sell(list, "old", 3.66, 5, []any{"T1", 1}), "Waiting")["reason"]), "too old")
	last := x.count("arrivals")
	x.token = "di"
	x.do("POST", "/api/actions/book", fmt.Sprintf(`{"id":%d,"version":1,"arr_day":"2026-07-17"}`, last), 200)
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/8", "", 200), `"sal_day":"2026-07-17"`)

	// A second server of the same installation knows the signature. One with
	// another key does not.
	if x.o.DatabaseURL == "" {
		again := x.o
		again.File = filepath.Join(t.TempDir(), "other.json")
		b := &stallTest{suite: open(t, again), o: again, at: x.at}
		b.token = "bo"
		b.send(x.sell(list, "far", 3.66, 5, []any{"T1", 1}), "Waiting")
		x.at = made.Add(time.Hour)
		b.at = x.at
		b.send(x.sell(list, "near", 3.66, 5, []any{"T1", 1}), "Booked")
		again.File, again.FileDirectory = filepath.Join(t.TempDir(), "third.json"), t.TempDir()
		c := &stallTest{suite: open(t, again), o: again, at: x.at}
		c.token = "bo"
		c.send(x.sell(list, "near", 3.66, 5, []any{"T1", 1}), "Waiting")
	}
}

// Every company has a till, a session and a cashier with the same numbers. Even
// with one key for all of them a price only counts where it was given.
func TestOfflineCompanies(t *testing.T) {
	x := opensStall(t)
	x.token = "ada"
	x.do("POST", "/api/companies", `{"name":"North"}`, 200)
	x.firm = "/north"
	x.send(x.sell(x.list("bo"), "own", 3.66, 5, []any{"T1", 1}), "Booked")

	var keys []string
	for _, root := range []string{x.o.FileDirectory, filepath.Dir(x.o.File)} {
		filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
			if e == nil && d.Name() == "services.key" && !slices.Contains(keys, path) {
				keys = append(keys, path)
			}
			return nil
		})
	}
	for _, path := range keys {
		if e := os.WriteFile(path, []byte("one key for every company"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if len(keys) == 0 {
		t.Fatal("no key")
	}
	x.firm = ""
	first := x.list("bo")
	x.send(x.sell(first, "here", 3.66, 5, []any{"T1", 1}), "Booked")
	x.firm = "/north"
	has(t, fmt.Sprint(x.send(x.sell(first, "there", 3.66, 5, []any{"T1", 1}), "Waiting")["reason"]), "for this session")
	// Somebody who looked at it can still book it.
	x.token = "di"
	x.do("POST", "/north/api/actions/book", `{"id":2,"version":1}`, 200)
}

// A page that was copied to another tab has the same key for another sale.
// Neither of the two gets lost, and each still counts once.
func TestOfflineTwoSalesWithOneKey(t *testing.T) {
	x := opensStall(t)
	list := x.list("bo")
	first := x.sell(list, "a", 3.66, 5, []any{"T1", 1})
	x.at = x.at.Add(time.Minute)
	other := x.sell(list, "a", 5, 5, []any{"C1", 1})
	x.at = x.at.Add(time.Minute)
	same := x.sell(list, "a", 3.66, 5, []any{"T1", 1})
	x.at = x.at.Add(time.Minute)
	x.send(first, "Booked")
	has(t, fmt.Sprint(x.send(other, "Waiting")["reason"]), "same key")
	x.send(same, "Waiting")
	for range 2 {
		x.send(first, "Booked")
		if out := x.send(other, "Waiting"); out["key"] != other["key"] {
			t.Fatal(out)
		}
		x.send(same, "Waiting")
	}
	if x.count("sales") != 1 || x.count("arrivals") != 3 {
		t.Fatal("a sale is lost or counts twice")
	}
	x.token = "di"
	x.do("POST", "/api/actions/book", `{"id":2,"version":1}`, 200)
	x.do("POST", "/api/actions/book", `{"id":3,"version":1}`, 200)
	x.send(other, "Booked")
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/2", "", 200), `"sal_amount":5`)
	has(t, x.do("GET", "/api/sales/3", "", 200), `"sal_amount":3.66`)
	if x.count("sales") != 3 {
		t.Fatal("a sale is lost or counts twice")
	}
}

// An action can look again at what the record and its lines found before.
func TestLooksAgain(t *testing.T) {
	x := opensStall(t, `"pay":{"Description":"Pay.",`, `"pay":{"Description":"Pay.","Again":["sln_god_fk","sal_dsk_fk"],`)
	x.token = "bo"
	x.do("POST", "/api/sales", `{"sal_dsk_fk":1,"sale_lines":[{"sln_god_fk":1,"sln_count":1,"sln_off":10}],"sale_pays":[{"spm_way_fk":1,"spm_amount":3.3}]}`, 200)
	x.do("POST", "/api/sales", `{"sal_dsk_fk":1,"sale_lines":[{"sln_god_fk":2,"sln_count":1}],"sale_pays":[{"spm_way_fk":1,"spm_amount":5}]}`, 200)
	pay := func(id, status int) string {
		token := x.token
		x.token = "ada"
		version := x.one(fmt.Sprintf("sales/%d", id))["sal_version"]
		x.token = token
		return x.do("POST", "/api/actions/pay", fmt.Sprintf(`{"id":%d,"version":%v,"sal_trn_fk":1}`, id, version), status)
	}
	x.token = "ada"
	x.change("goods/1", "god", `"god_price":4`)
	x.token = "bo"
	has(t, pay(1, 409), "not paid yet")
	x.token = "ada"
	x.change("goods/1", "god", `"god_price":3`)
	x.change("desks/1", "dsk", `"dsk_most":5`)
	x.token = "bo"
	has(t, pay(1, 422), "too high")
	pay(2, 200)
	x.token = "ada"
	x.change("desks/1", "dsk", `"dsk_most":20`)
	x.token = "bo"
	pay(1, 200)
	x.token = "ada"
	has(t, x.do("GET", "/api/sales/1", "", 200), `"sal_amount":2.97`, `"sal_most":20`)
	x.o.Dir = stall(t, `"pay":{"Description":"Pay.",`, `"pay":{"Description":"Pay.","Again":["sln_price"],`)
	x.o.File, x.o.DatabaseURL, x.o.CheckOnly = "", "", true
	if _, e := bk.Open(x.o); e == nil || !strings.Contains(e.Error(), "Again") {
		t.Fatal(e)
	}
}
