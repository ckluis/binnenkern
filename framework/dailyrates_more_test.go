package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func (d *ratesDesk) listed() string { return strings.Join(d.rates(""), "\n") }

// hook runs something while the answer of the bank is on its way.
func (d *ratesDesk) hook(t *testing.T, during func(path string)) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		during(r.URL.Path)
		d.bank.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	d.porch.a.opt.RatesAddress = s.URL + "/bank/"
}
func (d *ratesDesk) row(prefix, code, from string) Row {
	var list []Row
	json.Unmarshal([]byte(d.get("boss", prefix+"/api/rates", 200)), &list)
	for _, x := range list {
		if x["rat_code"] == code && x["rat_from"] == from {
			return x
		}
	}
	d.porch.t.Fatal("no row", code, from, list)
	return nil
}

// A list that stands still for three weeks is never a problem.
func TestRatesStale(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	for day := 16; day <= 30; day++ {
		for _, clock := range []string{"16:10", "18:00", "22:30"} {
			d.at(fmt.Sprintf("2026-06-%02d", day), clock)
			d.read()
		}
	}
	x := d.shown()
	if x["problem"] == "" {
		t.Error("two weeks without news and nobody hears of it")
	}
}

// The first answer is months old.
func TestRatesStaleAtStart(t *testing.T) {
	d := newRates(t)
	d.bank.days = []string{"2026-02-02 1.2000 0.8000"}
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if d.problem() == "" {
		t.Error("a rate of four months ago was taken and nobody hears of it")
	}
}

// A currency that is added while the short file is on its way.
func TestRatesAddedMeanwhile(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-16 1.2100 0.8000 160.00 48.0000"}, d.bank.days...)
	d.at("2026-06-16", "16:10")
	var once sync.Once
	d.hook(t, func(string) { once.Do(func() { d.set("ada", 200, `{'do':'on','currencies':['EUR','GBP']}`) }) })
	d.read()
	d.later(2 * time.Hour)
	d.read()
	if !strings.Contains(d.listed(), "GBP 2026-06-16") {
		t.Error("the new currency has no rate for today, and nobody hears of it:", d.problem())
	}
}

// Friday was missed, and on Monday the bank is a few minutes early.
func TestRatesLostDay(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-18 1.2000 0.8"}, d.bank.days...)
	d.at("2026-06-18", "16:10")
	d.read()
	d.bank.status = 503
	d.at("2026-06-19", "16:10")
	d.read()
	d.bank.status = 0
	d.bank.days = append([]string{"2026-06-22 1.2200 0.8", "2026-06-19 1.2100 0.8"}, d.bank.days...)
	d.at("2026-06-22", "16:02")
	d.read()
	d.at("2026-06-22", "23:30")
	d.read()
	d.at("2026-06-23", "17:30")
	d.read()
	if !strings.Contains(d.listed(), "EUR 2026-06-20 1.21") {
		t.Error("the rate of Friday is lost for good")
	}
}

// Who does what the inbox asks still has it there, and an extra currency makes
// a problem go away that is still there.
func TestRatesProblems(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['TRY']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-19 1.2000 0.8000 160.00 90.0000"}, d.bank.days...)
	d.at("2026-06-19", "16:10")
	d.read()
	d.post("ada", "/api/rates", `{"rat_code":"TRY","rat_from":"2026-06-20","rat_worth":0.0134}`, 200)
	d.set("ada", 200, `{'do':'read'}`)
	d.later(2 * time.Minute)
	if e := d.porch.a.readDailyRates(t.Context(), true); e != nil {
		t.Fatal(e)
	}
	d.at("2026-06-21", "12:00")
	d.read()
	if d.problem() != "" {
		t.Error("entered the right rate, asked again, and two days later it still says:", d.problem())
	}
}
func TestRatesProblemHidden(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['TRY']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-19 1.2000 0.8000 160.00 90.0000"}, d.bank.days...)
	d.at("2026-06-19", "16:10")
	d.read()
	d.set("ada", 200, `{'do':'on','currencies':['TRY','EUR']}`)
	d.later(2 * time.Minute)
	d.porch.a.readDailyRates(t.Context(), true)
	if d.problem() == "" {
		t.Error("the lira still has no new rate, and the problem is gone after adding a currency")
	}
}

// A jump that nobody looks at is taken after a month.
func TestRatesJumpWaits(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['TRY']}`)
	d.read()
	at := time.Date(2026, 6, 17, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 34; i++ {
		day := dayText(at.AddDate(0, 0, i))
		if !working(at.AddDate(0, 0, i)) {
			continue
		}
		d.bank.days = append([]string{day + " 1.2000 0.8000 160.00 480.0000"}, d.bank.days...)
		d.at(day, "16:10")
		d.read()
		if strings.Contains(d.listed(), "0.0025") {
			t.Errorf("a rate ten times as low was taken on %s without anybody: problem %q\n%s", day, d.problem(), d.listed())
			return
		}
	}
}

// One short failure right after a holiday.
func TestRatesHoliday(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	d.bank.days = append([]string{"2026-06-18 1.2000 0.8"}, d.bank.days...)
	d.at("2026-06-18", "16:10")
	d.read()
	d.at("2026-06-19", "22:10") // Friday is a holiday
	d.read()
	d.bank.status = 503
	d.at("2026-06-22", "16:06")
	d.read()
	if d.problem() != "" {
		t.Error("the bank is away for one minute:", d.problem())
	}
}

// A person in a company with other books changes a rate there.
func TestRatesCompanyEdit(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.set("ada", 200, `{'do':'on','currencies':['GBP']}`)
	d.read()
	x := d.row("/harbour", "GBP", "2026-06-16")
	d.send("boss", "PATCH", fmt.Sprintf("/harbour/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(fmt.Sprintf(`{"rat_version":%v,"rat_worth":1.33}`, x["rat_version"])), 200)
	// Finance now lets the euro arrive as well.
	d.set("ada", 200, `{'do':'on','currencies':['EUR','GBP']}`)
	d.later(61 * time.Minute)
	d.read()
	if d.row("/harbour", "GBP", "2026-06-16")["rat_worth"] != 1.33 {
		t.Error("the rate that a person changed in Harbour was overwritten")
	}
}

// The same by nothing but the daily work: a person in Harbour corrects the rate
// of the pound for tomorrow, before that of the euro arrives.
func TestRatesCompanyTyped(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-06-17","rat_worth":1.45}`, 200)
	d.set("ada", 200, `{'do':'on','currencies':['EUR','GBP']}`)
	d.read()
	x := d.row("/harbour", "GBP", "2026-06-17")
	d.send("boss", "PATCH", fmt.Sprintf("/harbour/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(fmt.Sprintf(`{"rat_version":%v,"rat_worth":1.11}`, x["rat_version"])), 200)
	d.bank.days = append([]string{"2026-06-16 1.2100 0.8000 160.00 48.0000"}, d.bank.days...)
	d.at("2026-06-16", "17:10")
	d.read()
	if d.row("/harbour", "GBP", "2026-06-17")["rat_worth"] != 1.11 {
		t.Error("the rate that a person typed in Harbour was overwritten because the euro arrived")
	}
}

// A company with the same books changes a rate that arrived.
func TestRatesCompanySame(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour"}`, 200)
	d.set("ada", 200, `{'do':'on','currencies':['GBP']}`)
	d.read()
	x := d.row("/harbour", "GBP", "2026-06-16")
	d.send("boss", "PATCH", fmt.Sprintf("/harbour/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(fmt.Sprintf(`{"rat_version":%v,"rat_worth":1.51}`, x["rat_version"])), 200)
	if d.row("", "GBP", "2026-06-16")["rat_given"] != nil {
		t.Error("the changed rate still says that the bank published it")
	}
}

// Two servers on one database.
func TestRatesTwo(t *testing.T) {
	if os.Getenv("BK_CURRENCY_TEST_DATABASE") == "" {
		t.Skip()
	}
	d := newRates(t)
	b, e := Open(d.o)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	d.set("ada", 200, `{'do':'on','currencies':['EUR','GBP','JPY']}`)
	for round := range 4 {
		var wg sync.WaitGroup
		for _, a := range []*Engine{d.porch.a, b, d.porch.a, b} {
			wg.Go(func() {
				if e := a.readDailyRates(t.Context(), false); e != nil {
					t.Error(round, e)
				}
			})
		}
		wg.Wait()
		day := []string{"2026-06-16", "2026-06-17", "2026-06-18", "2026-06-19"}[round]
		d.bank.mu.Lock()
		d.bank.days = append([]string{day + " 1.2100 0.8000 160.00 48.0000"}, d.bank.days...)
		d.bank.mu.Unlock()
		d.at(day, "17:10")
	}
	if n := len(d.rates("")); n != 12 {
		t.Error(n)
	}
}

// The same edit, and then only a restart. The feed is not needed for this one.
func TestRatesCompanyRestart(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/rates", `{"rat_code":"EUR","rat_from":"2026-06-01","rat_worth":1.25}`, 200)
	d.post("boss", "/api/companies", `{"name":"Harbour","word":"harbour","currency":"EUR"}`, 200)
	d.post("ada", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-06-16","rat_worth":1.45}`, 200)
	x := d.row("/harbour", "GBP", "2026-06-16")
	d.send("boss", "PATCH", fmt.Sprintf("/harbour/api/rates/%v", x["rat_id"]), "application/json", strings.NewReader(fmt.Sprintf(`{"rat_version":%v,"rat_worth":1.11}`, x["rat_version"])), 200)
	d.porch.a.Close()
	d.start(false)
	d.desk = desk{t, d.porch.a}
	d.post("ada", "/api/rates", `{"rat_code":"JPY","rat_from":"2026-06-16","rat_worth":0.007}`, 200)
	if d.row("/harbour", "GBP", "2026-06-16")["rat_worth"] != 1.11 {
		t.Error("overwritten after a restart")
	}
}

// Everybody who can read rates also reads the problem.
func TestRatesProblemSeen(t *testing.T) {
	d := newRates(t)
	d.bank.status = 503
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	if s := d.get("ben", "/api/daily-rates", 200); strings.Contains(s, "did not answer") || !strings.Contains(s, `"on":true`) {
		t.Error("a clerk who may not act reads the problem:", s[len(s)-160:])
	}
}
