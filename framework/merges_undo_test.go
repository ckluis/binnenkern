package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

var mergedLists = []string{"customers", "persons", "orders", "bills", "receipts", "receipt_lines", "tours", "messages", "follows"}

// everything is what the application holds, without the versions.
func (a *suite) everything() map[string][]map[string]any {
	a.t.Helper()
	out := map[string][]map[string]any{}
	for _, route := range mergedLists {
		rows := a.list(route)
		for _, x := range rows {
			for k := range x {
				if strings.HasSuffix(k, "_version") || route == "follows" && k != "flw_usr_fk" && k != "flw_about" {
					delete(x, k)
				}
			}
		}
		if route == "follows" {
			slices.SortFunc(rows, func(x, y map[string]any) int { return strings.Compare(fmt.Sprint(x), fmt.Sprint(y)) })
		}
		out[route] = rows
	}
	return out
}
func (a *suite) differs(was map[string][]map[string]any) string {
	a.t.Helper()
	now := a.everything()
	for _, route := range mergedLists {
		if x, y := fmt.Sprint(was[route]), fmt.Sprint(now[route]); x != y {
			return fmt.Sprintf("%s\nwas %s\nnow %s", route, x, y)
		}
	}
	return ""
}
func (a *suite) join(route string, keep, other int, more string, status int) string {
	a.t.Helper()
	prefix := map[string]string{"customers": "cus", "persons": "per"}[route]
	return a.do("POST", "/api/merges/"+route, fmt.Sprintf(`{"keep":%d,"other":%d,"keep_version":%v,"other_version":%v%s}`, keep, other, a.one(fmt.Sprintf("%s/%d", route, keep))[prefix+"_version"], a.one(fmt.Sprintf("%s/%d", route, other))[prefix+"_version"], more), status)
}
func (a *suite) part(route string, keep, other int, more string, status int) string {
	a.t.Helper()
	prefix := map[string]string{"customers": "cus", "persons": "per"}[route]
	return a.do("POST", "/api/merges/"+route, fmt.Sprintf(`{"undo":%d,"keep_version":%v%s}`, other, a.one(fmt.Sprintf("%s/%d", route, keep))[prefix+"_version"], more), status)
}

// A company added a link to customers to its orders, next to that of the
// application. The rules of the application still mean their own, and the link
// moves with a merge and comes back.
func TestMergeWithALinkOfTheCompany(t *testing.T) {
	dir := doubled(t, `"Merges":{`, `"OwnFields":{"Resources":["orders"],"Links":["customers"]},"Merges":{`)
	o := bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	booked := func() {
		app := map[string]any{}
		edit(t, filepath.Join(dir, "app.json"), &app, func() {
			app["Merges"].(map[string]any)["customers"].(map[string]any)["Booked"] = map[string]string{"orders": "sure"}
			app["Views"] = map[string]any{"orders": map[string]any{"sure": []any{map[string]any{"Field": "ord_name", "Op": "eq", "Values": []string{"Sure"}}}}}
		})
	}
	var a *suite
	var before *bk.Engine
	check := func(...string) {}
	if o.DatabaseURL != "" {
		booked()
		a, check = bothWays(t, o)
	} else {
		o.File = filepath.Join(t.TempDir(), "state.json")
		var e error
		if before, e = bk.Open(o); e != nil {
			t.Fatal(e)
		}
		a = &suite{t, before.Handler(), "admin"}
	}
	owes := a.one("customers/2")["cus_owes"]
	for _, label := range []string{"Introduced", "Advised"} {
		a.do("POST", "/api/own-fields", fmt.Sprintf(`{"op":"add","resource":"orders","kind":"link","label":%q,"to":"customers"}`, label), 200)
	}
	const link = "ord_cus_x_introduced_fk"
	set := func(order int, more string) {
		t.Helper()
		x := a.one(fmt.Sprintf("orders/%d", order))
		a.do("PATCH", fmt.Sprintf("/api/orders/%d", order), fmt.Sprintf(`{"ord_version":%v,%s}`, x["ord_version"], more), 200)
	}
	set(1, `"`+link+`":1`)
	set(3, `"`+link+`":2`)
	if now := a.one("customers/2")["cus_owes"]; now != owes {
		t.Errorf("what customer 2 owes went from %v to %v because of a link of the company", owes, now)
	}
	if before != nil {
		// The next version of the application looks at what is booked, and opens
		// what the one before it saved.
		before.Close()
		booked()
		a = open(t, o)
		a.token = "admin"
	}
	check("/api/orders", "/api/customers")

	was := a.everything()
	a.join("customers", 1, 2, "", 200)
	holds(t, a.one("orders/3"), map[string]any{"ord_cus_fk": 3, link: 1})
	a.part("customers", 1, 2, "", 200)
	if d := a.differs(was); d != "" {
		t.Error(d)
	}
	check("/api/orders", "/api/customers")

	// An order from after the merge keeps the two together when it is booked,
	// because nobody can tell which of them it means.
	a.join("customers", 1, 2, "", 200)
	a.do("POST", "/api/orders", `{"ord_name":"Sure","ord_cus_fk":3,"ord_amount":5,"`+link+`":1}`, 200)
	has(t, a.part("customers", 1, 2, "", 422), "was booked since the merge")
}

// Set BK_LINES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestMergeUndone(t *testing.T) {
	now := time.Now().UTC()
	o := bk.Options{Dir: doubled(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }}
	for _, x := range []string{"admin", "seller", "reader"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a, check := bothWays(t, o)
	say := func(about, text string) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/api/discussions", strings.NewReader(url.Values{"about": {about}, "text": {text}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		if a.h.ServeHTTP(w, r); w.Code >= 400 {
			t.Fatal(w.Body.String())
		}
	}
	say("customers/1", "Of one")
	say("customers/2", "Of two")
	bill := func(name string, customer, order int, amount float64) int {
		t.Helper()
		of := "null"
		if order > 0 {
			of = fmt.Sprint(order)
		}
		return a.made("bills", "bil", fmt.Sprintf(`{"bil_name":%q,"bil_cus_fk":%d,"bil_ord_fk":%s,"bil_amount":%v}`, name, customer, of, amount))
	}
	pay := func(name string, customer, status int, bills ...int) int {
		t.Helper()
		var lines []string
		for _, id := range bills {
			lines = append(lines, fmt.Sprintf(`{"rcl_bil_fk":%d,"rcl_amount":10}`, id))
		}
		body := fmt.Sprintf(`{"rcp_name":%q,"rcp_cus_fk":%d,"receipt_lines":[%s]}`, name, customer, strings.Join(lines, ","))
		if status != 200 {
			a.do("POST", "/api/receipts", body, status)
			return 0
		}
		return a.made("receipts", "rcp", body)
	}
	one, two := bill("A", 1, 1, 100), bill("B", 2, 2, 200)
	pay("Old", 2, 200, two)

	// Straight back: everything is as it was.
	was := a.everything()
	a.token = "seller"
	a.join("customers", 1, 2, `,"take":["cus_rank"]`, 200)
	a.token = "admin"
	if a.differs(was) == "" {
		t.Fatal("nothing changed")
	}
	holds(t, a.one("orders/2"), map[string]any{"ord_cus_fk": 1, "ord_rank": "B"})
	a.token = "reader"
	a.do("GET", "/api/merges/customers?undo=2", "", 403)
	a.do("GET", "/api/merges/customers?recent=1", "", 403)
	a.do("POST", "/api/merges/customers", `{"undo":2,"keep_version":1}`, 403)
	a.token = "seller"
	has(t, a.get("/api/merges/customers?recent=1"), `"id":2`, `"into":1`, `"title":"Harbour Foods Ltd"`, `"who":"Ada"`)
	has(t, a.get("/api/merges/customers?undo=2"), `"problem":""`, `"back":"A"`, `"now":"B"`, `"name":"cus_rank"`, `"since":[]`)
	a.do("POST", "/api/merges/customers", `{"undo":2,"keep_version":1}`, 409)
	a.do("POST", "/api/merges/customers", `{"undo":3,"keep_version":1}`, 404)
	has(t, a.part("customers", 1, 2, "", 200), `"keep":1`)
	a.token = "admin"
	if d := a.differs(was); d != "" {
		t.Error(d)
	}
	has(t, a.get("/customers/2"), "Came back out of CUS-1", "Merged CUS-2 into CUS-1")
	has(t, a.get("/customers/1"), "Gave back CUS-2")
	without(t, a.get("/customers/1"), "twin")
	a.do("GET", "/api/customers/2", "", 200)
	a.do("POST", "/api/merges/customers", `{"undo":2,"keep_version":1}`, 404)
	check("/api/customers/1", "/api/customers/2", "/api/orders", "/api/bills", "/api/tours", "/customers/1", "/customers/2")

	// The note about what was merged is for nobody to read.
	a.join("customers", 1, 2, `,"take":["cus_rank"]`, 200)
	without(t, a.get("/api/snapshot"), `"merge":`)

	// What came since goes where it belongs.
	theirs := bill("Of an old order", 1, 2, 50)
	ours := bill("Of our order", 1, 1, 60)
	free := bill("Of no order", 1, 0, 70)
	pay("For theirs", 1, 200, two, theirs)
	pay("For ours", 1, 200, one)
	say("customers/1", "After")
	a.do("PATCH", "/api/customers/1", fmt.Sprintf(`{"cus_version":%v,"cus_city":"Salem"}`, a.one("customers/1")["cus_version"]), 200)
	a.do("PATCH", "/api/orders/2", fmt.Sprintf(`{"ord_version":%v,"ord_amount":310}`, a.one("orders/2")["ord_version"]), 200)
	look := a.get("/api/merges/customers?undo=2")
	has(t, look, `"problem":""`, `"kept":[{"label":"city","name":"cus_city","now":"Salem"}]`,
		fmt.Sprintf(`"free":false,"goes":true,"id":%d,"key":"bills/%d"`, theirs, theirs),
		fmt.Sprintf(`"free":false,"goes":false,"id":%d,"key":"bills/%d"`, ours, ours),
		fmt.Sprintf(`"free":true,"goes":false,"id":%d,"key":"bills/%d"`, free, free))
	has(t, a.get(fmt.Sprintf("/api/merges/customers?undo=2&along=bills/%d", ours)), "stays")
	has(t, a.get("/api/merges/customers?undo=2&along=bills/99"), "what goes along has changed")
	a.part("customers", 1, 2, fmt.Sprintf(`,"along":["bills/%d"]`, free), 200)
	holds(t, a.one(fmt.Sprintf("bills/%d", theirs)), map[string]any{"bil_cus_fk": 2, "bil_rank": "B"})
	holds(t, a.one(fmt.Sprintf("bills/%d", ours)), map[string]any{"bil_cus_fk": 1, "bil_rank": "A"})
	holds(t, a.one(fmt.Sprintf("bills/%d", free)), map[string]any{"bil_cus_fk": 2, "bil_rank": "B"})
	holds(t, a.one("customers/1"), map[string]any{"cus_city": "Salem", "cus_rank": "A", "cus_site": nil, "cus_owes": 400})
	holds(t, a.one("customers/2"), map[string]any{"cus_city": "Boston", "cus_site": "harbor.example", "cus_limit": 50, "cus_owes": 310})
	for _, x := range a.list("receipt_lines") {
		if of := a.one(fmt.Sprintf("bills/%v", x["rcl_bil_fk"])); of["bil_cus_fk"] != x["rcl_cus_fk"] {
			t.Error("a payment of one customer for a bill of another", x)
		}
	}
	check("/api/customers/1", "/api/customers/2", "/api/orders", "/api/bills", "/api/receipts", "/customers/1", "/customers/2")

	// A payment for bills of both holds it up, and changing it frees it.
	a.join("customers", 1, 2, "", 200)
	both := pay("For both", 1, 200, one, two)
	has(t, a.part("customers", 1, 2, "", 422), fmt.Sprintf("RCP-%d was added since the merge and belongs to both", both))
	a.do("PATCH", fmt.Sprintf("/api/receipts/%d", both), fmt.Sprintf(`{"rcp_version":%v,"receipt_lines":[{"rcl_bil_fk":%d,"rcl_amount":10}]}`, a.one(fmt.Sprintf("receipts/%d", both))["rcp_version"], one), 200)
	a.part("customers", 1, 2, "", 200)

	// So does a new line in an older payment.
	a.join("customers", 1, 2, "", 200)
	old := a.one("receipts/1")
	lines := []string{fmt.Sprintf(`{"rcl_bil_fk":%d,"rcl_amount":10}`, two), fmt.Sprintf(`{"rcl_bil_fk":%d,"rcl_amount":5}`, one)}
	a.do("PATCH", "/api/receipts/1", fmt.Sprintf(`{"rcp_version":%v,"receipt_lines":[%s]}`, old["rcp_version"], strings.Join(lines, ",")), 200)
	has(t, a.part("customers", 1, 2, "", 422), "RCP-1 and BIL-1 were tied together", "since the merge")
	a.do("PATCH", "/api/receipts/1", fmt.Sprintf(`{"rcp_version":%v,"receipt_lines":[%s]}`, a.one("receipts/1")["rcp_version"], lines[0]), 200)
	a.part("customers", 1, 2, "", 200)

	// The last merge goes first.
	a.join("customers", 1, 2, "", 200)
	a.join("customers", 1, 5, "", 200)
	has(t, a.part("customers", 1, 2, "", 422), "CUS-5 became part of CUS-1 later")
	a.part("customers", 1, 5, "", 200)
	a.join("customers", 5, 1, "", 200)
	a.do("GET", "/api/customers/2", "", 302)
	has(t, a.part("customers", 5, 2, "", 422), "CUS-1 became part of CUS-5 later")
	a.part("customers", 5, 1, "", 200)
	a.part("customers", 1, 2, "", 200)

	// People who became one after their customers did cannot be on both sides.
	a.join("customers", 1, 2, "", 200)
	a.join("persons", 1, 2, "", 200)
	has(t, a.part("customers", 1, 2, "", 422), "PER-2 became part of PER-1 after this merge")
	a.part("persons", 1, 2, "", 200)
	holds(t, a.one("persons/2"), map[string]any{"per_name": "A. Bee", "per_email": "Ann@Harbor.example", "per_job": "Buyer"})
	holds(t, a.one("orders/2"), map[string]any{"ord_per_fk": 2})
	a.part("customers", 1, 2, "", 200)

	// Personal data that has to go takes the way back along.
	a.join("customers", 1, 2, "", 200)
	a.join("persons", 1, 2, "", 200)
	var plan map[string]any
	if e := json.Unmarshal([]byte(a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"persons","id":1}`, 200)), &plan); e != nil {
		t.Fatal(e)
	}
	a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"persons","id":1,"confirm":%q,"revision":%v}`, plan["confirmation"], plan["revision"]), 200)
	has(t, a.part("persons", 1, 2, "", 422), "too old to take back")

	// After its days it stays, and the note goes with the next merge.
	now = now.AddDate(0, 0, 91)
	has(t, a.part("customers", 1, 2, "", 422), "too old to take back")
	without(t, a.get("/api/merges/customers?recent=1"), `"id":2`)
	a.join("customers", 1, 5, "", 200)
	if o.DatabaseURL == "" {
		raw, e := os.ReadFile(stateOf(t))
		if e != nil {
			t.Fatal(e)
		}
		if n := strings.Count(string(raw), `"merge":{`); n != 1 {
			for _, x := range strings.Split(string(raw), `"merge":{`)[1:] {
				t.Error(n, "notes are kept", x[:min(700, len(x))])
			}
		}
	}
}

func stateOf(t *testing.T) string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(t.TempDir())), "*", "*", "state.json"))
	for _, x := range found {
		if strings.Contains(x, t.Name()) {
			return x
		}
	}
	t.Fatal("no state")
	return ""
}

// stateFile is where the records are, unless they are in PostgreSQL.
func stateFile(t *testing.T) string {
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" {
		return ""
	}
	return filepath.Join(t.TempDir(), "s.json")
}

// Whatever happens after a merge, taking it back leaves everything whole: what
// was of either is of it again, and no payment pays for somebody else.
func TestMergeUndoneRandom(t *testing.T) {
	rounds := 60
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" || testing.Short() {
		rounds = 1
	}
	for seed := range rounds {
		if rounds == 1 {
			seed = 23
		}
		n := rand.New(rand.NewSource(int64(seed)))
		o := bk.Options{Dir: doubled(t), File: stateFile(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != "", HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
		a := open(t, o)
		a.token = "admin"
		owner := map[string]int{}
		var bills []int
		merged := false
		where := func(c int) int {
			if merged && c == 2 {
				return 1
			}
			return c
		}
		bill := func() {
			c := 1 + n.Intn(2)
			id := a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"X","bil_cus_fk":%d,"bil_ord_fk":%d,"bil_amount":%d}`, where(c), c, 1+n.Intn(50)))
			owner[fmt.Sprint("bills/", id)] = c
			bills = append(bills, id)
		}
		pay := func(mixed bool) (int, bool) {
			first := bills[n.Intn(len(bills))]
			c, crossed := owner[fmt.Sprint("bills/", first)], false
			lines := []string{}
			for range 1 + n.Intn(3) {
				b := bills[n.Intn(len(bills))]
				if of := owner[fmt.Sprint("bills/", b)]; of != c {
					if !mixed || !merged {
						continue
					}
					crossed = true
				}
				lines = append(lines, fmt.Sprintf(`{"rcl_bil_fk":%d,"rcl_amount":1}`, b))
			}
			lines = append(lines, fmt.Sprintf(`{"rcl_bil_fk":%d,"rcl_amount":2}`, first))
			id := a.made("receipts", "rcp", fmt.Sprintf(`{"rcp_name":"P","rcp_cus_fk":%d,"receipt_lines":[%s]}`, where(c), strings.Join(lines, ",")))
			owner[fmt.Sprint("receipts/", id)] = c
			return id, crossed
		}
		for range 3 + n.Intn(5) {
			bill()
			if n.Intn(2) == 0 {
				pay(false)
			}
		}
		keep, other := 1, 2
		take := ""
		if n.Intn(2) == 0 {
			take = `,"take":["cus_rank","cus_name"]`
		}
		was := a.everything()
		a.join("customers", keep, other, take, 200)
		merged = true
		if n.Intn(3) == 0 {
			a.part("customers", keep, other, "", 200)
			if d := a.differs(was); d != "" {
				t.Fatal(seed, d)
			}
			continue
		}
		crossed := false
		for range 1 + n.Intn(8) {
			if n.Intn(2) == 0 {
				bill()
			} else if _, both := pay(n.Intn(6) == 0); both {
				crossed = true
			}
		}
		if crossed {
			has(t, a.part("customers", keep, other, "", 422), "added since the merge")
			continue
		}
		a.part("customers", keep, other, "", 200)
		for _, route := range []string{"bills", "receipts"} {
			prefix := map[string]string{"bills": "bil", "receipts": "rcp"}[route]
			for _, x := range a.list(route) {
				if c := owner[fmt.Sprint(route, "/", x[prefix+"_id"])]; x[prefix+"_cus_fk"] != float64(c) {
					t.Fatal(seed, "belongs to", c, x)
				}
			}
		}
	}
}

// C belongs to B, and B to A. B becomes part of C, which takes the parent of B.
// Taken back, C belongs to B again.
func TestMergeParentTakenOver(t *testing.T) {
	x, e := bk.Open(bk.Options{Dir: doubled(t), File: filepath.Join(t.TempDir(), "s.json"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	a := &suite{t: t, h: x.Handler(), token: "admin"}
	A := a.made("customers", "cus", `{"cus_name":"A"}`)
	B := a.made("customers", "cus", fmt.Sprintf(`{"cus_name":"B","cus_cus_parent_fk":%d}`, A))
	C := a.made("customers", "cus", fmt.Sprintf(`{"cus_name":"C","cus_cus_parent_fk":%d}`, B))
	a.join("customers", C, B, `,"take":["cus_cus_parent_fk"]`, 200)
	a.part("customers", C, B, "", 200)
	if got := a.one(fmt.Sprintf("customers/%d", C))["cus_cus_parent_fk"]; got != float64(B) {
		t.Errorf("C belongs to %v and not to B (%d)", got, B)
	}
}

// Customers and their people are merged in turn, and taken back in any order
// that the server allows. In the end everything is as it was.
func TestMergesUndoneInAnyOrder(t *testing.T) {
	rounds := 60
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" || testing.Short() {
		rounds = 1
	}
	for seed := range rounds {
		if rounds == 1 {
			seed = 23
		}
		n := rand.New(rand.NewSource(int64(seed)))
		a := open(t, bk.Options{Dir: doubled(t), File: stateFile(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != "", HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
		a.token = "admin"
		var customers, persons []int
		for i := range 3 {
			c := a.made("customers", "cus", fmt.Sprintf(`{"cus_name":"C%d"}`, i))
			customers = append(customers, c)
			for range 1 + n.Intn(3) {
				p := a.made("persons", "per", fmt.Sprintf(`{"per_name":"P","per_cus_fk":%d}`, c))
				persons = append(persons, p)
				ord := a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"O","ord_cus_fk":%d,"ord_per_fk":%d,"ord_amount":3}`, c, p))
				a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"B","bil_cus_fk":%d,"bil_ord_fk":%d,"bil_amount":3}`, c, ord))
			}
		}
		was := a.everything()
		type pair struct {
			route       string
			keep, other int
		}
		var done []pair
		join := func(route string, list *[]int) {
			at := n.Perm(len(*list))
			for _, i := range at {
				for _, k := range at {
					one, two := (*list)[i], (*list)[k]
					if i == k || route == "persons" && a.one(fmt.Sprintf("persons/%d", one))["per_cus_fk"] != a.one(fmt.Sprintf("persons/%d", two))["per_cus_fk"] {
						continue
					}
					a.join(route, one, two, "", 200)
					done = append(done, pair{route, one, two})
					*list = slices.Delete(*list, k, k+1)
					return
				}
			}
		}
		for range 2 + n.Intn(4) {
			if n.Intn(2) == 0 {
				join("customers", &customers)
			} else {
				join("persons", &persons)
			}
		}
		steps := slices.Clone(done)
		var took []pair
		for len(done) > 0 {
			moved := false
			for _, i := range n.Perm(len(done)) {
				x := done[i]
				var status int
				keep := x.keep
				// It may be part of a later one by now, and then that one goes first.
				if slices.ContainsFunc(done, func(y pair) bool { return y.route == x.route && y.other == x.keep }) {
					continue
				}
				version := a.one(fmt.Sprintf("%s/%d", x.route, keep))[x.route[:3]+"_version"]
				r := httptest.NewRequest("POST", "http://localhost/api/merges/"+x.route, strings.NewReader(fmt.Sprintf(`{"undo":%d,"keep_version":%v}`, x.other, version)))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer "+a.token)
				w := httptest.NewRecorder()
				a.h.ServeHTTP(w, r)
				if status = w.Code; status == 200 {
					took = append(took, x)
					done, moved = slices.Delete(done, i, i+1), true
					break
				}
				has(t, w.Body.String(), "Take that back first")
			}
			if !moved {
				t.Fatal(seed, "nothing can be taken back of", done, "after", steps, took)
			}
		}
		if d := a.differs(was); d != "" {
			t.Fatal(seed, steps, "taken back as", took, d)
		}
	}
}

// A customer below the one that went away became part of a third one before the
// merge was taken back. When it returns later, it is below its own parent again,
// and what it takes from a customer is what that customer has now.
func TestMergeTakenBackBelowAnother(t *testing.T) {
	a := open(t, bk.Options{Dir: doubled(t, `{"name":"per_job",`, `{"name":"per_rank","label":"Rank","type":"string","description":"A field.","derived":true,"optional":true,"follows":"per_cus_fk.cus_rank"},{"name":"per_job",`), File: stateFile(t), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), InitDatabase: os.Getenv("BK_LINES_TEST_DATABASE") != "", HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	a.token = "admin"
	third := a.made("customers", "cus", `{"cus_name":"Mill Two","cus_kind":"Works"}`)
	was := a.everything()
	a.join("customers", 1, 2, "", 200) // Customer 3 was below 2, and is below 1 now.
	holds(t, a.one("customers/3"), map[string]any{"cus_cus_parent_fk": 1})
	a.join("customers", third, 3, "", 200)
	a.part("customers", 1, 2, "", 200)
	a.part("customers", third, 3, "", 200)
	holds(t, a.one("customers/3"), map[string]any{"cus_cus_parent_fk": 2})
	if d := a.differs(was); d != "" {
		t.Error(d)
	}

	ada, bob := a.made("persons", "per", `{"per_name":"Ada","per_cus_fk":5}`), a.made("persons", "per", `{"per_name":"Bob","per_cus_fk":5}`)
	a.join("persons", ada, bob, "", 200)
	a.do("PATCH", "/api/customers/5", fmt.Sprintf(`{"cus_version":%v,"cus_rank":"C"}`, a.one("customers/5")["cus_version"]), 200)
	a.part("persons", ada, bob, "", 200)
	for _, id := range []int{ada, bob} {
		holds(t, a.one(fmt.Sprintf("persons/%d", id)), map[string]any{"per_rank": "C"})
	}

	// The page sends a form. What somebody picked there counts as well.
	form := func(pairs ...string) string {
		t.Helper()
		in := url.Values{}
		for i := 0; i < len(pairs); i += 2 {
			in.Add(pairs[i], pairs[i+1])
		}
		r := httptest.NewRequest("POST", "http://localhost/api/merges/customers", strings.NewReader(in.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer admin")
		w := httptest.NewRecorder()
		if a.h.ServeHTTP(w, r); w.Code >= 400 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	version := func(id int) string { return fmt.Sprint(a.one(fmt.Sprintf("customers/%d", id))["cus_version"]) }
	form("keep", "1", "other", "2", "keep_version", version(1), "other_version", version(2), "take.cus_name", "other", "take.cus_rank", "keep")
	holds(t, a.one("customers/1"), map[string]any{"cus_name": "Harbour Foods Ltd", "cus_rank": "A"})
	free := a.made("bills", "bil", `{"bil_name":"Free","bil_cus_fk":1,"bil_amount":7}`)
	form("undo", "2", "keep_version", version(1), "along", fmt.Sprintf("bills/%d", free))
	holds(t, a.one(fmt.Sprintf("bills/%d", free)), map[string]any{"bil_cus_fk": 2})
	holds(t, a.one("customers/1"), map[string]any{"cus_name": "Harbor Foods"})

	// Who looks at two customers hears beforehand what keeps them apart.
	a.made("orders", "ord", `{"ord_name":"Big","ord_cus_fk":4,"ord_amount":700}`)
	has(t, a.get("/api/merges/customers?keep=1&other=4"), `"problem":"Harbor Foods: More is open than that."`)
	has(t, a.join("customers", 1, 4, "", 422), "More is open than that.")
}
