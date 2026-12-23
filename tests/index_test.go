package release_test

import (
	"encoding/json"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"html"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Publish schema metadata only. Exercise the decision in a disposable engine.
// No runtime state, credentials, receipt or user records enter the page.
func fieldLedger(t *testing.T, resources []bk.Resource) string {
	var out strings.Builder
	for _, r := range resources {
		if r.Route != "opportunities" {
			continue
		}
		for _, f := range r.Fields {
			if f.Private {
				continue
			}
			kind := f.Type
			if f.Ref != "" {
				kind = "→ " + f.Ref
			} else if f.Unit != "" {
				kind += " · " + f.Unit
			} else if len(f.Enum) > 0 {
				kind = fmt.Sprintf("%d choices", len(f.Enum))
			} else if f.Privacy != nil {
				kind += " · " + f.Privacy.Class
			}
			if f.Managed {
				kind += " · managed"
			}
			fmt.Fprintf(&out, "<tr><th scope=\"row\"><code>%s</code></th><td>%s</td><td>%s</td><td>%s</td></tr>", html.EscapeString(f.Name), html.EscapeString(f.Label), html.EscapeString(kind), html.EscapeString(f.Description))
		}
	}
	if out.Len() == 0 {
		t.Fatal("empty deal schema")
	}
	return out.String()
}

func TestIndexWalkthrough(t *testing.T) { dealOutcomes(t) }
func dealOutcomes(t *testing.T) string {
	a, e := bk.Open(bk.Options{Dir: "../apps/fieldwork", CheckOnly: true, Identities: []bk.Identity{{Login: "rep", Role: "rep", User: 1, Secret: "fixture"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	h := a.Handler()
	request := func(path, body string, status int) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Authorization", "Bearer fixture")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s returned %d: %.180s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	check := func(text string, want ...string) {
		for _, v := range want {
			if !strings.Contains(text, v) {
				t.Fatalf("missing %q in %.160s", v, text)
			}
		}
	}
	check(request("/api/opportunities/100", "", 200), `"opp_version":1`, `"opp_amount":185000`, `"opp_stage":"proposal"`)
	check(request("/help?q=How+do+I+close+a+deal", "", 200), `"ambiguous"`, "won", "lost")
	check(request("/help?q=won&previous=How+do+I+close+a+deal", "", 200), "act_win_deal")
	check(request("/mcp?focus=guide", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"plan","arguments":{"action":"win_deal","id":100}}}`, 200), "Proposal", "Closed won", "receipt")
	check(request("/api/opportunities/100", "", 200), `"opp_version":1`)
	type totals struct {
		Count           int
		Total, Weighted float64
	}
	report := func() totals {
		var response struct{ Collections struct{ Open totals } }
		if err := json.Unmarshal([]byte(request("/api/reports/pipeline", "", 200)), &response); err != nil {
			t.Fatal(err)
		}
		return response.Collections.Open
	}
	before := report()
	const input = `{"id":100,"version":1}`
	check(request("/api/actions/win_deal", input, 200), "closedWon")
	request("/api/actions/win_deal", input, 409)
	check(request("/api/opportunities/100", "", 200), `"opp_version":2`, `"opp_stage":"closedWon"`)
	tasks := request("/api/tasks", "", 200)
	if strings.Count(tasks, "Schedule customer onboarding") != 1 {
		t.Fatal("expected one onboarding task")
	}
	after := report()
	if before.Count-after.Count != 1 || before.Total-after.Total != 185000 || before.Weighted-after.Weighted != 92500 {
		t.Fatalf("unexpected pipeline change %v → %v", before, after)
	}
	var out strings.Builder
	for i, stage := range []totals{before, after} {
		fmt.Fprintf(&out, "<article><span class=\"micro\">%s</span><strong>%s</strong><p>%d open deals</p><div class=\"track\"><i style=\"width:%.2f%%\"></i></div><p>Weighted pipeline <b>%s</b></p></article>", []string{"Before · Proposal", "After · Closed won"}[i], dollars(stage.Total), stage.Count, stage.Total/before.Total*100, dollars(stage.Weighted))
	}
	return out.String()
}
func dollars(amount float64) string {
	s := fmt.Sprintf("%.0f", amount)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return "$" + s
}

func TestStandaloneIndex(t *testing.T) {
	raw, e := os.ReadFile("../site/tour/index.html")
	if e != nil {
		t.Fatal(e)
	}
	page := string(raw)
	// Check HTML separately from the quoted examples in the JSON snapshot.
	markup, embedded, ok := strings.Cut(page, "<script id=\"snapshot\" type=\"application/json\">")
	if !ok {
		t.Fatal("missing embedded examples")
	}
	snapshot, script, ok := strings.Cut(embedded, "</script><script>")
	if !ok || !json.Valid([]byte(snapshot)) {
		t.Fatal("invalid snapshot")
	}
	for _, bad := range []string{"<script src=", "<link rel=\"stylesheet\"", "<iframe src=", "@import ", "<base "} {
		if strings.Contains(markup, bad) {
			t.Fatal("external dependency", bad)
		}
	}
	for _, bad := range []string{"fetch(", "XMLHttpRequest", "import("} {
		if strings.Contains(script, bad) {
			t.Fatal("network requirement", bad)
		}
	}
	ids := map[string]bool{"snapshot": true}
	for _, m := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllStringSubmatch(markup, -1) {
		if ids[m[1]] {
			t.Fatal("duplicate ID", m[1])
		}
		ids[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(markup, -1) {
		if !ids[m[1]] {
			t.Fatal("missing anchor", m[1])
		}
	}
	for _, m := range regexp.MustCompile(`(?:\$|tabs)\('([^']+)'`).FindAllStringSubmatch(script, -1) {
		if !ids[m[1]] {
			t.Fatal("missing control", m[1])
		}
	}
}

// Only public display labels and operation availability are emitted. Use the
// actual API and MCP handlers so changes to policies invalidate the snapshot.
func accessExamples(t *testing.T) string {
	actors := []bk.Identity{
		{Role: "rep", User: 1}, {Role: "rep", User: 2}, {Role: "manager", User: 2, Team: []int{1}},
		{Role: "assistant", User: 1}, {Role: "executive", User: 1},
	}
	labels := []string{"Owning rep", "Other rep", "Team manager", "AI assistant", "Executive"}
	for i := range actors {
		actors[i].Login = fmt.Sprintf("actor%d", i)
		actors[i].Secret = fmt.Sprintf("test-only-%d", i)
	}
	engine, err := bk.Open(bk.Options{Dir: "../apps/fieldwork", CheckOnly: true, Identities: actors})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close()
	var out strings.Builder
	for i, actor := range actors {
		call := func(path, body string) *httptest.ResponseRecorder {
			method := "GET"
			if body != "" {
				method = "POST"
			}
			r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+actor.Secret)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			engine.Handler().ServeHTTP(w, r)
			return w
		}
		visible := call("/api/opportunities/100", "").Code
		if visible != 200 && visible != 404 {
			t.Fatalf("unexpected record status %d", visible)
		}
		discover := call("/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
		var result struct {
			Result struct{ Tools []struct{ Name string } }
		}
		if json.Unmarshal(discover.Body.Bytes(), &result) != nil || len(result.Result.Tools) == 0 {
			t.Fatal("missing tool catalog")
		}
		tools := map[string]bool{}
		for _, tool := range result.Result.Tools {
			tools[tool.Name] = true
		}
		eligible := "Hidden"
		if visible == 200 {
			eligible = "No win action"
			var record struct {
				Actions []struct{ Name, Status string }
			}
			ops := call("/api/capabilities?resource=opportunities&id=100", "")
			if ops.Code != 200 || json.Unmarshal(ops.Body.Bytes(), &record) != nil {
				t.Fatal("missing capabilities")
			}
			for _, v := range record.Actions {
				if v.Name == "win_deal" {
					eligible = v.Status
				}
			}
		}
		label := func(b bool) string {
			if b {
				return "Listed"
			}
			return "Omitted"
		}
		fmt.Fprintf(&out, "<tr><th scope=\"row\">%s</th><td>%d</td><td>%s</td><td>%s</td><td>%s</td></tr>", labels[i], visible, label(tools["act_win_deal"]), html.EscapeString(eligible), label(tools["report_forecast"]))
	}
	return out.String()
}
