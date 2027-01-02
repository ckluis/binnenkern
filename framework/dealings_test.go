package binnenkern_test

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// partners is an application whose companies sell to each other. An order here
// is a purchase there, and the entries of both are added up without it.
func partners(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived = `,"optional":true`, `,"derived":true`
	const maybe = optional + derived
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("firm", "firm_frm", "frm", field("frm_name", "string", ""), field("frm_city", "string", optional)),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_firm", "string", optional+`,"unique":true,"limit":40`), field("cus_city", "string", optional)),
		table("makers", "maker_mak", "mak", field("mak_name", "string", ""), field("mak_firm", "string", optional+`,"unique":true,"limit":40`)),
		table("goods", "good_god", "god", field("god_name", "string", "")),
		table("accounts", "account_lac", "lac", field("lac_name", "string", ""), field("lac_type", "string", `,"enum":["Asset","Debt","Equity","Income","Expense"]`)),
		table("orders", "order_ord", "ord", field("ord_name", "string", ""), field("ord_cus_fk", "integer", ""), field("ord_state", "string", `,"enum":["Draft","Booked","Sent","Cancelled"],"default":"Draft"`), field("ord_answer", "string", `,"enum":["Asked","Agreed","Declined"]`+maybe), field("ord_day", "date", optional), field("ord_word", "string", `,"from":"ord_cus_fk.cus_firm","limit":40`+maybe)),
		table("order_lines", "order_line_orl", "orl", field("orl_ord_fk", "integer", ""), field("orl_position", "integer", ""), field("orl_god_fk", "integer", ""), field("orl_count", "integer", `,"minimum":1`)),
		table("buys", "buy_buy", "buy", field("buy_name", "string", ""), field("buy_mak_fk", "integer", ""), field("buy_state", "string", `,"enum":["Asked","Agreed","Here","Refused"],"default":"Asked"`), field("buy_day", "date", optional), field("buy_ref", "string", optional), field("buy_word", "string", `,"from":"buy_mak_fk.mak_firm","limit":40`+maybe)),
		table("buy_lines", "buy_line_byl", "byl", field("byl_buy_fk", "integer", ""), field("byl_position", "integer", ""), field("byl_god_fk", "integer", ""), field("byl_count", "integer", `,"minimum":1,"maximum":50`)),
		table("entries", "entry_ent", "ent", field("ent_name", "string", ""), field("ent_day", "date", ""), field("ent_word", "string", optional+`,"limit":40`)),
		table("entry_lines", "entry_line_eln", "eln", field("eln_ent_fk", "integer", ""), field("eln_position", "integer", ""), field("eln_lac_fk", "integer", ""), field("eln_debit", "number", `,"unit":"USD","default":0`), field("eln_credit", "number", `,"unit":"USD","default":0`), field("eln_word", "string", `,"follows":"eln_ent_fk.ent_word","limit":40`+maybe)),
		table("stakes", "stake_stk", "stk", field("stk_firm", "string", `,"limit":40`), field("stk_share", "number", ""), field("stk_day", "date", "")),
		table("deals", "deal_dea", "dea", field("dea_firm", "string", `,"limit":40`+derived), field("dea_way", "string", `,"enum":["Sent","Received"]`+derived), field("dea_rule", "string", `,"limit":60`+derived), field("dea_state", "string", `,"enum":["Sending","Waiting","Taken","Done","Declined","Dropped"]`+derived),
			field("dea_record", "string", `,"any":true`+maybe), field("dea_list", "string", `,"limit":60`+maybe), field("dea_their", "integer", maybe), field("dea_title", "string", `,"limit":200`+maybe), field("dea_lines", "string", `,"limit":9000`+maybe), field("dea_why", "string", `,"limit":300`+maybe), field("dea_number", "integer", maybe),
			field("dea_content", "string", `,"limit":90000,"privacy":{"class":"text","subject":"partner","purpose":"operations"}`+maybe), field("dea_usr_from_fk", "integer", maybe), field("dea_usr_by_fk", "integer", maybe), field("dea_day", "date", maybe), field("dea_over", "boolean", derived), field("dea_at", "string", `,"limit":40`+maybe)),
	}, ",") + "]"
	stand := func(offset string) string {
		return `{"Resource":"entry_lines","Date":"eln_ent_fk.ent_day","Until":true` + offset + `,"Sum":"eln_debit","Less":"eln_credit","Groups":["eln_lac_fk"],"NetBy":["eln_lac_fk"]}`
	}
	word := func(field, more string) string {
		return `[{"Field":"` + field + `","Op":"present"}` + more + `]`
	}
	is := func(field, value string) string {
		return `,{"Field":"` + field + `","Op":"eq","Values":["` + value + `"]}`
	}
	app := `{"name":"Partners","home":"/orders","IdentityResource":"users","DefaultUser":1,"Singles":["firm"],"AccountingCurrency":"USD",
	"Companies":{"Resource":"firm","Name":"frm_name","Shared":["users","customers","makers","goods","accounts"],"Start":"company.json","Together":["/sum"],"Several":["cus_firm","ord_answer"],
	 "Partners":{"customers":{"Field":"cus_firm","Values":{"cus_name":"$frm_name","cus_city":"$frm_city"}},"makers":{"Field":"mak_firm","Values":{"mak_name":"$frm_name"}}},
	 "Eliminations":{"Report":"stand","Now":"now","Before":"before","Company":"eln_word","Kind":"lac_type","Income":"Income","Expense":"Expense","Due":11,"Owed":20,"Stock":12,"Cost":50,"Tax":22,"Reclaim":13},
	 "Dealings":{"Resource":"deals","Company":"dea_firm","Way":"dea_way","Rule":"dea_rule","Status":"dea_state","Record":"dea_record","List":"dea_list","Their":"dea_their","Title":"dea_title","Lines":"dea_lines","Why":"dea_why","Number":"dea_number","Content":"dea_content","Person":"dea_usr_from_fk","Taker":"dea_usr_by_fk","Day":"dea_day","Over":"dea_over","At":"dea_at","Rules":{
	  "sold":{"Label":"Purchase for this order","Resource":"orders","When":"booked","With":"$ord_cus_fk","Marks":{"ord_answer":"Asked"},"Declined":{"ord_answer":"Declined"},"Create":{"Create":"buys","Values":{"buy_name":"$ord_name","buy_state":"Asked","buy_mak_fk":"$partner","buy_ref":"$number"},"Lines":[{"Into":"buy_lines","Each":"order_lines","Values":{"byl_god_fk":"$orl_god_fk","byl_count":"$orl_count"}}]}},
	  "agreed":{"Label":"Purchase agreed","Resource":"buys","When":"agreed","With":"$buy_mak_fk","Set":{"ord_answer":"Agreed"}},
	  "sent":{"Label":"Goods here","Resource":"orders","When":"sent","With":"$ord_cus_fk","Do":["take_buy"],"Inputs":{"buy_day":"$ord_day"},"Day":"buy_day","Ask":true},
	  "cancelled":{"Label":"Order cancelled","Resource":"orders","When":"cancelled","With":"$ord_cus_fk","Do":["refuse_buy"],"Ends":true}}}},
	"Lines":{"order_lines":{"Parent":"orders","Link":"orl_ord_fk","Position":"orl_position"},"buy_lines":{"Parent":"buys","Link":"byl_buy_fk","Position":"byl_position"},"entry_lines":{"Parent":"entries","Link":"eln_ent_fk","Position":"eln_position"}},
	"Views":{"orders":{"draft":[{"Field":"ord_state","Op":"eq","Values":["Draft"]}],"ready":[{"Field":"ord_state","Op":"eq","Values":["Booked"]}],"booked":` + word("ord_word", is("ord_state", "Booked")) + `,"sent":` + word("ord_word", is("ord_state", "Sent")) + `,"cancelled":` + word("ord_word", is("ord_state", "Cancelled")) + `},
	 "buys":{"asked":[{"Field":"buy_state","Op":"eq","Values":["Asked"]}],"waiting":[{"Field":"buy_state","Op":"eq","Values":["Agreed"]}],"open":[{"Field":"buy_state","Op":"not","Values":["Here"]}],"agreed":` + word("buy_word", is("buy_state", "Agreed")) + `},
	 "deals":{"decide":[{"Field":"dea_state","Op":"eq","Values":["Waiting"]},{"Field":"dea_way","Op":"eq","Values":["Received"]}]}},
	"Reports":{"stand":{"Description":"Balances.","Metrics":{},"Collections":{"now":` + stand("") + `,"before":` + stand(`,"Offset":-1`) + `}}},
	"Actions":{"book":{"Description":"Book.","Resource":"orders","Scope":"draft","Set":{"ord_state":"Booked"}},"cancel":{"Description":"Cancel.","Resource":"orders","Scope":"ready","Set":{"ord_state":"Cancelled"}},
	 "send":{"Description":"Send.","Resource":"orders","Scope":"ready","Require":{"ord_answer":"Agreed"},"Refusals":{"ord_answer":"The other company has not agreed yet."},"Refusal":"This cannot be sent.","Inputs":["ord_day"],"Set":{"ord_state":"Sent"}},
	 "agree":{"Description":"Agree.","Resource":"buys","Scope":"asked","Set":{"buy_state":"Agreed"}},"take_buy":{"Description":"Take.","Resource":"buys","Scope":"waiting","Inputs":["buy_day"],"Set":{"buy_state":"Here"}},
	 "refuse_buy":{"Description":"Refuse.","Resource":"buys","Scope":"open","Told":true,"Set":{"buy_state":"Refused"}},
	 "take":{"Description":"Take in.","Resource":"deals","Scope":"decide","Inputs":["dea_day"],"Optional":["dea_day"],"Set":{"dea_state":"Taken","dea_usr_by_fk":"$me"}},
	 "decline":{"Description":"Decline.","Resource":"deals","Scope":"decide","Inputs":["dea_why"],"Set":{"dea_state":"Declined","dea_usr_by_fk":"$me"}}},
	"Policies":{"clerk":{"Pages":["orders","buys","sum"],"Shared":["users","orders","buys","customers","makers","goods","deals","accounts","entries"],"Hidden":{"deals":["dea_content"]},"Reports":["stand"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+"\n"+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	accounts := `"accounts":[{"id":10,"version":1,"name":"Bank","type":"Asset"},{"id":11,"version":1,"name":"Customers","type":"Asset"},{"id":12,"version":1,"name":"Goods","type":"Asset"},{"id":13,"version":1,"name":"Tax back","type":"Asset"},{"id":20,"version":1,"name":"Suppliers","type":"Debt"},{"id":22,"version":1,"name":"Tax","type":"Debt"},{"id":30,"version":1,"name":"Capital","type":"Equity"},{"id":40,"version":1,"name":"Sales","type":"Income"},{"id":50,"version":1,"name":"Cost","type":"Expense"},{"id":60,"version":1,"name":"Rent","type":"Expense"}]`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],"firm":[{"id":1,"version":1,"name":"Tools & Co","city":"Boston"}],"goods":[{"id":1,"version":1,"name":"Saw"},{"id":2,"version":1,"name":"Rope"}],"customers":[{"id":1,"version":1,"name":"Harbour","firm":"harbour"},{"id":2,"version":1,"name":"Somebody"}],` + accounts + `}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"company.json":            `{"firm":[{"id":1,"version":1,"name":"New","city":"Oslo"}]}`,
		"pages/orders/index.html": `{{range listFields "orders"}}{{.name}},{{end}}{{range rows "orders"}}<p>{{ord_id}} {{range deals "orders" .ord_id}}[{{.Label}}|{{.Company}}|{{.Status}}|{{.Number}}|{{.Link}}|{{.Why}}]{{end}}</p>{{end}}{{range rows "deals"}}{{with dealing .dea_id}}<i>{{.ID}} {{.Way}} {{.Status}} about {{.About}} here {{.Here}} dated {{.Dated}}{{range .Values}} {{.Name}}={{.Value}}{{end}}{{range .Lines}} {{.Route}}{{range .Rows}} {{.byl_count}}x{{.byl_god_fk}}{{end}}{{end}}</i>{{end}}{{end}}{{range allCompanies}}({{.Word}} {{.Name}} {{.Here}}){{end}}{{companyName "harbour"}}`,
		"pages/buys/index.html":   `buys`,
		"pages/buys/[id].html":    `{{range deals "buys" .buy_id}}{{.Number}}{{end}}`,
		"pages/sum/index.html":    `{{$p := query "period"}}{{$a := across "stand" $p}}{{with between $p}}partial {{.Partial}} any {{.Any}}{{$b := .}}{{range rows "accounts"}} | {{.lac_id}} {{($a.Nets "now" .lac_id).Sum}} {{$b.Less false .lac_id}} {{$b.Less true .lac_id}}{{end}}{{range .Pairs}} ; {{.First.Name}} {{.Second.Name}} {{.Here}} {{.There}} {{.Difference}} {{.Unbooked}} {{.Other}}{{end}} ;{{range .Held}} {{.Account}} {{.First.Name}}>{{.Second.Name}} {{.Here}} {{.There}} {{.Left}};{{end}}{{end}}{{range $a}} {{.Name}} owned {{.Owned}}{{end}}{{with $a.Others ($a.Nets "now" 10 40 50 60)}} others {{.Any}} {{.Each}} {{.Sum}}.{{end}}`} {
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

// associated opens it with a second company.
func associated(t *testing.T, change ...string) (*suite, func(), bk.Options) {
	t.Helper()
	o := bk.Options{Dir: partners(t, change...), DatabaseURL: os.Getenv("BK_COMPANIES_TEST_DATABASE"), HoldSchedules: true, Identities: []bk.Identity{
		{Login: "admin", User: 1, Role: "admin", Secret: "admin"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}, {Login: "both", User: 2, Role: "clerk", Secret: "both", Companies: []string{"first", "harbour"}}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, stop := trade(t, o)
	if strings.Contains(a.do("GET", "/app/orders", "", 200), "ord_answer") {
		t.Error("one company is asked about others")
	}
	a.do("POST", "/api/companies", `{"name":"Harbour","word":"harbour"}`, 200)
	return a, stop, o
}

func TestDealingRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Shared":["users","customers","makers",`, `"Shared":["users","customers",`, "not shared"},
		{`"Field":"cus_firm"`, `"Field":"cus_name"`, "optional and unique"},
		{`"cus_name":"$frm_name"`, `"cus_none":"$frm_name"`, "cus_none"},
		{`"Resource":"deals","Company"`, `"Resource":"goods","Company"`, "for itself"},
		{`"Why":"dea_why"`, `"Why":"dea_none"`, "invalid field"},
		{`"Why":"dea_why"`, `"Why":"dea_day"`, "of its own"},
		{`"enum":["Sent","Received"]`, `"enum":["Sent","Got"]`, "do not fit"},
		{`"When":"booked"`, `"When":"none"`, "When"},
		{`"With":"$ord_cus_fk","Marks"`, `"With":"$ord_name","Marks"`, "With names a link"},
		{`"Set":{"ord_answer":"Agreed"}`, `"Set":{"ord_answer":"None"}`, "ord_answer"},
		{`"Do":["take_buy"]`, `"Do":["none"]`, "cannot run none"},
		{`"Do":["take_buy"]`, `"Do":["agree"]`, "invalid input"},
		{`"Day":"buy_day","Ask"`, `"Day":"buy_name","Ask"`, "Day names"},
		{`"Marks":{"ord_answer":"Asked"}`, `"Marks":{"ord_answer":"Never"}`, "Marks"},
		{`"Values":{"byl_god_fk":"$orl_god_fk"`, `"Values":{"byl_god_fk":"$orl_none"`, "byl_god_fk"},
		{`"Create":"buys","Values"`, `"Create":"goods","Values"`, "for itself"},
		{`"Refusals":{"ord_answer"`, `"Refusals":{"ord_day"`, "Refusals"},
		{`"Refusals":{"ord_answer"`, `"Refusals":{"none"`, "Refusals"},
		{`"Do":["refuse_buy"]`, `"Do":["agree"]`, "refuse_buy"},
		{`"Several":["cus_firm"`, `"Several":["none"`, "Several"},
		{`"Report":"stand"`, `"Report":"none"`, "Report"},
		{`"Company":"eln_word"`, `"Company":"eln_debit"`, "Company"},
		{`"Kind":"lac_type"`, `"Kind":"lac_name"`, "Kind"},
		{`"Income":"Income"`, `"Income":"None"`, "Kind"},
		{`"Tax":22`, `"Tax":20`, "six different"},
		{`"Before":"before"`, `"Before":"now"`, "Offset"},
	} {
		a, e := bk.Open(bk.Options{Dir: partners(t, x[0], x[1])})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestCompaniesDeal(t *testing.T) {
	a, stop, o := associated(t)
	b := &suite{t, a.h, "admin"}
	here := func(path string) map[string]any {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", path, "", 200)), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	is := func(path, field string, want any) {
		t.Helper()
		if got := here(path)[field]; fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s of %s is %v, not %v", field, path, got, want)
		}
	}
	act := func(at, name, route string, id int, more string, status int) string {
		t.Helper()
		x := here(fmt.Sprintf("%s/api/%s/%d", at, route, id))
		version := 0.0
		for k, v := range x {
			if strings.HasSuffix(k, "_version") {
				version = v.(float64)
			}
		}
		return a.do("POST", at+"/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, version, more), status)
	}
	const there = "/harbour"
	order := func(count int) {
		a.do("POST", "/api/orders", fmt.Sprintf(`{"ord_name":"Saws","ord_cus_fk":1,"order_lines":[{"orl_god_fk":1,"orl_count":%d},{"orl_god_fk":2,"orl_count":1}]}`, count), 200)
	}

	// The purchase appears, with a supplier who was not known there yet.
	order(3)
	act("", "book", "orders", 1, "", 200)
	is("/harbour/api/buys/1", "buy_state", "Asked")
	is("/harbour/api/buys/1", "buy_ref", "ORD-1")
	is("/api/makers/1", "mak_firm", "first")
	is("/api/makers/1", "mak_name", "Tools & Co")
	is("/harbour/api/buy_lines/1", "byl_count", 3)
	is("/harbour/api/buy_lines/2", "byl_god_fk", 2)
	is("/api/orders/1", "ord_answer", "Asked")
	page := a.do("GET", "/app/orders", "", 200)
	has(t, page, "ord_answer,", "[Purchase for this order|Harbour|Done|BUY-1|/harbour/buys/1|]", "(first Tools &amp; Co true)(harbour Harbour false)Harbour")

	// A word for the field that stands in the way, and nobody plays the other.
	has(t, act("", "send", "orders", 1, `,"ord_day":"2026-12-01"`, 409), "has not agreed yet")
	has(t, act(there, "refuse_buy", "buys", 1, "", 403), "by itself when the other company does it")
	act(there, "agree", "buys", 1, "", 200)
	is("/api/orders/1", "ord_answer", "Agreed")
	// Neither of them does that a second time.
	for _, path := range []string{"/api/deals", "/harbour/api/deals"} {
		text := a.do("GET", path, "", 200)
		without(t, text, `"dea_state":"Sending"`, `"dea_state":"Taken"`, `"dea_state":"Waiting"`)
		has(t, text, `"dea_rule":"agreed"`, `"dea_state":"Done"`)
	}

	// Somebody there looks at it first, and may choose the day.
	act("", "send", "orders", 1, `,"ord_day":"2026-12-01"`, 200)
	is("/harbour/api/buys/1", "buy_state", "Agreed")
	page = b.do("GET", "/harbour/orders", "", 200)
	has(t, page, "Received Waiting about BUY-1 here  dated true buy_day=2026-12-01")
	id := 0
	for i := 1; i < 9; i++ {
		if strings.Contains(page, fmt.Sprintf("<i>%d Received Waiting", i)) {
			id = i
		}
	}
	act(there, "take", "deals", id, `,"dea_day":"2026-12-03"`, 200)
	is("/harbour/api/buys/1", "buy_day", "2026-12-03")
	is("/harbour/api/buys/1", "buy_state", "Here")

	// Too many for them. It waits, says why, and comes back declined.
	order(60)
	act("", "book", "orders", 2, "", 200)
	page = b.do("GET", "/harbour/orders", "", 200)
	has(t, page, "Received Waiting", "buy_lines 60x1 1x2")
	page = a.do("GET", "/app/orders", "", 200)
	if !strings.Contains(page, "|Waiting||") || !strings.Contains(page, "50") {
		t.Error("the reason is missing: " + page)
	}
	id = 0
	for i := 1; i < 12; i++ {
		if strings.Contains(b.do("GET", "/harbour/orders", "", 200), fmt.Sprintf("<i>%d Received Waiting", i)) {
			id = i
		}
	}
	has(t, act(there, "take", "deals", id, "", 200))
	is(fmt.Sprintf("/harbour/api/deals/%d", id), "dea_state", "Waiting")
	act(there, "decline", "deals", id, `,"dea_why":"Too many"`, 200)
	is("/api/orders/2", "ord_answer", "Declined")
	has(t, a.do("GET", "/app/orders", "", 200), "|Declined||", "Too many]")
	// What was sent names who caused it, and nothing that was never made there.
	deals := func(at string) (out []map[string]any) {
		t.Helper()
		if e := json.Unmarshal([]byte(a.do("GET", at+"/api/deals?limit=50", "", 200)), &out); e != nil {
			t.Fatal(e)
		}
		return
	}
	declined := 0
	for _, at := range []string{"", there} {
		for _, x := range deals(at) {
			if x["dea_usr_from_fk"] != 1.0 {
				t.Errorf("%s deal %v is from %v", at, x["dea_id"], x["dea_usr_from_fk"])
			}
			if x["dea_state"] == "Declined" {
				if declined++; at == "" && (x["dea_their"] != nil || x["dea_list"] != nil) {
					t.Errorf("%s declined deal %v leads to %v %v", at, x["dea_id"], x["dea_list"], x["dea_their"])
				}
			}
		}
	}
	if declined != 2 {
		t.Errorf("%d declined", declined)
	}

	// Cancelled here is refused there, and that ends it.
	order(2)
	act("", "book", "orders", 3, "", 200)
	is("/harbour/api/buys/2", "buy_state", "Asked")
	act("", "cancel", "orders", 3, "", 200)
	is("/harbour/api/buys/2", "buy_state", "Refused")

	// Somebody who is not a company gets nothing.
	a.do("POST", "/api/orders", `{"ord_name":"Rope","ord_cus_fk":2,"order_lines":[{"orl_god_fk":2,"orl_count":1}]}`, 200)
	act("", "book", "orders", 4, "", 200)
	a.do("GET", "/harbour/api/buys/3", "", 404)
	if got := here("/api/orders/4")["ord_answer"]; got != nil {
		t.Error("an answer from nobody:", got)
	}

	// What waits is not visible to a role that may not see it.
	b.token = "both"
	page = b.do("GET", "/app/orders", "", 200)
	has(t, page, "[Goods here|Harbour|Done|BUY-1|/harbour/buys/1|]")
	b.token = "clerk"
	page = b.do("GET", "/app/orders", "", 200)
	has(t, page, "[Goods here|Harbour|Done|BUY-1||]")

	// A company cannot be told twice, and names no company that is not there.
	a.do("POST", "/api/customers", `{"cus_name":"Again","cus_firm":"harbour"}`, 422)
	a.do("POST", "/api/customers", `{"cus_name":"Nobody","cus_firm":"nowhere"}`, 422)

	// It is all still there after a restart.
	stop()
	a, _ = trade(t, o)
	is("/harbour/api/buys/1", "buy_state", "Here")
	is("/api/orders/2", "ord_answer", "Declined")
}

func TestCompaniesTogether(t *testing.T) {
	a, stop, o := associated(t)
	entry := func(at, day, word string, amounts ...float64) {
		t.Helper()
		var lines []string
		for i := 0; i < len(amounts); i += 2 {
			side := "debit"
			if amounts[i+1] < 0 {
				side = "credit"
			}
			lines = append(lines, fmt.Sprintf(`{"eln_lac_fk":%v,"eln_%s":%v}`, amounts[i], side, max(amounts[i+1], -amounts[i+1])))
		}
		a.do("POST", at+"/api/entries", fmt.Sprintf(`{"ent_name":"Entry","ent_day":%q,"ent_word":%s,"entry_lines":[%s]}`, day, cmp.Or(word, "null"), strings.Join(lines, ",")), 200)
	}
	const to, from, there = `"harbour"`, `"first"`, "/harbour"
	// sums reads the page: the sum of an account, what to leave out in all,
	// and what to leave out in the period.
	sums := func(period string) (map[string][3]float64, string) {
		t.Helper()
		page := a.do("GET", "/app/sum?period="+period, "", 200)
		out, total := map[string][3]float64{}, 0.0
		accounts, _, _ := strings.Cut(page, ";")
		for _, part := range strings.Split(accounts, " | ")[1:] {
			var id string
			var x [3]float64
			if _, e := fmt.Sscan(part, &id, &x[0], &x[1], &x[2]); e != nil {
				t.Fatal(e, part)
			}
			out[id] = x
			total += x[1]
		}
		if max(total, -total) > .001 {
			t.Errorf("what is left out in %s does not balance: %v", period, total)
		}
		return out, page
	}
	check := func(period, account string, want float64) {
		t.Helper()
		x, page := sums(period)
		if got := x[account][0] + x[account][1]; max(got-want, want-got) > .005 {
			t.Errorf("account %s through %s: %v instead of %v\n%s", account, period, got, want, page)
		}
	}
	_, page := sums("2026")
	has(t, page, "partial false any false")

	// Ten bought for 60 each. Five go to the other company for 100 and 10% tax,
	// which it can reclaim.
	entry("", "2026-01-05", "", 12, 600, 20, -600)
	entry("", "2026-02-01", to, 11, 550, 40, -500, 22, -50)
	entry("", "2026-02-01", to, 50, 300, 12, -300)
	// On the way: at what they cost, and nothing is earned.
	check("2026-02", "40", 0)
	check("2026-02", "50", 0)
	check("2026-02", "12", 600)
	check("2026-02", "13", 50)
	check("2026-02", "11", 0)
	_, page = sums("2026-02")
	has(t, page, "; Tools &amp; Co Harbour 550 0 550 550 0 ;")
	// There, and still in stock.
	entry(there, "2026-03-02", from, 12, 500, 13, 50, 20, -550)
	check("2026-03", "12", 600)
	check("2026-03", "20", -600)
	check("2026-03", "50", 0)
	_, page = sums("2026-03")
	has(t, page, "; Tools &amp; Co Harbour 550 550 0 0 0 ;")
	// Two are sold for 150 each.
	entry(there, "2026-04-02", "", 10, 300, 40, -300)
	entry(there, "2026-04-02", "", 50, 200, 12, -200)
	check("2026-04", "40", -300)
	check("2026-04", "50", 120)
	check("2026-04", "12", 480)
	// In April itself only the cost of those two changes.
	x, _ := sums("2026-04")
	if x["40"][2] != 0 || x["50"][2] != -80 {
		t.Errorf("April alone: %v %v", x["40"], x["50"])
	}
	if x, _ = sums("2026-02"); x["40"][2] != 500 || x["50"][2] != -300 {
		t.Errorf("February alone: %v %v", x["40"], x["50"])
	}
	// A payment that only one of them has stays open.
	entry("", "2026-05-01", to, 10, 200, 11, -200)
	_, page = sums("2026-05")
	has(t, page, "; Tools &amp; Co Harbour 350 550 -200 0 -200 ;")
	check("2026-05", "20", -800)
	check("2026-05", "12", 480)
	entry(there, "2026-05-01", from, 20, 200, 10, -200)
	check("2026-05", "20", -600)
	// Rent the other way, without tax to reclaim: the tax stays a cost.
	entry(there, "2026-06-01", from, 11, 110, 40, -100, 22, -10)
	entry("", "2026-06-01", to, 60, 110, 20, -110)
	check("2026-06", "60", 10)
	check("2026-06", "40", -300)
	check("2026-06", "50", 120)
	check("2026-06", "11", 0)
	// All dates have no period before them.
	x, _ = sums("all")
	if x["40"][2] != x["40"][1] || x["40"][1] != 600 {
		t.Errorf("all dates: %v", x["40"])
	}
	// Somebody who opens one company gets the figures of that one only.
	a.token = "clerk"
	has(t, a.do("GET", "/app/sum?period=2026", "", 200), "partial true any false")
	a.token = "both"
	has(t, a.do("GET", "/app/sum?period=2026", "", 200), "partial false any true")

	// Goods and a service at once: the service has no part in what goods cost.
	a.token = "admin"
	entry("", "2026-07-01", to, 11, 770, 40, -700, 22, -70)
	entry("", "2026-07-01", to, 50, 300, 12, -300)
	entry(there, "2026-07-01", from, 12, 500, 60, 200, 13, 70, 20, -770)
	check("2026-07", "12", 480)
	check("2026-07", "50", 120)
	check("2026-07", "60", 10)
	check("2026-07", "40", -300)
	// What is on the way in both directions adds up.
	entry("", "2026-08-01", to, 11, 100, 40, -100)
	entry(there, "2026-08-01", from, 11, 40, 40, -40)
	_, page = sums("2026-08")
	has(t, page, "; Tools &amp; Co Harbour 1110 970 140 140 0 ;")
	check("2026-08", "11", 0)

	// Lists that stay in PostgreSQL answer the same from their totals per day.
	if o.DatabaseURL == "" {
		return
	}
	periods, near := []string{"2026-02", "2026-03", "2026-04", "2026-05", "2026-Q2", "2026", "all"}, map[string]string{}
	for _, p := range periods {
		near[p] = a.do("GET", "/app/sum?period="+p, "", 200)
	}
	stop()
	o.KeepRows = -1
	a, _ = trade(t, o)
	for _, p := range periods {
		if far := a.do("GET", "/app/sum?period="+p, "", 200); far != near[p] {
			t.Errorf("%s differs at a distance:\n%s\n%s", p, near[p], far)
		}
	}
	entry(there, "2026-03-20", "", 10, 150, 40, -150)
	entry(there, "2026-03-20", "", 50, 100, 12, -100)
	check("2026-04", "50", 180)
	check("2026-04", "12", 420)
}

// A loss on an exchange rate is one of the group as well, also when it is about
// another company of it.
func TestCompaniesKeepExchangeLosses(t *testing.T) {
	a, _, _ := associated(t, `"Reclaim":13}`, `"Reclaim":13,"Exchange":61}`)
	a.do("POST", "/api/accounts", `{"lac_name":"Exchange","lac_type":"Expense"}`, 200)
	a.do("POST", "/harbour/api/entries", `{"ent_name":"Rate","ent_day":"2026-03-01","ent_word":"first","entry_lines":[{"eln_lac_fk":61,"eln_debit":5},{"eln_lac_fk":20,"eln_credit":5}]}`, 200)
	page := a.do("GET", "/app/sum?period=2026-03", "", 200)
	has(t, page, " | 61 5 0 0 ;")
}

// A server can stop at any moment. What was sent arrives later, and once.
// A rule that only writes a field can end what came before as well, and a line
// takes over what is empty.
func TestAnswerThatEndsADeal(t *testing.T) {
	a, _, _ := associated(t, `"Set":{"ord_answer":"Agreed"}}`, `"Set":{"ord_answer":"Agreed"},"Ends":true}`,
		`{"name":"orl_count"`, `{"name":"orl_size","label":"size","type":"string","description":"A field.","optional":true},{"name":"orl_count"`,
		`{"name":"byl_count"`, `{"name":"byl_size","label":"size","type":"string","description":"A field.","default":"Usual"},{"name":"byl_count"`,
		`"byl_count":"$orl_count"`, `"byl_count":"$orl_count","byl_size":"$orl_size"`)
	a.do("POST", "/api/orders", `{"ord_name":"Saws","ord_cus_fk":1,"order_lines":[{"orl_god_fk":1,"orl_count":3}]}`, 200)
	a.do("POST", "/api/actions/book", `{"id":1,"version":1}`, 200)
	// What was left empty here is what is usual there.
	has(t, a.do("GET", "/harbour/api/buy_lines/1", "", 200), `"byl_size":"Usual"`)
	over := func() any {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", "/api/deals/1", "", 200)), &x); e != nil {
			t.Fatal(e)
		}
		return x["dea_over"]
	}
	if got := over(); got != false {
		t.Errorf("before the answer: %v", got)
	}
	a.do("POST", "/harbour/api/actions/agree", `{"id":1,"version":1}`, 200)
	if got := over(); got != true {
		t.Errorf("after the answer: %v", got)
	}
}

func TestCompaniesDealOnce(t *testing.T) {
	if os.Getenv("BK_COMPANIES_TEST_DATABASE") != "" {
		t.Skip("changes files")
	}
	a, stop, o := associated(t)
	a.do("POST", "/api/orders", `{"ord_name":"Saws","ord_cus_fk":1,"order_lines":[{"orl_god_fk":1,"orl_count":3}]}`, 200)
	stop()
	their := ""
	_ = filepath.WalkDir(filepath.Dir(o.File), func(path string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && strings.Contains(path, "harbour") && strings.HasSuffix(path, ".json") {
			their = path
		}
		return e
	})
	good, e := os.ReadFile(their)
	if e != nil {
		t.Fatal("no file of the other company: ", e)
	}
	write := func(path string, b []byte) {
		t.Helper()
		if e := os.WriteFile(path, b, 0o600); e != nil {
			t.Fatal(e)
		}
	}
	state := func(a *suite, id int) (out string) {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", fmt.Sprintf("/api/deals/%d", id), "", 200)), &x); e != nil {
			t.Fatal(e)
		}
		return fmt.Sprint(x["dea_state"])
	}

	// The other company does not open. Booking here works all the same.
	write(their, []byte("{"))
	a, stop = trade(t, o)
	a.do("POST", "/api/actions/book", `{"id":1,"version":1}`, 200)
	if got := state(a, 1); got != "Sending" {
		t.Errorf("sent to a company that is closed: %s", got)
	}
	stop()
	unsent, e := os.ReadFile(o.File)
	if e != nil {
		t.Fatal(e)
	}
	write(their, good)
	arrived := func() {
		t.Helper()
		a, stop = trade(t, o)
		for range 100 {
			if a.do("GET", "/app/orders", "", 200); state(a, 1) == "Done" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if got := state(a, 1); got != "Done" {
			t.Errorf("it is %s", got)
		}
		has(t, a.do("GET", "/harbour/api/buys/1", "", 200), `"buy_ref":"ORD-1"`)
		a.do("GET", "/harbour/api/buys/2", "", 404)
		stop()
	}
	arrived()
	// The answer was lost, so the first company sends it again.
	write(o.File, unsent)
	arrived()
}

// Somebody asks for addresses that are no company while one is added.
func TestStrayAddressWhileACompanyIsAdded(t *testing.T) {
	a, _, _ := associated(t)
	ask := func(method, path, body string) int {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer admin")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w.Code
	}
	var over atomic.Bool
	defer over.Store(true)
	go func() {
		for n := 0; !over.Load(); n++ {
			ask("GET", fmt.Sprintf("/stray%d/orders", n), "")
		}
	}()
	time.Sleep(20 * time.Millisecond)
	for i := range 5 {
		done := make(chan int, 1)
		go func() { done <- ask("POST", "/api/companies", fmt.Sprintf(`{"name":"Port %d","word":"port%d"}`, i, i)) }()
		select {
		case code := <-done:
			if code != 200 {
				t.Fatal(i, code)
			}
			if code = ask("GET", fmt.Sprintf("/port%d/api/orders", i), ""); code != 200 {
				t.Fatal("not there right away:", i, code)
			}
		case <-time.After(time.Minute):
			// Closing would wait for the same lock.
			panic(fmt.Sprintf("company %d is not added, and nobody gets an answer", i))
		}
	}
}

// A company that cannot save gets nothing, and holds up no other one.
func TestCompaniesDealAroundABrokenOne(t *testing.T) {
	if os.Getenv("BK_COMPANIES_TEST_DATABASE") != "" {
		t.Skip("changes files")
	}
	a, _, o := associated(t)
	a.do("POST", "/api/companies", `{"name":"Quay","word":"quay"}`, 200)
	a.do("PATCH", "/api/customers/2", `{"cus_version":1,"cus_firm":"quay"}`, 200)
	their := ""
	_ = filepath.WalkDir(filepath.Dir(o.File), func(path string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && strings.Contains(path, "harbour") && strings.HasSuffix(path, ".json") {
			their = path
		}
		return e
	})
	if their == "" {
		t.Fatal("no file of the other company")
	}
	for i := range 6 {
		a.do("POST", "/api/orders", fmt.Sprintf(`{"ord_name":"Saws","ord_cus_fk":%d,"order_lines":[{"orl_god_fk":1,"orl_count":3}]}`, i%2+1), 200)
	}
	// Both are open, so that it can only no longer save.
	a.do("GET", "/harbour/api/buys", "", 200)
	a.do("GET", "/quay/api/buys", "", 200)
	// Nothing can take the place of a folder that is not empty.
	if e := errors.Join(os.Rename(their, their+".kept"), os.MkdirAll(filepath.Join(their, "x"), 0o700)); e != nil {
		t.Fatal(e)
	}
	for i := range 6 {
		a.do("POST", "/api/actions/book", fmt.Sprintf(`{"id":%d,"version":1}`, i+1), 200)
	}
	got := func(firm string) int {
		return strings.Count(a.do("GET", "/"+firm+"/api/buys", "", 200), `"buy_id"`)
	}
	for range 1500 {
		if got("quay") == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got("quay") != 3 {
		t.Fatal(got("quay"), " arrived")
	}
	if e := errors.Join(os.RemoveAll(their), os.Rename(their+".kept", their)); e != nil {
		t.Fatal(e)
	}
	for range 1500 {
		if got("harbour") == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got("quay") != 3 || got("harbour") != 3 {
		t.Fatal(got("quay"), " and ", got("harbour"), " arrived in the end")
	}
}

// A company that does not open now says so, and is not one that nobody knows.
func TestCompaniesThatDoNotOpenYet(t *testing.T) {
	if os.Getenv("BK_COMPANIES_TEST_DATABASE") != "" {
		t.Skip("changes files")
	}
	a, _, o := associated(t)
	a.do("POST", "/api/companies", `{"name":"Quay","word":"quay"}`, 200)
	their := ""
	_ = filepath.WalkDir(filepath.Dir(o.File), func(path string, d os.DirEntry, e error) error {
		if e == nil && !d.IsDir() && strings.HasSuffix(path, "quay.json") {
			their = path
		}
		return e
	})
	if their == "" {
		t.Fatal("no file of the new company")
	}
	if e := errors.Join(os.Rename(their, their+".kept"), os.Mkdir(their, 0o700)); e != nil {
		t.Fatal(e)
	}
	for range 3 {
		if s := a.do("GET", "/quay/api/buys", "", 503); !strings.Contains(s, "Try again in a moment") {
			t.Fatal(s)
		}
	}
	a.do("GET", "/key/api/buys", "", 404)
	if e := errors.Join(os.Remove(their), os.Rename(their+".kept", their)); e != nil {
		t.Fatal(e)
	}
	time.Sleep(10 * time.Second)
	a.do("GET", "/quay/api/buys", "", 200)
}
