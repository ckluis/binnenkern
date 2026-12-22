package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// A step may clear a link, a page can pick the rows an action is sure about,
// and a link with a role in its name says nothing about the other links.
func TestTies(t *testing.T) {
	flow := func(value string) func(string) string {
		return func(app string) string {
			app = strings.Replace(app, `"Actions":{`, `"Workflows":{"unassign":{"Resource":"people","On":"unassign","Steps":[{"Set":{"per_usr_fk":`+value+`}}]}},"Actions":{"unassign":{"Description":"Take a person off the list.","Resource":"people","Set":{"per_vip":false}},`, 1)
			return strings.Replace(app, `"Fixed":["bkl_bnk_fk"]`, `"Fixed":["bkl_bnk_fk","bkl_usr_checked_fk"]`, 1)
		}
	}
	if x, e := bk.Open(bk.Options{Dir: bank(t, flow("1"))}); e == nil {
		x.Close()
		t.Error("a step tied a record to a fixed one")
	}
	dir := bank(t, flow("null"))
	path := filepath.Join(dir, "registry.json")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	link := `{"name":"%","label":"%","type":"integer","description":"A field.","optional":true}`
	model := strings.Replace(string(b), `{"name":"bkl_status"`, strings.ReplaceAll(link, "%", "bkl_usr_checked_fk")+`,{"name":"bkl_status"`, 1)
	model = strings.Replace(model, `{"name":"ent_code"`, strings.ReplaceAll(link, "%", "ent_usr_fk")+`,{"name":"ent_code"`, 1)
	page := `<p id="sure">{{range ready "match" (rows "bank_lines")}}[{{.bkl_id}}]{{end}}</p><p id="sum">{{sum 0.1 0.2 0.3}} {{difference 0.3 0.1}} {{eq (sum 0.1 0.2) 0.3}}</p>`
	if e = os.MkdirAll(filepath.Join(dir, "pages"), 0o700); e != nil {
		t.Fatal(e)
	}
	for name, text := range map[string]string{path: model, filepath.Join(dir, "pages", "banks.html"): page} {
		if e = os.WriteFile(name, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	a := open(t, bk.Options{Dir: dir})
	a.do("PATCH", "/api/people/1", `{"per_version":1,"per_usr_fk":1}`, 200)
	has(t, a.do("POST", "/api/actions/unassign", `{"id":1,"version":2}`, 200), `"per_usr_fk":null`)

	a.do("POST", "/import/bank_lines", file("Posted,Amount,Details\n2026-11-24,3000,ACH 20471 Harbor Foods\n2026-11-26,500,Transfer\n", `,"fixed":{"bkl_bnk_fk":1,"bkl_usr_checked_fk":1}`), 200)
	has(t, a.get("/banks"), `<p id="sure">[1]</p>`, `<p id="sum">0.6 0.2 true</p>`)

	a.do("POST", "/api/users", `{"usr_name":"Bo"}`, 200)
	a.do("PATCH", "/api/entries/1", `{"ent_version":1,"ent_usr_fk":2}`, 200)
	has(t, a.do("POST", "/api/actions/match", `{"id":1,"version":1}`, 200), `"bkl_status":"Matched"`)
}

// An import leaves out the fields its caller cannot see.
func TestImportHidesPrivateFields(t *testing.T) {
	dir := bank(t, func(app string) string {
		return strings.Replace(app, `"desk":{"Shared":["users"`, `"desk":{"Create":["people"],"Shared":["people","users"`, 1)
	})
	path := filepath.Join(dir, "registry.json")
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	b = []byte(strings.Replace(string(b), `{"name":"per_email",`, `{"private":true,"name":"per_email",`, 1))
	if e = os.WriteFile(path, b, 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "desk", User: 1, Role: "desk", Secret: "desk"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	csv := file("Name,Email\nAlan,grace@example.com\n", "")
	a.token = "desk"
	seen := a.do("POST", "/import/people/preview", csv, 200)
	has(t, seen, `"new":1`)
	if strings.Contains(seen, "per_email") {
		t.Fatal("the import names a private field", seen)
	}
	a.do("POST", "/import/people/preview", file("Name,Email\nAlan,x\n", `,"columns":["per_name","per_email"]`), 422)
	a.do("POST", "/import/people", csv, 200)
}
