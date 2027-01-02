package binnenkern_test

import (
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A page offers what it is about, and not all subjects of the application.
func TestFeedbackNearby(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "state.json")})
	_, box, ok := strings.Cut(a.get("/app/opportunities"), `<select name="subject">`)
	if !ok {
		t.Fatal("no feedback on the page")
	}
	box, _, _ = strings.Cut(box, "</select>")
	has(t, box, `value="page:/opportunities" selected`, `value="field:opp_amount"`, `value="action:win_deal"`, `value="workflow:unlisted"`)
	for _, far := range []string{"field:tsk_", "component:", `value="page:/accounts"`} {
		if strings.Contains(box, far) {
			t.Fatal("a page about deals offers", far)
		}
	}
}

func TestFeedbackLevels(t *testing.T) {
	o := bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "state.json")}
	a := open(t, o)
	has(t, a.get("/feedback/targets"), "activity-timeline", "/opportunities/:id", "pipeline-review", "opp_amount")
	has(t, a.get("/openapi.json"), "/feedback/targets", "workflow", "resolved")
	has(t, a.rpc("tools/call", `{"name":"feedback_targets","arguments":{}}`), "opportunity-board")
	has(t, a.rpc("tools/call", `{"name":"feedback","arguments":{"level":"workflow","target":"pipeline-review","message":"Missed a deadline"}}`), "open")
	a.do("POST", "/feedback", `{"level":"page","target":"/today","message":"Order by due date"}`, 200)
	for _, bad := range []string{
		`{"level":"component","target":"typo","message":"test"}`,
		`{"level":"page","target":"/today","message":"test","alias":"task"}`,
		`{"level":"page","target":"/today","message":"test","page":"/today?q=secret"}`,
		`{"id":1,"status":"resolved"}`,
	} {
		a.do("POST", "/feedback", bad, 422)
	}
	form := url.Values{"subject": {"component:activity-timeline"}, "page": {"/opportunities/:id"}, "message": {"Keep draft"}}
	r := httptest.NewRequest("POST", "http://localhost/feedback", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	has(t, w.Body.String(), "activity-timeline", "/opportunities/:id")
	a.do("POST", "/feedback", `{"field":"opp_id","message":"Original report"}`, 200)
	a.do("POST", "/feedback", `{"id":4,"level":"component","target":"activity-timeline","status":"resolved","resolution":"Restored drafts"}`, 200)
	a = open(t, o)
	view := a.get("/guide?review=yes&level=component")
	has(t, view, "Originally filed on opp_id", "Restored drafts", "Keep draft", "resolved")
	if strings.Contains(view, "Missed a deadline") {
		t.Fatal("incorrect queue filter")
	}
	has(t, a.rpc("tools/call", `{"name":"list_feedback","arguments":{}}`), "Restored drafts")
}
func TestRepViews(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	board := a.get("/opportunities?mode=board&opp_stage=negotiation")
	if strings.Count(board, "data-lane=") != 1 {
		t.Fatal("extra lanes")
	}
	has(t, board, "Platform migration", "Fleet telemetry", `page:/opportunities" selected`)
	has(t, a.get("/opportunities/100?tab=activity"), `id="activityDraft"`, `page:/opportunities/:id" selected`, "Discard draft")
	date := func(n int) string { return time.Now().AddDate(0, 0, n).Format(time.DateOnly) }
	for i, n := range []int{5, 1} {
		a.do("POST", fmt.Sprintf("/actions/opportunities/%d", 100+i), "opp_version=1&opp_closeDate="+date(n), 303)
		a.do("POST", fmt.Sprintf("/actions/tasks/%d", 301+i), "tsk_version=1&tsk_dueDate="+date(-n), 303)
	}
	for _, tc := range []struct{ path, first, last, mark string }{
		{"/opportunities?scope=soon", "Cold storage retrofit", "Route optimization", "Target close date ↑"},
		{"/opportunities?scope=soon&sort=-opp_closeDate", "Route optimization", "Cold storage retrofit", "Target close date ↓"},
		{"/today", "Send revised proposal", "Review contract terms", "Overdue ("},
	} {
		view := a.get(tc.path)
		has(t, view, tc.first, tc.last, tc.mark)
		if strings.Index(view, tc.first) > strings.Index(view, tc.last) {
			t.Fatal(tc.path)
		}
	}
}
