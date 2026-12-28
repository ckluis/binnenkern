package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// changedBooks is a copy of the books with other settings.
func changedBooks(t *testing.T, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"app.json", "registry.json", "seed.json"} {
		b, e := os.ReadFile("testdata/books/" + name)
		if e != nil {
			t.Fatal(e)
		}
		s := string(b)
		for i := 0; name == "app.json" && i < len(change); i += 2 {
			if !strings.Contains(s, change[i]) {
				t.Fatalf("the books have no %s", change[i])
			}
			s = strings.Replace(s, change[i], change[i+1], 1)
		}
		if e = os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// A line of a document changes, comes and goes by itself, with all the rules
// of the document, and leaves the other lines to whoever works on them.
func TestLineByItself(t *testing.T) {
	dir := changedBooks(t, `"order_lines": {
      "Title": "sol_name"
    }`, `"order_lines": {
      "Title": "sol_name",
      "Inline": ["sol_quantity", "sol_price", "sol_discount"],
      "Quick": ["sol_prd_fk", "sol_quantity"]
    }`, `"Actions": [
        "confirm_order"`, `"Edit": ["orders"],
      "Actions": [
        "confirm_order"`, `"Shared": [
        "users"`, `"Shared": [
        "products",
        "users"`)
	o := bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_LINE_LIST_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{
		{Login: "ada", User: 1, Role: "admin", Secret: "ada"},
		{Login: "ben", User: 2, Role: "seller", Secret: "ben"},
		{Login: "cat", User: 1, Role: "books", Secret: "cat"},
	}
	a := open(t, o)
	a.token = "ada"
	made := a.do("POST", "/api/orders", `{"sor_name":"Racks","sor_usr_fk":2,"order_lines":[{"sol_prd_fk":1,"sol_quantity":3},{"sol_prd_fk":2},{"sol_name":"Freight","sol_price":10}]}`, 200)
	var order struct {
		ID    int              `json:"sor_id"`
		Lines []map[string]any `json:"order_lines"`
	}
	if e := json.Unmarshal([]byte(made), &order); e != nil || len(order.Lines) != 3 {
		t.Fatal(e, made)
	}
	line := func(i int) int { return int(order.Lines[i]["sol_id"].(float64)) }
	at := func(i int) string { return fmt.Sprint("/actions/order_lines/", line(i)) }
	doc := fmt.Sprint("/api/orders/", order.ID)

	for _, who := range []string{"ada", "ben"} {
		a.token = who
		has(t, a.do("POST", "/query/field", fmt.Sprintf("resource=order_lines&id=%d&field=sol_quantity", line(0)), 200),
			fmt.Sprintf(`action="%s"`, at(0)), `name="sol_version" value="1"`, `value="3"`)
		a.do("POST", "/query/field", fmt.Sprintf("resource=order_lines&id=%d&field=sol_name", line(0)), 422)
	}

	// Two people change two lines that both had open before.
	a.token = "ada"
	has(t, post(t, a, at(0), url.Values{"sol_version": {"1"}, "sol_quantity": {"5"}}, 200), `"sol_quantity":5`)
	a.token = "ben"
	has(t, post(t, a, at(2), url.Values{"sol_version": {"1"}, "sol_price": {"20"}}, 200), `"sol_price":20`, `"sol_net":20`)
	a.token = "ada"
	has(t, a.get(doc), `"sol_quantity":5`, `"sol_price":20`, `"sol_name":"Freight"`)
	// One line only takes a change from who saw what it has.
	has(t, post(t, a, at(0), url.Values{"sol_version": {"1"}, "sol_quantity": {"6"}}, 409), "revision conflict")
	// What the document refuses.
	post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_net": {"1"}}, 422)
	post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_position": {"9"}}, 422)
	post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_sor_fk": {"1"}}, 422)
	post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_quantity": {"-1"}}, 422)
	post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_quantity": {"5"}, "_then": {"confirm"}}, 422)
	has(t, a.get(doc), `"sol_quantity":5`)

	// A new line comes last and gets what its product says.
	added := post(t, a, "/actions/order_lines", url.Values{"sol_sor_fk": {fmt.Sprint(order.ID)}, "sol_prd_fk": {"1"}, "sol_quantity": {"2"}}, 200)
	has(t, added, `"sol_name":"Rack"`, `"sol_quantity":2`)
	post(t, a, "/actions/order_lines", url.Values{"sol_prd_fk": {"1"}}, 404)
	post(t, a, "/actions/order_lines", url.Values{"sol_sor_fk": {"999"}, "sol_prd_fk": {"1"}}, 404)
	post(t, a, "/actions/order_lines", url.Values{"sol_sor_fk": {fmt.Sprint(order.ID)}, "sol_prd_fk": {"1"}, "sol_net": {"1"}}, 422)
	if s := a.get(doc); strings.Index(s, "Freight") > strings.LastIndex(s, "Rack") {
		t.Fatal("the new line is not last:", s)
	}

	// Removing asks for the version as well, and leaves the least there is.
	post(t, a, at(2), url.Values{"_action": {"remove"}, "sol_version": {"1"}}, 409)
	post(t, a, at(2), url.Values{"_action": {"remove"}, "sol_version": {"2"}, "sol_price": {"1"}}, 422)
	post(t, a, at(2), url.Values{"_action": {"remove"}, "sol_version": {"2"}}, 200)
	without(t, a.get(doc), "Freight")
	post(t, a, at(2), url.Values{"_action": {"remove"}, "sol_version": {"2"}}, 404)
	a.token = "ada"
	one := a.do("POST", "/api/orders", `{"sor_name":"One","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":1}]}`, 200)
	if e := json.Unmarshal([]byte(one), &order); e != nil {
		t.Fatal(e)
	}
	has(t, post(t, a, at(0), url.Values{"_action": {"remove"}, "sol_version": {"1"}}, 422), "at least 1 line")

	// The order of somebody else, and one that is confirmed.
	a.token = "ben"
	post(t, a, at(0), url.Values{"sol_version": {"1"}, "sol_quantity": {"2"}}, 404)
	post(t, a, "/actions/order_lines", url.Values{"sol_sor_fk": {fmt.Sprint(order.ID)}, "sol_prd_fk": {"1"}}, 404)
	a.token = "cat"
	post(t, a, at(0), url.Values{"sol_version": {"1"}, "sol_quantity": {"2"}}, 403)
	a.token = "ada"
	// A change can be taken back, also after another line changed.
	way := a.do("POST", "/api/order_lines/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":1}],"values":{"sol_quantity":4}}`, line(0)), 200)
	has(t, way, `"done":[`)
	back := post(t, a, at(0), url.Values{"sol_version": {"2"}, "sol_discount": {"10"}}, 200)
	has(t, back, `"sol_discount":10`)
	a.do("POST", "/api/order_lines/each", fmt.Sprintf(`{"undo":[{"id":%d,"changes":{"sol_quantity":{"from":1,"to":4}}}]}`, line(0)), 200)
	has(t, a.get(fmt.Sprint("/api/orders/", order.ID)), `"sol_quantity":1`, `"sol_discount":10`)
	a.do("POST", "/api/actions/confirm_order", fmt.Sprintf(`{"id":%d,"version":4}`, order.ID), 200)
	a.do("POST", "/query/field", fmt.Sprintf("resource=order_lines&id=%d&field=sol_quantity", line(0)), 422)
	post(t, a, at(0), url.Values{"sol_version": {"4"}, "sol_quantity": {"2"}}, 422)
	post(t, a, at(0), url.Values{"_action": {"remove"}, "sol_version": {"4"}}, 422)
	post(t, a, "/actions/order_lines", url.Values{"sol_sor_fk": {fmt.Sprint(order.ID)}, "sol_prd_fk": {"1"}}, 422)

	// A line that names no fields stays a part of the form of its document.
	post(t, a, "/actions/invoice_lines", url.Values{"ivl_inv_fk": {"1"}, "ivl_name": {"x"}}, 422)
}
