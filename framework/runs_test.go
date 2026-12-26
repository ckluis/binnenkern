package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// rebates is the dues application where a customer who pays in time gets a
// part of the invoice back.
func rebates(t *testing.T, change func(string) string) string {
	t.Helper()
	dir := dues(t, func(app string) string {
		for _, x := range [][2]string{
			{`"open":[`, `"early":[{"Field":"inv_rest","Op":"eq","Values":["0"]},{"Field":"inv_rebate","Op":"gt","Values":["0"]}],"open":[`},
			{`"collect":{"D`, `"rebate":{"Description":"Give the rebate.","Resource":"invoices","Scope":"early","Inputs":["reb_date","reb_note"],"Optional":["reb_note"],"Creates":{"Create":"rebates","Values":{"reb_inv_fk":"$inv_id","reb_amount":"$inv_rebate"}}},"settle":{"Description":"Record what is due.","Resource":"invoices","Batch":true,"Inputs":["pay_amount","pay_date"],"Suggest":{"pay_amount":"$inv_open"},"Early":{"pay_amount":{"Value":"$inv_rest","Until":"$inv_until","Day":"pay_date","If":"$inv_rebate"}},"Creates":{"Create":"payments","Values":{"pay_cus_fk":"$inv_cus_fk"}}},"collect":{"D`},
			{`"Workflows":{`, `"Workflows":{"rebate":{"Resource":"invoices","On":"rebate","Steps":[{"When":"settled","Set":{"inv_status":"Paid"}}]},`},
			{`"On":"collect","Steps":[`, `"On":"collect","Steps":[{"Each":"parts","Of":"$prt_inv_fk","If":"$prt_early","Do":"rebate","With":{"reb_date":"$prt_day"}},`},
			{`"Via":{"Paid":[`, `"Via":{"Paid":["rebate",`},
		} {
			if strings.Count(app, x[0]) != 1 {
				t.Fatal(x[0])
			}
			app = strings.Replace(app, x[0], x[1], 1)
		}
		if change != nil {
			app = change(app)
		}
		return app
	})
	path := filepath.Join(dir, "registry.json")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name[4:], kind, more)
	}
	usd := `,"unit":"USD","minimum":0`
	model := string(b)
	for _, x := range [][2]string{
		{`{"name":"inv_open"`, field("inv_until", "date", `,"optional":true`) + "," + field("inv_rebate", "number", usd+`,"default":0`) + "," + field("inv_rest", "number", usd+`,"formula":"max(inv_open - inv_rebate, 0)"`) + `,{"name":"inv_open"`},
		{`inv_amount - inv_paid`, `inv_amount - inv_paid - sum(reb_amount)`},
		{`{"name":"prt_amount"`, field("prt_day", "date", `,"optional":true,"derived":true,"follows":"prt_pay_fk.pay_date"`) + "," + field("prt_until", "date", `,"optional":true,"derived":true,"follows":"prt_inv_fk.inv_until"`) + "," + field("prt_early", "integer", `,"formula":"by(prt_day, prt_until)"`) + `,{"name":"prt_amount"`},
		{`{"route":"parts"`, `{"route":"rebates","table":"rebate_reb","fields":[` + strings.Join([]string{field("reb_id", "integer", ""), field("reb_version", "integer", ""), field("reb_inv_fk", "integer", ""), field("reb_date", "date", ""), field("reb_note", "string", `,"optional":true`), field("reb_amount", "number", usd)}, ",") + `]},{"route":"parts"`},
	} {
		if strings.Count(model, x[0]) != 1 {
			t.Fatal(x[0])
		}
		model = strings.Replace(model, x[0], x[1], 1)
	}
	if e = os.WriteFile(path, []byte(model), 0o600); e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_DUES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestActionForEveryLine(t *testing.T) {
	o := bk.Options{Dir: rebates(t, nil), DatabaseURL: os.Getenv("BK_DUES_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	a := open(t, o)
	made := func(name, until string, amount, rebate float64) int {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.do("POST", "/api/invoices", fmt.Sprintf(`{"inv_name":%q,"inv_cus_fk":2,"inv_date":"2026-03-01","inv_due":"2026-03-31","inv_until":%s,"inv_amount":%v,"inv_rebate":%v}`, name, until, amount, rebate), 200)), &x); e != nil {
			t.Fatal(e)
		}
		return int(x["inv_id"].(float64))
	}
	inTime := made("In time", `"2026-03-10"`, 100, 2)
	late := made("Late", `"2026-03-09"`, 200, 4)
	none := made("No day", "null", 300, 6)
	short := made("Too little", `"2026-03-10"`, 400, 8)
	a.do("POST", "/api/actions/collect", fmt.Sprintf(`{"id":2,"version":1,"pay_amount":1177,"pay_date":"2026-03-10","parts":[{"prt_inv_fk":%d,"prt_amount":98},{"prt_inv_fk":%d,"prt_amount":196},{"prt_inv_fk":%d,"prt_amount":294},{"prt_inv_fk":%d,"prt_amount":391}]}`, inTime, late, none, short), 422)
	a.do("POST", "/api/actions/collect", fmt.Sprintf(`{"id":2,"version":1,"pay_amount":979,"pay_date":"2026-03-10","parts":[{"prt_inv_fk":%d,"prt_amount":98},{"prt_inv_fk":%d,"prt_amount":196},{"prt_inv_fk":%d,"prt_amount":294},{"prt_inv_fk":%d,"prt_amount":391}]}`, inTime, late, none, short), 200)
	for _, x := range []struct {
		id     int
		status string
		open   float64
	}{{inTime, "Paid", 0}, {late, "Open", 4}, {none, "Open", 6}, {short, "Open", 9}} {
		has(t, a.get(fmt.Sprintf("/api/invoices/%d", x.id)), fmt.Sprintf(`"inv_status":%q`, x.status), fmt.Sprintf(`"inv_open":%v`, x.open))
	}
	list := a.get("/api/rebates")
	has(t, list, `"reb_date":"2026-03-10"`, `"reb_amount":2`)
	if strings.Count(list, `"reb_id"`) != 1 {
		t.Fatal(list)
	}
	// An action on many starts with the lower amount when its own date is in time.
	soon, past, plain := made("Soon", `"2026-03-12"`, 70, 3), made("Past", `"2026-03-10"`, 90, 5), made("Plain", "null", 50, 0)
	a.do("POST", "/api/actions/settle/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":1},{"id":%d,"version":1},{"id":%d,"version":1}],"pay_date":"2026-03-11"}`, soon, past, plain), 200)
	has(t, a.get("/api/payments"), `"pay_amount":67`, `"pay_amount":90`, `"pay_amount":50`)
	// A person can still give it, and has to say when.
	version := a.one(fmt.Sprintf("invoices/%d", late))["inv_version"]
	a.do("POST", "/api/actions/rebate", fmt.Sprintf(`{"id":%d,"version":%v}`, late, version), 422)
	a.do("POST", "/api/actions/rebate", fmt.Sprintf(`{"id":%d,"version":%v,"reb_date":"2026-03-12","reb_note":"A day late"}`, late, version), 200)
	has(t, a.get(fmt.Sprintf("/api/invoices/%d", late)), `"inv_status":"Paid"`)
}

func TestActionForEveryLineIsChecked(t *testing.T) {
	const with = `"With":{"reb_date":"$prt_day"}`
	for name, to := range map[string]string{
		"nothing given":   `"When":"open"`,
		"not asked for":   `"With":{"reb_date":"$prt_day","reb_amount":"$prt_amount"}`,
		"another kind":    `"With":{"reb_date":"$prt_amount"}`,
		"no such field":   `"With":{"reb_date":"$prt_when"}`,
		"two at once":     with + `,"Set":{"inv_status":"Paid"}`,
		"without a do":    with + `,"Do":""`,
		"an unknown view": with + `,"When":"soon"`,
	} {
		dir := rebates(t, func(app string) string { return strings.Replace(app, with, to, 1) })
		if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			a.Close()
			t.Error("accepted ", name)
		} else if !strings.Contains(e.Error(), "invalid workflow collect") {
			t.Error(name, e)
		}
	}
	const early = `"Early":{"pay_amount":{"Value":"$inv_rest","Until":"$inv_until","Day":"pay_date","If":"$inv_rebate"}}`
	for _, x := range [][2]string{{`"$inv_rest"`, `"$inv_date"`}, {`"$inv_until"`, `"$inv_rest"`}, {`"$inv_until"`, `"inv_until"`}, {`"Day":"pay_date"`, `"Day":"pay_amount"`}, {`"Day":"pay_date"`, `"Day":"pay_none"`}, {`"$inv_rebate"`, `"$inv_none"`}, {`{"pay_amount":`, `{"pay_date":`}} {
		to := strings.Replace(early, x[0], x[1], 1)
		dir := rebates(t, func(app string) string { return strings.Replace(app, early, to, 1) })
		if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			a.Close()
			t.Error("accepted ", to)
		}
	}
	for _, formula := range []string{"by(prt_day)", "by(prt_day, prt_amount)", "by(prt_day, 5)", "by(prt_day, prt_none)"} {
		dir := rebates(t, nil)
		path := filepath.Join(dir, "registry.json")
		b, _ := os.ReadFile(path)
		if e := os.WriteFile(path, []byte(strings.Replace(string(b), "by(prt_day, prt_until)", formula, 1)), 0o600); e != nil {
			t.Fatal(e)
		}
		if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			a.Close()
			t.Error("accepted ", formula)
		}
	}
}
