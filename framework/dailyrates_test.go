package binnenkern

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// ratesApp has a list of exchange rates that can fill itself, in dollars.
func ratesApp(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	table := func(route, name, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s,%s,%s]}`, route, name, field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", ""), strings.Join(fields, ","))
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("firm", "firm_frm", "frm", field("frm_name", "string", "")),
		table("rates", "rate_rat", "rat", field("rat_code", "string", `,"enum":["EUR","GBP","JPY","TRY","AED"]`), field("rat_from", "date", `,"default":"$today","within":["rat_code"]`), field("rat_worth", "number", `,"minimum":0.00000001`),
			field("rat_note", "string", `,"optional":true,"limit":160`), field("rat_given", "date", `,"optional":true,"derived":true`), field("rat_first", "integer", `,"optional":true,"derived":true`)),
		table("feed", "feed_fed", "fed", field("fed_on", "boolean", `,"default":false`), field("fed_codes", "string", `,"optional":true,"limit":400`), field("fed_new", "string", `,"optional":true,"limit":400`), field("fed_day", "date", `,"optional":true`),
			field("fed_checked", "string", `,"optional":true`), field("fed_problem", "string", `,"optional":true,"limit":400`), field("fed_usr_fk", "integer", `,"optional":true`)),
	}, ",") + "]"
	app := `{"name":"Rates","home":"/rates","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"USD","Singles":["firm","feed"],
	"Companies":{"Resource":"firm","Name":"frm_name","Shared":["users","rates"],"Start":"company.json","Rates":{"Resource":"rates","Currency":"rat_code","From":"rat_from","Worth":"rat_worth","Source":"rat_first"}},
	"DailyRates":{"Resource":"rates","Currency":"rat_code","From":"rat_from","Worth":"rat_worth","Given":"rat_given","Note":"rat_note","Roles":["books"],"Page":"rates",
		"Settings":{"Resource":"feed","On":"fed_on","Currencies":"fed_codes","New":"fed_new","Day":"fed_day","Checked":"fed_checked","Problem":"fed_problem","Person":"fed_usr_fk"}},
	"Policies":{"books":{"Pages":["rates"],"Shared":["users","rates"],"Create":["rates"],"Edit":["rates"]},"clerk":{"Pages":["rates"],"Shared":["users","rates"]},"guard":{"Shared":["users"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "company.json": `{}`,
		"seed.json":              `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],"firm":[{"id":1,"version":1,"name":"Tools"}]}`,
		"pages/rates/index.html": `<html>{{$d := daily_rates}}{{$d.can}} {{$d.may}} {{$d.problem}}{{range rows "rates"}}{{range activity "rates" .rat_id}}[{{.who}}]{{end}}{{end}}</html>`} {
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

// bankOfRates stands in for the central bank.
type bankOfRates struct {
	mu     sync.Mutex
	days   []string // as day USD GBP JPY TRY
	status int
	raw    string
	asked  []string
}

func (b *bankOfRates) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, strings.TrimPrefix(r.URL.Path, "/"))
	if b.status != 0 {
		if b.status == 302 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(b.status)
		return
	}
	if b.raw != "" {
		io.WriteString(w, b.raw)
		return
	}
	days := b.days
	if strings.HasSuffix(r.URL.Path, "/"+ratesDaily) {
		days = days[:1]
	}
	io.WriteString(w, listOfRates(days...))
}

func listOfRates(days ...string) string {
	out := `<?xml version="1.0" encoding="UTF-8"?>
<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref">
	<gesmes:subject>Reference rates</gesmes:subject><gesmes:Sender><gesmes:name>European Central Bank</gesmes:name></gesmes:Sender>
	<Cube>`
	for _, day := range days {
		x := strings.Fields(day)
		out += "<Cube time='" + x[0] + "'>"
		for i, code := range []string{"USD", "GBP", "JPY", "TRY"} {
			if i+1 < len(x) && x[i+1] != "-" {
				out += "<Cube currency='" + code + "' rate='" + x[i+1] + "'/>"
			}
		}
		out += "</Cube>"
	}
	return out + "</Cube></gesmes:Envelope>"
}

type ratesDesk struct {
	*porch
	desk
	bank *bankOfRates
}

// newRates opens the application on a Tuesday morning.
func newRates(t *testing.T, change ...string) *ratesDesk {
	t.Helper()
	b := &bankOfRates{days: []string{"2026-06-15 1.2000 0.8000 160.00 48.0000", "2026-06-12 1.2500 0.8000 150.00 48.0000", "2026-06-11 1.1000 0.8000 150.00 48.0000"}}
	there := httptest.NewServer(b)
	t.Cleanup(there.Close)
	who := func(login string, user int, role string) Identity {
		return Identity{Login: login, User: user, Role: role, Secret: login}
	}
	p := &porch{t: t, now: time.Date(2026, 6, 16, 9, 0, 0, 0, time.UTC)}
	p.o = Options{Dir: ratesApp(t, change...), DatabaseURL: os.Getenv("BK_CURRENCY_TEST_DATABASE"), HoldSchedules: true, Now: p.clock, RatesAddress: there.URL + "/bank/",
		Identities: []Identity{who("boss", 1, "admin"), who("ada", 1, "books"), who("ben", 2, "clerk"), who("gus", 2, "guard")}}
	if p.o.DatabaseURL == "" {
		p.o.File = filepath.Join(t.TempDir(), "state.json")
	}
	p.start(true)
	t.Cleanup(func() { p.a.Close() })
	return &ratesDesk{p, desk{t, p.a}, b}
}

func (d *ratesDesk) set(who string, want int, body string) Row {
	d.porch.t.Helper()
	out := Row{}
	if text := d.post(who, "/api/daily-rates", strings.ReplaceAll(body, "'", `"`), want); json.Unmarshal([]byte(text), &out) != nil {
		out["error"] = text
	}
	return out
}

// read asks the bank as the worker does, and tells which files it wanted.
func (d *ratesDesk) read() string {
	d.porch.t.Helper()
	d.bank.mu.Lock()
	d.bank.asked = nil
	d.bank.mu.Unlock()
	if e := d.porch.a.readDailyRates(d.porch.t.Context(), false); e != nil {
		d.porch.t.Fatal(e)
	}
	return strings.Join(d.bank.asked, " ")
}
func (d *ratesDesk) at(day, clock string) {
	d.porch.mu.Lock()
	defer d.porch.mu.Unlock()
	d.porch.now, _ = time.ParseInLocation("2006-01-02 15:04", day+" "+clock, ratesZone())
}

// rates lists what is in the list, by currency and day.
func (d *ratesDesk) rates(prefix string) []string {
	d.porch.t.Helper()
	var list []Row
	text := d.get("boss", prefix+"/api/rates", 200)
	if json.Unmarshal([]byte(text), &list) != nil {
		var page struct{ Items []Row }
		if e := json.Unmarshal([]byte(text), &page); e != nil {
			d.porch.t.Fatal(e)
		}
		list = page.Items
	}
	out := []string{}
	for _, x := range list {
		line := fmt.Sprintf("%v %v %v", x["rat_code"], x["rat_from"], x["rat_worth"])
		if x["rat_given"] != nil {
			line += fmt.Sprintf(" (%v: %v)", x["rat_given"], x["rat_note"])
		} else if x["rat_note"] != nil {
			line += fmt.Sprintf(" [%v]", x["rat_note"])
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}
func (d *ratesDesk) has(want ...string) {
	d.porch.t.Helper()
	if got := d.rates(""); !slices.Equal(got, want) {
		d.porch.t.Fatalf("rates are\n%s\nand not\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
func (d *ratesDesk) problem() string {
	d.porch.t.Helper()
	return fmt.Sprint(d.shown()["problem"])
}
func (d *ratesDesk) shown() Row {
	d.porch.t.Helper()
	out := Row{}
	if e := json.Unmarshal([]byte(d.get("ada", "/api/daily-rates", 200)), &out); e != nil {
		d.porch.t.Fatal(e)
	}
	return out
}

func TestDailyRatesRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"DailyRates":{"Resource":"rates"`, `"DailyRates":{"Resource":"none"`, "a list without lines"},
		{`"Worth":"rat_worth","Given"`, `"Worth":"rat_from","Given"`, "rat_from"},
		{`"Given":"rat_given"`, `"Given":"rat_note"`, "rat_note"},
		{`"Note":"rat_note"`, `"Note":"rat_worth"`, "rat_worth"},
		{`,"within":["rat_code"]`, ``, "unique within"},
		{`"enum":["EUR","GBP"`, `"enum":["USD","GBP"`, "other than that of the books"},
		{`"Roles":["books"]`, `"Roles":["none"]`, "unknown role"},
		{`"Singles":["firm","feed"]`, `"Singles":["firm"]`, "one record"},
		{`"On":"fed_on"`, `"On":"fed_day"`, "fed_day"},
		{`"rat_note","label":"rat_note","type":"string","description":"A field.","optional":true`, `"rat_who","label":"who","type":"string","description":"A field."},{"name":"rat_note","label":"rat_note","type":"string","description":"A field.","optional":true`, "nobody fills in rat_who"},
	} {
		a, e := Open(Options{Dir: ratesApp(t, x[0], x[1])})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_CURRENCY_TEST_DATABASE to repeat this on PostgreSQL.
func TestDailyRates(t *testing.T) {
	d := newRates(t)
	// Nothing happens until somebody asks for it.
	if asked := d.read(); asked != "" {
		t.Fatal("the bank was asked without a reason:", asked)
	}
	d.set("ben", 403, `{'do':'on','currencies':['EUR']}`)
	d.set("gus", 403, `{'do':'on','currencies':['EUR']}`)
	d.set("ada", 422, `{'do':'on','currencies':[]}`)
	d.set("ada", 422, `{'do':'on','currencies':['CHF']}`)
	d.set("ada", 422, `{'do':'on','currencies':['USD']}`)
	d.set("ada", 422, `{'do':'read'}`)
	d.post("boss", "/api/feed", `{"fed_on":true}`, 422)

	// A person has a rate for one of the days already.
	d.post("ada", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-06-16","rat_worth":1.45,"rat_note":"Our bank"}`, 200)
	x := d.set("ada", 200, `{'do':'on','currencies':['GBP','EUR']}`)
	if x["on"] != true || x["reading"] != true || fmt.Sprint(x["chosen"]) != "[EUR GBP]" {
		t.Fatal(x)
	}
	if x := d.set("ben", 403, `{'do':'off'}`); x["error"] == nil {
		t.Fatal(x)
	}
	if asked := d.read(); asked != "bank/"+ratesRecent {
		t.Fatal(asked)
	}
	// Monday's rates count from Tuesday, which is today. The one before that is
	// not needed, and that of the person stays.
	holds(t, d.get("ada", "/app/rates", 200), "[Ada]", "[European Central Bank]")
	first := []string{"EUR 2026-06-16 1.2 (2026-06-15: ECB: 1 EUR = 1.2 USD)", "GBP 2026-06-16 1.45 [Our bank]"}
	d.has(first...)
	if asked := d.read(); asked != "" {
		t.Fatal("asked again without a reason:", asked)
	}

	// In the afternoon there is another day. It counts from tomorrow.
	d.at("2026-06-16", "16:01")
	if asked := d.read(); asked != "" {
		t.Fatal("too early:", asked)
	}
	d.at("2026-06-16", "16:10")
	if asked := d.read(); asked != "bank/"+ratesDaily {
		t.Fatal(asked)
	}
	d.has(first...) // the bank is late
	d.bank.days = append([]string{"2026-06-16 1.1000 0.8800 165.00 50.0000"}, d.bank.days...)
	d.at("2026-06-16", "16:30")
	if asked := d.read(); asked != "" {
		t.Fatal("asked twice in an hour:", asked)
	}
	d.at("2026-06-16", "17:15")
	d.read()
	second := []string{first[0], "EUR 2026-06-17 1.1 (2026-06-16: ECB: 1 EUR = 1.1 USD)", first[1], "GBP 2026-06-17 1.25 (2026-06-16: ECB: 1 EUR = 1.1 USD = 0.88 GBP)"}
	d.has(second...)
	if p := d.problem(); p != "" {
		t.Fatal(p)
	}

	// Whoever changes a rate has it to themselves, and it stays.
	var list []Row
	json.Unmarshal([]byte(d.get("ada", "/api/rates", 200)), &list)
	for _, x := range list {
		if x["rat_from"] == "2026-06-17" && x["rat_code"] == "EUR" {
			d.send("ada", "PATCH", fmt.Sprintf("/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(`{"rat_version":1,"rat_note":"Seen"}`), 200)
			d.send("ada", "PATCH", fmt.Sprintf("/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(`{"rat_version":2,"rat_given":"2026-06-01"}`), 422)
			d.send("ada", "PATCH", fmt.Sprintf("/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(`{"rat_version":2,"rat_worth":1.12}`), 200)
		}
	}
	second[1] = "EUR 2026-06-17 1.12"
	d.has(second...)

	// The server was off for days. A weekend has no rates, and Friday's count.
	d.bank.days = append([]string{"2026-06-22 1.1300 0.8800 165.00 50.0000", "2026-06-19 1.1200 0.8800 165.00 50.0000", "2026-06-17 1.1100 0.8800 165.00 50.0000"}, d.bank.days...)
	d.at("2026-06-22", "18:00")
	if asked := d.read(); asked != "bank/"+ratesRecent {
		t.Fatal(asked)
	}
	d.has(first[0], second[1], "EUR 2026-06-18 1.11 (2026-06-17: ECB: 1 EUR = 1.11 USD)", "EUR 2026-06-20 1.12 (2026-06-19: ECB: 1 EUR = 1.12 USD)", "EUR 2026-06-23 1.13 (2026-06-22: ECB: 1 EUR = 1.13 USD)",
		second[2], second[3], "GBP 2026-06-18 1.26136364 (2026-06-17: ECB: 1 EUR = 1.11 USD = 0.88 GBP)", "GBP 2026-06-20 1.27272727 (2026-06-19: ECB: 1 EUR = 1.12 USD = 0.88 GBP)", "GBP 2026-06-23 1.28409091 (2026-06-22: ECB: 1 EUR = 1.13 USD = 0.88 GBP)")

	// Another currency starts with what counts today, and the others go on.
	d.set("ada", 200, `{'do':'on','currencies':['EUR','JPY']}`)
	if asked := d.read(); asked != "" {
		t.Fatal("asked within the minute:", asked)
	}
	d.at("2026-06-23", "09:00")
	d.read()
	yen := slices.DeleteFunc(d.rates(""), func(x string) bool { return !strings.HasPrefix(x, "JPY") })
	if !slices.Equal(yen, []string{"JPY 2026-06-23 0.006848485 (2026-06-22: ECB: 1 EUR = 1.13 USD = 165 JPY)"}) {
		t.Fatal(yen)
	}

	// Off is off, and the days in between are not made up for.
	d.set("ada", 200, `{'do':'off'}`)
	was := len(d.rates(""))
	d.bank.days = append([]string{"2026-06-25 1.1400 0.8800 165.00 50.0000", "2026-06-24 1.1400 0.8800 165.00 50.0000", "2026-06-23 1.1400 0.8800 165.00 50.0000"}, d.bank.days...)
	d.at("2026-06-26", "09:00")
	if asked := d.read(); asked != "" || len(d.rates("")) != was {
		t.Fatal("read while it was off:", asked)
	}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if got := d.rates(""); len(got) != was+1 || !slices.Contains(got, "EUR 2026-06-26 1.14 (2026-06-25: ECB: 1 EUR = 1.14 USD)") {
		t.Fatal(strings.Join(got, "\n"))
	}
	// It is still on after the server started again.
	d.porch.a.Close()
	d.start(false)
	d.desk = desk{t, d.porch.a}
	d.bank.days = append([]string{"2026-06-26 1.1500 0.8800 165.00 50.0000"}, d.bank.days...)
	d.at("2026-06-26", "16:06")
	if asked := d.read(); asked != "bank/"+ratesDaily || len(d.rates("")) != was+2 {
		t.Fatal(asked, d.rates(""))
	}
}

// TestDailyRatesTrouble is about a bank that does not answer, or not what it
// should.
func TestDailyRatesTrouble(t *testing.T) {
	d := newRates(t)
	d.bank.status = 503
	d.set("ada", 200, `{'do':'on','currencies':['EUR','TRY']}`)
	d.read()
	if p := d.problem(); !strings.Contains(p, "did not answer") {
		t.Fatal("somebody who turns it on hears nothing:", p)
	}
	d.bank.status = 0
	d.later(61 * time.Minute)
	d.read()
	if p := d.problem(); p != "" || len(d.rates("")) != 2 {
		t.Fatal(p, d.rates(""))
	}
	// An hour without an answer needs nobody. A day does.
	for i, bad := range []func(){
		func() { d.bank.status = 500 }, func() { d.bank.status = 302 }, func() { d.bank.status, d.bank.raw = 0, "<html>Sign in</html>" },
		func() { d.bank.raw = listOfRates("2026-06-16 0 0.8") }, func() { d.bank.raw = listOfRates("2026-06-19 1.1 0.8") }, func() { d.bank.raw = strings.Repeat(" ", mostRatesRaw+1) },
	} {
		bad()
		d.at("2026-06-16", "16:10")
		d.later(time.Duration(i) * 2 * time.Hour / 2)
		if d.read() == "" {
			t.Fatal(i, "was not asked")
		}
		if p := d.problem(); p != "" || len(d.rates("")) != 2 {
			t.Fatal(i, p, d.rates(""))
		}
	}
	d.at("2026-06-17", "16:06")
	d.read()
	if p := d.problem(); !strings.Contains(p, "not a list of rates") || strings.Contains(d.get("gus", "/api/daily-rates", 200), "European") {
		t.Fatal(p)
	}
	holds(t, d.get("ben", "/app/rates", 200), "true false The European")
	holds(t, d.get("ada", "/api/inbox", 200), `"href":"/rates"`, "not a list of rates")
	lacks(t, d.get("ben", "/api/inbox", 200), "not a list of rates")
	version := d.porch.a.state.Revision
	d.later(61 * time.Minute)
	d.read()
	if d.porch.a.state.Revision != version {
		t.Fatal("the same problem was saved twice")
	}

	// A rate that jumps is a mistake until a person says that it is not, and a
	// currency can be missing. The other ones arrive.
	d.bank.raw = ""
	d.bank.days = append([]string{"2026-06-17 1.2100 0.8000 160.00 70.0000", "2026-06-16 1.2100 0.8000 160.00 48.4000"}, d.bank.days...)
	d.later(61 * time.Minute)
	d.read()
	if p := d.problem(); !strings.Contains(p, "TRY is more than a fifth") || strings.Contains(p, "EUR") {
		t.Fatal(p)
	}
	d.has("EUR 2026-06-16 1.2 (2026-06-15: ECB: 1 EUR = 1.2 USD)", "EUR 2026-06-17 1.21 (2026-06-16: ECB: 1 EUR = 1.21 USD)", "EUR 2026-06-18 1.21 (2026-06-17: ECB: 1 EUR = 1.21 USD)",
		"TRY 2026-06-16 0.025 (2026-06-15: ECB: 1 EUR = 1.2 USD = 48 TRY)", "TRY 2026-06-17 0.025 (2026-06-16: ECB: 1 EUR = 1.21 USD = 48.4 TRY)")
	d.post("ada", "/api/rates", `{"rat_code":"TRY","rat_from":"2026-06-18","rat_worth":0.0175}`, 200)
	d.bank.days = append([]string{"2026-06-18 1.2100 0.8000 160.00 70.0000"}, d.bank.days...)
	d.at("2026-06-18", "16:10")
	d.read()
	if p := d.problem(); p != "" || !slices.Contains(d.rates(""), "TRY 2026-06-19 0.01728571 (2026-06-18: ECB: 1 EUR = 1.21 USD = 70 TRY)") {
		t.Fatal(p, d.rates(""))
	}
	// A holiday is a day without news. The bank is asked until the evening, and
	// then no more until the next working day.
	d.at("2026-06-19", "16:10")
	for d.read() != "" {
		d.later(61 * time.Minute)
	}
	if at := d.clock().In(ratesZone()).Format("02 15:04"); at < "19 22:00" || at > "20 00:59" {
		t.Fatal("asked until", at)
	}
	d.at("2026-06-22", "15:00")
	if asked := d.read(); asked != "" {
		t.Fatal(asked)
	}
	// This one the bank does not have.
	d.set("ada", 200, `{'do':'on','currencies':['EUR','TRY','AED']}`)
	d.read()
	if p := d.problem(); !strings.Contains(p, "no rate for AED") || strings.Contains(p, "TRY") {
		t.Fatal(p)
	}
	// What a person has to look at does not go away by asking again.
	d.at("2026-06-22", "16:10")
	d.read()
	if p := d.problem(); !strings.Contains(p, "no rate for AED") {
		t.Fatal(p)
	}
	d.set("ada", 200, `{'do':'on','currencies':['EUR','TRY']}`)
	if p := d.problem(); p != "" {
		t.Fatal(p)
	}
}

// A currency of the books that the bank does not have gives no rates at all.
func TestDailyRatesOtherBooks(t *testing.T) {
	d := newRates(t, `"AccountingCurrency":"USD"`, `"AccountingCurrency":"AED"`, `"TRY","AED"]`, `"TRY","USD"]`)
	d.set("ada", 200, `{'do':'on','currencies':['EUR','USD']}`)
	d.read()
	if p := d.problem(); !strings.Contains(p, "AED, the currency of your books") || len(d.rates("")) != 0 {
		t.Fatal(p, d.rates(""))
	}
}

func TestDailyRatesInEuros(t *testing.T) {
	d := newRates(t, `"AccountingCurrency":"USD"`, `"AccountingCurrency":"EUR"`, `"enum":["EUR","GBP"`, `"enum":["USD","GBP"`)
	d.set("ada", 200, `{'do':'on','currencies':['GBP','USD']}`)
	d.read()
	d.has("GBP 2026-06-16 1.25 (2026-06-15: ECB: 1 EUR = 0.8 GBP)", "USD 2026-06-16 0.83333333 (2026-06-15: ECB: 1 EUR = 1.2 USD)")
}

// The first company reads the bank, and one with books in euros gets the rates
// as seen from there.
func TestDailyRatesOfCompanies(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.set("ada", 200, `{'do':'on','currencies':['EUR','GBP']}`)
	d.read()
	if got, want := d.rates("/harbour"), []string{"GBP 2026-06-16 1.25", "USD 2026-06-01 0.8", "USD 2026-06-16 0.83333333"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	holds(t, d.get("boss", "/harbour/api/daily-rates", 200), `"can":false`)
	d.post("boss", "/harbour/api/daily-rates", `{"do":"on","currencies":["GBP"]}`, 404)
}

func TestDailyRatesHours(t *testing.T) {
	at := func(text string) time.Time {
		x, e := time.ParseInLocation("2006-01-02 15:04", text, ratesZone())
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	for _, x := range [][5]string{
		// now, last day, last asked, new, file
		{"2026-06-16 10:00", "2026-06-15", "", "", ""},
		{"2026-06-16 16:04", "2026-06-15", "", "", ""},
		{"2026-06-16 16:05", "2026-06-15", "", "", ratesDaily},
		{"2026-06-16 16:05", "2026-06-16", "", "", ""},
		{"2026-06-16 16:05", "2026-06-16", "", "yes", ratesRecent},
		{"2026-06-16 16:05", "", "", "", ratesRecent},
		{"2026-06-20 12:00", "2026-06-19", "", "", ""},
		{"2026-06-22 12:00", "2026-06-19", "", "", ""},
		{"2026-06-22 17:00", "2026-06-19", "", "", ratesDaily},
		{"2026-06-22 17:00", "2026-06-18", "", "", ratesRecent},
		{"2026-06-20 12:00", "2026-06-18", "2026-06-19 21:59", "", ratesDaily},
		{"2026-06-20 12:00", "2026-06-18", "2026-06-19 22:00", "", ""},
		// Winter, summer, and the night in which the clock changes.
		{"2026-12-28 16:05", "2026-12-24", "", "", ratesRecent},
		{"2026-03-30 16:05", "2026-03-27", "", "", ratesDaily},
		{"2026-03-30 16:04", "2026-03-27", "", "", ""},
	} {
		asked := ""
		if x[2] != "" {
			asked = at(x[2]).UTC().Format(time.RFC3339)
		}
		if got := dailyDue(at(x[0]).UTC(), x[1], asked, x[3] != ""); got != x[4] {
			t.Errorf("%v: %q", x, got)
		}
	}
	if got := ratesReady("2026-03-29").In(ratesZone()).Format("02 15:04"); got != "29 16:05" {
		t.Error("on the day the clock changes:", got)
	}
}

func TestReadRates(t *testing.T) {
	list := listOfRates("2026-06-16 1.1 0.88", "2026-06-15 1.2 0.8")
	days, e := readRates([]byte(list), "2026-06-16")
	if e != nil || len(days) != 2 || days[0].day != "2026-06-15" || days[1].worth["GBP"].FloatString(2) != "0.88" {
		t.Fatal(days, e)
	}
	for _, x := range [][2]string{
		{"2026-06-16", "2026-06-17"}, {"2026-06-16", "2026-06-15"}, {"2026-06-16", "16-06-2026"}, {"2026-06-16", "2026-06-31"},
		{"'1.1'", "'-1.1'"}, {"'1.1'", "'0.0'"}, {"'1.1'", "'1e9'"}, {"'1.1'", "'11/10'"}, {"'1.1'", "'NaN'"}, {"'1.1'", "''"}, {"'1.1'", "'1,1'"}, {"'1.1'", "'0x10'"},
		{"'USD'", "'GBP'"}, {"'USD'", "'EUR'"}, {"'USD'", "'US'"}, {"gesmes:Envelope", "gesmes:Other"}, {"</Cube>", ""},
	} {
		if _, e := readRates([]byte(strings.ReplaceAll(list, x[0], x[1])), "2026-06-16"); e == nil {
			t.Errorf("%s in place of %s was accepted", x[1], x[0])
		}
	}
	for _, raw := range []string{"", "[]", "<html></html>", `<!DOCTYPE x [<!ENTITY a "b">]><Envelope><Cube><Cube time="&a;"/></Cube></Envelope>`} {
		if _, e := readRates([]byte(raw), "2026-06-16"); e == nil {
			t.Error("accepted", raw)
		}
	}
}
