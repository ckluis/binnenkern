package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// couponing adds codes to the promotions of the market.
func couponing(more ...string) []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	const optional = `,"optional":true`
	list := `{"route":"codes","table":"code_cod","fields":[` + strings.Join([]string{f("cod_id", "integer", ""), f("cod_version", "integer", ""), f("cod_text", "string", `,"unique":true,"pattern":"^[A-Z0-9]{3,20}$"`), f("cod_dea_fk", "integer", ""), f("cod_on", "boolean", `,"default":true`),
		f("cod_from", "date", `,"default":"2026-01-01"`), f("cod_until", "date", optional), f("cod_most", "number", optional), f("cod_each", "number", optional), f("cod_cus_only_fk", "integer", optional)}, ",") + `]},`
	return promoting(append([]string{
		`{"route":"deals"`, list + `{"route":"deals"`,
		`{"name":"dea_here"`, f("dea_less", "number", `,"default":0`) + `,` + f("dea_top", "boolean", `,"default":false`) + `,` + f("dea_coded", "boolean", `,"default":false`) + `,{"name":"dea_here"`,
		`{"name":"ord_code"`, f("ord_cod_fk", "integer", optional) + `,{"name":"ord_code"`,
		`"Promotions":{"Resource":"deals"`, `"Promotions":{"Resource":"deals","Off":"dea_less","Extra":"dea_top","Coded":"dea_coded","Coupons":{"Resource":"codes","Code":"cod_text","Promotion":"cod_dea_fk","Active":"cod_on","From":"cod_from","Until":"cod_until","Most":"cod_most","Each":"cod_each","Customer":"cod_cus_only_fk"}`,
		`"Offer":"oln_deal"`, `"Offer":"oln_deal","Coupon":"ord_cod_fk","Party":"ord_cus_fk","Counts":"counting"`,
		`{"orders":{"booked":`, `{"orders":{"counting":[{"Field":"ord_status","Op":"not","Values":["Shipped"]}],"booked":`,
	}, more...)...)
}

func TestCouponRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Off":"dea_less"`, `"Off":"dea_top"`, `cannot use "dea_top"`},
		{`"Coded":"dea_coded",`, ``, "both Coded and Coupons"},
		{`"Code":"cod_text"`, `"Code":"cod_on"`, "a unique text"},
		{`"Promotion":"cod_dea_fk"`, `"Promotion":"cod_cus_only_fk"`, "a link to deals"},
		{`"Most":"cod_most"`, `"Most":"cod_on"`, `cannot use "cod_on"`},
		{`"Coupon":"ord_cod_fk"`, `"Coupon":"ord_cus_fk"`, "optional link to codes"},
		{`"Party":"ord_cus_fk",`, ``, "need Coupons, Coupon and Party"},
		{`"Party":"ord_cus_fk"`, `"Party":"ord_day"`, "no customer"},
		{`"Counts":"counting"`, `"Counts":"nothing"`, "no view of orders"},
	} {
		if a, e := bk.Open(bk.Options{Dir: trading(t, couponing(x[0], x[1])...), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// Set BK_PRICES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestCoupons(t *testing.T) {
	a, _ := bazaar(t, couponing()...)
	deal := func(body string) int { t.Helper(); return a.made("deals", "dea", body) }
	code := func(text string, deal int, more string) int {
		t.Helper()
		return a.made("codes", "cod", fmt.Sprintf(`{"cod_text":%q,"cod_dea_fk":%d%s}`, text, deal, more))
	}
	body := func(customer, code int, lines string) string {
		with := ""
		if code > 0 {
			with = fmt.Sprintf(`,"ord_cod_fk":%d`, code)
		}
		return fmt.Sprintf(`{"ord_name":"A","ord_cus_fk":%d,"ord_day":"2026-05-05"%s,"order_lines":[%s]}`, customer, with, lines)
	}
	order := func(customer, code int, lines string) int {
		t.Helper()
		return a.made("orders", "ord", body(customer, code, lines))
	}
	refused := func(customer, code int, why string) {
		t.Helper()
		has(t, a.do("POST", "/api/orders", body(customer, code, `{"oln_god_fk":3,"oln_count":100}`), 422), why)
	}
	is := func(id int, want ...any) {
		t.Helper()
		var x struct {
			Lines []map[string]any `json:"order_lines"`
		}
		if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/orders/%d", id))), &x); e != nil {
			t.Fatal(e)
		}
		var got []any
		for _, l := range x.Lines {
			got = append(got, l["oln_off"], l["oln_amount"], l["oln_dea_fk"])
		}
		if x, y := fmt.Sprintf("%v", got), fmt.Sprintf("%v", want); x != y {
			t.Error("order", id, "has", x, "and not", y)
		}
	}
	change := func(route, prefix string, id int, body string, status int) string {
		t.Helper()
		return a.do("PATCH", fmt.Sprintf("/api/%s/%d", route, id), fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, a.one(fmt.Sprintf("%s/%d", route, id))[prefix+"_version"], body), status)
	}

	// A code gives what nobody has without it, however they type it.
	ten := deal(`{"dea_name":"Ten","dea_off":10,"dea_coded":true}`)
	hello := code(" hel lo10", ten, "")
	has(t, a.get(fmt.Sprintf("/api/codes/%d", hello)), `"cod_text":"HELLO10"`)
	a.do("POST", "/api/codes", fmt.Sprintf(`{"cod_text":"Hello10","cod_dea_fk":%d}`, ten), 422)
	is(order(3, 0, `{"oln_god_fk":3,"oln_count":10}`), 0.0, 100.0, nil)
	is(order(3, hello, `{"oln_god_fk":3,"oln_count":10}`), 10.0, 90.0, ten)
	// The dealer has 20% from five tools, which is better.
	is(order(1, hello, `{"oln_god_fk":2,"oln_count":5}`), 20.0, 800.0, nil)

	// An amount off is shared by what the lines cost, to the cent. It comes on
	// top of the price list, and leaves alone what somebody entered.
	amount := deal(`{"dea_name":"Ten off","dea_off":0,"dea_less":10,"dea_amount":50,"dea_coded":true}`)
	off := code("TEN", amount, "")
	is(order(3, off, `{"oln_god_fk":3,"oln_count":10},{"oln_god_fk":3,"oln_count":10},{"oln_god_fk":3,"oln_count":10}`), 3.33, 96.67, amount, 3.34, 96.66, amount, 3.33, 96.67, amount)
	is(order(3, off, `{"oln_god_fk":3,"oln_count":4}`), 0.0, 40.0, nil)
	is(order(1, off, `{"oln_god_fk":2,"oln_count":5}`), 21.0, 790.0, amount)
	is(order(3, off, `{"oln_god_fk":3,"oln_count":10,"oln_off":7},{"oln_god_fk":3,"oln_count":10}`), 7.0, 93.0, nil, 10.0, 90.0, amount)
	is(order(3, off, `{"oln_god_fk":3,"oln_count":10,"oln_off":0}`), 0.0, 100.0, nil)
	// More than the whole order is the whole order.
	free := code("FREE", deal(`{"dea_name":"Lots","dea_off":0,"dea_less":5000,"dea_coded":true}`), "")
	is(order(3, free, `{"oln_god_fk":3,"oln_count":1},{"oln_god_fk":1,"oln_count":1}`), 100.0, 0.0, amount+1, 100.0, 0.0, amount+1)

	// Changing the lines works it out again, and taking the code away ends it.
	id := order(3, off, `{"oln_god_fk":3,"oln_count":10}`)
	is(id, 10.0, 90.0, amount)
	line := a.one(fmt.Sprintf("orders/%d", id))["order_lines"].([]any)[0].(map[string]any)["oln_id"]
	change("orders", "ord", id, fmt.Sprintf(`"order_lines":[{"oln_id":%v,"oln_count":20}]`, line), 200)
	is(id, 5.0, 190.0, amount)
	change("orders", "ord", id, `"ord_cod_fk":null`, 200)
	is(id, 0.0, 200.0, nil)
	change("orders", "ord", id, fmt.Sprintf(`"ord_cod_fk":%d`, hello), 200)
	is(id, 10.0, 180.0, ten)

	// A percentage on top of another promotion.
	half := deal(`{"dea_name":"Half rope","dea_off":50,"dea_god_fk":3}`)
	top := code("TOP", deal(`{"dea_name":"More","dea_off":10,"dea_top":true,"dea_coded":true}`), "")
	is(order(3, hello, `{"oln_god_fk":3,"oln_count":10}`), 50.0, 50.0, half)
	is(order(3, top, `{"oln_god_fk":3,"oln_count":10},{"oln_god_fk":1,"oln_count":1}`), 55.0, 45.0, half+1, 10.0, 90.0, half+1)
	is(order(3, off, `{"oln_god_fk":3,"oln_count":10}`), 60.0, 40.0, amount)
	change("deals", "dea", half, `"dea_on":false`, 200)

	// Who, when and how often.
	refused(3, code("SOON", ten, `,"cod_from":"2026-07-16"`), "does not count yet")
	refused(3, code("LATE", ten, `,"cod_until":"2026-07-14"`), "has ended")
	refused(3, code("QUIET", ten, `,"cod_on":false`), "is not in use")
	refused(3, code("PLAIN", half, ""), "is not in use")
	refused(3, code("OURS", ten, `,"cod_cus_only_fk":2`), "is not for this customer")
	refused(3, code("LIST", deal(`{"dea_name":"For a list","dea_off":30,"dea_lst_fk":2,"dea_coded":true}`), ""), "is not for this customer")
	refused(3, code("AWAY", deal(`{"dea_name":"Elsewhere","dea_off":30,"dea_here":false,"dea_coded":true}`), ""), "does not count here")
	once := code("ONCE", ten, `,"cod_each":1`)
	first := order(3, once, `{"oln_god_fk":3,"oln_count":10}`)
	refused(3, once, "has used the code ONCE already")
	other := order(2, once, `{"oln_god_fk":3,"oln_count":10}`)
	has(t, change("orders", "ord", other, `"ord_cus_fk":3`, 422), "has used the code ONCE already")
	change("orders", "ord", first, `"ord_name":"B"`, 200)
	// A code that is over keeps what it gave.
	change("codes", "cod", once, `"cod_until":"2026-07-01"`, 200)
	change("deals", "dea", ten, `"dea_until":"2026-04-01"`, 200)
	change("orders", "ord", first, `"order_lines":[{"oln_god_fk":3,"oln_count":20}]`, 200)
	is(first, 10.0, 180.0, ten)
	change("codes", "cod", once, `"cod_until":null`, 200)
	change("deals", "dea", ten, `"dea_until":null`, 200)

	// Orders at the same moment do not use it more often than it can be.
	few := code("FEW", ten, `,"cod_most":3`)
	var all sync.WaitGroup
	var lock sync.Mutex
	good := 0
	for i := range 12 {
		all.Add(1)
		go func() {
			defer all.Done()
			if a.status("POST", "/api/orders", body(1+i%3, few, `{"oln_god_fk":3,"oln_count":10}`)) < 300 {
				lock.Lock()
				good++
				lock.Unlock()
			}
		}()
	}
	if all.Wait(); good != 3 {
		t.Error(good, "orders used a code for three")
	}
}

// Whatever the lines, an amount off is that amount off.
func TestAmountOff(t *testing.T) {
	a, _ := bazaar(t, couponing()...)
	rounds := 120
	if os.Getenv("BK_PRICES_TEST_DATABASE") != "" {
		rounds = 5
	}
	n := rand.New(rand.NewSource(4))
	for i := range rounds {
		less := float64(1+n.Intn(20000)) / 100
		a.made("deals", "dea", fmt.Sprintf(`{"dea_name":"Off","dea_off":0,"dea_less":%v,"dea_coded":true}`, less))
		id := a.made("codes", "cod", fmt.Sprintf(`{"cod_text":"C%d00","cod_dea_fk":%d}`, i, i+1))
		var lines []string
		for range 1 + n.Intn(6) {
			lines = append(lines, fmt.Sprintf(`{"oln_god_fk":%d,"oln_count":%d}`, 1+n.Intn(3), 1+n.Intn(300)))
		}
		sum := func(with string) (out float64) {
			x := a.one(fmt.Sprintf("orders/%d", a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"A","ord_cus_fk":%d,"ord_day":"2026-05-05"%s,"order_lines":[%s]}`, 1+i%3, with, strings.Join(lines, ",")))))
			for _, l := range x["order_lines"].([]any) {
				out += l.(map[string]any)["oln_amount"].(float64)
			}
			return
		}
		full, got := sum(""), sum(fmt.Sprintf(`,"ord_cod_fk":%d`, id))
		if want := max(0, full-less); math.Abs(got-want) > 0.001 {
			t.Fatal(i, "costs", got, "instead of", want, lines)
		}
	}
}
