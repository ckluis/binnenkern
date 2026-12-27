package binnenkern_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// dues is a small app with customers, invoices that fall due, payments that
// cover several invoices, and notices about late ones.
func dues(t *testing.T, change func(app string) string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name, "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	usd := `,"unit":"USD","minimum":0`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", "")),
		table("invoices", "invoice_inv", "inv", field("inv_name", "string", ""), field("inv_status", "string", `,"enum":["Open","Paid"],"default":"Open"`), field("inv_cus_fk", "integer", ""), field("inv_date", "date", ""), field("inv_due", "date", ""), field("inv_amount", "number", usd),
			field("inv_paid", "number", usd+`,"formula":"sum(prt_amount)"`), field("inv_open", "number", usd+`,"formula":"inv_amount - inv_paid"`), field("inv_notices", "integer", `,"formula":"sum(nln_count)"`), field("inv_less", "number", usd+`,"default":0`), field("inv_early", "date", `,"optional":true`)),
		table("payments", "payment_pay", "pay", field("pay_cus_fk", "integer", ""), field("pay_date", "date", `,"default":"$today"`), field("pay_amount", "number", usd), field("pay_left", "number", usd+`,"default":0`)),
		table("parts", "part_prt", "prt", field("prt_pay_fk", "integer", ""), field("prt_inv_fk", "integer", ""), field("prt_amount", "number", usd)),
		table("notices", "notice_ntc", "ntc", field("ntc_cus_fk", "integer", ""), field("ntc_until", "date", `,"default":"$in7days"`), field("ntc_level", "integer", `,"formula":"highest(nln_before) + 1"`)),
		table("notice_lines", "notice_line_nln", "nln", field("nln_ntc_fk", "integer", ""), field("nln_inv_fk", "integer", ""), field("nln_count", "integer", `,"default":1`), field("nln_before", "integer", `,"from":"nln_inv_fk.inv_notices"`)),
	}, ",") + "]"
	app := `{"name":"Dues","home":"/customers","IdentityResource":"users","DefaultUser":1,
	"Lines":{"parts":{"Parent":"payments","Link":"prt_pay_fk"},"notice_lines":{"Parent":"notices","Link":"nln_ntc_fk","Minimum":1}},
	"Presentation":{"invoices":{"Title":"inv_name","State":"inv_status","Value":"inv_open"}},
	"Views":{"invoices":{"open":[{"Field":"inv_status","Op":"eq","Values":["Open"]}],"settled":[{"Field":"inv_open","Op":"eq","Values":["0"]}],"late":[{"Field":"inv_status","Op":"eq","Values":["Open"]},{"Field":"inv_due","Op":"lt","Values":["today"]}]}},
	"Actions":{
		"collect":{"Description":"Record one payment for several invoices.","Resource":"customers","Batch":true,"Inputs":["pay_amount","pay_date"],"Creates":{"Create":"payments","Values":{"pay_cus_fk":"$cus_id"},"Lines":[{"Into":"parts","Each":"invoices","Link":"inv_cus_fk","Scope":"open","Sort":"inv_due","Spread":"pay_amount","Nonzero":"prt_amount","Inputs":["prt_amount"],"Values":{"prt_inv_fk":"$inv_id","prt_amount":"$inv_open"}}]}},
		"receive":{"Description":"Record money that came in. What no invoice takes stays as a deposit.","Resource":"users","Inputs":["pay_cus_fk","pay_amount","pay_date"],"Creates":{"Create":"payments","Values":{},"Lines":[{"Into":"parts","Each":"invoices","Match":{"inv_cus_fk":"$pay_cus_fk"},"Scope":"open","Sort":"inv_due","Spread":"pay_amount","Rest":"pay_left","Nonzero":"prt_amount","Inputs":["prt_amount"],"Values":{"prt_inv_fk":"$inv_id","prt_amount":"$inv_open"}}]}},
		"remind":{"Description":"Send a notice about late invoices.","Resource":"customers","Batch":true,"Creates":{"Create":"notices","Values":{"ntc_cus_fk":"$cus_id"},"Lines":[{"Into":"notice_lines","Each":"invoices","Link":"inv_cus_fk","Scope":"late","Values":{"nln_inv_fk":"$inv_id"}}]}}},
	"Workflows":{"receive":{"Resource":"users","On":"receive","Steps":[{"Each":"parts","Of":"$prt_inv_fk","When":"settled","Set":{"inv_status":"Paid"}}]},"collect":{"Resource":"customers","On":"collect","Steps":[{"Each":"parts","Of":"$prt_inv_fk","When":"settled","Set":{"inv_status":"Paid"}}]}},
	"Lifecycles":{"inv_status":{"Resource":"invoices","Allowed":{"":["Open"],"Open":["Paid"]},"Via":{"Paid":["collect","receive"]},"ActionOnly":true}},
	"Reports":{"aging":{"Description":"What customers owe by age.","Metrics":{},"Collections":{"owed":{"Resource":"invoices","Scope":"open","Sum":"inv_open","Groups":["inv_cus_fk"],"Ages":{"Date":"inv_due","Days":[0,30],"First":"Not due"}}}}},
	"Statements":{"customer":{"Description":"What a customer owes.","Party":"customers","Entries":[{"Resource":"invoices","Party":["inv_cus_fk"],"Date":"inv_date","Amount":"inv_amount"},{"Resource":"payments","Party":["pay_cus_fk"],"Date":"pay_date","Amount":"pay_amount","Less":true,"Label":"Payment"}]}},
	"Policies":{"clerk":{"Shared":["users","customers","invoices","payments","notices"],"Actions":["collect","remind","receive"],"Reports":["aging"]},"desk":{"Shared":["users","customers","invoices"],"Actions":["remind"],"Reports":[]}}}`
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	seed := fmt.Sprintf(`{"users":[{"id":1,"version":1,"name":"Ada"}],"customers":[{"id":1,"version":1,"name":"Acme"},{"id":2,"version":1,"name":"Bolt"}],
	"invoices":[{"id":1,"version":1,"name":"Late","status":"Open","cus_fk":1,"date":%q,"due":%q,"amount":100},{"id":2,"version":1,"name":"Very late","status":"Open","cus_fk":1,"date":%q,"due":%q,"amount":50.25},{"id":3,"version":1,"name":"New","status":"Open","cus_fk":1,"date":%q,"due":%q,"amount":10},{"id":4,"version":1,"name":"Other","status":"Open","cus_fk":2,"date":%q,"due":%q,"amount":7}]}`,
		day(-40), day(-10), day(-90), day(-60), day(0), day(5), day(0), day(0))
	if change != nil {
		app = change(app)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// Set BK_DUES_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestDues(t *testing.T) {
	o := bk.Options{Dir: dues(t, nil), DatabaseURL: os.Getenv("BK_DUES_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}, {Login: "desk", User: 1, Role: "desk", Secret: "desk"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	a.token = "clerk"

	// Amounts by age, in all and per customer. Each links to its records.
	aging := a.get("/api/reports/aging")
	has(t, aging, `"label":"Not due"`, `"label":"1–30 days"`, `"label":"Over 30 days"`, `"exactTotal":50.25`, `"exactTotal":100.00`, `"exactTotal":17.00`, `"label":"Acme"`, "inv_due%3Agte%3A"+day(-30)+`\u0026where=inv_due%3Alte%3A`+day(-1))

	// The running account, for all time and for one stretch.
	has(t, a.get("/api/statements/customer/1"), `"opening":0`, `"closing":160.25`, `"number":"INV-2"`)
	has(t, a.get("/api/statements/customer/1?period="+day(-41)+".."+day(-1)), `"opening":50.25`, `"plus":100`, `"closing":150.25`)
	a.do("GET", "/api/statements/customer/1?period=soon", "", 422)
	a.do("GET", "/api/statements/customer/9", "", 404)
	a.do("GET", "/api/statements/other/1", "", 403)
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"statement","arguments":{"name":"customer","id":1}}}`, 200), "160.25")
	a.token = "desk"
	a.do("GET", "/api/statements/customer/1", "", 403)

	// Notices count per invoice, and the level follows the oldest one.
	a.do("POST", "/api/actions/remind", `{"id":2,"version":1}`, 409)
	a.do("POST", "/api/actions/remind", `{"id":1,"version":1}`, 200)
	a.token = "clerk"
	has(t, a.get("/api/notices/1"), `"ntc_level":1`, `"ntc_until":"`+day(7)+`"`, `"nln_inv_fk":1`, `"nln_inv_fk":2`)
	a.do("POST", "/api/actions/remind", `{"id":1,"version":2}`, 200)
	has(t, a.get("/api/notices/2"), `"ntc_level":2`)
	has(t, a.get("/api/invoices/1"), `"inv_notices":2`)

	// One amount covers the invoices in order of their due date.
	has(t, a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":500,"pay_date":"`+day(0)+`"}`, 422), "but the lines add up to 160.25")
	a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":0,"pay_date":"`+day(0)+`"}`, 422)
	has(t, a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":60,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":3,"prt_amount":5}]}`, 422), "add up to 5.00")
	a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":5,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":4,"prt_amount":5}]}`, 422)
	a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":11,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":3,"prt_amount":11}]}`, 422)
	a.do("POST", "/api/actions/collect", `{"id":1,"version":3,"pay_amount":60.25,"pay_date":"`+day(0)+`"}`, 200)
	has(t, a.get("/api/invoices/2"), `"inv_status":"Paid"`, `"inv_open":0`)
	has(t, a.get("/api/invoices/1"), `"inv_status":"Open"`, `"inv_open":90`)
	has(t, a.get("/api/payments/1"), `"prt_amount":50.25`, `"prt_amount":10`)
	a.do("POST", "/api/actions/collect", `{"id":1,"version":4,"pay_amount":10,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":3,"prt_amount":10},{"prt_inv_fk":1,"prt_amount":0}]}`, 200)
	has(t, a.get("/api/invoices/3"), `"inv_status":"Paid"`)
	has(t, a.get("/api/statements/customer/1"), `"closing":90`, `"label":"Payment"`)

	// In a batch each customer pays everything that is open.
	has(t, a.do("POST", "/api/actions/collect/each", `{"rows":[{"id":1,"version":5},{"id":2,"version":1}],"pay_date":"`+day(0)+`"}`, 200), `"failed":[]`)
	has(t, a.get("/api/statements/customer/2"), `"closing":0`)
	a.do("POST", "/api/actions/collect", `{"id":1,"version":6,"pay_amount":1,"pay_date":"`+day(0)+`"}`, 409)
	has(t, a.get("/api/reports/aging"), `"count":0`)

	// With a rest, an amount can be more than the invoices take. The customer
	// is an input, so it decides which invoices the lines come from.
	has(t, a.do("POST", "/api/actions/receive", `{"id":1,"version":1,"pay_cus_fk":2,"pay_amount":25,"pay_date":"`+day(0)+`"}`, 200), `"usr_id":1`)
	has(t, a.get("/api/payments/5"), `"pay_left":25`, `"parts":[]`)
	a.do("POST", "/api/actions/receive", `{"id":1,"version":2,"pay_cus_fk":2,"pay_amount":25,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":1,"prt_amount":5}]}`, 422)
	a.token = "admin"
	a.do("POST", "/api/invoices", `{"inv_name":"Fresh","inv_cus_fk":2,"inv_date":"`+day(0)+`","inv_due":"`+day(9)+`","inv_amount":40}`, 200)
	a.do("POST", "/api/invoices", `{"inv_name":"Fresher","inv_cus_fk":1,"inv_date":"`+day(0)+`","inv_due":"`+day(9)+`","inv_amount":40}`, 200)
	a.token = "clerk"
	a.do("POST", "/api/actions/receive", `{"id":1,"version":2,"pay_cus_fk":2,"pay_amount":30,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":6,"prt_amount":5}]}`, 422)
	has(t, a.do("POST", "/api/actions/receive", `{"id":1,"version":2,"pay_cus_fk":2,"pay_amount":30,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":5,"prt_amount":31}]}`, 422), "add up to 31.00")
	a.do("POST", "/api/actions/receive", `{"id":1,"version":2,"pay_cus_fk":2,"pay_amount":30,"pay_date":"`+day(0)+`","parts":[{"prt_inv_fk":5,"prt_amount":12.5}]}`, 200)
	has(t, a.get("/api/payments/6"), `"pay_left":17.5`, `"prt_amount":12.5`)
	a.do("POST", "/api/actions/receive", `{"id":1,"version":3,"pay_cus_fk":2,"pay_amount":30,"pay_date":"`+day(0)+`"}`, 200)
	has(t, a.get("/api/payments/7"), `"pay_left":2.5`)
	has(t, a.get("/api/invoices/5"), `"inv_status":"Paid"`)
	// An amount that equals a later invoice is for that one.
	a.token = "admin"
	a.do("POST", "/api/invoices", `{"inv_name":"Sooner","inv_cus_fk":1,"inv_date":"`+day(0)+`","inv_due":"`+day(2)+`","inv_amount":100}`, 200)
	a.token = "clerk"
	a.do("POST", "/api/actions/receive", `{"id":1,"version":4,"pay_cus_fk":1,"pay_amount":40,"pay_date":"`+day(0)+`"}`, 200)
	has(t, a.get("/api/invoices/6"), `"inv_status":"Paid"`)
	has(t, a.get("/api/invoices/7"), `"inv_open":100`)
}

func TestDuesDefinitions(t *testing.T) {
	for name, swap := range map[string][2]string{
		"a link that leads elsewhere":  {`"Link":"inv_cus_fk","Scope":"late"`, `"Link":"inv_name","Scope":"late"`},
		"an unknown view":              {`"Scope":"late","Values"`, `"Scope":"gone","Values"`},
		"a scope without a link":       {`"Each":"invoices","Link":"inv_cus_fk","Scope":"late"`, `"Each":"invoices","Scope":"late"`},
		"a spread that is not entered": {`"Inputs":["pay_amount","pay_date"]`, `"Inputs":["pay_date"]`},
		"a match that leads nowhere":   {`"Match":{"inv_cus_fk":"$pay_cus_fk"}`, `"Match":{"inv_cus_fk":"$pay_date"}`},
		"a rest that is a text":        {`"Rest":"pay_left"`, `"Rest":"pay_date"`},
		"a rest that is entered":       {`"Rest":"pay_left"`, `"Rest":"pay_amount"`},
		"ages out of order":            {`"Days":[0,30]`, `"Days":[30,0]`},
		"ages of a text":               {`"Ages":{"Date":"inv_due"`, `"Ages":{"Date":"inv_name"`},
		"a party that is another link": {`"Party":["inv_cus_fk"]`, `"Party":["inv_name"]`},
		"lines that name no record":    {`"On":"collect","Steps":[{"Each":"parts","Of":"$prt_inv_fk"`, `"On":"collect","Steps":[{"Each":"parts","Of":"$new.payments.pay_cus_fk"`},
	} {
		if _, e := bk.Open(bk.Options{Dir: dues(t, func(app string) string {
			if strings.Count(app, swap[0]) != 1 {
				t.Fatalf("%s: found %d times", name, strings.Count(app, swap[0]))
			}
			return strings.Replace(app, swap[0], swap[1], 1)
		})}); e == nil {
			t.Errorf("the app opened with %s", name)
		}
	}
}

// Invoices that cost less until a day take that amount first. What is left then
// fills them up, and an amount that equals one of them is for that one.
func TestSpreadOverEarlyAmounts(t *testing.T) {
	early := `"Spread":"pay_amount","Early":{"Value":"$inv_less","Until":"$inv_early","Day":"pay_date"},`
	with := func(rule string) string {
		return dues(t, func(app string) string { return strings.ReplaceAll(app, `"Spread":"pay_amount",`, rule) })
	}
	for _, bad := range []string{`"Value":"$inv_name"`, `"Until":"$inv_name"`, `"Until":"inv_early"`, `"Day":"pay_left"`, `"Day":"pay_nothing"`} {
		key, _, _ := strings.Cut(bad, ":")
		rule := regexp.MustCompile(key+`:"[^"]*"`).ReplaceAllLiteralString(early, bad)
		if x, e := bk.Open(bk.Options{Dir: with(rule)}); e == nil {
			x.Close()
			t.Error("opened with", bad)
		}
	}
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	for _, c := range []struct {
		amount, want string
		on           int
	}{
		{"294", "98 196", 0},
		{"196", "196", 0},
		{"200", "200", 0},
		{"594", "98 196 300", 0},
		{"597", "100 197 300", 0},
		{"294", "100 194", 4},
		{"98", "98", 4},
	} {
		a := open(t, bk.Options{Dir: with(early), Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
		a.token = "admin"
		a.do("POST", "/api/customers", `{"cus_name":"Cog"}`, 200)
		for i, until := range []int{3, 3, -3} {
			// 100 less 2, then 200 less 4, and 300 whose day has passed.
			a.do("POST", "/api/invoices", fmt.Sprintf(`{"inv_name":"N","inv_cus_fk":3,"inv_date":%q,"inv_due":%q,"inv_amount":%d,"inv_less":%d,"inv_early":%q}`, day(-5), day(20+i), 100*(i+1), 98*(i+1), day(until)), 200)
		}
		a.do("POST", "/api/actions/collect", `{"id":3,"version":1,"pay_amount":`+c.amount+`,"pay_date":"`+day(c.on)+`"}`, 200)
		var got []string
		for _, m := range regexp.MustCompile(`"prt_amount":(\d+)`).FindAllStringSubmatch(a.get("/api/payments/1"), -1) {
			got = append(got, m[1])
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s after %d days went to %v, want %s", c.amount, c.on, got, c.want)
		}
	}
}

// A rule for lines finds the one record that a link of the source names.
func TestLineOfTheRecordALinkNames(t *testing.T) {
	with := func(match string) string {
		dir := dues(t, func(app string) string {
			app = strings.Replace(app, `"remind":{`, `"chase":{"Description":"Send a notice about the invoice it follows.","Resource":"invoices","Creates":{"Create":"notices","Values":{"ntc_cus_fk":"$inv_cus_fk"},"Lines":[{"Into":"notice_lines","Each":"invoices","Match":`+match+`,"Values":{"nln_inv_fk":"$inv_id"}}]}},
		"remind":{`, 1)
			return strings.Replace(app, `"Actions":["collect",`, `"Actions":["chase","collect",`, 1)
		})
		file := filepath.Join(dir, "registry.json")
		b, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		text := strings.Replace(string(b), `{"name":"inv_date"`, `{"name":"inv_inv_fk","label":"Follows","type":"integer","description":"A field.","optional":true},{"name":"inv_date"`, 1)
		if e = os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
		file = filepath.Join(dir, "seed.json")
		if b, e = os.ReadFile(file); e != nil {
			t.Fatal(e)
		}
		text = strings.Replace(string(b), `"name":"New",`, `"name":"New","inv_fk":2,`, 1)
		if e = os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
		return dir
	}
	for _, bad := range []string{`{"inv_id":"$inv_cus_fk"}`, `{"inv_id":"$inv_name"}`, `{"inv_id":"2"}`, `{"inv_id":2}`} {
		if x, e := bk.Open(bk.Options{Dir: with(bad)}); e == nil {
			x.Close()
			t.Error("opened with", bad)
		}
	}
	o := bk.Options{Dir: with(`{"inv_id":"$inv_inv_fk"}`), DatabaseURL: os.Getenv("BK_DUES_TEST_DATABASE")}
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
	a.do("POST", "/api/actions/chase", `{"id":3,"version":1}`, 200)
	has(t, a.get("/api/invoices/2"), `"inv_notices":1`)
	has(t, a.get("/api/invoices/1"), `"inv_notices":0`)
	// Without a link there is nothing to write about.
	a.do("POST", "/api/actions/chase", `{"id":4,"version":1}`, 422)
}
