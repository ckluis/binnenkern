package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// scattered is the trading application where goods lie at several firms. A part
// of an order can leave from another one, and each firm gets its own list.
func scattered(change ...string) []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.TrimSuffix(name[4:], "_fk"), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	return append([]string{
		`{"route":"asks"`, strings.Join([]string{
			table("heaps", "heap_hea", "hea", field("hea_god_fk", "integer", ""), field("hea_frm_fk", "integer", ""), field("hea_free", "number", "")),
			table("tills", "till_til", "til", field("til_name", "string", ""), field("til_frm_fk", "integer", "")),
			table("moves", "move_mve", "mve", field("mve_name", "string", ""), field("mve_frm_fk", "integer", "")),
			table("move_lines", "move_line_mvl", "mvl", field("mvl_mve_fk", "integer", ""), field("mvl_position", "integer", ""), field("mvl_oln_fk", "integer", ""), field("mvl_before", "number", `,"from":"mvl_oln_fk.oln_count","derived":true,"default":0`), field("mvl_count", "number", ""), field("mvl_rest", "number", `,"formula":"mvl_before - mvl_count","minimum":0,"refusal":"The order asks for less."`)),
		}, ",") + `,{"route":"asks"`,
		`{"name":"oln_pri_fk"`, field("oln_frm_fk", "integer", `,"optional":true`) + "," + field("oln_buy_fk", "integer", `,"optional":true,"derived":true`) + `,{"name":"oln_pri_fk"`,
		`{"name":"buy_status"`, field("buy_frm_fk", "integer", `,"optional":true`) + `,{"name":"buy_status"`,
		`"buy_lines":{`, `"move_lines":{"Parent":"moves","Link":"mvl_mve_fk","Position":"mvl_position","Minimum":1},"buy_lines":{`,
		`"Views":{`, `"Views":{"firms":{"named":[{"Field":"frm_name","Op":"present"}]},`,
		`"book":{`, `"part":{"Description":"Let a part leave from another firm.","Resource":"orders","Inputs":["mve_frm_fk"],"Creates":{"Create":"moves","Values":{"mve_name":"$ord_name"},"Lines":[{"Into":"move_lines","Each":"order_lines","Inputs":["mvl_count"],"Nonzero":"mvl_count","Upto":["$hea_free"],"Beside":{"heaps":{"hea_god_fk":"$oln_god_fk","hea_frm_fk":"$mve_frm_fk"}},"Values":{"mvl_oln_fk":"$oln_id","mvl_count":"$oln_count"}}]}},"spread":{"Description":"Bring something to every firm.","Resource":"firms"},"gather":{"Description":"Make a list for each firm.","Resource":"orders"},"book":{`,
		`"Workflows":{`, `"Workflows":{"spreading":{"Resource":"firms","On":"spread","Steps":[{"Create":{"Create":"tills","Each":"firms","Scope":"named","Values":{"til_name":"$frm_name","til_frm_fk":"$this.frm_id"}}}]},"parting":{"Resource":"orders","On":"part","Steps":[{"Each":"move_lines","Of":"$mvl_oln_fk","Set":{"oln_count":"$mvl_rest"}},{"Add":{"Into":"order_lines","Each":"move_lines","Nonzero":"oln_count","Values":{"oln_god_fk":"$mvl_oln_fk.oln_god_fk","oln_price":"$mvl_oln_fk.oln_price","oln_count":"$mvl_count","oln_frm_fk":"$new.moves.mve_frm_fk"}}}]},"gathering":{"Resource":"orders","On":"gather","Steps":[{"Create":{"Create":"buys","Each":"firms","Scope":"named","Filled":true,"Nothing":"Nothing of this order lies at a firm.","Values":{"buy_name":"$ord_name","buy_frm_fk":"$frm_id"},"Lines":[{"Into":"buy_lines","Each":"order_lines","Link":"oln_ord_fk","Match":{"oln_frm_fk":"$buy_frm_fk"},"Marks":"oln_buy_fk","Nonzero":"byl_count","Values":{"byl_god_fk":"$oln_god_fk","byl_count":"$oln_count","byl_price":"$oln_price"}}]}}]},`,
	}, change...)
}

func TestPartsFromOtherPlaces(t *testing.T) {
	a, _ := bazaar(t, scattered()...)
	var firms []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/firms")), &firms); e != nil || len(firms) < 2 {
		t.Fatal(e, firms)
	}
	near, far := int(firms[0]["frm_id"].(float64)), int(firms[1]["frm_id"].(float64))
	a.made("heaps", "hea", fmt.Sprintf(`{"hea_god_fk":3,"hea_frm_fk":%d,"hea_free":7}`, far))
	order := a.made("orders", "ord", `{"ord_name":"Rope","ord_cus_fk":3,"order_lines":[{"oln_god_fk":3,"oln_count":5,"oln_price":9},{"oln_god_fk":3,"oln_count":4},{"oln_god_fk":1,"oln_count":2}]}`)
	lines := func() []map[string]any {
		t.Helper()
		var x struct {
			Lines []map[string]any `json:"order_lines"`
		}
		if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/orders/%d", order))), &x); e != nil {
			t.Fatal(e)
		}
		return x.Lines
	}
	act := func(name, more string, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, order, a.one(fmt.Sprintf("orders/%d", order))["ord_version"], more), status)
	}
	if s := act("gather", "", 422); !strings.Contains(s, "Nothing of this order lies at a firm.") {
		t.Error(s)
	}
	// The dialog follows the firm somebody picks, also while nothing is right yet.
	for _, x := range []struct{ firm, want string }{{fmt.Sprint(near), `"move_lines[0][mvl_count]":0,"move_lines[1][mvl_count]":0`}, {fmt.Sprint(far), `"move_lines[0][mvl_count]":5,"move_lines[1][mvl_count]":2`}} {
		if s := act("part/preview", `,"mve_frm_fk":`+x.firm, 200); !strings.Contains(s, x.want) {
			t.Error(s)
		}
	}
	// No heap was found there, so nothing is there.
	act("part", fmt.Sprintf(`,"mve_frm_fk":%d`, near), 422)
	// Seven lie at the other firm: five for the first line, two for the next.
	act("part", fmt.Sprintf(`,"mve_frm_fk":%d`, far), 200)
	have := lines()
	if len(have) != 5 || have[0]["oln_count"] != 0.0 || have[1]["oln_count"] != 2.0 || have[3]["oln_count"] != 5.0 || have[3]["oln_price"] != 9.0 || have[4]["oln_count"] != 2.0 || have[4]["oln_frm_fk"] != float64(far) || have[4]["oln_position"] != 5.0 {
		t.Fatal(have)
	}
	// Somebody who names the amounts is held by the order, not by the heap.
	if s := act("part", fmt.Sprintf(`,"mve_frm_fk":%d,"move_lines":[{"mvl_oln_fk":%v,"mvl_count":3}]`, near, have[2]["oln_id"]), 422); !strings.Contains(s, "The order asks for less.") {
		t.Error(s)
	}
	act("part", fmt.Sprintf(`,"mve_frm_fk":%d,"move_lines":[{"mvl_oln_fk":%v,"mvl_count":1}]`, near, have[2]["oln_id"]), 200)
	if x := a.one(fmt.Sprintf("orders/%d", order)); x["ord_amount"] != 45.0+40+200 {
		t.Error("the order is worth", x["ord_amount"])
	}

	// One list for each firm that has something, and each line knows its list.
	act("gather", "", 200)
	var buys []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/buys")), &buys); e != nil || len(buys) != 2 {
		t.Fatal(e, buys)
	}
	seen := map[any]int{}
	for _, x := range lines() {
		seen[x["oln_buy_fk"]]++
	}
	if len(seen) != 3 || seen[nil] != 3 || seen[buys[0]["buy_id"]]+seen[buys[1]["buy_id"]] != 3 {
		t.Error(seen)
	}
}

func TestARecordNamesItselfAmongOthers(t *testing.T) {
	a, _ := bazaar(t, scattered()...)
	var firms, tills []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/firms")), &firms); e != nil || len(firms) < 2 {
		t.Fatal(e, firms)
	}
	a.do("POST", "/api/actions/spread", fmt.Sprintf(`{"id":%v,"version":1}`, firms[1]["frm_id"]), 200)
	if e := json.Unmarshal([]byte(a.get("/api/tills")), &tills); e != nil || len(tills) != len(firms) {
		t.Fatal(e, tills)
	}
	for i, x := range tills {
		if x["til_frm_fk"] != firms[1]["frm_id"] || x["til_name"] != firms[i]["frm_name"] {
			t.Error(x)
		}
	}
}

func TestSuggestionsLeaveWhatTheOwnPlaceServes(t *testing.T) {
	a, _ := bazaar(t, scattered(
		`{"name":"god_price"`, `{"name":"god_here","label":"here","type":"number","description":"A field.","default":0},{"name":"god_price"`,
		`"Upto":["$hea_free"]`, `"Less":["$oln_god_fk.god_here"],"Upto":["$hea_free"]`)...)
	var firms []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/firms")), &firms); e != nil || len(firms) == 0 {
		t.Fatal(e, firms)
	}
	far := int(firms[0]["frm_id"].(float64))
	a.made("heaps", "hea", fmt.Sprintf(`{"hea_god_fk":3,"hea_frm_fk":%d,"hea_free":20}`, far))
	a.do("PATCH", "/api/goods/3", `{"god_version":1,"god_here":6}`, 200)
	order := a.made("orders", "ord", `{"ord_name":"Rope","ord_cus_fk":3,"order_lines":[{"oln_god_fk":3,"oln_count":4},{"oln_god_fk":3,"oln_count":5}]}`)
	a.do("POST", "/api/actions/part", fmt.Sprintf(`{"id":%d,"version":1,"mve_frm_fk":%d}`, order, far), 200)
	var lines []map[string]any
	if e := json.Unmarshal([]byte(a.get("/api/move_lines")), &lines); e != nil {
		t.Fatal(e)
	}
	// Six are here: four for the first line, and two of the five of the next.
	if len(lines) != 1 || lines[0]["mvl_count"] != 3.0 {
		t.Error(lines)
	}
}

func TestPlacesAreCheckedAtTheStart(t *testing.T) {
	for name, c := range map[string][]string{
		"a place without a value":        {`"heaps":{"hea_god_fk":"$oln_god_fk","hea_frm_fk":"$mve_frm_fk"}`, `"heaps":{}`},
		"a place nobody knows":           {`"Beside":{"heaps"`, `"Beside":{"piles"`},
		"a place of another kind":        {`"hea_frm_fk":"$mve_frm_fk"`, `"hea_frm_fk":"$oln_god_fk"`},
		"lines without an amount":        {`"Each":"move_lines","Nonzero":"oln_count"`, `"Each":"move_lines"`},
		"lines of another document":      {`"Add":{"Into":"order_lines"`, `"Add":{"Into":"ask_lines"`},
		"words where nothing is refused": {`"Filled":true,"Nothing"`, `"Nothing"`},
	} {
		if x, e := bk.Open(bk.Options{Dir: trading(t, scattered(c...)...)}); e == nil {
			x.Close()
			t.Error(name, "was accepted")
		}
	}
}
