package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// bundling adds steps and bundles to the promotions of the market.
func bundling(more ...string) []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	const optional = `,"optional":true`
	table := func(route, name string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]},`, route, name, strings.Join(fields, ","))
	}
	lists := table("deal_steps", "deal_step_des", f("des_id", "integer", ""), f("des_version", "integer", ""), f("des_dea_fk", "integer", ""), f("des_position", "integer", ""), f("des_buy", "number", `,"default":0`), f("des_amount", "number", `,"default":0`), f("des_off", "number", `,"default":0`), f("des_less", "number", `,"default":0`)) +
		table("kits", "kit_kit", f("kit_id", "integer", ""), f("kit_version", "integer", ""), f("kit_name", "string", ""), f("kit_on", "boolean", `,"default":true`), f("kit_price", "number", `,"unit":"USD"`+optional), f("kit_less", "number", `,"default":0`)) +
		table("kit_parts", "kit_part_kip", f("kip_id", "integer", ""), f("kip_version", "integer", ""), f("kip_kit_fk", "integer", ""), f("kip_position", "integer", ""), f("kip_god_fk", "integer", ""), f("kip_count", "number", `,"default":1`), f("kip_extra", "boolean", `,"default":false`))
	return couponing(append([]string{
		`{"route":"codes"`, lists + `{"route":"codes"`,
		`"Lines":{"order_lines":`, `"Lines":{"deal_steps":{"Parent":"deals","Link":"des_dea_fk","Position":"des_position"},"kit_parts":{"Parent":"kits","Link":"kip_kit_fk","Position":"kip_position"},"order_lines":`,
		`{"name":"oln_price"`, f("oln_kit_fk", "integer", optional) + `,` + f("oln_kit_terms", "string", `,"derived":true`+optional) + `,{"name":"oln_price"`,
		`"Promotions":{"Resource":"deals"`, `"Promotions":{"Resource":"deals","Steps":{"Lines":"deal_steps","Buy":"des_buy","Amount":"des_amount","Percent":"des_off","Off":"des_less"},"Bundles":{"Resource":"kits","Active":"kit_on","Price":"kit_price","Percent":"kit_less","Parts":"kit_parts","Item":"kip_god_fk","Quantity":"kip_count","Optional":"kip_extra"}`,
		`"Offer":"oln_deal"`, `"Offer":"oln_deal","Bundle":"oln_kit_fk","Item":"oln_god_fk","Terms":"oln_kit_terms"`,
	}, more...)...)
}

func TestBundleRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Lines":"deal_steps"`, `"Lines":"kit_parts"`, "lines of deals"},
		{`"Buy":"des_buy"`, `"Buy":"des_nothing"`, `cannot use "des_nothing"`},
		{`,"Off":"des_less"}`, `}`, `cannot use ""`},
		{`"Bundle":"oln_kit_fk"`, `"Bundle":"oln_god_fk"`, "optional link to kits"},
		{`"Item":"oln_god_fk"`, `"Item":"oln_knd_fk"`, "what a bundle is made of"},
		{`"Parts":"kit_parts"`, `"Parts":"deal_steps"`, "made of"},
		{`"Terms":"oln_kit_terms"`, `"Terms":"oln_name"`, "derived and optional text"},
		{`"Price":"kit_price"`, `"Price":"kit_less"`, "has to be optional"},
		{`"Percent":"kit_less"`, `"Percent":"kit_on"`, `cannot use "kit_on"`},
		{`"Optional":"kip_extra"`, `"Optional":"kip_count"`, `cannot use "kip_count"`},
	} {
		if a, e := bk.Open(bk.Options{Dir: trading(t, bundling(x[0], x[1])...), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// kiosk is the market with helpers that write orders and read their lines.
type kiosk struct {
	*suite
	t *testing.T
}

func (s kiosk) order(more, lines string) int {
	s.t.Helper()
	return s.made("orders", "ord", fmt.Sprintf(`{"ord_name":"A","ord_cus_fk":3,"ord_day":"2026-05-05"%s,"order_lines":[%s]}`, more, lines))
}

func (s kiosk) lines(id int) []map[string]any {
	s.t.Helper()
	var x struct {
		Lines []map[string]any `json:"order_lines"`
	}
	if e := json.Unmarshal([]byte(s.get(fmt.Sprintf("/api/orders/%d", id))), &x); e != nil {
		s.t.Fatal(e)
	}
	return x.Lines
}

// is compares the product, count and amount of every line.
func (s kiosk) is(id int, want ...any) {
	s.t.Helper()
	var got []any
	for _, l := range s.lines(id) {
		got = append(got, l["oln_god_fk"], l["oln_count"], l["oln_amount"])
	}
	if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", want) {
		s.t.Errorf("order %d has %v, wanted %v", id, got, want)
	}
}

// Set BK_PRICES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPromotionSteps(t *testing.T) {
	m, _ := bazaar(t, bundling()...)
	a := kiosk{m, t}
	deal := a.made("deals", "dea", `{"dea_name":"More is less","dea_god_fk":3,"dea_buy":10,"dea_off":5,"deal_steps":[{"des_buy":100,"des_off":20},{"des_buy":25,"des_off":10}]}`)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":9}`), 3, 9, 90)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":10}`), 3, 10, 95)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":24}`), 3, 24, 228)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":25}`), 3, 25, 225)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":100}`), 3, 100, 800)
	// Two lines count together, and what somebody entered stays.
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":15},{"oln_god_fk":3,"oln_count":10}`), 3, 15, 135, 3, 10, 90)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":100,"oln_off":1}`), 3, 100, 990)
	// Another promotion counts when it saves more than the step that is reached.
	a.made("deals", "dea", `{"dea_name":"Twelve","dea_god_fk":3,"dea_off":12}`)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":25}`), 3, 25, 220)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":100}`), 3, 100, 800)
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", deal), `{"dea_version":1,"dea_on":false}`, 200)
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", deal+1), `{"dea_version":1,"dea_on":false}`, 200)
	// An amount off in steps comes once, by what the goods cost.
	a.made("deals", "dea", `{"dea_name":"Off","dea_off":0,"dea_amount":200,"dea_less":10,"deal_steps":[{"des_amount":500,"des_less":40}]}`)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":19}`), 3, 19, 190)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":20}`), 3, 20, 190)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":50}`), 3, 50, 460)
	// On top of others the step that gives most counts too, whatever their order.
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", deal+2), `{"dea_version":1,"dea_on":false}`, 200)
	a.made("deals", "dea", `{"dea_name":"Odd","dea_top":true,"dea_buy":10,"dea_off":20,"deal_steps":[{"des_buy":50,"des_off":5}]}`)
	a.is(a.order("", `{"oln_god_fk":3,"oln_count":50}`), 3, 50, 400)
	for _, x := range [][2]string{
		{`"dea_off":5,"deal_steps":[{"des_off":20}]`, "from how many units"},
		{`"dea_off":5,"deal_steps":[{"des_buy":5,"des_less":20}]`, "needs a percentage"},
		{`"dea_off":0,"dea_less":5,"deal_steps":[{"des_buy":5,"des_off":20}]`, "needs an amount"},
		{`"dea_buy":1,"dea_get":1,"deal_steps":[{"des_buy":5,"des_off":20}]`, "has no steps"},
	} {
		has(t, a.do("POST", "/api/deals", `{"dea_name":"Wrong",`+x[0]+`}`, 422), x[1])
	}
}

// Set BK_PRICES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestBundles(t *testing.T) {
	m, o := bazaar(t, bundling()...)
	a := kiosk{m, t}
	// A saw, a drill and three ropes are 330 by themselves. A second saw is extra.
	set := a.made("kits", "kit", `{"kit_name":"Starter","kit_price":299.99,"kit_parts":[{"kip_god_fk":1},{"kip_god_fk":2},{"kip_god_fk":3,"kip_count":3},{"kip_god_fk":1,"kip_extra":true}]}`)
	id := a.order("", fmt.Sprintf(`{"oln_kit_fk":%d}`, set))
	a.is(id, 1, 1, 90.91, 2, 1, 181.81, 3, 3, 27.27)
	a.is(a.order("", fmt.Sprintf(`{"oln_kit_fk":%d,"oln_count":2},{"oln_god_fk":3,"oln_count":1}`, set)), 1, 2, 181.81, 2, 2, 363.63, 3, 6, 54.54, 3, 1, 10)
	// Parts that somebody writes as lines cost the same, in any order.
	part := func(god, count int) string {
		return fmt.Sprintf(`{"oln_god_fk":%d,"oln_count":%d,"oln_kit_fk":%d}`, god, count, set)
	}
	a.is(a.order("", strings.Join([]string{part(3, 3), part(2, 1), part(1, 1)}, ",")), 3, 3, 27.27, 2, 1, 181.81, 1, 1, 90.91)
	// What is more than the bundle needs costs what it always does.
	a.is(a.order("", strings.Join([]string{part(1, 2), part(2, 1), part(3, 3)}, ",")), 1, 2, 190.91, 2, 1, 181.81, 3, 3, 27.27)
	// Without one of its parts there is no bundle.
	a.is(a.order("", strings.Join([]string{part(1, 1), part(2, 1), part(3, 2)}, ",")), 1, 1, 100, 2, 1, 200, 3, 2, 20)
	// A line is no part of a bundle that does not have its product.
	rope := a.made("kits", "kit", `{"kit_name":"Ropes","kit_less":50,"kit_parts":[{"kip_god_fk":3,"kip_count":10},{"kip_god_fk":1,"kip_extra":true}]}`)
	wrong := a.order("", fmt.Sprintf(`{"oln_god_fk":2,"oln_count":1,"oln_kit_fk":%d}`, rope))
	a.is(wrong, 2, 1, 200)
	if a.lines(wrong)[0]["oln_kit_fk"] != nil {
		t.Error("a drill is part of a bundle of ropes")
	}
	// A bundle with a percentage takes it off the extra part as well.
	a.is(a.order("", fmt.Sprintf(`{"oln_kit_fk":%d},{"oln_kit_fk":%d,"oln_god_fk":1,"oln_count":1}`, rope, rope)), 3, 10, 50, 1, 1, 50)

	// A saved document follows, and a discount that somebody enters stays.
	l := a.lines(id)
	a.do("PATCH", fmt.Sprintf("/api/orders/%d", id), fmt.Sprintf(`{"ord_version":%v,"order_lines":[{"oln_id":%v},{"oln_id":%v},{"oln_id":%v,"oln_count":2}]}`, a.one(fmt.Sprintf("orders/%d", id))["ord_version"], l[0]["oln_id"], l[1]["oln_id"], l[2]["oln_id"]), 200)
	a.is(id, 1, 1, 100, 2, 1, 200, 3, 2, 20)
	save := func(drill, ropes string) {
		t.Helper()
		a.do("PATCH", fmt.Sprintf("/api/orders/%d", id), fmt.Sprintf(`{"ord_version":%v,"order_lines":[{"oln_id":%v},{"oln_id":%v%s},{"oln_id":%v%s}]}`, a.one(fmt.Sprintf("orders/%d", id))["ord_version"], l[0]["oln_id"], l[1]["oln_id"], drill, l[2]["oln_id"], ropes), 200)
	}
	save("", `,"oln_count":3`)
	a.is(id, 1, 1, 90.91, 2, 1, 181.81, 3, 3, 27.27)
	save(`,"oln_off":0`, "")
	a.is(id, 1, 1, 90.91, 2, 1, 200, 3, 3, 27.27)

	// Pieces of a bundle do not count for a promotion, others do. A coupon on
	// top of everything takes its part of the bundle too.
	off := a.made("deals", "dea", `{"dea_name":"Half","dea_off":50,"dea_god_fk":3}`)
	a.is(a.order("", fmt.Sprintf(`{"oln_kit_fk":%d},{"oln_god_fk":3,"oln_count":2}`, set)), 1, 1, 90.91, 2, 1, 181.81, 3, 3, 27.27, 3, 2, 10)
	a.do("PATCH", fmt.Sprintf("/api/deals/%d", off), `{"dea_version":1,"dea_on":false}`, 200)
	a.made("deals", "dea", `{"dea_name":"Ten","dea_off":10,"dea_top":true}`)
	top := a.order("", fmt.Sprintf(`{"oln_kit_fk":%d}`, set))
	total := 0.0
	for _, l := range a.lines(top) {
		total += l["oln_amount"].(float64)
	}
	if fmt.Sprintf("%.2f", total) != "269.99" {
		t.Error("with ten percent on top it costs", total)
	}

	refused := func(line, want string) {
		t.Helper()
		if got := a.do("POST", "/api/orders", `{"ord_name":"A","ord_cus_fk":3,"order_lines":[`+line+`]}`, 422); !strings.Contains(got, want) {
			t.Error(line, got)
		}
	}
	// Who changes a bundle does not change the documents that have it.
	kept := a.order("", fmt.Sprintf(`{"oln_kit_fk":%d}`, set))
	a.do("PATCH", fmt.Sprintf("/api/kits/%d", set), `{"kit_version":1,"kit_price":50,"kit_parts":[{"kip_god_fk":1,"kip_count":5}]}`, 200)
	l = a.lines(kept)
	a.do("PATCH", fmt.Sprintf("/api/orders/%d", kept), fmt.Sprintf(`{"ord_version":%v,"order_lines":[{"oln_id":%v},{"oln_id":%v},{"oln_id":%v},{"oln_god_fk":3,"oln_count":1}]}`, a.one(fmt.Sprintf("orders/%d", kept))["ord_version"], l[0]["oln_id"], l[1]["oln_id"], l[2]["oln_id"]), 200)
	total = 0
	for _, l := range a.lines(kept)[:3] {
		total += l["oln_amount"].(float64)
	}
	if fmt.Sprintf("%.2f", total) != "269.99" {
		t.Error("after a change of the bundle it costs", total, a.lines(kept))
	}
	a.do("PATCH", fmt.Sprintf("/api/kits/%d", set), `{"kit_version":2,"kit_price":299.99,"kit_parts":[{"kip_god_fk":1},{"kip_god_fk":2},{"kip_god_fk":3,"kip_count":3}]}`, 200)

	has(t, a.do("POST", "/api/kits", `{"kit_name":"Free","kit_price":0,"kit_parts":[{"kip_god_fk":1}]}`, 422), "more than 0")
	has(t, a.do("POST", "/api/kits", `{"kit_name":"None","kit_parts":[{"kip_god_fk":1,"kip_extra":true}]}`, 422), "always comes with it")
	refused(fmt.Sprintf(`{"oln_kit_fk":%d,"oln_count":1.5}`, set), "whole number")
	a.do("PATCH", fmt.Sprintf("/api/kits/%d", set), `{"kit_version":3,"kit_on":false}`, 200)
	refused(part(1, 1), "not in use")
	refused(fmt.Sprintf(`{"oln_kit_fk":%d}`, set), "not in use")
	o.CheckOnly = true
	b, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	b.Close()
}

// However a bundle is put together, its lines cost to the cent what the bundle
// costs, and never more than the parts by themselves.
func TestBundleCents(t *testing.T) {
	m, _ := bazaar(t, bundling()...)
	a := kiosk{m, t}
	r := rand.New(rand.NewSource(7))
	for range 25 {
		one, two, three := 1+r.Intn(4), 1+r.Intn(3), 1+r.Intn(9)
		alone := float64(one*100 + two*200 + three*10)
		price, count := float64(1+r.Intn(int(alone*100)))/100, 1+r.Intn(12)
		set := a.made("kits", "kit", fmt.Sprintf(`{"kit_name":"K","kit_price":%v,"kit_parts":[{"kip_god_fk":1,"kip_count":%d},{"kip_god_fk":2,"kip_count":%d},{"kip_god_fk":3,"kip_count":%d}]}`, price, one, two, three))
		id := a.order("", fmt.Sprintf(`{"oln_kit_fk":%d,"oln_count":%d}`, set, count))
		if got, want := fmt.Sprintf("%.2f", a.one(fmt.Sprintf("orders/%d", id))["ord_amount"]), fmt.Sprintf("%.2f", price*float64(count)); got != want {
			t.Errorf("%d of %d, %d and %d for %v cost %s, wanted %s", count, one, two, three, price, got, want)
		}
	}
}
