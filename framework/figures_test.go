package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// countingHouse is a small business with sales, books, budgets, things to pay and
// freight to share. Changes come in pairs of old and new text.
func countingHouse(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived, usd = `,"optional":true`, `,"derived":true,"optional":true`, `,"unit":"USD"`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("groups", "group_grp", "grp", field("grp_name", "string", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_grp_fk", "integer", optional)),
		table("goods", "good_god", "god", field("god_name", "string", ""), field("god_kind", "string", `,"enum":["Tool","Rope"],"default":"Tool"`)),
		table("sales", "sale_sal", "sal", field("sal_cus_fk", "integer", ""), field("sal_usr_fk", "integer", optional), field("sal_day", "date", optional), field("sal_status", "string", `,"enum":["Draft","Sent"],"default":"Sent"`)),
		table("sale_lines", "sale_line_sln", "sln", field("sln_sal_fk", "integer", ""), field("sln_position", "integer", ""), field("sln_god_fk", "integer", optional), field("sln_god_other_fk", "integer", optional), field("sln_status", "string", `,"enum":["Draft","Sent"],"follows":"sln_sal_fk.sal_status"`+derived),
			field("sln_count", "number", ""), field("sln_amount", "number", usd), field("sln_cost", "number", `,"default":0`+usd)),
		table("backs", "back_bak", "bak", field("bak_cus_fk", "integer", ""), field("bak_god_fk", "integer", optional), field("bak_day", "date", ""), field("bak_count", "number", ""), field("bak_amount", "number", usd), field("bak_cost", "number", `,"default":0`+usd)),
		table("ledger", "account_act", "act", field("act_name", "string", "")),
		table("teams", "team_tem", "tem", field("tem_name", "string", "")),
		table("banks", "bank_bnk", "bnk", field("bnk_name", "string", ""), field("bnk_act_fk", "integer", optional)),
		table("books", "book_bok", "bok", field("bok_act_fk", "integer", ""), field("bok_tem_fk", "integer", optional), field("bok_day", "date", `,"default":"$today"`), field("bok_amount", "number", `,"signed":true`+usd)),
		table("buys", "buy_buy", "buy", field("buy_name", "string", ""), field("buy_tem_fk", "integer", optional), field("buy_day", "date", `,"default":"$today"`), field("buy_status", "string", `,"enum":["Asked","Approved","Dropped"],"default":"Asked"`)),
		table("buy_lines", "buy_line_byl", "byl", field("byl_buy_fk", "integer", ""), field("byl_position", "integer", ""), field("byl_act_fk", "integer", ""), field("byl_status", "string", `,"enum":["Asked","Approved","Dropped"],"follows":"byl_buy_fk.buy_status"`+derived), field("byl_amount", "number", usd)),
		table("budgets", "budget_bud", "bud", field("bud_name", "string", ""), field("bud_tem_fk", "integer", optional), field("bud_from", "date", ""), field("bud_until", "date", ""), field("bud_stop", "boolean", `,"default":true`), field("bud_live", "boolean", `,"default":true`)),
		table("budget_lines", "budget_line_bul", "bul", field("bul_bud_fk", "integer", ""), field("bul_position", "integer", ""), field("bul_act_fk", "integer", ""), field("bul_amount", "number", usd),
			field("bul_tem_fk", "integer", `,"follows":"bul_bud_fk.bud_tem_fk"`+derived), field("bul_from", "date", `,"follows":"bul_bud_fk.bud_from"`+derived), field("bul_until", "date", `,"follows":"bul_bud_fk.bud_until"`+derived), field("bul_stop", "boolean", `,"follows":"bul_bud_fk.bud_stop"`+derived), field("bul_live", "boolean", `,"follows":"bul_bud_fk.bud_live"`+derived)),
		table("plans", "plan_pln", "pln", field("pln_name", "string", "")),
		table("plan_steps", "plan_step_stp", "stp", field("stp_pln_fk", "integer", ""), field("stp_position", "integer", ""), field("stp_share", "number", ""), field("stp_days", "integer", `,"default":0`)),
		table("bills", "bill_bil", "bil", field("bil_name", "string", ""), field("bil_cus_fk", "integer", optional), field("bil_out", "string", `,"enum":["In","Out"],"default":"In"`), field("bil_day", "date", `,"default":"$today"`), field("bil_due", "date", `,"default":"$today"`), field("bil_pln_fk", "integer", optional), field("bil_amount", "number", usd), field("bil_paid", "number", `,"default":0`+usd), field("bil_open", "number", `,"formula":"bil_amount - bil_paid"`+usd)),
		table("bill_parts", "bill_part_bpt", "bpt", field("bpt_bil_fk", "integer", ""), field("bpt_position", "integer", ""), field("bpt_amount", "number", usd), field("bpt_open", "number", usd), field("bpt_due", "date", ""), field("bpt_out", "string", `,"enum":["In","Out"],"follows":"bpt_bil_fk.bil_out"`+derived)),
		table("orders", "order_ord", "ord", field("ord_name", "string", ""), field("ord_cus_fk", "integer", ""), field("ord_day", "date", optional), field("ord_pln_fk", "integer", optional), field("ord_amount", "number", usd)),
		table("rents", "rent_rnt", "rnt", field("rnt_name", "string", ""), field("rnt_next", "date", optional), field("rnt_every", "string", `,"enum":["Once","Month"],"default":"Month"`), field("rnt_on", "integer", optional), field("rnt_until", "date", optional), field("rnt_amount", "number", usd)),
		table("freights", "freight_frt", "frt", field("frt_amount", "number", usd), field("frt_by", "string", `,"enum":["Value","Weight"],"default":"Value"`), field("frt_shared", "number", `,"formula":"sum(frl_share)"`+usd)),
		table("freight_lines", "freight_line_frl", "frl", field("frl_frt_fk", "integer", ""), field("frl_position", "integer", ""), field("frl_god_fk", "integer", optional), field("frl_value", "number", `,"default":0`+usd), field("frl_weight", "number", `,"default":0`), field("frl_count", "number", `,"default":0`), field("frl_here", "number", `,"default":0`),
			field("frl_share", "number", `,"default":0,"derived":true,"share":{"of":"frt_amount","choose":"frt_by","from":{"Value":"frl_value","Weight":"frl_weight"}}`+usd),
			field("frl_held", "number", `,"default":0,"derived":true,"share":{"of":"frl_here","by":"frl_count","within":["frl_god_fk"],"most":"frl_count"}`),
			field("frl_each", "number", `,"formula":"frl_share * ratio(frl_held, frl_count)"`+usd)),
	}, ",") + "]"
	line := func(route, parent, link, position string) string {
		return fmt.Sprintf(`%q:{"Parent":%q,"Link":%q,"Position":%q,"Minimum":1}`, route, parent, link, position)
	}
	sums := func(p string) string {
		return fmt.Sprintf(`"Sums":{"net":"%s_amount","count":"%s_count","cost":"%s_cost"}`, p, p, p)
	}
	app := `{"name":"House","home":"/sales","IdentityResource":"users","DefaultUser":1,
	"Lines":{` + strings.Join([]string{line("sale_lines", "sales", "sln_sal_fk", "sln_position"), line("buy_lines", "buys", "byl_buy_fk", "byl_position"), line("budget_lines", "budgets", "bul_bud_fk", "bul_position"), line("plan_steps", "plans", "stp_pln_fk", "stp_position"), line("freight_lines", "freights", "frl_frt_fk", "frl_position")}, ",") + `},
	"Views":{"sale_lines":{"sent":[{"Field":"sln_status","Op":"eq","Values":["Sent"]}]},"buy_lines":{"asked":[{"Field":"byl_status","Op":"eq","Values":["Asked"]}],"approved":[{"Field":"byl_status","Op":"eq","Values":["Approved"]}]},"budget_lines":{"live":[{"Field":"bul_live","Op":"eq","Values":["true"]}]},"bill_parts":{"in":[{"Field":"bpt_out","Op":"eq","Values":["In"]}],"out":[{"Field":"bpt_out","Op":"eq","Values":["Out"]}]}},
	"Instalments":{"bill_parts":{"Link":"bpt_bil_fk","Position":"bpt_position","Amount":"bpt_amount","Open":"bpt_open","Due":"bpt_due","Document":{"Amount":"bil_amount","Open":"bil_open","Date":"bil_day","Due":"bil_due"},"Plan":{"Link":"bil_pln_fk","Steps":"plan_steps","Share":"stp_share","Days":"stp_days"}}},
	"Actions":{"approve":{"Description":"Approve it.","Resource":"buys","Require":{"buy_status":"Asked"},"Set":{"buy_status":"Approved"}}},
	"Analyses":{"sales":{"Label":"Sales","Sources":[
		{"Resource":"sale_lines","Scope":"sent","Date":"sln_sal_fk.sal_day",` + sums("sln") + `,"By":{"customer":"sln_sal_fk.sal_cus_fk","group":"sln_sal_fk.sal_cus_fk.cus_grp_fk","good":"sln_god_other_fk, sln_god_fk","kind":"sln_god_other_fk.god_kind, sln_god_fk.god_kind","person":"sln_sal_fk.sal_usr_fk"}},
		{"Resource":"backs","Date":"bak_day",` + strings.ReplaceAll(sums("bak"), `:"bak`, `:"-bak`) + `,"By":{"customer":"bak_cus_fk","group":"bak_cus_fk.cus_grp_fk","good":"bak_god_fk","kind":"bak_god_fk.god_kind"}}],
		"Measures":[{"Name":"net","Label":"Net"},{"Name":"count","Label":"Units"},{"Name":"cost","Label":"Cost"},{"Name":"margin","Label":"Margin","Left":"net","Right":"cost","Op":"difference"},{"Name":"rate","Label":"Margin %","Left":"margin","Right":"net","Op":"percent"}],
		"Subjects":[{"Name":"customer","Label":"Customer"},{"Name":"group","Label":"Group"},{"Name":"good","Label":"Good","None":"Something else"},{"Name":"kind","Label":"Kind"},{"Name":"person","Label":"Person","None":"Nobody"}]}},
	"Outlooks":{"cash":{"Label":"Cash","Opening":{"Resource":"books","Date":"bok_day","Sums":{"amount":"bok_amount"},"By":{"account":"bok_act_fk"}},"Account":"account","Accounts":["banks.bnk_act_fk"],"Sources":[
		{"Name":"bills_in","Label":"Invoices","Resource":"bill_parts","Scope":"in","Amount":"bpt_open","Date":"bpt_due","Late":true,"Party":"bpt_bil_fk.bil_cus_fk"},
		{"Name":"bills_out","Label":"Bills","Resource":"bill_parts","Scope":"out","Amount":"bpt_open","Date":"bpt_due","Out":true},
		{"Name":"orders","Label":"Orders","Resource":"orders","Amount":"ord_amount","Date":"ord_day","Terms":"ord_pln_fk","Plan":"bill_parts","Days":3,"Late":true,"Party":"ord_cus_fk"},
		{"Name":"rents","Label":"Rent","Resource":"rents","Amount":"rnt_amount","Date":"rnt_next","Out":true,"Repeat":{"Every":"rnt_every","Steps":{"Month":"1m"},"Day":"rnt_on","Until":"rnt_until"}}]}},
	"Envelopes":{"budget":{"Label":"Budget","Resource":"budget_lines","Scope":"live","Amount":"bul_amount","From":"bul_from","Until":"bul_until","Stop":"bul_stop","By":{"account":"bul_act_fk","team":"bul_tem_fk"},"Sources":[
		{"Name":"booked","Label":"Spent","Resource":"books","Date":"bok_day","Sums":{"amount":"bok_amount"},"By":{"account":"bok_act_fk","team":"bok_tem_fk"}},
		{"Name":"ordered","Label":"Ordered","Resource":"buy_lines","Scope":"approved","Date":"byl_buy_fk.buy_day","Sums":{"amount":"byl_amount"},"By":{"account":"byl_act_fk","team":"byl_buy_fk.buy_tem_fk"}},
		{"Name":"asked","Label":"Asked","Resource":"buy_lines","Scope":"asked","Date":"byl_buy_fk.buy_day","Sums":{"amount":"byl_amount"},"By":{"account":"byl_act_fk","team":"byl_buy_fk.buy_tem_fk"},"Planned":true}]}},
	"Policies":{"seller":{"Shared":["users","customers"],"Pages":["customers"],"Figures":{"sales":"person"}},"chief":{"Shared":["users","customers","budgets","buys"],"Pages":["customers"],"Figures":{"sales":"","cash":""}},"clerk":{"Shared":["users","buys","teams","ledger"],"Pages":["buys"],"Edit":["buys"],"Create":["buys"],"Actions":["approve"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Bo"},{"id":3,"version":1,"name":"Cy"},{"id":4,"version":1,"name":"Di"}],
	"groups":[{"id":1,"version":1,"name":"Dealers"}],"customers":[{"id":1,"version":1,"name":"Harbor","grp_fk":1},{"id":2,"version":1,"name":"Mill","grp_fk":1},{"id":3,"version":1,"name":"Walk in"}],
	"goods":[{"id":1,"version":1,"name":"Saw"},{"id":2,"version":1,"name":"Drill"},{"id":3,"version":1,"name":"Line","kind":"Rope"}],
	"ledger":[{"id":1,"version":1,"name":"Bank"},{"id":2,"version":1,"name":"Travel"},{"id":3,"version":1,"name":"Tools"},{"id":4,"version":1,"name":"Savings"}],"teams":[{"id":1,"version":1,"name":"North"},{"id":2,"version":1,"name":"South"}],
	"banks":[{"id":1,"version":1,"name":"Main","act_fk":1},{"id":2,"version":1,"name":"Drawer"},{"id":3,"version":1,"name":"Reserve","act_fk":4}],
	"plans":[{"id":1,"version":1,"name":"Halves"}],"plan_steps":[{"id":1,"version":1,"pln_fk":1,"position":1,"share":50,"days":0},{"id":2,"version":1,"pln_fk":1,"position":2,"share":50,"days":30}]}`
	dir := t.TempDir()
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed,
		"pages/customers/index.html": `{{if canFigure "sales"}}{{$a := analysis "sales"}}<p>{{range $a.Rows}}{{.Title}}={{.Values.net}};{{end}}</p>{{end}}{{if canFigure "cash"}}<b>{{(outlook "cash").Closing}}</b>{{end}}`,
		"pages/customers/[id].html":  `<p>One</p>`,
		"pages/buys/index.html":      `<main source="buys"><p>Buys</p>{{if query "group"}}{{range groups "buys" .rows .allRows}}[{{.label}} {{.count}}] {{puts "buys" .}} {{.more}}{{range .rows}} {{.buy_name}}{{end}}\n{{end}}{{.next}}{{range groupBy "buys"}} {{.name}}{{end}}{{end}}</main>`} {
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

// house opens it. On PostgreSQL there is a second server that keeps every list
// in memory, and check compares it with one that leaves them in the database.
// What a test does after a check goes to the last one.
func house(t *testing.T, change ...string) (a *suite, check func(paths ...string)) {
	t.Helper()
	o := bk.Options{Dir: countingHouse(t, change...), DatabaseURL: os.Getenv("BK_FIGURES_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }}
	for i, role := range []string{"admin", "seller", "chief", "clerk"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
	return bothWays(t, o)
}

// bothWays opens an application on files, or twice on PostgreSQL.
func bothWays(t *testing.T, o bk.Options) (a *suite, check func(paths ...string)) {
	t.Helper()
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
		a = open(t, o)
		a.token = "admin"
		return a, func(...string) {}
	}
	first := o
	first.InitDatabase = true
	x, e := bk.Open(first)
	if e != nil {
		t.Fatal(e)
	}
	x.Close()
	o.KeepRows = -1
	far := open(t, o)
	far.token = "admin"
	more := o
	more.KeepRows = 1 << 30
	near := open(t, more)
	near.token = "admin"
	return far, func(paths ...string) {
		t.Helper()
		// A list without records stays in memory until the next start, so what
		// the database answers shows on a server that starts with records.
		far.h = open(t, o).h
		for _, path := range paths {
			near.token = far.token
			if x, y := near.get(path), far.get(path); x != y {
				t.Errorf("%s differs\nmemory     %.1500s\nPostgreSQL %.1500s", path, x, y)
			}
		}
	}
}

func (a *suite) sale(customer, person int, day, status string, lines ...string) {
	a.t.Helper()
	who, when := "null", "null"
	if person > 0 {
		who = fmt.Sprint(person)
	}
	if day != "" {
		when = `"` + day + `"`
	}
	a.do("POST", "/api/sales", fmt.Sprintf(`{"sal_cus_fk":%d,"sal_usr_fk":%s,"sal_day":%s,"sal_status":%q,"sale_lines":[%s]}`, customer, who, when, status, strings.Join(lines, ",")), 200)
}

func sold(good, count int, amount, cost float64) string {
	g := "null"
	if good > 0 {
		g = fmt.Sprint(good)
	}
	return fmt.Sprintf(`{"sln_god_fk":%s,"sln_count":%d,"sln_amount":%v,"sln_cost":%v}`, g, count, amount, cost)
}

// told shortens an answer to "title now/before" for one measure.
func (a *suite) told(path, measure string) string {
	a.t.Helper()
	x := a.one(path)
	var out []string
	for _, y := range x["Rows"].([]any) {
		row := y.(map[string]any)
		out = append(out, fmt.Sprintf("%s %v/%v", row["Title"], row["Values"].(map[string]any)[measure], row["Before"].(map[string]any)[measure]))
	}
	return strings.Join(out, "; ")
}

func TestFigureDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Label":"Sales","Sources":[`, `"Sources":[`, "a name of its own"},
		{`"Analyses":{"sales"`, `"Analyses":{"cash"`, "a name of its own"},
		{`{"Name":"count","Label":"Units"}`, `{"Name":"net","Label":"Units"}`, "every measure"},
		{`{"Name":"count","Label":"Units"}`, `{"Name":"number","Label":"Units"}`, "does not add up number"},
		{`{"Resource":"sale_lines","Scope":"sent",`, `{"Resource":"sale_lines","Scope":"sent","Of":{"customer":"buyers"},`, "keeps to no view of customer"},
		{`{"Resource":"sale_lines","Scope":"sent",`, `{"Resource":"sale_lines","Scope":"sent","Of":{"kind":"dealers"},`, "keeps to no view of kind"},
		{`"count":"-bak_count"`, `"count":"-bak_amount"`, "different units"},
		{`"Left":"net","Right":"cost"`, `"Left":"net","Right":"count"`, "one unit for margin"},
		{`"Op":"percent"`, `"Op":"half"`, "one unit for rate"},
		{`{"Name":"net","Label":"Net"},{"Name":"count","Label":"Units"},`, `{"Name":"net","Label":"Net"},`, "does not show count"},
		{`"Date":"sln_sal_fk.sal_day","Sums"`, `"Date":"sln_sal_fk.sal_status","Sums"`, "needs a day, not"},
		{`"Date":"sln_sal_fk.sal_day","Sums"`, `"Sums"`, "needs a day for sale_lines"},
		{`"Scope":"sent","Date"`, `"Scope":"gone","Date"`, "one of their views"},
		{`"amount":"bok_amount"},"By":{"account":"bok_act_fk"}},"Account"`, `"amount":"bok_act_fk"},"By":{"account":"bok_act_fk"}},"Account"`, "cannot add up"},
		{`"good":"sln_god_other_fk, sln_god_fk"`, `"good":"sln_god_other_fk, sln_sal_fk"`, "cannot tell records apart"},
		{`{"account":"byl_act_fk"`, `{"account":"byl_act_fk, byl_act_fk"`, "needs one path for account"},
		{`"good":"sln_god_other_fk, sln_god_fk"`, `"good":"sln_god_fk.god_size"`, "cannot tell records apart"},
		{`"good":"sln_god_other_fk, sln_god_fk"`, `"good":"sln_sal_fk"`, "different things by good"},
		{`,{"Name":"person","Label":"Person","None":"Nobody"}`, ``, "no subject person"},
		{`{"Name":"person","Label":"Person","None":"Nobody"}`, `{"Name":"person","Label":"Person"},{"Name":"day","Label":"Day"}`, "apart by day"},
		{`{"Name":"kind","Label":"Kind"}`, `{"Name":"kind","Label":""}`, "every subject"},
		{`"Figures":{"sales":"person"}`, `"Figures":{"sales":"good"}`, "its own sales by good"},
		{`"Figures":{"sales":"person"}`, `"Figures":{"cash":"person"}`, "unknown figures cash"},
		{`"Figures":{"sales":"person"}`, `"Figures":{"luck":""}`, "unknown figures luck"},
		{`"Accounts":["banks.bnk_act_fk"],`, ``, "accounts and sources"},
		{`"Accounts":["banks.bnk_act_fk"]`, `"Accounts":["banks.bnk_name"]`, "finds no accounts"},
		{`"Account":"account"`, `"Account":"bank"`, "opening amount per account"},
		{`{"Name":"bills_out"`, `{"Name":"bills_in"`, "for every source"},
		{`"Resource":"orders","Amount":"ord_amount"`, `"Resource":"orders","Amount":"-ord_amount"`, "unit of the balance"},
		{`"Resource":"bill_parts","Scope":"in","Amount":"bpt_open"`, `"Resource":"bill_parts","Scope":"in","Amount":"bpt_position"`, "unit of the balance"},
		{`"Out":true,"Repeat"`, `"Direction":"rnt_every","Repeat"`, "values that go out"},
		{`"Out":true,"Repeat"`, `"Direction":"rnt_every","Outward":["Never"],"Repeat"`, "values that go out"},
		{`"Plan":"bill_parts","Days"`, `"Plan":"bills","Days"`, "payment plan"},
		{`"Every":"rnt_every","Steps":{"Month":"1m"}`, `"Every":"rnt_name","Steps":{"Month":"1m"}`, "repeat by"},
		{`"Every":"rnt_every","Steps":{"Month":"1m"}`, `"Every":"rnt_every","Steps":{"Month":"often"}`, "repeat by"},
		{`"Until":"rnt_until"`, `"Until":"rnt_end"`, "no field rnt_end"},
		{`"Party":"ord_cus_fk"`, `"Party":"ord_cus"`, "finds nobody"},
		{`"Resource":"budget_lines","Scope":"live"`, `"Resource":"budget_lines","Scope":"dead"`, "a label, records and subjects"},
		{`"Amount":"bul_amount"`, `"Amount":"bul_from"`, "needs an amount"},
		{`"From":"bul_from"`, `"From":"bul_amount"`, "first and a last day"},
		{`"Stop":"bul_stop"`, `"Stop":"bul_from"`, "yes or no"},
		{`{"Name":"booked","Label":"Spent"`, `{"Name":"booked"`, "for every source"},
		{`"By":{"account":"bok_act_fk","team":"bok_tem_fk"}`, `"By":{"account":"bok_act_fk","gang":"bok_tem_fk"}`, "no subject gang"},
		{`"By":{"account":"bok_act_fk","team":"bok_tem_fk"}`, `"By":{"account":"bok_tem_fk"}`, "different things by account"},
		{`"account":"bul_act_fk","team"`, `"account":"bul_acc_fk","team"`, "no field for account"},
		{`"Stop":"bul_stop","By"`, `"Stop":"bul_stop","Holds":["loans"],"By"`, "cannot hold loans"},
		{`"of":"frt_amount"`, `"of":"frt_by"`, "an amount to share"},
		{`"by":"frl_count","within"`, `"by":"frl_god","within"`, "number to share by"},
		{`"choose":"frt_by","from":{"Value":"frl_value","Weight"`, `"choose":"frt_by","from":{"Value":"frl_value","Size"`, "for each choice"},
		{`"most":"frl_count"`, `"most":"frl_most"`, "its own line"},
		{`"within":["frl_god_fk"]`, `"within":["frl_kind"]`, "its own line"},
		{`"default":0,"derived":true,"share":{"of":"frt_amount"`, `"derived":true,"share":{"of":"frt_amount"`, "starts at zero"},
	} {
		a, e := bk.Open(bk.Options{Dir: countingHouse(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// instead says that another good was handed over than the one asked for.
func instead(good int, line string) string {
	if good < 1 || good > 3 {
		return line
	}
	return strings.Replace(line, "{", fmt.Sprintf(`{"sln_god_other_fk":%d,`, good), 1)
}

func TestSalesFigures(t *testing.T) {
	a, check := house(t)
	a.sale(1, 2, "2026-07-01", "Sent", sold(1, 2, 200, 120), sold(3, 10, 50, 20))
	a.sale(1, 1, "2026-07-10", "Sent", sold(2, 1, 300.10, 180.05))
	a.sale(2, 2, "2026-07-14", "Sent", sold(1, 1, 100, 60), sold(0, 1, 25, 0))
	a.sale(3, 0, "", "Sent", sold(3, 4, 20, 8))
	a.sale(3, 2, "2026-07-02", "Draft", sold(1, 9, 900, 540))
	a.sale(1, 2, "2026-06-01", "Sent", sold(1, 1, 100, 60))
	a.sale(2, 1, "2026-06-28", "Sent", sold(1, 5, 500, 300))
	a.sale(2, 1, "2025-07-03", "Sent", sold(2, 2, 600, 360))
	a.do("POST", "/api/backs", `{"bak_cus_fk":1,"bak_god_fk":1,"bak_day":"2026-07-12","bak_count":1,"bak_amount":100,"bak_cost":60}`, 200)
	const july = "analyses/sales?period=2026-07"
	for _, x := range [][3]string{
		{july, "net", "Harbor 450.1/100; Mill 125/0; Walk in 20/0"},
		{july + "&by=good", "count", "Drill 1/0; Saw 2/1; Line 14/0; Something else 1/0"},
		{july + "&by=group", "margin", "Dealers 255.05/40; Without group 12/0"},
		{july + "&by=kind", "net", "Tool 500.1/100; Rope 70/0; Without kind 25/0"},
		{july + "&by=person", "net", "Bo 375/100; Ada 300.1/0; Nobody -80/0"},
		{july + "&by=good&customer=1", "net", "Drill 300.1/0; Saw 100/100; Line 50/0"},
		{july + "&by=customer&person=none", "net", "Walk in 20/0; Harbor -100/0"},
		{july + "&by=customer&good=none", "net", "Mill 25/0"},
		{july + "&by=good&sort=count", "count", "Line 14/0; Saw 2/1; Drill 1/0; Something else 1/0"},
		{july + "&compare=year", "net", "Harbor 450.1/0; Mill 125/600; Walk in 20/0"},
		{july + "&compare=none", "net", "Harbor 450.1/0; Mill 125/0; Walk in 20/0"},
		{"analyses/sales?period=2026-06", "net", "Mill 500/0; Harbor 100/0"},
		{"analyses/sales?period=2026-07-01..2026-07-10", "net", "Harbor 550.1/0; Mill 0/500"},
	} {
		if got := a.told(x[0], x[1]); got != x[2] {
			t.Errorf("%s %s\n got %s\nwant %s", x[0], x[1], got, x[2])
		}
	}
	x := a.one(july)
	before := x["Before"].(map[string]any)
	if before["From"] != "2026-06-01" || before["Until"] != "2026-06-15" || before["Part"] != true || x["Step"] != "day" || len(x["Trend"].([]any)) != 31 || x["Next"] != "group" {
		t.Fatal(before, x["Step"], x["Next"])
	}
	trend := x["Trend"].([]any)
	if at := trend[0].(map[string]any); at["Now"] != 250.0 || at["Before"] != 100.0 || at["Beside"] != "2026-06-01" || at["Coming"] != false || trend[14].(map[string]any)["Now"] != 20.0 || trend[15].(map[string]any)["Coming"] != true {
		t.Fatal(trend[0], trend[14], trend[15])
	}
	rate := x["Measures"].([]any)[4].(map[string]any)
	if rate["Unit"] != "%" || rate["Now"].(float64) < 44.8 || rate["Now"].(float64) > 44.9 || rate["Before"] != 40.0 {
		t.Fatal(rate)
	}
	first := x["Rows"].([]any)[0].(map[string]any)
	if first["Open"] != "/customers/1" || first["Key"] != "1" || first["Change"] != 350.1 || first["Share"].(float64) < 75 {
		t.Fatal(first)
	}
	x = a.one(july + "&limit=1")
	if rest := x["Rest"].(map[string]any); x["Count"] != 3.0 || rest["Count"] != 2.0 || rest["Values"].(map[string]any)["net"] != 145.0 || len(x["Rows"].([]any)) != 1 {
		t.Fatal(x["Rest"])
	}
	for path, steps := range map[string]int{"2026": 12, "2026-01-01..2026-05-31": 22, "2026-06-20..2026-07-20": 31} {
		if x := a.one("analyses/sales?period=" + path); len(x["Trend"].([]any)) != steps {
			t.Errorf("%s has %d bars", path, len(x["Trend"].([]any)))
		}
	}
	for _, bad := range []string{"by=color", "period=never", "compare=moon", "sort=luck", "customer=x"} {
		a.do("GET", "/api/analyses/sales?"+bad, "", 422)
	}
	a.do("GET", "/api/analyses/nothing", "", 403)
	csv := a.get("/api/" + july + "&by=good&format=csv")
	has(t, csv, "Good,Net,Net before,Units", "Drill,300.10,0", "Something else,25")
	if strings.Contains(a.get("/api/"+july+"&compare=none&format=csv"), "before") {
		t.Error("compares with nothing")
	}

	// A seller sees only what was sold by that person.
	a.token = "seller"
	if got := a.told(july, "net"); got != "Harbor 250/100; Mill 125/0" {
		t.Error(got)
	}
	if got := a.told(july+"&by=person", "net"); got != "Bo 375/100" {
		t.Error(got)
	}
	a.do("GET", "/api/"+july+"&person=1", "", 403)
	a.do("GET", "/api/"+july+"&person=none", "", 403)
	a.do("GET", "/api/outlooks/cash", "", 403)
	has(t, a.get("/app/customers?period=2026-07"), "Harbor=250;Mill=125;")
	a.token = "chief"
	has(t, a.get("/app/customers?period=2026-07"), "Harbor=450.1;", "<b>0</b>")
	a.token = "clerk"
	a.do("GET", "/api/"+july, "", 403)
	list := a.rpc("tools/list", `{}`)
	if strings.Contains(list, `"analysis"`) || strings.Contains(list, `"envelope"`) {
		t.Error("offers figures to somebody without them")
	}
	a.token = "admin"
	has(t, a.rpc("tools/list", `{}`), `"analysis"`, `"outlook"`, `"envelope"`)
	has(t, a.rpc("tools/call", `{"name":"analysis","arguments":{"name":"sales","period":"2026-07","by":"good","only":{"customer":1}}}`), "Drill", "300.1")

	// Records of every kind give the same answers in memory and in PostgreSQL.
	r := rand.New(rand.NewPCG(3, 1))
	for range 40 {
		day := time.Date(2026, 7, 20-r.IntN(420), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		if r.IntN(9) == 0 {
			day = ""
		}
		a.sale(1+r.IntN(3), r.IntN(4), day, []string{"Sent", "Sent", "Draft"}[r.IntN(3)], instead(r.IntN(8), sold(r.IntN(4), r.IntN(9), float64(r.IntN(90000))/100, float64(r.IntN(9000))/100)))
	}
	// The first path that leads somewhere says what was sold.
	a.sale(1, 1, "2020-03-01", "Sent", instead(3, sold(1, 1, 5, 1)), instead(2, sold(0, 1, 7, 1)), sold(3, 1, 11, 1))
	for by, answer := range map[string]string{"good": "Line 16, Drill 7", "kind": "Rope 16, Tool 7"} {
		var got []string
		for _, x := range a.one("analyses/sales?period=2020&by=" + by)["Rows"].([]any) {
			row := x.(map[string]any)
			got = append(got, fmt.Sprint(row["Title"], " ", row["Values"].(map[string]any)["net"]))
		}
		if strings.Join(got, ", ") != answer {
			t.Errorf("by %s: %v", by, got)
		}
	}
	var paths []string
	for _, by := range []string{"customer", "group", "good", "kind", "person"} {
		for _, only := range []string{"", "&customer=2", "&good=none", "&person=2&kind=Tool", "&kind=Tool"} {
			for _, period := range []string{"2026-07", "2026", "2025-Q4", "2026-07-15..2026-07-15"} {
				paths = append(paths, "/api/analyses/sales?by="+by+only+"&period="+period)
			}
		}
	}
	check(paths...)
}

func TestCashAhead(t *testing.T) {
	a, check := house(t)
	for _, body := range []string{`{"bok_act_fk":1,"bok_day":"2026-07-01","bok_amount":1000}`, `{"bok_act_fk":1,"bok_day":"2026-07-16","bok_amount":5000}`, `{"bok_act_fk":4,"bok_day":"2026-01-01","bok_amount":50.5}`, `{"bok_act_fk":2,"bok_day":"2026-07-01","bok_amount":700}`} {
		a.do("POST", "/api/books", body, 200)
	}
	bill := func(out, due string, amount, plan string) {
		a.do("POST", "/api/bills", fmt.Sprintf(`{"bil_name":"Note","bil_cus_fk":1,"bil_out":%q,"bil_day":"2026-07-15","bil_due":%q,"bil_amount":%s,"bil_pln_fk":%s}`, out, due, amount, plan), 200)
	}
	bill("In", "2026-07-01", "100", "null")
	bill("In", "2026-07-20", "40", "null")
	bill("Out", "2026-07-30", "2000", "null")
	bill("In", "2026-07-15", "60", "1")
	bill("Out", "2027-07-30", "7", "null")
	a.do("POST", "/api/orders", `{"ord_name":"Order","ord_cus_fk":2,"ord_day":"2026-07-01","ord_pln_fk":1,"ord_amount":31}`, 200)
	a.do("POST", "/api/orders", `{"ord_name":"Loose","ord_cus_fk":2,"ord_amount":9}`, 200)
	a.do("POST", "/api/rents", `{"rnt_name":"Hall","rnt_next":"2026-07-31","rnt_on":31,"rnt_amount":10,"rnt_until":"2026-10-15"}`, 200)
	a.do("POST", "/api/rents", `{"rnt_name":"Sign","rnt_next":"2026-08-03","rnt_every":"Once","rnt_amount":5}`, 200)
	a.do("POST", "/api/rents", `{"rnt_name":"Stopped","rnt_amount":999}`, 200)
	weeks := func(path string) string {
		x := a.one(path)
		var out []string
		for _, y := range x["Buckets"].([]any) {
			b := y.(map[string]any)
			out = append(out, fmt.Sprintf("%s +%v -%v =%v", b["From"].(string)[5:], b["In"], b["Out"], b["Balance"]))
		}
		return strings.Join(out, "; ")
	}
	for path, answer := range map[string]string{
		"outlooks/cash?count=8":                "07-15 +154.5 -0 =1205; 07-20 +40 -0 =1245; 07-27 +0 -2010 =-765; 08-03 +0 -5 =-770; 08-10 +30 -0 =-740; 08-17 +15.5 -0 =-724.5; 08-24 +0 -0 =-724.5; 08-31 +0 -10 =-734.5",
		"outlooks/cash?count=3&late=7":         "07-15 +100 -0 =1150.5; 07-20 +54.5 -0 =1205; 07-27 +40 -2010 =-765",
		"outlooks/cash?by=month&count=4":       "07-15 +194.5 -2010 =-765; 08-01 +45.5 -15 =-734.5; 09-01 +0 -10 =-744.5; 10-01 +0 -0 =-744.5",
		"outlooks/cash?by=month&count=1&late=": "07-15 +194.5 -2010 =-765",
	} {
		if got := weeks(path); got != answer {
			t.Errorf("%s\n got %s\nwant %s", path, got, answer)
		}
	}
	x := a.one("outlooks/cash?count=8&at=2026-07-15")
	lowest, below := x["Lowest"].(map[string]any), x["Below"].(map[string]any)
	if x["Opening"] != 1050.5 || x["OverdueIn"] != 100.0 || x["OverdueOut"] != 0.0 || x["LaterOut"] != 7.0 || x["LaterIn"] != 0.0 || lowest["From"] != "2026-08-03" || below["From"] != "2026-07-27" || x["In"] != 240.0 || x["Out"] != 2025.0 || x["Closing"] != -734.5 {
		t.Fatal(x["Opening"], x["OverdueIn"], x["OverdueOut"], x["LaterIn"], x["LaterOut"], lowest, below, x["In"], x["Out"], x["Closing"])
	}
	held := x["Accounts"].([]any)
	if len(held) != 2 || held[0].(map[string]any)["Title"] != "Bank" || held[1].(map[string]any)["Amount"] != 50.5 {
		t.Fatal(held)
	}
	items := x["Items"].([]any)
	if len(items) != 4 || items[0].(map[string]any)["Late"] != true || items[0].(map[string]any)["Party"] != "Harbor" || items[2].(map[string]any)["Title"] != "Order" || items[2].(map[string]any)["Amount"] != 15.5 && items[3].(map[string]any)["Amount"] != 15.5 {
		t.Fatal(items)
	}
	if got := len(x["Sources"].([]any)); got != 4 {
		t.Fatal(got)
	}
	a.do("GET", "/api/outlooks/cash?by=day", "", 422)
	check("/api/outlooks/cash?count=8&at=2026-07-27", "/api/outlooks/cash?by=month&late=30", "/api/outlooks/cash?count=53")

	// One list can hold what comes in and what goes out.
	if os.Getenv("BK_FIGURES_TEST_DATABASE") == "" {
		b, _ := house(t, `{"Name":"bills_in","Label":"Invoices","Resource":"bill_parts","Scope":"in","Amount":"bpt_open"`, `{"Name":"bills_in","Label":"Invoices","Direction":"bpt_out","Outward":["Out"],"Resource":"bill_parts","Amount":"bpt_open"`,
			`{"Name":"bills_out","Label":"Bills","Resource":"bill_parts","Scope":"out","Amount":"bpt_open","Date":"bpt_due","Out":true},`, "")
		b.do("POST", "/api/bills", `{"bil_name":"Note","bil_out":"Out","bil_due":"2026-07-15","bil_amount":70}`, 200)
		b.do("POST", "/api/bills", `{"bil_name":"Note","bil_out":"In","bil_due":"2026-07-15","bil_amount":50}`, 200)
		if x := b.one("outlooks/cash"); x["In"] != 50.0 || x["Out"] != 70.0 || len(x["Buckets"].([]any)) != 13 || len(x["Sources"].([]any)) != 4 {
			t.Fatal(x)
		}
	}
}

func TestBudgetsHold(t *testing.T) {
	a, check := house(t)
	a.do("POST", "/api/budgets", `{"bud_name":"North","bud_tem_fk":1,"bud_from":"2026-01-01","bud_until":"2026-12-31","budget_lines":[{"bul_act_fk":2,"bul_amount":100},{"bul_act_fk":3,"bul_amount":500}]}`, 200)
	a.do("POST", "/api/budgets", `{"bud_name":"All","bud_from":"2026-07-01","bud_until":"2026-07-31","bud_stop":false,"budget_lines":[{"bul_act_fk":2,"bul_amount":50}]}`, 200)
	book := func(status int, account, team, day string, amount float64) string {
		return a.do("POST", "/api/books", fmt.Sprintf(`{"bok_act_fk":%s,"bok_tem_fk":%s,"bok_day":%q,"bok_amount":%v}`, account, team, day, amount), status)
	}
	book(200, "2", "1", "2026-07-01", 60)
	has(t, book(422, "2", "1", "2026-07-31", 41), "$1.00 over the budget for Travel, North, which is $100.00")
	book(200, "2", "2", "2026-07-02", 900)
	book(200, "2", "null", "2026-07-02", 900)
	book(200, "2", "1", "2025-12-31", 900)
	book(200, "2", "1", "2027-01-01", 900)
	book(200, "2", "1", "2026-12-31", 40)
	has(t, book(422, "2", "1", "2026-01-01", 0.01), "$0.01 over")
	// A buyer who does not see budgets is held by them too.
	a.token = "clerk"
	order := func(account string, amount float64) int {
		return a.made("buys", "buy", fmt.Sprintf(`{"buy_name":"Things","buy_tem_fk":1,"buy_lines":[{"byl_act_fk":%s,"byl_amount":%v}]}`, account, amount))
	}
	big, small := order("3", 501), order("3", 499)
	has(t, a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":1}`, big), 422), "$1.00 over the budget for Tools, North")
	a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":1}`, small), 200)
	a.do("GET", "/api/envelopes/budget", "", 403)
	a.token = "chief"
	var all []map[string]any
	read := func(path string) []map[string]any {
		t.Helper()
		all = nil
		if e := json.Unmarshal([]byte(a.get("/api/envelopes/"+path)), &all); e != nil {
			t.Fatal(e)
		}
		return all
	}
	if x := read("budget"); len(x) != 3 || x[0]["Name"] != "Travel, North" || x[0]["Used"] != 100.0 || x[0]["Left"] != 0.0 || x[0]["Percent"] != 100.0 || x[1]["Used"] != 499.0 || x[1]["Planned"] != 501.0 || x[1]["Passed"] != 53.0 || x[2]["Used"] != 1860.0 || x[2]["Over"] != 1810.0 || x[2]["Stop"] != false {
		t.Fatal(x)
	}
	if x := read("budget?id=2"); len(x) != 1 || x[0]["Name"] != "Travel" || len(x[0]["Parts"].([]any)) != 3 {
		t.Fatal(x)
	}
	x := read(fmt.Sprintf("budget?resource=buys&id=%d", big))
	if len(x) != 1 || x[0]["This"] != 501.0 || x[0]["Others"] != 499.0 || x[0]["Over"] != 500.0 || x[0]["Waits"] != true {
		t.Fatal(x)
	}
	x = read(fmt.Sprintf("budget?resource=buys&id=%d", small))
	if len(x) != 1 || x[0]["This"] != 499.0 || x[0]["Others"] != 0.0 || x[0]["Left"] != 1.0 || x[0]["Waits"] != false {
		t.Fatal(x)
	}
	a.do("GET", "/api/envelopes/budget?resource=buys&id=99", "", 404)
	check("/api/envelopes/budget", fmt.Sprintf("/api/envelopes/budget?resource=buys&id=%d", big))
	a.token = "admin"

	// What was over already refuses only what makes it worse.
	a.do("PATCH", "/api/budgets/1", fmt.Sprintf(`{"bud_version":%v,"budget_lines":[{"bul_id":1,"bul_amount":80},{"bul_id":2}]}`, a.one("budgets/1")["bud_version"]), 200)
	book(200, "2", "1", "2026-07-03", -5)
	has(t, book(422, "2", "1", "2026-07-03", 1), "$16.00 over")
	a.do("PATCH", "/api/books/1", `{"bok_version":1,"bok_amount":59}`, 200)
	a.do("PATCH", "/api/books/1", `{"bok_version":2,"bok_amount":60}`, 422)
	a.do("PATCH", "/api/books/1", `{"bok_version":2,"bok_tem_fk":2}`, 200)
	a.do("PATCH", "/api/books/1", `{"bok_version":3,"bok_tem_fk":1}`, 422)
	// The team of an order that is approved counts through its lines.
	buy := a.one(fmt.Sprintf("buys/%d", small))
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", small), fmt.Sprintf(`{"buy_version":%v,"buy_tem_fk":2}`, buy["buy_version"]), 200)
	order2 := a.made("buys", "buy", `{"buy_name":"More","buy_status":"Approved","buy_tem_fk":1,"buy_lines":[{"byl_act_fk":3,"byl_amount":2}]}`)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", small), fmt.Sprintf(`{"buy_version":%v,"buy_tem_fk":1}`, a.one(fmt.Sprintf("buys/%d", small))["buy_version"]), 422)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", order2), fmt.Sprintf(`{"buy_version":%v,"buy_status":"Dropped"}`, a.one(fmt.Sprintf("buys/%d", order2))["buy_version"]), 200)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", small), fmt.Sprintf(`{"buy_version":%v,"buy_tem_fk":1}`, a.one(fmt.Sprintf("buys/%d", small))["buy_version"]), 200)
	// A budget that ended does not hold anything.
	a.do("PATCH", "/api/budgets/1", fmt.Sprintf(`{"bud_version":%v,"bud_live":false}`, a.one("budgets/1")["bud_version"]), 200)
	book(200, "2", "1", "2026-07-03", 1000)
	if x := read("budget"); len(x) != 1 {
		t.Fatal(x)
	}
}

func TestBudgetsOfSomeDocuments(t *testing.T) {
	a, _ := house(t, `"Stop":"bul_stop","By"`, `"Stop":"bul_stop","Holds":["buys"],"By"`)
	a.do("POST", "/api/budgets", `{"bud_name":"North","bud_tem_fk":1,"bud_from":"2026-01-01","bud_until":"2026-12-31","budget_lines":[{"bul_act_fk":2,"bul_amount":100}]}`, 200)
	a.do("POST", "/api/books", `{"bok_act_fk":2,"bok_tem_fk":1,"bok_amount":150}`, 200)
	id := a.made("buys", "buy", `{"buy_name":"Things","buy_tem_fk":1,"buy_lines":[{"byl_act_fk":2,"byl_amount":1}]}`)
	has(t, a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":1}`, id), 422), "$51.00 over the budget for Travel, North")
}

func TestSharedAmounts(t *testing.T) {
	a, _ := house(t)
	shares := func(id int) string {
		var out []string
		x := a.one(fmt.Sprintf("freights/%d", id))
		for _, z := range x["freight_lines"].([]any) {
			y := z.(map[string]any)
			out = append(out, fmt.Sprintf("%v/%v/%v", y["frl_share"], y["frl_held"], y["frl_each"]))
		}
		return fmt.Sprint(x["frt_shared"], " ", strings.Join(out, " "))
	}
	id := a.made("freights", "frt", `{"frt_amount":100,"freight_lines":[{"frl_value":10,"frl_weight":1,"frl_god_fk":1,"frl_count":6,"frl_here":8},{"frl_value":10,"frl_weight":0,"frl_god_fk":1,"frl_count":3,"frl_here":8},{"frl_value":10,"frl_weight":3,"frl_god_fk":2,"frl_count":4,"frl_here":9}]}`)
	if got := shares(id); got != "100 33.34/5.333333/29.64 33.33/2.666667/29.63 33.33/4/33.33" {
		t.Fatal(got)
	}
	a.do("PATCH", fmt.Sprintf("/api/freights/%d", id), fmt.Sprintf(`{"frt_version":%v,"frt_by":"Weight"}`, a.one(fmt.Sprintf("freights/%d", id))["frt_version"]), 200)
	if got := shares(id); !strings.HasPrefix(got, "100 25/") || !strings.Contains(got, " 0/") || !strings.Contains(got, " 75/") {
		t.Fatal(got)
	}
	a.do("PATCH", fmt.Sprintf("/api/freights/%d", id), fmt.Sprintf(`{"frt_version":%v,"frt_amount":0.02}`, a.one(fmt.Sprintf("freights/%d", id))["frt_version"]), 200)
	if got := shares(id); !strings.HasPrefix(got, "0.02 0.01/") && !strings.HasPrefix(got, "0.02 0/") {
		t.Fatal(got)
	}
	// Nothing to go by shares nothing.
	id = a.made("freights", "frt", `{"frt_amount":5,"freight_lines":[{"frl_value":0}]}`)
	if got := shares(id); got != "0 0/0/0" {
		t.Fatal(got)
	}
	r := rand.New(rand.NewPCG(5, 2))
	for range 25 {
		var lines []string
		for range 1 + r.IntN(9) {
			lines = append(lines, fmt.Sprintf(`{"frl_value":%v}`, float64(1+r.IntN(99999))/100))
		}
		amount := float64(r.IntN(999999)) / 100
		id := a.made("freights", "frt", fmt.Sprintf(`{"frt_amount":%v,"freight_lines":[%s]}`, amount, strings.Join(lines, ",")))
		if x := a.one(fmt.Sprintf("freights/%d", id)); x["frt_shared"] != amount {
			t.Fatal(amount, x["frt_shared"], lines)
		}
	}
	// The page shows the shares before anything is saved.
	has(t, a.calculated(url.Values{"_resource": {"freights"}, "frt_amount": {"9"}, "freight_lines": {""}, "freight_lines[0][frl_value]": {"1"}, "freight_lines[1][frl_value]": {"2"}}), `"frl_share":{"input":"3.00","text":"$3.00"`, `"frl_share":{"input":"6.00","text":"$6.00"`)
}
