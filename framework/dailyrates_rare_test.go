package binnenkern

import (
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// A rate that is far from the one before it waits for a person. What is compared
// is the last rate before its day, whatever the order in which they are kept.
func TestRatesThatLeap(t *testing.T) {
	rate := func(text string) *big.Rat { x, _ := new(big.Rat).SetString(text); return x }
	have := func(pairs ...string) (out []aRate) {
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, aRate{pairs[i], rate(pairs[i+1])})
		}
		return out
	}
	const day = "2026-06-30"
	for name, x := range map[string]struct {
		have  []aRate
		worth string
		waits bool
		leaps bool
	}{
		"nothing before it":          {nil, "5", false, false},
		"close":                      {have("2026-06-29", "1"), "1.1", false, false},
		"a fifth more":               {have("2026-06-29", "1"), "1.2", false, false},
		"more than a fifth":          {have("2026-06-29", "1"), "1.2001", false, true},
		"a fifth less":               {have("2026-06-29", "1.2"), "1", false, false},
		"more than a fifth less":     {have("2026-06-29", "1.2001"), "1", false, true},
		"the last one counts":        {have("2026-06-29", "2", "2026-06-20", "1"), "2.1", false, false},
		"not the first one":          {have("2026-06-20", "1", "2026-06-29", "2"), "1", false, true},
		"one of the day itself":      {have("2026-06-29", "1", day, "5"), "1", false, false},
		"only one of the day itself": {have(day, "5"), "1", false, false},
		"one for later":              {have("2026-06-29", "1", "2026-07-02", "5"), "1", false, false},
		"thirty days ago":            {have("2026-05-31", "1"), "2", false, true},
		"longer ago":                 {have("2026-05-30", "1"), "2", false, false},
		"longer ago, and one waits":  {have("2026-05-30", "1"), "2", true, true},
		"nothing worth":              {have("2026-06-29", "0"), "2", false, false},
	} {
		if got := leaps(x.have, day, rate(x.worth), x.waits); got != x.leaps {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestRatesCountDays(t *testing.T) {
	for _, x := range []struct {
		day, until string
		want       int
	}{{"2026-06-15", "2026-06-15", 0}, {"2026-06-15", "2026-06-16", 1}, {"2026-06-15", "2026-06-17", 2}, {"2026-06-12", "2026-06-15", 1}, {"2026-06-12", "2026-06-14", 0}, {"2026-06-16", "2026-06-15", 0}, {"2026-06-15", "2026-12-15", mostBehind + 1}, {"", "2026-06-15", 0}} {
		if got := daysBehind(x.day, x.until); got != x.want {
			t.Errorf("%s until %s: %d", x.day, x.until, got)
		}
	}
	// A person sees one thing per currency, from the first day on.
	p := problemsIn("?missing GBP20260610,TRY20260612;?leapt JPY20260611")
	p.mark(p.leapt, "GBP", "2026-06-20")
	p.mark(p.leapt, "EUR", "2026-06-21")
	p.settle("TRY")
	if got := p.text("USD"); got != "?leapt EUR20260621,GBP20260610,JPY20260611" {
		t.Fatal(got)
	}
	if got := skippedText([]aSkipped{{"GBP", "2026-06-12", "2"}, {"EUR", "2026-06-12", "1"}, {"GBP", "2026-06-11", "3"}, {"EUR", "2026-06-12", "1"}}); got != "GBP2026-06-11=3,EUR2026-06-12=1,GBP2026-06-12=2" {
		t.Fatal(got)
	}
}

// One thing that makes no sense is reason to use nothing of a file.
func TestReadRatesWhole(t *testing.T) {
	good := listOfRates("2026-06-15 1.2 0.8", "2026-06-16 1.1 0.88")
	if days, e := readRates([]byte(good), "2026-06-16"); e != nil || days[0].day != "2026-06-15" || days[0].worth["EUR"].Cmp(big.NewRat(1, 1)) != 0 {
		t.Fatal(days, e)
	}
	for _, raw := range []string{
		strings.Replace(good, "time='2026-06-15'", "time='2026-6-15'", 1), strings.Replace(good, "time='2026-06-15'", "time='15 June'", 1), strings.Replace(good, "time='2026-06-15'", "", 1),
		strings.ReplaceAll(good, "Envelope", "Letter"), listOfRates(), listOfRates("2026-06-15 1.2 0.8", "2026-06-16"), good[:len(good)/2],
		strings.Replace(good, "'1.2'", "'1.2.3'", 1), strings.Replace(good, "'1.2'", "'0'", 1), strings.Replace(good, "'1.2'", "'.'", 1), good + strings.Repeat(" ", mostRatesRaw),
	} {
		if days, e := readRates([]byte(raw), "2026-06-16"); e == nil || e.Error() != ratesWrong {
			t.Errorf("read %v from %.300s", days, raw)
		}
	}
}

func TestRatesPage(t *testing.T) {
	d := newRates(t)
	d.post("boss", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-06-01","rat_worth":1.45}`, 200)
	// Who turns it on finds the currencies they use chosen already.
	about := func(x Row, code string) Row {
		for _, y := range x["currencies"].([]any) {
			if y := y.(map[string]any); y["code"] == code {
				return y
			}
		}
		t.Fatal("no", code)
		return nil
	}
	x := d.shown()
	if x["on"] != false || x["reading"] != false || about(x, "GBP")["known"] != true || about(x, "EUR")["known"] == true || about(x, "EUR")["given"] != true || about(x, "GBP")["given"] != true || about(x, "AED")["given"] != false || x["offered"] != true {
		t.Fatal(x)
	}
	// A form goes back to its page, and a program gets an answer.
	w, head := d.send("ada", "POST", "/api/daily-rates", "application/x-www-form-urlencoded", strings.NewReader(url.Values{"do": {"on"}, "currency": {"GBP", "EUR", "GBP"}}.Encode()), 200)
	holds(t, w, `"chosen":["EUR","GBP"]`, `"on":true`, `"reading":true`)
	lacks(t, w, `"known":true`)
	if head["Location"] != nil {
		t.Fatal(head)
	}
	d.send("ada", "POST", "/api/daily-rates", "application/json", strings.NewReader(`[`), 400)
	if _, head := d.send("ada", "DELETE", "/api/daily-rates", "", nil, 405); fmt.Sprint(head["Allow"]) != "[GET, POST]" {
		t.Fatal(head)
	}
	d.set("ada", 422, `{'do':'guess'}`)
	// The same choice again changes nothing, and a new one reads from the start.
	version := d.porch.a.state.Revision
	d.set("ada", 200, `{'do':'on','currencies':['GBP','EUR']}`)
	if d.porch.a.state.Revision != version {
		t.Fatal("saved without a reason")
	}
	d.set("ada", 200, `{'do':'on','currencies':['GBP','JPY']}`)
	if got := d.porch.a.state.find("feed", 1); got["new"] != "GBP,JPY" || got["codes"] != "GBP,JPY" || got["usr_fk"] != 1.0 {
		t.Fatal(got)
	}
	d.read()
	if got := d.porch.a.state.find("feed", 1); got["new"] != nil || got["day"] != "2026-06-15" {
		t.Fatal(got)
	}
	d.set("ada", 200, `{'do':'on','currencies':['GBP','JPY','EUR']}`)
	if got := d.porch.a.state.find("feed", 1)["new"]; got != "EUR" {
		t.Fatal(got)
	}
	d.set("ada", 200, `{'do':'off'}`)
	if got := d.porch.a.state.find("feed", 1); got["on"] != false || got["new"] != nil || d.shown()["reading"] != false {
		t.Fatal(got)
	}
}

// A person who asks does not wait for the next hour, and the bank is not asked
// more than once a minute.
func TestRatesAskedByHand(t *testing.T) {
	d := newRates(t)
	d.set("ada", 200, `{'do':'on','currencies':['EUR']}`)
	d.read()
	ask := func() string {
		d.bank.asked = nil
		if e := d.porch.a.readDailyRates(t.Context(), true); e != nil {
			t.Fatal(e)
		}
		return strings.Join(d.bank.asked, " ")
	}
	if got := ask(); got != "" {
		t.Fatal("asked again within the minute:", got)
	}
	d.later(time.Minute)
	if got := ask(); got != "bank/"+ratesDaily {
		t.Fatal(got)
	}
	d.later(59 * time.Second)
	if got := ask(); got != "" {
		t.Fatal(got)
	}
	// The short file skips a day that nobody read, so the long one follows.
	d.bank.days = append([]string{"2026-06-17 1.2100 0.8000 160.00 48.0000", "2026-06-16 1.2000 0.8000 160.00 48.0000"}, d.bank.days...)
	d.at("2026-06-17", "16:10")
	if got := ask(); got != "bank/"+ratesRecent {
		t.Fatal(got)
	}
	d.has("EUR 2026-06-16 1.2 (2026-06-15: ECB: 1 EUR = 1.2 USD)", "EUR 2026-06-17 1.2 (2026-06-16: ECB: 1 EUR = 1.2 USD)", "EUR 2026-06-18 1.21 (2026-06-17: ECB: 1 EUR = 1.21 USD)")
	// What is off is not asked for, whoever wants it.
	d.set("ada", 200, `{'do':'off'}`)
	d.later(2 * time.Hour)
	if got := ask(); got != "" {
		t.Fatal(got)
	}
}

// Rates of closed days are named until somebody enters them, with only those of
// currencies that still arrive.
func TestRatesLeftOut(t *testing.T) {
	d := newClosing(t)
	a := d.porch.a.dailyRates()
	s := d.porch.a.state.clone()
	left := func(codes, skipped string) string {
		x := Row{a.codes: codes, a.skipped: skipped}
		return skippedText(a.left(&s, x))
	}
	d.post("boss", "/api/rates", `{"rat_code":"GBP","rat_from":"2026-06-11","rat_worth":1.45}`, 200)
	s = d.porch.a.state.clone()
	all := "GBP2026-06-11=3,EUR2026-06-12=1,GBP2026-06-12=2,nonsense,EUR2026-06-1=4,EUR2026-06-13"
	if got := left("EUR,GBP", all); got != "EUR2026-06-12=1,GBP2026-06-12=2" {
		t.Fatal(got)
	}
	if got := left("GBP", all); got != "GBP2026-06-12=2" {
		t.Fatal(got)
	}
	if got := left("EUR,GBP", ""); got != "" {
		t.Fatal(got)
	}
	a.skipped = ""
	if got := left("EUR,GBP", all); got != "" {
		t.Fatal(got)
	}
	if got := a.open(Row{a.problem: "?missing GBP20260610,TRY20260612;?leapt JPY20260611", a.codes: "TRY"}); got != "?missing TRY20260612" {
		t.Fatal(got)
	}
	if !slices.Contains(codesIn("EUR,GBP"), "GBP") || len(codesIn("")) != 0 {
		t.Fatal("codes are read wrong")
	}
}
