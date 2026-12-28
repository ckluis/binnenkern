package binnenkern_test

import (
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRolesPostgres(t *testing.T) {
	dsn := os.Getenv("BK_LINES_TEST_DATABASE")
	if dsn == "" {
		t.Skip("needs BK_LINES_TEST_DATABASE")
	}
	open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn, InitDatabase: true})
	compareStorage(t, dsn)
	verifyRelayDB(t, dsn)
	a := open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn})
	has(t, a.get("/api/opportunities/100"), "opp_tsk_next_fk", "301")
	a.do("PATCH", "/api/tasks/301", `{"tsk_version":1,"tsk_done":true}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_nextStep":null`)
	a.do("POST", "/api/quotas", `{"qta_name":"2026-Q4","qta_amount":850000}`, 200)
	a = open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn})
	has(t, a.get("/forecast?period=2026-Q4"), "$850,000")
	rep := open(t, scopedOptions(dsn))
	rep.token = "r1"
	payload := `{"id":102,"version":1,"message":"Follow up with example@example.org"}`
	rep.do("POST", "/api/actions/log_call", payload, 200)
	rep.do("POST", "/api/actions/log_call", payload, 409)
	reload := open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn})
	has(t, reload.get("/api/opportunities/102"), `"opp_version":2`)
	has(t, reload.get("/api/workflows"), "call_review")
	history := reload.get("/activity?resource=opportunities&id=102")
	if strings.Contains(history, "example@example.org") || strings.Count(history, "Follow up with") != 1 {
		t.Fatal(history)
	}

}
func TestRoleScenarios(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, a.get("/success"), "Unknown health", "8 missing dates")
	has(t, a.get("/success?scope=handoffs"), "Schedule kickoff", "Warehouse expansion")
	a.do("PATCH", "/api/accounts/2", fmt.Sprintf(`{"acc_version":1,"acc_usr_success_fk":3,"acc_renewalDate":"%s","acc_health":"atRisk","acc_arr":42000,"acc_healthReason":"Delayed kickoff"}`, time.Now().AddDate(0, 0, 30).Format(time.DateOnly)), 200)
	has(t, a.get("/success?scope=atRisk&owner=3"), "Harbor Foods", "$42,000", "Delayed kickoff")
	if strings.Contains(a.get("/success?scope=atRisk&owner=1"), "Harbor Foods") {
		t.Fatal("owner filter")
	}
	a.do("PATCH", "/api/tasks/307", `{"tsk_version":1,"tsk_handoff":"accepted"}`, 422)
	a.do("PATCH", "/api/tasks/307", `{"tsk_version":1,"tsk_handoff":"accepted","tsk_usr_success_fk":2}`, 200)
	a.do("PATCH", "/api/tasks/307", `{"tsk_version":2,"tsk_handoff":"pending"}`, 422)
	for _, u := range []string{"/accounts/2", "/opportunities/103", "/success?scope=handoffs"} {
		has(t, a.get(u), "Accepted by Maya Chen")
	}
	has(t, a.get("/opportunities"), "deal-name", "/tasks/301", "Last call")
	has(t, a.get("/api/opportunities/100"), `"opp_tsk_next_fk":301`, `"opp_nextStepDate":"2026-12-14"`)
	a.do("PATCH", "/api/tasks/301", `{"tsk_version":1,"tsk_done":true}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_nextStep":null`, `"opp_nextStepDate":null`, `"opp_version":2`)
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_wonAt":"bogus"}`, 422)
	won := a.do("PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_stage":"closedWon"}`, 200)
	has(t, won, `"opp_wonAt":"`, `"opp_closeDate":"2026-12-26"`, "Schedule customer onboarding")
	has(t, a.get("/opportunities?scope=won&dateField=opp_wonAt&period=unknown"), "Warehouse expansion", "$184,000")
	has(t, a.do("PATCH", "/api/opportunities/100", `{"opp_version":3,"opp_stage":"proposal"}`, 200), `"opp_wonAt":null`)
	a.do("POST", "/api/quotas", `{"qta_name":"2026-Q4","qta_amount":850000}`, 200)
	a.do("POST", "/api/quotas", `{"qta_name":"2026-Q4","qta_amount":100}`, 422)
	a.do("POST", "/api/quotas", `{"qta_name":"wrong","qta_amount":100}`, 422)
	has(t, a.get("/forecast?period=2026-Q4"), "$850,000", "Attainment", "Undated wins")
}
func TestGoalAndTimeline(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", Password: "pass", ReaderToken: "reader"})
	has(t, a.rpc("tools/call", `{"name":"get_activity","arguments":{"resource":"opportunities","id":100}}`), "Midwest", "/opportunities/100")
	has(t, a.rpc("tools/call", `{"name":"help_goal","arguments":{"query":"Who might churn in 90 days?"}}`), "atRisk", "acc_renewalDate")
	has(t, a.get("/help?mode=goal&q=escalate+ticket"), "unlisted", "unanswered")
	has(t, a.get("/guide?q=escalate+ticket"), "Submit workflow request")
	has(t, a.get("/activity?resource=opportunities&id=100"), "Midwest")
	a.token = "reader"
	a.do("GET", "/activity?resource=opportunities&id=100", "", 404)
	if strings.Contains(a.rpc("tools/list", "{}"), "get_activity") {
		t.Fatal("private activity exposed")
	}
}
func TestWorkflowRegression(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	a.do("PATCH", "/api/tasks/307", `{"tsk_version":1,"tsk_handoff":"pending"}`, 200)
	// Marking the existing task as a handoff changes the parent's next action.
	has(t, a.get("/api/opportunities/103"), `"opp_version":2`)
	a.do("PATCH", "/api/opportunities/103", `{"opp_version":2,"opp_stage":"proposal"}`, 200)
	a.do("PATCH", "/api/opportunities/103", `{"opp_version":3,"opp_stage":"closedWon"}`, 200)
	if strings.Contains(a.get("/api/tasks"), "Schedule customer onboarding") {
		t.Fatal("duplicated manually linked handoff")
	}
	has(t, a.get("/api/opportunities/103"), `"opp_wonAt":"`)
	has(t, a.get("/opportunities?scope=won&dateField=opp_wonAt&period=unknown"), "Enterprise support", "$56,000")
	a.do("PATCH", "/api/accounts/2", fmt.Sprintf(`{"acc_version":1,"acc_renewalDate":"%s","acc_health":"atRisk"}`, time.Now().AddDate(0, 0, 10).Format(time.DateOnly)), 200)
	has(t, a.rpc("tools/call", `{"name":"help_goal","arguments":{"query":"Which customers are at risk of churning in the next 90 days?"}}`), "Harbor Foods", "missingCounts", `"acc_health":7`)
	a.do("POST", "/api/tasks", `{"tsk_name":"New plan","tsk_opp_fk":100,"tsk_usr_owner_fk":1,"tsk_dueDate":"2027-01-01","tsk_priority":"High","tsk_done":false}`, 200)
	a.do("PATCH", "/api/tasks/301", `{"tsk_version":1,"tsk_done":true}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_nextStep":"New plan"`, `"opp_nextStepDate":"2027-01-01"`)
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_nextStep":"Changed plan"}`, 200)
	has(t, a.get("/api/tasks/311"), "Changed plan", `"tsk_version":2`)
}
