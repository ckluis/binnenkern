package binnenkern_test

import (
	"fmt"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Loans and capital between two companies are no part of the figures together,
// and a part of a company can belong to others.
func TestCompaniesOwnEachOther(t *testing.T) {
	for _, x := range [][3]string{
		{`"Reclaim":13}`, `"Reclaim":13,"Between":[[61,11]]}`, "Between"},
		{`"Reclaim":13}`, `"Reclaim":13,"Between":[[61,61]]}`, "Between"},
		{`"Reclaim":13}`, `"Reclaim":13,"Exchange":61,"Between":[[61,62]]}`, "Between"},
		{`"Reclaim":13}`, `"Reclaim":13,"Between":[[61,0]]}`, "Between"},
		{`"Several":[`, `"Stakes":{"Resource":"customers","Company":"cus_firm","Share":"stk_share","From":"stk_day"},"Several":[`, "Stakes"},
		{`"Several":[`, `"Stakes":{"Resource":"stakes","Company":"stk_firm","Share":"stk_day","From":"stk_day"},"Several":[`, "Stakes"},
	} {
		a, e := bk.Open(bk.Options{Dir: partners(t, x[0], x[1])})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
	a, stop, _ := associated(t, `"Reclaim":13}`, `"Reclaim":13,"Between":[[61,62],[63,64]]}`,
		`"Several":[`, `"Stakes":{"Resource":"stakes","Company":"stk_firm","Share":"stk_share","From":"stk_day"},"Several":[`)
	defer stop()
	for i, x := range [][2]string{{"Lent", "Asset"}, {"Borrowed", "Debt"}, {"Shares", "Asset"}, {"Capital of ours", "Equity"}} {
		has(t, a.do("POST", "/api/accounts", fmt.Sprintf(`{"lac_name":%q,"lac_type":%q}`, x[0], x[1]), 200), fmt.Sprintf(`"lac_id":%d`, 61+i))
	}
	entry := func(at, day, word string, debit, credit int, amount float64) {
		t.Helper()
		a.do("POST", at+"/api/entries", fmt.Sprintf(`{"ent_name":"Entry","ent_day":%q,"ent_word":%s,"entry_lines":[{"eln_lac_fk":%d,"eln_debit":%v},{"eln_lac_fk":%d,"eln_credit":%v}]}`, day, word, debit, amount, credit, amount), 200)
	}
	const to, from, there = `"harbour"`, `"first"`, "/harbour"
	// left is an account in all companies together, without what is between them.
	left := func(period, account string, want float64) string {
		t.Helper()
		page := a.do("GET", "/app/sum?period="+period, "", 200)
		total := 0.0
		accounts, _, _ := strings.Cut(page, ";")
		for _, part := range strings.Split(accounts, " | ")[1:] {
			var id string
			var sum, less, during float64
			if _, e := fmt.Sscan(part, &id, &sum, &less, &during); e != nil {
				t.Fatal(e, part)
			}
			total += less
			if id == account && sum+less != want {
				t.Errorf("account %s through %s: %v instead of %v", id, period, sum+less, want)
			}
		}
		if total != 0 {
			t.Errorf("what is left out in %s adds up to %v", period, total)
		}
		return page
	}
	// A loan that only the lender has booked stays, until the other has it too.
	entry("", "2026-01-05", to, 61, 10, 500)
	has(t, left("2026-01", "61", 500), "; 61 Tools &amp; Co>Harbour 500 0 500;")
	entry(there, "2026-02-05", from, 10, 62, 500)
	has(t, left("2026-02", "61", 0), "; 61 Tools &amp; Co>Harbour 500 500 0;")
	left("2026-02", "62", 0)
	// The month before does not know about it.
	left("2026-01", "61", 500)
	// The other way as well, where only the borrower has booked it.
	entry("", "2026-03-05", to, 10, 62, 40)
	has(t, left("2026-03", "62", -40), " 61 Tools &amp; Co>Harbour 500 500 0; 61 Harbour>Tools &amp; Co 0 40 -40;")
	left("2026-03", "61", 0)
	entry(there, "2026-03-06", from, 61, 10, 40)
	left("2026-03", "62", 0)
	// Shares that cost more than the capital behind them: the rest stays.
	entry("", "2026-04-01", to, 63, 10, 1000)
	entry(there, "2026-04-01", from, 10, 64, 800)
	has(t, left("2026-04", "63", 200), " 63 Tools &amp; Co>Harbour 1000 800 200;")
	left("2026-04", "64", 0)

	// Nobody wrote down who owns it, so it is all of the group.
	has(t, left("2026-04", "10", -200), "Harbour owned 100", "others false")
	a.do("POST", "/api/stakes", `{"stk_firm":"harbour","stk_share":80,"stk_day":"2026-05-01"}`, 200)
	a.do("POST", "/api/stakes", `{"stk_firm":"harbour","stk_share":62.5,"stk_day":"2026-07-01"}`, 200)
	// A share of nobody, or one in another company, would count for nothing.
	a.do("POST", "/api/stakes", `{"stk_firm":"harbor","stk_share":80,"stk_day":"2026-05-01"}`, 422)
	a.do("POST", "/api/stakes", `{"stk_firm":"first","stk_share":80,"stk_day":"2026-05-01"}`, 422)
	a.do("POST", there+"/api/stakes", `{"stk_firm":"harbour","stk_share":80,"stk_day":"2026-05-01"}`, 422)
	entry(there, "2026-05-10", "null", 10, 40, 1000)
	entry(there, "2026-05-11", "null", 60, 10, 200)
	has(t, left("2026-04", "63", 200), "Tools &amp; Co owned 100 Harbour owned 100")
	// The bank went from 1260 to 2060 there, and the result is 800.
	has(t, left("2026-05", "40", -1000), "Harbour owned 80 others true [0 252] 252.")
	has(t, left("2026-07", "40", -1000), "Harbour owned 62.5 others true [0 472.5] 472.5.")
}
