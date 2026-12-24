package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// trading is an application with price lists, credit limits, requests to
// several suppliers and approval limits. Changes come in pairs of old and new text.
func trading(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived, usd = `,"optional":true`, `,"derived":true,"optional":true`, `,"unit":"USD"`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("lists", "list_lst", "lst", field("lst_name", "string", "")),
		table("kinds", "kind_knd", "knd", field("knd_name", "string", "")),
		table("goods", "good_god", "god", field("god_name", "string", ""), field("god_knd_fk", "integer", optional), field("god_price", "number", usd)),
		table("prices", "price_pri", "pri", field("pri_lst_fk", "integer", ""), field("pri_god_fk", "integer", optional), field("pri_knd_fk", "integer", optional), field("pri_least", "number", `,"default":0`), field("pri_price", "number", usd+optional), field("pri_off", "number", optional), field("pri_from", "date", ""), field("pri_until", "date", optional)),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_lst_fk", "integer", optional), field("cus_limit", "number", usd+optional), field("cus_used", "number", `,"formula":"sum(ord_amount, booked)"`+usd),
			field("cus_excess", "number", `,"formula":"max(cus_used - cus_limit, 0) * given(cus_limit)"`+usd)),
		table("orders", "order_ord", "ord", field("ord_name", "string", ""), field("ord_cus_fk", "integer", ""), field("ord_lst_fk", "integer", `,"from":"ord_cus_fk.cus_lst_fk"`+optional), field("ord_day", "date", `,"default":"$today"`), field("ord_status", "string", `,"enum":["Draft","Booked","Shipped"],"default":"Draft"`),
			field("ord_amount", "number", `,"formula":"sum(oln_amount)"`+usd), field("ord_over", "number", `,"follows":"ord_cus_fk.cus_excess","while":"booked"`+usd+derived), field("ord_held", "number", `,"formula":"ord_over"`+usd)),
		table("order_lines", "order_line_oln", "oln", field("oln_ord_fk", "integer", ""), field("oln_position", "integer", ""), field("oln_god_fk", "integer", optional), field("oln_knd_fk", "integer", `,"from":"oln_god_fk.god_knd_fk"`+derived), field("oln_lst_fk", "integer", `,"from":"oln_ord_fk.ord_lst_fk"`+derived), field("oln_day", "date", `,"from":"oln_ord_fk.ord_day"`+derived), field("oln_count", "number", ""),
			field("oln_pri_fk", "integer", `,"infer":{"match":{"pri_lst_fk":"oln_lst_fk","pri_god_fk":"oln_god_fk","pri_knd_fk":"oln_knd_fk"},"wide":["pri_god_fk","pri_knd_fk"],"upto":{"pri_least":"oln_count"},"latest":{"pri_from":"oln_day"},"until":{"pri_until":"oln_day"},"always":true,"look":true}`+derived),
			field("oln_price", "number", `,"from":"oln_pri_fk.pri_price, oln_god_fk.god_price"`+usd), field("oln_off", "number", `,"default":0,"from":"oln_pri_fk.pri_off"`), field("oln_amount", "number", `,"formula":"oln_count * oln_price * (100 - oln_off) / 100"`+usd)),
		table("tags", "tag_tag", "tag", field("tag_god_fk", "integer", ""), field("tag_lst_fk", "integer", ""), field("tag_pri_fk", "integer", `,"infer":{"match":{"pri_lst_fk":"tag_lst_fk","pri_god_fk":"tag_god_fk"},"latest":{"pri_from":"$today"},"until":{"pri_until":"$today"},"always":true,"look":true}`+derived), field("tag_price", "number", `,"default":0,"derived":true,"from":"tag_pri_fk.pri_price"`+usd)),
		table("firms", "firm_frm", "frm", field("frm_name", "string", "")),
		table("asks", "ask_ask", "ask", field("ask_name", "string", ""), field("ask_status", "string", `,"enum":["Draft","Sent"],"default":"Draft"`)),
		table("ask_lines", "ask_line_akl", "akl", field("akl_ask_fk", "integer", ""), field("akl_position", "integer", ""), field("akl_god_fk", "integer", ""), field("akl_count", "number", "")),
		table("ask_firms", "ask_firm_akf", "akf", field("akf_ask_fk", "integer", ""), field("akf_position", "integer", ""), field("akf_frm_fk", "integer", "")),
		table("offers", "offer_ofr", "ofr", field("ofr_name", "string", ""), field("ofr_ask_fk", "integer", ""), field("ofr_frm_fk", "integer", ""), field("ofr_extra", "number", `,"default":0`+usd)),
		table("offer_lines", "offer_line_ofl", "ofl", field("ofl_ofr_fk", "integer", ""), field("ofl_position", "integer", ""), field("ofl_god_fk", "integer", ""), field("ofl_count", "number", ""), field("ofl_price", "number", `,"default":0`+usd)),
		table("buys", "buy_buy", "buy", field("buy_name", "string", ""), field("buy_usr_fk", "integer", `,"default":"$me"`), field("buy_status", "string", `,"enum":["Asked","Approved"],"default":"Asked"`), field("buy_amount", "number", `,"formula":"sum(byl_amount)"`+usd)),
		table("buy_lines", "buy_line_byl", "byl", field("byl_buy_fk", "integer", ""), field("byl_position", "integer", ""), field("byl_name", "string", optional), field("byl_ofl_fk", "integer", optional), field("byl_god_fk", "integer", optional), field("byl_count", "number", ""), field("byl_price", "number", usd), field("byl_amount", "number", `,"formula":"byl_count * byl_price"`+usd)),
		table("limits", "limit_lim", "lim", field("lim_for", "string", `,"enum":["Buying","Travel"],"default":"Buying"`), field("lim_role", "string", `,"enum":["Buyer","Chief"]`+optional), field("lim_usr_fk", "integer", optional), field("lim_most", "number", usd+optional)),
	}, ",") + "]"
	line := func(parent, link, position string, least int) string {
		return fmt.Sprintf(`{"Parent":%q,"Link":%q,"Position":%q,"Minimum":%d}`, parent, link, position, least)
	}
	app := `{"name":"Trading","home":"/orders","IdentityResource":"users","DefaultUser":1,
	"Lines":{"order_lines":` + line("orders", "oln_ord_fk", "oln_position", 1) + `,"ask_lines":` + line("asks", "akl_ask_fk", "akl_position", 1) + `,"ask_firms":` + line("asks", "akf_ask_fk", "akf_position", 1) + `,"offer_lines":` + line("offers", "ofl_ofr_fk", "ofl_position", 1) + `,"buy_lines":` + line("buys", "byl_buy_fk", "byl_position", 1) + `},
	"Views":{"orders":{"booked":[{"Field":"ord_status","Op":"eq","Values":["Booked"]}],"free":[{"Field":"ord_status","Op":"eq","Values":["Booked"]},{"Field":"ord_held","Op":"eq","Values":["0"]}]}},
	"Actions":{
		"book":{"Description":"Book it.","Resource":"orders","Require":{"ord_status":"Draft"},"Set":{"ord_status":"Booked"}},
		"ship":{"Description":"Ship it.","Resource":"orders","Scope":"free","Refusal":"This customer owes too much.","Set":{"ord_status":"Shipped"}},
		"send":{"Description":"Ask every firm.","Resource":"asks","Require":{"ask_status":"Draft"},"Set":{"ask_status":"Sent"}},
		"take":{"Description":"Buy at these prices.","Resource":"offers","Creates":{"Create":"buys","Values":{"buy_name":"$ofr_name"},"Lines":[
			{"Into":"buy_lines","Each":"offer_lines","Inputs":["byl_count"],"Nonzero":"byl_count","Values":{"byl_ofl_fk":"$ofl_id","byl_god_fk":"$ofl_god_fk","byl_count":"$ofl_count","byl_price":"$ofl_price"}},
			{"Into":"buy_lines","Nonzero":"byl_price","Values":{"byl_name":"Shipping","byl_count":1,"byl_price":"$ofr_extra"}}]}},
		"approve":{"Description":"Approve it.","Resource":"buys","Require":{"buy_status":"Asked"},"Set":{"buy_status":"Approved"},"DifferentFrom":"buy_usr_fk","Limit":{"Resource":"limits","Match":{"lim_for":"Buying"},"Role":"lim_role","Person":"lim_usr_fk","Most":"lim_most","Amount":"buy_amount"}}},
	"Workflows":{"ask_firms":{"Resource":"asks","On":"send","Steps":[{"Create":{"Create":"offers","Each":"ask_firms","Values":{"ofr_name":"$ask_name","ofr_ask_fk":"$ask_id","ofr_frm_fk":"$akf_frm_fk"},
		"Lines":[{"Into":"offer_lines","Each":"ask_lines","Values":{"ofl_god_fk":"$akl_god_fk","ofl_count":"$akl_count"}}]}}]}},
	"Everyone":{"Shared":["users","buys","limits"],"Create":["buys"],"Actions":["approve"],"Pages":["buys"]},
	"Policies":{"buyer":{"Home":"buys","Pages":["buys"]},"chief":{"Home":"buys","Pages":["buys"]},"helper":{"Home":"buys","Pages":["buys"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Bo"},{"id":3,"version":1,"name":"Cy"},{"id":4,"version":1,"name":"Di"}],
	"lists":[{"id":1,"version":1,"name":"Dealers"},{"id":2,"version":1,"name":"Harbor"}],"kinds":[{"id":1,"version":1,"name":"Tools"}],
	"goods":[{"id":1,"version":1,"name":"Saw","knd_fk":1,"price":100},{"id":2,"version":1,"name":"Drill","knd_fk":1,"price":200},{"id":3,"version":1,"name":"Rope","price":10}],
	"prices":[
		{"id":1,"version":1,"lst_fk":1,"god_fk":1,"least":0,"price":90,"from":"2026-01-01"},
		{"id":2,"version":1,"lst_fk":1,"god_fk":1,"least":10,"price":80,"from":"2026-01-01"},
		{"id":3,"version":1,"lst_fk":1,"god_fk":1,"least":100,"price":70,"from":"2026-01-01"},
		{"id":4,"version":1,"lst_fk":1,"knd_fk":1,"least":5,"off":20,"from":"2026-01-01"},
		{"id":5,"version":1,"lst_fk":1,"least":0,"off":5,"from":"2026-01-01"},
		{"id":6,"version":1,"lst_fk":2,"god_fk":3,"least":0,"price":8,"from":"2026-01-01","until":"2026-06-30"},
		{"id":7,"version":1,"lst_fk":2,"god_fk":3,"least":0,"price":9,"from":"2026-08-01"}],
	"customers":[{"id":1,"version":1,"name":"Dealer","lst_fk":1},{"id":2,"version":1,"name":"Harbor","lst_fk":2,"limit":1000},{"id":3,"version":1,"name":"Walk in"},{"id":4,"version":1,"name":"Cash only","limit":0}],
	"firms":[{"id":1,"version":1,"name":"North"},{"id":2,"version":1,"name":"South"}],
	"limits":[{"id":1,"version":1,"for":"Buying","role":"Buyer","most":500},{"id":2,"version":1,"for":"Buying","role":"Chief"},{"id":3,"version":1,"for":"Travel","most":9000}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"pages/buys/index.html":   `{{range rows "buys"}}<p>{{.buy_id}}:{{range deciders "approve" .buy_id}} {{.Name}}{{if .Mine}}*{{end}}{{if .Person}}!{{end}}={{.Most}}{{end}}</p>{{end}}`,
		"pages/orders/index.html": `<p>{{sourceOf (field "oln_price")}}</p>{{template "reference" (reference "orders" (field "ord_lst_fk") nil false)}}`} {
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

// bazaar opens the application for four people in memory or on PostgreSQL.
func bazaar(t *testing.T, change ...string) (*suite, bk.Options) {
	t.Helper()
	o := bk.Options{Dir: trading(t, change...), DatabaseURL: os.Getenv("BK_PRICES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	for i, role := range []string{"admin", "buyer", "chief", "helper"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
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
	a := open(t, o)
	a.token = "admin"
	return a, o
}

func (a *suite) one(path string) map[string]any {
	a.t.Helper()
	var x map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/"+path)), &x); e != nil {
		a.t.Fatal(e)
	}
	return x
}

func (a *suite) made(route, prefix, body string) int {
	a.t.Helper()
	var x map[string]any
	if e := json.Unmarshal([]byte(a.do("POST", "/api/"+route, body, 200)), &x); e != nil {
		a.t.Fatal(e)
	}
	return int(x[prefix+"_id"].(float64))
}

func TestTradingRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"upto":{"pri_least":"oln_count"}`, `"upto":{"pri_until":"oln_count"}`, "inference"},
		{`"upto":{"pri_least":"oln_count"}`, `"upto":{"pri_price":"oln_count"}`, "inference"},
		{`"upto":{"pri_least":"oln_count"}`, `"upto":{"pri_least":"oln_amount"}`, "inference"},
		{`"until":{"pri_until":"oln_day"}`, `"until":{"pri_from":"oln_day"}`, "inference"},
		{`"until":{"pri_until":"oln_day"}`, `"until":{"pri_until":"oln_count"}`, "inference"},
		{`"until":{"pri_until":"oln_day"}`, `"until":{"pri_least":"$today"}`, "inference"},
		{`"until":{"pri_until":"$today"}`, `"until":{"pri_from":"$today"}`, "inference"},
		{`"latest":{"pri_from":"$today"}`, `"latest":{"pri_least":"$today"}`, "inference"},
		{`"wide":["pri_god_fk","pri_knd_fk"]`, `"wide":["pri_god_fk","pri_god_fk"]`, "inference"},
		{`"wide":["pri_god_fk","pri_knd_fk"]`, `"wide":["pri_lst_fk"]`, "inference"},
		{`"wide":["pri_god_fk","pri_knd_fk"]`, `"wide":["pri_off"]`, "inference"},
		{`"wide":["pri_god_fk","pri_knd_fk"]`, `"wide":["pri_lst_fk","pri_god_fk","pri_knd_fk"]`, "inference"},
		{`"always":true,"look":true`, `"always":true`, "inference"},
		{`"while":"booked"`, `"while":"nowhere"`, "unknown view nowhere"},
		{`"formula":"ord_over"`, `"formula":"ord_amount","while":"booked"`, "unknown view booked"},
		{`"follows":"ord_cus_fk.cus_excess","while":"booked"`, `"follows":"ord_cus_fk.cus_excess","keep":true`, "needs a view that ends it"},
		// The amount of an order cannot count what the customer owes for it.
		{`"formula":"sum(oln_amount)"`, `"formula":"sum(oln_amount) + ord_over"`, "depends on it"},
		{`"Inputs":["byl_count"],"Nonzero":"byl_count",`, `"Merge":true,"Inputs":["byl_count"],"Nonzero":"byl_count",`, "take"},
		{`"Each":"ask_lines","Values"`, `"Each":"ask_lines","Inputs":["ofl_count"],"Values"`, "invalid workflow"},
		{`"Limit":{"Resource":"limits"`, `"Limit":{"Resource":"nowhere"`, "a resource with limits"},
		{`"Limit":{"Resource":"limits"`, `"Limit":{"Resource":"buy_lines"`, "a resource with limits"},
		{`"Amount":"buy_amount"`, `"Amount":"buy_name"`, "an amount on buys"},
		{`"Amount":"buy_amount"`, `"Amount":"buy_usr_fk"`, "an amount on buys"},
		{`"Most":"lim_most"`, `"Most":"lim_usr_fk"`, "an optional number"},
		{`"Most":"lim_most"`, `"Most":"lim_role"`, "an optional number"},
		{`"unit":"USD","optional":true}]}]`, `"unit":"USD","default":5}]}]`, "an optional number"},
		{`"Role":"lim_role","Person":"lim_usr_fk",`, ``, "a role or a person"},
		{`"Role":"lim_role"`, `"Role":"lim_for"`, "a field that lists roles"},
		{`"Role":"lim_role"`, `"Role":"lim_most"`, "a field that lists roles"},
		{`["Buyer","Chief"]`, `["Buyer","Chief","Boss"]`, "a field that lists roles"},
		{`"Person":"lim_usr_fk"`, `"Person":"lim_most"`, "a link to a user"},
		{`"Match":{"lim_for":"Buying"}`, `"Match":{"lim_for":"Selling"}`, "a value for lim_for"},
		{`"Match":{"lim_for":"Buying"}`, `"Match":{"lim_what":"Buying"}`, "a value for lim_what"},
	} {
		a, e := bk.Open(bk.Options{Dir: trading(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PRICES_TEST_DATABASE to repeat these tests on an empty PostgreSQL database.
func TestPrices(t *testing.T) {
	a, _ := bazaar(t)
	line := func(customer int, more, good, count string) map[string]any {
		t.Helper()
		id := a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"P","ord_cus_fk":%d%s,"order_lines":[{"oln_god_fk":%s,"oln_count":%s}]}`, customer, more, good, count))
		return a.one(fmt.Sprint("orders/", id))["order_lines"].([]any)[0].(map[string]any)
	}
	costs := func(x map[string]any, list any, price, off float64) {
		t.Helper()
		if x["oln_pri_fk"] != list || x["oln_price"] != price || x["oln_off"] != off {
			t.Fatalf("price %v, %v less %v%%, wanted %v, %v less %v%%", x["oln_pri_fk"], x["oln_price"], x["oln_off"], list, price, off)
		}
	}
	// The highest quantity that the line reaches counts, up to the last digit.
	costs(line(1, "", "1", "9.99"), 1.0, 90, 0)
	costs(line(1, "", "1", "10"), 2.0, 80, 0)
	costs(line(1, "", "1", "100"), 3.0, 70, 0)
	// One for the product, then one for its kind, then one for everything.
	costs(line(1, "", "2", "5"), 4.0, 200, 20)
	costs(line(1, "", "2", "4"), 5.0, 200, 5)
	costs(line(1, "", "3", "4"), 5.0, 10, 5)
	// A line about nothing in the list has no price from it.
	x := a.made("orders", "ord", `{"ord_name":"Typed","ord_cus_fk":1,"order_lines":[{"oln_count":1,"oln_price":3}]}`)
	costs(a.one(fmt.Sprint("orders/", x))["order_lines"].([]any)[0].(map[string]any), nil, 3, 0)
	costs(line(3, "", "1", "100"), nil, 100, 0)
	// The first and the last day belong to it, the days between do not.
	costs(line(2, `,"ord_day":"2025-12-31"`, "3", "1"), nil, 10, 0)
	costs(line(2, `,"ord_day":"2026-01-01"`, "3", "1"), 6.0, 8, 0)
	costs(line(2, `,"ord_day":"2026-06-30"`, "3", "1"), 6.0, 8, 0)
	costs(line(2, `,"ord_day":"2026-07-01"`, "3", "1"), nil, 10, 0)
	costs(line(2, `,"ord_day":"2026-08-01"`, "3", "1"), 7.0, 9, 0)
	// $today is the day of the server, not one of the record.
	has(t, a.do("POST", "/api/tags", `{"tag_god_fk":3,"tag_lst_fk":2}`, 200), `"tag_price":0`)
	a.do("POST", "/api/prices", `{"pri_lst_fk":2,"pri_god_fk":3,"pri_price":6,"pri_from":"2026-07-15","pri_until":"2026-07-15"}`, 200)
	has(t, a.do("POST", "/api/tags", `{"tag_god_fk":3,"tag_lst_fk":2}`, 200), `"tag_price":6`)
}

func TestLinePrices(t *testing.T) {
	a, _ := bazaar(t)
	id := a.made("orders", "ord", `{"ord_name":"P","ord_cus_fk":1,"order_lines":[{"oln_god_fk":1,"oln_count":1},{"oln_god_fk":1,"oln_count":1,"oln_price":85}]}`)
	lines := func(more string) []any {
		t.Helper()
		doc := a.one(fmt.Sprint("orders/", id))
		a.do("PATCH", fmt.Sprint("/api/orders/", id), fmt.Sprintf(`{"ord_version":%v%s}`, doc["ord_version"], more), 200)
		return a.one(fmt.Sprint("orders/", id))["order_lines"].([]any)
	}
	price := func(x any, want float64) {
		t.Helper()
		if got := x.(map[string]any)["oln_price"]; got != want {
			t.Fatalf("price %v, wanted %v", got, want)
		}
	}
	first := lines("")
	key := func(i int) any { return first[i].(map[string]any)["oln_id"] }
	// A higher quantity brings its price, and a price that somebody typed stays.
	next := lines(fmt.Sprintf(`,"order_lines":[{"oln_id":%v,"oln_count":10},{"oln_id":%v,"oln_count":10}]`, key(0), key(1)))
	price(next[0], 80)
	price(next[1], 85)
	// Back again, the first price returns.
	next = lines(fmt.Sprintf(`,"order_lines":[{"oln_id":%v,"oln_count":2},{"oln_id":%v,"oln_count":2}]`, key(0), key(1)))
	price(next[0], 90)
	price(next[1], 85)
	// Another product brings its own price, whatever was typed before.
	next = lines(fmt.Sprintf(`,"order_lines":[{"oln_id":%v,"oln_count":2},{"oln_id":%v,"oln_god_fk":3}]`, key(0), key(1)))
	price(next[1], 10)
	// The document without its list goes back to the usual prices.
	next = lines(`,"ord_lst_fk":null`)
	price(next[0], 100)

	// A form knows what brings another value: the product replaces the price, the
	// quantity and the document only one that nobody typed.
	has(t, a.get("/app/orders"), "<p>?oln_god_fk ?.god_knd_fk ?oln_ord_fk ?.ord_lst_fk ?.ord_day ?oln_count oln_god_fk .god_price</p>", `name="ord_lst_fk" aria-label="lst" data-from="ord_cus_fk .cus_lst_fk"`)
	// The page shows what a line would cost on its own beside what was typed.
	form := url.Values{"_resource": {"orders"}, "ord_name": {"P"}, "ord_cus_fk": {"1"}, "order_lines": {""}, "order_lines[0][oln_god_fk]": {"1"}, "order_lines[0][oln_count]": {"10"}, "order_lines[0][oln_price]": {"75"}}
	r := a.calculated(form)
	has(t, r, `"oln_price":{"input":"75.00","text":"$75.00","usual":{"input":"80.00","text":"$80.00"}}`, `"oln_off":{"input":"0","text":"0","usual"`)
	if strings.Contains(r, `"oln_count":{"input":"10","text":"10","usual"`) {
		t.Fatal("a quantity has no usual value")
	}
}

func TestCreditHolds(t *testing.T) {
	a, _ := bazaar(t)
	order := func(customer int, amount string) int {
		t.Helper()
		id := a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"P","ord_cus_fk":%d,"order_lines":[{"oln_count":1,"oln_price":%s}]}`, customer, amount))
		a.do("POST", "/api/actions/book", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
		return id
	}
	held := func(id int, want any) {
		t.Helper()
		if x := a.one(fmt.Sprint("orders/", id)); x["ord_over"] != want {
			t.Fatalf("order %d is over by %v, wanted %v", id, x["ord_over"], want)
		}
	}
	ship := func(id, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/ship", fmt.Sprintf(`{"id":%d,"version":%v}`, id, a.one(fmt.Sprint("orders/", id))["ord_version"]), status)
	}
	one := order(2, "1000")
	held(one, 0.0)
	// A second order holds both, in the same commit, and the refusal says why.
	two := order(2, "0.01")
	held(one, 0.01)
	held(two, 0.01)
	has(t, ship(one, 409), "This customer owes too much.")
	// Someone else's old version is still an ordinary conflict.
	if r := a.do("POST", "/api/actions/ship", fmt.Sprintf(`{"id":%d,"version":1}`, one), 409); strings.Contains(r, "owes too much") {
		t.Fatal(r)
	}
	// A higher limit lifts the hold without touching the orders.
	x := a.one("customers/2")
	a.do("PATCH", "/api/customers/2", fmt.Sprintf(`{"cus_version":%v,"cus_limit":2000}`, x["cus_version"]), 200)
	held(two, 0.0)
	ship(two, 200)
	// Outside the view there is no value at all.
	held(two, nil)
	// Zero is a limit, and no limit is not.
	held(order(4, "5"), 5.0)
	held(order(3, "999999"), 0.0)
}

// TestKeptValues follows a value until the order ships, and leaves the last one.
func TestKeptValues(t *testing.T) {
	a, _ := bazaar(t, `"while":"booked"`, `"while":"booked","keep":true`, `"Scope":"free","Refusal":"This customer owes too much.",`, "")
	id := a.made("orders", "ord", `{"ord_name":"P","ord_cus_fk":2,"order_lines":[{"oln_count":1,"oln_price":1500}]}`)
	over := func(id int, want any) {
		t.Helper()
		if x := a.one(fmt.Sprint("orders/", id)); x["ord_over"] != want {
			t.Fatalf("over by %v, wanted %v", x["ord_over"], want)
		}
	}
	over(id, nil)
	act := func(name string) {
		t.Helper()
		a.do("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v}`, id, a.one(fmt.Sprint("orders/", id))["ord_version"]), 200)
	}
	act("book")
	over(id, 500.0)
	limit := func(n int) {
		t.Helper()
		a.do("PATCH", "/api/customers/2", fmt.Sprintf(`{"cus_version":%v,"cus_limit":%d}`, a.one("customers/2")["cus_version"], n), 200)
	}
	limit(1400)
	over(id, 100.0)
	act("ship")
	over(id, 100.0)
	limit(100)
	over(id, 100.0)
}

func TestAskSuppliers(t *testing.T) {
	a, _ := bazaar(t)
	a.made("asks", "ask", `{"ask_name":"Winter","ask_lines":[{"akl_god_fk":1,"akl_count":3},{"akl_god_fk":3,"akl_count":7}],"ask_firms":[{"akf_frm_fk":1},{"akf_frm_fk":2}]}`)
	a.do("POST", "/api/actions/send", `{"id":1,"version":1}`, 200)
	for i := 1; i <= 2; i++ {
		x := a.one(fmt.Sprint("offers/", i))
		lines := x["offer_lines"].([]any)
		if x["ofr_frm_fk"] != float64(i) || x["ofr_ask_fk"] != 1.0 || len(lines) != 2 || lines[1].(map[string]any)["ofl_count"] != 7.0 {
			t.Fatalf("offer %d: %v", i, x)
		}
	}
	a.do("GET", "/api/offers/3", "", 404)
	key := func(i int) any { return a.one("offers/1")["offer_lines"].([]any)[i].(map[string]any)["ofl_id"] }
	a.do("PATCH", "/api/offers/1", fmt.Sprintf(`{"ofr_version":1,"ofr_extra":12,"offer_lines":[{"ofl_id":%v,"ofl_price":50},{"ofl_id":%v,"ofl_price":4}]}`, key(0), key(1)), 200)
	// The shipping cost goes along with the lines that somebody chose.
	a.do("POST", "/api/actions/take", fmt.Sprintf(`{"id":1,"version":2,"buy_lines":[{"byl_ofl_fk":%v,"byl_count":2}]}`, key(0)), 200)
	x := a.one("buys/1")
	if lines := x["buy_lines"].([]any); x["buy_amount"] != 112.0 || len(lines) != 2 || lines[1].(map[string]any)["byl_name"] != "Shipping" {
		t.Fatalf("%v", x)
	}
	// It never becomes a document of its own.
	a.do("POST", "/api/actions/take", fmt.Sprintf(`{"id":1,"version":%v,"buy_lines":[{"byl_ofl_fk":%v,"byl_count":0}]}`, a.one("offers/1")["ofr_version"], key(0)), 422)
	a.do("GET", "/api/buys/2", "", 404)
	// Without shipping there is no line for it.
	a.do("POST", "/api/actions/take", `{"id":2,"version":1}`, 200)
	if n := len(a.one("buys/2")["buy_lines"].([]any)); n != 2 {
		t.Fatalf("%d lines", n)
	}
}

func TestApprovalLimits(t *testing.T) {
	a, _ := bazaar(t)
	as := func(who string) { a.token = who }
	buy := func(who, price string) int {
		t.Helper()
		as(who)
		return a.made("buys", "buy", fmt.Sprintf(`{"buy_name":"B","buy_lines":[{"byl_count":1,"byl_price":%s}]}`, price))
	}
	approve := func(who string, id, status int) string {
		t.Helper()
		as(who)
		return a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":1}`, id), status)
	}
	limit := func(body string) int {
		t.Helper()
		as("admin")
		return a.made("limits", "lim", body)
	}
	page := func(who string, want ...string) {
		t.Helper()
		as(who)
		has(t, a.get("/app/buys"), want...)
	}
	small, exact, large := buy("admin", "499.99"), buy("admin", "500"), buy("admin", "500.01")
	page("buyer", fmt.Sprintf("<p>%d: Buyer*=500 Chief=</p>", exact), fmt.Sprintf("<p>%d: Chief=</p>", large))
	page("chief", fmt.Sprintf("<p>%d: Buyer=500 Chief*=</p>", exact))
	approve("buyer", small, 200)
	approve("buyer", exact, 200)
	has(t, approve("buyer", large, 403), "You can approve up to $500.00. This one is for Chief.")
	// A role without a limit approves nothing, and limits for other things do not count.
	has(t, approve("helper", large, 403), "You have no limit to approve this. This one is for Chief.")
	approve("chief", large, 200)

	// A limit without a role is for everybody else, not for a role with its own.
	limit(`{"lim_most":900}`)
	mid := buy("admin", "800")
	page("helper", fmt.Sprintf("<p>%d: Everybody else*=900 Chief=</p>", mid))
	has(t, approve("buyer", mid, 403), "up to $500.00. This one is for Everybody else.")
	approve("helper", mid, 200)
	// A personal limit wins, also when it is lower.
	limit(`{"lim_usr_fk":4,"lim_most":50}`)
	limit(`{"lim_usr_fk":2,"lim_most":5000}`)
	mid = buy("admin", "800")
	has(t, approve("helper", mid, 403), "up to $50.00")
	page("buyer", fmt.Sprintf("<p>%d: Everybody else=900 Bo*!=5000 Chief=</p>", mid))
	approve("buyer", mid, 200)
	// Nobody decides on their own request, whatever the limit.
	own := buy("buyer", "10")
	approve("buyer", own, 403)
	page("chief", fmt.Sprintf("<p>%d: Di!=50 Buyer=500 Everybody else=900 Chief*=</p>", own))
	// Nobody with a limit that is high enough is left.
	as("admin")
	a.do("PATCH", "/api/limits/2", `{"lim_version":1,"lim_most":6000}`, 200)
	huge := buy("admin", "6000.01")
	has(t, approve("chief", huge, 403), "You can approve up to $6,000.00. Nobody has a limit that is high enough.")
}

// Without any limit for the action, the right alone counts.
func TestNoLimits(t *testing.T) {
	a, _ := bazaar(t, `"Match":{"lim_for":"Buying"},`, `"Match":{"lim_most":77},`)
	a.made("buys", "buy", `{"buy_name":"B","buy_lines":[{"byl_count":1,"byl_price":123456}]}`)
	a.token = "helper"
	a.do("POST", "/api/actions/approve", `{"id":1,"version":1}`, 200)
}

// calculated sends a form the way a page does while somebody types.
func (a *suite) calculated(form url.Values) string {
	a.t.Helper()
	r := httptest.NewRequest("POST", "http://localhost/query/calculate", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 200 {
		a.t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return w.Body.String()
}

// A record agrees with the firm its good belongs to, unless that link is loose
// and only names the usual one.
func TestLooseLinks(t *testing.T) {
	with := func(more string) []string {
		return []string{
			`{"name":"god_price"`, `{"name":"god_frm_fk","label":"firm","type":"integer","description":"A field.","optional":true` + more + `},{"name":"god_price"`,
			`{"name":"ofr_extra"`, `{"name":"ofr_god_fk","label":"good","type":"integer","description":"A field.","optional":true},{"name":"ofr_extra"`,
		}
	}
	for _, status := range []int{200, 422} {
		more := `,"loose":true`
		if status != 200 {
			// The second application has no database of its own.
			more = ""
			t.Setenv("BK_PRICES_TEST_DATABASE", "")
		}
		a, _ := bazaar(t, with(more)...)
		a.do("PATCH", "/api/goods/1", `{"god_version":1,"god_frm_fk":1}`, 200)
		ask := a.made("asks", "ask", `{"ask_name":"Saws","ask_lines":[{"akl_god_fk":1,"akl_count":1}],"ask_firms":[{"akf_frm_fk":1}]}`)
		offer := func(firm, status int) {
			t.Helper()
			a.do("POST", "/api/offers", fmt.Sprintf(`{"ofr_name":"Saws","ofr_ask_fk":%d,"ofr_god_fk":1,"ofr_frm_fk":%d,"offer_lines":[{"ofl_god_fk":1,"ofl_count":1}]}`, ask, firm), status)
		}
		offer(1, 200)
		offer(2, status)
		// The usual firm can change afterwards only when nothing depends on it.
		a.do("PATCH", "/api/goods/1", `{"god_version":2,"god_frm_fk":2}`, status)
	}
	for _, x := range [][2]string{{`"name":"god_price"`, `"loose":true,"name":"god_price"`}, {`"name":"oln_pri_fk"`, `"loose":true,"name":"oln_pri_fk"`}} {
		if a, e := bk.Open(bk.Options{Dir: trading(t, x[0], x[1]), CheckOnly: true}); e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), "cannot be loose") {
			t.Error(e)
		}
	}
}
