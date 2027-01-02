package binnenkern

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// loaned turns the machines into loans, with interest and payments on a day.
func loaned(t *testing.T, change ...string) string {
	return machines(t, append([]string{
		`"Left":"prt_left"`, `"Left":"prt_left","Interest":"prt_interest","Undo":true`,
		`"Rest":"thg_rest",`, `"Opens":"thg_opens","Payment":"thg_pays","Interest":"thg_ahead",`,
		`"Methods":{"Even":"even","Falling":"declining"}`, `"Methods":{"Even":"even","Falling":"payment","By hand":"end"}`,
		`"Set":{"prt_status":"Booked"}}`, `"Inputs":["prt_amount","prt_interest"],"Optional":["prt_amount","prt_interest"],"Set":{"prt_status":"Booked"}},"back":{"Description":"It was a mistake.","Resource":"parts","Scope":"booked","Set":{"prt_status":"Reversed"}}`,
		`"Through":"$new.ends.enx_date"`, `"Through":"$new.ends.enx_date","Amount":"$thg_rest"`,
		`{"Set":{"thg_status":"Gone"}}`, `{"Set":{"thg_rest":0}}`,
		`{"name":"prt_left"`, `{"name":"prt_interest","label":"Interest","type":"number","description":"A field.","unit":"USD","default":0,"minimum":0},{"name":"prt_left"`,
		`{"name":"thg_through"`, `{"name":"thg_opens","label":"Opens","type":"date","description":"A field.","optional":true},{"name":"thg_ahead","label":"Ahead","type":"number","description":"A field.","unit":"USD","optional":true},{"name":"thg_pays","label":"Pays","type":"number","description":"A field.","unit":"USD","optional":true},{"name":"thg_through"`,
	}, change...)...)
}

func TestLoansAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Interest":"prt_interest"`, `"Interest":"prt_date"`, "an amount for the interest"},
		{`"Falling":"payment"`, `"Falling":"declining"`, "cannot use the method"},
		{`"Opens":"thg_opens"`, `"Opens":"thg_name"`, "a date for the first payment"},
		{`"Payment":"thg_pays"`, `"Payment":"thg_start"`, "cannot keep"},
		{`"Opens":"thg_opens"`, `"Opens":"thg_opens","Rest":"thg_rest"`, "no rest"},
		{`,"Interest":"prt_interest"`, ``, "needs a field for the interest"},
		{`,"Amount":"$thg_rest"`, ``, "selling"},
		{`"Amount":"$thg_rest"`, `"Amount":"$thg_name"`, "selling"},
	} {
		a, e := Open(Options{Dir: loaned(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) && !(x[0] == `,"Interest":"prt_interest"` && strings.Contains(e.Error(), "cannot use the method")) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Every payment has its interest, the parts add up to the loan, and what
// happens next to the plan changes only what is still to come.
func TestLoansArePaidBack(t *testing.T) {
	a, e := Open(Options{Dir: loaned(t), DatabaseURL: os.Getenv("BK_SPREADS_TEST_DATABASE"), InitDatabase: os.Getenv("BK_SPREADS_TEST_DATABASE") != "", Now: func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }})
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	defer a.Close()
	parts := func(id int) []Row {
		out := slices.Clone(a.state.where("parts", a.resource("parts").field("prt_thg_fk").Key, float64(id)))
		slices.SortFunc(out, func(x, y Row) int { return num(x["position"]) - num(y["position"]) })
		return slices.DeleteFunc(out, func(x Row) bool { return x["status"] == "Reversed" })
	}
	plan := func(id int) string {
		var out []string
		for _, x := range parts(id) {
			star := ""
			if x["status"] == "Booked" {
				star = "*"
			}
			out = append(out, fmt.Sprintf("%s%s %v+%v=%v", star, plain(x["date"])[2:], x["amount"], x["interest"], x["left"]))
		}
		return strings.Join(out, ", ")
	}
	is := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s\n got %s\nwant %s", what, got, want)
		}
	}
	thing := func(id int) Row { return a.state.find("things", id) }
	add := func(more string) {
		t.Helper()
		d.post("boss", "/api/things", `{"thg_name":"Loan",`+more+`}`, 200)
	}
	do := func(action string, id int, more string, want int) string {
		t.Helper()
		route := a.config.Actions[action].Resource
		return d.post("boss", "/api/actions/"+action, fmt.Sprintf(`{"id":%d,"version":%d%s}`, id, num(a.state.find(route, id)["version"]), more), want)
	}
	patch := func(id int, more string) {
		t.Helper()
		d.send("boss", "PATCH", fmt.Sprintf("/api/things/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"thg_version":%d,%s}`, num(thing(id)["version"]), more)), 200)
	}
	next := func(id int) int {
		for _, x := range parts(id) {
			if x["first"] == true {
				return num(x["id"])
			}
		}
		return 0
	}

	// 12,000 at 6 percent in a year is 1,032.80 a month.
	add(`"thg_price":12000,"thg_start":"2026-01-31","thg_months":12,"thg_method":"Falling","thg_rate":6`)
	list, sum, interest := parts(1), 0.0, 0.0
	for i, x := range list {
		sum, interest = tidy(sum+x["amount"].(float64)), tidy(interest+x["interest"].(float64))
		if pay := tidy(x["amount"].(float64) + x["interest"].(float64)); pay != 1032.8 && i < 11 {
			t.Errorf("payment %d is %v", i+1, pay)
		}
	}
	if len(list) != 12 || sum != 12000 || interest != 393.58 || list[0]["date"] != "2026-02-28" || list[1]["date"] != "2026-03-31" || list[11]["date"] != "2027-01-31" || thing(1)["pays"] != 1032.8 || thing(1)["ahead"] != 393.58 {
		t.Fatal(len(list), sum, interest, plan(1), thing(1))
	}
	// The payment stays the same to the cent after every booking.
	for i := 0; i < 11; i++ {
		x := a.state.find("parts", next(1))
		if pay := tidy(x["amount"].(float64) + x["interest"].(float64)); pay != 1032.8 {
			t.Errorf("payment %d became %v", i+1, pay)
		}
		do("book", next(1), "", 200)
	}
	if x := thing(1); tidy(x["value"].(float64)+parts(1)[11]["interest"].(float64)) != x["pays"] {
		t.Error(plan(1))
	}
	do("book", next(1), "", 200)
	if thing(1)["value"] != 0.0 || thing(1)["next"] != nil || thing(1)["pays"] != nil {
		t.Fatal(thing(1))
	}

	// The same part each time, each quarter. The first stretch counts by its days.
	add(`"thg_price":3000,"thg_start":"2026-10-01","thg_opens":"2026-12-31","thg_months":9,"thg_every":"Quarter","thg_rate":10`)
	is("even parts", plan(2), "26-12-31 1000+74.79=2000, 27-03-31 1000+50=1000, 27-06-30 1000+25=0")
	// All of it at the end, and no interest at all.
	add(`"thg_price":1000,"thg_start":"2026-11-15","thg_months":3,"thg_method":"By hand","thg_rate":12`)
	is("at the end", plan(3), "26-12-15 0+10=1000, 27-01-15 0+10=1000, 27-02-15 1000+10=0")
	add(`"thg_price":100,"thg_start":"2026-12-01","thg_months":3,"thg_method":"Falling","thg_rate":0`)
	is("without interest", plan(4), "27-01-01 33.33+0=66.67, 27-02-01 33.33+0=33.34, 27-03-01 33.34+0=0")

	// Something extra goes off at once, with the interest up to that day.
	add(`"thg_price":1200,"thg_start":"2026-11-01","thg_months":4,"thg_rate":12`)
	is("before", plan(5), "26-12-01 300+12=900, 27-01-01 300+9=600, 27-02-01 300+6=300, 27-03-01 300+3=0")
	patch(5, `"thg_rest":300`)
	if s := do("sell", 5, `,"enx_date":"2026-12-10"`, 422); !strings.Contains(s, "Dec 1, 2026 first") {
		t.Fatal(s)
	}
	do("book", next(5), "", 200)
	do("sell", 5, `,"enx_date":"2026-10-10"`, 422)
	patch(5, `"thg_rest":901`)
	if s := do("sell", 5, `,"enx_date":"2026-12-10"`, 422); !strings.Contains(s, "still open") {
		t.Fatal(s)
	}
	patch(5, `"thg_rest":300`)
	do("sell", 5, `,"enx_date":"2026-12-10"`, 200)
	is("after something extra", plan(5), "*26-12-01 300+12=900, *26-12-10 300+2.66=600, 27-01-01 200+4.34=400, 27-02-01 200+4=200, 27-03-01 200+2=0")
	// On the day of a payment there is no interest left to pay.
	do("back", num(parts(5)[0]["id"]), "", 422)
	do("back", num(parts(5)[1]["id"]), "", 200)
	is("taken back", plan(5), "*26-12-01 300+12=900, 27-01-01 300+9=600, 27-02-01 300+6=300, 27-03-01 300+3=0")
	patch(5, `"thg_rest":300`)
	do("sell", 5, `,"enx_date":"2026-12-01"`, 200)
	is("on the same day", plan(5), "*26-12-01 300+12=900, *26-12-01 300+0=600, 27-01-01 200+6=400, 27-02-01 200+4=200, 27-03-01 200+2=0")
	do("back", num(parts(5)[1]["id"]), "", 200)
	do("back", num(parts(5)[0]["id"]), "", 200)
	is("back to the start", plan(5), "26-12-01 300+12=900, 27-01-01 300+9=600, 27-02-01 300+6=300, 27-03-01 300+3=0")
	back := 0
	for _, x := range a.state.Rows["parts"] {
		if x["status"] == "Reversed" {
			back++
		}
	}
	if back != 3 {
		t.Errorf("%d stay in the list", back)
	}
	if thing(5)["through"] != nil {
		t.Error(thing(5))
	}
	// The bank took something else than was planned.
	do("book", next(5), `,"prt_amount":310,"prt_interest":11.5`, 200)
	is("as the bank had it", plan(5), "*26-12-01 310+11.5=890, 27-01-01 296.67+8.9=593.33, 27-02-01 296.67+5.93=296.66, 27-03-01 296.66+2.97=0")
	do("book", next(5), `,"prt_amount":891`, 422)
	// A new rate counts from the next payment.
	patch(5, `"thg_rate":0`)
	is("another rate", plan(5), "*26-12-01 310+11.5=890, 27-01-01 296.67+0=593.33, 27-02-01 296.67+0=296.66, 27-03-01 296.66+0=0")
	// All of the rest at once.
	patch(5, `"thg_rate":12`)
	do("finish", 5, "", 200)
	is("the rest", plan(5), "*26-12-01 310+11.5=890, *26-12-15 890+4.1=0")

	// The time is over and something is still open, because less was paid.
	add(`"thg_price":100,"thg_start":"2026-10-01","thg_months":1,"thg_rate":12`)
	do("book", next(6), `,"prt_amount":40`, 200)
	is("longer than agreed", plan(6), "*26-11-01 40+1=60, 26-12-01 60+0.6=0")
	// What falls into closed months is due in the first one after them.
	add(`"thg_price":1000,"thg_start":"2026-09-15","thg_months":4,"thg_method":"By hand","thg_rate":12`)
	d.post("boss", "/api/closings", `{"clo_end":"2026-11-30"}`, 200)
	is("closed", plan(7), "26-12-15 0+30=1000, 27-01-15 1000+10=0")
	patch(7, `"thg_rest":100`)
	if s := do("sell", 7, `,"enx_date":"2026-12-10"`, 422); !strings.Contains(s, "Dec 15, 2026 first") {
		t.Fatal(s)
	}

	// A payment with the interest of a single day comes back as it was.
	add(`"thg_price":1200,"thg_start":"2026-12-01","thg_months":4,"thg_rate":12,"thg_rest":300`)
	do("sell", 8, `,"enx_date":"2026-12-31"`, 200)
	is("a day before", plan(8), "*26-12-31 300+11.84=900, 27-01-01 225+0.3=675, 27-02-01 225+6.75=450, 27-03-01 225+4.5=225, 27-04-01 225+2.25=0")
	do("book", next(8), "", 200)
	do("back", num(parts(8)[1]["id"]), "", 200)
	is("a day before, back", plan(8), "*26-12-31 300+11.84=900, 27-01-01 225+0.3=675, 27-02-01 225+6.75=450, 27-03-01 225+4.5=225, 27-04-01 225+2.25=0")
	do("book", next(8), "", 200)
	patch(8, `"thg_rest":100`)
	do("sell", 8, `,"enx_date":"2027-01-02"`, 200)
	do("back", num(parts(8)[2]["id"]), "", 200)
	is("a day after, back", plan(8), "*26-12-31 300+11.84=900, *27-01-01 225+0.3=675, 27-02-01 225+6.75=450, 27-03-01 225+4.5=225, 27-04-01 225+2.25=0")
	// Nothing is paid back before what is booked already.
	do("finish", 8, "", 422)

	// Over five years the payment stays the same too. The last one takes what
	// rounding left.
	add(`"thg_price":25000,"thg_start":"2026-12-05","thg_months":60,"thg_method":"Falling","thg_rate":5`)
	for i := range 60 {
		x := a.state.find("parts", next(9))
		if pay := tidy(x["amount"].(float64) + x["interest"].(float64)); i < 59 && pay != 471.78 || pay < 471 || pay > 473 {
			t.Errorf("payment %d became %v", i+1, pay)
		}
		do("book", next(9), "", 200)
	}
	if thing(9)["value"] != 0.0 {
		t.Error(thing(9))
	}
}
