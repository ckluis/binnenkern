package binnenkern_test

import (
	bk "github.com/ckluis/binnenkern/framework"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOneWorkspace(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	for _, p := range []string{"/app/", "/pipeline", "/opportunities", "/app/index.html"} {
		view := a.get(p)
		has(t, view, "opportunity-table", "Northwind", "Route optimization", "$185,000", `data-type="money"`, `select="selected"`, `record="selected"`, "<dialog", "/live.js", "Kanban")
		if strings.Contains(view, "ZgotmplZ") || strings.Contains(view, "workspace.js") || strings.Count(view, "data-sidebar") != 1 {
			t.Fatalf("%s: unsafe, duplicated or obsolete markup", p)
		}
	}
	a.do("GET", "/app/workspace.js", "", 404)
	for _, tc := range []struct{ url, text string }{
		{"/opportunities?mode=board", "opportunity-card"}, {"/app/?mode=board", "draggable="},
		{"/today", "My follow-ups"}, {"/forecast", "Weighted forecast"}, {"/tasks", "Send revised proposal"}, {"/accounts", "Northwind"}, {"/contacts", "Elena Brooks"},
		{"/accounts/1", "Fleet telemetry"}, {"/contacts/201", "Northwind"}, {"/tasks/301", "Route optimization"},
		{"/opportunities/100", "Elena Brooks"}, {"/opportunities/100?tab=activity", "Midwest"}, {"/opportunities/100?tab=related", "Send revised proposal"},
		{"/guide?q=phase", "Sales stage"}, {"/guide?review=yes", "No feedback"}, {"/search?q=Northwind", "Fleet telemetry"},
		{"/accounts/1?tab=edit", "acc_name"}, {"/contacts/201?tab=edit", "con_role"}, {"/tasks/301?tab=edit", "tsk_done"}, {"/opportunities/100?tab=edit", "opp_stage"},
		{"/create?resource=opportunities", "opp_name"}, {"/create?resource=tasks", "tsk_opp_fk"}, {"/create?resource=contacts", "con_email"}, {"/create?resource=accounts", "acc_segment"},
	} {
		html := a.get(tc.url)
		has(t, html, tc.text)
		if strings.Contains(html, "ZgotmplZ") || strings.Contains(html, "<no value>") {
			t.Errorf("%s: template defect", tc.url)
		}
	}
	for _, mode := range []string{"list", "board"} {
		filtered := a.get("/opportunities?opp_stage=proposal&mode=" + mode)
		has(t, filtered, "Route optimization")
		if strings.Contains(filtered, "Cold storage retrofit") {
			t.Fatal("stage filter bypassed")
		}
	}
}
func TestFieldworkNativeActions(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	a.do("POST", "/actions/opportunities/100", "opp_stage=closedWon&opp_version=1", 303)
	has(t, a.get("/opportunities?mode=board&opp_stage=closedWon"), "Route optimization")
	has(t, a.get("/opportunities/100"), "Schedule customer onboarding")
	has(t, a.get("/forecast"), "$369,000")
	a.do("POST", "/actions/opportunities/100", "opp_version=1&opp_stage=proposal", 409)
	a.do("POST", "/actions/opportunities/100", "_action=note&_type=Call&_text=Call+with+buyer", 303)
	has(t, a.get("/accounts/1?tab=activity"), "Call with buyer")
	a.do("POST", "/actions/accounts", "acc_name=Example&acc_city=London&acc_industry=Retail&acc_segment=Enterprise&acc_usr_owner_fk=2", 303)
	has(t, a.get("/accounts"), "Example")
	a.do("POST", "/actions/opportunities", "_action=bulk&_rows=100:2&_rows=101:1&opp_usr_owner_fk=4", 303)
	has(t, a.get("/opportunities?opp_usr_owner_fk=4"), "Route optimization", "Cold storage retrofit")
	a.do("POST", "/actions/tasks/301", "tsk_done=true&tsk_version=1", 422)
	has(t, a.get("/api/tasks/301"), "Send revised proposal", "tsk_version")
	a.do("POST", "/actions/tasks/302", "tsk_done=true&tsk_version=1", 303)
	has(t, a.get("/tasks?scope=done"), "Review contract terms")
	a.do("POST", "/actions/tasks", "tsk_name=Test&tsk_opp_fk=101&tsk_priority=High&tsk_done=false&tsk_dueDate=2027-01-01&tsk_usr_owner_fk=1", 303)
	has(t, a.get("/opportunities/101"), "Test")
}
func TestCRMHotReload(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/fieldwork")); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/app/"), "Northwind")
	if e := os.WriteFile(filepath.Join(dir, "components/company-name.html"), []byte("<span>Customer {{acc_name}}</span>"), 0600); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{"/app/", "/opportunities?mode=board", "/opportunities/100", "/accounts"} {
		has(t, a.get(path), "Customer Northwind")
	}
}
