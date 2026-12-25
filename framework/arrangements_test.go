package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const plansModel = `[
{"route":"users","table":"user_usr","fields":[{"name":"usr_id","label":"ID","type":"integer","description":"A."},{"name":"usr_version","label":"Version","type":"integer","description":"A."},{"name":"usr_name","label":"Name","type":"string","description":"A."}]},
{"route":"books","table":"book_bok","fields":[{"name":"bok_id","label":"Number","type":"integer","description":"A.","chosen":true},{"name":"bok_version","label":"Version","type":"integer","description":"A."},{"name":"bok_name","label":"Name","type":"string","description":"A."},{"name":"bok_side","label":"Side","type":"string","description":"A.","enum":["In","Out","Own"]}]},
{"route":"lines","table":"line_lin","fields":[{"name":"lin_id","label":"ID","type":"integer","description":"A."},{"name":"lin_version","label":"Version","type":"integer","description":"A."},{"name":"lin_bok_fk","label":"Book","type":"integer","description":"A."},{"name":"lin_day","label":"Day","type":"date","description":"A."},{"name":"lin_up","label":"Up","type":"number","description":"A.","unit":"USD","default":0},{"name":"lin_down","label":"Down","type":"number","description":"A.","unit":"USD","default":0}]},
{"route":"plans","table":"plan_pla","fields":[{"name":"pla_id","label":"ID","type":"integer","description":"A."},{"name":"pla_version","label":"Version","type":"integer","description":"A."},{"name":"pla_name","label":"Name","type":"string","description":"A."}]},
{"route":"plan_lines","table":"plan_line_pll","fields":[{"name":"pll_id","label":"ID","type":"integer","description":"A."},{"name":"pll_version","label":"Version","type":"integer","description":"A."},{"name":"pll_pla_fk","label":"Plan","type":"integer","description":"A."},{"name":"pll_position","label":"Position","type":"integer","description":"A."},
 {"name":"pll_kind","label":"Kind","type":"string","description":"A.","enum":["Heading","Each","One","Total","Result","Share"],"default":"Each"},{"name":"pll_name","label":"Text","type":"string","description":"A.","optional":true},
 {"name":"pll_bok_fk","label":"From","type":"integer","description":"A.","optional":true},{"name":"pll_bok_to_fk","label":"Through","type":"integer","description":"A.","optional":true}]}]`

const plansApp = `{"name":"Plans","home":"/plans","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"USD",
"Lines":{"plan_lines":{"Parent":"plans","Link":"pll_pla_fk","Position":"pll_position"}},
"Reports":{"net":{"Description":"Net.","Metrics":{},"Collections":{"now":{"Resource":"lines","Date":"lin_day","Sum":"lin_up","Less":"lin_down","Groups":["lin_bok_fk"],"NetBy":["lin_bok_fk"]},"before":{"Resource":"lines","Date":"lin_day","Offset":-1,"Sum":"lin_up","Less":"lin_down","Groups":["lin_bok_fk"],"NetBy":["lin_bok_fk"]}}}},
"Arrangements":{"plans":{"Lines":"plan_lines","Groups":"books","Name":"pll_name","Kind":"pll_kind","From":"pll_bok_fk","Until":"pll_bok_to_fk","Side":"bok_side","Turned":["In"],"Kinds":{"Heading":"heading","Each":"groups","One":"sum","Total":"total","Result":"result","Share":"share"}}}}`

const plansPage = `<main source="plans" record=":id">{{$a := arrange "plans" .pla_id "net" "now" "2026-11" (monthsOf "2026-10") ""}}{{range $a.Periods}}|{{.}}|{{end}}{{range $a.Lines}}[{{.Kind}} {{.Name}}{{$x := .}}{{range $i, $n := .Amounts}} {{if and $x.Empty (index $x.Empty $i)}}none{{else}}{{plain $n}}{{end}}{{end}}]{{end}}
{{range $a.Missing}}(missing {{.Name}}{{range .Amounts}} {{plain .}}{{end}}){{end}}{{range $a.Twice}}(twice {{.bok_name}}){{end}}
({{yearBefore "2026-11"}} {{yearBefore "2026-Q4"}} {{yearBefore "2024-02-01..2024-02-29"}} {{yearBefore "all"}}) ({{range monthsOf "2026-Q1"}}{{.}} {{end}}) ({{range monthsOf "2026-01-15..2026-03-02"}}{{.}} {{end}})</main>`

func TestArrangements(t *testing.T) {
	files := map[string]string{"registry.json": plansModel, "app.json": plansApp, "pages/plans/[id].html": plansPage, "seed.json": `{"users":[{"id":1,"version":1,"name":"Ada"}],
"books":[{"id":100,"version":1,"name":"Sales","side":"In"},{"id":110,"version":1,"name":"Advice","side":"In"},{"id":200,"version":1,"name":"Goods","side":"Out"},{"id":300,"version":1,"name":"Rent","side":"Out"},{"id":310,"version":1,"name":"Wages","side":"Out"},{"id":320,"version":1,"name":"Quiet","side":"Out"},{"id":900,"version":1,"name":"Till","side":"Own"}],
"lines":[{"id":1,"version":1,"bok_fk":100,"day":"2026-11-02","up":0,"down":700.10},{"id":2,"version":1,"bok_fk":110,"day":"2026-11-03","up":0,"down":299.90},{"id":3,"version":1,"bok_fk":200,"day":"2026-11-04","up":400,"down":0},{"id":4,"version":1,"bok_fk":300,"day":"2026-11-05","up":150,"down":0},{"id":5,"version":1,"bok_fk":310,"day":"2026-11-06","up":50,"down":0},{"id":6,"version":1,"bok_fk":900,"day":"2026-11-06","up":400,"down":0},{"id":7,"version":1,"bok_fk":300,"day":"2026-10-06","up":25,"down":0}]}`}
	house := func(from, to string) string {
		dir := t.TempDir()
		for name, text := range files {
			path := filepath.Join(dir, name)
			if e := os.MkdirAll(filepath.Dir(path), 0o700); e != nil {
				t.Fatal(e)
			}
			if from != "" {
				text = strings.Replace(text, from, to, 1)
			}
			if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
				t.Fatal(e)
			}
		}
		return dir
	}
	a, _ := bothWays(t, bk.Options{Dir: house("", ""), DatabaseURL: os.Getenv("BK_ARRANGEMENTS_TEST_DATABASE"), HoldSchedules: true,
		Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	a.do("POST", "/api/plans", `{"pla_name":"Results","plan_lines":[{"pll_kind":"Heading","pll_name":"Income"},{"pll_bok_fk":100,"pll_bok_to_fk":110},{"pll_kind":"Total","pll_name":"All income"},{"pll_kind":"One","pll_name":"Cost of goods","pll_bok_fk":200},{"pll_kind":"Result","pll_name":"Gross"},{"pll_kind":"Share","pll_name":"Gross share"},{"pll_kind":"Heading","pll_name":"Costs"},{"pll_bok_fk":300},{"pll_kind":"Total","pll_name":"All costs"},{"pll_kind":"Result","pll_name":"Left"}]}`, 200)
	page := a.get("/plans/1")
	for _, want := range []string{"|2026-11||2026-10|", "[heading Income][groups Sales 700.1 0][groups Advice 299.9 0][total All income 1000 0][sum Cost of goods 400 0][result Gross 600 0][share Gross share 60 none][heading Costs][groups Rent 150 25][total All costs 150 25][result Left 450 -25]",
		"(missing Wages 50 0)", "(2025-11 2025-Q4 2023-02-01..2023-02-28 )", "(2026-01 2026-02 2026-03 )", "(2026-01-15..2026-01-31 2026-02 2026-03-01..2026-03-02 )"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %s in %s", want, page)
		}
	}
	if strings.Contains(page, "twice") || strings.Contains(page, "missing Till") {
		t.Fatal(page)
	}
	a.do("POST", "/api/plans", `{"pla_name":"Double","plan_lines":[{"pll_bok_fk":100,"pll_bok_to_fk":110},{"pll_kind":"One","pll_bok_fk":110}]}`, 200)
	if page = a.get("/plans/2"); !strings.Contains(page, "(twice Advice)") {
		t.Fatal(page)
	}
	a.do("POST", "/api/plans", `{"pla_name":"Mixed","plan_lines":[{"pll_bok_fk":900},{"pll_kind":"One","pll_name":"Less sales","pll_bok_fk":100},{"pll_kind":"Total","pll_name":"Both"}]}`, 200)
	has(t, a.get("/plans/3"), "[groups Till 400 0][sum Less sales -700.1 0][total Both -300.1 0]")
	// A number says where a record stands, so whoever adds it can choose one.
	has(t, a.do("POST", "/api/books", `{"bok_id":305,"bok_name":"Power","bok_side":"Out"}`, 200), `"bok_id":305`)
	has(t, a.do("POST", "/api/books", `{"bok_name":"Next","bok_side":"Out"}`, 200), `"bok_id":901`)
	has(t, a.do("POST", "/api/books", `{"bok_id":305,"bok_name":"Again","bok_side":"Out"}`, 422), "305 is already Power")
	for _, wrong := range []string{"0", "-4", "3.5", `"305"`, "1000000000"} {
		a.do("POST", "/api/books", `{"bok_id":`+wrong+`,"bok_name":"Wrong","bok_side":"Out"}`, 422)
	}
	a.do("PATCH", "/api/books/305", `{"bok_version":1,"bok_id":306}`, 422)
	a.do("POST", "/api/plans", `{"pla_id":7,"pla_name":"Mine"}`, 422)
	has(t, a.get("/openapi.json"), `"title":"Number"`)
	for _, c := range [][3]string{
		{`"Turned":["In"]`, `"Turned":["Left"]`, "known values in Turned"},
		{`"Share":"share"`, `"Share":"part"`, "a meaning for every kind"},
		{`"Until":"pll_bok_to_fk"`, `"Until":"pll_name"`, "first and last record"},
		{`"Groups":"books"`, `"Groups":"gone"`, "lines of its own"},
		{`{"name":"bok_name",`, `{"chosen":true,"name":"bok_name",`, "only the number of a record"},
		{`"route":"lines"`, `"route":"layouts"`, "reserved API route layouts"},
	} {
		if _, e := bk.Open(bk.Options{Dir: house(c[0], c[1]), File: filepath.Join(t.TempDir(), "state.json")}); e == nil || !strings.Contains(e.Error(), c[2]) {
			t.Fatalf("%s: %v", c[1], e)
		}
	}
}
