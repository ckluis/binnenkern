package binnenkern_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// closing is the books example with dated entries and months that can close.
func closing(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("testdata/books")); e != nil {
		t.Fatal(e)
	}
	edit := func(name string, change func(any) any) {
		file := filepath.Join(dir, name)
		b, e := os.ReadFile(file)
		var v any
		if e == nil {
			e = json.Unmarshal(b, &v)
		}
		if e == nil {
			b, e = json.Marshal(change(v))
		}
		if e == nil {
			e = os.WriteFile(file, b, 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	decode := func(s string) (v any) {
		if e := json.Unmarshal([]byte(s), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	edit("registry.json", func(v any) any {
		list := v.([]any)
		for _, r := range list {
			if r := r.(map[string]any); r["route"] == "entries" {
				r["fields"] = append(r["fields"].([]any), decode(`{"name":"jrn_date","label":"Date","type":"date","description":"Date.","default":"$today"}`))
			}
			if r := r.(map[string]any); r["route"] == "orders" {
				r["fields"] = append(r["fields"].([]any), decode(`{"name":"sor_seen","label":"Seen","type":"string","description":"Seen.","optional":true}`))
			}
		}
		return append(list, decode(`{"route":"months","table":"month_mon","fields":[
			{"name":"mon_id","label":"Month ID","type":"integer","description":"Month ID."},
			{"name":"mon_version","label":"Version","type":"integer","description":"Version."},
			{"name":"mon_end","label":"Last day","type":"date","description":"Last day.","default":"$lastMonthEnd"},
			{"name":"mon_status","label":"Status","type":"string","description":"Status.","enum":["Closed","Open"],"default":"Closed"}]}`))
	})
	edit("app.json", func(v any) any {
		app := v.(map[string]any)
		app["Views"].(map[string]any)["months"] = decode(`{"closed":[{"Field":"mon_status","Op":"eq","Values":["Closed"]}]}`)
		app["Lifecycles"].(map[string]any)["mon_status"] = decode(`{"Resource":"months","Allowed":{"":["Closed"],"Closed":["Open"],"Open":["Closed"]},"Via":{"Open":"reopen_month"},"ActionOnly":true}`)
		app["Actions"].(map[string]any)["reopen_month"] = decode(`{"Description":"Reopen a month.","Resource":"months","Require":{"mon_status":"Closed"},"Set":{"mon_status":"Open"}}`)
		app["Locks"] = decode(`{"months":{"Resource":"months","Scope":"closed","Date":"mon_end","Dates":["jrn_date","sor_date"],"Later":["sor_seen"],"Message":"The books are closed through {date}."}}`)
		app["Policies"].(map[string]any)["books"].(map[string]any)["Create"] = decode(`["entries"]`)
		app["Reports"].(map[string]any)["position"] = decode(`{"Description":"Debits less credits up to the end of a period.","Collections":{
			"flow":{"Resource":"entry_lines","Date":"jln_jrn_fk.jrn_date","Sum":"jln_debit","Less":"jln_credit","Groups":["jln_lac_fk"],"NetBy":["jln_lac_fk"]},
			"before":{"Resource":"entry_lines","Date":"jln_jrn_fk.jrn_date","Offset":-1,"Sum":"jln_debit"},
			"stand":{"Resource":"entry_lines","Date":"jln_jrn_fk.jrn_date","Until":true,"Sum":"jln_debit","Less":"jln_credit","Groups":["jln_lac_fk"],"NetBy":["jln_lac_fk"]}},"Metrics":{}}`)
		return app
	})
	if e := os.MkdirAll(filepath.Join(dir, "pages"), 0o755); e != nil {
		t.Fatal(e)
	}
	page := `<main id="content" live>closed {{closedThrough "months"}} {{len (periodRows (rows "entry_lines") "jln_jrn_fk.jrn_date" (query "period"))}} lines, {{periodName "2026-Q4"}}, {{len (periods "month" 13)}} months, {{prior "2026-01"}}, {{(report "position" "2026-01").collections.flow.ExactTotal}} since {{(periodSpan "2026-Q2").from}} {{range orderBy (rows "accounts") "-lac_id"}}{{.lac_id}} {{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "months.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Reports follow any period, and a closed one takes no change from anyone.
// Set BK_PERIODS_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestPeriodsAndLocks(t *testing.T) {
	o := bk.Options{Dir: closing(t), DatabaseURL: os.Getenv("BK_PERIODS_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "books", User: 1, Role: "books", Secret: "books"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	entry := func(day, amount string) string {
		return `{"jrn_name":"Entry","jrn_date":"` + day + `","entry_lines":[{"jln_lac_fk":1000,"jln_debit":` + amount + `},{"jln_lac_fk":4000,"jln_credit":` + amount + `}]}`
	}
	a.do("POST", "/api/entries", entry("2025-12-31", "5"), 200)
	a.do("POST", "/api/entries", entry("2026-01-01", "10"), 200)
	a.do("POST", "/api/entries", entry("2026-01-31", "20"), 200)
	a.do("POST", "/api/entries", entry("2026-02-01", "40"), 200)
	type sums struct {
		From, Until, Prior string
		Collections        map[string]struct {
			ExactTotal, Less json.Number
			Link             string
		}
	}
	report := func(period string) (x sums) {
		if e := json.Unmarshal([]byte(a.get("/api/reports/position?period="+period)), &x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	for _, c := range []struct{ period, from, until, prior, flow, before, stand string }{
		{"2026-01", "2026-01-01", "2026-01-31", "2025-12", "30.00", "5.00", "35.00"},
		{"2026-Q1", "2026-01-01", "2026-03-31", "2025-Q4", "70.00", "5.00", "75.00"},
		{"2026", "2026-01-01", "2026-12-31", "2025", "70.00", "5.00", "75.00"},
		{"2026-01-31..2026-02-01", "2026-01-31", "2026-02-01", "2026-01-29..2026-01-30", "60.00", "0.00", "75.00"},
		{"..2026-01-01", "", "2026-01-01", "", "15.00", "", "15.00"},
	} {
		x := report(c.period)
		if x.From != c.from || x.Until != c.until || x.Prior != c.prior || x.Collections["flow"].ExactTotal.String() != c.flow || x.Collections["flow"].Less.String() != c.flow || c.before != "" && x.Collections["before"].ExactTotal.String() != c.before || x.Collections["stand"].ExactTotal.String() != c.stand {
			t.Fatalf("%s: %+v", c.period, x)
		}
	}
	for _, bad := range []string{"2026-13", "2026-Q5", "..", "2026-02-01..2026-01-01", "2026-02-30.."} {
		a.do("GET", "/api/reports/position?period="+bad, "", 422)
		a.do("GET", "/months?period="+bad, "", 422)
	}
	has(t, a.get("/months?dateField=jln_jrn_fk.jrn_date&period=2026-01"), "closed  4 lines, Q4 2026, 13 months, 2025-12, 30.00 since 2026-04-01 4100 4000 2200")

	// Closing January keeps everything through that day as it is.
	a.do("POST", "/api/months", `{"mon_end":"`+time.Now().AddDate(0, 0, 2).Format(time.DateOnly)+`"}`, 422)
	has(t, a.do("POST", "/api/months", `{"mon_end":"2026-01-31"}`, 200), `"mon_status":"Closed"`)
	has(t, a.do("POST", "/api/entries", entry("2026-01-31", "1"), 422), "The books are closed through Jan 31, 2026.")
	has(t, a.do("PATCH", "/api/orders/1", `{"sor_version":1,"sor_date":"2026-02-01"}`, 422), "closed through")
	has(t, a.do("PATCH", "/api/orders/1", `{"sor_version":1,"order_lines":[]}`, 422), "closed through")
	has(t, a.do("POST", "/api/actions/confirm_order", `{"id":1,"version":1}`, 422), "closed through")
	a.do("POST", "/api/entries", entry("2026-02-01", "1"), 200)
	has(t, a.get("/months"), "closed 2026-01-31")
	// What the lock names as later still changes, and nothing else along with it.
	has(t, a.do("PATCH", "/api/orders/1", `{"sor_version":1,"sor_seen":"Yes","sor_date":"2026-02-01"}`, 422), "closed through")
	a.do("PATCH", "/api/orders/1", `{"sor_version":1,"sor_seen":"Yes"}`, 200)
	// The same day cannot close twice, nor an earlier one.
	a.do("POST", "/api/months", `{"mon_end":"2026-01-15"}`, 422)

	// A role that cannot see the months meets the same limit.
	a.token = "books"
	a.do("GET", "/api/months", "", 404)
	has(t, a.do("POST", "/api/entries", entry("2026-01-05", "1"), 422), "closed through")

	// Months reopen from the last one back.
	a.token = "admin"
	a.do("POST", "/api/months", `{"mon_end":"2026-02-28"}`, 200)
	has(t, a.do("POST", "/api/actions/reopen_month", `{"id":1,"version":1}`, 422), "undo the latest one first")
	a.do("POST", "/api/actions/reopen_month", `{"id":2,"version":1}`, 200)
	a.do("POST", "/api/actions/reopen_month", `{"id":1,"version":1}`, 200)
	a.do("POST", "/api/entries", entry("2026-01-31", "1"), 200)
	a.do("PATCH", "/api/orders/1", `{"sor_version":2,"sor_date":"2026-02-01"}`, 200)
}

func TestLockDefinitions(t *testing.T) {
	for _, bad := range []string{
		`{"Resource":"none","Date":"mon_end","Dates":["jrn_date"]}`,
		`{"Resource":"months","Date":"mon_status","Dates":["jrn_date"]}`,
		`{"Resource":"months","Date":"mon_end","Dates":[]}`,
		`{"Resource":"months","Date":"mon_end","Dates":["jrn_name"]}`,
		`{"Resource":"months","Date":"mon_end","Dates":["mon_end"]}`,
		`{"Resource":"months","Date":"mon_end","Scope":"none","Dates":["jrn_date"]}`,
		`{"Resource":"months","Date":"mon_end","Dates":["jrn_date"],"Later":["jrn_none"]}`,
		`{"Resource":"months","Date":"mon_end","Dates":["jrn_date"],"Later":["jrn_date"]}`,
		`{"Resource":"months","Date":"mon_end","Dates":["jrn_date"],"Later":["mon_status"]}`,
	} {
		dir := closing(t)
		file := filepath.Join(dir, "app.json")
		b, _ := os.ReadFile(file)
		var app map[string]any
		var lock any
		if json.Unmarshal(b, &app) != nil || json.Unmarshal([]byte(bad), &lock) != nil {
			t.Fatal("invalid fixture")
		}
		app["Locks"] = map[string]any{"months": lock}
		b, _ = json.Marshal(app)
		if e := os.WriteFile(file, b, 0o600); e != nil {
			t.Fatal(e)
		}
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			x.Close()
			t.Fatalf("accepted %s", bad)
		}
	}
}
