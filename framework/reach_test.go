package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recalling adds alarms to the pantry. One starts from a number or from an
// arrival, and lists every number it reaches and who bought any of them.
func recalling(more ...string) []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional = `,"optional":true`
	lines := func(by string) string {
		return `"Lines":[{"Into":"alarm_lots","Each":"lots","Trail":{"Of":"numbers"` + by + `,"Deep":"alm_deep"},"Link":"lot_id","Values":{"all_lot_fk":"$lot_id","all_left":"$lot_left"}},
			{"Into":"alarm_sales","Each":"entries","Trail":{"Of":"numbers"` + by + `,"Deep":"alm_deep"},"Link":"ent_lot_fk","Scope":"sold","Merge":true,"Adds":["als_quantity"],"Values":{"als_sal_fk":"$ent_mov_fk.mov_sal_fk","als_quantity":"$ent_out"}}]`
	}
	return append([]string{
		`{"route":"mixes"`, table("alarms", "alarm_alm", "alm", field("alm_name", "string", ""), field("alm_deep", "boolean", `,"default":true`)) + "," +
			table("alarm_lots", "alarm_lot_all", "all", field("all_alm_fk", "integer", ""), field("all_position", "integer", ""), field("all_lot_fk", "integer", ""), field("all_left", "number", "")) + "," +
			table("alarm_sales", "alarm_sale_als", "als", field("als_alm_fk", "integer", ""), field("als_position", "integer", ""), field("als_sal_fk", "integer", ""), field("als_quantity", "number", "")) + `,{"route":"mixes"`,
		`{"name":"ent_in"`, `{"name":"ent_sal_fk","label":"Sold","type":"integer","description":"A field.","optional":true,"derived":true,"from":"ent_mov_fk.mov_sal_fk"},{"name":"ent_in"`,
		`"Views":{`, `"Views":{"entries":{"sold":[{"Field":"ent_sal_fk","Op":"present"}]},`,
		`"Lines":{`, `"Lines":{"alarm_lots":{"Parent":"alarms","Link":"all_alm_fk","Position":"all_position"},"alarm_sales":{"Parent":"alarms","Link":"als_alm_fk","Position":"als_position"},`,
		`"Through":["mov_mix_fk"]`, `"Through":["mov_mix_fk"],"Parties":{"Field":"ent_sal_fk","Links":["mov_sal_fk","mov_gbk_fk"]},"Passes":{"From":"blocked","Set":{"lot_state":"Blocked"}}`,
		`"Actions":{`, `"Actions":{"alarm":{"Description":"Call it back.","Resource":"lots","Inputs":["alm_deep"],"Set":{"lot_state":"Blocked"},"Creates":{"Create":"alarms","Values":{"alm_name":"$lot_name"},` + lines("") + `}},
			"alarm_arrival":{"Description":"Call all of it back.","Resource":"arrivals","Creates":{"Create":"alarms","Values":{"alm_name":"$arr_name"},` + lines(`,"By":"mov_arr_fk"`) + `}},`,
		`"lots"],"Pages":["goods"]`, `"lots"],"Pages":["goods","lots"]`,
		`"Policies":{`, `"Lifecycles":{"lot_state":{"Resource":"lots","Allowed":{"":["Fine"],"Fine":["Blocked"]},"Via":{"Blocked":["block","alarm","alarm_arrival"]},"ActionOnly":true}},"Policies":{`,
		`"Workflows":{`, `"Workflows":{"holding":{"Resource":"arrivals","On":"alarm_arrival","Steps":[{"Of":"$all_lot_fk","Each":"alarm_lots","Set":{"lot_state":"Blocked"}}]},`,
	}, more...)
}

func TestReachIsChecked(t *testing.T) {
	for _, x := range [][2]string{
		{`"From":"blocked"`, `"From":"gone"`},
		{`"Set":{"lot_state":"Blocked"}},"Counts"`, `"Set":{"lot_state":"Lost"}},"Counts"`},
		{`"Trail":{"Of":"numbers","Deep":"alm_deep"},"Link":"lot_id"`, `"Trail":{"Of":"letters","Deep":"alm_deep"},"Link":"lot_id"`},
		{`"Trail":{"Of":"numbers","Deep":"alm_deep"},"Link":"lot_id"`, `"Trail":{"Of":"numbers","Deep":"alm_name"},"Link":"lot_id"`},
		{`"Trail":{"Of":"numbers","Deep":"alm_deep"},"Link":"lot_id"`, `"Trail":{"Of":"numbers","Deep":"alm_deep"},"Link":"lot_goo_fk"`},
		{`"Parties":{"Field":"ent_sal_fk"`, `"Parties":{"Field":"ent_in"`},
		{`"Links":["mov_sal_fk",`, `"Links":["mov_goo_fk",`},
		{`"Parties":{"Field"`, `"Undone":{"mov_gbk_fk":"mov_gbk_fk"},"Parties":{"Field"`},
		{`"By":"mov_arr_fk"`, `"By":"mov_sal_fk"`},
		{`"Trail":{"Of":"numbers","By":"mov_arr_fk","Deep":"alm_deep"},"Link":"lot_id"`, `"Trail":{"Of":"numbers","Deep":"alm_deep"},"Link":"lot_id"`},
	} {
		a, e := Open(Options{Dir: pantry(t, recalling(x[0], x[1])...), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		}
	}
}

// What was made from a number is part of its trail, in both directions, and an
// action can start from all of it.
func TestReach(t *testing.T) {
	dir := pantry(t, recalling()...)
	if e := os.MkdirAll(filepath.Join(dir, "pages/lots"), 0o755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "pages/lots/index.html"), []byte(`<main source="lots" live>{{with numberHolders "numbers" .rows "lot_id"}}{{range .parties}}{{.party.sal_name}} {{.quantity}}, {{end}}{{.unseen}} unseen{{end}}</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "packer", User: 1, Role: "packer", Secret: "packer"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	move := func(good int, amount, link, numbers string, want int) string {
		t.Helper()
		return d.post("boss", "/api/moves", fmt.Sprintf(`{"mov_goo_fk":%d,"mov_shl_fk":1,%s,%s,"mov_numbers":%q}`, good, amount, link, numbers), want)
	}
	sell := func(id, good int, numbers string, amount int) {
		t.Helper()
		d.post("boss", "/api/sales", fmt.Sprintf(`{"sal_name":"Sale","sale_lines":[{"sli_goo_fk":%d,"sli_quantity":%d,"sli_numbers":%q}]}`, good, amount, numbers), 200)
		d.post("boss", "/api/actions/ship", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
	}
	const truck, shake, party = `"mov_arr_fk":1`, `"mov_mix_fk":1`, `"mov_mix_fk":2`
	move(5, `"mov_in":10`, truck, "GREEN", 200)
	d.post("boss", "/api/arrivals", `{"arr_name":"Van"}`, 200)
	move(5, `"mov_in":10`, `"mov_arr_fk":2`, "BLACK", 200)
	move(5, `"mov_out":4`, shake, "GREEN", 200)
	move(2, `"mov_in":2`, shake, "M1, M2", 200)
	move(3, `"mov_in":5`, shake, "", 200)
	sell(1, 5, "GREEN", 2)
	sell(2, 2, "M1", 1)
	sell(3, 5, "BLACK", 3)
	green := numberID(t, d, "GREEN")

	reach := d.get("boss", "/api/numbers/numbers?reach="+green, 200)
	holds(t, reach, `"M1"`, `"M2"`, `"Shake"`, `"made":true`, `"Salt"`, `"hidden":0`, `"from":[]`, `"unknown":0`, `"unseen":0`)
	if n := strings.Count(reach, `"party":`); n != 2 {
		t.Fatalf("%d parties: %s", n, reach)
	}
	lacks(t, reach, `"BLACK"`)
	if got := d.get("boss", "/api/numbers/numbers?reach=mov_arr_fk:1", 200); !strings.Contains(got, `"GREEN"`) || !strings.Contains(got, `"M1"`) || strings.Contains(got, `"BLACK"`) {
		t.Fatal(got)
	}
	holds(t, d.get("boss", "/api/numbers/numbers?reach="+numberID(t, d, "M2"), 200), `"into":[]`, `"GREEN"`)
	// A role that cannot read the document does not learn about it.
	lacks(t, d.get("packer", "/api/numbers/numbers?reach="+green, 200), "Shake", `"party":`)
	d.get("packer", "/api/numbers/numbers?reach=mov_arr_fk:1", 404)
	d.get("boss", "/api/numbers/numbers?reach=mov_goo_fk:99", 404)
	d.get("boss", "/api/numbers/numbers?reach=nothing:1", 404)

	holds(t, d.get("packer", "/api/numbers/numbers?reach="+green, 200), `"unseen":3`)

	page := func(token string) string {
		t.Helper()
		return d.get(token, "/lots", 200)
	}
	holds(t, page("boss"), "Sale 2, Sale 1, Sale 3, 0 unseen")
	holds(t, page("packer"), "6 unseen")

	// Only the number itself, or all that was made from it.
	alarm := func(id, lots, sales int) {
		t.Helper()
		count := func(route string) (n int) {
			for _, x := range a.state.where(route, "alm_fk", float64(id)) {
				if x["alm_fk"] == float64(id) {
					n++
				}
			}
			return n
		}
		if l, s := count("alarm_lots"), count("alarm_sales"); l != lots || s != sales {
			t.Fatalf("alarm %d has %d numbers and %d sales", id, l, s)
		}
	}
	d.post("boss", "/api/actions/alarm", `{"id":`+numberID(t, d, "BLACK")+`,"version":`+version(t, d, "lots", parseID(numberID(t, d, "BLACK")))+`,"alm_deep":true}`, 200)
	alarm(1, 1, 1)
	d.post("boss", "/api/actions/alarm", `{"id":`+green+`,"version":`+version(t, d, "lots", parseID(green))+`,"alm_deep":false}`, 200)
	alarm(2, 1, 1)
	d.post("boss", "/api/actions/alarm_arrival", `{"id":1,"version":1}`, 200)
	alarm(3, 3, 2)
	state := func(name string) string {
		t.Helper()
		return argString(a.state.find("lots", parseID(numberID(t, d, name))), "state")
	}
	if state("M1") != "Blocked" || state("M2") != "Blocked" {
		t.Fatal(state("M1"), state("M2"))
	}

	// What comes out later is held as well, but not what came from elsewhere or
	// from other goods.
	move(4, `"mov_in":1`, shake, "T1", 200)
	move(5, `"mov_in":5`, truck, "WHITE", 200)
	move(5, `"mov_out":2`, party, "WHITE", 200)
	move(4, `"mov_in":1`, party, "T2", 200)
	if state("T1") != "Blocked" || state("T2") != "Fine" || state("WHITE") != "Fine" {
		t.Fatal(state("T1"), state("T2"), state("WHITE"))
	}
	holds(t, move(4, `"mov_out":1`, `"mov_sal_fk":1`, "T1", 422), "on hold")
}

// Only a whole number counts, not one that starts with it.
func TestNaming(t *testing.T) {
	rows := []Row{{"id": 1, "text": "B-12 x 3, B-7 x 2"}, {"id": 2, "text": "B-71"}, {"id": 3, "text": nil}, {"id": 4, "text": "b-6..B-9"}, {"id": 5, "text": "B-7 x 0"}}
	var got []int
	for _, x := range naming(rows, "text", "B-7") {
		got = append(got, x["id"].(int))
	}
	if fmt.Sprint(got) != "[1 4]" {
		t.Fatal(got)
	}
}
