package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

type changedEntry struct {
	ID      int              `json:"id"`
	Record  int              `json:"record"`
	Route   string           `json:"route"`
	Who     string           `json:"who"`
	Text    string           `json:"text"`
	Changes []map[string]any `json:"changes"`
}

func (a *suite) changed(t *testing.T, query string) (out struct {
	Entries []changedEntry `json:"entries"`
	Next    int            `json:"next"`
}) {
	t.Helper()
	if e := json.Unmarshal([]byte(a.get("/api/record-changes?"+query)), &out); e != nil {
		t.Fatal(e)
	}
	return out
}

// The changes of all records stand together for an administrator, and for a
// role that may look through them. A role finds only what it sees.
func TestAllChanges(t *testing.T) { allChanges(t, false) }

// The same holds for events that stay in PostgreSQL.
func TestAllChangesOfBefore(t *testing.T) { allChanges(t, true) }

func allChanges(t *testing.T, old bool) {
	db := os.Getenv("BK_LINES_TEST_DATABASE")
	old = old && db != "" // Files keep every event at hand.
	dir := roleApp(t, map[string]any{"Pages": []string{"orders", "desk"}, "Edit": []string{"orders"}, "Changes": true, "Hidden": map[string]any{"order_lines": []string{"sol_discount"}}})
	if e := os.WriteFile(filepath.Join(dir, "pages", "desk.html"), []byte(`<main live>{{if readsChanges}}{{with allChanges}}{{.wrong}}{{range .entries}}<p>{{.who}}|{{.number}}|{{.title}}{{range .changes}};{{.label}} {{.from}}>{{.to}}{{end}}</p>{{end}}{{end}}{{else}}not for you{{end}}</main>`), 0600); e != nil {
		t.Fatal(e)
	}
	o := bk.Options{Dir: dir, DatabaseURL: db, InitDatabase: db != "", Identities: team}
	if old {
		o.KeepRows = -1
	}
	a := open(t, o)
	a.token = "ada"
	version := func() string {
		var x map[string]any
		json.Unmarshal([]byte(a.get("/api/orders/1")), &x)
		return fmt.Sprint(x["sor_version"])
	}
	a.do("PATCH", "/api/orders/1", `{"sor_version":`+version()+`,"sor_name":"Second name","sor_date":"2026-02-03"}`, 200)
	var order struct {
		Lines []map[string]any `json:"order_lines"`
	}
	json.Unmarshal([]byte(a.get("/api/orders/1")), &order)
	a.do("PATCH", "/api/orders/1", fmt.Sprintf(`{"sor_version":%s,"order_lines":[{"sol_id":%v,"sol_prd_fk":%v,"sol_quantity":7,"sol_discount":5}]}`, version(), order.Lines[0]["sol_id"], order.Lines[0]["sol_prd_fk"]), 200)
	a.do("POST", "/api/orders", `{"sor_name":"Private deal","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	if old {
		// A process that starts now leaves the events in PostgreSQL.
		o.InitDatabase, o.KeepRows = false, 1
		a = open(t, o)
		a.token = "ada"
	}

	all := a.get("/api/record-changes")
	has(t, all, "Second name", "Private deal", "sol_discount", `"private":true`)
	without(t, all, "2026-02-03", `"login"`, `"save"`)
	if x := a.changed(t, "of=orders&field=sor_name").Entries; len(x) != 1 || len(x[0].Changes) != 1 || x[0].Changes[0]["to"] != "Second name" {
		t.Fatalf("changes of one field: %v", x)
	}
	if x := a.changed(t, "of=orders&id=1&field=sol_quantity").Entries; len(x) != 1 || x[0].Changes[0]["to"] != "7" {
		t.Fatalf("changes of a line: %v", x)
	}
	for query, want := range map[string]int{"words=second+NAME": 2, "words=nothing+like+this": 0, "words=2026-02-03": 0, "of=orders&by=2": 0, "until=2001-01-01": 0, "from=2001-01-01&of=orders&id=1": 2, "by=auto&of=orders": 0, "of=orders&by=1&from=2001-01-01&until=2999-01-01&id=1": 2} {
		if x := a.changed(t, query).Entries; len(x) != want {
			t.Errorf("%s: %d entries, want %d", query, len(x), want)
		}
	}
	for _, query := range []string{"of=entries&field=sor_name", "of=nothing", "field=sor_name", "id=1", "from=yesterday", "of=orders&field=sor_none", "of=orders&id=zz", "by=somebody", "before=x"} {
		if got := a.status("GET", "/api/record-changes?"+query, ""); got < 400 || got > 499 {
			t.Errorf("%s: %d", query, got)
		}
	}
	file := a.get("/api/record-changes?of=orders&format=csv")
	has(t, file, "Second name", "Kept private", "Private deal")
	without(t, file, "2026-02-03")

	// Ben sees his own orders, without the discount and without private dates.
	a.token = "ben"
	theirs := a.get("/api/record-changes")
	has(t, theirs, "Second name", "sol_quantity")
	without(t, theirs, "Private deal", "sol_discount", "sor_date", "2026-02-03", "Updated Name")
	if x := a.changed(t, "of=orders&id=3"); len(x.Entries) != 0 {
		t.Errorf("somebody else's order: %v", x)
	}
	if got := a.status("GET", "/api/record-changes?of=order_lines&field=sol_discount", ""); got != 404 {
		t.Errorf("a hidden field answers %d", got)
	}
	if got := a.status("GET", "/api/record-changes?of=orders&field=sol_discount", ""); got != 404 {
		t.Errorf("a hidden field answers %d", got)
	}
	has(t, a.get("/desk"), "Second name")
	without(t, a.get("/desk"), "Private deal", "Discount")
	without(t, a.get("/desk?words=discount"), "Opening")
	// A role that was not allowed to has nothing.
	a.token = "cat"
	if got := a.status("GET", "/api/record-changes", ""); got != 403 && got != 404 {
		t.Errorf("another role: %d", got)
	}
}

// Every entry comes once, over pages and over what PostgreSQL keeps.
func TestAllChangesPages(t *testing.T) {
	db := os.Getenv("BK_LINES_TEST_DATABASE")
	o := bk.Options{Dir: "../apps/fieldwork", DatabaseURL: db, InitDatabase: db != ""}
	a := open(t, o)
	for i := 1; i <= 120; i++ {
		a.do("PATCH", "/api/accounts/2", fmt.Sprintf(`{"acc_version":%d,"acc_name":"Name %d"}`, i, i), 200)
	}
	seen := func(a *suite) {
		t.Helper()
		want, before := 120, 0
		for page := 0; page < 9; page++ {
			query := "of=accounts&field=acc_name"
			if before > 0 {
				query += fmt.Sprint("&before=", before)
			}
			x := a.changed(t, query)
			for _, e := range x.Entries {
				if e.Changes[0]["to"] != fmt.Sprint("Name ", want) {
					t.Fatalf("page %d has %v, want Name %d", page, e.Changes[0]["to"], want)
				}
				want--
			}
			if before = x.Next; before == 0 {
				break
			}
		}
		if want != 0 {
			t.Fatalf("%d are missing", want)
		}
	}
	seen(a)
	if db != "" {
		o.InitDatabase, o.KeepRows = false, 1
		b := open(t, o)
		seen(b)
		b.do("PATCH", "/api/accounts/2", `{"acc_version":121,"acc_name":"Name 120b"}`, 200)
		if x := b.changed(t, "of=accounts&id=2&words=120b").Entries; len(x) != 50 || x[0].Changes[0]["to"] != "Name 120b" {
			t.Fatalf("the last one: %v", x)
		}
	}
}

// What was erased is not in the changes of all records either.
func TestAllChangesForget(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != ""})
	a.do("PATCH", "/api/accounts/2", `{"acc_version":1,"acc_name":"Zelda Quist Foods"}`, 200)
	a.do("PATCH", "/api/contacts/201", `{"con_version":1,"con_name":"Zelda Quist"}`, 200)
	all := a.get("/api/record-changes")
	has(t, all, "Harbor Foods", `"private":true`)
	without(t, all, "Elena")
	if x := a.changed(t, "words=elena").Entries; len(x) != 0 {
		t.Errorf("a search finds a private value: %v", x)
	}
	var p map[string]any
	json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"contacts","id":201}`, 200)), &p)
	a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"contacts","id":201,"revision":%v,"confirm":%q}`, p["revision"], p["confirmation"]), 200)
	for _, path := range []string{"/api/record-changes", "/api/record-changes?format=csv", "/api/record-changes?of=contacts&id=201"} {
		without(t, a.get(path), "Zelda Quist\"", "Elena")
	}
	r := httptest.NewRequest("POST", "http://localhost/api/record-changes", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code == http.StatusOK {
		t.Error("changes can be written")
	}
}

// A first day ends the search, also when everything before it is long.
func TestAllChangesSinceADay(t *testing.T) {
	db := os.Getenv("BK_LINES_TEST_DATABASE")
	o := bk.Options{Dir: "../apps/fieldwork", DatabaseURL: db, InitDatabase: db != ""}
	a := open(t, o)
	a.do("PATCH", "/api/accounts/2", `{"acc_version":1,"acc_name":"Name 1"}`, 200)
	if db != "" {
		o.InitDatabase, o.KeepRows = false, 1
		a = open(t, o)
	}
	if x := a.changed(t, "from=2999-01-01"); len(x.Entries) != 0 || x.Next != 0 {
		t.Errorf("a day to come: %v", x)
	}
	if x := a.changed(t, "from=2000-01-01&of=accounts&field=acc_name"); len(x.Entries) != 1 || x.Next != 0 {
		t.Errorf("since long ago: %v", x)
	}
}
