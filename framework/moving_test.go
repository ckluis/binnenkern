package binnenkern_test

import (
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// With this a person can change to another customer and take open orders along.
var changing = []string{
	`"Merges":{`, `"Views":{"orders":{"open":[{"Field":"ord_done","Op":"eq","Values":["false"]}]}},"Moves":{"persons":{"Link":"per_cus_fk","Along":{"orders":"open"}}},"Merges":{`,
	`,"agrees":{"ord_cus_fk":"per_cus_fk"}`, ``,
	`{"name":"ord_amount"`, `{"name":"ord_done","label":"done","type":"boolean","description":"A field.","default":false},{"name":"ord_ord_after_fk","label":"after","type":"integer","description":"A field.","optional":true},{"name":"ord_amount"`,
	`"Shared":["users","customers","persons"],"Create":["customers"],"Edit":["customers","persons"]`, `"Shared":["users","customers","persons","orders"],"Create":["customers"],"Edit":["customers","persons","orders"]`,
	`"Shared":["customers"],"Edit":["customers"]`, `"Shared":["customers","persons"],"Edit":["customers","persons"]`,
}

func TestMoveRules(t *testing.T) {
	for _, x := range [][3]string{
		{`"Moves":{"persons"`, `"Moves":{"nothing":{"Link":"per_cus_fk"},"persons"`, "records of nothing cannot move"},
		{`"Link":"per_cus_fk"`, `"Link":"per_name"`, `instead of "per_name"`},
		{`"Along":{"orders":"open"}`, `"Along":{"orders":"nothing"}`, `a view of orders instead of "nothing"`},
		{`"Along":{"orders":"open"}`, `"Along":{"tours":"open"}`, "tours cannot move along with persons"},
	} {
		if a, e := bk.Open(bk.Options{Dir: doubled(t, append(append([]string{}, changing...), x[0], x[1])...), File: filepath.Join(t.TempDir(), "s.json")}); e == nil {
			a.Close()
			t.Error("accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Error(x[1], e)
		}
	}
}

// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestMoves(t *testing.T) {
	o := bk.Options{Dir: doubled(t, changing...), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true}
	for _, x := range []string{"admin", "seller", "reader"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a, check := bothWays(t, o)
	a.do("PATCH", "/api/orders/1", `{"ord_version":1,"ord_done":true}`, 200)
	a.do("POST", "/api/orders", `{"ord_name":"Four","ord_cus_fk":1,"ord_per_fk":1,"ord_amount":10}`, 200) // 4
	a.do("POST", "/api/orders", `{"ord_name":"Five","ord_cus_fk":1,"ord_per_fk":1,"ord_amount":20}`, 200) // 5

	// Nobody changes the customer by the way while something still runs.
	has(t, a.do("PATCH", "/api/persons/1", `{"per_version":1,"per_cus_fk":5}`, 422), "ORD-4 and 1 more still runs with this cus")
	a.do("PATCH", "/api/persons/1", `{"per_version":1,"per_job":"Cook","per_cus_fk":1}`, 200)

	a.token = "seller"
	see := func(q string, status int, want ...string) {
		t.Helper()
		has(t, a.do("GET", "/api/moves/persons?"+q, "", status), want...)
	}
	see("id=1", 200, `"number":"PER-1"`, `"from":1`, `"to":0`, "Four", "Five", `"free":2`, `"problem":""`)
	see("id=1&to=5", 200, `"to":5`, `"free":2`, `"hidden":0`)
	see("id=1&to=1", 200, "belongs to this cus already")
	see("id=1&to=99", 404)
	see("id=99&to=5", 404)
	if strings.Contains(a.do("GET", "/api/moves/persons?id=1&to=5", "", 200), "One") {
		t.Error("an order that is done goes along")
	}
	// Looking changes nothing.
	has(t, a.get("/api/persons/1"), `"per_cus_fk":1`, `"per_version":2`)

	// An order that may not be more than the customer can owe stays, and says why.
	a.do("PATCH", "/api/orders/5", `{"ord_version":1,"ord_amount":400}`, 200)
	see("id=1&to=2", 200, `"free":2`)
	a.do("PATCH", "/api/orders/2", `{"ord_version":1,"ord_amount":700}`, 200)
	see("id=1&to=2", 200, `"free":1`, "More is open than that.")

	move := func(body string, status int, want ...string) {
		t.Helper()
		has(t, a.do("POST", "/api/moves/persons", body, status), want...)
	}
	move(`{"id":1,"to":2,"version":2,"along":["orders/4","orders/5"]}`, 422, "More is open")
	move(`{"id":1,"to":2,"version":1,"along":[]}`, 409)
	move(`{"id":1,"to":2,"version":2,"along":["orders/1"]}`, 422, "has changed")
	move(`{"id":1,"to":2,"version":2,"along":["customers/1"]}`, 404)
	move(`{"id":1,"version":2}`, 422, "choose another cus")
	a.token = "reader"
	see("id=1&to=5", 200, `"hidden":2`, `"free":0`)
	move(`{"id":1,"to":5,"version":2,"along":["orders/4"]}`, 404)
	a.token = "seller"

	r := httptest.NewRequest("POST", "http://localhost/api/moves/persons", strings.NewReader(url.Values{"id": {"1"}, "to": {"5"}, "version": {"2"}, "along": {"orders/4"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 303 || w.Header().Get("Location") != "/app/persons/1" {
		t.Fatal(w.Code, w.Body.String())
	}
	a.token = "admin"
	has(t, a.get("/api/persons/1"), `"per_cus_fk":5`)
	has(t, a.get("/api/orders/4"), `"ord_cus_fk":5`, `"ord_per_fk":1`)
	// What stayed keeps the customer and the person, and people can work on it.
	has(t, a.get("/api/orders/5"), `"ord_cus_fk":1`, `"ord_per_fk":1`)
	has(t, a.get("/api/orders/1"), `"ord_cus_fk":1`, `"ord_per_fk":1`)
	a.do("PATCH", "/api/orders/5", `{"ord_version":2,"ord_amount":30,"ord_per_fk":1,"ord_cus_fk":1}`, 200)
	has(t, a.get("/api/customers/1"), `"cus_owes":430`)
	has(t, a.get("/api/customers/5"), `"cus_owes":10`)
	// A new order does not tie the two together, and neither does a change.
	has(t, a.do("POST", "/api/orders", `{"ord_name":"Six","ord_cus_fk":1,"ord_per_fk":1,"ord_amount":1}`, 422), "PER-1 and", "different")
	has(t, a.do("PATCH", "/api/orders/5", `{"ord_version":3,"ord_cus_fk":2}`, 422), "PER-1 and ORD-5 would belong to different")
	a.do("PATCH", "/api/orders/3", `{"ord_version":1,"ord_per_fk":1}`, 422)
	// The customer of an old order becomes part of another one.
	a.do("POST", "/api/merges/customers", fmt.Sprintf(`{"keep":4,"other":1,"keep_version":%v,"other_version":%v}`, a.one("customers/4")["cus_version"], a.one("customers/1")["cus_version"]), 200)
	has(t, a.get("/api/orders/5"), `"ord_cus_fk":4`, `"ord_per_fk":1`)
	check()
}
