package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// newClosing has months that can be closed.
func newClosing(t *testing.T) *ratesDesk {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	id := func(p string) string { return field(p+"_id", "integer", "") + "," + field(p+"_version", "integer", "") }
	return newRates(t,
		`[{"route":"users"`, `[{"route":"months","table":"month_mon","fields":[`+id("mon")+","+field("mon_end", "date", `,"unique":true`)+`]},{"route":"entries","table":"entry_ent","fields":[`+id("ent")+","+field("ent_date", "date", "")+`]},{"route":"users"`,
		`"fed_usr_fk","label"`, `"fed_left","label":"left","type":"string","description":"A field.","optional":true},{"name":"fed_usr_fk","label"`,
		`"Page":"rates",`, `"Page":"rates","Lock":"books",`,
		`"Person":"fed_usr_fk"`, `"Person":"fed_usr_fk","Skipped":"fed_left"`,
		`"IdentityResource":"users"`, `"Locks":{"books":{"Resource":"months","Date":"mon_end","Dates":["ent_date"]}},"IdentityResource":"users"`)
}

// away starts with a rate of 15 June. The server is off until 2 July.
func (d *ratesDesk) away(codes string) {
	d.set("ada", 200, `{'do':'on','currencies':[`+codes+`]}`)
	d.read()
	d.bank.days = append([]string{"2026-07-01 1.1500 0.8000 160.00 48.0000", "2026-06-30 1.1400 0.8000 160.00 48.0000", "2026-06-29 1.1300 0.8000 160.00 48.0000"}, d.bank.days...)
	d.at("2026-07-02", "09:00")
}
func (d *ratesDesk) skipped() string {
	out := []string{}
	list, _ := d.shown()["skipped"].([]any)
	for _, x := range list {
		y := x.(map[string]any)
		out = append(out, fmt.Sprint(y["currency"], " ", y["from"], " ", y["worth"]))
	}
	return strings.Join(out, ", ")
}
func (d *ratesDesk) euros() string {
	list := slices.DeleteFunc(d.rates(""), func(x string) bool { return !strings.HasPrefix(x, "EUR") })
	for i, x := range list {
		list[i], _, _ = strings.Cut(strings.TrimPrefix(x, "EUR "), " (")
	}
	return strings.Join(list, ", ")
}

func TestRatesClosed(t *testing.T) {
	d := newClosing(t)
	d.away(`'EUR'`)
	d.post("boss", "/api/months", `{"mon_end":"2026-06-30"}`, 200)
	d.read()
	// The rate of 30 June counts from 1 July, which is open.
	if got := d.euros(); got != "2026-06-16 1.2, 2026-07-01 1.14, 2026-07-02 1.15" {
		t.Fatal(got)
	}
	if got := d.skipped(); got != "EUR 2026-06-30 1.13" {
		t.Fatal(got)
	}
	if p := d.problem(); p != "" {
		t.Fatal(p)
	}
	// Whoever cannot do anything about it does not see it.
	holds(t, d.get("ben", "/api/daily-rates", 200), `"skipped":[]`)
	// It is gone as soon as somebody enters it.
	d.post("ada", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-30","rat_worth":1.131}`, 200)
	if got := d.skipped(); got != "" {
		t.Fatal(got)
	}
}

// The last rate of the closed month counts on, when the next one comes later.
func TestRatesClosedWeekend(t *testing.T) {
	d := newClosing(t)
	d.away(`'EUR','GBP'`)
	d.bank.days = append([]string{"2026-07-02 1.1600 0.8000"}, d.bank.days[2:]...)
	d.at("2026-07-03", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-06-30"}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-07-01","rat_worth":1.5}`, 200)
	d.read()
	if got := d.euros(); got != "2026-06-16 1.2, 2026-07-01 1.13, 2026-07-03 1.16" {
		t.Fatal(got)
	}
	holds(t, d.listed(), "GBP 2026-07-01 1.5\n", "EUR 2026-07-01 1.13 (2026-06-29: ")
	if got := d.skipped(); got != "EUR 2026-06-30 1.13, GBP 2026-06-30 1.4125" {
		t.Fatal(got)
	}
	d.set("ben", 403, `{'do':'leave'}`)
	d.set("ada", 200, `{'do':'leave'}`)
	if got := d.skipped(); got != "" {
		t.Fatal(got)
	}
	d.at("2026-07-03", "18:00")
	d.read()
	if got := d.skipped(); got != "" {
		t.Fatal("back again:", got)
	}
}

// The rates count in the figures of every company, so its closed months do too.
func TestRatesClosedElsewhere(t *testing.T) {
	d := newClosing(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.away(`'EUR'`)
	d.post("boss", "/harbour/api/months", `{"mon_end":"2026-06-30"}`, 200)
	d.read()
	if got := d.euros(); got != "2026-06-01 1.25, 2026-06-16 1.2, 2026-07-01 1.14, 2026-07-02 1.15" {
		t.Fatal(got)
	}
	if got := d.skipped(); got != "EUR 2026-06-30 1.13" {
		t.Fatal(got)
	}
	if got := strings.Join(d.rates("/harbour"), ", "); strings.Contains(got, "2026-06-30") {
		t.Fatal(got)
	}
}

// Who starts with a currency right after closing missed nothing.
func TestRatesClosedStart(t *testing.T) {
	d := newClosing(t)
	d.at("2026-06-16", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-06-15"}`, 200)
	d.bank.days = []string{"2026-06-12 1.2000 0.8000"}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if got := d.euros() + "|" + d.skipped() + "|" + d.problem(); got != "2026-06-16 1.2||" {
		t.Fatal(got)
	}
	// A normal day goes on as always, and off forgets.
	d.bank.days = append([]string{"2026-06-16 1.2100 0.8"}, d.bank.days...)
	d.at("2026-06-16", "18:00")
	d.read()
	if got := d.euros() + "|" + d.skipped(); got != "2026-06-16 1.2, 2026-06-17 1.21|" {
		t.Fatal(got)
	}
}

func TestRatesClosedRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Page":"rates",`, `"Page":"rates","Lock":"none",`, "unknown lock"},
		{`"Person":"fed_usr_fk"`, `"Person":"fed_usr_fk","Skipped":"fed_new"`, "together"},
	} {
		a, e := Open(Options{Dir: ratesApp(t, x[0], x[1])})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func (d *ratesDesk) patch(who string, x Row, values string) {
	d.porch.t.Helper()
	d.send(who, "PATCH", fmt.Sprintf("/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(fmt.Sprintf(`{"rat_version":%v,%s}`, x["rat_version"], values)), 200)
}

// The first rate of a currency also counts before its day, so one that arrives
// for an earlier day would change closed months.
func TestRatesFirstOne(t *testing.T) {
	d := newClosing(t)
	d.at("2026-06-15", "09:00") // Monday
	d.bank.days = []string{"2026-06-12 1.1000 0.8000"}
	d.post("ada", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-15","rat_worth":1.25}`, 200)
	d.post("boss", "/api/months", `{"mon_end":"2026-05-31"}`, 200)
	may := func() string {
		a := d.porch.a
		return rateAt(a.ratesOf(&a.state, "EUR"), "2026-05-31").FloatString(4)
	}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if may() != "1.2500" || d.skipped() != "" || d.problem() != "" {
		t.Fatal(may(), d.listed(), d.skipped(), d.problem())
	}
	// The next one arrives as usual.
	d.bank.days = append([]string{"2026-06-15 1.2600 0.8000"}, d.bank.days...)
	d.at("2026-06-15", "16:10")
	d.read()
	if got := d.euros(); got != "2026-06-15 1.25, 2026-06-16 1.26" || may() != "1.2500" {
		t.Fatal(got, may())
	}
	// Somebody takes the rates out and enters a later one. What arrives before
	// that is offered.
	for _, from := range []string{"2026-06-15", "2026-06-16"} {
		x := d.row("", "EUR", from)
		d.patch("ada", x, strings.ReplaceAll(`"rat_from":"2026-06-DD"`, "DD", map[string]string{"2026-06-15": "25", "2026-06-16": "26"}[from]))
	}
	d.bank.days = append([]string{"2026-06-16 1.2700 0.8000"}, d.bank.days...)
	d.at("2026-06-16", "16:10")
	d.read()
	if got := d.skipped(); got != "EUR 2026-06-17 1.27" || may() != "1.2500" {
		t.Fatal(got, may(), d.euros())
	}
}

// One correction does not hide for a month that the bank stopped.
func TestRatesStoppedAfterCorrection(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['TRY','EUR']}`)
	d.read()
	d.patch("ada", d.row("", "TRY", "2026-06-16"), `"rat_worth":0.0251`)
	for _, day := range []string{"2026-06-16 1.2000 0.8000 160.00 48.0000", "2026-06-17 1.2000 0.8000 160.00 -"} {
		d.bank.days = append([]string{day}, d.bank.days...)
		d.at(day[:10], "16:10")
		d.read()
	}
	if d.problem() == "" {
		t.Fatal("nobody hears that the bank stopped: ", d.listed())
	}
}

// Rates come in while companies are opened and saved, also when one of them
// cannot be opened. Run it with -race.
func TestRatesBrokenCompany(t *testing.T) {
	if os.Getenv("BK_CURRENCY_TEST_DATABASE") != "" {
		t.Skip("it breaks a file")
	}
	d := newRates(t, `"frm_name","label":"frm_name","type":"string","description":"A field."`, `"frm_zone","label":"zone","type":"string","description":"A field.","optional":true},{"name":"frm_name","label":"frm_name","type":"string","description":"A field."`,
		`[{"route":"users"`, `[{"route":"months","table":"month_mon","fields":[{"name":"mon_id","label":"i","type":"integer","description":"A."},{"name":"mon_version","label":"v","type":"integer","description":"A."},{"name":"mon_end","label":"e","type":"date","description":"A."}]},{"route":"entries","table":"entry_ent","fields":[{"name":"ent_id","label":"i","type":"integer","description":"A."},{"name":"ent_version","label":"v","type":"integer","description":"A."},{"name":"ent_date","label":"e","type":"date","description":"A."}]},{"route":"users"`,
		`"fed_usr_fk","label"`, `"fed_left","label":"left","type":"string","description":"A field.","optional":true},{"name":"fed_usr_fk","label"`,
		`"Page":"rates",`, `"Page":"rates","Lock":"books",`, `"Person":"fed_usr_fk"`, `"Person":"fed_usr_fk","Skipped":"fed_left"`,
		`"IdentityResource":"users"`, `"Zone":{"Resource":"firm","Field":"frm_zone"},"Locks":{"books":{"Resource":"months","Date":"mon_end","Dates":["ent_date"]}},"IdentityResource":"users"`)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour"}`, 200)
	d.porch.a.Close()
	filepath.Walk(filepath.Dir(d.o.File), func(p string, i os.FileInfo, _ error) error {
		if strings.Contains(p, "harbour") && !i.IsDir() {
			os.WriteFile(p, []byte("{broken"), 0o600)
		}
		return nil
	})
	d.start(false)
	d.desk = desk{t, d.porch.a}
	if got := d.porch.a.ratesClosed("2026-06-15"); got != "2026-05-31" {
		t.Fatal(got)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for range 50 {
			if e := steady(func() error { return d.porch.a.readDailyRates(t.Context(), true) }); e != nil {
				t.Error(e)
			}
		}
	})
	for i := range 15 {
		d.post("boss", "/api/rates", fmt.Sprintf(`{"rat_code":"EUR","rat_from":"2026-05-%02d","rat_worth":1.2}`, i+1), 200)
	}
	wg.Wait()
}

// The store fails while the closed months of another company are read, such as
// when a connection breaks. That company stays usable.
func TestRatesClosedUnread(t *testing.T) {
	if os.Getenv("BK_CURRENCY_TEST_DATABASE") == "" {
		t.Skip("only with a database")
	}
	d := newClosing(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.away(`'EUR'`)
	d.post("boss", "/harbour/api/months", `{"mon_end":"2026-05-31"}`, 200)
	d.porch.a.Close()
	d.o.KeepRows = -1 // as for a list with very many records
	d.start(false)
	d.desk = desk{t, d.porch.a}
	m, _, e := d.porch.a.group.member("harbour")
	if e != nil {
		t.Fatal(e)
	}
	if m.state.far("months") == nil {
		t.Fatal("the months are not read from the database")
	}
	table := m.db.schema + q("month_mon")
	if _, e = m.db.Exec("ALTER TABLE " + table + " RENAME TO month_gone"); e != nil {
		t.Fatal(e)
	}
	e = steady(func() error { return d.porch.a.readDailyRates(t.Context(), false) })
	if e != nil {
		t.Fatal(e)
	}
	if _, e = m.db.Exec("ALTER TABLE " + m.db.schema + q("month_gone") + " RENAME TO month_mon"); e != nil {
		t.Fatal(e)
	}
	if !m.mu.TryLock() {
		m.mu.RUnlock() // so that the test can end
		t.Fatal("Harbour is still locked, so nobody can save there until the server starts again")
	}
	m.mu.Unlock()
	// Nobody could tell, so June counts as closed.
	if got := d.skipped(); got != "EUR 2026-06-30 1.13" {
		t.Fatal(got)
	}
}

// The list of Monday comes a day late, after Monday was closed. Its rate takes
// the place of the one of Friday, which counted until then.
func TestRatesLateList(t *testing.T) {
	d := newClosing(t)
	d.bank.days = []string{"2026-06-11 1.1900 0.8000"}
	d.at("2026-06-12", "09:00")
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-12 1.2000 0.8000"}, d.bank.days...)
	d.at("2026-06-16", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-06-15"}`, 200)
	d.read()
	if got := d.euros(); got != "2026-06-12 1.19, 2026-06-16 1.2" {
		t.Fatal(got)
	}
	d.bank.days = append([]string{"2026-06-16 1.2600 0.8000", "2026-06-15 1.2500 0.8000"}, d.bank.days...)
	d.at("2026-06-16", "16:10")
	d.read()
	if got := d.euros(); got != "2026-06-12 1.19, 2026-06-16 1.25, 2026-06-17 1.26" || d.problem() != "" {
		t.Fatal(got, d.problem())
	}
	if x := d.row("", "EUR", "2026-06-16"); x["rat_given"] != "2026-06-15" {
		t.Fatal(x)
	}
}

// A note is no rate, so what is wrong stays.
func TestRatesNoteOnly(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['TRY']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-19 1.2000 0.8000 160.00 90.0000"}, d.bank.days...)
	d.at("2026-06-19", "16:10")
	d.read()
	if d.problem() == "" {
		t.Fatal("no jump")
	}
	d.patch("ada", d.row("", "TRY", "2026-06-16"), `"rat_note":"Looks odd, I ask the bank"`)
	if d.problem() == "" {
		t.Fatal("only a note was written, and the warning is gone")
	}
	d.patch("ada", d.row("", "TRY", "2026-06-16"), `"rat_worth":0.0134`)
	if d.problem() != "" {
		t.Fatal(d.problem())
	}
}

// A person entered the rate of the first open day, so nothing is offered.
func TestRatesTypedFirst(t *testing.T) {
	d := newClosing(t)
	d.at("2026-06-16", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-06-15"}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-16","rat_worth":1.25}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.24}`, 200)
	d.bank.days = []string{"2026-06-12 1.2000 0.8000"}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if d.skipped() != "" {
		t.Error("just turned on, and the page offers to change a closed month:", d.skipped())
	}
}

// The only rate starts later, so what the bank says today is offered.
func TestRatesOnlyLater(t *testing.T) {
	d := newClosing(t)
	d.at("2026-06-16", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-05-31"}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-07-01","rat_worth":1.25}`, 200)
	d.bank.days = []string{"2026-06-15 1.1000 0.8000"}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if got := d.euros() + " | " + d.skipped(); got != "2026-07-01 1.25 | EUR 2026-06-16 1.1" {
		t.Fatal(got)
	}
}

// A late list does not replace the first rate of a currency, which counts in
// the closed months as well.
func TestRatesLateFirst(t *testing.T) {
	d := newClosing(t)
	d.at("2026-06-16", "09:00")
	d.post("boss", "/api/months", `{"mon_end":"2026-06-15"}`, 200)
	d.bank.days = []string{"2026-06-12 1.2000 0.8000"}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-16 1.2600 0.8000", "2026-06-15 1.2500 0.8000"}, d.bank.days...)
	d.at("2026-06-16", "16:10")
	d.read()
	if got := d.euros(); got != "2026-06-16 1.2, 2026-06-17 1.26" {
		t.Fatal(got)
	}
}
