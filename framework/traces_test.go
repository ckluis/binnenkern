package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pantry keeps goods with batches and serial numbers on shelves. They arrive,
// are sold with lines, come back, are counted, and are tested by a checklist.
func pantry(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const zero, optional = `,"default":0,"minimum":0`, `,"optional":true`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("goods", "good_goo", "goo", field("goo_name", "string", ""), field("goo_code", "string", optional), field("goo_kind", "string", `,"enum":["None","Batch","Serial"],"default":"None"`), field("goo_prefix", "string", optional), field("goo_keeps", "integer", zero), field("goo_sum", "number", `,"formula":"given(goo_code) + 10 * is(goo_kind, Batch)"`)),
		table("shelves", "shelf_shl", "shl", field("shl_name", "string", ""), field("shl_stock", "number", `,"minimum":0,"formula":"sum(mov_in) - sum(mov_out)"`)),
		table("lots", "lot_lot", "lot", field("lot_name", "string", `,"limit":80`), field("lot_goo_fk", "integer", ""), field("lot_expiry", "date", optional), field("lot_open", "boolean", `,"default":false`), field("lot_state", "string", `,"enum":["Fine","Blocked"],"default":"Fine"`), field("lot_left", "number", `,"formula":"sum(plc_quantity)"`)),
		table("places", "place_plc", "plc", field("plc_lot_fk", "integer", ""), field("plc_shl_fk", "integer", ""), field("plc_quantity", "number", `,"minimum":0,"formula":"sum(ent_in) - sum(ent_out)"`)),
		table("entries", "entry_ent", "ent", field("ent_lot_fk", "integer", ""), field("ent_mov_fk", "integer", optional), field("ent_shl_fk", "integer", ""), field("ent_plc_fk", "integer", `,"derived":true,"infer":{"match":{"plc_lot_fk":"ent_lot_fk","plc_shl_fk":"ent_shl_fk"},"always":true}`), field("ent_in", "number", zero), field("ent_out", "number", zero)),
		table("arrivals", "arrival_arr", "arr", field("arr_name", "string", "")),
		table("sales", "sale_sal", "sal", field("sal_name", "string", ""), field("sal_shl_fk", "integer", `,"default":1`)),
		table("sale_lines", "sale_line_sli", "sli", field("sli_sal_fk", "integer", ""), field("sli_position", "integer", ""), field("sli_goo_fk", "integer", ""), field("sli_quantity", "number", zero), field("sli_numbers", "string", optional)),
		table("givebacks", "giveback_gbk", "gbk", field("gbk_name", "string", ""), field("gbk_sal_fk", "integer", "")),
		table("counts", "count_cnt", "cnt", field("cnt_name", "string", "")),
		table("machines", "machine_mch", "mch", field("mch_name", "string", ""), field("mch_goo_fk", "integer", ""), field("mch_lot_fk", "integer", optional), field("mch_quantity", "number", `,"default":1`), field("mch_until", "date", optional), field("mch_gone", "boolean", `,"default":false`)),
		table("moves", "move_mov", "mov", field("mov_goo_fk", "integer", ""), field("mov_shl_fk", "integer", ""), field("mov_date", "date", `,"default":"$today"`), field("mov_in", "number", zero), field("mov_out", "number", zero), field("mov_numbers", "string", optional),
			field("mov_arr_fk", "integer", optional), field("mov_sal_fk", "integer", optional), field("mov_gbk_fk", "integer", optional), field("mov_gbk_back_fk", "integer", optional), field("mov_cnt_fk", "integer", optional), field("mov_mix_fk", "integer", optional)),
		table("mixes", "mix_mix", "mix", field("mix_name", "string", "")),
		table("probes", "probe_prb", "prb", field("prb_name", "string", ""), field("prb_failed", "number", `,"formula":"sum(prl_failed)"`), field("prb_open", "number", `,"formula":"sum(prl_open)"`)),
		table("probe_lines", "probe_line_prl", "prl", field("prl_prb_fk", "integer", ""), field("prl_position", "integer", ""), field("prl_low", "number", optional), field("prl_high", "number", optional), field("prl_value", "number", optional), field("prl_answer", "string", `,"optional":true,"enum":["Pass","Fail"]`),
			field("prl_result", "string", `,"enum":["Open","Pass","Fail"],"default":"Open","derived":true,"judges":{"value":"prl_value","low":"prl_low","high":"prl_high","answer":"prl_answer"}`),
			field("prl_failed", "number", `,"default":0,"derived":true,"judges":{"value":"prl_value","low":"prl_low","high":"prl_high","answer":"prl_answer","is":"Fail"}`),
			field("prl_open", "number", `,"default":0,"derived":true,"judges":{"value":"prl_value","low":"prl_low","high":"prl_high","answer":"prl_answer","is":"Open"}`)),
	}, ",") + "]"
	app := `{"name":"Pantry","home":"/goods","IdentityResource":"users","DefaultUser":1,
	"Views":{"lots":{"blocked":[{"Field":"lot_state","Op":"eq","Values":["Blocked"]}]},"machines":{"here":[{"Field":"mch_gone","Op":"eq","Values":["false"]}]}},
	"Lines":{"sale_lines":{"Parent":"sales","Link":"sli_sal_fk","Position":"sli_position","Minimum":1},"probe_lines":{"Parent":"probes","Link":"prl_prb_fk","Position":"prl_position"}},
	"Traces":{"numbers":{"Label":"Numbers","Items":{"Resource":"goods","Kind":"goo_kind","Prefix":"goo_prefix","Shelf":"goo_keeps"},"Numbers":{"Resource":"lots","Name":"lot_name","Item":"lot_goo_fk","Expiry":"lot_expiry","Open":"lot_open","Held":"blocked"},
		"Moves":{"Resource":"moves","Item":"mov_goo_fk","Place":"mov_shl_fk","In":"mov_in","Out":"mov_out","Numbers":"mov_numbers","Date":"mov_date"},
		"Entries":{"Resource":"entries","Number":"ent_lot_fk","Move":"ent_mov_fk","Place":"ent_shl_fk","In":"ent_in","Out":"ent_out"},"Places":{"Resource":"places","Number":"plc_lot_fk","Place":"plc_shl_fk","Quantity":"plc_quantity"},
		"New":["mov_arr_fk","mov_mix_fk"],"Through":["mov_mix_fk"],"Counts":["mov_cnt_fk"],"Free":["mov_cnt_fk"],"Back":{"mov_gbk_fk":[{"Path":"mov_gbk_fk.gbk_sal_fk","Link":"mov_sal_fk"}],"mov_gbk_back_fk":[{"Path":"mov_gbk_back_fk","Link":"mov_gbk_fk"}]}}},
	"Codes":[{"Resource":"goods","Field":"goo_code"},{"Resource":"lots","Field":"lot_name","About":"lot_goo_fk"}],
	"Actions":{"ship":{"Description":"Hand it over.","Resource":"sales"},"block":{"Description":"Block.","Resource":"lots","Set":{"lot_state":"Blocked"}},"undo":{"Description":"Take it back.","Resource":"sales","Creates":{"Create":"givebacks","Values":{"gbk_name":"$sal_name","gbk_sal_fk":"$sal_id"}}}},
	"Workflows":{"shipping":{"Resource":"sales","On":"ship","Steps":[
		{"Create":{"Create":"moves","Each":"sale_lines","Values":{"mov_goo_fk":"$sli_goo_fk","mov_shl_fk":"$sal_shl_fk","mov_out":"$sli_quantity","mov_numbers":"$sli_numbers","mov_sal_fk":"$sal_id"}}},
		{"Create":{"Create":"machines","Each":"sale_lines","Split":{"Trace":"numbers","Item":"$sli_goo_fk","Numbers":"$sli_numbers","Values":{"mch_lot_fk":"$number.id","mch_quantity":"$number.quantity","mch_until":"$number.expiry"}},"Values":{"mch_name":"$sal_name","mch_goo_fk":"$sli_goo_fk","mch_quantity":"$sli_quantity"}}}]},
	"undoing":{"Resource":"sales","On":"undo","Steps":[
		{"Create":{"Create":"moves","Each":"sale_lines","Values":{"mov_goo_fk":"$sli_goo_fk","mov_shl_fk":"$sal_shl_fk","mov_in":"$sli_quantity","mov_gbk_fk":"$new.givebacks"}}},
		{"Of":"machines","Each":"sale_lines","Split":{"Trace":"numbers","Item":"$sli_goo_fk","Numbers":"$sli_numbers","Values":{"mch_lot_fk":"$number.id","mch_name":"$sal_name"}},"When":"here","Set":{"mch_gone":true}}]}},
	"Policies":{"packer":{"Shared":["users","goods","shelves","lots"],"Pages":["goods"]},"clerk":{"Shared":["users","sales"],"Pages":["sales"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}],"shelves":[{"id":1,"version":1,"name":"Left"},{"id":2,"version":1,"name":"Right"}],
			"goods":[{"id":1,"version":1,"name":"Milk","code":"MILK","kind":"Batch","keeps":10},{"id":2,"version":1,"name":"Mixer","kind":"Serial"},{"id":3,"version":1,"name":"Salt","kind":"None"},{"id":4,"version":1,"name":"Toaster","kind":"Serial","prefix":"T"},{"id":5,"version":1,"name":"Tea","kind":"Batch","prefix":"TEA"}],
			"arrivals":[{"id":1,"version":1,"name":"Truck"}],"counts":[{"id":1,"version":1,"name":"Friday"}],"mixes":[{"id":1,"version":1,"name":"Shake"},{"id":2,"version":1,"name":"Party"}]}`,
		"pages/sales/index.html": `<main source="sales" live>{{len .rows}}</main>`,
		"pages/goods/index.html": `<main source="goods" live>{{with numbersFor "numbers" 1 1 "" "out" 3}}{{.suggestion}}{{end}}{{len (numberHistory "numbers" 1).rows}}</main>`} {
		path := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func TestTracesAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Kind":"goo_kind"`, `"Kind":"goo_name"`, "None, Batch or Serial"},
		{`"Prefix":"goo_prefix"`, `"Prefix":"goo_keeps"`, "as prefix"},
		{`"Shelf":"goo_keeps"`, `"Shelf":"goo_name"`, "shelf life"},
		{`"Expiry":"lot_expiry"`, `"Expiry":"lot_name"`, "cannot use"},
		{`"Held":"blocked"`, `"Held":"gone"`, "unknown view"},
		{`"Place":"plc_shl_fk"`, `"Place":"plc_lot_fk"`, "same places"},
		{`"Quantity":"plc_quantity"`, `"Quantity":"plc_shl_fk"`, "adds up"},
		{`"New":["mov_arr_fk",`, `"New":["mov_goo_fk",`, "unknown link"},
		{`"Path":"mov_gbk_fk.gbk_sal_fk"`, `"Path":"mov_gbk_fk"`, "cannot follow"},
		{`"mch_until":"$number.expiry"`, `"mch_until":"$number.name"`, "shipping"},
		{`"mch_lot_fk":"$number.id","mch_name"`, `"mch_goo_fk":"$number.id","mch_name"`, "undoing"},
		{`is(goo_kind, Batch)`, `is(goo_kind, Box)`, "cannot look at"},
		{`given(goo_code)`, `given(goo_code, 2)`, "write given"},
		{`"When":"here"`, `"If":"$sal_nothing"`, "undoing"},
		{`"Field":"goo_code"`, `"Field":"goo_keeps"`, "codes cannot use"},
		{`"Counts":["mov_cnt_fk"]`, `"Among":{"mov_arr_fk":"mov_arr_fk"}`, "no text with numbers"},
		{`"Through":["mov_mix_fk"]`, `"Through":["mov_in"]`, "unknown link"},
		{`"About":"lot_goo_fk"`, `"About":"lot_name"`, "codes need a link"},
		{`"is":"Fail"`, `"is":"Bad"`, "cannot judge"},
		{`"low":"prl_low","high":"prl_high","answer":"prl_answer"}`, `"low":"prl_result","high":"prl_high","answer":"prl_answer"}`, "cannot judge"},
	} {
		a, e := Open(Options{Dir: pantry(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestNumbersAsText(t *testing.T) {
	for text, want := range map[string]string{
		"A1, A2;A3\nA4":              "A1/?/ A2/?/ A3/?/ A4/?/",
		"B-1 x 10 exp 2027-01-31":    "B-1/10/2027-01-31",
		" Lot 7  X 2.5 ":             "Lot 7/5/2/",
		"SN008..SN011":               "SN008/?/ SN009/?/ SN010/?/ SN011/?/",
		"B until 2027-02-01, C × 3":  "B//2027-02-01 C/3/",
		"gone x 0, 4711":             "4711//",
		"":                           "",
		"SN9..SN7":                   "!",
		"A x 1 exp 2027-02-30":       "!",
		"A1..A5000":                  "!",
		strings.Repeat("long ", 20):  "!",
		"SN1..TN2":                   "!",
		"Not numbered x 3, 0012 x 1": "Not numbered/3/ 0012/1/",
	} {
		lots, e := readLots(text)
		var got []string
		for _, x := range lots {
			n := ""
			if x.quantity != nil {
				n = strings.TrimSuffix(x.quantity.String(), "/1")
			}
			got = append(got, x.name+"/"+n+"/"+x.expiry)
		}
		is := strings.Join(got, " ")
		if e != nil {
			is = "!"
		}
		if is != strings.ReplaceAll(want, "?", "") {
			t.Errorf("%q: %s, wanted %s (%v)", text, is, want, e)
		}
	}
}

// Set BK_TRACES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestTraces(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	o := Options{Dir: pantry(t), DatabaseURL: os.Getenv("BK_TRACES_TEST_DATABASE"), Now: func() time.Time { return now },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "packer", User: 1, Role: "packer", Secret: "packer"}, {Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	// In every place the numbers add up to the stock.
	agree := func() {
		t.Helper()
		stock, numbered := map[[2]any]float64{}, map[[2]any]float64{}
		for _, x := range d.a.state.all("moves") {
			g := *d.a.resource("moves")
			at := func(k string) any { return x[g.field(k).Key] }
			stock[[2]any{at("mov_goo_fk"), at("mov_shl_fk")}] += at("mov_in").(float64) - at("mov_out").(float64)
		}
		lots, places := d.a.resource("lots"), d.a.resource("places")
		for _, x := range d.a.state.all("places") {
			lot := d.a.state.find("lots", num(x[places.field("plc_lot_fk").Key]))
			numbered[[2]any{lot[lots.field("lot_goo_fk").Key], x[places.field("plc_shl_fk").Key]}] += x[places.field("plc_quantity").Key].(float64)
		}
		for k, n := range stock {
			if kind := d.a.state.find("goods", num(k[0]))[d.a.resource("goods").field("goo_kind").Key]; kind != "None" && numbered[k] != n {
				t.Fatalf("%v: %v numbered, %v in stock", k, numbered[k], n)
			}
		}
	}
	move := func(good, shelf int, amount, link, numbers string, want int) string {
		t.Helper()
		body := fmt.Sprintf(`{"mov_goo_fk":%d,"mov_shl_fk":%d,%s%s`, good, shelf, amount, link)
		if numbers != "" {
			body += fmt.Sprintf(`,"mov_numbers":%q`, numbers)
		}
		s := d.post("boss", "/api/moves", body+"}", want)
		if want == 200 {
			agree()
		}
		return s
	}
	const in, sold, counted = `,"mov_arr_fk":1`, ``, `,"mov_cnt_fk":1`

	holds(t, d.get("boss", "/api/goods/1", 200), `"goo_sum":11`)
	holds(t, d.get("boss", "/api/goods/2", 200), `"goo_sum":0`)

	// Batches arrive with a number, and get an expiry date from the shelf life.
	holds(t, move(1, 1, `"mov_in":5`, in, "", 422), "enter the batch of Milk")
	move(1, 1, `"mov_in":5`, in, "M1", 200)
	move(1, 1, `"mov_in":10`, in, "M0 x 4 exp 2026-12-25, m1", 200)
	holds(t, d.get("boss", "/api/lots/1", 200), `"lot_expiry":"2026-12-31"`, `"lot_left":11`)
	holds(t, move(1, 1, `"mov_in":2`, in, "M1 exp 2027-05-05", 422), "is known with the expiry date")
	if x := d.a.state.find("lots", 1); x["expiry"] != "2026-12-31" {
		t.Fatal(x)
	}
	holds(t, move(1, 1, `"mov_in":5`, in, "M2 x 2, M3 x 1", 422), "add up to 3, but 5 are needed")
	holds(t, move(3, 1, `"mov_in":5`, in, "S1", 422), "has no batches")
	move(3, 1, `"mov_in":5`, in, "", 200)
	// New ones only come where that is allowed.
	holds(t, move(1, 1, `"mov_in":5`, `,"mov_gbk_fk":null`, "M9", 200), "M9 x 5")

	// The first to expire goes out first, and a page says so before.
	holds(t, d.get("packer", "/api/numbers/numbers?item=1&place=1&quantity=6", 200), `"suggestion":"M0 x 4, M1 x 2"`, `"usable":20`)
	holds(t, d.get("packer", "/goods", 200), "M0 x 3")
	d.get("clerk", "/api/numbers/numbers?item=1&place=1", 404)
	holds(t, move(1, 1, `"mov_out":6`, sold, "", 200), "M0 x 4, M1 x 2")
	holds(t, move(1, 1, `"mov_out":60`, sold, "", 422), "")
	holds(t, move(1, 1, `"mov_out":1`, sold, "M7", 422), "Milk has no number M7")
	holds(t, move(1, 1, `"mov_out":1`, sold, "M0", 422), "M0 of Milk is not here")
	holds(t, move(1, 1, `"mov_out":10`, sold, "M1", 422), "only 9 of M1")
	// A blocked batch stays, and an expired one as well. A count may take it.
	d.post("boss", "/api/actions/block", `{"id":1,"version":`+version(t, d, "lots", 1)+`}`, 200)
	holds(t, move(1, 1, `"mov_out":1`, sold, "M1", 422), "is on hold")
	holds(t, move(1, 1, `"mov_out":6`, sold, "", 422), "only 5 of Milk can be used", "9 are on hold or expired")
	now = now.AddDate(0, 0, 20)
	move(1, 1, `"mov_in":1`, in, "M8 exp 2027-01-05", 200)
	holds(t, move(1, 1, `"mov_out":1`, sold, "M8", 422), "expired on 2027-01-05")
	now = now.AddDate(0, 0, -20)
	holds(t, move(1, 1, `"mov_out":15`, counted, "M1 x 4", 422), "but 0 are needed")
	holds(t, move(1, 1, `"mov_out":9`, counted, "M1 x 4, M9 x 2", 200), "M1 x 4, M9 x 2")
	// The same total can hide a swap.
	move(1, 1, `"mov_out":0`, counted, "M1 x 3, M9 x 3", 200)
	holds(t, d.get("boss", "/api/lots/1", 200), `"lot_left":3`)

	// Serial numbers are never guessed.
	holds(t, move(2, 1, `"mov_in":3`, in, "", 422), "enter the serial numbers of Mixer")
	holds(t, move(2, 1, `"mov_in":3`, in, "X1, X2", 422), "add up to 2, but 3")
	holds(t, move(2, 1, `"mov_in":2`, in, "X1, x1", 422), "listed twice")
	holds(t, move(2, 1, `"mov_in":2`, in, "X1 x 2", 422), "only one")
	holds(t, move(2, 1, `"mov_in":1.5`, in, "X1", 422), "whole units")
	holds(t, move(2, 1, `"mov_in":4`, in, "X08..X11", 200), "X08, X09, X10, X11")
	holds(t, move(2, 2, `"mov_in":1`, in, "X08", 422), "already in stock")
	holds(t, move(2, 1, `"mov_out":2`, sold, "", 422), "say which serial numbers of Mixer leave")
	holds(t, move(4, 1, `"mov_in":2`, in, "", 200), "T00001, T00002")
	holds(t, move(4, 1, `"mov_in":1`, in, "", 200), "T00003")
	holds(t, move(4, 1, `"mov_out":3`, sold, "", 200), "T00001, T00002, T00003")
	holds(t, move(5, 1, `"mov_in":3`, in, "", 200), "TEA261221 x 3")
	holds(t, move(5, 1, `"mov_in":3`, in, "", 200), "TEA261221-2 x 3")

	// A sale writes its numbers on its line and makes a machine for each.
	d.post("boss", "/api/sales", `{"sal_name":"Fair","sale_lines":[{"sli_goo_fk":2,"sli_quantity":2,"sli_numbers":"x09,X11"},{"sli_goo_fk":5,"sli_quantity":4},{"sli_goo_fk":3,"sli_quantity":2}]}`, 200)
	d.post("boss", "/api/actions/ship", `{"id":1,"version":1}`, 200)
	agree()
	holds(t, d.get("boss", "/api/sales/1", 200), `"sli_numbers":"X09, X11"`, `"sli_numbers":"TEA261221 x 3, TEA261221-2 x 1"`)
	machines := d.get("boss", "/api/machines", 200)
	if n := strings.Count(machines, `"mch_name":"Fair"`); n != 5 {
		t.Fatalf("%d machines: %s", n, machines)
	}
	// What comes back is what went, and the machines leave the customer.
	holds(t, d.get("boss", "/api/numbers/numbers?item=2&place=1&way=in&with=mov_gbk_fk:1", 200), `"numbers":[]`)
	d.post("boss", "/api/actions/undo", `{"id":1,"version":`+version(t, d, "sales", 1)+`}`, 200)
	agree()
	if n := strings.Count(d.get("boss", "/api/machines", 200), `"mch_gone":true`); n != 4 {
		t.Fatal(n, "machines came back")
	}
	history := d.get("packer", "/api/numbers/numbers?id="+numberID(t, d, "X09"), 200)
	holds(t, history, `"left":1`)
	if strings.Count(history, `"in":`) != 3 {
		t.Fatal(history)
	}
	d.get("clerk", "/api/numbers/numbers?id=1", 404)
	// Nothing came back twice.
	holds(t, move(2, 1, `"mov_in":1`, `,"mov_gbk_fk":1`, "X09", 422), "did not go out here")
	// Bringing it back was a mistake. It is out again, so it can come back later.
	move(2, 1, `"mov_out":1`, `,"mov_gbk_back_fk":1`, "X09", 200)
	move(2, 1, `"mov_out":1`, `,"mov_gbk_back_fk":1`, "X09", 422)
	move(2, 1, `"mov_in":1`, `,"mov_gbk_fk":1`, "X09", 200)
	holds(t, move(2, 1, `"mov_in":1`, `,"mov_gbk_fk":1`, "X09", 422), "did not go out here")

	patch := func(path, body string, want int) string {
		t.Helper()
		s, _ := d.send("boss", "PATCH", path, "application/json", strings.NewReader(body), want)
		return s
	}
	// Existing stock gets numbers later, on its way out or in a count.
	patch("/api/goods/3", `{"goo_version":1,"goo_kind":"Batch"}`, 200)
	agree()
	holds(t, move(3, 1, `"mov_out":1`, sold, "", 200), "Not numbered x 1")
	holds(t, move(3, 1, `"mov_out":1`, sold, "S-1", 200), "S-1 x 1")
	move(3, 1, `"mov_in":0`, counted, "S-2 x 2, S-3 x 1", 200)
	holds(t, d.get("boss", "/api/numbers/numbers?item=3&place=1", 200), `"S-2"`, `"S-3"`)
	lacks(t, d.get("boss", "/api/numbers/numbers?item=3&place=1", 200), "Not numbered")
	patch("/api/goods/3", `{"goo_version":2,"goo_kind":"None"}`, 200)
	move(3, 1, `"mov_out":1`, sold, "", 200)
	patch("/api/goods/3", `{"goo_version":3,"goo_kind":"Serial"}`, 200)
	agree()

	// A trail follows numbers through what was made of them.
	const mixed, party = `,"mov_mix_fk":1`, `,"mov_mix_fk":2`
	move(2, 1, `"mov_in":1`, in, "Y1", 200)
	move(5, 1, `"mov_in":4`, in, "GREEN", 200)
	move(5, 1, `"mov_out":3`, mixed, "GREEN", 200)
	move(5, 1, `"mov_in":1`, mixed, "GREEN", 200)
	move(2, 1, `"mov_in":1`, mixed, "Y2", 200)
	move(2, 1, `"mov_out":2`, party, "Y1, Y2", 200)
	move(4, 1, `"mov_in":1`, party, "T9", 200)
	trail := d.get("boss", "/api/numbers/numbers?trail=1&id="+numberID(t, d, "GREEN"), 200)
	holds(t, trail, `"from":[]`, `"depth":1`, `"depth":2`, `"Y2"`, `"T9"`, `"Shake"`, `"Party"`)
	lacks(t, trail, `"Y1"`)
	trail = d.get("packer", "/api/numbers/numbers?trail=1&id="+numberID(t, d, "T9"), 200)
	holds(t, trail, `"into":[]`, `"Y1"`, `"Y2"`, `"GREEN"`, `"quantity":2`)
	lacks(t, trail, "Shake")

	// Nobody writes entries, and a move with numbers stays as it is.
	d.post("boss", "/api/entries", `{"ent_lot_fk":1,"ent_shl_fk":1,"ent_in":5}`, 422)
	holds(t, patch("/api/moves/2", `{"mov_version":1,"mov_in":7}`, 422), "written down")

	// A scanner finds a product, a number and a document.
	holds(t, d.get("boss", "/api/codes?code=milk", 200), `"route":"goods"`)
	holds(t, d.get("boss", "/api/codes?code=X10", 200), `"route":"lots"`, `"about":"Mixer"`)
	holds(t, d.get("boss", "/api/codes?code=SAL-1", 200), `"title":"Fair"`)
	lacks(t, d.get("packer", "/api/codes?code=SAL-1", 200), "Fair")

	// A checklist judges its lines.
	probe := d.post("boss", "/api/probes", `{"prb_name":"Heat","probe_lines":[{"prl_low":2,"prl_high":8,"prl_value":8},{"prl_low":2,"prl_value":1.9},{"prl_answer":"Pass"},{"prl_answer":"Fail"},{}]}`, 200)
	holds(t, probe, `"prb_failed":2`, `"prb_open":1`, `"prl_result":"Open"`, `"prl_result":"Pass"`)
	d.post("boss", "/api/probes", `{"prb_name":"Heat","probe_lines":[{"prl_result":"Pass"}]}`, 422)

	// All of it is there again after a restart.
	a.Close()
	if a, e = Open(o); e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d = desk{t, a}
	agree()
	holds(t, d.get("boss", "/api/probes/1", 200), `"prb_failed":2`)
	var tools []string
	for _, x := range a.tools(true) {
		tools = append(tools, argString(x, "name"))
	}
	holds(t, strings.Join(tools, " "), "number_history", "numbers_available", "find_code")
}

func version(t *testing.T, d desk, route string, id int) string {
	t.Helper()
	return fmt.Sprint(num(d.a.state.find(route, id)["version"]))
}
func numberID(t *testing.T, d desk, name string) string {
	t.Helper()
	var found []Row
	if e := json.Unmarshal([]byte(d.get("boss", "/api/codes?code="+name, 200)), &found); e != nil || len(found) != 1 {
		t.Fatal(name, found, e)
	}
	return fmt.Sprint(num(found[0]["id"]))
}

func TestBarcode(t *testing.T) {
	if len(code128) != 107 {
		t.Fatal(len(code128), "symbols")
	}
	for i, w := range code128 {
		sum := 0
		for _, c := range w {
			sum += int(c - '0')
		}
		if want := 11; sum != want && !(i == 106 && sum == 13) {
			t.Errorf("symbol %d is %d wide", i, sum)
		}
	}
	// 10 of margin on both sides, start, three letters, check and stop.
	if s := string(barcode("X<1")); !strings.Contains(s, `viewBox="0 0 88 40"`) || !strings.Contains(s, "X&lt;1") {
		t.Fatal(s)
	}
	if barcode("Überall") != "" || barcode("") != "" {
		t.Fatal("only ASCII has a bar code")
	}
}

// A serial number that arrived once more after it went out has moved on, so
// what sent it out the first time cannot bring it back.
func TestNumberThatMovedOn(t *testing.T) {
	a, e := Open(Options{Dir: pantry(t), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	arrive := func() {
		t.Helper()
		d.post("boss", "/api/moves", `{"mov_goo_fk":2,"mov_shl_fk":1,"mov_in":1,"mov_arr_fk":1,"mov_numbers":"SN1"}`, 200)
	}
	sell := func(id int) {
		t.Helper()
		d.post("boss", "/api/sales", `{"sal_name":"Sale","sale_lines":[{"sli_goo_fk":2,"sli_quantity":1,"sli_numbers":"SN1"}]}`, 200)
		d.post("boss", "/api/actions/ship", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
	}
	undo := func(id, want int) string {
		t.Helper()
		return d.post("boss", "/api/actions/undo", fmt.Sprintf(`{"id":%d,"version":%s}`, id, version(t, d, "sales", id)), want)
	}
	arrive()
	sell(1)
	arrive()
	holds(t, undo(1, 422), "SN1 of Mixer came in again after this")
	sell(2)
	holds(t, undo(1, 422), "SN1 of Mixer came in again after this")
	undo(2, 200)
	holds(t, undo(1, 422), "SN1 of Mixer came in again after this")

	// A count that was put right moved nothing.
	count := func(change string) {
		t.Helper()
		d.post("boss", "/api/moves", `{"mov_goo_fk":2,"mov_shl_fk":1,`+change+`,"mov_cnt_fk":1}`, 200)
	}
	d.post("boss", "/api/moves", `{"mov_goo_fk":2,"mov_shl_fk":1,"mov_in":1,"mov_arr_fk":1,"mov_numbers":"SN2"}`, 200)
	d.post("boss", "/api/sales", `{"sal_name":"Sale","sale_lines":[{"sli_goo_fk":2,"sli_quantity":1,"sli_numbers":"SN2"}]}`, 200)
	d.post("boss", "/api/actions/ship", `{"id":3,"version":1}`, 200)
	count(`"mov_in":1,"mov_numbers":"SN1, SN2"`)
	holds(t, undo(3, 422), "SN2 of Mixer came in again after this")
	count(`"mov_out":1,"mov_numbers":"SN1"`)
	undo(3, 200)

	// When only some come back, somebody has to say which. A batch cannot come
	// back larger than it left.
	d.post("boss", "/api/moves", `{"mov_goo_fk":2,"mov_shl_fk":1,"mov_in":2,"mov_arr_fk":1,"mov_numbers":"SN3, SN4"}`, 200)
	d.post("boss", "/api/moves", `{"mov_goo_fk":5,"mov_shl_fk":1,"mov_in":9,"mov_arr_fk":1,"mov_numbers":"MINT"}`, 200)
	d.post("boss", "/api/sales", `{"sal_name":"Sale","sale_lines":[{"sli_goo_fk":2,"sli_quantity":2,"sli_numbers":"SN3, SN4"},{"sli_goo_fk":5,"sli_quantity":3,"sli_numbers":"MINT"}]}`, 200)
	d.post("boss", "/api/actions/ship", `{"id":4,"version":1}`, 200)
	d.post("boss", "/api/givebacks", `{"gbk_name":"Some of it","gbk_sal_fk":4}`, 200)
	some := d.a.state.last("givebacks")
	back := func(good int, amount, numbers string, want int) string {
		t.Helper()
		return d.post("boss", "/api/moves", fmt.Sprintf(`{"mov_goo_fk":%d,"mov_shl_fk":1,"mov_in":%s,"mov_gbk_fk":%d%s}`, good, amount, some, numbers), want)
	}
	left := func(name string) string {
		t.Helper()
		return fmt.Sprint(d.a.state.find("lots", parseID(numberID(t, d, name)))["left"])
	}
	holds(t, back(2, "1", "", 422), "say which serial numbers of Mixer come back")
	holds(t, back(5, "4", `,"mov_numbers":"MINT x 4"`, 422), "only 3 of MINT went out")
	if left("SN3") != "0" || left("MINT") != "6" {
		t.Fatal(left("SN3"), left("MINT"))
	}
	back(2, "1", `,"mov_numbers":"SN4"`, 200)
	back(5, "3", `,"mov_numbers":"MINT x 3"`, 200)
	if left("SN3") != "0" || left("SN4") != "1" || left("MINT") != "9" {
		t.Fatal(left("SN3"), left("SN4"), left("MINT"))
	}
}

// Only goods with a shelf life expire, and only serial numbers need whole units.
func TestBatchesWithoutAShelfLife(t *testing.T) {
	a, e := Open(Options{Dir: pantry(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("boss", "/api/moves", `{"mov_goo_fk":5,"mov_shl_fk":1,"mov_in":2.5,"mov_arr_fk":1,"mov_numbers":"TEA1"}`, 200)
	if x := a.state.find("lots", 1); x["expiry"] != nil || x["left"] != 2.5 {
		t.Error(x)
	}
	holds(t, d.post("boss", "/api/moves", `{"mov_goo_fk":2,"mov_shl_fk":1,"mov_in":1.5,"mov_arr_fk":1,"mov_numbers":"S1"}`, 422), "move whole units")
}

// checking keeps machines that name the numbers they were made from, and stops
// that name some of those again.
func checking(t *testing.T, change ...string) string {
	t.Helper()
	const more = `"description":"A field."`
	return pantry(t, append([]string{
		`{"name":"mch_lot_fk",`, `{"name":"mch_shl_fk","label":"Shelf","type":"integer",` + more + `,"default":1},{"name":"mch_numbers","label":"Numbers","type":"string",` + more + `,"optional":true,"fixed":"mch_goo_fk"},{"name":"mch_mch_fk","label":"Part of","type":"integer",` + more + `,"optional":true},{"name":"mch_lot_fk",`,
		`"machines":{"here":[`, `"machines":{"whole":[{"Field":"mch_mch_fk","Op":"missing"}],"part":[{"Field":"mch_mch_fk","Op":"present"}],"here":[`,
		`"Counts":["mov_cnt_fk"]`, `"Names":[{"Resource":"machines","Item":"mch_goo_fk","Quantity":"mch_quantity","Numbers":"mch_numbers","Place":"mch_shl_fk","Scope":"whole"},{"Resource":"machines","Item":"mch_goo_fk","Quantity":"mch_quantity","Numbers":"mch_numbers","Among":["mch_mch_fk.mch_numbers"],"Scope":"part"}],"Counts":["mov_cnt_fk"]`,
	}, change...)...)
}

func TestNamesAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Scope":"whole"`, `"Scope":"half"`, "known resource"},
		{`"Place":"mch_shl_fk"`, `"Place":"mch_goo_fk"`, "same places"},
		{`"Quantity":"mch_quantity"`, `"Quantity":"mch_name"`, "cannot name numbers"},
		{`"Among":["mch_mch_fk.mch_numbers"]`, `"Among":["mch_mch_fk.mch_quantity"]`, "no text with numbers"},
		{`"Among":["mch_mch_fk.mch_numbers"],`, ``, "place or a text"},
		{`"fixed":"mch_goo_fk"`, `"fixed":"mch_nothing"`, "cannot be fixed"},
	} {
		a, e := Open(Options{Dir: checking(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestNames(t *testing.T) {
	a, e := Open(Options{Dir: checking(t), File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC) },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	add := func(route, body string, want int) Row {
		t.Helper()
		var x Row
		json.Unmarshal([]byte(d.post("boss", "/api/"+route, body, want)), &x)
		return x
	}
	id := func(x Row, name string) int { return num(x[name]) }
	good := id(add("goods", `{"goo_name":"Cheese","goo_kind":"Batch"}`, 200), "goo_id")
	arrival := id(add("arrivals", `{"arr_name":"Truck"}`, 200), "arr_id")
	add("moves", fmt.Sprintf(`{"mov_goo_fk":%d,"mov_shl_fk":1,"mov_in":10,"mov_numbers":"A x 6, B x 4","mov_arr_fk":%d}`, good, arrival), 200)
	machine := func(quantity int, more string, want int) Row {
		t.Helper()
		return add("machines", fmt.Sprintf(`{"mch_name":"Slicer","mch_goo_fk":%d,"mch_quantity":%d%s}`, good, quantity, more), want)
	}
	machine(3, ``, 422)
	machine(3, `,"mch_numbers":"C"`, 422)
	machine(5, `,"mch_numbers":"B"`, 422)
	machine(3, `,"mch_shl_fk":2,"mch_numbers":"B"`, 422)
	if x := machine(10, ``, 200); x["mch_numbers"] != "A x 6, B x 4" {
		t.Error("everything there is needs no word:", x["mch_numbers"])
	}
	whole := machine(5, `,"mch_numbers":"a x 3, B"`, 200)
	if whole["mch_numbers"] != "A x 3, B x 2" {
		t.Error(whole["mch_numbers"])
	}
	part := fmt.Sprintf(`,"mch_mch_fk":%d`, id(whole, "mch_id"))
	machine(2, part, 422)
	machine(3, part+`,"mch_numbers":"B"`, 422)
	if x := machine(2, part+`,"mch_numbers":"b"`, 200); x["mch_numbers"] != "B x 2" {
		t.Error(x["mch_numbers"])
	}
	// The numbers stay what they were, and the rest can change.
	path := fmt.Sprintf("/api/machines/%d", id(whole, "mch_id"))
	d.send("boss", "PATCH", path, "application/json", strings.NewReader(`{"mch_version":1,"mch_numbers":"A x 5"}`), 422)
	d.patch("boss", path, `{"mch_version":1,"mch_name":"Cutter"}`)
}

// A blocked batch cannot leave with a sale, also when sales may move held
// numbers. What came in on that same sale may.
func TestNumbersStay(t *testing.T) {
	stay := `"Free":["mov_cnt_fk","mov_sal_fk"],"Stay":{"View":"blocked","Links":["mov_sal_fk"]}`
	a, e := Open(Options{Dir: pantry(t, `"New":["mov_arr_fk",`, `"New":["mov_arr_fk","mov_sal_fk",`, `"Free":["mov_cnt_fk"]`, stay), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	move := func(more string, want int) string {
		t.Helper()
		return d.post("boss", "/api/moves", `{"mov_goo_fk":1,`+more+`}`, want)
	}
	move(`"mov_shl_fk":1,"mov_in":5,"mov_arr_fk":1,"mov_numbers":"A"`, 200)
	move(`"mov_shl_fk":1,"mov_in":5,"mov_arr_fk":1,"mov_numbers":"B"`, 200)
	for n, shelf := range []int{2, 1, 2} {
		d.post("boss", "/api/sales", fmt.Sprintf(`{"sal_name":"S%d","sal_shl_fk":%d,"sale_lines":[{"sli_goo_fk":1,"sli_quantity":1}]}`, n, shelf), 200)
	}
	move(`"mov_shl_fk":2,"mov_in":2,"mov_sal_fk":1,"mov_numbers":"A"`, 200)
	d.post("boss", "/api/actions/block", `{"id":1,"version":2}`, 200)
	holds(t, move(`"mov_shl_fk":1,"mov_out":1,"mov_sal_fk":2,"mov_numbers":"A"`, 422), "stays here until somebody decides")
	holds(t, move(`"mov_shl_fk":1,"mov_out":6,"mov_sal_fk":2`, 422), "only 5 of Milk can be used here")
	holds(t, d.get("boss", "/api/numbers/numbers?item=1&place=1&quantity=3&with=mov_sal_fk:2", 200), `"suggestion":"B x 3"`, `"held":"is on hold"`)
	holds(t, move(`"mov_shl_fk":1,"mov_out":5,"mov_sal_fk":2`, 200), `"B x 5"`)
	holds(t, move(`"mov_shl_fk":2,"mov_out":1,"mov_sal_fk":3,"mov_numbers":"A"`, 422), "stays here")
	move(`"mov_shl_fk":2,"mov_out":2,"mov_sal_fk":1,"mov_numbers":"A"`, 200)

	for _, x := range [][2]string{{strings.Replace(stay, "blocked", "nothing", 1), "a view of numbers that stay"}, {strings.Replace(stay, `"Links":["mov_sal_fk"]`, `"Links":["mov_name"]`, 1), "a link mov_name"}} {
		a, e := Open(Options{Dir: pantry(t, `"Free":["mov_cnt_fk"]`, x[0]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[1]) {
			t.Errorf("%s: %v", x[0], e)
		}
	}
}

// A step leaves the numbers alone that another open record names.
func TestClaimedNumbers(t *testing.T) {
	const back, view = `"Back":{"mov_gbk_fk"`, `"Views":{`
	const claims = `"Claims":[{"Resource":"sale_lines","Item":"sli_goo_fk","Numbers":"sli_numbers","Scope":"large"}],`
	const large = `"sale_lines":{"large":[{"Field":"sli_quantity","Op":"gte","Values":["5"]}]},`
	const split, unclaimed = `"Values":{"mch_lot_fk":"$number.id","mch_name":"$sal_name"}`, `"Values":{"mch_lot_fk":"$number.id","mch_name":"$sal_name"},"Unclaimed":true`
	a, e := Open(Options{Dir: pantry(t, back, claims+back, view, view+large, split, unclaimed), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("boss", "/api/moves", `{"mov_goo_fk":1,"mov_shl_fk":1,"mov_in":40,"mov_arr_fk":1,"mov_numbers":"A x 20, B x 20"}`, 200)
	sale := func(numbers string, quantity int) {
		t.Helper()
		d.post("boss", "/api/sales", fmt.Sprintf(`{"sal_name":"S","sale_lines":[{"sli_goo_fk":1,"sli_quantity":%d,"sli_numbers":%q}]}`, quantity, numbers), 200)
	}
	sale("A x 3, B x 3", 6) // large itself, which does not stop its own step
	sale("a x 5", 5)        // claims A
	sale("B x 4", 4)        // too small to claim anything
	d.post("boss", "/api/actions/ship", `{"id":1,"version":1}`, 200)
	d.post("boss", "/api/actions/undo", `{"id":1,"version":1}`, 200)
	holds(t, d.get("boss", "/api/machines/1", 200), `"mch_lot_fk":1`, `"mch_gone":false`)
	holds(t, d.get("boss", "/api/machines/2", 200), `"mch_lot_fk":2`, `"mch_gone":true`)

	for _, x := range [][2]string{
		{strings.Replace(claims, "large", "small", 1), "a view for its claims"},
		{strings.Replace(claims, "sli_goo_fk", "sli_sal_fk", 1), "finds no item on sale_lines"},
		{strings.Replace(claims, `"sli_numbers"`, `"sli_quantity"`, 1), "no text with numbers for sale_lines"},
		{"", "undoing"},
	} {
		a, e := Open(Options{Dir: pantry(t, back, x[0]+back, view, view+large, split, unclaimed), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[1]) {
			t.Errorf("%s: %v", x[0], e)
		}
	}
}
