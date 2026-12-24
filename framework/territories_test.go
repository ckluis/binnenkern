package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Customers find their area by rules that leave out what does not matter.
func placed(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name[4:], kind, more)
	}
	table := func(route, name, prefix string, fields ...string) string {
		return `{"route":"` + route + `","table":"` + name + `","fields":[` + strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ",") + `]}`
	}
	optional, derived := `,"optional":true`, `,"optional":true,"derived":true`
	rule := `,"optional":true,"within":["rul_land"]`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("areas", "area_are", "are", field("are_name", "string", ""), field("are_usr_fk", "integer", optional)),
		table("rules", "rule_rul", "rul", field("rul_are_fk", "integer", ""), field("rul_position", "integer", ""), field("rul_town", "string", rule), field("rul_land", "string", optional)),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_town", "string", optional), field("cus_land", "string", optional), field("cus_usr_fk", "integer", `,"default":"$me"`),
			field("cus_are_own_fk", "integer", optional), field("cus_rul_fk", "integer", `,"infer":{"match":{"rul_town":"cus_town","rul_land":"cus_land"},"wide":["rul_town","rul_land"],"always":true,"look":true,"live":true}`+derived),
			field("cus_are_fk", "integer", `,"from":"cus_are_own_fk.are_id, cus_rul_fk.rul_are_fk"`+derived), field("cus_usr_area_fk", "integer", `,"follows":"cus_are_fk.are_usr_fk"`+derived)),
	}, ",") + "]"
	app := `{"name":"Areas","home":"/customers","IdentityResource":"users","DefaultUser":1,
	"Lines":{"rules":{"Parent":"areas","Link":"rul_are_fk","Position":"rul_position"}},
	"Views":{"customers":{"looked_after":[{"Field":"cus_usr_area_fk","Op":"present"}]}},
	"Actions":{"hand_over":{"Description":"Give the customer to whoever looks after the area.","Resource":"customers","Scope":"looked_after","Set":{"cus_usr_fk":"$cus_usr_area_fk"},"Batch":true}},
	"Policies":{}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],
	"areas":[{"id":1,"version":1,"name":"North","usr_fk":2},{"id":2,"version":1,"name":"Port"}],
	"rules":[{"id":1,"version":1,"are_fk":1,"position":1,"land":"Germany"},{"id":2,"version":1,"are_fk":2,"position":1,"town":"Hamburg","land":"Germany"}],
	"customers":[{"id":1,"version":1,"name":"One","town":"Hamburg","land":"Germany","usr_fk":1},{"id":2,"version":1,"name":"Two","town":"Kiel","land":"Germany","usr_fk":1},{"id":3,"version":1,"name":"Three","town":"Oslo","land":"Norway","usr_fk":1},{"id":4,"version":1,"name":"Four","usr_fk":1}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed, "pages/customers/index.html": `<p>All</p>`} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPlacesByRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"look":true,"live":true`, `"look":true`, "invalid inference"},
		{`cus_are_own_fk.are_id`, `cus_are_own_fk.are_version`, "invalid source"},
		{`"Op":"present"`, `"Op":"missing"`, "invalid action value"},
	} {
		if a, e := bk.Open(bk.Options{Dir: placed(t, x[0], x[1]), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
	a, check := bothWays(t, bk.Options{Dir: placed(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	version := func(id int) string {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/customers/%d", id))), &x); e != nil {
			t.Fatal(e)
		}
		return fmt.Sprint(x["cus_version"])
	}
	where := func(want string) {
		t.Helper()
		got := ""
		for id := 1; id <= 4; id++ {
			var x map[string]any
			if e := json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/customers/%d", id))), &x); e != nil {
				t.Fatal(e)
			}
			got += fmt.Sprint(x["cus_are_fk"], " ")
		}
		if got = strings.ReplaceAll(strings.TrimSpace(got), "<nil>", "-"); got != want {
			t.Errorf("areas %s, want %s", got, want)
		}
	}
	where("2 1 - -")
	has(t, a.get("/api/customers/2"), `"cus_usr_area_fk":2`)
	// A new rule takes the customers it is about, and one that goes gives them back.
	a.do("PATCH", "/api/areas/2", `{"are_version":1,"rules":[{"rul_id":2,"rul_town":"Hamburg","rul_land":"Germany"},{"rul_land":"Norway"}]}`, 200)
	where("2 1 2 -")
	a.do("PATCH", "/api/areas/2", `{"are_version":2,"rules":[{"rul_id":3,"rul_land":"Norway"}]}`, 200)
	where("1 1 2 -")
	a.do("PATCH", "/api/areas/2", `{"are_version":3,"rules":[{"rul_id":3,"rul_town":"Kiel","rul_land":null}]}`, 200)
	where("1 2 - -")
	// Nobody else can claim the same place.
	a.do("PATCH", "/api/areas/1", `{"are_version":1,"rules":[{"rul_id":1,"rul_land":"Germany"},{"rul_town":"Kiel"}]}`, 422)
	// What somebody chose goes first, until they take it back.
	a.do("PATCH", "/api/customers/1", `{"cus_version":`+version(1)+`,"cus_are_own_fk":2}`, 200)
	where("2 2 - -")
	a.do("PATCH", "/api/customers/1", `{"cus_version":`+version(1)+`,"cus_are_own_fk":null}`, 200)
	a.do("PATCH", "/api/customers/4", `{"cus_version":`+version(4)+`,"cus_town":"Kiel"}`, 200)
	where("1 2 - 2")
	a.do("POST", "/api/actions/hand_over", `{"id":1,"version":`+version(1)+`}`, 200)
	has(t, a.get("/api/customers/1"), `"cus_usr_fk":2`)
	a.do("POST", "/api/actions/hand_over", `{"id":3,"version":`+version(3)+`}`, 409)
	check("/api/customers/1", "/api/customers/4")
}

// Several records at once can choose from a view, as long as the choice is the
// same for each of them.
func TestChoicesForSeveral(t *testing.T) {
	give := `"hand_over":{`
	choose := func(choice string) string {
		return `"give":{"Description":"Put customers in an area.","Resource":"customers","Inputs":["cus_are_own_fk"],"Choices":{"cus_are_own_fk":` + choice + `},"Batch":true},` + give
	}
	views := []string{`"Views":{`, `"Views":{"areas":{"kept":[{"Field":"are_usr_fk","Op":"present"}]},`}
	dir := placed(t, append(views, give, choose(`{"Scope":"kept"}`))...)
	page := `<main id="content">{{range batches "customers"}}{{.name}}:{{range index .choices "cus_are_own_fk"}} {{.are_name}}{{end}};{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/several.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, HoldSchedules: true})
	has(t, a.get("/several"), "give: North;", "hand_over:;")
	has(t, a.do("POST", "/api/actions/give/each", `{"rows":[{"id":3,"version":1},{"id":4,"version":1}],"cus_are_own_fk":1}`, 200), `"done":[`, `"failed":[]`)
	refused := a.do("POST", "/api/actions/give/each", `{"rows":[{"id":3,"version":2}],"cus_are_own_fk":2}`, 200)
	has(t, refused, `"done":[]`)
	_, e := bk.Open(bk.Options{Dir: placed(t, append(views, give, choose(`{"Match":{"are_usr_fk":"$cus_usr_fk"}}`))...), HoldSchedules: true})
	if e == nil || !strings.Contains(e.Error(), "cannot run on several records") {
		t.Error(e)
	}
}
