package binnenkern_test

import (
	"encoding/json"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIntegrity(t *testing.T) {
	dsn := os.Getenv("BK_INTEGRITY_TEST_DATABASE")
	o := scopedOptions(dsn)
	o.InitDatabase = dsn != ""
	o.Identities = append(o.Identities, bk.Identity{Role: "admin", Login: "admin", Secret: "admin", User: 1}, bk.Identity{Role: "success", Login: "success", Secret: "s2", User: 2}, bk.Identity{Role: "success", Login: "other", Secret: "s3", User: 3})
	a := open(t, o)
	a.token = "admin"
	a.do("PATCH", "/api/accounts/1", `{"acc_version":1,"acc_usr_success_fk":2}`, 200)
	a.token = "r1"
	focused := a.do("POST", "/mcp?focus=opportunities", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`, 200)
	has(t, focused, "act_win_deal", "help_goal", "capabilities")
	if strings.Contains(focused, "act_complete_task") || strings.Contains(focused, "update_opportunities") {
		t.Fatal("wrong discovery focus")
	}
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 200)
	has(t, a.get("/app/tasks/301"), "On hold")
	if strings.Contains(a.get("/app/tasks/301"), "complete task") {
		t.Fatal("held record offered completion")
	}
	has(t, a.get("/api/capabilities?resource=tasks&id=301"), "On hold")
	a.do("POST", "/api/actions/complete_task", `{"id":301,"version":1}`, 409)
	has(t, a.get("/api/tasks/301"), `"tsk_done":false`, `"tsk_version":1`)
	has(t, a.get("/help?mode=goal&q=mark+this+deal+as+lost"), "Ask an editor")
	has(t, a.rpc("tools/call", `{"name":"help_goal","arguments":{"query":"lost","previous":"How do I close a deal?"}}`), "Record a lost deal")
	has(t, a.get("/help?mode=goal&q=what+deals+need+a+next+step"), `"matches"`)
	a.token = "s3"
	a.do("GET", "/api/tasks/311", "", 404)
	if strings.Contains(a.get("/app/tasks?queue=1"), "Schedule customer onboarding") {
		t.Fatal("assignment visible to unrelated staff")
	}
	a.token = "s2"
	has(t, a.get("/api/tasks/311"), `"tsk_usr_success_fk":2`)
	has(t, a.get("/app/tasks?queue=1"), "Schedule customer onboarding", "accept handoff")
	a.token = "admin"
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_stage":"proposal"}`, 200)
	a.token = "s2"
	a.do("POST", "/api/actions/accept_handoff", `{"id":311,"version":1,"tsk_usr_success_fk":2}`, 409)
	has(t, a.get("/api/tasks/311"), `"tsk_handoff":"pending"`, `"tsk_version":1`)
	a.token = "admin"
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":3,"opp_stage":"closedWon"}`, 200)
	a.token = "s2"
	a.do("POST", "/api/actions/accept_handoff", `{"id":311,"version":1,"tsk_usr_success_fk":2}`, 200)
	has(t, a.get("/api/tasks/311"), `"tsk_usr_owner_fk":2`)
	b := open(t, bk.Options{Dir: "../apps/dispatch", DatabaseURL: dsn, InitDatabase: dsn != ""})
	b.do("POST", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200)
	b.do("POST", "/api/actions/start", `{"id":401,"version":2}`, 200)
	b.do("POST", "/api/actions/finish", `{"id":401,"version":3,"ord_note":"Repair complete"}`, 200)
	has(t, b.do("PATCH", "/api/orders/401", `{"ord_alert":true,"ord_version":4}`, 422), "ord_alert")
	b.do("POST", "/actions/orders/401", "ord_alert=true&ord_version=4", 422)
	has(t, b.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"update_orders","arguments":{"ord_id":401,"ord_alert":true,"ord_version":4}}}`, 200), `"isError":true`)
	has(t, b.get("/api/orders/401"), `"ord_status":"closed"`, `"ord_alert":false`, `"ord_version":4`)
	if dsn != "" {
		o.InitDatabase = false
		o.MaxResidentRows, o.KeepRows = 1, 20000
		if eng, err := bk.Open(o); err == nil {
			eng.Close()
			t.Fatal("budget ignored")
		} else if !strings.Contains(err.Error(), "row budget") {
			t.Fatal(err)
		}
	}
}
func TestProjectedPickerAndBindings(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"app.json", "registry.json", "seed.json"} {
		data, err := os.ReadFile("../apps/fieldwork/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "seed.json" {
			var seed map[string]any
			if err = json.Unmarshal(data, &seed); err != nil {
				t.Fatal(err)
			}
			list := seed["accounts"].([]any)
			for i := 0; i < 180; i++ {
				row := maps.Clone(list[0].(map[string]any))
				row["id"] = 50000 + i
				row["name"] = fmt.Sprintf("Demo %03d", i)
				row["owner"] = 1 + i%2
				list = append(list, row)
			}
			seed["accounts"] = list
			data, err = json.Marshal(seed)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err = os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"pages", "components", "workspace"} {
		if err := os.CopyFS(filepath.Join(dir, name), os.DirFS("../apps/fieldwork/"+name)); err != nil {
			t.Fatal(err)
		}
	}
	o := scopedOptions("")
	o.Dir = dir
	o.Identities = append(o.Identities, bk.Identity{Login: "editor", User: 1, Role: "admin", Secret: "editor"})
	a := open(t, o)
	a.token = "editor"
	page := a.get("/app/opportunities/100?tab=edit")
	has(t, page, "data-picker", "Northwind")
	if strings.Contains(page, "Demo 179") {
		t.Fatal("unbounded reference list")
	}
	lookup := func(query string) string {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://localhost/query/references", strings.NewReader("resource=opportunities&field=opp_acc_fk&q="+query))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+a.token)
		a.h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if strings.Count(lookup("Demo"), "Demo") != 25 {
		t.Fatal("lookup not bounded")
	}
	has(t, lookup("Demo+179"), "50179")
	a.token = "r1"
	has(t, lookup("Demo+178"), "50178")
	if strings.Contains(lookup("Demo+179"), "50179") {
		t.Fatal("foreign record visible")
	}
	path := filepath.Join(dir, "workspace", "record.html")
	if err := os.WriteFile(path, []byte("{{if .opp_id}}{{opp_nextStepp}}{{end}}"), 0600); err != nil {
		t.Fatal(err)
	}
	app, err := bk.Open(bk.Options{Dir: dir, CheckOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	for _, test := range app.Examples() {
		if !test.Pass && strings.Contains(test.Actual, "opp_nextStepp") {
			has(t, test.Actual, "workspace/record.html", "Check opp_nextStep")
			return
		}
	}
	t.Fatal("misspelled binding passed")
}
