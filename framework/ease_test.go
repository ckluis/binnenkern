package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const easePolicies = `"Policies":{"seller"`

func easeHouse() []string {
	return []string{
		`"Pages":["buys"],"Edit":["buys"],"Create":["buys"],`, `"Pages":["buys"],`,
		easePolicies, `"Lifecycles":{"buy_status":{"Resource":"buys","Allowed":{"":["Asked"],"Asked":["Approved"]},"Via":{"Approved":"approve"},"ActionOnly":true,"Frozen":["buy_day"]}},
		"Presentation":{"bills":{"Party":"bil_cus_fk","Page":"customers","Title":"bil_name"},"buys":{"Actions":["redate","approve"]},"customers":{"Quick":["cus_name","cus_grp_fk"]}},
		"Workflows":{"sharing":{"Resource":"freights","On":"reshare","Steps":[{"Create":{"Create":"books","Each":"freight_lines","If":"$frl_share","Values":{"bok_act_fk":1,"bok_amount":"$frl_share"}}}]}},` + easePolicies,
		`"Actions":{`, `"Actions":{"reshare":{"Description":"Share another amount.","Resource":"freights","Inputs":["frt_amount"]},
		"redate":{"Description":"Give it another day.","Resource":"buys","Inputs":["buy_day"]},"backdate":{"Description":"Date it today.","Resource":"buys","Set":{"buy_day":"$today"}},
		"settle":{"Description":"All of it is paid.","Resource":"bills","Set":{"bil_paid":"$bil_amount"}},`,
		`"name":"frt_amount","label":"amount","type":"number","description":"A field."`, `"name":"frt_amount","label":"amount","type":"number","description":"A field.","signed":true`,
		`"name":"frt_shared","label":"shared","type":"number","description":"A field."`, `"name":"frt_shared","label":"shared","type":"number","description":"A field.","signed":true`,
		`"name":"frl_share","label":"share","type":"number","description":"A field."`, `"name":"frl_share","label":"share","type":"number","description":"A field.","signed":true`,
		`"name":"frl_each","label":"each","type":"number","description":"A field."`, `"name":"frl_each","label":"each","type":"number","description":"A field.","signed":true`,
		`"name":"god_name","label":"name","type":"string"`, `"name":"god_name","label":"name","limit":12,"unique":true,"type":"string"`,
		`"name":"bil_name","label":"name","type":"string"`, `"name":"bil_name","label":"number","within":["bil_cus_fk"],"type":"string"`,
	}
}

// An amount that changes is shared before the action books the parts, also
// when it takes something off.
func TestSharesAreBooked(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	id := a.made("freights", "frt", `{"frt_amount":0,"freight_lines":[{"frl_value":1},{"frl_value":1},{"frl_value":1}]}`)
	for _, amount := range []string{"100", "-100", "0.02"} {
		before := len(a.list("books"))
		a.do("POST", "/api/actions/reshare", fmt.Sprintf(`{"id":%d,"version":%v,"frt_amount":%s}`, id, a.one(fmt.Sprintf("freights/%d", id))["frt_version"], amount), 200)
		got := []string{}
		for _, x := range a.list("books")[before:] {
			got = append(got, fmt.Sprint(x["bok_amount"]))
		}
		want := map[string]string{"100": "33.34 33.33 33.33", "-100": "-33.34 -33.33 -33.33", "0.02": "0.01 0.01"}[amount]
		if strings.Join(got, " ") != want {
			t.Fatal(amount, got)
		}
	}
}

// What is fixed changes only through an action that asks for it.
func TestFrozenFieldOfAnAction(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	id := a.made("buys", "buy", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`)
	act := func(name, more string, status int) string {
		t.Helper()
		return a.do("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, a.one(fmt.Sprintf("buys/%d", id))["buy_version"], more), status)
	}
	has(t, act("backdate", "", 422), "fixed after creation")
	act("redate", `,"buy_day":"2026-07-04"`, 200)
	if day := a.one(fmt.Sprintf("buys/%d", id))["buy_day"]; day != "2026-07-04" {
		t.Fatal(day)
	}
	act("approve", "", 200)
	has(t, act("approve", "", 409), "Not possible while status is Approved.")
}

// Errors say what is wrong with a value, and who has it already.
func TestErrorsInWords(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	bill := func(more string, status int) string {
		t.Helper()
		return a.do("POST", "/api/bills", `{"bil_name":"A-1","bil_cus_fk":1,"bil_amount":5`+more+`}`, status)
	}
	for more, want := range map[string]string{
		`,"bil_amount":"x"`:    "invalid bil_amount: must be a number",
		`,"bil_amount":-1`:     "invalid bil_amount: cannot be below zero",
		`,"bil_out":"Up"`:      "invalid bil_out: must be one of In, Out",
		`,"bil_day":"someday"`: "invalid bil_day: must be a day such as 2026-12-31",
		`,"bil_name":" "`:      "invalid bil_name: cannot be empty",
	} {
		has(t, bill(more, 422), want)
	}
	has(t, a.do("POST", "/api/goods", `{"god_name":"A name that is too long"}`, 422), "can have 12 characters at most")
	bill("", 200)
	has(t, bill("", 422), "number A-1 is already used by another", "of this cus")
	has(t, a.do("POST", "/api/goods", `{"god_name":"Saw"}`, 422), "name Saw is already used by another")
}

// A copied value is the one from before the action.
func TestActionCopiesAValue(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	id := a.made("bills", "bil", `{"bil_name":"A-1","bil_amount":12.5}`)
	a.do("POST", "/api/actions/settle", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
	if x := a.one(fmt.Sprintf("bills/%d", id)); x["bil_paid"] != 12.5 || x["bil_open"] != 0.0 {
		t.Fatal(x)
	}
}

// The command menu finds documents by who they are about, on the page the
// caller has for them.
func TestDocumentsOfAParty(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	for i := range 5 {
		a.made("bills", "bil", fmt.Sprintf(`{"bil_name":"X-%d","bil_cus_fk":2,"bil_amount":5}`, i))
	}
	a.made("bills", "bil", `{"bil_name":"Y","bil_cus_fk":3,"bil_amount":5}`)
	found := a.get("/api/commands?q=mill")
	has(t, found, `"X-4"`, `"X-3"`, `"X-2"`, `"party":"Mill"`, "/customers/5")
	without(t, found, `"X-1"`, `"Y"`)
	has(t, a.get("/api/commands?q=in"), `"party":"Walk in"`)
	without(t, a.get("/api/commands?q=ill"), `"party"`)
}

func TestSmallForm(t *testing.T) {
	a, _ := house(t, easeHouse()...)
	ask := func(status int, body string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/query/quick", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	form := ask(200, `resource=customers&name=A"B&parent=bil_grp_fk&value=1`)
	has(t, form, `action="/actions/customers"`, `value="A&#34;B"`, `<option value="1"  selected>Dealers`, `data-title="cus_name"`)
	has(t, ask(200, `resource=customers&parent=bil_grp_fk&value=99`), `<option value="1"  >Dealers`)
	// No small form was described for goods, and this role adds no customers.
	ask(404, "resource=goods")
	a.token = "seller"
	ask(404, "resource=customers")
}

func TestEaseDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Party":"bil_cus_fk"`, `"Party":"bil_name"`, "invalid or protected party bil_name of bills"},
		{`"Party":"bil_cus_fk"`, `"Party":"bil_cus_fk","First":["bil_gone"]`, "invalid or protected column bil_gone on bills"},
		{`"Page":"customers"`, `"Page":"nowhere"`, "no page nowhere for a record of bills"},
		{`"Actions":["redate","approve"]`, `"Actions":["settle"]`, "no action settle for buys"},
		{`"Quick":["cus_name","cus_grp_fk"]`, `"Quick":["cus_grp_fk"]`, "the small form of customers does not ask for cus_name"},
		{`"Quick":["cus_name","cus_grp_fk"]`, `"Quick":["cus_name","cus_id"]`, "invalid or protected field cus_id in the small form"},
		{`"customers":{"Quick":["cus_name","cus_grp_fk"]}`, `"sales":{"Quick":["sal_cus_fk"]}`, "a record of sales cannot be added with a small form"},
		{`"bil_paid":"$bil_amount"`, `"bil_paid":"$bil_name"`, "invalid action value bil_paid"},
	} {
		change := easeHouse()
		done := false
		for i := 1; i < len(change); i += 2 {
			if strings.Contains(change[i], x[0]) {
				change[i], done = strings.Replace(change[i], x[0], x[1], 1), true
			}
		}
		if !done {
			t.Fatal("nothing to change:", x[0])
		}
		if a, e := bk.Open(bk.Options{Dir: countingHouse(t, change...), CheckOnly: true}); e == nil || !strings.Contains(e.Error(), x[2]) {
			if e == nil {
				a.Close()
			}
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Help belongs to the application when it has a page for it.
func TestHelpPage(t *testing.T) {
	dir := countingHouse(t, append(easeHouse(), `"Analyses":{"sales"`, `"Topics":[{"Title":"Approve a purchase","Terms":["say yes to buying"],"Tool":"act_approve","Link":"/buys?mine=yes","Answer":"Open it and choose Approve."},
		{"Title":"Close a month","Terms":["month end"],"Link":"/buys","Answer":"Look at the buys first."},{"Title":"Who is who","Terms":["customers list"],"Link":"/customers","Answer":"See the customers."}],"Analyses":{"sales"`)...)
	os.MkdirAll(filepath.Join(dir, "pages/help"), 0o700)
	os.WriteFile(filepath.Join(dir, "pages/help/index.html"), []byte(`<main>{{range answers (query "q")}}{{if .first}}#{{end}}[{{.title}}|{{.href}}|{{.kind}}]{{end}}</main>`), 0o600)
	o := bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json"), HoldSchedules: true}
	for i, role := range []string{"admin", "seller", "clerk"} {
		o.Identities = append(o.Identities, bk.Identity{Login: role, User: i + 1, Role: role, Secret: role})
	}
	a := open(t, o)
	page := func(role, q string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost/help?q="+q, nil)
		r.Header.Set("Authorization", "Bearer "+role)
		r.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	for _, q := range []string{"approving+purchases", "how+do+I+approve+the+purchase", "yes+buying"} {
		has(t, page("clerk", q), "[Approve a purchase|/buys?mine=yes|do]")
	}
	has(t, page("clerk", "close+the+month"), "[Close a month|/buys|do]")
	without(t, page("clerk", "customers+list"), "Who is who")
	has(t, page("seller", "customers+list"), "Who is who")
	// A role reads only about what it may do and where it may go.
	all := page("seller", "")
	has(t, all, "Who is who")
	without(t, all, "Approve", "Close a month", "/buys")
	has(t, page("clerk", ""), "#")
	without(t, page("clerk", "xylophone"), "[")
	// Programs still get the answer as data.
	r := httptest.NewRequest("GET", "http://localhost/help?q=approve", nil)
	r.Header.Set("Authorization", "Bearer clerk")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	has(t, w.Body.String(), `"operations"`)
}

func (a *suite) list(route string) []map[string]any {
	a.t.Helper()
	text := a.get("/api/" + route + "?limit=500")
	var rows []map[string]any
	if json.Unmarshal([]byte(text), &rows) == nil {
		return rows
	}
	var page struct{ Rows []map[string]any }
	if e := json.Unmarshal([]byte(text), &page); e != nil {
		a.t.Fatal(e)
	}
	return page.Rows
}
