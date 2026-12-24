package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// TestLongLists compares a server that holds every record in memory with one
// that leaves them in PostgreSQL. Both have to give the same pages.
func TestLongLists(t *testing.T) {
	dsn := os.Getenv("BK_FAR_TEST_DATABASE")
	if dsn == "" {
		t.Skip("set BK_FAR_TEST_DATABASE to an empty database")
	}
	o := scopedOptions(dsn)
	o.Identities = append(o.Identities, bk.Identity{Role: "admin", Login: "admin", Secret: "admin", User: 1}, bk.Identity{Role: "success", Login: "success", Secret: "s2", User: 2})
	o.InitDatabase, o.KeepRows, o.DisableObservation = true, 1<<30, true
	near := open(t, o)
	near.token = "admin"
	for i := range 260 {
		// Names repeat, some have letters that sort in a special way, and some fields stay empty.
		name := []string{"Ångström", "zebra", "Zebra", "straße", "50% off_now", `back\slash`, "Écru", "  spaced"}[i%8]
		near.do("POST", "/api/contacts", fmt.Sprintf(`{"con_name":%q,"con_acc_fk":%d,"con_title":"Buyer %d","con_role":"Champion","con_email":"p%d@example.com","con_phone":"","con_usr_owner_fk":%d}`, name, i%3+1, i%7, i, i%2+1), 200)
	}
	o.InitDatabase, o.KeepRows = false, -1
	whole := map[string]bool{}
	o.WholeReads = func(route, who string) { whole[route] = true }
	far := open(t, o)
	far.token = "admin"
	noise := regexp.MustCompile(`(nonce|csrf|trace)[^ >]*|data-revision="[^"]*"`)
	// A role may not open every page. Then both servers have to refuse it.
	seen := 0
	fetch := func(a *suite, path string) string {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Authorization", "Bearer "+a.token)
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code >= 500 {
			t.Errorf("%s as %s returned %d: %.300s", path, a.token, w.Code, w.Body.String())
		} else if w.Code == 200 {
			seen++
		}
		return fmt.Sprint(w.Code, " ", w.Body.String())
	}
	same := func(path string) {
		t.Helper()
		for _, who := range []string{"admin", "r1", "r2", "leader", "s2"} {
			near.token, far.token = who, who
			x, y := noise.ReplaceAllString(fetch(near, path), ""), noise.ReplaceAllString(fetch(far, path), "")
			if x != y {
				i := 0
				for i < min(len(x), len(y)) && x[i] == y[i] {
					i++
				}
				t.Errorf("%s as %s differs at %d\nmemory     %.200s\nPostgreSQL %.200s", path, who, i, x[max(0, i-80):], y[max(0, i-80):])
			}
		}
		near.token, far.token = "admin", "admin"
	}
	pages := func() {
		t.Helper()
		for _, path := range []string{
			"/app/contacts", "/app/contacts?page=2", "/app/contacts?page=99", "/app/contacts?q=zebra", "/app/contacts?q=ANGSTROM", "/app/contacts?q=%C3%A5ng", "/app/contacts?q=50%25", "/app/contacts?q=off_", "/app/contacts?q=k%5Cs", "/app/contacts?q=northwind", "/app/contacts?q=qqzx",
			"/app/contacts?sort=con_name", "/app/contacts?sort=-con_name", "/app/contacts?sort=con_acc_fk,-con_name", "/app/contacts?sort=-con_usr_owner_fk", "/app/contacts?con_acc_fk=2", "/app/contacts?where=1~con_name:has:zebra&where=1~con_acc_fk:eq:2", "/app/contacts?where=1~con_name:has:zebra&where=1~con_title:eq:Buyer+3&where=2~con_acc_fk:eq:1&where=2~con_phone:missing&where=con_usr_owner_fk:eq:2&q=e&sort=-con_name", "/app/contacts?where=1~con_acc_fk.acc_name:eq:Northwind&where=1~con_title:not:Buyer+1", "/app/contacts?con_acc_fk=2&sort=-con_title&page=2",
			"/app/accounts", "/app/accounts/1", "/app/accounts/1?tab=related", "/app/accounts/2", "/app/contacts/201",
			"/app/opportunities", "/app/opportunities?scope=open", "/app/opportunities?scope=risk&sort=-opp_amount", "/app/opportunities?sort=opp_closeDate", "/app/opportunities?sort=-opp_nextStepDate", "/app/opportunities/100",
			"/app/tasks", "/app/tasks?scope=open", "/app/tasks?scope=today", "/app/tasks?sort=-tsk_dueDate", "/app/today", "/app/",
			"/api/contacts?limit=7", "/api/contacts?limit=7&after=210", "/api/commands?q=zebra", "/api/commands?q=str", "/api/commands?q=slash", "/api/reports/pipeline",
		} {
			same(path)
		}
	}
	pages()
	var made struct {
		ID int `json:"con_id"`
	}
	if e := json.Unmarshal([]byte(near.do("POST", "/api/contacts", `{"con_name":"Someone","con_acc_fk":1,"con_title":"Buyer","con_role":"Champion","con_email":"s@example.com","con_phone":"","con_usr_owner_fk":1}`, 200)), &made); e != nil {
		t.Fatal(e)
	}
	someone := fmt.Sprintf("/api/contacts/%d", made.ID)
	// What one server saves, the other one shows.
	far.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 200)
	far.do("PATCH", someone, `{"con_version":1,"con_name":"Zebra crossing","con_acc_fk":3}`, 200)
	pages()
	near.do("PATCH", someone, `{"con_version":2,"con_name":"zebra finch","con_acc_fk":2}`, 200)
	near.do("PATCH", "/api/accounts/2", `{"acc_version":1,"acc_name":"Zebra works"}`, 200)
	pages()
	far.do("PATCH", someone, `{"con_version":2,"con_name":"late"}`, 409)
	if text := far.get("/app/contacts?q=finch"); !strings.Contains(text, "zebra finch") {
		t.Fatalf("a change of another server is missing: %.600s", text)
	}
	if seen < 400 {
		t.Fatalf("only %d pages opened", seen)
	}
	t.Log(seen, "pages, lists read whole:", whole)
}
