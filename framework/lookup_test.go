package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Templates find a record by number or text, also past a million, where Go
// would print 1e+06. A condition can look at the record a row links to.
func TestTemplateLookups(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("testdata/books")); e != nil {
		t.Fatal(e)
	}
	seed := filepath.Join(dir, "seed.json")
	b, e := os.ReadFile(seed)
	if e != nil {
		t.Fatal(e)
	}
	s := strings.Replace(string(b), `"users": [`, `"users": [{"id": 1000000, "version": 1, "name": "Millie"},`, 1)
	if e = os.WriteFile(seed, []byte(s), 0o600); e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(filepath.Join(dir, "pages"), 0o755); e != nil {
		t.Fatal(e)
	}
	page := `<main id="content">{{range rows "users"}}{{with record "users" .usr_id}}[{{.usr_name}}]{{end}}{{end}}
{{with record "users" "1000000"}}text {{.usr_name}}{{end}}{{if not (record "users" "none")}} none{{end}}{{if not (record "films" 1)}} no route{{end}}
draft {{len (where (rows "order_lines") "sol_sor_fk.sor_status" "eq" "Draft")}} paid {{len (where (rows "order_lines") "sol_sor_fk.sor_status" "eq" "Paid")}}
above {{len (where (rows "order_lines") "sol_sor_fk.sor_total" "gt" 299)}} below {{len (where (rows "order_lines") "sol_sor_fk.sor_total" "lt" 299)}}</main>`
	if e = os.WriteFile(filepath.Join(dir, "pages", "lookups.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/lookups"), "[Ada][Ben][Millie]", "text Millie none no route", "draft 1 paid 0", "above 1 below 0")
}
