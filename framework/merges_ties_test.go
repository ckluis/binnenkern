package binnenkern_test

import (
	"fmt"
	"math/rand"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func mergeable(t *testing.T, dir string) (*suite, func()) {
	t.Helper()
	o := bk.Options{Dir: dir, HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	if at := os.Getenv("BK_LINES_TEST_DATABASE"); at != "" {
		o.DatabaseURL = at
		first := o
		first.InitDatabase = true
		x, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	} else {
		o.File = filepath.Join(t.TempDir(), "s.json")
	}
	x, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	a := &suite{t: t, h: x.Handler(), token: "admin"}
	t.Cleanup(func() { x.Close() })
	return a, func() {
		t.Helper()
		x.Close()
		if x, e = bk.Open(o); e != nil {
			t.Fatal(e)
		}
		a.h = x.Handler()
	}
}
func (a *suite) tries(method, path, body string) (int, string) {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+a.token)
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}
func (a *suite) undo(route string, keep, other int) (int, string) {
	return a.tries("POST", "/api/merges/"+route, fmt.Sprintf(`{"undo":%d,"keep_version":%v}`, other, a.one(fmt.Sprintf("%s/%d", route, keep))[route[:3]+"_version"]))
}

// An existing line of an old payment of 2 is pointed at a bill of 1 after the
// merge. The line keeps its number.
func TestMergeOldLineTied(t *testing.T) {
	a, _ := mergeable(t, doubled(t))
	one := a.made("bills", "bil", `{"bil_name":"A","bil_cus_fk":1,"bil_ord_fk":1,"bil_amount":100}`)
	two := a.made("bills", "bil", `{"bil_name":"B","bil_cus_fk":2,"bil_ord_fk":2,"bil_amount":100}`)
	p := a.made("receipts", "rcp", fmt.Sprintf(`{"rcp_name":"P","rcp_cus_fk":2,"receipt_lines":[{"rcl_bil_fk":%d,"rcl_amount":10}]}`, two))
	line := a.one(fmt.Sprintf("receipts/%d", p))["receipt_lines"].([]any)[0].(map[string]any)["rcl_id"]
	a.join("customers", 1, 2, "", 200)
	a.do("PATCH", fmt.Sprintf("/api/receipts/%d", p), fmt.Sprintf(`{"rcp_version":%v,"receipt_lines":[{"rcl_id":%v,"rcl_bil_fk":%d,"rcl_amount":10}]}`, a.one(fmt.Sprintf("receipts/%d", p))["rcp_version"], line, one), 200)
	if code, body := a.undo("customers", 1, 2); code != 422 || !strings.Contains(body, "since the merge") {
		t.Error(code, body)
	}
}

// A bill of one names a bill of the other from long before the merge. Somebody
// corrects its name afterwards, which ties nothing.
func TestMergeOldLinkEdited(t *testing.T) {
	for _, c := range [][2]int{{1, 2}, {2, 1}} {
		t.Run(fmt.Sprint("of customer ", c[0]), func(t *testing.T) {
			a, _ := mergeable(t, doubled(t, `"name":"Doubled"`, fmt.Sprintf(`"name":"Doubled%d"`, c[0]), `{"name":"bil_amount"`, `{"name":"bil_bil_before_fk","label":"before","type":"integer","description":"A field.","optional":true},{"name":"bil_amount"`))
			one := a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"A","bil_cus_fk":%d,"bil_amount":100}`, c[1]))
			two := a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"B","bil_cus_fk":%d,"bil_bil_before_fk":%d,"bil_amount":100}`, c[0], one))
			a.join("customers", 1, 2, "", 200)
			a.do("PATCH", fmt.Sprintf("/api/bills/%d", two), fmt.Sprintf(`{"bil_version":%v,"bil_name":"Better"}`, a.one(fmt.Sprintf("bills/%d", two))["bil_version"]), 200)
			if code, body := a.undo("customers", 1, 2); code != 200 {
				t.Error("refused for a link from before the merge: ", code, body)
			}
		})
	}
}

// The one that stayed took over the first person of the other. That person then
// became one with a colleague.
func TestMergeGivenPersonMerged(t *testing.T) {
	a, _ := mergeable(t, doubled(t, `{"name":"cus_rank"`, `{"name":"cus_per_first_fk","label":"first","type":"integer","description":"A field.","optional":true},{"name":"cus_rank"`))
	A := a.made("customers", "cus", `{"cus_name":"Alpha"}`)
	B := a.made("customers", "cus", `{"cus_name":"Beta"}`)
	p := a.made("persons", "per", fmt.Sprintf(`{"per_name":"P","per_cus_fk":%d}`, B))
	q := a.made("persons", "per", fmt.Sprintf(`{"per_name":"Q","per_cus_fk":%d}`, B))
	a.do("PATCH", fmt.Sprintf("/api/customers/%d", B), fmt.Sprintf(`{"cus_version":1,"cus_per_first_fk":%d}`, q), 200)
	a.join("customers", A, B, "", 200)
	a.join("persons", p, q, "", 200)
	if code, body := a.undo("customers", A, B); code != 200 {
		t.Fatal(code, body)
	}
	if x := a.one(fmt.Sprintf("customers/%d", A)); x["cus_per_first_fk"] != nil {
		t.Errorf("A keeps person %v of B as its first person", x["cus_per_first_fk"])
	}
}

// Merged, undone, merged the other way around and undone again, with an old
// record edited in between each time.
func TestMergeAgainAndAround(t *testing.T) {
	a, again := mergeable(t, doubled(t))
	was := a.everything()
	edit := func() {
		for _, id := range []int{1, 2} {
			x := a.one(fmt.Sprintf("orders/%d", id))
			a.do("PATCH", fmt.Sprintf("/api/orders/%d", id), fmt.Sprintf(`{"ord_version":%v,"ord_name":%q}`, x["ord_version"], x["ord_name"].(string)+"x"), 200)
			x = a.one(fmt.Sprintf("orders/%d", id))
			a.do("PATCH", fmt.Sprintf("/api/orders/%d", id), fmt.Sprintf(`{"ord_version":%v,"ord_name":%q}`, x["ord_version"], strings.TrimSuffix(x["ord_name"].(string), "x")), 200)
		}
	}
	for i := range 6 {
		keep, other := 1+i%2, 2-i%2
		a.join("customers", keep, other, "", 200)
		edit()
		if i%3 == 0 {
			again()
		}
		if code, body := a.undo("customers", keep, other); code != 200 {
			t.Fatal(i, body)
		}
		edit()
		if d := a.differs(was); d != "" {
			t.Fatal(i, d)
		}
	}
}

// Work between merges and undos, with restarts. Whatever is
// allowed, each old record returns to whom it was of.
func TestMergeRandom(t *testing.T) {
	rounds := 50
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" {
		rounds = 1
	}
	for seed := range rounds {
		n := rand.New(rand.NewSource(int64(seed)))
		a, again := mergeable(t, doubled(t))
		type rec struct {
			route string
			id    int
		}
		truth := map[rec]int{} // the first customer it is of
		now := map[int]int{}   // where each customer is
		gone := map[int]int{}  // where each person went
		var log []string
		var customers []int
		for i := range 3 {
			c := a.made("customers", "cus", fmt.Sprintf(`{"cus_name":"C%d"}`, i))
			customers, now[c] = append(customers, c), c
		}
		live := func(route string) (out []int) {
			for x := range truth {
				if x.route == route {
					out = append(out, x.id)
				}
			}
			for i := range out {
				for k := i; k > 0 && out[k] < out[k-1]; k-- {
					out[k], out[k-1] = out[k-1], out[k]
				}
			}
			return
		}
		person := func(c int) {
			id := a.made("persons", "per", fmt.Sprintf(`{"per_name":"P","per_cus_fk":%d}`, now[c]))
			truth[rec{"persons", id}] = c
			log = append(log, fmt.Sprintf("person %d of %d", id, c))
		}
		order := func(c int) {
			var mine []int
			for _, p := range live("persons") {
				if truth[rec{"persons", p}] == c && gone[p] == 0 {
					mine = append(mine, p)
				}
			}
			if len(mine) == 0 {
				return
			}
			p := mine[n.Intn(len(mine))]
			id := a.made("orders", "ord", fmt.Sprintf(`{"ord_name":"O","ord_cus_fk":%d,"ord_per_fk":%d,"ord_amount":3}`, now[c], p))
			truth[rec{"orders", id}] = c
			log = append(log, fmt.Sprintf("order %d of %d person %d", id, c, p))
			b := a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"B","bil_cus_fk":%d,"bil_ord_fk":%d,"bil_amount":3}`, now[c], id))
			truth[rec{"bills", b}] = c
		}
		for _, c := range customers {
			for range 1 + n.Intn(3) {
				person(c)
			}
			for range n.Intn(3) {
				order(c)
			}
		}
		type pair struct {
			route       string
			keep, other int
		}
		var done []pair
		undo := func(x pair) (int, string) {
			code, body := a.undo(x.route, x.keep, x.other)
			log = append(log, fmt.Sprint("undo ", x, " ", code, " ", body[:min(len(body), 160)]))
			if code == 200 {
				if x.route == "customers" {
					// Everybody who was in it goes back with it.
					now[x.other] = x.other
					for c := range now {
						for _, y := range done {
							if y.route == "customers" && y != x && y.other == c && y.keep == x.other {
								now[c] = x.other
							}
						}
					}
				} else {
					delete(gone, x.other)
				}
			}
			return code, body
		}
		drop := func(i int) { done = append(append([]pair{}, done[:i]...), done[i+1:]...) }
		free := func(x pair) bool {
			for _, y := range done {
				if y.route == x.route && y.other == x.keep {
					return false
				}
			}
			return true
		}
		for range 14 {
			switch n.Intn(8) {
			case 0, 1:
				one, two := customers[n.Intn(3)], customers[n.Intn(3)]
				if one == two || now[one] != one || now[two] != two {
					continue
				}
				a.join("customers", one, two, "", 200)
				log = append(log, fmt.Sprint("join customers ", one, two))
				for c, at := range now {
					if at == two {
						now[c] = one
					}
				}
				done = append(done, pair{"customers", one, two})
			case 2, 3:
				list := live("persons")
				one, two := list[n.Intn(len(list))], list[n.Intn(len(list))]
				if one == two || gone[one] != 0 || gone[two] != 0 || truth[rec{"persons", one}] != truth[rec{"persons", two}] {
					continue
				}
				a.join("persons", one, two, "", 200)
				log = append(log, fmt.Sprint("join persons ", one, two))
				gone[two] = one
				done = append(done, pair{"persons", one, two})
			case 4, 5:
				order(customers[n.Intn(3)])
			case 6:
				if n.Intn(2) == 0 {
					again()
					log = append(log, "restart")
				}
			case 7:
				if len(done) > 0 {
					i := n.Intn(len(done))
					if free(done[i]) {
						if code, _ := undo(done[i]); code == 200 {
							drop(i)
						}
					}
				}
			}
		}
		for len(done) > 0 {
			moved, last := false, ""
			for i := len(done) - 1; i >= 0; i-- {
				if !free(done[i]) {
					continue
				}
				code, body := undo(done[i])
				if last = body; code == 200 {
					drop(i)
					moved = true
					break
				}
			}
			if !moved {
				t.Errorf("seed %d: nothing can be taken back: %s\n%s", seed, last, strings.Join(log, "\n"))
				break
			}
		}
		if len(done) == 0 {
			for x, c := range truth {
				row := a.one(fmt.Sprintf("%s/%d", x.route, x.id))
				if got := row[x.route[:3]+"_cus_fk"]; got != float64(c) {
					t.Errorf("seed %d: %v is of %v, wanted %d\n%s", seed, x, got, c, strings.Join(log, "\n"))
					break
				}
			}
		}
		if t.Failed() {
			return
		}
	}
}

// Two people became one after their customers did, and then the personal data
// of one was removed. The message does not send anybody to a way that is closed.
func TestMergeErasedPersonHolds(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprint("same customer ", same), func(t *testing.T) {
			a, _ := mergeable(t, doubled(t, `"name":"Doubled"`, fmt.Sprintf(`"name":"Doubled%t"`, same)))
			p := 1
			if same {
				p = a.made("persons", "per", `{"per_name":"P","per_cus_fk":2}`)
			}
			a.join("customers", 1, 2, "", 200)
			a.join("persons", p, 2, "", 200)
			out := a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"persons","id":%d}`, p), 200)
			var c, r string
			if i := strings.Index(out, `"confirmation":"`); i >= 0 {
				c = strings.SplitN(out[i+16:], `"`, 2)[0]
			}
			if i := strings.Index(out, `"revision":`); i >= 0 {
				r = strings.FieldsFunc(out[i+11:], func(x rune) bool { return x == ',' || x == '}' })[0]
			}
			a.do("POST", "/api/privacy/cleanup", fmt.Sprintf(`{"operation":"pseudonymize","resource":"persons","id":%d,"confirm":%q,"revision":%s}`, p, c, r), 200)
			if code, out := a.undo("customers", 1, 2); same != (code == 200) || !same && !strings.Contains(out, "can no longer be taken back") {
				t.Error(code, out)
			}
		})
	}
}

// An action that is held back by something that is not there is refused at the start.
func TestActionHeldBackByNothing(t *testing.T) {
	for _, c := range [][2]string{
		{`"Without":{"bills":"nothing"}`, "a view that is not there"},
		{`"Without":{"nothing":"x"}`, "a list that is not there"},
		{`"Without":{"persons":"x"},"Of":"ord_nothing_fk"`, "a link that is not there"},
	} {
		t.Run(c[1], func(t *testing.T) {
			dir := doubled(t, `"Policies":{"seller"`, `"Actions":{"rename":{"Resource":"orders","Label":"Rename","Description":"Another name.","Set":{"ord_name":"N"},`+c[0]+`}},"Policies":{"seller"`)
			x, e := bk.Open(bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
			if e != nil {
				has(t, e.Error(), "action rename")
				return
			}
			x.Close()
			t.Error("the server starts with " + c[0])
		})
	}
}
