package binnenkern_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// exporting is an application that sells in the currency of its customers,
// keeps books in dollars, and has bank accounts in either.
func exporting(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const (
		usd, codes        = `,"unit":"USD"`, `,"enum":["USD","EUR","JPY"]`
		optional, derived = `,"optional":true`, `,"derived":true,"optional":true`
	)
	in := func(code string) string { return fmt.Sprintf(`,"currencyField":%q`, code) }
	formula := func(text string) string { return fmt.Sprintf(`,"formula":%q`, text) }
	follows := func(path string) string { return fmt.Sprintf(`,"follows":%q`, path) + derived }
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("days", "rate_day", "day", field("day_currency", "string", codes), field("day_from", "date", ""), field("day_worth", "number", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_currency", "string", codes+`,"default":"USD"`),
			field("cus_owes", "number", formula("sum(sal_open, booked)")+in("cus_currency")), field("cus_worth", "number", formula("sum(sal_open_home, booked)")+usd)),
		table("goods", "good_god", "god", field("god_name", "string", ""), field("god_code", "string", codes+optional), field("god_special", "number", in("god_code")+optional), field("god_price", "number", usd), field("god_cus_fk", "integer", optional)),
		table("piles", "pile_pil", "pil", field("pil_name", "string", ""), field("pil_currency", "string", codes), field("pil_open", "number", formula("sum(sal_open, booked)")+in("pil_currency"))),
		table("plans", "plan_pln", "pln", field("pln_name", "string", "")),
		table("steps", "step_stp", "stp", field("stp_pln_fk", "integer", ""), field("stp_position", "integer", ""), field("stp_share", "number", ""), field("stp_days", "integer", "")),
		table("sales", "sale_sal", "sal", field("sal_name", "string", ""), field("sal_cus_fk", "integer", ""), field("sal_status", "string", `,"enum":["Draft","Booked","Paid"],"default":"Draft"`), field("sal_day", "date", `,"default":"$today"`), field("sal_due", "date", `,"default":"$today"`), field("sal_pln_fk", "integer", optional),
			field("sal_currency", "string", codes+follows("sal_cus_fk.cus_currency")),
			field("sal_pil_fk", "integer", `,"infer":{"match":{"pil_currency":"sal_currency"},"always":true,"look":true}`+derived),
			field("sal_day_fk", "integer", `,"infer":{"match":{"day_currency":"sal_currency"},"latest":{"day_from":"sal_day"},"always":true,"look":true}`+derived),
			field("sal_rate", "number", `,"rate":"sal_currency","from":"sal_day_fk.day_worth"`),
			field("sal_amount", "number", `,"home":"sal_home"`+formula("sum(lne_amount)")+in("sal_currency")), field("sal_home", "number", formula("sum(lne_home)")+usd),
			field("sal_paid", "number", `,"quiet":true`+formula("sum(prt_amount)")+in("sal_currency")), field("sal_open", "number", formula("sal_amount - sal_paid")+in("sal_currency")+`,"minimum":0,"home":"sal_open_home"`),
			field("sal_open_home", "number", formula("ratio(sal_home * sal_open, sal_amount)")+usd), field("sal_next", "number", in("sal_currency")+optional)),
		table("sale_lines", "sale_line_lne", "lne", field("lne_sal_fk", "integer", ""), field("lne_position", "integer", ""), field("lne_god_fk", "integer", optional), field("lne_count", "number", `,"default":1`),
			field("lne_currency", "string", codes+follows("lne_sal_fk.sal_currency")), field("lne_rate", "number", `,"rate":"lne_currency"`+follows("lne_sal_fk.sal_rate")),
			field("lne_price", "number", `,"from":"lne_god_fk.god_special, lne_god_fk.god_price"`+in("lne_currency")), field("lne_amount", "number", formula("lne_count * lne_price")+in("lne_currency")), field("lne_home", "number", formula("lne_amount * lne_rate")+usd)),
		table("parts", "part_par", "par", field("par_sal_fk", "integer", ""), field("par_position", "integer", ""), field("par_currency", "string", codes+follows("par_sal_fk.sal_currency")), field("par_amount", "number", in("par_currency")), field("par_open", "number", in("par_currency")), field("par_worth", "number", usd), field("par_due", "date", "")),
		table("banks", "bank_bnk", "bnk", field("bnk_name", "string", ""), field("bnk_currency", "string", codes+`,"default":"USD"`)),
		table("notes", "bank_note_bnt", "bnt", field("bnt_name", "string", ""), field("bnt_bnk_fk", "integer", ""), field("bnt_currency", "string", codes+follows("bnt_bnk_fk.bnk_currency")), field("bnt_day", "date", ""), field("bnt_amount", "number", `,"signed":true`+in("bnt_currency")), field("bnt_done", "boolean", `,"default":false`)),
		table("receipts", "receipt_rec", "rec", field("rec_name", "string", ""), field("rec_cus_fk", "integer", `,"agrees":{"rec_currency":"cus_currency"}`), field("rec_day", "date", `,"default":"$today"`),
			field("rec_currency", "string", codes+`,"default":"USD","derived":true,"from":"rec_cus_fk.cus_currency"`),
			field("rec_day_fk", "integer", `,"infer":{"match":{"day_currency":"rec_currency"},"latest":{"day_from":"rec_day"},"always":true,"look":true}`+derived),
			field("rec_rate", "number", `,"rate":"rec_currency","from":"rec_day_fk.day_worth"`),
			field("rec_amount", "number", in("rec_currency")), field("rec_ahead", "number", `,"default":0`+in("rec_currency")),
			field("rec_bnt_fk", "integer", optional), field("rec_bnk_fk", "integer", `,"default":1`), field("rec_bank", "string", codes+follows("rec_bnk_fk.bnk_currency")),
			field("rec_fits", "number", formula("is(rec_bank, USD) + same(rec_bank, rec_currency)")+`,"minimum":1,"refusal":"That bank account is in another currency."`),
			field("rec_home", "number", formula("rec_amount * rec_rate")+usd), field("rec_released", "number", formula("sum(prt_home)")+usd), field("rec_gain", "number", formula("rec_home - rec_released - rec_ahead * rec_rate")+usd+`,"signed":true`)),
		table("receipt_parts", "receipt_part_prt", "prt", field("prt_rec_fk", "integer", ""), field("prt_position", "integer", ""), field("prt_currency", "string", codes+follows("prt_rec_fk.rec_currency")), field("prt_sal_fk", "integer", `,"agrees":{"prt_currency":"sal_currency"}`),
			field("prt_open", "number", in("prt_currency")), field("prt_open_home", "number", usd), field("prt_amount", "number", in("prt_currency")), field("prt_home", "number", formula("ratio(prt_open_home * prt_amount, prt_open)")+usd)),
		table("moves", "move_mov", "mov", field("mov_name", "string", ""), field("mov_bank", "string", codes), field("mov_currency", "string", codes), field("mov_home", "number", usd), field("mov_foreign", "number", in("mov_currency")), field("mov_own", "number", formula("mov_home * is(mov_bank, USD) + mov_foreign * same(mov_bank, mov_currency) * (1 - is(mov_bank, USD))")+in("mov_bank"))),
	}, ",") + "]"
	app := `{"name":"Export","home":"/sales","IdentityResource":"users","DefaultUser":1,"AccountingCurrency":"USD","Regions":{"en-US":{"Language":"en","DateFormat":"Jan 2","Direction":"ltr"}},
	"Presentation":{"sales":{"Title":"sal_name","State":"sal_status","Value":"sal_amount"}},
	"Lines":{"sale_lines":{"Parent":"sales","Link":"lne_sal_fk","Position":"lne_position","Minimum":1},"steps":{"Parent":"plans","Link":"stp_pln_fk","Position":"stp_position"},"receipt_parts":{"Parent":"receipts","Link":"prt_rec_fk","Position":"prt_position"}},
	"Views":{"sales":{"booked":[{"Field":"sal_status","Op":"eq","Values":["Booked"]}],"paid":[{"Field":"sal_status","Op":"eq","Values":["Booked"]},{"Field":"sal_open","Op":"eq","Values":["0"]}],"issued":[{"Field":"sal_status","Op":"not","Values":["Draft"]}]},"notes":{"new":[{"Field":"bnt_done","Op":"eq","Values":["false"]}]}},
	"Instalments":{"parts":{"Link":"par_sal_fk","Position":"par_position","Amount":"par_amount","Open":"par_open","Value":"par_worth","Due":"par_due","Document":{"Amount":"sal_amount","Open":"sal_open","Value":"sal_open_home","Date":"sal_day","Due":"sal_due","Next":"sal_next","Scope":"booked"},"Plan":{"Link":"sal_pln_fk","Steps":"steps","Share":"stp_share","Days":"stp_days"}}},
	"Statements":{"account":{"Description":"What a customer owes.","Party":"customers","Currency":"cus_currency","Entries":[{"Resource":"sales","Scope":"issued","Party":["sal_cus_fk"],"Date":"sal_day","Amount":"sal_amount"},{"Resource":"receipts","Party":["rec_cus_fk"],"Date":"rec_day","Amount":"rec_amount","Less":true}]}},
	"Suggestions":{"bank":{"Resource":"notes","Scope":"new","Amount":"bnt_amount","Date":"bnt_day","Text":["bnt_name"],"Days":10,"From":[{"Resource":"sales","Scope":"booked","Amount":"sal_open","Date":"sal_due","Names":["sal_cus_fk.cus_name"],"Label":"Open sale","Action":"take_note","Inputs":{"rec_cus_fk":"$sal_cus_fk"}}]}},
	"Actions":{
		"book":{"Description":"Book it.","Resource":"sales","Require":{"sal_status":"Draft"},"Set":{"sal_status":"Booked"}},
		"receive":{"Description":"Take a payment.","Resource":"customers","Inputs":["rec_amount","rec_day","rec_bnk_fk"],"Optional":["rec_bnk_fk"],"Suggest":{"rec_amount":"$cus_owes"},"Creates":{"Create":"receipts","Values":{"rec_name":"Payment","rec_cus_fk":"$cus_id"},"Lines":[{"Into":"receipt_parts","Each":"sales","Link":"sal_cus_fk","Scope":"booked","Sort":"sal_due","Spread":"rec_amount","Rest":"rec_ahead","Inputs":["prt_amount"],"Nonzero":"prt_amount","Values":{"prt_sal_fk":"$sal_id","prt_open":"$sal_open","prt_open_home":"$sal_open_home","prt_amount":"$sal_open"}}]}},
		"sell":{"Description":"Sell one.","Resource":"goods","Inputs":["sal_cus_fk"],"Creates":{"Create":"sales","Values":{"sal_name":"Sold"},"Lines":[{"Into":"sale_lines","Values":{"lne_god_fk":"$god_id","lne_price":"$god_price"}},{"Into":"sale_lines","Values":{"lne_price":"$god_price"}}]}},
		"offer":{"Description":"Offer what there is.","Resource":"customers","Creates":{"Create":"sales","Values":{"sal_name":"Offer","sal_cus_fk":"$cus_id"},"Lines":[{"Into":"sale_lines","Each":"goods","Link":"god_cus_fk","Inputs":["lne_price"],"Values":{"lne_god_fk":"$god_id","lne_price":"$god_price"}}]}},
		"tie":{"Description":"Tie payments to a line of the bank.","Resource":"notes","Require":{"bnt_done":false},"Set":{"bnt_done":true},"Attach":{"Each":"receipts","Link":"rec_bnt_fk","Amount":"rec_amount","Equals":"bnt_amount"}},
		"take_note":{"Description":"Record the payment behind a line of the bank.","Resource":"notes","Set":{"bnt_done":true},"Inputs":["rec_cus_fk"],"Creates":{"Create":"receipts","Values":{"rec_name":"Payment","rec_amount":"$bnt_amount","rec_day":"$bnt_day","rec_bnk_fk":"$bnt_bnk_fk"},"Lines":[{"Into":"receipt_parts","Each":"sales","Match":{"sal_cus_fk":"$rec_cus_fk"},"Scope":"booked","Sort":"sal_due","Spread":"rec_amount","Rest":"rec_ahead","Inputs":["prt_amount"],"Nonzero":"prt_amount","Values":{"prt_sal_fk":"$sal_id","prt_open":"$sal_open","prt_open_home":"$sal_open_home","prt_amount":"$sal_open"}}]}}},
	"Policies":{"clerk":{"Shared":["users","sales","customers","goods","days"],"Actions":[],"Reports":[]},"helper":{"Shared":["users","sales","customers","goods","days"],"Actions":[],"Reports":[],"Hidden":{"sales":["sal_home","sal_open_home"]}}},
	"Workflows":{"settled":{"Resource":"customers","On":"receive","Steps":[{"Each":"receipt_parts","Of":"$prt_sal_fk","When":"paid","Set":{"sal_status":"Paid"}}]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"}],"days":[{"id":1,"version":1,"currency":"EUR","from":"2026-01-01","worth":1.1},{"id":2,"version":1,"currency":"EUR","from":"2026-07-10","worth":1.25},{"id":3,"version":1,"currency":"JPY","from":"2026-07-01","worth":0.0064}],
	"customers":[{"id":1,"version":1,"name":"Boston Tools","currency":"USD"},{"id":2,"version":1,"name":"Werkzeug Berlin","currency":"EUR"},{"id":3,"version":1,"name":"Osaka Kogu","currency":"JPY"},{"id":4,"version":1,"name":"New here","currency":"USD"}],
	"piles":[{"id":1,"version":1,"name":"Euros","currency":"EUR"}],
	"goods":[{"id":1,"version":1,"name":"Saw","price":100,"cus_fk":3},{"id":2,"version":1,"name":"Rope","price":9.99}],
	"plans":[{"id":1,"version":1,"name":"Thirds"}],"steps":[{"id":1,"version":1,"pln_fk":1,"position":1,"share":33.333333,"days":0},{"id":2,"version":1,"pln_fk":1,"position":2,"share":66.666667,"days":30}],
	"banks":[{"id":1,"version":1,"name":"Dollars","currency":"USD"},{"id":2,"version":1,"name":"Euros","currency":"EUR"}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"pages/amounts/index.html": `{{range rows "sales"}}<p>{{exact "sal_amount" .sal_amount .}} {{exact "sal_home" .sal_home}} {{show "sal_open" .sal_open .sal_currency}}</p>{{end}}{{template "list" (columns "sales")}}`,
		"pages/broken/index.html":  `{{range rows "sales"}}{{exact "sal_amount" .sal_amount}}{{end}}`,
		"pages/total/index.html":   `{{total (rows "sales") "sal_amount"}}`,
		"pages/worth/index.html":   `{{$s := rows "sales"}}{{home "sal_amount"}} {{home "sal_name"}} worth {{exact "sal_home" (total $s (home "sal_amount"))}} euros {{exact "sal_amount" (totalIn $s "sal_amount" "EUR") "EUR"}} dollars {{exact "sal_amount" (totalIn $s "sal_amount" "USD") "USD"}} yen {{exact "sal_amount" (totalIn $s "sal_amount" "JPY") "JPY"}} none {{totalIn (scope $s "sales" "paid") "sal_amount" "EUR"}} rounded {{rounded 10.126 "EUR"}} {{rounded 10.5 "JPY"}} typed {{range $s}}{{inputAmount (field "sal_amount") .sal_amount .}} {{end}}`,
		"pages/wrong/index.html":   `{{totalIn (rows "sales") "sal_home" "EUR"}}`,
		"pages/listed/index.html":  `{{range listFields "sales"}}{{.name}} {{end}}`,
		"pages/acts/index.html":    `{{range list "goods" "customers" "notes"}}{{$r := .}}{{range rows $r}}{{$id := index . (fieldname $r "id")}}{{range commands $r $id}}{{$c := .}}{{range .fields}}[{{$r}} {{$id}} {{$c.name}} {{.Name}} {{.Unit}}{{.CurrencyField}}]{{end}}{{range .lines}}{{range .rows}}({{$r}} {{$id}} {{$c.name}} {{plain .most}} {{.unit}}{{range .fields}} {{.field.Unit}}{{.field.CurrencyField}}{{end}}){{end}}{{end}}{{end}}{{end}}{{end}}`,
		"components/list.html":     `{{range .}}<i>{{.label}}</i>{{end}}`} {
		file := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(file), 0o700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(file, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

func abroad(t *testing.T) *suite {
	t.Helper()
	o := bk.Options{Dir: exporting(t), DatabaseURL: os.Getenv("BK_CURRENCY_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}, {Login: "clerk", User: 1, Role: "clerk", Secret: "clerk"}, {Login: "helper", User: 1, Role: "helper", Secret: "helper"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a := open(t, o)
	a.token = "admin"
	return a
}

func order(t *testing.T, text string, parts ...string) {
	t.Helper()
	last := 0
	for _, x := range parts {
		at := strings.Index(text[last:], x)
		if at < 0 {
			t.Fatalf("%s does not come next in %s", x, text)
		}
		last += at + len(x)
	}
}

func holds(t *testing.T, x map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if n, ok := v.(int); ok {
			v = float64(n)
		}
		if x[k] != v {
			t.Errorf("%s is %v, wanted %v", k, x[k], v)
		}
	}
}

func TestCurrencyRules(t *testing.T) {
	for _, x := range [][3]string{
		{"sum(sal_open_home, booked)", "sum(sal_open, booked)", "not in the currency of the field"},
		{`"formula":"sum(sal_open, booked)","currencyField":"cus_currency"`, `"formula":"sum(sal_open, booked)","unit":"USD"`, "not in the currency of the field"},
		{"lne_amount * lne_rate", "lne_amount", "not in the currency of the field"},
		{"lne_amount * lne_rate", "lne_amount * lne_amount", "not in the currency of the field"},
		{"lne_amount * lne_rate", "lne_amount / lne_rate", "not in the currency of the field"},
		{"sal_amount - sal_paid", "sal_amount - sal_home", "mixes amounts in different currencies"},
		{"sal_amount - sal_paid", "sal_amount - 5", "mixes amounts in different currencies"},
		{"sal_amount - sal_paid", "max(sal_amount, sal_home)", "mixes amounts in different currencies"},
		{"mov_foreign * same(mov_bank, mov_currency)", "mov_foreign", "mixes amounts in different currencies"},
		{"mov_home * is(mov_bank, USD)", "mov_home", "mixes amounts in different currencies"},
		{"mov_home * is(mov_bank, USD)", "mov_home * is(mov_bank, EUR)", "mixes amounts in different currencies"},
		{`"agrees":{"prt_currency":"sal_currency"}`, `"differs":"prt_id"`, "of several currencies cannot be added up"},
		{`,"agrees":{"prt_currency":"sal_currency"}`, ``, "of several currencies cannot be added up"},
		{`"rate":"sal_currency"`, `"rate":"sal_name"`, "invalid currency binding"},
		{`"rate":"sal_currency"`, `"rate":"sal_currency","signed":true`, "sal_rate"},
		{`"AccountingCurrency":"USD",`, ``, "invalid source"},
		{`"currencyField":"cus_currency"`, `"currencyField":"cus_name"`, "not in the currency"},
		{`"Values":{"rec_name":"Payment","rec_amount":"$bnt_amount"`, `"Values":{"rec_name":"Payment","rec_amount":"$bnt_amount","rec_ahead":"$new.sales.sal_home"`, "take_note"},
		{`"prt_open":"$sal_open",`, `"prt_open":"$sal_open_home",`, "receive"},
		{`"prt_open_home":"$sal_open_home",`, `"prt_open_home":"$sal_open",`, "receive"},
		{`"Party":"customers","Currency":"cus_currency"`, `"Party":"customers"`, "invalid statement"},
		{`"Party":"customers","Currency":"cus_currency"`, `"Party":"customers","Currency":"cus_name"`, "invalid statement"},
		{`"Amount":"sal_open","Date":"sal_due","Names"`, `"Amount":"sal_rate","Date":"sal_due","Names"`, "invalid suggestions"},
		{`"Amount":"par_amount"`, `"Amount":"par_position"`, "invalid instalments"},
		{"same(rec_bank, rec_currency)", "same(rec_bank, rec_name)", "cannot look at rec_name"},
		{`"Value":"par_worth"`, `"Value":"par_open"`, "invalid instalments"},
		{`"Value":"sal_open_home"`, `"Value":"sal_open"`, "invalid instalments"},
		{`"Value":"sal_open_home",`, ``, "invalid instalments"},
		{`"name":"god_price"`, `"was":"god_name","name":"god_price"`, "cannot start with god_name"},
		{`"name":"god_price"`, `"was":"god_id","name":"god_price"`, "cannot start with god_id"},
		{"same(rec_bank, rec_currency)", "same(rec_bank)", "same(field, field)"},
		{`"home":"sal_home"`, `"home":"sal_name"`, "as its home"},
		{`"match":{"pil_currency":"sal_currency"},"always":true`, `"match":{"pil_currency":"sal_currency"}`, "of several currencies cannot be added up"},
		{`"match":{"pil_currency":"sal_currency"}`, `"wide":["pil_currency"],"match":{"pil_currency":"sal_currency"}`, "of several currencies cannot be added up"},
		{`"name":"prt_open_home"`, `"from":"prt_sal_fk.sal_open","name":"prt_open_home"`, "invalid source"},
		{`"rec_amount":"$cus_owes"`, `"rec_amount":"$cus_worth"`, "receive"},
		{`"name":"god_price"`, `"was":"god_price","name":"god_price"`, "cannot start with"},
		{`"name":"god_price"`, `"was":"god_code","name":"god_price"`, "cannot start with"},
		{`"name":"god_price"`, `"was":"god_id","name":"god_price"`, "cannot start with"},
		{`"name":"lne_count"`, `"was":"lne_price","name":"lne_count"`, "cannot start with"},
		{`"name":"sal_next"`, `"was":"sal_amount","name":"sal_next"`, "cannot start with"},
		{`"name":"sal_home"`, `"was":"sal_open_home","name":"sal_home"`, "cannot start with"},
		{`"name":"mov_currency","label":"currency","type":"string","description":"A field.","enum":["USD","EUR","JPY"]`, `"name":"mov_currency","label":"currency","type":"string","description":"A field.","enum":["USD","EUR","Shells"]`, "invalid currency binding"},
		{`"name":"mov_foreign","label":"foreign","type":"number","description":"A field."`, `"name":"mov_foreign","label":"foreign","type":"integer","description":"A field."`, "mov_foreign"},
		{`"rate":"sal_currency","from":"sal_day_fk.day_worth"`, `"rate":"sal_currency","formula":"sum(lne_count)"`, "sal_rate"},
		{`"rate":"sal_currency","from":"sal_day_fk.day_worth"`, `"rate":"sal_currency","from":"sal_day_fk.day_worth","default":1`, "sal_rate"},
		{`"rate":"sal_currency","from":"sal_day_fk.day_worth"`, `"rate":"sal_currency","from":"sal_day_fk.day_worth","currencyField":"sal_currency"`, "sal_rate"},
		{`"rate":"sal_currency","from":"sal_day_fk.day_worth"`, `"rate":"sal_currency","from":"sal_day_fk.day_worth","unit":"USD"`, "sal_rate"},
		{`"name":"sal_home"`, `"name":"sal_other","label":"Other","type":"number","description":"A field.","rate":"sal_currency"},{"name":"sal_home"`, "sal_other"},
		{`"home":"sal_home"`, `"home":"sal_paid"`, "as its home"},
		{`"home":"sal_home"`, `"home":"sal_worth"`, "as its home"},
		{`"name":"sal_home"`, `"home":"sal_open_home","name":"sal_home"`, "as its home"},
	} {
		a, e := bk.Open(bk.Options{Dir: exporting(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_CURRENCY_TEST_DATABASE to repeat this on an empty PostgreSQL database.
func TestCurrencies(t *testing.T) {
	a := abroad(t)
	sale := func(customer int, more, lines string) map[string]any {
		t.Helper()
		id := a.made("sales", "sal", fmt.Sprintf(`{"sal_name":"S","sal_cus_fk":%d%s,"sale_lines":[%s]}`, customer, more, lines))
		return a.one(fmt.Sprint("sales/", id))
	}
	first := func(x map[string]any, lines string) map[string]any { return x[lines].([]any)[0].(map[string]any) }
	book := func(x map[string]any) {
		t.Helper()
		a.do("POST", "/api/actions/book", fmt.Sprintf(`{"id":%v,"version":%v}`, x["sal_id"], x["sal_version"]), 200)
	}
	receive := func(customer int, more string, status int) string {
		t.Helper()
		c := a.one(fmt.Sprint("customers/", customer))
		return a.do("POST", "/api/actions/receive", fmt.Sprintf(`{"id":%d,"version":%v,"rec_day":"2026-07-15",%s}`, customer, c["cus_version"], more), status)
	}

	// The price is in dollars, so it changes to euros at the rate of the day.
	x := sale(2, "", `{"lne_god_fk":1,"lne_count":3}`)
	holds(t, x, map[string]any{"sal_currency": "EUR", "sal_rate": 1.25, "sal_amount": 240, "sal_home": 300})
	holds(t, first(x, "sale_lines"), map[string]any{"lne_price": 80, "lne_amount": 240, "lne_home": 300})
	early := sale(2, `,"sal_day":"2026-07-09"`, `{"lne_god_fk":2,"lne_count":1}`)
	holds(t, early, map[string]any{"sal_rate": 1.1, "sal_amount": 9.08, "sal_home": 9.99})
	// Yen have no cents, and the last document day before the first rate has none.
	yen := sale(3, "", `{"lne_god_fk":2,"lne_count":1}`)
	holds(t, yen, map[string]any{"sal_amount": 1561, "sal_home": 9.99, "sal_currency": "JPY"})
	has(t, a.do("POST", "/api/sales", `{"sal_name":"S","sal_cus_fk":3,"sale_lines":[{"lne_price":10.5}]}`, 422), "price")
	has(t, a.do("POST", "/api/sales", `{"sal_name":"S","sal_cus_fk":3,"sal_day":"2026-06-30","sale_lines":[{"lne_price":10}]}`, 422), "there is no exchange rate for JPY yet")
	// Somebody can enter another rate. In the own currency it is always one.
	holds(t, sale(2, `,"sal_rate":1.2`, `{"lne_price":100}`), map[string]any{"sal_rate": 1.2, "sal_home": 120})
	holds(t, sale(1, `,"sal_rate":7`, `{"lne_god_fk":1}`), map[string]any{"sal_rate": 1, "sal_amount": 100, "sal_home": 100})

	// A special price counts for customers in its currency. The others get the
	// usual one.
	special := a.made("goods", "god", `{"god_name":"Axe","god_price":50,"god_code":"EUR","god_special":35.5}`)
	for customer, price := range map[int]float64{1: 50, 2: 35.5, 3: 7813} {
		holds(t, first(sale(customer, "", fmt.Sprintf(`{"lne_god_fk":%d}`, special)), "sale_lines"), map[string]any{"lne_price": price})
	}
	// Without a code it is in dollars, and changes at the rate of the day.
	a.do("PATCH", fmt.Sprint("/api/goods/", special), `{"god_version":1,"god_code":null,"god_special":40}`, 200)
	holds(t, first(sale(2, "", fmt.Sprintf(`{"lne_god_fk":%d}`, special)), "sale_lines"), map[string]any{"lne_price": 32})

	// Another customer brings another currency, rate and price.
	moved := sale(1, "", `{"lne_god_fk":1}`)
	a.do("PATCH", fmt.Sprint("/api/sales/", moved["sal_id"]), fmt.Sprintf(`{"sal_version":%v,"sal_cus_fk":2}`, moved["sal_version"]), 200)
	moved = a.one(fmt.Sprint("sales/", moved["sal_id"]))
	holds(t, moved, map[string]any{"sal_currency": "EUR", "sal_rate": 1.25, "sal_amount": 80, "sal_home": 100})
	// A new day brings its rate, and the price in euros stays.
	a.do("PATCH", fmt.Sprint("/api/sales/", moved["sal_id"]), fmt.Sprintf(`{"sal_version":%v,"sal_day":"2026-07-01"}`, moved["sal_version"]), 200)
	holds(t, a.one(fmt.Sprint("sales/", moved["sal_id"])), map[string]any{"sal_rate": 1.1, "sal_amount": 80, "sal_home": 88})

	// A customer with documents keeps the currency. One without can change it.
	c := a.one("customers/2")
	has(t, a.do("PATCH", "/api/customers/2", fmt.Sprintf(`{"cus_version":%v,"cus_currency":"USD"}`, c["cus_version"]), 422), "Werkzeug Berlin has sales in EUR already")
	a.do("PATCH", "/api/customers/4", `{"cus_version":1,"cus_currency":"EUR"}`, 200)

	// A price that a rule copies in dollars changes to the currency of the sale.
	// One that somebody entered is in that currency already.
	a.do("POST", "/api/actions/sell", `{"id":1,"version":1,"sal_cus_fk":2}`, 200)
	sold := a.get("/api/sales?where=sal_name:eq:Sold")
	has(t, sold, `"sal_amount":160,`, `"sal_home":200,`)
	c = a.one("customers/3")
	a.do("POST", "/api/actions/offer", fmt.Sprintf(`{"id":3,"version":%v}`, c["cus_version"]), 200)
	c = a.one("customers/3")
	a.do("POST", "/api/actions/offer", fmt.Sprintf(`{"id":3,"version":%v,"sale_lines":[{"lne_god_fk":1,"lne_price":7000}]}`, c["cus_version"]), 200)
	has(t, a.get("/api/sales?where=sal_name:eq:Offer"), `"sal_amount":15625,`, `"sal_amount":7000,`)

	// What a customer owes is in its currency and in dollars.
	book(x)
	book(early)
	holds(t, a.one("customers/2"), map[string]any{"cus_owes": 249.08, "cus_worth": 309.99})
	holds(t, a.one("piles/1"), map[string]any{"pil_open": 249.08})
	// A third paid releases a third, and the last payment takes what is left.
	receive(2, `"rec_amount":9.08`, 200)
	holds(t, a.one("receipts/1"), map[string]any{"rec_currency": "EUR", "rec_home": 11.35, "rec_released": 9.99, "rec_gain": 1.36, "rec_rate": 1.25})
	receive(2, `"rec_amount":70.01`, 200)
	holds(t, a.one(fmt.Sprint("sales/", x["sal_id"])), map[string]any{"sal_open": 169.99, "sal_open_home": 212.49})
	holds(t, a.one("receipts/2"), map[string]any{"rec_released": 87.51, "rec_home": 87.51, "rec_gain": 0})
	receive(2, `"rec_amount":5,"rec_bnk_fk":2`, 200)
	has(t, a.do("POST", "/api/receipts", `{"rec_name":"P","rec_cus_fk":3,"rec_amount":500,"rec_bnk_fk":2}`, 422), "That bank account is in another currency.")
	has(t, a.do("POST", "/api/receipts", fmt.Sprintf(`{"rec_name":"P","rec_cus_fk":3,"rec_amount":500,"receipt_parts":[{"prt_sal_fk":%v,"prt_open":1,"prt_open_home":1,"prt_amount":1}]}`, x["sal_id"]), 422), "has another currency")
	receive(2, `"rec_amount":200`, 200)
	holds(t, a.one(fmt.Sprint("sales/", x["sal_id"])), map[string]any{"sal_open": 0, "sal_open_home": 0, "sal_status": "Paid"})
	holds(t, a.one("customers/2"), map[string]any{"cus_owes": 0, "cus_worth": 0})

	// The statement is in the currency of the customer.
	account := a.one("statements/account/2?period=all")
	holds(t, account, map[string]any{"unit": "EUR", "plus": 249.08, "less": 284.09, "closing": -35.01})
	holds(t, a.one("statements/account/1?period=all"), map[string]any{"unit": "USD"})

	// Parts are rounded in the currency of the document.
	parted := sale(3, `,"sal_pln_fk":1`, `{"lne_price":100}`)
	book(parted)
	has(t, a.get("/api/parts?where=par_sal_fk:eq:"+fmt.Sprint(parted["sal_id"])), `"par_amount":33,`, `"par_amount":67,`, `"par_worth":0.21}`, `"par_worth":0.43}`)

	// A line of the bank fits a sale in its own currency alone.
	open := sale(2, "", `{"lne_price":55}`)
	book(open)
	note := func(bank int, amount string) int {
		return a.made("notes", "bnt", fmt.Sprintf(`{"bnt_name":"Transfer Werkzeug Berlin","bnt_bnk_fk":%d,"bnt_day":"2026-07-15","bnt_amount":%s}`, bank, amount))
	}
	dollars, euros := note(1, "55"), note(2, "55")
	has(t, a.get(fmt.Sprint("/api/suggestions/bank/", euros)), "Open sale")
	without(t, a.get(fmt.Sprint("/api/suggestions/bank/", dollars)), "Open sale")
	has(t, a.do("POST", "/api/actions/take_note", fmt.Sprintf(`{"id":%d,"version":1,"rec_cus_fk":2}`, dollars), 422), "amount is in EUR here, and the amount is in USD")
	a.do("POST", "/api/actions/take_note", fmt.Sprintf(`{"id":%d,"version":1,"rec_cus_fk":2}`, euros), 200)
	holds(t, a.one(fmt.Sprint("sales/", open["sal_id"])), map[string]any{"sal_open": 0})

	// A move in the currency of its bank account.
	own := func(bank, code, foreign string) any {
		t.Helper()
		id := a.made("moves", "mov", fmt.Sprintf(`{"mov_name":"M","mov_bank":%q,"mov_currency":%q,"mov_home":100,"mov_foreign":%s}`, bank, code, foreign))
		return a.one(fmt.Sprint("moves/", id))["mov_own"]
	}
	if x, y, z := own("USD", "EUR", "80"), own("EUR", "EUR", "80"), own("USD", "USD", "100"); x != 100.0 || y != 80.0 || z != 100.0 {
		t.Fatal(x, y, z)
	}

	// Pages show each amount in its currency and refuse to guess or add up.
	has(t, strings.ReplaceAll(a.get("/amounts"), "\u00a0", " "), "€240.00 $300.00 €0", "¥1,561 $9.99", "$100.00")
	if s := a.do("GET", "/broken", "", 500); strings.Contains(s, "240") {
		t.Fatal(s)
	}
	a.do("GET", "/total", "", 500)
	a.do("GET", "/wrong", "", 500)
	// A page adds them up by their value in the books, or one currency at a time.
	has(t, a.get("/worth"), "sal_home sal_name worth $1,226.55 euros €711.58 dollars $150.00 yen ¥32,099 none 55 rounded 10.13 11 typed 240.00 9.08 1561 100.00")
	// A quiet field is not offered in lists, and the rest works as before.
	listed := a.get("/listed")
	has(t, listed, "sal_amount", "sal_open")
	without(t, listed, "sal_paid")
	has(t, a.get("/api/sales/1"), `"sal_paid":240`)
	// Actions offer amounts in the currency they will have.
	has(t, a.get("/acts"), "[customers 1 receive rec_amount USD]", "[customers 2 receive rec_amount EUR]", "[customers 3 receive rec_amount JPY]", "[customers 4 receive rec_amount EUR]", "(customers 3 offer 0  USD)", "(customers 3 receive 100 JPY JPY)")
	// Lists of a role show each amount as it is, and their value as the total.
	a.token = "clerk"
	list := a.get("/sales?sort=-sal_amount")
	has(t, list, "$1,226.55", "¥1,561", "€240")
	order(t, list, "€240", "€160", "$100", "¥15,625", "¥7,000", "€9.08")
	has(t, a.get("/sales?mode=board"), "$309.99", "$69.39", "$847.17")
	a.token = "helper"
	list = a.get("/sales?sort=-sal_amount")
	has(t, list, "¥1,561", "€240")
	without(t, list, "$1,226.55", "26,")
	a.token = "admin"

	// Payments in euros do not add up to a line in dollars.
	tie := func(note int, payments string, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/tie", fmt.Sprintf(`{"id":%d,"version":1,"receipts":[%s]}`, note, payments), status)
	}
	has(t, tie(note(1, "9.08"), "1", 422), "receipt 1 is in EUR, and this record is in USD")
	has(t, tie(note(2, "9"), "1", 422), "amount is 9.00, but the chosen records add up to 9.08")
	tie(note(2, "5"), "3", 200)

	has(t, a.get("/export/sales?cols=sal_name,sal_amount"), "Number,name,amount,currency", "S,240.00,EUR", "S,1561,JPY")
	has(t, a.get("/export/sales?cols=sal_currency,sal_amount"), "Number,currency,amount\r\n")

	// A typed rate stays through other changes, and goes with its currency.
	typed := sale(2, `,"sal_rate":1.2`, `{"lne_price":100}`)
	path := fmt.Sprint("sales/", typed["sal_id"])
	change := func(fields string, status int) string {
		t.Helper()
		return a.do("PATCH", "/api/"+path, fmt.Sprintf(`{"sal_version":%v,%s}`, a.one(path)["sal_version"], fields), status)
	}
	change(`"sal_name":"Typed"`, 200)
	holds(t, a.one(path), map[string]any{"sal_rate": 1.2, "sal_home": 120})
	has(t, change(`"sal_cus_fk":3,"sal_day":"2026-06-30"`, 422), "there is no exchange rate for JPY yet")
	change(`"sal_cus_fk":3`, 200)
	holds(t, a.one(path), map[string]any{"sal_rate": 0.0064, "sal_home": 0.64})
}

// A new field can start with what another one held. Euros do not become dollars.
func TestEarlierAmounts(t *testing.T) {
	o := bk.Options{Dir: exporting(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	a := open(t, o)
	a.token = "admin"
	for _, customer := range []int{1, 2} {
		a.made("receipts", "rec", fmt.Sprintf(`{"rec_name":"P","rec_cus_fk":%d,"rec_amount":50}`, customer))
	}
	o.Dir = exporting(t, `"name":"rec_ahead"`, `"was":"rec_amount","name":"rec_first","label":"First","type":"number","description":"A field.","unit":"USD","default":0},{"name":"rec_ahead"`,
		`"name":"cus_name"`, `"name":"cus_other","label":"Other","type":"string","description":"A field.","enum":["USD","EUR"],"optional":true},{"name":"cus_name"`)
	a = open(t, o)
	a.token = "admin"
	holds(t, a.one("receipts/1"), map[string]any{"rec_first": 50})
	holds(t, a.one("receipts/2"), map[string]any{"rec_first": 0})
	// An optional code is empty for the currency of the company.
	id := a.made("customers", "cus", `{"cus_name":"N","cus_other":"USD"}`)
	holds(t, a.one(fmt.Sprint("customers/", id)), map[string]any{"cus_other": nil})
	id = a.made("customers", "cus", `{"cus_name":"N","cus_other":"EUR"}`)
	holds(t, a.one(fmt.Sprint("customers/", id)), map[string]any{"cus_other": "EUR"})
}
