package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// The activity of a record says who changed what, from which value to which. A
// role reads it with the fields and the links it sees.
func TestActivity(t *testing.T) {
	dir := roleApp(t, map[string]any{"Pages": []string{"orders", "desk"}, "Edit": []string{"orders"}, "Hidden": map[string]any{"order_lines": []string{"sol_discount"}}})
	page := filepath.Join(dir, "pages", "orders", "[id].html")
	if e := os.WriteFile(page, []byte(`<main source="orders" record=":id" live>{{range activity "orders" .id}}<p>{{.who}}|{{.type}}|{{.text}}|{{.number}}{{range .changes}};{{if .added}}+{{.line}} {{.about}}{{else if .removed}}-{{.line}} {{.about}}{{else}}{{with .line}}{{.}} {{end}}{{.label}} {{if .private}}private{{else}}{{.from}}>{{.to}}{{end}}{{end}}{{end}}</p>{{end}}</main>`), 0600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != "", Identities: team})
	version := func() string {
		var x map[string]any
		json.Unmarshal([]byte(a.get("/api/orders/1")), &x)
		return fmt.Sprint(x["sor_version"])
	}
	a.token = "ada"
	a.do("PATCH", "/api/orders/1", `{"sor_version":`+version()+`,"sor_name":"Second name","sor_date":"2026-02-03"}`, 200)
	var order struct {
		Lines []map[string]any `json:"order_lines"`
	}
	json.Unmarshal([]byte(a.get("/api/orders/1")), &order)
	first := order.Lines[0]
	line := fmt.Sprintf(`{"sol_id":%v,"sol_prd_fk":%v,"sol_quantity":7,"sol_discount":5}`, first["sol_id"], first["sol_prd_fk"])
	a.do("PATCH", "/api/orders/1", `{"sor_version":`+version()+`,"order_lines":[`+line+`,{"sol_prd_fk":1,"sol_quantity":3}]}`, 200)

	mine := a.get("/orders/1")
	has(t, mine, "Name Opening order>Second name", "Quantity ", ">7", "Discount", "+", "3")
	// Nobody reads the value of a private field here, not even an administrator.
	has(t, mine, " private")
	without(t, mine, "2026-02-03")
	// Amounts that follow from others are not changes.
	without(t, mine, "Net ", "Total ")

	a.token = "ben"
	theirs := a.get("/orders/1")
	has(t, theirs, "Name Opening order>Second name", ">7")
	without(t, theirs, "Discount", "2026-02-03", "Updated Name", "Date")
	a.do("GET", "/activity?resource=orders&id=1", "", 404)

	// Somebody else's order has no activity for ben, also when a page asks.
	a.token = "ada"
	a.do("POST", "/api/orders", `{"sor_name":"Private deal","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	if e := os.WriteFile(filepath.Join(dir, "pages", "desk.html"), []byte(`<main live>{{len (activity "orders" 2)}} entries {{len (activity "entries" 1)}} {{len (activity "nothing" 1)}}</main>`), 0600); e != nil {
		t.Fatal(e)
	}
	b := open(t, bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), Identities: team})
	b.token = "ben"
	has(t, b.get("/desk"), "0 entries 0 0")
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" {
		b.token = "ada"
		has(t, b.get("/desk"), "1 entries")
	}

	// A line that goes is told with what it was.
	a.token = "ada"
	a.do("PATCH", "/api/orders/1", `{"sor_version":`+version()+`,"order_lines":[`+line+`]}`, 200)
	has(t, a.get("/orders/1"), ";-")
	if entries := strings.Count(a.get("/orders/1"), "|SOR-1"); entries < 3 {
		t.Fatalf("%d entries", entries)
	}
	// Running an action is one entry, with what it changed.
	a.do("POST", "/api/actions/confirm_order", `{"id":1,"version":`+version()+`}`, 200)
	has(t, a.get("/orders/1"), "|action|confirm_order|SOR-1;Status Draft>Confirmed")
}

// Values in an entry go when a person is erased, and a name that turns private
// later is taken out of the entries that have it.
func TestActivityForgets(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != ""})
	log := func(route string, id int) string {
		return a.get(fmt.Sprintf("/activity?resource=%s&id=%d", route, id))
	}
	a.do("PATCH", "/api/accounts/2", `{"acc_version":1,"acc_name":"Zelda Quist Foods"}`, 200)
	has(t, log("accounts", 2), "Harbor Foods", "Zelda Quist Foods")
	a.do("PATCH", "/api/contacts/201", `{"con_version":1,"con_name":"Zelda Quist"}`, 200)
	without(t, log("accounts", 2), "Zelda Quist")
	has(t, log("accounts", 2), "Harbor Foods")
	entry := log("contacts", 201)
	has(t, entry, `"private":true`)
	without(t, entry, "Zelda Quist", `"from":"Elena`)
	var p map[string]any
	json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"contacts","id":201}`, 200)), &p)
	a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"contacts","id":201,"revision":%v,"confirm":%q}`, p["revision"], p["confirmation"]), 200)
	entry = log("contacts", 201)
	has(t, entry, "[removed]")
	without(t, entry, `"field"`)
}

// A role that writes notes on some records reads the ones of others there, and
// nowhere else.
func TestRoleNotes(t *testing.T) {
	dir := roleApp(t, map[string]any{"Pages": []string{"orders"}, "Notes": []string{"orders"}})
	page := filepath.Join(dir, "pages", "orders", "[id].html")
	if e := os.WriteFile(page, []byte(`<main source="orders" record=":id" live>{{may "note" "orders"}} {{may "note" "persons"}}{{range activity "orders" .id}}<p>{{.who}}|{{.type}}|{{.text}}|{{.number}}</p>{{end}}</main>`), 0600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != "", Identities: team})
	send := func(who, path, text, kind string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(url.Values{"_action": {"note"}, "_text": {text}, "_type": {kind}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Authorization", "Bearer "+who)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s %s: %d %s", who, path, w.Code, w.Body)
		}
	}
	a.token = "ada"
	a.do("POST", "/api/orders", `{"sor_name":"Private deal","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	send("ben", "/actions/orders/1", " Wants it in May ", "Call", 200)
	send("ada", "/actions/orders/1", "Agreed", "Whatever", 200)
	send("ben", "/actions/orders/1", " ", "Note", 422)
	send("ben", "/actions/orders/1", strings.Repeat("x", 16001), "Note", 422)
	send("ben", "/actions/orders/2", "Not mine", "Note", 404)
	send("ben", "/actions/orders/99", "Nothing", "Note", 404)
	send("ada", "/actions/orders/99", "Nothing", "Note", 422)
	send("ben", "/actions/persons/1", "No notes here", "Note", 403)
	for _, who := range []string{"ada", "ben"} {
		a.token = who
		has(t, a.get("/orders/1"), "|Call|Wants it in May|SOR-1", "|Note|Agreed|SOR-1", "Ben|Call")
	}
	has(t, a.get("/orders/1"), "true false")
}
