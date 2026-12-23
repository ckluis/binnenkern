package binnenkern_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type suite struct {
	t     *testing.T
	h     http.Handler
	token string
}

func open(t *testing.T, o bk.Options) *suite {
	t.Helper()
	a, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		defer a.Close()
		if o.DatabaseURL != "" && !o.CheckOnly {
			// Whatever a test did, the stored totals have to match the records.
			if _, wrong, e := a.CheckTotals(context.Background(), false); e == nil && len(wrong) > 0 {
				t.Errorf("stored totals differ: %v", wrong)
			}
		}
	})
	return &suite{t, a.Handler(), ""}
}
func (a *suite) do(method, path, body string, status int) string {
	a.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, bytes.NewBufferString(body))
	r.Header.Set("Accept", "application/json, text/event-stream")
	if path == "/help" {
		r.Header.Set("Accept", "text/html")
	}
	r.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/actions/") || strings.HasPrefix(path, "/query/") {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if a.token != "" {
		r.Header.Set("Authorization", "Bearer "+a.token)
	} else {
		r.SetBasicAuth("demo", "pass")
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != status {
		a.t.Fatalf("%s %s returned %d, wanted %d: %.350s", method, path, w.Code, status, w.Body.String())
	}
	return w.Body.String()
}
func (a *suite) get(path string) string { a.t.Helper(); return a.do("GET", path, "", 200) }
func (a *suite) rpc(method, params string) string {
	a.t.Helper()
	resp := a.do("POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":5,"method":"%s","params":%s}`, method, params), 200)
	var out struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
		Error any
	}
	if json.Unmarshal([]byte(resp), &out) != nil || out.Error != nil {
		a.t.Fatal(resp)
	}
	if out.Result.IsError {
		a.t.Fatal(resp)
	}
	if len(out.Result.Content) > 0 {
		return out.Result.Content[0].Text
	}
	return resp
}
func has(t *testing.T, s string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(s, w) {
			t.Fatalf("missing %q in %.360s", w, s)
		}
	}
}
func TestCrossSurface(t *testing.T) {
	o := bk.Options{Dir: "../apps/fieldwork", File: filepath.Join(t.TempDir(), "test.json")}
	a := open(t, o)
	has(t, a.get("/app/"), "opportunity-table", "Northwind")
	has(t, a.get("/app/?mode=board"), "Kanban", "opportunity-board")
	has(t, a.get("/deals/100"), "Northwind", "/actions/opportunities/100", "Route optimization")
	has(t, a.get("/help"), "opp_stage", "160 characters")
	has(t, a.get("/client.ts"), "opp_nextStep")
	has(t, a.get("/openapi.json"), "update_opportunities", "opp_nextStep", "maxLength")
	has(t, a.rpc("initialize", `{"protocolVersion":"2025-06-18"}`), "2025-06-18", "tools")
	a.do("POST", "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202)
	has(t, a.rpc("tools/list", "{}"), "update_opportunities", "create_contacts", "opp_nextStep")
	has(t, a.rpc("resources/read", `{"uri":"binnenkern://contract"}`), "opp_stage")
	has(t, a.rpc("tools/call", `{"name":"update_opportunities","arguments":{"opp_id":100,"opp_version":1,"opp_nextStep":"Ask for approval"}}`), "Ask for approval")
	has(t, a.get("/api/opportunities/100"), "Ask for approval")
	has(t, a.get("/deals/100"), "Ask for approval")
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":1,"opp_nextStep":"overwrite"}`, 409)
	a.do("POST", "/api/batch", `{"revision":2,"changes":[{"route":"opportunities","id":100,"values":{"opp_version":2,"opp_stage":"closedWon"}}]}`, 200)
	has(t, a.rpc("tools/call", `{"name":"get_opportunities","arguments":{"id":100}}`), "closedWon")
	has(t, a.get("/api/tasks"), "Schedule customer onboarding")
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":3,"opp_stage":"proposal"}`, 200)
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":4,"opp_stage":"closedWon"}`, 200)
	a = open(t, o)
	if strings.Count(a.get("/api/tasks"), "Schedule customer onboarding") != 1 {
		t.Fatal("workflow ran twice")
	}
	has(t, a.get("/api/snapshot"), "Ask for approval")
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":5,"opp_con_fk":202}`, 422)
	a.do("PATCH", "/api/opportunities/100", `{"opp_version":5,"opp_stage":"huh"}`, 422)
	a.do("POST", "/api/batch", `{"revision":5,"changes":[{"route":"opportunities","id":100,"values":{"opp_version":5,"opp_nextStep":"bad"}},{"route":"accounts","id":1,"values":{"acc_version":5,"acc_name":"Oops"}}]}`, 409)
	has(t, a.get("/api/opportunities/100"), "Schedule customer onboarding")
	has(t, a.get("/api/tasks/301"), "Ask for approval")
}
func TestReadingOnlyFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../apps/reading")); err != nil {
		t.Fatal(err)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/books"), "Jane Austen", "Persuasion", "data-key", "Queued", "live.js")
	has(t, a.get("/openapi.json"), "bok_status", "get_books")
	tools := a.rpc("tools/list", "{}")
	has(t, tools, "update_books", "create_authors")
	if strings.Contains(tools, "opp_") {
		t.Fatal("CRM leaked")
	}
	a.do("POST", "/actions/books/1", "bok_version=1&bok_status=Reading", 303)
	has(t, a.rpc("tools/call", `{"name":"get_books","arguments":{"id":1}}`), "Reading")
	a.rpc("tools/call", `{"name":"update_books","arguments":{"bok_id":1,"bok_version":2,"bok_status":"Finished"}}`)
	has(t, a.get("/books"), "Finished")
	if e := os.WriteFile(filepath.Join(dir, "components/book-author.html"), []byte("<p>Written by {{aut_name}}</p>"), 0644); e != nil {
		t.Fatal(e)
	}
	has(t, a.get("/books"), "Written by Jane Austen")
	a.do("POST", "/api/books", `{"bok_title":"<b>Emma</b>","bok_status":"Queued","bok_aut_fk":1}`, 200)
	has(t, a.get("/books"), "&lt;b&gt;Emma&lt;/b&gt;")
}
func TestRoleAndFeedback(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork", Password: "pass", ReaderToken: "reader", ReaderOwner: 1})
	a.token = "bad"
	a.do("GET", "/api/contacts", "", 401)
	a.token = "reader"
	a.do("GET", "/api/opportunities/101", "", 404)
	a.do("GET", "/api/opportunities/100", "", 200)
	a.do("GET", "/api/snapshot", "", 404)
	a.do("POST", "/feedback", "{}", 403)
	for _, s := range []string{a.get("/help"), a.get("/api/contacts"), a.get("/openapi.json"), a.rpc("tools/list", "{}")} {
		for _, w := range []string{"con_email", "update_contacts", "@northwind"} {
			if strings.Contains(s, w) {
				t.Fatalf("reader exposed %s", w)
			}
		}
	}
	a.token = ""
	a.do("POST", "/feedback", `{"message":"Our reps call this renewal value","alias":"renewal value","field":"opp_amount"}`, 200)
	if strings.TrimSpace(a.get("/api/fields?q=renewal+value")) != "[]" {
		t.Fatal("unapproved feedback published")
	}
	a.do("POST", "/feedback", `{"id":1,"status":"accepted"}`, 200)
	has(t, a.get("/help?q=renewal+value"), "opp_amount")
	has(t, a.rpc("tools/call", `{"name":"help","arguments":{"query":"renewal value"}}`), "opp_amount")
	has(t, a.get("/openapi.json"), "renewal value")
}

func TestOneChangeAcrossInterfaces(t *testing.T) {
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/reading")); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "registry.json")
	src, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	change := strings.Replace(string(src), `"limit": 120`, `"limit": 12`, 1)
	if e = os.WriteFile(path, []byte(change), 0600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/help"), "Maximum 12 characters")
	has(t, a.get("/openapi.json"), `"maxLength":12,`)
	has(t, a.rpc("tools/list", "{}"), `"maxLength":12,`)
	a.do("PATCH", "/api/books/1", `{"bok_version":1,"bok_title":"A very long book name"}`, 422)
	a.do("PATCH", "/api/books/1", `{"bok_version":1,"bok_title":"Emma"}`, 200)
	has(t, a.get("/books"), "Emma")
	if e = os.WriteFile(path, []byte(strings.Replace(change, "bok_aut_fk", "bok_xyz_fk", 1)), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = bk.Open(bk.Options{Dir: dir}); e == nil {
		t.Fatal("unresolved foreign key accepted")
	}
}
func TestConcurrentWriters(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/reading"})
	ch := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("PATCH", "http://localhost/api/books/1", strings.NewReader(`{"bok_version":1,"bok_status":"Reading"}`))
			a.h.ServeHTTP(w, r)
			ch <- w.Code
		}()
	}
	x, y := <-ch, <-ch
	if !(x == 409 && y == 200 || x == 200 && y == 409) {
		t.Fatal(x, y)
	}
}
