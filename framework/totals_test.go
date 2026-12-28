package binnenkern_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// TestStoredTotals compares totals that PostgreSQL keeps per day with the same
// questions added up from the records in memory, while records of the past
// change, move to another customer and disappear.
func TestStoredTotals(t *testing.T) {
	dsn := os.Getenv("BK_TOTALS_TEST_DATABASE")
	if dsn == "" {
		t.Skip("set BK_TOTALS_TEST_DATABASE to an empty database")
	}
	collection := func(route, scope, date, sum, more string) string {
		return fmt.Sprintf(`{"Resource":%q,"Scope":%q,"Date":%q,"Sum":%q%s}`, route, scope, date, sum, more)
	}
	dir := dues(t, func(app string) string {
		app = strings.Replace(app, `,"ActionOnly":true`, "", 1)
		app = strings.Replace(app, `"Reports":{`, `"Reports":{"sales":{"Description":"Invoices by day.","Metrics":{},"Collections":{"all":`+collection("invoices", "", "inv_date", "inv_amount", `,"Groups":["inv_cus_fk","inv_status"]`)+
			`,"open":`+collection("invoices", "open", "inv_date", "inv_open", `,"Until":true,"Groups":["inv_cus_fk"]`)+
			`,"net":`+collection("invoices", "", "inv_date", "inv_amount", `,"Less":"inv_paid","Groups":["inv_cus_fk"],"NetBy":["inv_cus_fk"]`)+
			`,"count":`+collection("payments", "", "pay_date", "", ``)+
			`,"parts":`+collection("parts", "", "prt_pay_fk.pay_date", "prt_amount", `,"Offset":-1,"Groups":["prt_inv_fk"]`)+`}},`, 1)
		app = strings.Replace(app, `"Statements":{`, `"Statements":{"used":{"Description":"What payments covered.","Party":"customers","Entries":[{"Resource":"parts","Party":["prt_inv_fk.inv_cus_fk","prt_pay_fk.pay_cus_fk"],"Date":"prt_pay_fk.pay_date","Amount":"prt_amount","Label":"Part"},{"Resource":"invoices","Scope":"settled","Party":["inv_cus_fk"],"Date":"inv_date","Amount":"inv_amount","Less":true}]},`, 1)
		return strings.Replace(app, `"Policies":{`, `"Policies":{"narrow":{"Shared":["users","customers","payments","invoices"],"Only":{"invoices":"open"},"Actions":[],"Reports":["sales"]},`, 1)
	})
	// Here a payment can also go back.
	model, e := os.ReadFile(filepath.Join(dir, "registry.json"))
	if e != nil {
		t.Fatal(e)
	}
	less := regexp.MustCompile(`("name":"pay_amount"[^}]*),"minimum":0`)
	if !less.Match(model) {
		t.Fatal("no smallest payment")
	}
	if e = os.WriteFile(filepath.Join(dir, "registry.json"), less.ReplaceAll(model, []byte(`$1,"Signed":true`)), 0o600); e != nil {
		t.Fatal(e)
	}
	o := bk.Options{Dir: dir, DatabaseURL: dsn, InitDatabase: true, KeepRows: 1 << 30}
	o.Identities = []bk.Identity{{Login: "narrow", User: 1, Role: "narrow", Secret: "narrow"}, {Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	near := open(t, o)
	near.token = "admin"
	// A list moves out when it has records at the start.
	near.do("POST", "/api/payments", `{"pay_cus_fk":2,"pay_date":"2026-01-05","pay_amount":3,"parts":[{"prt_inv_fk":1,"prt_amount":0.5}]}`, 200)
	o.InitDatabase, o.KeepRows = false, -1
	// Another server saves while this one adds up its totals.
	started, saved := make(chan bool), make(chan bool)
	go func() {
		defer close(saved)
		for i := range 60 {
			near.do("POST", "/api/payments", `{"pay_cus_fk":2,"pay_date":"2026-01-06","pay_amount":1}`, 200)
			if i == 0 {
				close(started)
			}
		}
	}()
	<-started
	engine, e := bk.Open(o)
	<-saved
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(engine.Close)
	far := &suite{t, engine.Handler(), ""}
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	recount := func(repair bool) (int, []string) {
		t.Helper()
		n, wrong, e := engine.CheckTotals(context.Background(), repair)
		if e != nil {
			t.Fatal(e)
		}
		return n, wrong
	}
	if n, wrong := recount(false); n < 8 || len(wrong) > 0 {
		t.Fatalf("%d totals, wrong %v", n, wrong)
	}
	noise := regexp.MustCompile(`"revision":\d+`)
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	compare := func(at int) {
		t.Helper()
		var paths []string
		for _, period := range []string{"", "current", day(-30)[:7], day(-60) + ".." + day(-20), day(-10) + ".." + day(-10), day(0)[:4]} {
			paths = append(paths, "/api/reports/sales?period="+period)
			for _, id := range []int{1, 2, 3} {
				for _, name := range []string{"customer", "used"} {
					for _, newest := range []int{0, 1, 4} {
						paths = append(paths, fmt.Sprintf("/api/statements/%s/%d?period=%s&newest=%d", name, id, period, newest))
					}
				}
			}
		}
		for _, who := range []string{"admin", "narrow"} {
			near.token, far.token = who, who
			for _, path := range paths {
				if who == "narrow" && !strings.Contains(path, "reports") {
					continue
				}
				x, y := noise.ReplaceAllString(near.get(path), ""), noise.ReplaceAllString(far.get(path), "")
				if x != y {
					i := 0
					for i < min(len(x), len(y)) && x[i] == y[i] {
						i++
					}
					t.Fatalf("after change %d, %s as %s\nmemory     %.300s\nPostgreSQL %.300s", at, path, who, x[max(0, i-150):], y[max(0, i-150):])
				}
			}
		}
		near.token, far.token = "admin", "admin"
	}
	near.token, far.token = "admin", "admin"
	near.do("POST", "/api/customers", `{"cus_name":"Cole"}`, 200)
	compare(0)
	random := rand.New(rand.NewPCG(7, 11))
	edit := func(a *suite, path, prefix, body string) {
		var x map[string]any
		if e := json.Unmarshal([]byte(a.get(path)), &x); e != nil {
			t.Fatal(e)
		}
		a.do("PATCH", path, fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, x[prefix+"_version"], body), 200)
	}
	invoices, payments := 4, 1
	// Money that went back counts on the other side.
	for i, amount := range []int{-40, -7} {
		[]*suite{near, far}[i].do("POST", "/api/payments", fmt.Sprintf(`{"pay_cus_fk":1,"pay_date":%q,"pay_amount":%d}`, day(-20), amount), 200)
		payments++
	}
	compare(1)
	if _, wrong := recount(false); len(wrong) > 0 {
		t.Fatalf("after money that went back: %v", wrong)
	}
	for i := 1; i <= 90; i++ {
		a := []*suite{near, far}[i%2]
		on, who, amount := day(-random.IntN(100)), random.IntN(3)+1, float64(random.IntN(100000))/100
		switch k := random.IntN(6); {
		case k < 2:
			a.do("POST", "/api/invoices", fmt.Sprintf(`{"inv_name":"N %d","inv_cus_fk":%d,"inv_date":%q,"inv_due":%q,"inv_amount":%.2f}`, i, who, on, on, amount+1000), 200)
			invoices++
		case k == 2:
			edit(a, fmt.Sprintf("/api/invoices/%d", random.IntN(invoices)+1), "inv", fmt.Sprintf(`"inv_cus_fk":%d,"inv_date":%q`, who, on))
		case k == 3:
			a.do("POST", "/api/payments", fmt.Sprintf(`{"pay_cus_fk":%d,"pay_date":%q,"pay_amount":%.2f,"parts":[{"prt_inv_fk":%d,"prt_amount":0.5},{"prt_inv_fk":%d,"prt_amount":0.25}]}`, who, on, amount, random.IntN(invoices)+1, random.IntN(invoices)+1), 200)
			payments++
		case k == 4:
			edit(a, fmt.Sprintf("/api/payments/%d", random.IntN(payments)+1), "pay", fmt.Sprintf(`"pay_cus_fk":%d,"pay_date":%q`, who, on))
		default:
			// The lines before go away.
			edit(a, fmt.Sprintf("/api/payments/%d", random.IntN(payments)+1), "pay", fmt.Sprintf(`"parts":[{"prt_inv_fk":%d,"prt_amount":0.75}]`, random.IntN(invoices)+1))
		}
		if i%10 == 0 {
			compare(i)
			if _, wrong := recount(false); len(wrong) > 0 {
				t.Fatalf("after change %d: %v", i, wrong)
			}
		}
	}
	// A total that somebody spoiled is found and made right.
	var names string
	if e = db.QueryRow(`SELECT string_agg(schemaname||'.'||tablename,' ') FROM pg_tables WHERE tablename LIKE 'daily\_%'`).Scan(&names); e != nil {
		t.Fatal(e)
	}
	for _, name := range strings.Fields(names) {
		done, e := db.Exec("UPDATE " + name + " SET n=n+1 WHERE n>0")
		if e != nil {
			t.Fatal(e)
		}
		if n, _ := done.RowsAffected(); n > 0 {
			break
		}
	}
	if _, wrong := recount(true); len(wrong) != 1 {
		t.Fatalf("wrong totals %v", wrong)
	}
	if _, wrong := recount(false); len(wrong) > 0 {
		t.Fatalf("repaired totals %v", wrong)
	}
	compare(99)
	if far.get("/api/statements/customer/1?newest=1") == far.get("/api/statements/customer/1") {
		t.Fatal("the newest documents are the whole account")
	}
}
