package binnenkern_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// A list in groups counts and adds up whole groups, also when a group goes on
// at another page. PostgreSQL gives the same page as the memory.
func TestGroups(t *testing.T) {
	dir := listing(t)
	page := `<main id="app" source="orders" live>{{range groups "orders" .rows .allRows}}<p>{{.field}}|{{.key}}|{{.label}}|{{.count}}|{{len .rows}}|{{plain (total .all "sor_total")}}:{{range .rows}} {{sor_id}}{{end}}</p>
{{end}}sorted{{range sorting "orders"}} {{.name}} {{.down}} {{.group}} {{.turn}} {{.without}};{{end}}
head {{with sortedBy "sor_name"}}{{.at}} {{.down}} {{.many}} {{.href}} {{.also}}{{end}};
by{{range groupBy "orders"}} {{.name}}{{if .active}}*{{end}}{{end}};
none {{len (groups "nothing" .rows .rows)}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	fill := func(o bk.Options) *suite {
		o.Dir, o.Identities = dir, []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
		a := open(t, o)
		a.token = "admin"
		for i := range 125 {
			a.do("POST", "/api/orders", fmt.Sprintf(`{"sor_name":"Order %d","sor_date":"2026-%02d-%02d","sor_usr_fk":%d,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":%d}]}`, i%7, 1+i%4, 1+i%28, 1+i%2, i+1), 200)
		}
		for _, id := range []int{5, 9, 120} {
			a.do("POST", "/api/actions/confirm_order", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
		}
		return a
	}
	a := fill(bk.Options{})
	lines := func(path string) []string {
		var out []string
		for _, line := range strings.Split(a.get(path), "<p>")[1:] {
			line, _, _ = strings.Cut(line, ":")
			out = append(out, line)
		}
		return out
	}
	want := func(path string, start ...string) {
		t.Helper()
		got := lines(path)
		if len(got) != len(start) {
			t.Fatalf("%s: %q", path, got)
		}
		for i := range got {
			if !strings.HasPrefix(got[i], start[i]) {
				t.Errorf("%s: %q, want %q", path, got[i], start[i])
			}
		}
	}
	want("/orders", "|||0|100|")
	// The choices come in their own order, not by letter.
	want("/orders?group=sor_status", "sor_status|Draft|Draft|123|100|")
	want("/orders?group=sor_status&page=2", "sor_status|Draft|Draft|123|23|", "sor_status|Confirmed|Confirmed|3|3|")
	want("/orders?group=sor_status&sort=-sor_status", "sor_status|Confirmed|Confirmed|3|3|", "sor_status|Draft|Draft|123|97|")
	want("/orders?group=sor_date&page=2", "sor_date|2026-04|April 2026|31|26|")
	has(t, a.get("/orders?group=sor_usr_fk&sort=-sor_total"), "sor_usr_fk|1|Ada", " sor_usr_fk*", "sorted sor_usr_fk false true", "; sor_total true false")
	has(t, a.get("/orders?group=sor_name"), "<p>|||0|", "by ")
	without(t, a.get("/orders?group=sor_name"), " sor_name*")
	has(t, a.get("/orders?group=nothing"), "<p>|||0|", "none 1")
	has(t, a.get("/orders?sort=sor_total,-sor_name"), "head 2 true true /orders?sort=sor_name /orders?sort=sor_total%2Csor_name;")
	has(t, a.get("/orders?sort=sor_total"), "head 0 false false /orders?sort=sor_name /orders?sort=sor_total%2Csor_name;")
	has(t, a.get("/orders?sort=sor_name"), "head 1 false false /orders?sort=-sor_name")
	// A field counts once, in its first place.
	has(t, a.get("/orders?sort=sor_total,-sor_total,sor_name"), "sorted sor_total false false /orders?sort=-sor_total%2Csor_name /orders?sort=sor_name; sor_name")

	url := os.Getenv("BK_LINES_TEST_DATABASE")
	if url == "" {
		return
	}
	fill(bk.Options{DatabaseURL: url, InitDatabase: true})
	// A server that starts with records leaves long lists in PostgreSQL.
	far := open(t, bk.Options{Dir: dir, DatabaseURL: url, Identities: []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	for _, who := range []string{"admin", "ben"} {
		a.token, far.token = who, who
		for _, group := range []string{"", "sor_status", "sor_date", "sor_usr_fk", "sor_name"} {
			for _, sort := range []string{"", "-sor_status", "-sor_date,sor_name", "sor_status,-sor_total", "-sor_usr_fk"} {
				for _, more := range []string{"", "&page=2", "&where=sor_total:gte:50"} {
					path := "/orders?group=" + group + "&sort=" + sort + more
					x, _, _ := strings.Cut(a.get(path), "</main>")
					y, _, _ := strings.Cut(far.get(path), "</main>")
					if x != y {
						t.Errorf("%s as %s\nmemory     %.900s\nPostgreSQL %.900s", path, who, x, y)
					}
				}
			}
		}
	}
}
