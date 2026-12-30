package binnenkern_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// dealing is an application whose companies share customers, goods and price
// lists, and have orders and places of their own.
func dealing(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional = `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("firm", "firm_frm", "frm", field("frm_name", "string", ""), field("frm_city", "string", optional)),
		table("customers", "customer_cus", "cus", field("cus_name", "string", `,"unique":true`), field("cus_email", "string", optional+`,"privacy":{"class":"personal","subject":"contact","purpose":"sales"}`), field("cus_limit", "number", optional), field("cus_owes", "number", `,"formula":"sum(ord_amount)"`), field("cus_most", "number", `,"default":5000`), field("cus_left", "number", `,"formula":"cus_most - cus_owes","minimum":0,"refusal":"More is open than that."`)),
		table("places", "place_plc", "plc", field("plc_name", "string", "")),
		table("goods", "good_god", "god", field("god_name", "string", ""), field("god_price", "number", ""), field("god_least", "integer", `,"default":5`), field("god_plc_fk", "integer", optional), field("god_sold", "integer", `,"formula":"sum(ord_count)"`)),
		table("lists", "list_lst", "lst", field("lst_name", "string", ""), field("lst_sum", "number", `,"formula":"sum(itm_price)"`)),
		table("items", "item_itm", "itm", field("itm_lst_fk", "integer", ""), field("itm_position", "integer", ""), field("itm_god_fk", "integer", ""), field("itm_price", "number", "")),
		table("orders", "order_ord", "ord", field("ord_name", "string", ""), field("ord_cus_fk", "integer", ""), field("ord_god_fk", "integer", ""), field("ord_count", "integer", `,"default":1`), field("ord_price", "number", `,"from":"ord_god_fk.god_price"`), field("ord_amount", "number", `,"formula":"ord_price * ord_count","maximum":1000`)),
	}, ",") + "]"
	app := `{"name":"Dealing","home":"/orders","IdentityResource":"users","DefaultUser":1,"Singles":["firm"],
	"Companies":{"Resource":"firm","Name":"frm_name","Shared":["users","customers","goods","lists","items"],"Own":{"customers":["cus_limit"],"goods":["god_least","god_plc_fk"]},"Fresh":["god_least"],"Start":"company.json","Together":["/sum"]},
	"Lines":{"items":{"Parent":"lists","Link":"itm_lst_fk","Position":"itm_position"}},
	"Reports":{"sold":{"Description":"What was sold.","Collections":{"orders":{"Resource":"orders","Sum":"ord_amount"}},"Metrics":{}}},
	"Actions":{"raise":{"Description":"Raise the price.","Resource":"goods","Inputs":["god_price"]},"stock":{"Description":"Order more at.","Resource":"goods","Inputs":["god_least"]}},
	"Policies":{"clerk":{"Pages":["orders","sum"],"Shared":["users","orders","customers","goods"],"Create":["orders","customers"],"Edit":["customers"],"Actions":["raise"],"Reports":["sold"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],"firm":[{"id":1,"version":1,"name":"Tools & Co","city":"Boston"}],
	"customers":[{"id":1,"version":1,"name":"Boston Tools","email":"ann@example.com","limit":100}],"places":[{"id":1,"version":1,"name":"Shelf"}],
	"goods":[{"id":1,"version":1,"name":"Saw","price":100,"least":7,"plc_fk":1},{"id":2,"version":1,"name":"Rope","price":9.5,"least":5}],
	"lists":[{"id":1,"version":1,"name":"Winter"}],"items":[{"id":1,"version":1,"lst_fk":1,"position":1,"god_fk":1,"price":90},{"id":2,"version":1,"lst_fk":1,"position":2,"god_fk":2,"price":8}],
	"orders":[{"id":1,"version":1,"name":"First","cus_fk":1,"god_fk":1,"count":2}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"company.json":            `{"places":[{"id":1,"version":1,"name":"Dock"}],"firm":[{"id":1,"version":1,"name":"New","city":"Oslo"}]}`,
		"pages/orders/index.html": `<html live><a href="/orders/1">one</a> <a href="/app/sum">there</a> <a href="/harbour-north/sum">here</a><form action="/api/actions/raise" method="post"></form>{{range companies}}[{{.Word}} {{.Name}} {{.Address}} {{.Here}}]{{end}}{{range rows "orders"}}<p>{{ord_id}} {{.ord_name}}</p>{{end}}</html>`,
		"pages/sum/index.html":    `{{range across "sold" ""}}<p>{{.Name}} {{(index .Report.collections "orders").Total}}</p>{{end}}`,
		"pages/alone/index.html":  `{{range across "sold" ""}}{{.Name}}{{end}}`} {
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

// trade opens the application, and stop closes it once.
func trade(t *testing.T, o bk.Options) (*suite, func()) {
	t.Helper()
	x, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	stop := sync.OnceFunc(func() {
		if o.DatabaseURL != "" {
			if _, wrong, e := x.CheckTotals(context.Background(), false); e != nil || len(wrong) > 0 {
				t.Errorf("stored totals differ: %v %v", wrong, e)
			}
		}
		x.Close()
	})
	t.Cleanup(stop)
	return &suite{t, x.Handler(), "admin"}, stop
}

func dealer(t *testing.T, change ...string) (*suite, func(), bk.Options) {
	t.Helper()
	o := bk.Options{Dir: dealing(t, change...), DatabaseURL: os.Getenv("BK_COMPANIES_TEST_DATABASE"), Identities: []bk.Identity{
		{Login: "admin", User: 1, Role: "admin", Secret: "admin"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"},
		{Login: "narrow", User: 1, Role: "admin", Secret: "narrow", Companies: []string{"first"}}, {Login: "north", User: 2, Role: "clerk", Secret: "north", Companies: []string{"harbour-north"}}, {Login: "both", User: 2, Role: "clerk", Secret: "both", Companies: []string{"first", "harbour-north"}}}}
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
	return a, stop, o
}

func TestCompanyRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Resource":"firm","Name"`, `"Resource":"places","Name"`, "one record that is not shared"},
		{`"Shared":["users","customers","goods","lists","items"]`, `"Shared":["users","customers","goods","lists","items","firm"]`, "one record that is not shared"},
		{`"Name":"frm_name"`, `"Name":"frm_city"`, "invalid name"},
		{`"Shared":["users","customers","goods","lists","items"]`, `"Shared":["customers","goods","lists","items"]`, "share their people"},
		{`"lists","items"],"Own"`, `"lists"],"Own"`, "share both or neither"},
		{`"lists","items"],"Own"`, `"items"],"Own"`, "share both or neither"},
		{`"lists","items"],"Own"`, `"lists","items","items"],"Own"`, "invalid list"},
		{`"lists","items"],"Own"`, `"lists","items","none"],"Own"`, "invalid list"},
		{`"Own":{"customers"`, `"Own":{"places":["plc_name"],"customers"`, "which is not shared"},
		{`["god_least","god_plc_fk"]`, `["god_least"]`, "god_plc_fk links to places"},
		{`["god_least","god_plc_fk"]`, `["god_least","god_plc_fk","god_sold"]`, "god_sold"},
		{`["god_least","god_plc_fk"]`, `["god_least","god_plc_fk","god_id"]`, "god_id"},
		{`["god_least","god_plc_fk"]`, `["god_least","god_plc_fk","none"]`, "none"},
		{`"name":"god_plc_fk","label":"plc","type":"integer","description":"A field.","optional":true`, `"name":"god_plc_fk","label":"plc","type":"integer","description":"A field."`, "has to be optional"},
		{`"Fresh":["god_least"]`, `"Fresh":["god_price"]`, "god_price"},
		{`"Fresh":["god_least"]`, `"Fresh":["none"]`, "none"},
		{`"company.json"`, `"../company.json"`, "JSON file"},
		{`["/sum"]`, `["sum"]`, "invalid page"},
	} {
		a, e := bk.Open(bk.Options{Dir: dealing(t, x[0], x[1])})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_COMPANIES_TEST_DATABASE to repeat this on an empty PostgreSQL database.
func TestCompanies(t *testing.T) {
	a, stop, o := dealer(t)
	read := func(text string) map[string]any {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(text), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	one := func(path string) map[string]any {
		t.Helper()
		if !strings.Contains(path, "api/") {
			path = "api/" + path
		}
		return read(a.do("GET", "/"+path, "", 200))
	}
	in := func(word, path string) string { return "/" + word + path }
	const n = "harbour-north"
	get := func(path string, status int) string { t.Helper(); return a.do("GET", path, "", status) }

	// One company alone has nothing to choose, and nobody loses access.
	if text := get("/app/orders", 200); strings.Contains(text, "[") {
		t.Error("one company shows a choice:", text)
	}
	a.token = "north"
	get("/app/orders", 200)
	a.token = "clerk"
	a.do("POST", "/api/companies", `{"name":"Harbour North"}`, 403)
	a.token = "admin"
	for body, want := range map[string]string{`{"name":""}`: "enter the name", `{"name":"Tools & Co"}`: "called Tools & Co already", `{"name":"Orders"}`: "choose another word", `{"name":"X","word":"app"}`: "choose another word", `{"name":"X","word":"api"}`: "choose another word", `{"name":"X","word":"Not good"}`: "choose another word", `{"name":"123"}`: "choose another word"} {
		has(t, a.do("POST", "/api/companies", body, 422), want)
	}
	has(t, a.do("POST", "/api/companies", `{"name":" Hárbour  North "}`, 200), `"word":"harbour-north"`)
	has(t, a.do("POST", "/api/companies", `{"name":"hárbour north","word":"else"}`, 422), "already")
	has(t, a.do("POST", "/api/companies", `{"name":"Other","word":"harbour-north"}`, 422), "in its address already")

	// The new one has the shared lists, its own first records, and nothing else.
	holds(t, one(n+"/api/customers/1"), map[string]any{"cus_name": "Boston Tools", "cus_email": "ann@example.com", "cus_limit": 100, "cus_owes": 0})
	holds(t, one(n+"/api/goods/1"), map[string]any{"god_price": 100, "god_least": 5, "god_plc_fk": nil, "god_sold": 0})
	holds(t, one(n+"/api/lists/1"), map[string]any{"lst_sum": 98})
	holds(t, one(n+"/api/firm/1"), map[string]any{"frm_name": "Hárbour North", "frm_city": "Oslo"})
	holds(t, one(n+"/api/places/1"), map[string]any{"plc_name": "Dock"})
	get(in(n, "/api/orders/1"), 404)

	// Its addresses start with its word, those of its services too.
	page := get(in(n, "/orders"), 200)
	has(t, page, `href="/harbour-north/orders/1"`, `href="/app/sum"`, `href="/harbour-north/sum"`, `action="/harbour-north/api/actions/raise"`, `data-base="/harbour-north" data-own`, `src="/live.js"`, "[first Tools &amp; Co /app/ false][harbour-north Hárbour North /harbour-north/ true]")
	has(t, get("/app/orders", 200), `href="/app/orders/1"`, `action="/api/actions/raise"`, `data-base="/app" data-home`, "[first Tools &amp; Co /app/ true]")
	get(in(n, "/api//orders"), 404)
	get("/harbour/orders", 404)

	// Numbers start at 1, and what is owed counts here only.
	order := func(at, more string, status int) string {
		t.Helper()
		return a.do("POST", at+"/api/orders", `{"ord_name":"O","ord_cus_fk":1,"ord_god_fk":1`+more+`}`, status)
	}
	has(t, order("/"+n, "", 200), `"ord_id":1`)
	has(t, order("", "", 200), `"ord_id":2`)
	holds(t, one(n+"/api/customers/1"), map[string]any{"cus_owes": 100})
	holds(t, one("customers/1"), map[string]any{"cus_owes": 300})

	// A change goes to the other companies, whoever makes it.
	edit := func(at, path, fields string, status int) string {
		t.Helper()
		x := one(strings.TrimPrefix(at+"/api/"+path, "/"))
		prefix := map[string]string{"customers": "cus", "goods": "god", "lists": "lst", "firm": "frm"}[strings.Split(path, "/")[0]]
		return a.do("PATCH", at+"/api/"+path, fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, x[prefix+"_version"], fields), status)
	}
	both := func(path string, want map[string]any) {
		t.Helper()
		holds(t, one(path), want)
		holds(t, one(n+"/api/"+path), want)
	}
	edit("", "customers/1", `"cus_name":"Boston Tool Works"`, 200)
	both("customers/1", map[string]any{"cus_name": "Boston Tool Works"})
	edit("/"+n, "customers/1", `"cus_name":"Boston Works","cus_limit":5`, 200)
	both("customers/1", map[string]any{"cus_name": "Boston Works"})
	holds(t, one("customers/1"), map[string]any{"cus_limit": 100})
	holds(t, one(n+"/api/customers/1"), map[string]any{"cus_limit": 5})
	version := one("customers/1")["cus_version"]
	edit("/"+n, "customers/1", `"cus_limit":6`, 200)
	holds(t, one("customers/1"), map[string]any{"cus_version": version})
	for _, at := range []string{"", "/" + n} {
		x := one(strings.TrimPrefix(at+"/api/goods/1", "/"))
		price := 110.0 + float64(len(at))
		a.do("POST", at+"/api/actions/raise", fmt.Sprintf(`{"id":1,"version":%v,"god_price":%v}`, x["god_version"], price), 200)
		both("goods/1", map[string]any{"god_price": price})
	}
	x := one(n + "/api/goods/1")
	a.do("POST", "/"+n+"/api/actions/stock", fmt.Sprintf(`{"id":1,"version":%v,"god_least":3}`, x["god_version"]), 200)
	holds(t, one("goods/1"), map[string]any{"god_least": 7})

	// New records have the same number everywhere, and lines can go.
	has(t, a.do("POST", in(n, "/api/customers"), `{"cus_name":"Oslo Kai","cus_limit":9}`, 200), `"cus_id":2`)
	both("customers/2", map[string]any{"cus_name": "Oslo Kai", "cus_limit": 9})
	has(t, a.do("POST", "/api/customers", `{"cus_name":"Third"}`, 200), `"cus_id":3`)
	has(t, a.do("POST", in(n, "/api/customers"), `{"cus_name":"Fourth"}`, 200), `"cus_id":4`)
	has(t, a.do("POST", in(n, "/api/customers"), `{"cus_name":"Third"}`, 422), "Third")
	edit("/"+n, "lists/1", `"items":[{"itm_id":2,"itm_god_fk":2,"itm_price":7},{"itm_god_fk":1,"itm_price":80}]`, 200)
	both("lists/1", map[string]any{"lst_sum": 87})
	edit("", "lists/1", `"items":[{"itm_id":2,"itm_god_fk":2,"itm_price":6}]`, 200)
	both("lists/1", map[string]any{"lst_sum": 6})

	// The name of a company is known everywhere.
	edit("/"+n, "firm/1", `"frm_name":"Harbour Oslo"`, 200)
	has(t, get("/app/orders", 200), "[harbour-north Harbour Oslo /harbour-north/ false]")
	edit("", "firm/1", `"frm_name":"Tools Inc"`, 200)
	has(t, get(in(n, "/orders"), 200), "[first Tools Inc /app/ false]")

	// Figures of all companies.
	has(t, get("/app/sum", 200), "Tools Inc 300", "Harbour Oslo 100")
	has(t, get(in(n, "/sum"), 200), "Tools Inc 300", "Harbour Oslo 100")
	has(t, get("/app/alone", 500), "Companies.Together")

	// People open the companies they work in.
	a.token = "clerk"
	get("/app/orders", 200)
	has(t, get(in(n, "/orders"), 303), `"/app/"`)
	get(in(n, "/sum"), 403)
	get(in(n, "/api/orders/1"), 403)
	a.do("POST", in(n, "/api/orders"), `{"ord_name":"O","ord_cus_fk":1,"ord_god_fk":1}`, 403)
	if text := get("/app/orders", 200); strings.Contains(text, "[") && strings.Contains(text, "Harbour") {
		t.Error("a clerk of the first company sees the other:", text)
	}
	if text := get("/app/sum", 200); strings.Contains(text, "Harbour") {
		t.Error("a clerk of the first company sees figures of the other:", text)
	}
	a.token = "north"
	get(in(n, "/orders"), 200)
	get("/app/customers", 403)
	get("/api/orders/1", 403)
	get("/live.js", 200)
	a.do("POST", in(n, "/api/customers"), `{"cus_name":"By a clerk"}`, 200)
	a.token = "both"
	has(t, get(in(n, "/orders"), 200), "[first", "[harbour-north")
	has(t, get("/app/sum", 200), "Tools Inc 300", "Harbour Oslo 100")
	a.token = "admin"
	both("customers/5", map[string]any{"cus_name": "By a clerk"})

	// A second one, from the first only.
	has(t, a.do("POST", in(n, "/api/companies"), `{"name":"South"}`, 422), "from the first one")
	a.do("POST", "/api/companies", `{"name":"South"}`, 200)
	edit("/south", "customers/2", `"cus_name":"Oslo Quay"`, 200)
	edit("/south", "firm/1", `"frm_name":"South Tools"`, 200)
	has(t, get("/app/orders", 200), "[first Tools Inc /app/ true][harbour-north Harbour Oslo /harbour-north/ false][south South Tools /south/ false]")
	has(t, a.do("POST", "/api/companies", `{"name":"South Tools"}`, 422), "called South Tools already")
	has(t, a.do("POST", "/api/companies", `{"name":"West","word":"a-word-of-25-letters-here"}`, 422), "choose another word")
	a.do("PATCH", "/api/companies", `{"name":"West"}`, 405)
	a.token = "narrow"
	get(in(n, "/orders"), 200)
	a.token = "admin"
	both("customers/2", map[string]any{"cus_name": "Oslo Quay"})

	// A change that does not fit one company waits there, and the others go on.
	a.do("POST", in(n, "/api/orders"), `{"ord_name":"Many","ord_cus_fk":2,"ord_god_fk":2,"ord_count":100}`, 200)
	edit("/"+n, "customers/2", `"cus_most":900`, 422)
	edit("", "customers/2", `"cus_most":900`, 200)
	edit("", "customers/3", `"cus_name":"Third Works"`, 200)
	holds(t, one("customers/2"), map[string]any{"cus_most": 900})
	holds(t, one("south/api/customers/2"), map[string]any{"cus_most": 900})
	holds(t, one(n+"/api/customers/2"), map[string]any{"cus_most": 5000})
	both("customers/3", map[string]any{"cus_name": "Third Works"})
	if list := read(get(in(n, "/api/companies"), 200)); !strings.Contains(fmt.Sprint(list["behind"]), "More is open than that") {
		t.Error("nobody hears about a record that did not fit:", list)
	}
	edit("", "customers/2", `"cus_most":1000`, 200)
	both("customers/2", map[string]any{"cus_most": 1000, "cus_name": "Oslo Quay"})
	if list := read(get(in(n, "/api/companies"), 200)); list["behind"] != nil {
		t.Error("a record that fits again is still listed:", list)
	}
	has(t, a.do("POST", "/api/customers", `{"cus_name":"Third again"}`, 200), `"cus_id":6`)

	// Personal data that is removed goes everywhere, and stays away.
	has(t, a.do("POST", in(n, "/api/privacy/cleanup"), `{"operation":"pseudonymize","resource":"customers","id":1}`, 422), "Tools Inc")
	ask := read(a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"customers","id":1}`, 200))
	a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"customers","id":1,"confirm":%q,"revision":%v}`, ask["confirmation"], ask["revision"]), 200)
	for _, at := range []string{"customers/1", n + "/api/customers/1", "south/api/customers/1"} {
		if mail := one(at)["cus_email"]; mail == "ann@example.com" {
			t.Error("personal data stays in", at)
		}
	}

	// Everything is there after a restart, also what changed in between.
	edit("", "customers/6", `"cus_name":"Late"`, 200)
	stop()
	for _, word := range []string{n, "nowhere", "../" + n} {
		alone := o
		alone.InitDatabase, alone.CheckOnly, alone.Company, alone.AppPrefix = false, true, word, word
		x, e := bk.Open(alone)
		if word != n {
			if e == nil {
				t.Error("a check opens a company that is not there:", word)
				x.Close()
			}
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		has(t, (&suite{t, x.Handler(), "admin"}).do("GET", in(n, "/api/orders/2"), "", 200), "Many")
		x.Close()
	}
	b, stopAgain := trade(t, o)
	defer stopAgain()
	b.token, a = "admin", b
	both("customers/6", map[string]any{"cus_name": "Late"})
	holds(t, one(n+"/api/orders/2"), map[string]any{"ord_name": "Many"})
	has(t, a.do("POST", in(n, "/api/customers"), `{"cus_name":"After"}`, 200), `"cus_id":7`)
	has(t, a.do("POST", "/api/customers", `{"cus_name":"After that"}`, 200), `"cus_id":8`)
	if words := strings.Count(get("/api/companies", 200), `"Word"`); words != 3 {
		t.Error(words, "companies")
	}
}

// Several people write in every company at the same time.
func TestCompaniesAtOnce(t *testing.T) {
	a, _, _ := dealer(t)
	a.do("POST", "/api/companies", `{"name":"North"}`, 200)
	a.do("POST", "/api/companies", `{"name":"South"}`, 200)
	send := func(method, path, body string) (int, string) {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	const rounds = 12
	var all sync.WaitGroup
	var lost atomic.Int64
	for _, at := range []string{"", "/north", "/south"} {
		all.Go(func() {
			for n := range rounds {
				for {
					code, text := send("POST", at+"/api/customers", fmt.Sprintf(`{"cus_name":"%s %d"}`, at, n))
					if code == 409 {
						lost.Add(1)
						continue
					}
					if code != 200 {
						t.Errorf("a customer in %s: %d %s", at, code, text)
					}
					break
				}
			}
		})
		all.Go(func() {
			for range rounds {
				if code, text := send("POST", at+"/api/orders", `{"ord_name":"O","ord_cus_fk":1,"ord_god_fk":2}`); code != 200 && code != 409 {
					t.Errorf("an order in %s: %d %s", at, code, text)
				}
				if code, text := send("GET", cmp.Or(at, "/app")+"/sum", ""); code != 200 {
					t.Errorf("the figures in %s: %d %s", at, code, text)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { all.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("the companies wait for each other")
	}
	names := func(at string) (out []string) {
		for id := 1; id <= 3*rounds+1; id++ {
			_, text := send("GET", fmt.Sprintf("%s/api/customers/%d", at, id), "")
			var x map[string]any
			json.Unmarshal([]byte(text), &x)
			out = append(out, fmt.Sprint(x["cus_name"]))
		}
		return out
	}
	want := names("")
	if slices.Contains(want, "<nil>") {
		t.Error("customers are missing:", want)
	}
	for _, at := range []string{"/north", "/south"} {
		if got := names(at); !slices.Equal(got, want) {
			t.Errorf("%s has %v, the first company %v", at, got, want)
		}
	}
}

// Two processes and a change of the definitions, on PostgreSQL only.
func TestCompaniesOfTwoServers(t *testing.T) {
	if os.Getenv("BK_COMPANIES_TEST_DATABASE") == "" {
		t.Skip("set BK_COMPANIES_TEST_DATABASE")
	}
	a, _, o := dealer(t)
	b, _ := trade(t, o)
	b.do("POST", "/api/companies", `{"name":"North"}`, 200)
	has(t, a.do("GET", "/app/orders", "", 200), "[north North /north/ false]")
	has(t, a.do("GET", "/north/orders", "", 200), "[north North /north/ true]")
	a.do("POST", "/north/api/customers", `{"cus_name":"Oslo Kai"}`, 200)
	for _, x := range []*suite{a, b} {
		has(t, x.do("GET", "/api/customers/2", "", 200), "Oslo Kai")
		has(t, x.do("GET", "/north/api/customers/2", "", 200), "Oslo Kai")
	}

	// A new version with a field on a shared list and one on a list of each.
	o.Dir = dealing(t, `"name":"cus_most"`, `"name":"cus_phone","label":"phone","type":"string","description":"A field.","optional":true},{"name":"cus_most"`,
		`{"name":"plc_name"`, `{"name":"plc_floor","label":"floor","type":"integer","description":"A field.","default":3},{"name":"plc_name"`)
	o.CheckOnly = true
	c, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if _, e = c.Catalog("extend", "", 1, 0); e != nil {
		t.Fatal(e)
	}
	x := a.one("customers/2")
	a.do("PATCH", "/api/customers/2", fmt.Sprintf(`{"cus_version":%v,"cus_phone":"12 34"}`, x["cus_version"]), 200)
	for _, x := range []*suite{a, b} {
		has(t, x.do("GET", "/north/api/customers/2", "", 200), "12 34")
		has(t, x.do("GET", "/north/api/places/1", "", 200), `"plc_floor":3`, "Dock")
	}
	o.Company = "north"
	n, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer n.Close()
	if _, wrong, e := n.CheckTotals(context.Background(), false); e != nil || len(wrong) > 0 {
		t.Error("stored totals of the company differ:", wrong, e)
	}
}

// A company that is far behind opens while another server keeps saving in the
// first one, with lists that stay in PostgreSQL. Nobody stays locked out.
func TestCompanyBehindWhileSomebodySaves(t *testing.T) {
	if os.Getenv("BK_COMPANIES_TEST_DATABASE") == "" {
		t.Skip("set BK_COMPANIES_TEST_DATABASE")
	}
	_, stop, o := dealer(t)
	stop()
	o.KeepRows = -1
	x, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	a := &suite{t, x.Handler(), "admin"}
	a.do("POST", "/api/companies", `{"name":"North"}`, 200)
	for round := range 3 {
		for n := range 120 {
			a.do("POST", "/api/customers", fmt.Sprintf(`{"cus_name":"Customer %d of %d"}`, n, round), 200)
		}
		over, saved := make(chan bool), make(chan int)
		go func() {
			n := 0
			defer func() { saved <- n }()
			for {
				select {
				case <-over:
					return
				case <-time.After(5 * time.Millisecond):
					a.do("POST", "/api/lists", `{"lst_name":"More"}`, 200)
					n++
				}
			}
		}()
		start := time.Now()
		y, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		b := &suite{t, y.Handler(), "admin"}
		has(t, b.do("GET", "/north/api/customers", "", 200), fmt.Sprintf("Customer 119 of %d", round))
		b.do("POST", "/api/orders", `{"ord_name":"Mine","ord_cus_fk":1,"ord_god_fk":2}`, 200)
		b.do("POST", "/north/api/customers", fmt.Sprintf(`{"cus_name":"Of the north %d"}`, round), 200)
		close(over)
		n := <-saved
		y.Close()
		if took := time.Since(start); took > 25*time.Second {
			t.Fatal("opening took ", took)
		}
		t.Log(n, "saves meanwhile")
	}
}
