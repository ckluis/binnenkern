package binnenkern

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A step can change the lines it goes through, an action can empty a field of
// its record, and a sum follows the plain link when a table has several.
func TestLinesOfTheirOwn(t *testing.T) {
	dir := pantry(t,
		`"block":{`, `"code_lines":{"Description":"Copy the codes.","Resource":"sales"},"recode":{"Description":"Change the code.","Resource":"goods","Inputs":["goo_code","goo_prefix"],"Optional":["goo_code","goo_prefix"],"Suggest":{"goo_code":"$goo_code"}},"block":{`,
		`"undoing":{`, `"coding":{"Resource":"sales","On":"code_lines","Steps":[{"Of":"sale_lines","Each":"sale_lines","Set":{"sli_numbers":"$sli_goo_fk.goo_code"}}]},"undoing":{`,
		`{"name":"sal_name"`, `{"name":"sal_points","label":"Points","type":"number","description":"A field.","formula":"sum(pnt_value)"},{"name":"sal_name"`,
		`[{"route":"users"`, `[{"route":"points","table":"point_pnt","fields":[{"name":"pnt_id","label":"Id","type":"integer","description":"A field."},{"name":"pnt_version","label":"Version","type":"integer","description":"A field."},{"name":"pnt_sal_fk","label":"Sale","type":"integer","description":"A field."},{"name":"pnt_sal_other_fk","key":"other","label":"Other sale","type":"integer","description":"A field.","optional":true},{"name":"pnt_value","label":"Value","type":"number","description":"A field.","default":0}]},{"route":"users"`)
	page := filepath.Join(dir, "pages/goods/index.html")
	os.WriteFile(page, []byte(`<main source="goods" live>{{iff (findCode "MILK") "found" "lost"}} {{iff (findCode "NONE") "found" "lost"}}</main>`), 0o600)
	a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	holds(t, d.get("boss", "/app/goods", 200), "found lost")

	d.post("boss", "/api/sales", `{"sal_name":"One","sale_lines":[{"sli_goo_fk":1,"sli_quantity":1},{"sli_goo_fk":3,"sli_quantity":1}]}`, 200)
	d.post("boss", "/api/sales", `{"sal_name":"Two","sale_lines":[{"sli_goo_fk":1,"sli_quantity":1}]}`, 200)
	d.post("boss", "/api/actions/code_lines", `{"id":1,"version":1}`, 200)
	holds(t, d.get("boss", "/api/sales/1", 200), `"sli_numbers":"MILK"`, `"sli_numbers":null`)
	holds(t, d.get("boss", "/api/sales/2", 200), `"sli_numbers":null`)

	d.post("boss", "/api/points", `{"pnt_sal_fk":1,"pnt_sal_other_fk":2,"pnt_value":7}`, 200)
	holds(t, d.get("boss", "/api/sales/1", 200), `"sal_points":7`)
	holds(t, d.get("boss", "/api/sales/2", 200), `"sal_points":0`)

	// Left out stays, null empties, and so does a form that showed the value.
	d.post("boss", "/api/actions/recode", `{"id":5,"version":1,"goo_code":"TEE"}`, 200)
	holds(t, d.get("boss", "/api/goods/5", 200), `"goo_code":"TEE"`, `"goo_prefix":"TEA"`)
	d.post("boss", "/api/actions/recode", `{"id":5,"version":2,"goo_code":null}`, 200)
	holds(t, d.get("boss", "/api/goods/5", 200), `"goo_code":null`, `"goo_prefix":"TEA"`)
	d.form("boss", "/api/actions/recode", 200, "id", "1", "version", "1", "goo_code", "", "goo_prefix", "")
	holds(t, d.get("boss", "/api/goods/1", 200), `"goo_code":null`)

	// Changing lines needs lines of the record at hand.
	_, e = Open(Options{Dir: pantry(t, `"undoing":{`, `"coding":{"Resource":"goods","On":"","Steps":[{"Of":"sale_lines","Each":"sale_lines","Set":{"sli_numbers":"x"}}]},"undoing":{`), CheckOnly: true})
	if e == nil || !strings.Contains(e.Error(), "coding") {
		t.Fatal(e)
	}
}
