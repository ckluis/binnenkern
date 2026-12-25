package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// promoting adds promotions to the market of the price tests.
func promoting(more ...string) []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	const optional = `,"optional":true`
	list := `{"route":"deals","table":"deal_dea","fields":[` + strings.Join([]string{f("dea_id", "integer", ""), f("dea_version", "integer", ""), f("dea_name", "string", ""), f("dea_on", "boolean", `,"default":true`), f("dea_from", "date", `,"default":"2026-01-01"`), f("dea_until", "date", optional),
		f("dea_buy", "number", `,"default":0`), f("dea_get", "number", `,"default":0`), f("dea_off", "number", `,"default":100`), f("dea_amount", "number", `,"default":0`), f("dea_god_fk", "integer", optional), f("dea_knd_fk", "integer", optional), f("dea_god_get_fk", "integer", optional), f("dea_cus_fk", "integer", optional), f("dea_lst_fk", "integer", optional), f("dea_here", "boolean", `,"default":true`), f("dea_shipped", "boolean", `,"default":false`)}, ",") + `]},`
	return append([]string{
		`{"route":"tags"`, list + `{"route":"tags"`,
		`{"name":"oln_price"`, f("oln_dea_fk", "integer", `,"derived":true,"optional":true`) + `,` + f("oln_deal", "number", `,"derived":true,"optional":true,"minimum":0,"maximum":100`) + `,{"name":"oln_price"`,
		`{"name":"ord_status"`, f("ord_code", "string", optional) + `,{"name":"ord_status"`,
		`"Views":{`, `"Promotions":{"Resource":"deals","Active":"dea_on","From":"dea_from","Until":"dea_until","Buy":"dea_buy","Get":"dea_get","Percent":"dea_off","Amount":"dea_amount","Lines":{"order_lines":{"Link":"oln_dea_fk","Offer":"oln_deal","Percent":"oln_off","Price":"oln_price","Quantity":"oln_count","Day":"oln_day",
			"Covers":{"dea_god_fk":"oln_god_fk","dea_knd_fk":"oln_knd_fk"},"Gets":{"dea_god_get_fk":"oln_god_fk"},"For":{"dea_cus_fk":"ord_cus_fk","dea_lst_fk":"ord_cus_fk.cus_lst_fk"},"Where":"dea_here","Instead":{"ord_code":"dea_shipped"}}}},"Views":{`,
	}, more...)
}

func TestPromotionRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Resource":"deals"`, `"Resource":"nothing"`, "a list of their own"},
		{`"Buy":"dea_buy"`, `"Buy":"dea_name"`, `cannot use "dea_name"`},
		{`"Offer":"oln_deal"`, `"Offer":"oln_count"`, "derived and optional number"},
		{`"Percent":"oln_off"`, `"Percent":"oln_deal"`, "that people can change"},
		{`"Link":"oln_dea_fk"`, `"Link":"oln_god_fk"`, "optional link to deals"},
		{`"dea_god_fk":"oln_god_fk"`, `"dea_god_fk":"oln_knd_fk"`, "cannot compare"},
		{`"dea_cus_fk":"ord_cus_fk"`, `"dea_cus_fk":"ord_lst_fk"`, "cannot compare"},
		{`"Where":"dea_here"`, `"Where":"dea_buy"`, `cannot use "dea_buy"`},
		{`"ord_code":"dea_shipped"`, `"ord_nothing":"dea_shipped"`, "ord_nothing"},
	} {
		if a, e := bk.Open(bk.Options{Dir: trading(t, promoting(x[0], x[1])...), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// Set BK_PRICES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPromotions(t *testing.T) {
	a, o := bazaar(t, promoting()...)
	deal := func(body string) int { t.Helper(); return a.made("deals", "dea", body) }
	// Lines are product, count and, when somebody entered one, a discount.
	order := func(customer int, more string, lines ...[]any) int {
		t.Helper()
		var list []string
		for _, l := range lines {
			off := ""
			if len(l) > 2 {
				off = fmt.Sprintf(`,"oln_off":%v`, l[2])
			}
			list = append(list, fmt.Sprintf(`{"oln_god_fk":%v,"oln_count":%v%s}`, l[0], l[1], off))
		}
		return a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"A","ord_cus_fk":%d,"ord_day":"2026-05-05"%s,"order_lines":[%s]}`, customer, more, strings.Join(list, ",")))
	}
	lines := func(id int) []any {
		t.Helper()
		var x struct {
			Lines []map[string]any `json:"order_lines"`
		}
		if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/orders/%d", id))), &x); e != nil {
			t.Fatal(e)
		}
		var out []any
		for _, l := range x.Lines {
			out = append(out, l["oln_off"], l["oln_amount"], l["oln_dea_fk"])
		}
		return out
	}
	is := func(id int, want ...any) {
		t.Helper()
		if got := lines(id); fmt.Sprintf("%v", got) != fmt.Sprintf("%v", want) {
			t.Errorf("order %d has %v, wanted %v", id, got, want)
		}
	}
	three := deal(`{"dea_name":"3 for 2","dea_buy":2,"dea_get":1,"dea_god_fk":3}`) // rope, 10 each

	// Walk in, who has no price list.
	is(order(3, "", []any{3, 2}), 0.0, 20.0, nil)
	is(order(3, "", []any{3, 3}), 33.33, 20.0, three)
	is(order(3, "", []any{3, 7}), 28.57, 50.0, three)
	big := order(3, "", []any{3, 7000}) // 2333 of 7000 cost nothing
	is(big, 33.32857, 46670.0, three)
	// Two lines of the same product count together.
	is(order(3, "", []any{3, 1}, []any{3, 2}), 100.0, 0.0, three, 0.0, 20.0, nil)
	// A discount that somebody enters stays, also none at all.
	typed := order(3, "", []any{3, 3, 5})
	is(typed, 5.0, 28.5, nil)
	none := order(3, "", []any{3, 3, 0})
	is(none, 0.0, 30.0, nil)

	// The lines of a saved order follow, and what somebody entered stays.
	id := order(3, "", []any{3, 3})
	save := func(id int, body string) {
		t.Helper()
		a.do("PATCH", fmt.Sprintf("/api/orders/%d", id), fmt.Sprintf(`{"ord_version":%v,%s}`, a.one(fmt.Sprintf("orders/%d", id))["ord_version"], body), 200)
	}
	line := func(id int) any {
		t.Helper()
		return a.one(fmt.Sprintf("orders/%d", id))["order_lines"].([]any)[0].(map[string]any)["oln_id"]
	}
	save(id, fmt.Sprintf(`"order_lines":[{"oln_id":%v,"oln_count":2}]`, line(id)))
	is(id, 0.0, 20.0, nil)
	save(id, fmt.Sprintf(`"order_lines":[{"oln_id":%v,"oln_count":6,"oln_off":0}]`, line(id)))
	is(id, 33.33, 40.0, three)
	save(id, fmt.Sprintf(`"order_lines":[{"oln_id":%v,"oln_off":0}]`, line(id)))
	is(id, 0.0, 60.0, nil)
	save(id, fmt.Sprintf(`"order_lines":[{"oln_id":%v,"oln_count":9}]`, line(id)))
	is(id, 0.0, 90.0, nil)
	save(typed, `"ord_name":"B"`)
	is(typed, 5.0, 28.5, nil)
	// Another day has other promotions.
	save(none, `"ord_day":"2026-05-06"`)
	is(none, 0.0, 30.0, nil)
	id = order(3, "", []any{3, 3})
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", three), `{"dea_version":1,"dea_until":"2026-05-31"}`, 200)
	save(id, `"ord_name":"C"`)
	is(id, 33.33, 20.0, three)
	save(id, `"ord_day":"2026-06-01"`)
	is(id, 0.0, 30.0, nil)

	// The cheapest unit of a group is free, and a unit counts once.
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", three), `{"dea_version":2,"dea_on":false}`, 200)
	tools := deal(`{"dea_name":"Tools","dea_buy":1,"dea_get":1,"dea_off":50,"dea_knd_fk":1}`)
	is(order(3, "", []any{1, 1}, []any{2, 1}), 50.0, 50.0, tools, 0.0, 200.0, nil)
	whole := deal(`{"dea_name":"Ten","dea_off":10,"dea_amount":500}`)
	is(order(3, "", []any{1, 1}, []any{2, 1}, []any{3, 25}), 10.0, 90.0, whole, 10.0, 180.0, whole, 10.0, 225.0, whole)
	is(order(3, "", []any{1, 1}, []any{2, 1}, []any{3, 19}), 50.0, 50.0, tools, 0.0, 200.0, nil, 0.0, 190.0, nil)
	is(order(3, "", []any{3, 50}), 10.0, 450.0, whole)
	is(order(3, "", []any{3, 49}), 0.0, 490.0, nil)
	// The dealer has 5% on everything and 20% from five tools. The better one
	// counts.
	is(order(1, "", []any{3, 100}), 10.0, 900.0, whole)
	is(order(1, "", []any{2, 5}), 20.0, 800.0, nil)

	// Whoever buys a saw gets a rope, and a customer can have their own.
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", tools), `{"dea_version":1,"dea_on":false}`, 200)
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", whole), `{"dea_version":1,"dea_on":false}`, 200)
	rope := deal(`{"dea_name":"Rope with a saw","dea_buy":1,"dea_get":1,"dea_god_fk":1,"dea_god_get_fk":3}`)
	is(order(3, "", []any{1, 2}, []any{3, 3}), 0.0, 200.0, nil, 66.67, 10.0, rope)
	is(order(3, "", []any{3, 3}), 0.0, 30.0, nil)
	own := deal(`{"dea_name":"Only Harbor","dea_off":15,"dea_cus_fk":2,"dea_here":false,"dea_shipped":true}`)
	is(order(2, "", []any{2, 1}), 0.0, 200.0, nil)
	is(order(2, `,"ord_code":"x"`, []any{2, 1}), 15.0, 170.0, own)
	is(order(3, `,"ord_code":"x"`, []any{2, 1}), 0.0, 200.0, nil)
	a.do("POST", "/api/deals", `{"dea_name":"For a list","dea_off":30,"dea_lst_fk":2}`, 200)
	is(order(2, "", []any{2, 1}), 30.0, 140.0, own+1)

	// A form shows the promotion while somebody writes, also when the number
	// changes afterwards.
	ask := func(body url.Values) string {
		t.Helper()
		body.Set("_resource", "orders")
		body.Set("ord_name", "A")
		body.Set("ord_cus_fk", "2")
		body.Set("order_lines", "")
		body.Set("order_lines[0][oln_god_fk]", "2")
		body.Set("order_lines[0][oln_count]", "1")
		r := httptest.NewRequest("POST", "http://localhost/query/calculate", strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w.Body.String()
	}
	has(t, ask(url.Values{"order_lines[0][oln_off]": {"4"}}), `"oln_off":{"input":"4","text":"4","usual":{"input":"30","text":"30"}}`)
	has(t, ask(url.Values{"order_lines[0][oln_off]": {"4"}, "_follows": {"order_lines[0][oln_off]"}}), `"oln_off":{"input":"30","text":"30","usual":{"input":"30","text":"30"}}`, `"text":"For a list"`)
	// Everything holds when the whole store is read again.
	o.CheckOnly = true
	b, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	b.Close()
}
