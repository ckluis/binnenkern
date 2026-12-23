package binnenkern

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// An administrator decides which companies somebody opens, and one sign-in is
// good for all of them.
func TestAccountCompanies(t *testing.T) {
	p := newPorch(t, func(o *Options) {
		o.Dir = withAccounts(t, func(app map[string]any) {
			app["Singles"] = []string{"firm"}
			app["Companies"] = map[string]any{"Resource": "firm", "Name": "frm_name", "Shared": []string{"users"}}
		})
		for name, more := range map[string]string{
			"registry.json": `{"route":"firm","table":"firm_frm","fields":[{"name":"frm_id","label":"id","type":"integer","description":"A field."},{"name":"frm_version","label":"version","type":"integer","description":"A field."},{"name":"frm_name","label":"name","type":"string","description":"A field."}]}`,
			"seed.json":     `[{"id":1,"version":1,"name":"Fieldwork Inc"}]`,
		} {
			path := filepath.Join(o.Dir, name)
			b, _ := os.ReadFile(path)
			if name == "seed.json" {
				var x map[string]json.RawMessage
				json.Unmarshal(b, &x)
				x["firm"] = json.RawMessage(more)
				b, _ = json.Marshal(x)
			} else {
				var x []json.RawMessage
				json.Unmarshal(b, &x)
				b, _ = json.Marshal(append(x, json.RawMessage(more)))
			}
			if e := os.WriteFile(path, b, 0600); e != nil {
				t.Fatal(e)
			}
		}
	})
	boss := p.boss()
	if strings.Contains(boss.get("/app/access", 200).body, "Works in") {
		t.Fatal("one company alone asks where somebody works")
	}
	p.person(boss, "maya@example.com", "2", "rep")
	boss.post("/api/companies", 303, "name", "North & Sons")
	page := boss.get("/app/access", 200).body
	holds(t, page, "Works in", "North &amp; Sons", `value="first" checked`)

	// Whoever was there before works in the first company.
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	maya.get("/app/opportunities", 200)
	maya.get("/north-sons/accounts", 403)
	if x := maya.get("/north-sons/", 303); x.to != "/app/" {
		t.Fatal(x.to)
	}
	maya.post("/north-sons/access", 403, "do", "role", "person", p.id("maya@example.com"), "role", "admin")

	works := func(login string, want ...string) {
		t.Helper()
		if got := p.account(login).Companies; !slices.Equal(got, want) {
			t.Fatal(login, got)
		}
	}
	id := p.id("maya@example.com")
	if len(p.sessionsOf("maya@example.com")) == 0 {
		t.Fatal("not signed in")
	}
	boss.says(boss.post("/app/access", 200, "do", "role", "person", id, "role", "rep", "chooses", "yes"), "at least one company")
	boss.says(boss.post("/app/access", 200, "do", "role", "person", id, "role", "rep", "chooses", "yes", "company", "nowhere"), "at least one company")
	x := boss.post("/app/access", 200, "do", "role", "person", id, "role", "rep", "chooses", "yes", "company", "north-sons", "company", "nowhere")
	works("maya@example.com", "north-sons")
	if len(p.sessionsOf("maya@example.com")) != 0 {
		t.Fatal("who loses a company stays signed in")
	}
	holds(t, x.body, "works in North &amp; Sons", `value="north-sons" checked`)
	if strings.Contains(x.body, `value="first" checked`) {
		t.Fatal("the box of the first company stays ticked")
	}
	// A form without the question changes nothing about it.
	boss.post("/app/access", 200, "do", "role", "person", id, "role", "manager")
	works("maya@example.com", "north-sons")

	// Signing in leads to the company somebody works in.
	maya = p.guest("10.0.0.2")
	if x := maya.get("/north-sons/opportunities", 303); x.to != "/north-sons/login?next=%2Fnorth-sons%2Fopportunities" {
		t.Fatal(x.to)
	}
	if x := maya.post("/north-sons/login", 303, "login", "maya@example.com", "password", testWords, "next", "/north-sons/opportunities"); x.to != "/north-sons/opportunities" {
		t.Fatal(x.to)
	}
	maya.get("/north-sons/opportunities", 200)
	maya.get("/app/accounts", 403)
	if x := maya.get("/app/", 303); x.to != "/north-sons/" {
		t.Fatal(x.to)
	}
	holds(t, maya.get("/north-sons/my_access", 200).body, `action="/north-sons/my_access"`)

	// Both, a new person and a key, also from the page of the other company.
	boss.post("/north-sons/access", 200, "do", "invite", "name", "Rosa Lind", "login", "rosa", "role", "rep", "chooses", "yes", "company", "first", "company", "north-sons")
	works("rosa", "first", "north-sons")
	boss.post("/app/access", 200, "do", "key", "login", "scanner", "role", "rep", "user", "2", "days", "30", "chooses", "yes", "company", "first")
	works("scanner")
	boss.post("/app/access", 200, "do", "invite", "user", "3", "login", "jo", "role", "admin", "chooses", "yes")
	works("jo")
	boss.get("/north-sons/access", 200)
}

// The amounts of several companies add up to the cent.
func TestCompaniesNets(t *testing.T) {
	report := func(net ...string) reportOf {
		var c collectionResult
		for i, n := range net {
			c.Balances = append(c.Balances, Balance{Value: []string{"1000", "4000", "5000"}[i], Net: json.Number(n)})
		}
		return reportOf{Report: Row{"collections": map[string]*collectionResult{"now": &c}}}
	}
	all := reportsOf{report("0.10", "-7", "0"), report("0.20"), report()}
	list := []Row{{"lac_id": 1000, "lac_name": "4000", "lac_txc_fk": 4000}, {"lac_id": 5000}}
	for _, x := range []struct {
		groups []any
		each   []float64
		sum    float64
		any    bool
	}{
		{[]any{list}, []float64{.1, .2, 0}, .3, true},
		{[]any{4000}, []float64{-7, 0, 0}, -7, true},
		{[]any{list, 4000}, []float64{-6.9, .2, 0}, -6.7, true},
		{[]any{5000}, []float64{0, 0, 0}, 0, false},
		{nil, []float64{0, 0, 0}, 0, false},
	} {
		n, e := all.Nets("now", x.groups...)
		if e != nil || !slices.Equal(n.Each, x.each) || n.Sum != x.sum || n.Any != x.any {
			t.Error(x.groups, n, e)
		}
	}
	if _, e := all.Nets("before", 1000); e == nil {
		t.Error("a collection that is not there has amounts")
	}
}
