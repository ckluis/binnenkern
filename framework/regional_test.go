package binnenkern

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRegionalContext(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork", CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	get := func(path, locale string) string {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Accept-Language", locale)
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for n, want := range map[float64]string{-184000: "-$184,000", -123.12: "-$123.12", -0.03: "-$0.03", -0.001: "$0"} {
		if got := formatMoney("USD", n, false); got != want {
			t.Errorf("formatMoney(%v)=%s, want %s", n, got, want)
		}
	}
	for _, x := range []struct {
		code string
		n    float64
		all  bool
		want string
	}{{"EUR", 1234567.5, false, "€1,234,567.50"}, {"EUR", 1200, false, "€1,200"}, {"EUR", 1200, true, "€1,200.00"}, {"EUR", -0.004, true, "€0.00"}, {"JPY", 1300.4, true, "¥1,300"}, {"JPY", -0.4, false, "¥0"}, {"CHF", -999.99, false, "-CHF\u00a0999.99"}, {"KWD", 1000, true, "KWD\u00a01,000.000"}, {"CAD", 100, false, "CA$100"}} {
		if got := formatMoney(x.code, x.n, x.all); got != x.want {
			t.Errorf("%s %v is %s, not %s", x.code, x.n, got, x.want)
		}
	}
	if label("EUR") != "EUR" || label("dueSoon") != "Due soon" || label("in_transit") != "In transit" {
		t.Error(label("EUR"), label("dueSoon"), label("in_transit"))
	}
	for _, s := range []string{"Verkoopkansen", "185.000,00", "Dealwaarde", "Voorstel", "lang=\"nl\""} {
		if !strings.Contains(get("/opportunities", "nl-NL"), s) {
			t.Errorf("missing %s", s)
		}
	}
	if !strings.Contains(get("/opportunities", "en-US"), "$185,000") {
		t.Fatal("locale leaked")
	}
	if x := get("/help?mode=goal&q=Hoe+sluit+ik+een+deal+af", "nl"); !strings.Contains(x, "act_win_deal") || !strings.Contains(x, "Markeer") {
		t.Errorf("%.450s", x)
	}
	var ctx ExecutionContext
	if json.Unmarshal([]byte(get("/api/context", "de")), &ctx) != nil || ctx.Locale != "de-DE" || ctx.BusinessZone != "UTC" {
		t.Fatal(ctx)
	}
	x := a.as(Identity{Role: "admin", Login: "local", Preferences: Preferences{Zone: "America/Los_Angeles", Locale: "nl-NL"}})
	if x.monthName("2026-05-09") != "mei 2026" || x.monthName(nil) != "" {
		t.Fatal(x.monthName("2026-05-09"), x.monthName(nil))
	}
	if x.viewerDate("2026-01-01T00:01:00Z") != "31-12-2025" || x.viewerDate("2026-01-01") != "01-01-2026" || x.localDate("2026-01-01T00:01:00Z") != "2026-01-01" {
		t.Fatal("date drift")
	}
	a.config.ExchangeRates = map[string]ExchangeRate{"dec": {From: "EUR", To: "USD", Date: "2026-12-01", Factor: "1.025", Source: "fictional"}}
	if e = a.validateRegion(); e != nil {
		t.Fatal(e)
	}
	for _, test := range [][4]string{{"0", "C", "F", "32"}, {"1", "lb", "kg", "0.45359237"}, {"1.00", "EUR", "USD", "1.03"}, {"1", "JPY", "JPY", "1"}, {"10", "kg", "km", ""}, {"2.1", "JPY", "JPY", ""}, {"1", "USD", "EUR", ""}} {
		out, e := a.measure(test[0], test[1], test[2], "2026-12-01")
		if (test[3] == "") != (e != nil) || e == nil && out["value"] != test[3] {
			t.Fatal(test, out, e)
		}
	}
	b := BusinessCalendar{Zone: "America/New_York", Open: 9, Close: 17, Days: []int{1, 2, 3, 4, 5}, Holidays: []string{"2026-03-09"}}
	due, e := b.due(time.Date(2026, 3, 6, 21, 0, 0, 0, time.UTC), 4*3600)
	if e != nil || due.Format(time.RFC3339) != "2026-03-10T16:00:00Z" {
		t.Fatal(due, e)
	}
}

func TestPairedCurrency(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/reading")); e != nil {
		t.Fatal(e)
	}
	var model []Resource
	if e := load(filepath.Join(dir, "registry.json"), &model); e != nil {
		t.Fatal(e)
	}
	model[1].Fields = append(model[1].Fields, Field{Name: "bok_currency", Type: "string", Label: "Currency", Description: "Transaction currency", Enum: []string{"EUR", "JPY"}}, Field{Name: "bok_price", Type: "number", Label: "Price", Description: "Agreed price", CurrencyField: "bok_currency"})
	if e := os.WriteFile(filepath.Join(dir, "registry.json"), encode(model), 0600); e != nil {
		t.Fatal(e)
	}
	seed := `{"authors":[{"id":1,"version":1,"name":"Fiction"}],"books":[
 {"id":1,"version":1,"title":"A","author":1,"status":"Queued","currency":"EUR","price":0.10},
 {"id":2,"version":1,"title":"B","author":1,"status":"Queued","currency":"EUR","price":0.20},
 {"id":3,"version":1,"title":"C","author":1,"status":"Queued","currency":"JPY","price":1300}]}`
	if e := os.WriteFile(filepath.Join(dir, "seed.json"), []byte(seed), 0600); e != nil {
		t.Fatal(e)
	}
	dsns := []string{""}
	if dsn := os.Getenv("BK_MONEY_DB"); dsn != "" {
		dsns = append(dsns, dsn)
	}
	for _, dsn := range dsns {
		o := Options{Dir: dir, DatabaseURL: dsn, InitDatabase: dsn != "", CheckOnly: true}
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		if o.InitDatabase {
			a.Close()
			o.InitDatabase = false
			a, e = Open(o)
			if e != nil {
				t.Fatal(e)
			}
		}
		defer a.Close()
		q := Row{"from": "books", "sum": "bok_price"}
		if _, e = a.semanticQuery(q, true); e == nil {
			t.Fatal("mixed currencies summed")
		}
		q["group"] = "bok_currency"
		v, e := a.semanticQuery(q, true)
		if e != nil {
			t.Fatal(e)
		}
		raw := string(encode(v))
		if !strings.Contains(raw, `"total":0.30,"unit":"EUR"`) || !strings.Contains(raw, `"total":1300,"unit":"JPY"`) {
			t.Fatal(raw)
		}
		r := a.resource("books")
		if a.currencyValid(*r, *r.field("bok_price"), Row{"price": 1.01, "currency": "JPY"}) {
			t.Fatal("yen fraction accepted")
		}
	}
}

func TestLocalizedScope(t *testing.T) {
	a, err := Open(Options{Dir: "../apps/dispatch", CheckOnly: true, Identities: []Identity{
		{Role: "dispatcher", User: 1, Login: "dispatch", Secret: "dispatch", Preferences: Preferences{Locale: "nl-NL"}},
		{Role: "technician", User: 1, Login: "tech", Secret: "tech", Preferences: Preferences{Locale: "nl-NL"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	request := func(user, path, body string) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.SetBasicAuth(user, user)
		r.Header.Set("Accept-Language", "fr-FR")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	path := "/help?mode=goal&q=Hoe+wijs+ik+een+monteur+toe"
	if x := request("dispatch", path, ""); !strings.Contains(x, "Kies een monteur") || !strings.Contains(x, "act_dispatch") {
		t.Fatal(x)
	}
	if x := request("tech", path, ""); strings.Contains(x, "act_dispatch") {
		t.Fatal("translated action escaped role policy")
	}
	if x := request("tech", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"execution_context","arguments":{}}}`); !strings.Contains(x, "nl-NL") {
		t.Fatal(x)
	}
	if x := request("tech", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"convert_measure","arguments":{"from":"hours","to":"min","value":"1.5"}}}`); !strings.Contains(x, "90") {
		t.Fatal(x)
	}
}
