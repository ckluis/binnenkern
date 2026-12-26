package binnenkern

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// What a server remembers about long lists has to stay right while another
// server saves. TestTakeOver saves on three servers in turn and compares all
// that each of them remembers with the database.
func TestTakeOver(t *testing.T) {
	address := os.Getenv("BK_LINES_TEST_DATABASE")
	if address == "" {
		t.Skip("needs PostgreSQL")
	}
	o := Options{Dir: "testdata/books", DatabaseURL: address, HoldSchedules: true, DisableObservation: true, InitDatabase: true, KeepRows: -1, Identities: []Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	first, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
	o.InitDatabase = false
	// Each round closes its servers before the next one changes what they read.
	entries := 0
	t.Run("lists in the database", func(t *testing.T) { entries = takeOver(t, o) })
	if t.Failed() {
		return
	}
	// Now the entries fit in memory and their lines do not. What the others saved
	// is also taken over in bulk, without a look at each record.
	mostFollowed = 1
	defer func() { mostFollowed = 2000 }()
	o.KeepRows = entries
	t.Run("entries in memory", func(t *testing.T) { takeOver(t, o) })
}

// takeOver saves on three servers and gives how many entries there are then.
func takeOver(t *testing.T, o Options) int {
	var servers []*Engine
	for range 3 {
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		servers = append(servers, a)
	}
	if h := servers[0].state.index.far; o.KeepRows > 0 && (h["entry_lines"] == nil || h["entries"] != nil) {
		t.Fatal("the wrong lists are in memory")
	}
	send := func(a *Engine, method, path, body string) (int, Row) {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer admin")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		var out Row
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	r := rand.New(rand.NewPCG(3, 9))
	line := func() string {
		return fmt.Sprintf(`{"sol_prd_fk":%d,"sol_quantity":%d}`, 1+r.IntN(3), 1+r.IntN(9))
	}
	saved, compared := map[string]int{}, map[string]int{}
	for step := range 240 {
		a := servers[r.IntN(len(servers))]
		// Orders of before, so that the others remember what changes.
		a.mu.RLock()
		last := a.state.last("orders")
		a.mu.RUnlock()
		id := 1 + r.IntN(max(1, last))
		_, x := send(a, "GET", fmt.Sprint("/api/orders/", id), "")
		version := num(x["sor_version"])
		kind, code := "", 0
		switch r.IntN(6) {
		case 0, 1:
			kind = "create"
			code, _ = send(a, "POST", "/api/orders", fmt.Sprintf(`{"sor_name":"Order %d","sor_usr_fk":1,"order_lines":[%s,%s]}`, step, line(), line()))
		case 2:
			// The lines it had are removed.
			kind = "change"
			code, _ = send(a, "PATCH", fmt.Sprint("/api/orders/", id), fmt.Sprintf(`{"sor_version":%d,"order_lines":[%s]}`, version, line()))
		case 3:
			kind = "confirm"
			code, _ = send(a, "POST", "/api/actions/confirm_order", fmt.Sprintf(`{"id":%d,"version":%d}`, id, version))
		case 4:
			kind = "invoice"
			code, _ = send(a, "POST", "/api/actions/invoice_order", fmt.Sprintf(`{"id":%d,"version":%d}`, id, version))
		case 5:
			kind = "entry"
			code, _ = send(a, "POST", "/api/entries", `{"jrn_name":"Fee","entry_lines":[{"jln_lac_fk":4000,"jln_debit":5},{"jln_lac_fk":1000,"jln_credit":5}]}`)
		}
		if code == 200 {
			saved[kind]++
		} else if code != 422 && code != 409 {
			t.Fatalf("step %d: %s gave %d", step, kind, code)
		}
		b := servers[r.IntN(len(servers))]
		send(b, "GET", fmt.Sprint("/api/orders/", id), "")
		// The server listens to the others as well, so this waits its turn.
		b.mu.Lock()
		e := b.syncRecords(t.Context())
		b.mu.Unlock()
		if e != nil {
			t.Fatal(e)
		}
		remembers(t, b, compared)
		if t.Failed() {
			t.Fatalf("after step %d, %s", step, kind)
		}
	}
	t.Log(saved, compared)
	for _, kind := range []string{"create", "change", "confirm", "invoice", "entry"} {
		if saved[kind] == 0 {
			t.Errorf("nothing was saved by %s", kind)
		}
	}
	for _, what := range []string{"rows", "links", "sums"} {
		if compared[what] == 0 {
			t.Errorf("no %s were compared", what)
		}
	}
	servers[0].mu.RLock()
	defer servers[0].mu.RUnlock()
	return servers[0].state.size("entries")
}

func remembers(t *testing.T, a *Engine, compared map[string]int) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	i := a.state.index
	for route, h := range i.far {
		all := map[int]Row{}
		top := 0
		for _, x := range h.read("true") {
			all[num(x["id"])] = x
			top = max(top, num(x["id"]))
		}
		for _, kept := range []map[int]Row{h.young, h.old} {
			for id, x := range kept {
				if compared["rows"]++; !reflect.DeepEqual(x, all[id]) {
					t.Errorf("%s %d is remembered as %v instead of %v", route, id, x, all[id])
				}
			}
		}
		for key, values := range h.links {
			for value, ids := range values {
				want := []int{}
				for id, x := range all {
					if x[key] == value {
						want = append(want, id)
					}
				}
				slices.Sort(want)
				if compared["links"]++; !slices.Equal(ids, want) {
					t.Errorf("%s with %s %v are remembered as %v instead of %v", route, key, value, ids, want)
				}
			}
		}
		if h.size >= 0 && h.size != len(all) {
			t.Errorf("%s has %d records instead of %d", route, h.size, len(all))
		}
		if h.top < top {
			t.Errorf("%s ends at %d instead of %d", route, h.top, top)
		}
	}
	for kind, sums := range i.sums {
		h := i.far[kind.route]
		if h == nil {
			continue
		}
		for id, v := range sums {
			kind.id = id
			compared["sums"]++
			if want := h.sum(kind, a.inView(a.resource(kind.route), kind.view)); v.Cmp(want) != 0 {
				t.Errorf("total %v is remembered as %s instead of %s", kind, v.RatString(), want.RatString())
			}
		}
	}
}
