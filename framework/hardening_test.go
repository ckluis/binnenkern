package binnenkern_test

import (
	bk "github.com/ckluis/binnenkern/framework"
	"strings"
	"testing"
)

func TestBoundaryParity(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/reading"})
	for _, params := range []string{
		`{"name":"update_books","arguments":{"bok_id":1.9,"bok_status":"Finished","bok_version":1}}`,
		`{"name":"list_books","arguments":{"status":"Reading"}}`,
		`{"name":"get_books","arguments":{"id":1.1}}`} {
		has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+params+`}`, 200), `"isError":true`)
	}
	has(t, a.get("/api/books/1"), `"bok_version":1`, "Queued")
	has(t, a.rpc("tools/call", `{"name":"help_goal","arguments":{"query":"Which books am I reading?"}}`), `"count":0`)
	b := open(t, bk.Options{Dir: "../apps/dispatch"})
	for _, value := range []string{"-1", "0", "0.11"} {
		b.do("PATCH", "/api/orders/401", `{"ord_version":1,"ord_hours":`+value+`}`, 422)
		b.do("POST", "/actions/orders/401", "ord_version=1&ord_hours="+value, 422)
	}
	has(t, b.do("PATCH", "/api/orders/401", `{"ord_version":1,"ord_status":"assigned"}`, 422), "dispatch")
	has(t, b.get("/api/orders/401"), `"ord_version":1`, "queued")
	has(t, b.get("/openapi.json"), `"minimum":0.25`, `"multipleOf":0.25`)
	b.do("POST", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200)
	b.do("POST", "/actions/orders/401", "ord_version=2&ord_status=active", 422)
	has(t, b.get("/api/jobs"), "escalate")
}
func TestScopedPages(t *testing.T) {
	a := open(t, scopedOptions(""))
	a.token = "r1"
	for _, path := range []string{"/app/", "/app/opportunities", "/app/opportunities/100", "/app/search?q=Route"} {
		has(t, a.get(path), "Route optimization", "win deal")
	}
	a.token = "r2"
	a.do("GET", "/app/opportunities/100", "", 404)
	if strings.Contains(a.get("/app/search?q=Route"), "Route optimization") {
		t.Fatal("owner mismatch")
	}
	b := open(t, bk.Options{Dir: "../apps/dispatch", Identities: []bk.Identity{{User: 1, Role: "dispatcher", Login: "agent", Secret: "agent", Purposes: []string{"service"}}}})
	b.token = "agent"
	has(t, b.get("/app/board"), "WO-401", "Kai Patel", `<select required name="ord_tec_owner_fk"`, "Urgent")
}
func TestIntentAndReturn(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, a.get("/help?mode=goal&q=which+deals+have+no+next+step"), "matches", "count")
	has(t, a.get("/help?mode=goal&q=how+do+i+close+a+deal"), "ambiguous", "won or lost")
	has(t, a.rpc("tools/call", `{"name":"semantic_query","arguments":{"from":"opportunities","concept":"opportunities.open"}}`), "count")
	a.do("GET", "/app/forecast?period=unknown", "", 422)
	if strings.Contains(a.get("/app/opportunities?scope=won&period=unknown&dateField=opp_wonAt"), "forecast?period=unknown") {
		t.Fatal("unknown return period")
	}
}

func TestOutcomeReviewAndHandoff(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	a.do("POST", "/feedback", `{"level":"workflow","target":"unlisted","message":"Confirm the stage change for the owner"}`, 200)
	a.do("POST", "/feedback", `{"id":1,"status":"accepted","question":"win a deal","expect":"available","role":"rep","tool":"act_win_deal","example":"A rep can win an owned deal"}`, 200)
	a.do("POST", "/feedback", `{"id":1,"status":"resolved","resolution":"Verified in the owner fixture"}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_version":1`, `"opp_stage":"proposal"`)
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 200)
	a.do("POST", "/api/actions/accept_handoff", `{"id":311,"version":1,"tsk_usr_success_fk":2}`, 200)
	has(t, a.get("/app/success?scope=handoffs&owner=2"), "Route optimization", "Accepted by Maya Chen")
	has(t, a.get("/api/tasks/311"), `"tsk_usr_owner_fk":2`)
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_stage":"proposal"}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_tsk_next_fk":301`)
	a.do("PATCH", "/api/tasks/301", `{"tsk_version":1,"tsk_done":true}`, 200)
	has(t, a.get("/api/opportunities/100"), `"opp_tsk_next_fk":null`)
}
func TestRoleBoardAndReport(t *testing.T) {
	a := open(t, scopedOptions(""))
	a.token = "r1"
	has(t, a.get("/app/opportunities?mode=board"), "kanban", "Route optimization")
	has(t, a.get("/app/work?report=pipeline"), "records", "/app/work?resource=")
	has(t, a.get("/app/help?resource=opportunities&id=100"), "win_deal")
	b := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, b.get("/app/opportunities/100?tab=edit"), `data-parent="opp_acc_fk"`, "data-ref=")
}
