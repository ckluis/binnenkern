package binnenkern_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func TestLookalikeRules(t *testing.T) {
	for _, x := range [][2]string{
		{`{"nothing":{"Alike":[["cus_name"]]}}`, "new records of nothing cannot be compared"},
		{`{"customers":{"Alike":[["cus_name"]]}}`, "new records of customers cannot be compared"},
		{`{"receipt_lines":{"Alike":[["rcl_amount"]]}}`, "new records of receipt_lines cannot be compared"},
		{`{"orders":{"Alike":[]}}`, "new records of orders cannot be compared"},
		{`{"orders":{"Alike":[[]]}}`, "it needs fields that are alike"},
		{`{"orders":{"Alike":[["ord_none"]]}}`, "it cannot compare ord_none"},
		{`{"orders":{"Alike":[["ord_name"]],"Typos":["ord_city"]}}`, "typing errors in ord_city"},
	} {
		a, e := bk.Open(bk.Options{Dir: doubled(t, `"Merges":`, `"Lookalikes":`+x[0]+`,"Merges":`), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil {
			a.Close()
			t.Error("accepted", x[0])
		} else if !strings.Contains(e.Error(), x[1]) {
			t.Error(x[0], e)
		}
	}
}

// Whoever writes down a record hears of the ones like it that they see.
func TestLookalikes(t *testing.T)           { lookalikes(t, false) }
func TestLookalikesOfLongList(t *testing.T) { lookalikes(t, true) }

func lookalikes(t *testing.T, long bool) {
	o := bk.Options{Dir: doubled(t, `"Merges":`, `"Lookalikes":{"orders":{"Alike":[["ord_name","ord_cus_fk"]]}},"Merges":`, `"reader":{`, `"blind":{"Pages":["customers"],"Shared":["customers"],"Create":["customers"],"Hidden":{"customers":["cus_site"]}},"reader":{`), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true}
	o.InitDatabase = o.DatabaseURL != ""
	if long && o.InitDatabase {
		o.KeepRows = 1
	}
	page := filepath.Join(o.Dir, "pages", "customers", "index.html")
	if e := os.WriteFile(page, []byte(`<main live>by [{{alikeBy "customers" 0}}] edit [{{alikeBy "customers" 1}}] persons [{{alikeBy "persons" 0}}] none [{{alikeBy "tours" 0}}]</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	for _, x := range []string{"admin", "seller", "blind", "reader"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a := open(t, o)
	type one struct {
		ID                              int
		Number, Title, Why, Href, Merge string
	}
	ask := func(route, body string) []one {
		t.Helper()
		var x struct{ Found []one }
		if e := json.Unmarshal([]byte(a.do("POST", "/api/alike/"+route, body, 200)), &x); e != nil {
			t.Fatal(e)
		}
		return x.Found
	}
	a.token = "admin"
	has(t, a.get("/customers"), "by [cus_name cus_site]", "persons [per_email per_name per_cus_fk]", "none []")
	// The one with the same name goes before the one with a typing error. Case,
	// points and the legal form say nothing.
	if x := ask("customers", `{"values":{"cus_name":"HARBOR foods inc."}}`); len(x) == 0 || x[0].ID != 1 || x[0].Number != "CUS-1" || x[0].Why != "name" || x[0].Href != "/customers/1" || x[0].Merge != "" {
		t.Fatalf("a name: %+v", x)
	} else if !long && (len(x) != 2 || x[1].ID != 2) {
		t.Fatalf("a typing error: %+v", x)
	}
	if x := ask("customers", `{"values":{"cus_name":"Something else","cus_site":"Harbor.example"}}`); !long && (len(x) != 1 || x[0].ID != 2 || x[0].Why != "site") {
		t.Fatalf("an address: %+v", x)
	}
	for _, body := range []string{`{"values":{"cus_name":"Ha"}}`, `{"values":{"cus_city":"Boston"}}`, `{"values":{}}`, `{}`, `{"values":{"cus_name":["Mill"]}}`, `{"values":{"cus_name":"Quite new"}}`} {
		if x := ask("customers", body); len(x) != 0 {
			t.Errorf("%s: %+v", body, x)
		}
	}
	// Somebody who changes a record can go on to make one of the two, unless
	// somebody said that they are different.
	if x := ask("customers", `{"id":4,"values":{"cus_name":"Mill"}}`); len(x) != 1 || x[0].ID != 3 || x[0].Merge != "/merge?resource=customers&keep=3&other=4" {
		t.Fatalf("a change: %+v", x)
	}
	a.do("POST", "/api/merges/customers", `{"keep":3,"other":4,"apart":true}`, 200)
	if x := ask("customers", `{"id":4,"values":{"cus_name":"Mill"}}`); len(x) != 0 {
		t.Fatalf("two that are different: %+v", x)
	}
	// Both fields of a set count, and a list without merging warns as well.
	if x := ask("orders", `{"values":{"ord_name":"one","ord_cus_fk":"1"}}`); len(x) != 1 || x[0].Merge != "" {
		t.Fatalf("an order: %+v", x)
	}
	if x := ask("orders", `{"values":{"ord_name":"one","ord_cus_fk":"2"}}`); len(x) != 0 {
		t.Fatalf("an order of somebody else: %+v", x)
	}
	if x := ask("persons", `{"values":{"per_email":"ann@harbor.example"}}`); len(x) != 2 {
		t.Fatalf("a person: %+v", x)
	}

	// A role hears of what it sees and may write, and never by a field that is
	// closed to it.
	a.token = "seller"
	has(t, a.get("/customers"), "by [cus_name cus_site]", "persons []")
	if x := ask("customers", `{"values":{"cus_name":"Harbor Foods"}}`); len(x) == 0 {
		t.Fatal("the seller hears nothing")
	}
	for path, want := range map[string]int{"/api/alike/persons": 404, "/api/alike/orders": 404, "/api/alike/nothing": 404} {
		if got := a.status("POST", path, `{"values":{"per_email":"ann@harbor.example","ord_name":"one"}}`); got != want {
			t.Errorf("%s: %d", path, got)
		}
	}
	a.token = "blind"
	has(t, a.get("/customers"), "by [cus_name]")
	if x := ask("customers", `{"values":{"cus_name":"Harbor Foods","cus_site":"Harbor.example"}}`); len(x) == 0 || x[0].Why != "name" {
		t.Fatalf("with a hidden field: %+v", x)
	}
	if x := ask("customers", `{"values":{"cus_site":"Harbor.example"}}`); len(x) != 0 {
		t.Fatalf("by a hidden field: %+v", x)
	}
	a.token = "reader"
	has(t, a.get("/customers"), "by []", "edit [cus_name cus_site]")
	if got := a.status("POST", "/api/alike/customers", `{"values":{"cus_name":"Harbor Foods"}}`); got != 404 {
		t.Errorf("a role that adds nothing: %d", got)
	}
}
