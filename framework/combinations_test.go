package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// styled is the trading application where a style comes in sizes and colors,
// and a good is one combination of them.
func styled(change ...string) []string {
	text := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(name[4:], "_", " "), kind, more)
	}
	table := func(route, table, p string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s,%s,%s]}`, route, table, text(p+"_id", "integer", ""), text(p+"_version", "integer", ""), strings.Join(fields, ","))
	}
	return append([]string{
		`{"route":"customers"`, strings.Join([]string{
			table("choice_lists", "choice_list_clt", "clt", text("clt_name", "string", "")),
			table("choices", "choice_chc", "chc", text("chc_clt_fk", "integer", ""), text("chc_position", "integer", `,"default":0`), text("chc_name", "string", ""), text("chc_active", "boolean", `,"default":true`)),
			table("styles", "style_sty", "sty", text("sty_name", "string", ""), text("sty_price", "number", `,"unit":"USD"`), text("sty_clt_first_fk", "integer", `,"optional":true`), text("sty_clt_second_fk", "integer", `,"optional":true`)),
		}, ",") + `,{"route":"customers"`,
		`{"name":"god_name","label":"name","type":"string","description":"A field."`, text("god_sty_fk", "integer", `,"optional":true`) + "," + text("god_chc_first_fk", "integer", `,"optional":true,"within":["god_sty_fk","god_chc_second_fk"]`) + "," + text("god_chc_second_fk", "integer", `,"optional":true`) + `,{"name":"god_name","label":"name","type":"string","description":"A field.","from":"god_sty_fk.sty_name, god_chc_first_fk.chc_name, god_chc_second_fk.chc_name","join":", ","once":true`,
		`{"name":"god_price"`, `{"name":"god_price","from":"god_sty_fk.sty_price"`,
		`"Views":{`, `"Combinations":{"styles":{"Creates":"goods","Link":"god_sty_fk","Choices":"choices","Active":"used","Axes":[{"List":"sty_clt_first_fk","Field":"god_chc_first_fk"},{"List":"sty_clt_second_fk","Field":"god_chc_second_fk"}]}},"Views":{"choices":{"used":[{"Field":"chc_active","Op":"eq","Values":["true"]}]},`,
	}, change...)
}

func TestCombinations(t *testing.T) {
	a, _ := bazaar(t, styled()...)
	size := a.made("choice_lists", "clt", `{"clt_name":"Size"}`)
	color := a.made("choice_lists", "clt", `{"clt_name":"Color"}`)
	ids := map[string]int{}
	for i, x := range []string{"M", "S", "Blue", "Red", "Old"} {
		list := size
		if i > 1 {
			list = color
		}
		ids[x] = a.made("choices", "chc", fmt.Sprintf(`{"chc_clt_fk":%d,"chc_name":%q,"chc_position":%d,"chc_active":%v}`, list, x, 10-i, x != "Old"))
	}
	shirt := a.made("styles", "sty", fmt.Sprintf(`{"sty_name":"Shirt","sty_price":20,"sty_clt_first_fk":%d,"sty_clt_second_fk":%d}`, size, color))
	path := fmt.Sprintf("/api/combinations/styles/%d", shirt)
	type grid struct {
		Columns []map[string]any
		Blocks  []struct {
			Rows []struct {
				Choice map[string]any
				Cells  []struct {
					Key    string
					Record map[string]any
				}
			}
		}
		Others        []map[string]any
		Made, Missing int
	}
	read := func() (g grid) {
		t.Helper()
		if e := json.Unmarshal([]byte(a.get(path)), &g); e != nil {
			t.Fatal(e)
		}
		return g
	}
	// The order of the list counts, and what is not used any more is left out.
	g := read()
	if len(g.Columns) != 2 || g.Columns[0]["chc_name"] != "S" || len(g.Blocks) != 1 || len(g.Blocks[0].Rows) != 2 || g.Missing != 4 || g.Blocks[0].Rows[0].Choice["chc_name"] != "Red" {
		t.Fatalf("%+v", g)
	}
	one := fmt.Sprintf("%d-%d", ids["S"], ids["Red"])
	two := fmt.Sprintf("%d-%d", ids["M"], ids["Blue"])
	a.do("POST", path, fmt.Sprintf(`{"Make":[%q,%q]}`, one, two), 200)
	if g = read(); g.Made != 2 || g.Missing != 2 || g.Blocks[0].Rows[0].Cells[0].Record["god_name"] != "Shirt, S, Red" {
		t.Fatalf("%+v", g)
	}
	// Nothing is made when one of them cannot be.
	a.do("POST", path, fmt.Sprintf(`{"Make":["%d-%d",%q]}`, ids["M"], ids["Red"], one), 409)
	a.do("POST", path, fmt.Sprintf(`{"Make":["%d-%d","%d-%d"]}`, ids["M"], ids["Red"], ids["M"], ids["Red"]), 409)
	a.do("POST", path, fmt.Sprintf(`{"Make":["%d-%d"]}`, ids["M"], ids["Old"]), 422)
	a.do("POST", path, `{"Make":[]}`, 422)
	if g = read(); g.Made != 2 {
		t.Fatal(g.Made)
	}
	// A good that was there joins with its own name, and once per combination.
	rows := a.get("/api/goods")
	if !strings.Contains(rows, "Shirt, M, Blue") {
		t.Fatal(rows)
	}
	a.do("PATCH", "/api/goods/1", fmt.Sprintf(`{"god_version":1,"god_sty_fk":%d,"god_chc_first_fk":%d,"god_chc_second_fk":%d}`, shirt, ids["S"], ids["Red"]), 422)
	name := a.one("goods/1")["god_name"]
	a.do("PATCH", "/api/goods/1", fmt.Sprintf(`{"god_version":1,"god_sty_fk":%d,"god_chc_first_fk":%d,"god_chc_second_fk":%d}`, shirt, ids["S"], ids["Old"]), 200)
	if a.one("goods/1")["god_name"] != name {
		t.Fatal("the good got another name")
	}
	if g = read(); g.Made != 3 || len(g.Blocks[0].Rows) != 3 {
		t.Fatalf("a choice in use has no place: %+v", g)
	}
	a.token = "helper"
	a.do("POST", path, fmt.Sprintf(`{"Make":["%d-%d"]}`, ids["M"], ids["Red"]), 404)
}

func TestCombinationsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Link":"god_sty_fk"`, `"Link":"god_chc_first_fk"`, "need a link"},
		{`"List":"sty_clt_first_fk"`, `"List":"sty_name"`, "cannot use"},
		{`"Active":"used"`, `"Active":"other"`, "invalid combinations"},
		{`"join":", "`, `"join":", ","enum":["a"]`, "invalid source"},
	} {
		y, e := bk.Open(bk.Options{Dir: trading(t, styled(x[0], x[1])...)})
		if e == nil {
			y.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}
