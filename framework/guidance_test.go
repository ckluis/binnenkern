package binnenkern_test

import (
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func supportHTML(t *testing.T, a *suite, path string) string {
	t.Helper()
	r := httptest.NewRequest("GET", "http://localhost"+path, nil)
	r.Header.Set("Accept", "text/html")
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%s: %d %.150s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// Somebody who cannot do it gets the answer for people who cannot, and feedback
// carries no personal data.
func TestAnswersAndFeedback(t *testing.T) {
	a := open(t, scopedOptions(""))
	a.token = "r1"
	has(t, a.get("/help?mode=goal&q="+url.QueryEscape("I lost a deal")), "Ask an editor to set Stage")
	has(t, a.get("/help?mode=goal&q="+url.QueryEscape("Which deals have no next step")), "These deals have no recorded next step")
	has(t, supportHTML(t, a, "/opportunities"), `aria-current="page">All</a>`)
	b := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, b.do("POST", "/feedback", `{"message":"Hard to find","tool":"someone@example.com"}`, 422), "remove sensitive text from tool")
	has(t, b.do("POST", "/feedback", `{"level":"workflow","target":"pipeline-review","message":"Hard to find"}`, 200), `"id":1`)
	b.do("POST", "/feedback", `{"id":2,"status":"accepted"}`, 404)
	b.do("POST", "/feedback", `{"id":-1,"status":"accepted"}`, 404)
	has(t, b.do("POST", "/feedback", `{"id":1,"status":"accepted","example":"A rep can win an owned deal"}`, 422), "attach a redacted question")
}
func TestHelpCycle(t *testing.T) {
	o := scopedOptions("")
	o.Identities = append(o.Identities, bk.Identity{Login: "reviewer", Secret: "review", Role: "admin", User: 1})
	o.File = filepath.Join(t.TempDir(), "state.json")
	a := open(t, o)
	a.token = "r1"
	ask := func(q string) string {
		t.Helper()
		res := a.get("/help?mode=goal&q=" + url.QueryEscape(q))
		m := a.rpc("tools/call", `{"name":"help_goal","arguments":{"query":`+strconvQuote(q)+`}}`)
		if strings.TrimSpace(res) != m {
			t.Fatalf("different goal results %.120s %.120s", res, m)
		}
		return res
	}
	has(t, ask("Which open deals are past their close date?"), `"Scope":"risk"`, `"matches"`)
	has(t, ask("How do I mark a deal as won?"), "act_win_deal")
	has(t, ask("How do I sign off a sale?"), "unanswered")
	has(t, supportHTML(t, a, "/help?q=sign+off+a+sale"), "Submit feedback", "/feedback")
	msg := `{"level":"action","target":"win_deal","message":"<em>Rep vocabulary</em>","alias":"sign off a sale"}`
	has(t, a.rpc("tools/call", `{"name":"feedback","arguments":`+msg+`}`), `"id":1`)
	has(t, a.do("POST", "/feedback", msg, 200), `"id":1`)
	has(t, ask("sign off a sale"), "unanswered")
	a.do("POST", "/feedback", `{"id":1,"status":"accepted"}`, 403)
	a.do("POST", "/feedback", `{"field":"con_email","message":"Private"}`, 422)
	a.do("POST", "/feedback", `{"level":"report","target":"forecast","message":"Restricted"}`, 422)
	a.do("POST", "/feedback", `{"field":"opp_id","message":"OK","reporter":"reviewer"}`, 422)
	a.do("POST", "/feedback", `{"field":"opp_id","message":"OK","page":"/work?customer=123"}`, 422)
	a.token = "r2"
	for _, s := range []string{a.get("/feedback"), a.rpc("tools/call", `{"name":"list_feedback","arguments":{}}`), supportHTML(t, a, "/feedback")} {
		if strings.Contains(s, "Rep vocabulary") {
			t.Fatal("another user's message was exposed")
		}
	}
	a.token = "review"
	has(t, supportHTML(t, a, "/guide?review=yes"), "Rep vocabulary")
	has(t, supportHTML(t, a, "/feedback"), "&lt;em&gt;Rep vocabulary&lt;/em&gt;", "Accept")
	a.do("POST", "/feedback", `{"id":1.1,"status":"accepted"}`, 422)
	a.do("POST", "/feedback", `{"id":1,"status":"accepted","resolution":"Try your wording again"}`, 200)
	a.do("POST", "/feedback", `{"id":1,"status":"accepted"}`, 409)
	a = open(t, o)
	a.token = "r1"
	has(t, ask("How do I sign off a sale?"), "act_win_deal")
	has(t, supportHTML(t, a, "/feedback"), "Try your wording again")
	a.token = "agent"
	has(t, ask("How do I sign off a sale?"), "unanswered")
	if strings.Contains(a.get("/feedback/targets"), "win_deal") {
		t.Fatal("assistant can target restricted action")
	}
}
func strconvQuote(s string) string { v, _ := json.Marshal(s); return string(v) }
func TestRelayGuidance(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/dispatch", Identities: []bk.Identity{{Login: "tech", Role: "technician", Secret: "tech", User: 2}, {Login: "other", Role: "technician", Secret: "other", User: 1}, {Login: "manager", Role: "admin", Secret: "manager", User: 1}}})
	a.token = "tech"
	has(t, supportHTML(t, a, "/help?q=close+a+repair"), "ord_note", "active", "act_finish")
	has(t, a.get("/help?mode=goal&q=waiting+for+a+start"), "Calibrate print head")
	a.token = "other"
	has(t, a.get("/help?mode=goal&q=waiting+for+a+start"), `"count":0`)
	has(t, a.get("/help?mode=goal&q=reschedule+a+technician+by+SMS"), "unanswered")
	has(t, a.get("/help?mode=goal&q=service+history"), "Verify bearing readings")
	has(t, a.get("/help?mode=goal&q=overdue"), `"Scope":"late"`)
	has(t, supportHTML(t, a, "/feedback?subject=report:shift"), `value="report:shift" selected`)
	a.do("POST", "/feedback", `{"level":"report","target":"shift","message":"Compare planned hours"}`, 200)
	a.token = "manager"
	a.do("POST", "/feedback", `{"id":1,"status":"resolved","resolution":"Open the shift report"}`, 200)
	a.token = "other"
	has(t, a.rpc("tools/call", `{"name":"list_feedback","arguments":{}}`), "Open the shift report")
}

func TestRenewalGuidanceUsesAllHealthStates(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	date := time.Now().UTC().Format(time.DateOnly)
	a.do("PATCH", "/api/accounts/2", `{"acc_version":1,"acc_renewalDate":"`+date+`"}`, 200)
	has(t, a.get("/help?mode=goal&q=which+accounts+are+up+for+renewal"), "Harbor Foods", `"Scope":"renewals"`)
	if strings.Contains(a.get("/help?mode=goal&q=renewals+at+risk"), "Harbor Foods") {
		t.Fatal("unknown health counted as at risk")
	}
	has(t, a.get("/guide?q=renewals"), "Harbor Foods")
	has(t, a.get("/api/reports/renewals"), "Harbor Foods")
	a = open(t, scopedOptions(""))
	a.token = "agent"
	has(t, a.get("/help?mode=goal&q=how+much+is+my+weighted+pipeline"), `"weighted":`)
}
