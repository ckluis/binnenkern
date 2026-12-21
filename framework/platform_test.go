package binnenkern_test

import (
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopedCall(t *testing.T) {
	o := scopedOptions("")
	o.Identities = append(o.Identities, bk.Identity{Role: "admin", Login: "auditor", Secret: "review", User: 1})
	a := open(t, o)
	body := `{"id":100,"version":1,"message":"Buyer confirmed timeline"}`
	a.token = "agent"
	has(t, a.get("/help?mode=goal&q=log+a+call"), `"status":"restricted"`)
	a.do("POST", "/api/actions/log_call", body, 403)
	a.token = "r2"
	a.do("POST", "/api/actions/log_call", body, 404)
	a.token = "r1"
	has(t, a.get("/work"), "log call", `name="message"`)
	a.do("POST", "/api/actions/log_call", `{"id":100,"version":1,"message":"   "}`, 422)
	a.do("POST", "/api/actions/log_call", `{"id":100,"version":1,"message":"hi","opp_amount":1}`, 422)
	has(t, a.rpc("tools/call", `{"name":"act_log_call","arguments":`+body+`}`), `"opp_version":2`, `"opp_amount":185000`)
	a.do("POST", "/api/actions/log_call", body, 409)
	a.do("GET", "/api/workflows", "", 404)
	a.do("GET", "/review", "", 404)
	a.do("GET", "/api/checks", "", 404)
	a.token = "review"
	has(t, a.get("/activity?resource=opportunities&id=100"), "Buyer confirmed timeline", "Call")
	has(t, a.get("/api/workflows"), "call_review", `"Actor":1`)
	has(t, a.get("/review"), "Regression checks", "call_review")
}
func TestResumeService(t *testing.T) {
	o := bk.Options{Dir: "../apps/dispatch", File: filepath.Join(t.TempDir(), "state.json"), CheckOnly: true}
	a := open(t, o)
	a.do("POST", "/api/actions/start", `{"id":406,"version":1}`, 200)
	has(t, a.get("/api/workflows"), `"Status":"waiting"`)
	a = open(t, o)
	a.do("POST", "/api/actions/finish", `{"id":403,"version":1,"ord_note":"Different repair"}`, 200)
	has(t, a.get("/api/workflows"), `"Status":"waiting"`)
	a.do("POST", "/api/actions/finish", `{"id":406,"version":2,"ord_note":"Saved report"}`, 200)
	has(t, a.rpc("tools/call", `{"name":"list_workflows","arguments":{}}`), `"Status":"done"`, "received finish")
	a.do("POST", "/api/actions/finish", `{"id":406,"version":2,"ord_note":"Duplicate"}`, 409)
	has(t, a.get("/orders/406"), "Service log received")
}
func TestDecisionCohort(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, a.get("/forecast?period=2026-Q4"), "66.7%", "2 of 3 decisions")
	has(t, a.get("/guide?q=win+rate"), "66.7%")
	has(t, a.get("/api/reports/forecast?period=2039-Q1"), `"winRate":null`, "zero denominator")
	a.do("PATCH", "/api/opportunities/111", `{"opp_version":1,"opp_stage":"proposal"}`, 200)
	has(t, a.get("/forecast?period=2026-Q4"), "100.0%", "2 of 2 decisions")
}
func TestReviewGate(t *testing.T) {
	o := bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "feedback.json"), CheckOnly: true}
	a := open(t, o)
	for _, message := range []string{"Help with calls", "Need to export a new document"} {
		a.do("POST", "/feedback", `{"level":"workflow","target":"unlisted","message":"`+message+`"}`, 200)
	}
	has(t, supportHTML(t, a, "/feedback"), "Attach a regression check")
	a.do("POST", "/feedback", `{"id":1,"status":"resolved","resolution":"Test"}`, 422)
	a.do("POST", "/feedback", `{"id":1,"status":"resolved","resolution":"Added scoped action","question":"How do I log a call?","role":"rep","expect":"available","tool":"act_log_call","shape":"input"}`, 200)
	a.do("POST", "/feedback", `{"id":2,"status":"accepted","question":"Export a customs document","role":"rep","expect":"available","tool":"act_customs"}`, 200)
	a = open(t, o)
	a.do("POST", "/feedback", `{"id":2,"status":"resolved","resolution":"Still missing"}`, 422)
	has(t, a.get("/review"), "Feedback #1", "Feedback #2", "Failed")
	has(t, a.rpc("tools/call", `{"name":"run_checks","arguments":{}}`), `"pass":false`, "Feedback #2")
	if !strings.Contains(a.get("/feedback"), `"status":"accepted"`) {
		t.Fatal("failed gate changed status")
	}
}
func TestPublishedChecks(t *testing.T) {
	for _, app := range []string{"fieldwork", "dispatch"} {
		a := open(t, bk.Options{Dir: "../apps/" + app})
		var checks []bk.CheckResult
		if json.Unmarshal([]byte(a.get("/api/checks")), &checks) != nil || len(checks) == 0 {
			t.Fatal("missing checks")
		}
		for _, c := range checks {
			if !c.Pass {
				t.Errorf("%s: %+v", app, c)
			}
		}
	}
}

func TestRecordCapabilities(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/dispatch", Identities: []bk.Identity{{Login: "tech", Role: "technician", Secret: "tech", User: 2}}})
	a.token = "tech"
	a.do("GET", "/api/capabilities?resource=orders&id=401", "", 404)
	get := func() map[string]string {
		http := a.get("/api/capabilities?resource=orders&id=406")
		rpc := a.rpc("tools/call", `{"name":"capabilities","arguments":{"resource":"orders","id":406}}`)
		if strings.TrimSpace(http) != rpc {
			t.Fatal("capabilities differ")
		}
		var resp struct {
			Actions []struct{ Name, Status string }
		}
		if err := json.Unmarshal([]byte(http), &resp); err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		for _, op := range resp.Actions {
			m[op.Name] = op.Status
		}
		return m
	}
	if m := get(); len(m) != 2 || m["start"] != "available" || m["finish"] != "blocked" {
		t.Fatal(m)
	}
	a.do("POST", "/api/actions/start", `{"id":406,"version":1}`, 200)
	if m := get(); m["start"] != "blocked" || m["finish"] != "available" {
		t.Fatal(m)
	}
}
