package binnenkern_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// inEuros changes the application of partners, so that a company can keep its
// books in another currency.
func inEuros(change ...string) []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	rates := `{"route":"rates","table":"rate_rat","fields":[` + strings.Join([]string{field("rat_id", "integer", ""), field("rat_version", "integer", ""),
		field("rat_code", "string", `,"enum":["EUR","GBP","JPY"]`), field("rat_from", "date", `,"default":"$today"`), field("rat_worth", "number", `,"minimum":0.00000001`), field("rat_first", "integer", `,"optional":true,"derived":true`)}, ",") + `]},`
	return append([]string{
		`[{"route":"users"`, `[` + rates + `{"route":"users"`,
		`"Shared":["users","customers","makers","goods","accounts"],"Start"`, `"Shared":["users","customers","makers","goods","accounts","rates"],"Rates":{"Resource":"rates","Currency":"rat_code","From":"rat_from","Worth":"rat_worth","Source":"rat_first"},"Translation":{"Kind":"lac_type","Closing":["Asset","Debt"],"Average":["Income","Expense"]},"Start"`,
		field("god_name", "string", "")[:18], field("god_price", "number", `,"unit":"USD","default":0`) + "," + field("god_worth", "number", `,"formula":"god_price * 2","unit":"USD"`) + "," + field("god_name", "string", "")[:18],
		`{"name":"mak_name"`, field("mak_currency", "string", `,"enum":["USD","EUR","GBP","JPY"],"default":"USD"`) + "," + field("mak_here", "number", `,"formula":"is(mak_currency, USD)"`) + `,{"name":"mak_name"`,
		`{"name":"ord_name"`, field("ord_sum", "number", `,"unit":"USD","optional":true`) + "," + field("ord_seen", "date", `,"optional":true`) + `,{"name":"ord_name"`,
		`"Reclaim":13}`, `"Reclaim":13,"Exchange":61,"Open":{"Resource":"orders","Scope":"booked","Company":"ord_word","Date":"ord_day","Booked":"ord_seen","Sum":"ord_sum"}}`,
	}, change...)
}

// bookkeepers opens it on a fixed day, with some rates and a second company in
// euros.
func bookkeepers(t *testing.T, change ...string) (*suite, func(), bk.Options) {
	t.Helper()
	o := bk.Options{Dir: partners(t, inEuros(change...)...), DatabaseURL: os.Getenv("BK_COMPANIES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) },
		Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	page := `{{print books}} {{range booksIn}}{{.}},{{end}}{{range companies}}({{.Word}} {{.Books}}){{end}}{{$a := across "stand" (query "period")}}{{range $a}}[{{.Name}} {{.Rate}}]{{end}}{{range rows "accounts"}}{{$n := $a.Nets "now" .lac_id}} | {{.lac_id}}{{range $n.Each}} {{.}}{{end}} = {{$n.Sum}}{{end}} |{{with $a.Translated "now"}} moved{{range .Each}} {{.}}{{end}} = {{.Sum}} {{.Any}} {{(.Plus .).Sum}} {{end}}{{with between (query "period")}}{{range .Pairs}} ; {{.Here}} {{.There}} {{.Difference}} {{.Unbooked}} {{.Other}}{{end}}{{$b := .}}{{range rows "accounts"}} , {{.lac_id}} {{$b.Less false .lac_id}}{{end}} ,{{end}}`
	if e := os.WriteFile(filepath.Join(o.Dir, "pages/sum/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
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
	a, stop := trade(t, o)
	a.do("POST", "/api/accounts", `{"lac_name":"Exchange","lac_type":"Expense"}`, 200)
	for _, x := range []string{`"EUR","rat_from":"2026-01-01","rat_worth":1`, `"EUR","rat_from":"2026-02-01","rat_worth":1.1`, `"EUR","rat_from":"2026-02-15","rat_worth":1.2`, `"EUR","rat_from":"2026-04-01","rat_worth":1.25`, `"GBP","rat_from":"2026-01-01","rat_worth":1.5`} {
		a.do("POST", "/api/rates", `{"rat_code":`+x+`}`, 200)
	}
	a.do("PATCH", "/api/goods/1", `{"god_version":1,"god_price":100}`, 200)
	a.do("POST", "/api/makers", `{"mak_name":"Here"}`, 200)
	return a, stop, o
}

func TestBookRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Worth":"rat_worth"`, `"Worth":"rat_from"`, "rat_from"},
		{`"Source":"rat_first"`, `"Source":"rat_worth"`, "rat_worth"},
		{`"goods","accounts","rates"]`, `"goods","accounts"]`, "shared list"},
		{`"Rates":{"Resource":"rates"`, `"Rates":{"Resource":"order_lines"`, "shared list"},
		{`"name":"rat_worth","label":"rat_worth","type":"number"`, `"name":"rat_worth","label":"rat_worth","unit":"EUR","type":"number"`, "rat_worth"},
		{`"name":"rat_from","label":"rat_from","type":"date"`, `"name":"rat_from","label":"rat_from","optional":true,"type":"date"`, "rat_from"},
		{`"optional":true,"derived":true}]},`, `"optional":true}]},`, "rat_first"},
		{`"enum":["EUR","GBP","JPY"]`, `"enum":["one","two"]`, "a choice of the currencies"},
		{`{"name":"mak_name"`, `{"name":"mak_rat_fk","label":"Rate","type":"integer","ref":"rates","description":"A field.","optional":true},{"name":"mak_name"`, "for itself"},
		{`"enum":["EUR","GBP","JPY"]`, `"enum":["USD","EUR"]`, "other than that of the books"},
		{`"Average":["Income","Expense"]`, `"Average":["Asset"]`, "different values"},
		{`"Average":["Income","Expense"]`, `"Average":["None"]`, "different values"},
		{`"Closing":["Asset","Debt"]`, `"Closing":[]`, "different values"},
		{`"name":"mak_currency","label":"mak_currency","type":"string","description":"A field.","enum":["USD",`, `"name":"mak_currency","label":"mak_currency","type":"string","description":"A field.","enum":[`, "has to offer"},
		{`"Kind":"lac_type","Closing"`, `"Kind":"lac_name","Closing"`, "Kind"},
		{`"Rates":{"Resource":"rates","Currency":"rat_code","From":"rat_from","Worth":"rat_worth","Source":"rat_first"},`, ``, "needs Companies.Rates"},
		{`"Exchange":61`, `"Exchange":50`, "of its own"},
		{`"Open":{"Resource":"orders"`, `"Open":{"Resource":"goods"`, "one of its scopes"},
		{`"Scope":"booked","Company"`, `"Scope":"none","Company"`, "one of its scopes"},
		{`"Date":"ord_day","Booked"`, `"Date":"ord_name","Booked"`, "a Date"},
		{`"Sum":"ord_sum"`, `"Sum":"ord_day"`, "an amount"},
	} {
		a, e := bk.Open(bk.Options{Dir: partners(t, inEuros(x[0], x[1])...)})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestBooksInAnotherCurrency(t *testing.T) {
	a, stop, o := bookkeepers(t)
	get := func(path string) map[string]any {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", path, "", 200)), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	// Without a rate there are no books in that currency.
	has(t, a.do("POST", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"JPY"}`, 422), "what one JPY is worth in USD")
	has(t, a.do("POST", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"CHF"}`, 422), "from the list")
	a.do("POST", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	has(t, a.do("GET", "/app/sum", "", 200), "USD USD,EUR,GBP,JPY,(first USD)(harbour EUR)")
	has(t, a.do("GET", "/harbour/sum", "", 200), "EUR EUR,USD,GBP,JPY,(first USD)(harbour EUR)")

	// Prices belong to each company, and start at the rate of today.
	holds(t, get("/harbour/api/goods/1"), map[string]any{"god_price": 80.0, "god_worth": 160.0})
	holds(t, get("/harbour/api/makers/1"), map[string]any{"mak_currency": "USD", "mak_here": 0.0})
	holds(t, get("/api/makers/1"), map[string]any{"mak_here": 1.0})
	a.do("PATCH", "/api/goods/1", `{"god_version":2,"god_price":200,"god_name":"Big saw"}`, 200)
	holds(t, get("/harbour/api/goods/1"), map[string]any{"god_price": 80.0, "god_name": "Big saw"})
	a.do("PATCH", "/harbour/api/goods/1", fmt.Sprintf(`{"god_version":%v,"god_price":90}`, get("/harbour/api/goods/1")["god_version"]), 200)
	holds(t, get("/api/goods/1"), map[string]any{"god_price": 200.0})
	// A new one arrives in the money of the other, both ways.
	a.do("POST", "/api/goods", `{"god_name":"Nail","god_price":10}`, 200)
	holds(t, get("/harbour/api/goods/3"), map[string]any{"god_price": 8.0, "god_name": "Nail"})
	a.do("POST", "/harbour/api/goods", `{"god_name":"Hook","god_price":10}`, 200)
	holds(t, get("/api/goods/4"), map[string]any{"god_price": 12.5, "god_name": "Hook"})
	a.do("POST", "/harbour/api/makers", `{"mak_name":"There"}`, 200)
	holds(t, get("/api/makers/2"), map[string]any{"mak_currency": "EUR", "mak_here": 0.0})
	holds(t, get("/harbour/api/makers/2"), map[string]any{"mak_here": 1.0})

	// The rates of the first company arrive as they are seen from here.
	rates := func() string {
		t.Helper()
		var out []map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", "/harbour/api/rates?limit=50", "", 200)), &out); e != nil {
			t.Fatal(e)
		}
		text := map[string]string{}
		for _, x := range out {
			text[fmt.Sprint(x["rat_from"], x["rat_code"])] = fmt.Sprint(x["rat_worth"])
		}
		return fmt.Sprint(text)
	}
	if got := rates(); got != "map[2026-01-01GBP:1.5 2026-01-01USD:1 2026-02-01USD:0.90909091 2026-02-15USD:0.83333333 2026-04-01USD:0.8]" {
		t.Error(got)
	}
	a.do("POST", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-04-10","rat_worth":1.5}`, 200)
	has(t, rates(), "2026-04-10GBP:1.2]")
	// Another rate of the euro changes what a pound is worth as well.
	a.do("POST", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-04-05","rat_worth":1.2}`, 200)
	has(t, rates(), "2026-04-05USD:0.83333333")
	has(t, rates(), "2026-04-10GBP:1.25")
	// A rate entered here counts, also when the first company has another one.
	a.do("POST", "/harbour/api/rates", `{"rat_code":"USD","rat_from":"2026-05-01","rat_worth":0.7}`, 200)
	a.do("POST", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-05-01","rat_worth":1.25}`, 200)
	has(t, rates(), "2026-05-01USD:0.7]")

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
	const there = "/harbour"
	entry(there, "2026-01-10", "", 10, 1000, 30, -1000)
	entry(there, "2026-02-10", "", 10, 280, 40, -280)
	entry(there, "2026-03-05", "", 60, 100, 10, -100)
	entry("", "2026-03-05", "", 60, 60, 10, -60)
	check := func() {
		t.Helper()
		// The bank counts at the rate of the last day, sales at the average of
		// February, and the capital at that of its day.
		page := a.do("GET", "/app/sum?period=2026-03", "", 200)
		for _, want := range []string{"[Tools &amp; Co 0][Harbour 1.2]", "| 10 -60 1416 = 1356 |", "| 30 0 -1000 = -1000 |", "| 40 0 -322 = -322 |", "| 60 60 120 = 180 |", "| moved 0 -214 = -214 true -428 "} {
			has(t, page, want)
		}
		// Later months keep what was earned at the rate of February.
		page = a.do("GET", "/app/sum?period=2026-04", "", 200)
		for _, want := range []string{"[Harbour 1.2]", "| 40 0 -322 = -322 |", "| 30 0 -1000 = -1000 |"} {
			has(t, page, want)
		}
		// The other company sees all of it in euros.
		page = a.do("GET", "/harbour/sum?period=2026-03", "", 200)
		for _, want := range []string{"[Tools &amp; Co 0.83333333][Harbour 0]", "| 10 -50 1180 = 1130 |", "| 40 0 -280 = -280 |", "| 60 50 100 = 150 |"} {
			has(t, page, want)
		}
	}
	check()

	// A sale in dollars, booked by the buyer at the rate of its day.
	entry("", "2026-02-20", `"harbour"`, 11, 600, 40, -600)
	entry("", "2026-02-20", `"harbour"`, 50, 300, 12, -300)
	entry(there, "2026-02-21", `"first"`, 12, 500, 20, -500)
	page := a.do("GET", "/app/sum?period=2026-02", "", 200)
	// Its goods count at the rate of the end of the month, 600 dollars.
	has(t, page, "; 600 600 0 0 0 ")
	for _, want := range []string{", 11 -600 ", ", 20 600 ", ", 40 600 ", ", 50 -300 ", ", 12 -300 "} {
		has(t, page, want)
	}
	// Two months later the euros are worth more. That is no invoice on its way.
	page = a.do("GET", "/app/sum?period=2026-04-03..2026-04-03", "", 200)
	has(t, page, "; 600 625 -25 0 -25 ")
	has(t, page, ", 40 600 ")
	has(t, page, ", 50 -300 ")
	// An invoice that the buyer has not booked is one, until it is.
	a.do("POST", "/api/orders", `{"ord_name":"Late","ord_cus_fk":1,"ord_state":"Draft","ord_sum":100,"ord_day":"2026-02-25","order_lines":[{"orl_god_fk":1,"orl_count":1}]}`, 200)
	a.do("POST", "/api/actions/book", `{"id":1,"version":1}`, 200)
	entry("", "2026-02-25", `"harbour"`, 11, 100, 40, -100)
	has(t, a.do("GET", "/app/sum?period=2026-02", "", 200), "; 700 600 100 100 0 ", ", 40 700 ", ", 50 -300 ")
	has(t, a.do("GET", "/harbour/sum?period=2026-02", "", 200), "; 583.33 500 83.33 83.33 0 ")
	a.do("PATCH", "/api/orders/1", fmt.Sprintf(`{"ord_version":%v,"ord_seen":"2026-03-02"}`, get("/api/orders/1")["ord_version"]), 200)
	a.do("POST", "/api/actions/cancel", fmt.Sprintf(`{"id":1,"version":%v}`, get("/api/orders/1")["ord_version"]), 200)
	entry(there, "2026-03-02", `"first"`, 12, 83.33, 20, -83.33)
	has(t, a.do("GET", "/app/sum?period=2026-02", "", 200), "; 700 600 100 100 0 ")
	has(t, a.do("GET", "/app/sum?period=2026-03", "", 200), "; 700 700 0 0 0 ")
	// Work that the other company paid for is no goods, and no change of the rate.
	entry("", "2026-03-04", `"harbour"`, 11, 120, 40, -120)
	entry(there, "2026-03-04", `"first"`, 60, 100, 20, -100)
	has(t, a.do("GET", "/app/sum?period=2026-03", "", 200), "; 820 820 0 0 0 ", ", 50 -300 ", ", 60 -120 ")
	stop()

	// It opens again with the same books, also when maintenance opens it alone.
	a, stop = trade(t, o)
	has(t, a.do("GET", "/harbour/sum", "", 200), "EUR EUR,USD")
	holds(t, get("/harbour/api/goods/1"), map[string]any{"god_price": 90.0})
	has(t, a.do("GET", "/app/sum?period=2026-02", "", 200), "; 700 600 100 100 0 ")
	stop()
	alone := o
	alone.CheckOnly, alone.Company, alone.Identities = true, "harbour", nil
	x, e := bk.Open(alone)
	if e != nil {
		t.Fatal(e)
	}
	if o.DatabaseURL != "" {
		if _, wrong, e := x.CheckTotals(context.Background(), false); e != nil || len(wrong) > 0 {
			t.Error(wrong, e)
		}
	}
	x.Close()
	if o.DatabaseURL == "" {
		return
	}
	// Lists that stay in PostgreSQL answer the same.
	o.KeepRows = -1
	a, _ = trade(t, o)
	has(t, a.do("GET", "/app/sum?period=2026-02", "", 200), "; 700 600 100 100 0 ")
	has(t, a.do("GET", "/app/sum?period=2026-02", "", 200), "| 30 0 -1000 = -1000 |")
	// A new version reaches it with its own currency in the definitions.
	o.Dir = partners(t, inEuros(`{"name":"god_price"`, `{"name":"god_deposit","label":"deposit","type":"number","description":"A field.","unit":"USD","optional":true},{"name":"god_price"`)...)
	o.CheckOnly = true
	if x, e = bk.Open(o); e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	if _, e = x.Catalog("extend", "", 1, 0); e != nil {
		t.Fatal(e)
	}
	a.do("POST", "/api/goods", `{"god_name":"Boat","god_price":100,"god_deposit":50}`, 200)
	holds(t, get("/harbour/api/goods/5"), map[string]any{"god_price": 70.0, "god_deposit": 35.0})
	has(t, a.do("GET", "/harbour/sum", "", 200), "EUR EUR,USD")
}

func TestBooksWithARate(t *testing.T) {
	a, _, _ := bookkeepers(t)
	// A rate that starts later is none today, and one below zero never.
	a.do("POST", "/api/rates", `{"rat_code":"JPY","rat_from":"2026-07-01","rat_worth":0.007}`, 200)
	has(t, a.do("POST", "/api/companies", `{"name":"Tokyo","currency":"JPY"}`, 422), "what one JPY is worth")
	has(t, a.do("POST", "/api/companies", `{"name":"Tokyo","currency":"JPY","rate":-1}`, 422), "rate")
	// The form sends an empty rate when there is one already.
	a.do("POST", "/api/companies", `{"name":"Tokyo","currency":"JPY","rate":0.00625}`, 200)
	has(t, a.do("GET", "/tokyo/api/goods/1", "", 200), `"god_price":16000`)
	has(t, a.do("GET", "/api/rates?rat_code=JPY", "", 200), `"rat_worth":0.00625`)
	has(t, a.do("GET", "/tokyo/api/rates/1", "", 200), `"rat_worth":160`)
	// A company with the same books needs none.
	a.do("POST", "/api/companies", `{"name":"South","currency":"USD"}`, 200)
	has(t, a.do("GET", "/south/api/goods/1", "", 200), `"god_price":100`)
	a.do("PATCH", "/api/goods/1", `{"god_version":2,"god_price":120}`, 200)
	has(t, a.do("GET", "/south/api/goods/1", "", 200), `"god_price":120`)
	has(t, a.do("GET", "/tokyo/api/goods/1", "", 200), `"god_price":16000`)
}

// What somebody corrects in the first company follows, and what somebody
// corrects here stays until its own rate changes.
func TestRatesThatFollow(t *testing.T) {
	a, _, _ := bookkeepers(t)
	list := func(path string) map[string]string {
		t.Helper()
		var rows []map[string]any
		if e := json.Unmarshal([]byte(a.do("GET", path+"/api/rates?limit=50", "", 200)), &rows); e != nil {
			t.Fatal(e)
		}
		out := map[string]string{}
		for _, x := range rows {
			key := fmt.Sprint(x["rat_from"], x["rat_code"])
			if out[key] != "" {
				t.Errorf("%s has two rates of %s", path, key)
			}
			out[key] = fmt.Sprint(x["rat_worth"], " ", x["rat_id"], " ", x["rat_version"])
		}
		return out
	}
	is := func(path, key, want string) {
		t.Helper()
		if got := list(path)[key]; want == "" && got != "" || want != "" && !strings.HasPrefix(got, want+" ") {
			t.Errorf("%s in %q is %q, wanted %q", key, path, got, want)
		}
	}
	patch := func(path, key, change string) {
		t.Helper()
		var worth, id, version string
		fmt.Sscan(list(path)[key], &worth, &id, &version)
		a.do("PATCH", path+"/api/rates/"+id, `{"rat_version":`+version+`,`+change+`}`, 200)
	}
	// Entered in any order. Before the first euro nobody knows what a pound was.
	for _, x := range []string{`"GBP","rat_from":"2026-04-10","rat_worth":1.5`, `"GBP","rat_from":"2025-12-01","rat_worth":1.4`, `"GBP","rat_from":"2026-02-20","rat_worth":1.5`, `"EUR","rat_from":"2026-01-20","rat_worth":1.25`, `"EUR","rat_from":"2026-06-15","rat_worth":1.3`} {
		a.do("POST", "/api/rates", `{"rat_code":`+x+`}`, 200)
	}
	// The rate of today is corrected, not entered twice.
	a.do("POST", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR","rate":1.6}`, 200)
	is("", "2026-06-15EUR", "1.6")
	is("", "2026-01-20EUR", "1.25")
	const there = "/harbour"
	is(there, "2026-06-15USD", "0.625")
	is(there, "2026-01-20USD", "0.8")
	is(there, "2025-12-01GBP", "")
	is(there, "2026-01-01GBP", "1.5")
	is(there, "2026-02-20GBP", "1.25")
	is(there, "2026-04-10GBP", "1.2")
	patch(there, "2026-04-10GBP", `"rat_worth":9`)
	patch(there, "2026-01-01GBP", `"rat_worth":7`)
	patch("", "2026-02-15EUR", `"rat_worth":1.5`)
	is(there, "2026-02-15USD", "0.66666667")
	is(there, "2026-02-20GBP", "1")
	is(there, "2026-04-10GBP", "9")
	is(there, "2026-01-01GBP", "7")
	patch("", "2026-04-10GBP", `"rat_worth":3`)
	// What somebody changed here stays, like what they enter here.
	is(there, "2026-04-10GBP", "9")
	// Another day moves it.
	patch("", "2026-02-20GBP", `"rat_from":"2026-02-21"`)
	is(there, "2026-02-20GBP", "")
	is(there, "2026-02-21GBP", "1")
	// The last rate counts until there is another one.
	a.do("POST", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-08-01","rat_worth":3.2}`, 200)
	is(there, "2026-08-01GBP", "2")
}

// A field of an administrator is in the currency of each company at once, and
// not only after a restart.
func TestOwnFieldsInEuros(t *testing.T) {
	a, stop, o := bookkeepers(t, `"IdentityResource":"users",`, `"IdentityResource":"users","OwnFields":{"Resources":["makers"]},`)
	a.do("POST", "/api/companies", `{"name":"Euro","word":"euro","currency":"EUR"}`, 200)
	unit := func() string {
		t.Helper()
		var x struct {
			Fields []struct{ Field, Unit string }
		}
		if e := json.Unmarshal([]byte(a.get("/euro/api/own-fields?resource=makers")), &x); e != nil {
			t.Fatal(e)
		}
		for _, f := range x.Fields {
			if f.Field == "mak_x_room" {
				return f.Unit
			}
		}
		t.Fatal("no such field", x)
		return ""
	}
	a.own(200, `{"op":"add","resource":"makers","kind":"amount","label":"Room"}`)
	a.do("POST", "/euro/api/accounts", `{"lac_name":"More","lac_type":"Expense"}`, 200)
	if u := unit(); u != "EUR" {
		t.Fatal(u)
	}
	file := filepath.Join(filepath.Dir(o.File), "companies", "euro.json")
	var was string
	if o.File != "" {
		was = workedOut(t, file)
	}
	stop()
	a, _ = trade(t, o)
	if u := unit(); u != "EUR" {
		t.Fatal(u)
	}
	a.do("POST", "/euro/api/accounts", `{"lac_name":"Most","lac_type":"Expense"}`, 200)
	if o.File != "" && workedOut(t, file) != was {
		t.Fatal("the next start took the definitions for other ones")
	}
}
