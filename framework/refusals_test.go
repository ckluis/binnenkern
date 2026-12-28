package binnenkern_test

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// The tests in this file ask for what has to be refused. Each of them failed to
// exist when refusals in the framework were switched off one by one.

// altered copies an application with some words replaced. Changes come in pairs.
func altered(t testing.TB, from string, change ...string) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS(from)); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < len(change); i += 2 {
		found := false
		for _, name := range []string{"app.json", "registry.json"} {
			at := filepath.Join(dir, name)
			raw, e := os.ReadFile(at)
			if e != nil {
				t.Fatal(e)
			}
			if text := string(raw); strings.Contains(text, change[i]) {
				found = true
				if e = os.WriteFile(at, []byte(strings.Replace(text, change[i], change[i+1], 1)), 0o600); e != nil {
					t.Fatal(e)
				}
			}
		}
		if !found {
			t.Fatal("nothing to change:", change[i])
		}
	}
	return dir
}

// A draft belongs to whoever made it: its own fields and its lines.
func TestDraftOfSomebodyElse(t *testing.T) {
	a := open(t, bk.Options{Dir: altered(t, "testdata/books",
		`"ActionOnly": true,
      "Editable": [
        "Draft"
      ],`, `"ActionOnly": true, "Creator": "sor_usr_fk",
      "Editable": [
        "Draft"
      ],`,
		`"name": "sor_usr_fk",`, `"name": "sor_usr_fk", "managed": true,`),
		File: filepath.Join(t.TempDir(), "state.json"),
		Identities: []bk.Identity{
			{Login: "ada", User: 1, Role: "admin", Secret: "ada"},
			{Login: "ben", User: 2, Role: "admin", Secret: "ben"},
		}})
	a.token = "ben"
	made := a.do("POST", "/api/orders", `{"sor_name":"Racks","order_lines":[{"sol_prd_fk":1}]}`, 200)
	has(t, made, `"sor_usr_fk":2`)
	id := a.list("orders")[len(a.list("orders"))-1]["sor_id"]
	at := fmt.Sprintf("/api/orders/%v", id)
	a.token = "ada"
	has(t, a.do("PATCH", at, `{"sor_version":1,"sor_name":"Mine"}`, 422), "only the person who created this record")
	a.do("PATCH", at, `{"sor_version":1,"order_lines":[{"sol_prd_fk":2}]}`, 422)
	a.token = "ben"
	has(t, a.get(at), `"sor_name":"Racks"`, `"sol_prd_fk":1`)
	a.do("PATCH", at, `{"sor_version":1,"sor_name":"Shelves","order_lines":[{"sol_prd_fk":2}]}`, 200)
}

// Changes in bulk are stored together or not at all, and only on what the
// sender saw.
func TestBatchIsAllOrNothing(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "state.json")})
	good := `{"route":"opportunities","id":100,"values":{"opp_version":1,"opp_nextStep":"Call"}}`
	for _, x := range []struct {
		body string
		code int
		says string
	}{
		{`{"revision":2,"changes":[` + good + `]}`, 409, ""},
		{`{"changes":[` + good + `]}`, 409, ""},
		{`{"revision":1,"changes":[]}`, 422, "1 to 500"},
		{`{"revision":1}`, 422, "1 to 500"},
		{`{"revision":1,"changes":[` + strings.Repeat(good+",", 500) + good + `]}`, 422, "1 to 500"},
		{`{"revision":1,"changes":[` + good + `,{"route":"nothing","id":1,"values":{}}]}`, 404, ""},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":100.5,"values":{"opp_version":2}}]}`, 422, "integer id"},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":-1,"values":{"opp_version":2}}]}`, 422, "integer id"},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":"100","values":{"opp_version":2}}]}`, 422, "integer id"},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":987,"note":"Hello"}]}`, 422, "invalid note"},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":100,"note":"` + strings.Repeat("x", 16001) + `"}]}`, 422, "invalid note"},
		{`{"revision":1,"changes":[` + good + `,{"route":"opportunities","id":100}]}`, 422, "missing values"},
	} {
		if got := a.do("POST", "/api/batch", x.body, x.code); !strings.Contains(got, x.says) {
			t.Errorf("%.120s: %s", x.body, got)
		}
	}
	has(t, a.get("/api/opportunities/100"), `"opp_version":1`)
	a.do("POST", "/api/batch", `{"revision":1,"changes":[`+good+`,{"route":"opportunities","id":100,"note":"Hello"}]}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_version":2`, `"opp_nextStep":"Call"`)
}

// A command that may be sent twice is one that can be told apart. Everything else
// says so, instead of doing it a second time.
func TestKeysOfRepeatedCommands(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "state.json")})
	send := func(method, path, key, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost"+path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json")
		r.Header.Set("Idempotency-Key", key)
		r.SetBasicAuth("demo", "pass")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w
	}
	const body = `{"opp_version":1,"opp_nextStep":"Call"}`
	for _, x := range [][3]string{
		{"PATCH", "/api/opportunities/100", strings.Repeat("k", 161)},
		{"PUT", "/api/opportunities/100", "one"},
		{"DELETE", "/api/opportunities/100", "one"},
		{"POST", "/deals/100", "one"},
		{"POST", "/api/changes/ack", "one"},
	} {
		if w := send(x[0], x[1], x[2], body); w.Code != 400 || !strings.Contains(w.Body.String(), "unsupported idempotency key") {
			t.Error(x[0], x[1], len(x[2]), w.Code, w.Body)
		}
	}
	has(t, a.get("/api/opportunities/100"), `"opp_version":1`)
	key := strings.Repeat("k", 160)
	for range 2 {
		if w := send("PATCH", "/api/opportunities/100", key, body); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	has(t, a.get("/api/opportunities/100"), `"opp_version":2`)
	if w := send("PATCH", "/api/opportunities/100", key, `{"opp_version":2,"opp_nextStep":"Write"}`); w.Code < 400 {
		t.Error("the same key stands for something else", w.Code, w.Body)
	}
}

// Nobody moves a record without the right to, out of a place or into one they
// cannot see, or so that they lose sight of it.
func TestMovesKeepToWhatSomebodySees(t *testing.T) {
	o := bk.Options{Dir: doubled(t, append(append([]string{}, changing...),
		`"open":[{"Field":"ord_done","Op":"eq","Values":["false"]}]}`, `"open":[{"Field":"ord_done","Op":"eq","Values":["false"]}]},"customers":{"shops":[{"Field":"cus_kind","Op":"eq","Values":["Shop"]}]},"persons":{"near":[{"Field":"per_cus_fk","Op":"eq","Values":["1","5"]}]}`,
		`"reader":{`, `"looker":{"Pages":["customers"],"Shared":["customers","persons"]},
		"near":{"Pages":["customers"],"Shared":["customers","persons"],"Edit":["persons"],"Only":{"persons":"near"}},
		"shops":{"Pages":["customers"],"Shared":["customers","persons"],"Edit":["persons"],"Only":{"customers":"shops"}},"reader":{`)...),
		DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), HoldSchedules: true}
	for _, x := range []string{"admin", "looker", "near", "shops"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a, check := bothWays(t, o)
	shop, work := 0, 0
	for _, x := range a.list("customers") {
		if x["cus_kind"] == "Shop" {
			shop = int(x["cus_id"].(float64))
		} else {
			work = int(x["cus_id"].(float64))
		}
	}
	person := a.one("persons/1")
	if work == 0 || shop == 0 {
		t.Fatal("the customers are of one kind")
	}
	move := func(who string, id, to, code int) string {
		t.Helper()
		a.token = who
		return a.do("POST", "/api/moves/persons", fmt.Sprintf(`{"id":%d,"to":%d,"version":%v}`, id, to, person["per_version"]), code)
	}
	move("looker", 1, 5, 403)
	a.do("GET", "/api/moves/persons?id=1&to=5", "", 403)
	has(t, move("admin", 1, 0, 422), "choose another")
	move("admin", 99, 5, 404)
	move("admin", 1, 99, 404)
	move("shops", 1, work, 404)
	// Two stays out of sight for this role, so it cannot give the person away.
	move("near", 1, 2, 403)
	a.token = "admin"
	if got := a.one("persons/1"); got["per_cus_fk"] != person["per_cus_fk"] || got["per_version"] != person["per_version"] {
		t.Fatal(got)
	}
	has(t, a.do("POST", "/api/moves/persons", fmt.Sprintf(`{"id":1,"to":5,"version":%v,"along":"orders/2"}`, person["per_version"]), 422), "along is a list")
	move("near", 1, 5, 200)
	check()
}

// Two records are told apart or made into one only by who may, and only when they
// are two.
func TestMergeAsksForTwoRecords(t *testing.T) {
	o := bk.Options{Dir: doubled(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true}
	for _, x := range []string{"admin", "seller"} {
		o.Identities = append(o.Identities, bk.Identity{Login: x, User: 1, Role: x, Secret: x})
	}
	a := open(t, o)
	a.token = "seller"
	before := a.get("/api/revision")
	has(t, a.do("POST", "/api/merges/customers", `{"keep":1,"other":1,"apart":true}`, 422), "two different records")
	has(t, a.do("POST", "/api/merges/customers", `{"keep":1,"other":2,"keep_version":1,"other_version":1,"take":"cus_city"}`, 422), "take is a list")
	has(t, a.do("POST", "/api/merges/customers", `{"keep":1,"other":2,"keep_version":1,"other_version":1,"take":["cus_nothing"]}`, 422), "unknown or reserved")
	a.do("POST", "/api/merges/persons", `{"keep":1,"other":2,"apart":true}`, 403)
	a.do("POST", "/api/merges/customers", `{"keep":1,"other":99,"apart":true}`, 404)
	a.do("POST", "/api/merges/customers", `{"keep":99,"other":1,"keep_version":1,"other_version":1}`, 404)
	if got := a.get("/api/revision"); got != before {
		t.Fatal("something was stored")
	}
}

// A cell that says something else than its field takes is wrong. It is never
// read as something near it.
func TestImportReadsNoNonsense(t *testing.T) {
	o := bk.Options{Dir: bank(t, nil), DatabaseURL: os.Getenv("BK_LINES_TEST_DATABASE"), Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	a, check := bothWays(t, o)
	const main = `,"fixed":{"bkl_bnk_fk":1}`
	long := strings.Repeat("a", 61)
	for _, x := range []struct{ text, more, says string }{
		{"Posted,Amount,Details\n2026-11-01,12a,Tea\n", main, "12a is not a number"},
		{"Posted,Amount,Details\n2026-11-01,\"12,34\",Tea\n2026-11-02,1.50,Tea\n", main, "1.50 is not a number"},
		{"Posted,Amount,Details\n2026-11-01,\"1,234.5.6\",Tea\n", main, "is not a number"},
		{"Posted,Amount,Details\n2026-11-01,1.505,Tea\n", main + `,"decimal":"."`, "1.505 is not possible here"},
		{"Posted,Amount,Details\n2026-02-30,1,Tea\n", main, "2026-02-30 is not a date"},
		{"Posted,Amount,Details\n2026-11-01,1," + long + "\n", main, "longer than 60 characters"},
	} {
		if got := a.do("POST", "/import/bank_lines/preview", file(x.text, x.more+`,"columns":["bkl_date","bkl_amount","bkl_text"]`), 200); !strings.Contains(got, x.says) || !strings.Contains(got, `"wrong":1`) {
			t.Errorf("%q: %.600s", x.text, got)
		}
	}
	has(t, a.do("POST", "/import/bank_lines/preview", "{\"text\":\"Posted,Amount\\u0000,Details\\n2026-11-01,1,Tea\\n\""+main+"}", 422), "not a text file")
	has(t, a.do("POST", "/import/bank_lines/preview", file("Posted,Amount,Out,Details\n2026-11-01,1,2,Tea\n", main+`,"columns":["bkl_date","bkl_amount","bkl_amount-","bkl_text"]`), 422), "comes from one column")
	has(t, a.do("POST", "/import/bank_lines/preview", file("Posted,Amount,Amount,Details\n2026-11-01,1,2,Tea\n", main+`,"columns":["bkl_date","bkl_amount","bkl_amount","bkl_text"]`), 422), "two columns fill")
	has(t, a.do("POST", "/import/people/preview", file("Name,Usr\nKay,Nobody\n", ""), 200), "no single record called Nobody", `"wrong":1`)

	// What money in and money out come to, and with which sign. Some banks write
	// a minus in the column for money out.
	has(t, a.do("POST", "/import/bank_lines", file("Posted,Details,Debit,Credit\n2026-11-01,Tea,4.25,\n2026-11-02,Bread,-1.25,\n2026-11-03,Sale,,10.00\n2026-11-04,Back,,-2.00\n", main), 200), `"new":4`)
	for id, want := range map[int]float64{1: -4.25, 2: -1.25, 3: 10, 4: -2} {
		if got := a.one(fmt.Sprintf("bank_lines/%d", id))["bkl_amount"]; got != want {
			t.Errorf("line %d is %v and not %v", id, got, want)
		}
	}
	has(t, a.get("/api/banks/1"), `"bnk_balance":2.5`)

	// Taking back asks for an import that is there.
	a.do("POST", "/import/bank_lines/undo", `{"batch":""}`, 404)
	a.do("POST", "/import/bank_lines/undo", `{"batch":"nothing"}`, 404)
	a.do("POST", "/import/people/undo", `{"batch":""}`, 404)
	if n := len(a.list("bank_lines")); n != 4 {
		t.Error(n, "lines")
	}
	check()
}
