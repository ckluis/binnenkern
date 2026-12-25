package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const partsModel = `[
{"route":"users","table":"user_usr","fields":[{"name":"usr_id","label":"ID","type":"integer","description":"A."},{"name":"usr_version","label":"Version","type":"integer","description":"A."},{"name":"usr_name","label":"Name","type":"string","description":"A."}]},
{"route":"codes","table":"code_cod","fields":[{"name":"cod_id","label":"ID","type":"integer","description":"A."},{"name":"cod_version","label":"Version","type":"integer","description":"A."},{"name":"cod_name","label":"Name","type":"string","description":"A."},
 {"name":"cod_parts","label":"Rate of its parts","type":"number","description":"A.","formula":"sum(cop_rate)"},
 {"name":"cod_rate","label":"Rate","type":"number","description":"A.","minimum":0,"maximum":100,"default":0,"yields":"cod_parts"},
 {"name":"cod_twice","label":"Twice","type":"number","description":"A.","formula":"cod_rate * 2"}]},
{"route":"code_parts","table":"code_part_cop","fields":[{"name":"cop_id","label":"ID","type":"integer","description":"A."},{"name":"cop_version","label":"Version","type":"integer","description":"A."},{"name":"cop_cod_fk","label":"Code","type":"integer","description":"A."},{"name":"cop_position","label":"Position","type":"integer","description":"A."},
 {"name":"cop_cod_part_fk","label":"Part","type":"integer","description":"A.","differs":"cop_cod_fk"},{"name":"cop_rate","label":"Rate","type":"number","description":"A.","default":0,"derived":true,"from":"cop_cod_part_fk.cod_rate"}]},
{"route":"sales","table":"sale_sal","fields":[{"name":"sal_id","label":"ID","type":"integer","description":"A."},{"name":"sal_version","label":"Version","type":"integer","description":"A."},{"name":"sal_name","label":"Name","type":"string","description":"A."},{"name":"sal_state","label":"State","type":"string","description":"A.","enum":["Open","Booked"],"default":"Open"}]},
{"route":"sale_lines","table":"sale_line_sln","fields":[{"name":"sln_id","label":"ID","type":"integer","description":"A."},{"name":"sln_version","label":"Version","type":"integer","description":"A."},{"name":"sln_sal_fk","label":"Sale","type":"integer","description":"A."},{"name":"sln_position","label":"Position","type":"integer","description":"A."},
 {"name":"sln_cod_fk","label":"Code","type":"integer","description":"A.","optional":true},{"name":"sln_net","label":"Net","type":"number","description":"A.","unit":"USD"},{"name":"sln_rate","label":"Rate","type":"number","description":"A.","default":0,"derived":true,"from":"sln_cod_fk.cod_rate"},{"name":"sln_tax","label":"Tax","type":"number","description":"A.","unit":"USD","formula":"sln_net * sln_rate / 100"}]},
{"route":"entries","table":"entry_ent","fields":[{"name":"ent_id","label":"ID","type":"integer","description":"A."},{"name":"ent_version","label":"Version","type":"integer","description":"A."},{"name":"ent_name","label":"Name","type":"string","description":"A."}]},
{"route":"entry_lines","table":"entry_line_enl","fields":[{"name":"enl_id","label":"ID","type":"integer","description":"A."},{"name":"enl_version","label":"Version","type":"integer","description":"A."},{"name":"enl_ent_fk","label":"Entry","type":"integer","description":"A."},{"name":"enl_position","label":"Position","type":"integer","description":"A."},
 {"name":"enl_cod_fk","label":"Code","type":"integer","description":"A.","optional":true},{"name":"enl_net","label":"Net","type":"number","description":"A.","unit":"USD","default":0},{"name":"enl_tax","label":"Tax","type":"number","description":"A.","unit":"USD","default":0}]}]`

const partsApp = `{"name":"Parts","home":"/sales","IdentityResource":"users","DefaultUser":1,
"Lines":{"code_parts":{"Parent":"codes","Link":"cop_cod_fk","Position":"cop_position"},"sale_lines":{"Parent":"sales","Link":"sln_sal_fk","Position":"sln_position","Minimum":1},"entry_lines":{"Parent":"entries","Link":"enl_ent_fk","Position":"enl_position","Minimum":1}},
"Actions":{"book":{"Description":"Book it.","Resource":"sales","Require":{"sal_state":"Open"},"Set":{"sal_state":"Booked"}}},
"Workflows":{"booked":{"Resource":"sales","On":"book","Steps":[{"Create":{"Create":"entries","Values":{"ent_name":"$sal_name"},"Lines":[
 {"Into":"entry_lines","Each":"sale_lines","Merge":true,"Nonzero":"enl_net","Values":{"enl_cod_fk":"$sln_cod_fk","enl_net":"$sln_net","enl_tax":"$sln_tax"},
  "Parts":{"Of":"enl_cod_fk","Lines":"code_parts","As":"cop_cod_part_fk","Share":"cop_rate","Amounts":["enl_tax"]}}]}}]}}}`

func partsHouse(t *testing.T, change ...string) string {
	t.Helper()
	app, model := partsApp, partsModel
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}],
	"codes":[{"id":1,"version":1,"name":"State","rate":6.25},{"id":2,"version":1,"name":"City","rate":1},{"id":3,"version":1,"name":"Transit","rate":1},{"id":4,"version":1,"name":"None","rate":0}]}`} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// A tax code is typed, or it is made up of others. What is booked with it goes
// to each of those, to the cent.
func TestParts(t *testing.T) {
	a, _ := bothWays(t, bk.Options{Dir: partsHouse(t), DatabaseURL: os.Getenv("BK_PARTS_TEST_DATABASE"), HoldSchedules: true,
		Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})

	// The typed rate gives way to the parts, and a calculation reads the new one.
	has(t, a.do("POST", "/api/codes", `{"cod_name":"Town","cod_rate":5,"code_parts":[{"cop_cod_part_fk":1},{"cop_cod_part_fk":2},{"cop_cod_part_fk":3}]}`, 200), `"cod_rate":8.25`, `"cod_twice":16.5`)
	has(t, a.do("PATCH", "/api/codes/5", `{"cod_version":1,"cod_rate":3}`, 200), `"cod_rate":8.25`)
	// Without parts it is typed again.
	has(t, a.do("PATCH", "/api/codes/5", `{"cod_version":2,"cod_rate":3,"code_parts":[]}`, 200), `"cod_rate":3`, `"cod_twice":6`)
	has(t, a.do("PATCH", "/api/codes/5", `{"cod_version":3,"code_parts":[{"cop_cod_part_fk":1},{"cop_cod_part_fk":2},{"cop_cod_part_fk":3}]}`, 200), `"cod_rate":8.25`)
	a.do("PATCH", "/api/codes/5", `{"cod_version":4,"code_parts":[{"cop_cod_part_fk":5}]}`, 422)

	// 10.10 of tax over 6.25, 1 and 1 is 7.65, 1.23 and 1.22: the last part takes
	// what rounding leaves. The state is also on the second line and comes
	// together with its part of the first one.
	a.do("POST", "/api/sales", `{"sal_name":"Mixed","sale_lines":[{"sln_cod_fk":5,"sln_net":122.42},{"sln_cod_fk":1,"sln_net":100},{"sln_net":7},{"sln_cod_fk":4,"sln_net":9}]}`, 200)
	a.do("POST", "/api/actions/book", `{"id":1,"version":1}`, 200)
	entry := a.get("/api/entries/1")
	has(t, entry, `"enl_cod_fk":1,"enl_ent_fk":1,"enl_id":1,"enl_net":222.42,"enl_position":1,"enl_tax":13.9`,
		`"enl_cod_fk":2,"enl_ent_fk":1,"enl_id":2,"enl_net":122.42,"enl_position":2,"enl_tax":1.23`,
		`"enl_cod_fk":3,"enl_ent_fk":1,"enl_id":3,"enl_net":122.42,"enl_position":3,"enl_tax":1.22`,
		`"enl_net":7`, `"enl_cod_fk":4`)
	if strings.Contains(entry, `"enl_cod_fk":5`) {
		t.Fatal("the code itself is still on a line:", entry)
	}

	for _, wrong := range [][3]string{
		{`"yields":"cod_parts"`, `"yields":"cod_name"`, "cannot yield"},
		{`"yields":"cod_parts"`, `"yields":"cod_twice"`, "cannot yield"},
		{`"As":"cop_cod_part_fk"`, `"As":"cop_cod_fk"`, "booked"},
		{`"Share":"cop_rate"`, `"Share":"cop_name"`, "booked"},
		{`"Amounts":["enl_tax"]`, `"Amounts":["enl_cod_fk"]`, "booked"},
		{`"Merge":true,`, ``, "booked"},
	} {
		if _, e := bk.Open(bk.Options{Dir: partsHouse(t, wrong[0], wrong[1]), File: filepath.Join(t.TempDir(), "state.json")}); e == nil || !strings.Contains(e.Error(), wrong[2]) {
			t.Fatalf("%s: %v", wrong[1], e)
		}
	}
}
