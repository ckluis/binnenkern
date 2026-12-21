package binnenkern_test

import (
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"reflect"
	"strings"
	"testing"
)

func sameReport(t *testing.T, one, two string) {
	t.Helper()
	var a, b map[string]any
	if json.Unmarshal([]byte(one), &a) != nil || json.Unmarshal([]byte(two), &b) != nil {
		t.Fatal("invalid report")
	}
	for k, v := range a {
		if k != "revision" && !reflect.DeepEqual(v, b[k]) {
			x, _ := json.Marshal(v)
			y, _ := json.Marshal(b[k])
			i := 0
			for i < len(x) && i < len(y) && x[i] == y[i] {
				i++
			}
			t.Fatalf("%s mismatch at %d: %.160s vs %.160s", k, i, x[max(0, i-40):], y[max(0, i-40):])
		}
	}
}
func TestModelOperations(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, a.get("/help"), "forecast", "win_deal")
	has(t, a.get("/openapi.json"), "report_forecast", "act_win_deal")
	has(t, a.get("/help?q=win_deal&mode=goal"), "act_win_deal")
	sameReport(t, a.get("/api/reports/forecast?period=2026-Q4"), a.rpc("tools/call", `{"name":"report_forecast","arguments":{"period":"2026-Q4"}}`))
	has(t, a.get("/forecast?period=2039-Q1"), "$0")
	a.do("GET", "/api/reports/forecast?period=oops", "", 422)
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1,"opp_amount":1}`, 422)
	has(t, a.rpc("tools/call", `{"name":"act_win_deal","arguments":{"id":100,"version":1}}`), "closedWon")
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 409)
}
func scopedOptions(dsn string) bk.Options {
	return bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn, Identities: []bk.Identity{
		{Login: "one", Secret: "r1", User: 1, Role: "rep"}, {Login: "two", Secret: "r2", User: 2, Role: "rep"}, {Login: "lead", Secret: "leader", User: 2, Team: []int{1}, Role: "manager"}, {Login: "bot", Secret: "agent", User: 1, Role: "assistant"}}}
}
func TestScopedAccess(t *testing.T) {
	a := open(t, scopedOptions(""))
	a.do("GET", "/api/operations", "", 401)
	a.token = "r2"
	for _, s := range []string{a.get("/work"), a.get("/api/reports/pipeline"), a.rpc("tools/call", `{"name":"report_pipeline","arguments":{}}`)} {
		if strings.Contains(s, "Route optimization") {
			t.Fatal("wrong owner")
		}
	}
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 404)
	a.token = "leader"
	has(t, a.get("/api/reports/pipeline"), "Route optimization")
	a.token = "agent"
	for _, s := range []string{a.get("/help"), a.get("/openapi.json"), a.rpc("tools/list", "{}")} {
		has(t, s, "pipeline")
		if strings.Contains(s, "win_deal") {
			t.Fatal("unauthorized action advertised")
		}
	}
	a.do("GET", "/api/reports/forecast", "", 403)
	a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 403)
	has(t, a.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"act_win_deal","arguments":{"id":100,"version":1}}}`, 200), `"isError":true`)
	a.token = "r1"
	has(t, a.get("/work"), "Route optimization")
	has(t, a.do("POST", "/api/actions/win_deal", `{"id":100,"version":1}`, 200), "closedWon")
}
func TestRelay(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/dispatch"})
	has(t, a.get("/board"), "WO-401", "Kai Patel", "Team workload")
	has(t, a.get("/orders/401"), "Dispatch", "/api/actions/dispatch")
	has(t, a.get("/assets/1"), "Chiller 02")
	has(t, a.get("/create"), "ord_hours")
	a.do("POST", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200)
	has(t, a.get("/api/jobs"), "pending", "escalate")
	has(t, a.rpc("tools/call", `{"name":"act_start","arguments":{"id":401,"version":2}}`), "active")
	a.do("POST", "/api/actions/finish", `{"id":401,"version":3,"ord_note":" "}`, 422)
	has(t, a.do("POST", "/api/actions/finish", `{"id":401,"version":3,"ord_note":"Repaired"}`, 200), "closed", "ord_finished")
	has(t, a.get("/orders/401"), "Repaired")
}
func compareStorage(t *testing.T, dsn string) {
	file := open(t, scopedOptions(""))
	pg := open(t, scopedOptions(dsn))
	for _, token := range []string{"r1", "leader", "agent"} {
		file.token = token
		pg.token = token
		sameReport(t, file.get("/api/reports/pipeline"), pg.get("/api/reports/pipeline"))
	}
	file = open(t, bk.Options{Dir: "../apps/fieldwork"})
	pg = open(t, bk.Options{Dir: "../apps/fieldwork", DatabaseURL: dsn})
	for _, path := range []string{"/api/reports/forecast", "/api/reports/forecast?period=current", "/api/reports/renewals"} {
		sameReport(t, file.get(path), pg.get(path))
	}
}
func verifyRelayDB(t *testing.T, dsn string) {
	o := bk.Options{Dir: "../apps/dispatch", DatabaseURL: dsn, InitDatabase: true}
	open(t, o)
	o.InitDatabase = false
	a := open(t, o)
	sameReport(t, open(t, bk.Options{Dir: o.Dir}).get("/api/reports/shift"), a.get("/api/reports/shift"))
	a.do("POST", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200)
	b := open(t, o)
	has(t, b.get("/api/jobs"), "pending", "escalate")
	has(t, b.get("/orders/401"), "Start work")
	has(t, b.get("/api/workflows"), `"Status":"scheduled"`)
	b.do("POST", "/api/actions/start", `{"id":401,"version":2}`, 200)
	b.do("POST", "/feedback", `{"level":"workflow","target":"unlisted","message":"How do I finish?"}`, 200)
	b.do("POST", "/feedback", `{"id":1,"status":"resolved","question":"How do I finish a work order?","role":"technician","tool":"act_finish","shape":"input","expect":"available","resolution":"Tested"}`, 200)
	c := open(t, o)
	has(t, c.get("/api/checks"), "Feedback #1")
	c.do("POST", "/api/actions/finish", `{"id":401,"version":3,"ord_note":"Completed"}`, 200)
	has(t, c.get("/api/workflows"), "received finish")
}
