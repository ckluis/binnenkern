package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// bank is a small app with bank accounts, statement lines and entries of the
// books that a line can be tied to.
func bank(t testing.TB, change func(string) string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name, "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", ""), field("usr_code", "string", `,"optional":true`)),
		table("banks", "bank_bnk", "bnk", field("bnk_name", "string", ""), field("bnk_balance", "number", `,"unit":"USD","signed":true,"formula":"sum(bkl_amount)"`)),
		table("bank_lines", "bank_line_bkl", "bkl", field("bkl_bnk_fk", "integer", ""), field("bkl_status", "string", `,"enum":["Open","Matched"],"default":"Open"`), field("bkl_date", "date", ""), field("bkl_amount", "number", `,"unit":"USD","signed":true`), field("bkl_text", "string", `,"limit":60`), field("bkl_batch", "string", `,"optional":true,"limit":80`),
			field("bkl_matched", "number", `,"unit":"USD","signed":true,"formula":"sum(ent_amount)"`)),
		table("entries", "entry_ent", "ent", field("ent_name", "string", ""), field("ent_code", "string", `,"optional":true`), field("ent_date", "date", ""), field("ent_amount", "number", `,"unit":"USD","signed":true`), field("ent_bnk_booked_fk", "integer", ""), field("ent_bkl_fk", "integer", `,"optional":true`)),
		table("people", "person_per", "per", field("per_name", "string", ""), field("per_email", "string", `,"optional":true,"unique":true`), field("per_kind", "string", `,"enum":["goodFriend","other"],"default":"other"`), field("per_vip", "boolean", `,"default":false`), field("per_usr_fk", "integer", `,"optional":true`)),
	}, ",") + "]"
	app := `{"name":"Bank","home":"/banks","IdentityResource":"users","DefaultUser":1,
	"Views":{"bank_lines":{"open":[{"Field":"bkl_status","Op":"eq","Values":["Open"]}]},"entries":{"free":[{"Field":"ent_bkl_fk","Op":"missing"}]}},
	"Presentation":{"bank_lines":{"Title":"bkl_text","State":"bkl_status"}},
	"Lifecycles":{"bkl_status":{"Resource":"bank_lines","Allowed":{"":["Open"],"Open":["Matched"],"Matched":["Open"]},"Via":{"Matched":"match","Open":"unmatch"},"ActionOnly":true}},
	"Actions":{
		"match":{"Description":"Tie the entries behind a bank line to it.","Resource":"bank_lines","Batch":true,"Require":{"bkl_status":"Open"},"Set":{"bkl_status":"Matched"},"Attach":{"Each":"entries","Link":"ent_bkl_fk","Scope":"free","Match":{"ent_bnk_booked_fk":"$bkl_bnk_fk"},"Amount":"ent_amount","Equals":"bkl_amount","Suggest":"bank"}},
		"unmatch":{"Description":"Take a match apart.","Resource":"bank_lines","Require":{"bkl_status":"Matched"},"Set":{"bkl_status":"Open"},"Attach":{"Each":"entries","Link":"ent_bkl_fk","Detach":true}}},
	"Suggestions":{"bank":{"Resource":"bank_lines","Scope":"open","Amount":"bkl_amount","Date":"bkl_date","Text":["bkl_text"],"Days":7,"From":[{"Resource":"entries","Match":{"ent_bnk_booked_fk":"$bkl_bnk_fk"},"Amount":"ent_amount","Date":"ent_date","Codes":["ent_code"],"Names":["ent_name"],"Action":"match"}]}},
	"Imports":{
		"bank_lines":{"Label":"Import a statement","Fixed":["bkl_bnk_fk"],"Fields":["bkl_date","bkl_amount","bkl_text"],"Split":["bkl_amount"],"Key":["bkl_bnk_fk","bkl_date","bkl_amount","bkl_text"],"Repeat":true,"Batch":"bkl_batch","Names":{"bkl_text":["Description","Details"],"bkl_amount":["Amount","Betrag"],"bkl_date":["Posted","Buchungstag"],"bkl_amount+":["Credit","Paid in"],"bkl_amount-":["Debit","Paid out"]}},
		"people":{"Fields":["per_name","per_email","per_kind","per_vip","per_usr_fk"],"By":{"per_usr_fk":"usr_code"},"Key":["per_name"]}},
	"Policies":{"clerk":{"Shared":["users","banks","bank_lines","entries"],"Create":["bank_lines"],"Actions":["match","unmatch"],"Reports":[]},"desk":{"Shared":["users","banks","bank_lines"],"Actions":[],"Reports":[]}}}`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada","code":"A-1815"}],"banks":[{"id":1,"version":1,"name":"Main"},{"id":2,"version":1,"name":"Savings"}],
	"people":[{"id":1,"version":1,"name":"Grace","email":"grace@example.com","kind":"other","vip":false}],
	"entries":[{"id":1,"version":1,"name":"Harbor Foods","code":"ACH-20471","date":"2026-11-24","amount":3000,"bnk_booked_fk":1},
	{"id":2,"version":1,"name":"Rent","date":"2026-11-25","amount":-1200,"bnk_booked_fk":1},
	{"id":3,"version":1,"name":"Orbit","date":"2026-11-26","amount":500,"bnk_booked_fk":1},{"id":4,"version":1,"name":"Lumen","date":"2026-11-27","amount":500,"bnk_booked_fk":1},
	{"id":5,"version":1,"name":"Harbor Foods","date":"2026-11-24","amount":3000,"bnk_booked_fk":2}]}`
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

func file(text, more string) string {
	b, _ := json.Marshal(text)
	return `{"name":"november.csv","text":` + string(b) + more + `}`
}

// Set BK_IMPORT_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestImports(t *testing.T) {
	o := bk.Options{Dir: bank(t, nil), DatabaseURL: os.Getenv("BK_IMPORT_TEST_DATABASE")}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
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
	a.token = "clerk"

	statement := "Account 12-34;Main\n\nPosted,Description,Debit,Credit\n11/24/2026,ACH 20471 HARBOR FOODS INC,,\"3,000.00\"\n11/25/2026,Rent November,1200.00,\n11/26/2026,Card fee,2.50,\n11/26/2026,Card fee,2.50,\n11/27/2026,Transfer,,500.00\n13/45/2026,Nonsense,1,\n,,,\n"
	first := a.do("POST", "/import/bank_lines/preview", file(statement, ""), 200)
	has(t, first, `"missing":["bkl bnk"]`, `"field":"bkl_amount-","header":"Debit"`, `"field":"bkl_amount+"`)
	main := `,"fixed":{"bkl_bnk_fk":1}`
	// An amount that nobody can read is never taken for nothing.
	for _, row := range []string{"11/24/2026,Rent,about 12,", "11/24/2026,Rent,,about 12", "11/24/2026,Rent,about 12,5.00", "11/24/2026,Rent,5.00,about 12"} {
		has(t, a.do("POST", "/import/bank_lines/preview", file("Posted,Description,Debit,Credit\n11/20/2026,Tea,3.00,\n11/21/2026,Sale,,8.00\n11/22/2026,Tea,4.00,\n11/23/2026,Sale,,9.00\n"+row+"\n", main), 200), `"new":4`, `"wrong":1`, "is not an amount")
	}
	shown := a.do("POST", "/import/bank_lines/preview", file(statement, main), 200)
	has(t, shown, `"new":5`, `"wrong":1`, `"duplicate":0`, "13/45/2026 is not a date", `"order":"mdy"`, `"orderSure":true`, "-$1,200.00")
	// Two people with one address in the same file cannot both come in.
	was := a.token
	a.token = "admin"
	has(t, a.do("POST", "/import/people/preview", file("Name,Email,Kind\nLin,lin@example.com,other\nLena,lin@example.com,other\n", ""), 200), `"new":1`, `"wrong":1`)
	a.token = was
	if x := a.get("/api/bank_lines"); strings.Contains(x, "bkl_id") {
		t.Fatal("a preview saved", x)
	}
	a.token = "desk"
	a.do("POST", "/import/bank_lines", file(statement, main), 403)
	a.do("POST", "/import/people/preview", file(statement, main), 404)
	a.token = "clerk"
	a.do("POST", "/import/entries", file(statement, main), 404)
	a.do("POST", "/import/bank_lines", file(statement, `,"fixed":{"bkl_bnk_fk":9}`), 422)
	a.do("POST", "/import/bank_lines", file(statement, ""), 422)
	a.do("POST", "/import/bank_lines", file(statement, `,"fixed":{"bkl_bnk_fk":1,"bkl_status":"Matched"}`), 422)
	done := a.do("POST", "/import/bank_lines", file(statement, main), 200)
	has(t, done, `"new":5`, "november.csv", `"line":9`)
	has(t, a.do("GET", "/api/banks/1", "", 200), `"bnk_balance":2295`)
	// A longer file that overlaps adds only what is missing, also when one row
	// occurs more than once.
	longer := strings.Replace(statement, "11/27/2026,Transfer,,500.00\n", "11/26/2026,Card fee,2.50,\n11/27/2026,transfer ,,500.00\n11/28/2026,Coffee,4.00,\n", 1)
	has(t, a.do("POST", "/import/bank_lines/preview", file(longer, main), 200), `"new":2`, `"duplicate":5`)
	has(t, a.do("POST", "/import/bank_lines/preview", file(longer, `,"fixed":{"bkl_bnk_fk":2}`), 200), `"new":7`)
	has(t, a.do("POST", "/import/bank_lines", file(longer, main), 200), `"new":2`)
	a.do("POST", "/import/bank_lines", file(longer, main), 422)

	// European files: semicolons, commas in amounts, day first.
	europe := "\ufeffBuchungstag;Betrag;Details\n03.04.2026;1.234,50-;Miete\n25.04.2026;(12,00);Gebühr\n01.05.2026;EUR 7,5;Zins\n"
	has(t, a.do("POST", "/import/bank_lines/preview", file(europe, main), 200), `"order":"dmy"`, `"decimal":","`, `"bkl_date":"2026-04-03"`, "-$1,234.50", "-$12.00", "$7.50")
	// Nothing settles 03/04, so the file leaves it open and the caller decides.
	loose := "Posted,Amount,Details\n03/04/2026,\"1,234\",Loose\n"
	has(t, a.do("POST", "/import/bank_lines/preview", file(loose, main), 200), `"orderSure":false`, `"decimalSure":false`, "$1,234.00")
	has(t, a.do("POST", "/import/bank_lines/preview", file(loose, main+`,"order":"mdy"`), 200), `"bkl_date":"2026-03-04"`)
	has(t, a.do("POST", "/import/bank_lines/preview", file(loose, main+`,"order":"dmy","decimal":","`), 200), `"bkl_date":"2026-04-03"`, "1,234 is not possible here")
	has(t, a.do("POST", "/import/bank_lines/preview", file("no columns here\nat all\n", main), 422), "no columns found")
	a.do("POST", "/import/bank_lines/preview", file(statement, main+`,"columns":["bkl_status"]`), 422)

	// Suggestions say why, and only one without doubt counts as sure.
	has(t, a.do("GET", "/api/suggestions/bank/1", "", 200), `"sure":true`, "Same amount", "Harbor Foods is in the text", "Same reference", `"id":1`)
	has(t, a.do("GET", "/api/suggestions/bank/2", "", 200), `"sure":true`, "Same day", `"id":2`)
	double := a.do("GET", "/api/suggestions/bank/5", "", 200)
	if strings.Contains(double, `"sure":true`) || !strings.Contains(double, `"id":3`) || !strings.Contains(double, `"id":4`) {
		t.Fatal("two entries of 500 leave a doubt", double)
	}
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"suggestions","arguments":{"name":"bank","id":1}}}`, 200), "Same amount")

	// Matching needs equal amounts and a free entry of the same bank account.
	a.do("POST", "/api/actions/match", `{"id":5,"version":1}`, 422)
	has(t, a.do("POST", "/api/actions/match", `{"id":5,"version":1,"entries":[1]}`, 422), "add up to 3000.00")
	a.do("POST", "/api/actions/match", `{"id":5,"version":1,"entries":[]}`, 422)
	for _, list := range []string{"[1,1]", "[0]", "[-1]", "[1.5]", `["1"]`, "{}"} {
		has(t, a.do("POST", "/api/actions/match", `{"id":5,"version":1,"entries":`+list+`}`, 422), "invalid entries")
	}
	a.do("POST", "/api/actions/match", `{"id":1,"version":1,"entries":[5]}`, 422)
	has(t, a.do("POST", "/api/actions/match/preview", `{"id":5,"version":1,"entries":[4]}`, 200), `"problem":""`)
	has(t, a.do("POST", "/api/actions/match", `{"id":5,"version":1,"entries":[4]}`, 200), `"bkl_status":"Matched"`)
	has(t, a.do("GET", "/api/entries/4", "", 200), `"ent_bkl_fk":5`)
	has(t, a.do("GET", "/api/bank_lines/5", "", 200), `"bkl_matched":500`)
	run := a.do("POST", "/api/actions/match/each", `{"rows":[{"id":1,"version":1},{"id":2,"version":1},{"id":3,"version":1}]}`, 200)
	has(t, run, `"failed":[{"id":3`, "leaves no doubt")
	a.do("POST", "/api/actions/match", `{"id":1,"version":2,"entries":[1]}`, 409)
	a.token = "admin"
	a.do("PATCH", "/api/entries/3", `{"ent_version":1,"ent_bkl_fk":3}`, 422)
	a.do("POST", "/api/entries", `{"ent_name":"X","ent_date":"2026-11-24","ent_amount":1,"ent_bnk_booked_fk":1,"ent_bkl_fk":3}`, 422)
	a.token = "clerk"

	// An import can be taken back until work starts on one of its rows.
	batches := map[int]string{}
	for id, count := range map[int]int{1: 5, 7: 2} {
		var x map[string]any
		json.Unmarshal([]byte(a.get(fmt.Sprintf("/api/bank_lines/%d", id))), &x)
		batches[count], _ = x["bkl_batch"].(string)
	}
	undo := func(n, status int) string {
		body, _ := json.Marshal(map[string]string{"batch": batches[n]})
		return a.do("POST", "/import/bank_lines/undo", string(body), status)
	}
	has(t, undo(5, 422), "3 of the 5 rows are in use")
	has(t, undo(2, 200), `"removed":2`)
	has(t, a.do("GET", "/api/banks/1", "", 200), `"bnk_balance":2295`)
	line := a.do("GET", "/api/bank_lines/5", "", 200)
	var x map[string]any
	json.Unmarshal([]byte(line), &x)
	has(t, a.do("POST", "/api/actions/unmatch", fmt.Sprintf(`{"id":5,"version":%v}`, x["bkl_version"]), 200), `"bkl_status":"Open"`)
	has(t, a.do("GET", "/api/entries/4", "", 200), `"ent_bkl_fk":null`)
	// A number is never used twice, even after an undo.
	has(t, a.do("POST", "/import/bank_lines", file(longer, main), 200), `"first":8`)

	// Choices, links, yes and no, and a value that has to be unique.
	a.token = "admin"
	people := "Name,Email,Kind,VIP,Usr\nAlan,alan@example.com,Good friend,yes,Ada\nEdsger,GRACE,other,maybe,Ada\nBarbara,grace@example.com,other,no,a-1815\nGrace,new@example.com,other,no,\nAlan,again@example.com,other,no,\nTony,,enemy,no,Nobody\n"
	seen := a.do("POST", "/import/people/preview", file(people, ""), 200)
	has(t, seen, `"new":1`, `"duplicate":1`, `"wrong":4`, "use Yes or No", " is already used by another", "occurs twice", "enemy is not one of the choices")
	a.do("POST", "/import/people", file(people, ""), 200)
	has(t, a.do("GET", "/api/people/2", "", 200), `"per_kind":"goodFriend"`, `"per_vip":true`, `"per_usr_fk":1`)
	a = open(t, o)
	a.token = "clerk"
	has(t, a.do("GET", "/api/banks/1", "", 200), `"bnk_balance":2288.5`)
}

func TestLargeImport(t *testing.T) {
	a := open(t, bk.Options{Dir: bank(t, nil)})
	var b strings.Builder
	b.WriteString("Posted,Amount,Details\n")
	for i := range 5000 {
		fmt.Fprintf(&b, "2026-11-%02d,%d.%02d,Payment number %d\n", i%28+1, i, i%100, i)
	}
	started := time.Now()
	has(t, a.do("POST", "/import/bank_lines", file(b.String(), `,"fixed":{"bkl_bnk_fk":1}`), 200), `"new":5000`)
	if took := time.Since(started); took > 20*time.Second {
		t.Fatal("5000 rows took", took)
	} else {
		t.Log("5000 rows took", took)
	}
	b.WriteString("2026-11-01,1,one more\n")
	has(t, a.do("POST", "/import/bank_lines", file(b.String(), `,"fixed":{"bkl_bnk_fk":1}`), 422), "at most 5000")
}

func TestImportSettings(t *testing.T) {
	for _, swap := range [][2]string{
		{`"Fields":["bkl_date"`, `"Fields":["bkl_version"`}, {`"Key":["per_name"]`, `"Key":["per_id"]`}, {`"per_usr_fk":"usr_code"`, `"per_usr_fk":"usr_none"`}, {`"per_usr_fk":"usr_code"`, `"per_kind":"usr_code"`}, {`"Split":["bkl_amount"]`, `"Split":["bkl_text"]`}, {`"Batch":"bkl_batch"`, `"Batch":"bkl_text"`},
		{`"Link":"ent_bkl_fk","Scope"`, `"Link":"ent_bnk_booked_fk","Scope"`}, {`"Equals":"bkl_amount"`, `"Equals":"bkl_text"`}, {`"Suggest":"bank"`, `"Suggest":"other"`},
		{`"Codes":["ent_code"]`, `"Codes":["ent_amount"]`}, {`"Action":"match"}`, `"Action":"nothing"}`},
	} {
		dir := bank(t, func(app string) string {
			if !strings.Contains(app, swap[0]) {
				t.Fatal("no", swap[0])
			}
			return strings.Replace(app, swap[0], swap[1], 1)
		})
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			x.Close()
			t.Error("accepted", swap[1])
		}
	}
}

// Whoever may only see their own records cannot import one for somebody else.
func TestImportStaysInSight(t *testing.T) {
	dir := bank(t, func(app string) string {
		return strings.Replace(app, `"Policies":{`, `"Policies":{"agent":{"Shared":["users"],"Owner":{"people":"per_usr_fk"},"Create":["people"],"Actions":[],"Reports":[]},`, 1)
	})
	seed, e := os.ReadFile(filepath.Join(dir, "seed.json"))
	if e != nil {
		t.Fatal(e)
	}
	seed = []byte(strings.Replace(string(seed), `{"id":1,"version":1,"name":"Ada","code":"A-1815"}`, `{"id":1,"version":1,"name":"Ada","code":"A-1815"},{"id":2,"version":1,"name":"Bo"}`, 1))
	if e = os.WriteFile(filepath.Join(dir, "seed.json"), seed, 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "agent", User: 1, Role: "agent", Secret: "agent"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	a.token = "agent"
	a.do("POST", "/import/people", file("Name,Usr\nAlan,Ada\nEdsger,Bo\n", ""), 403)
	a.token = "admin"
	if s := a.get("/api/people"); strings.Contains(s, "Alan") || strings.Contains(s, "Edsger") {
		t.Fatal("a part of a refused import was saved:", s)
	}
	a.token = "agent"
	has(t, a.do("POST", "/import/people", file("Name,Usr\nAlan,Ada\n", ""), 200), `"new":1`)
}
