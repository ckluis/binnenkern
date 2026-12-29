package binnenkern

import (
	"fmt"
	"slices"
	"strings"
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
