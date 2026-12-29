package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// packed is the trading application where goods also come in packs, and a line
// counts either pieces or packs.
func packed(change ...string) []string {
	return append([]string{
		`{"route":"customers"`, `{"route":"packs","table":"pack_pck","fields":[{"name":"pck_id","label":"id","type":"integer","description":"A field."},{"name":"pck_version","label":"version","type":"integer","description":"A field."},{"name":"pck_god_fk","label":"good","type":"integer","description":"A field."},{"name":"pck_name","label":"name","type":"string","description":"A field."},{"name":"pck_size","label":"size","type":"number","description":"A field."},{"name":"pck_price","label":"price","type":"number","description":"A field.","unit":"USD","optional":true}]},{"route":"customers"`,
		`{"name":"god_price"`, `{"name":"god_unit","label":"unit","type":"string","description":"A field.","enum":["piece","metre"],"default":"piece"},{"name":"god_pck_fk","label":"usual pack","type":"integer","description":"A field.","optional":true,"agrees":{"god_id":"pck_god_fk"}},{"name":"god_free","label":"free","type":"number","description":"A field.","default":0},{"name":"god_price"`,
		`{"name":"oln_pri_fk"`, `{"name":"oln_pck_fk","label":"unit","type":"integer","description":"A field.","optional":true,"from":"oln_god_fk.god_pck_fk","agrees":{"oln_god_fk":"pck_god_fk"},"none":"oln_god_fk.god_unit"},{"name":"oln_size","label":"size","type":"number","description":"A field.","default":1,"derived":true,"from":"oln_pck_fk.pck_size"},{"name":"oln_pieces","label":"pieces","type":"number","description":"A field.","formula":"oln_count * oln_size"},{"name":"oln_pri_fk"`,
		`"upto":{"pri_least":"oln_count"}`, `"upto":{"pri_least":"oln_count * oln_size"}`,
		`"from":"oln_pri_fk.pri_price, oln_god_fk.god_price"`, `"from":"oln_pri_fk.pri_price * oln_size, oln_pck_fk.pck_price, oln_god_fk.god_price * oln_size"`,
		`"book":{`, `"hand_over":{"Description":"Hand it over.","Resource":"orders","Creates":{"Create":"buys","Values":{"buy_name":"$ord_name"},"Lines":[{"Into":"buy_lines","Each":"order_lines","Inputs":["byl_count"],"Nonzero":"byl_count","Upto":["$oln_god_fk.god_free"],"Per":"$oln_size","Values":{"byl_oln_fk":"$oln_id","byl_god_fk":"$oln_god_fk","byl_count":"$oln_count","byl_price":"$oln_price"}}]}},"book":{`,
		`{"name":"byl_god_fk"`, `{"name":"byl_oln_fk","label":"order line","type":"integer","description":"A field.","optional":true},{"name":"byl_god_fk"`,
	}, change...)
}

func TestLinesCountPacksAndPieces(t *testing.T) {
	a, _ := bazaar(t, packed()...)
	twelve := a.made("packs", "pck", `{"pck_god_fk":3,"pck_name":"Box of 12","pck_size":12}`)
	coil := a.made("packs", "pck", `{"pck_god_fk":3,"pck_name":"Coil","pck_size":50,"pck_price":400}`)
	saws := a.made("packs", "pck", `{"pck_god_fk":1,"pck_name":"Crate","pck_size":10}`)
	order := func(customer, line string) map[string]any {
		id := a.made("orders", "ord", `{"ord_name":"Rope","ord_cus_fk":`+customer+`,"order_lines":[`+line+`]}`)
		var rows []map[string]any
		if e := json.Unmarshal([]byte(a.get("/api/order_lines")), &rows); e != nil {
			t.Fatal(e)
		}
		return rows[slices.IndexFunc(rows, func(x map[string]any) bool { return x["oln_ord_fk"] == float64(id) })]
	}
	for _, c := range []struct {
		name, customer, line string
		pieces, price        float64
	}{
		{"pieces cost what one piece costs", "3", `{"oln_god_fk":3,"oln_count":3}`, 3, 10},
		{"a box costs twelve pieces", "3", `{"oln_god_fk":3,"oln_count":3,"oln_pck_fk":` + strconv.Itoa(twelve) + `}`, 36, 120},
		{"a coil has its own price", "3", `{"oln_god_fk":3,"oln_count":2,"oln_pck_fk":` + strconv.Itoa(coil) + `}`, 100, 400},
		{"the price from a quantity counts the pieces", "1", `{"oln_god_fk":1,"oln_count":1,"oln_pck_fk":` + strconv.Itoa(saws) + `}`, 10, 800},
		{"and a hundred of them", "1", `{"oln_god_fk":1,"oln_count":10,"oln_pck_fk":` + strconv.Itoa(saws) + `}`, 100, 700},
		{"somebody else decides the price", "3", `{"oln_god_fk":3,"oln_count":1,"oln_price":99,"oln_pck_fk":` + strconv.Itoa(twelve) + `}`, 12, 99},
	} {
		if x := order(c.customer, c.line); x["oln_pieces"] != c.pieces || x["oln_price"] != c.price {
			t.Errorf("%s: %v pieces at %v", c.name, x["oln_pieces"], x["oln_price"])
		}
	}
	if out := a.do("POST", "/api/orders", `{"ord_name":"Rope","ord_cus_fk":3,"order_lines":[{"oln_god_fk":3,"oln_count":1,"oln_pck_fk":`+strconv.Itoa(saws)+`}]}`, 422); !strings.Contains(out, "Crate has another") {
		t.Error("a crate of saws holds no rope:", out)
	}

	// The usual pack comes by itself, and choosing pieces stays chosen.
	a.do("PATCH", "/api/goods/3", `{"god_version":1,"god_pck_fk":`+strconv.Itoa(twelve)+`}`, 200)
	a.do("PATCH", "/api/goods/1", `{"god_version":1,"god_pck_fk":`+strconv.Itoa(twelve)+`}`, 422)
	if x := order("3", `{"oln_god_fk":3,"oln_count":2}`); x["oln_pieces"] != 24.0 {
		t.Error("the usual pack was not used:", x)
	}
	for _, none := range []string{"0", "null"} {
		if x := order("3", `{"oln_god_fk":3,"oln_count":2,"oln_pck_fk":`+none+`}`); x["oln_pieces"] != 2.0 || x["oln_price"] != 10.0 || x["oln_pck_fk"] != nil {
			t.Error("pieces were asked for:", x)
		}
	}

	// Another unit takes its own price, and another good leaves the pack behind.
	x := order("3", `{"oln_god_fk":3,"oln_count":2}`)
	id, line := strconv.Itoa(int(x["oln_ord_fk"].(float64))), strconv.Itoa(int(x["oln_id"].(float64)))
	change := func(version, values string) map[string]any {
		a.do("PATCH", "/api/orders/"+id, `{"ord_version":`+version+`,"order_lines":[{"oln_id":`+line+`,`+values+`}]}`, 200)
		return a.one("order_lines/" + line)
	}
	if x = change("1", `"oln_pck_fk":`+strconv.Itoa(coil)); x["oln_price"] != 400.0 || x["oln_size"] != 50.0 {
		t.Error("the coil has another price:", x)
	}
	if x = change("2", `"oln_god_fk":2`); x["oln_price"] != 200.0 || x["oln_size"] != 1.0 || x["oln_pck_fk"] != nil {
		t.Error("a drill does not come in coils:", x)
	}

	// The form offers the units of the product, with its own word for a piece.
	var out struct {
		Lines map[string][]struct {
			Unit struct {
				Input   string
				Options []struct {
					ID     int
					Name   string
					Chosen bool
				}
			} `json:"oln_pck_fk"`
		}
	}
	form := url.Values{"_resource": {"orders"}, "ord_cus_fk": {"3"}, "order_lines": {""}, "order_lines[0][oln_god_fk]": {"3"}, "order_lines[0][oln_count]": {"1"}}
	if e := json.Unmarshal([]byte(a.do("POST", "/query/calculate", form.Encode(), 200)), &out); e != nil || len(out.Lines["order_lines"]) != 1 {
		t.Fatal(e, out)
	}
	unit := out.Lines["order_lines"][0].Unit
	if len(unit.Options) != 3 || unit.Options[0].Name != "piece" || unit.Options[0].ID != 0 || unit.Input != strconv.Itoa(twelve) || !unit.Options[1].Chosen {
		t.Error("the form offers", unit)
	}
}

func TestHandingOverKeepsPacksWhole(t *testing.T) {
	a, _ := bazaar(t, packed()...)
	box := a.made("packs", "pck", `{"pck_god_fk":3,"pck_name":"Box of 12","pck_size":12}`)
	a.do("PATCH", "/api/goods/3", `{"god_version":1,"god_free":40}`, 200)
	id := a.made("orders", "ord", `{"ord_name":"Rope","ord_cus_fk":3,"order_lines":[{"oln_god_fk":3,"oln_count":5,"oln_pck_fk":`+strconv.Itoa(box)+`},{"oln_god_fk":3,"oln_count":9}]}`)
	a.do("POST", "/api/actions/hand_over", `{"id":`+strconv.Itoa(id)+`,"version":1}`, 200)
	var lines []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/buy_lines")), &lines); e != nil || len(lines) != 2 {
		t.Fatal(e, lines)
	}
	// Forty pieces are three boxes, and the four that are left go to the next line.
	if lines[0]["byl_count"] != 3.0 || lines[1]["byl_count"] != 4.0 {
		t.Error("handed over", lines)
	}
}

// Goods that somebody holds are not suggested, also when they were kept for
// this order before.
func TestHandingOverStaysWithinWhatIsUsable(t *testing.T) {
	a, _ := bazaar(t, packed(
		`{"name":"god_free"`, `{"name":"god_usable","label":"usable","type":"number","description":"A field.","default":0},{"name":"god_free"`,
		`"Upto":["$oln_god_fk.god_free"],"Per"`, `"Upto":["$oln_god_fk.god_free"],"Within":"$oln_god_fk.god_usable","Per"`)...)
	box := strconv.Itoa(a.made("packs", "pck", `{"pck_god_fk":3,"pck_name":"Box of 12","pck_size":12}`))
	version, seen := 1, 0
	for _, c := range []struct {
		usable float64
		want   []float64
	}{{100, []float64{3, 4}}, {30.5, []float64{2, 6.5}}, {5, []float64{5}}} {
		a.do("PATCH", "/api/goods/3", fmt.Sprintf(`{"god_version":%d,"god_free":40,"god_usable":%v}`, version, c.usable), 200)
		version++
		id := a.made("orders", "ord", `{"ord_name":"Rope","ord_cus_fk":3,"order_lines":[{"oln_god_fk":3,"oln_count":5,"oln_pck_fk":`+box+`},{"oln_god_fk":3,"oln_count":9}]}`)
		a.do("POST", "/api/actions/hand_over", `{"id":`+strconv.Itoa(id)+`,"version":1}`, 200)
		var lines []map[string]any
		if e := json.Unmarshal([]byte(a.get("/api/buy_lines")), &lines); e != nil {
			t.Fatal(e)
		}
		var got []float64
		for _, x := range lines[seen:] {
			got = append(got, x["byl_count"].(float64))
		}
		seen = len(lines)
		if !slices.Equal(got, c.want) {
			t.Errorf("with %v usable it hands over %v, not %v", c.usable, got, c.want)
		}
	}
}

func TestUnitsAreCheckedAtTheStart(t *testing.T) {
	for name, c := range map[string][]string{
		"a limit that is not linked":      {`"Per":"$oln_size"`, `"Within":"$oln_count","Per":"$oln_size"`},
		"a factor that comes later":       {`{"name":"oln_size"`, `{"name":"oln_later"`, `"formula":"oln_count * oln_size"`, `"formula":"oln_count"`, `{"name":"oln_off"`, `{"name":"oln_size","label":"size","type":"number","description":"A field.","default":1},{"name":"oln_off"`},
		"a factor that is a formula":      {`god_price * oln_size"`, `god_price * oln_pieces"`},
		"a factor that is a word":         {`god_price * oln_size"`, `god_price * oln_position / oln_day"`},
		"words from a number":             {`"none":"oln_god_fk.god_unit"`, `"none":"oln_god_fk.god_price"`},
		"a choice that agrees on nothing": {`"agrees":{"oln_god_fk":"pck_god_fk"},"none"`, `"none"`},
		"pieces without a limit":          {`"Upto":["$oln_god_fk.god_free"],"Per"`, `"Per"`},
	} {
		if x, e := bk.Open(bk.Options{Dir: trading(t, packed(c...)...)}); e == nil {
			x.Close()
			t.Error(name, "was accepted")
		}
	}
}
