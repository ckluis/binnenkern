package binnenkern_test

import (
	"os"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// A minimal app keeps document controls covered without any example's vocabulary.
func TestControlledDocuments(t *testing.T) {
	a := open(t, bk.Options{Dir: "testdata/ledger", Identities: []bk.Identity{
		{Login: "ada", User: 1, Role: "admin", Secret: "ada"},
		{Login: "ben", User: 2, Role: "admin", Secret: "ben"},
	}})
	a.token = "ada"
	tools := a.rpc("tools/list", "{}")
	for _, name := range []string{"create_entries", "update_entries", "update_requests"} {
		if strings.Contains(tools, name) {
			t.Fatal("blocked operation advertised:", name)
		}
	}
	has(t, tools, "create_requests")
	a.do("POST", "/api/requests", `{"req_name":"Desk","req_amount":120.5,"req_status":"Requested","req_usr_fk":2}`, 422)
	has(t, a.do("POST", "/api/requests", `{"req_name":"Desk","req_amount":120.5,"req_status":"Requested"}`, 200), `"req_usr_fk":1`)
	a.do("PATCH", "/api/requests/1", `{"req_amount":9,"req_version":1}`, 422)
	a.do("POST", "/api/entries", `{"ent_status":"Posted","ent_amount":1,"ent_debit":"A","ent_credit":"B","ent_date":"2026-01-01","ent_due":"2026-01-01","ent_req_fk":1}`, 422)
	a.do("POST", "/api/actions/approve_request", `{"id":1,"version":1}`, 403)
	a.token = "ben"
	has(t, a.get("/api/capabilities?resource=requests&id=1"), "approve_request")
	a.do("POST", "/api/actions/approve_request", `{"id":1,"version":1}`, 200)
	has(t, a.get("/api/entries/1"), `"ent_amount":120.5`, `"ent_debit":"Expenses"`)
	has(t, a.get("/api/reports/balances"), `"Net":120.50`, `"Net":-120.50`)
}

func TestLifecycleDefinitions(t *testing.T) {
	for _, bad := range [][2]string{
		{`"Creator": "req_usr_fk"`, `"Creator": "req_name"`},
		{`"req_amount",
        "req_name"`, `"req_missing"`},
		{`"NetBy": [
            "ent_debit",
            "ent_credit"`, `"NetBy": [
            "ent_debit",
            "ent_debit"`},
	} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS("testdata/ledger")); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(dir + "/app.json")
		if err != nil {
			t.Fatal(err)
		}
		changed := strings.Replace(string(raw), bad[0], bad[1], 1)
		if changed == string(raw) {
			t.Fatal("fixture no longer contains", bad[0])
		}
		if err = os.WriteFile(dir+"/app.json", []byte(changed), 0600); err != nil {
			t.Fatal(err)
		}
		if a, err := bk.Open(bk.Options{Dir: dir}); err == nil {
			a.Close()
			t.Fatal("accepted", bad[1])
		}
	}
}
