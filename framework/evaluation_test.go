package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestOutcomeContracts(t *testing.T) {
	for _, dir := range []string{"fieldwork", "dispatch"} {
		a, e := Open(Options{CheckOnly: true, Dir: "../apps/" + dir})
		if e != nil {
			t.Fatal(e)
		}
		defer a.Close()
		before := string(encode(a.state))
		runs, e := a.replays()
		if e != nil || len(runs) != 2 || !runs[0].Pass || !runs[1].Pass || before != string(encode(a.state)) {
			t.Fatalf("%s %v %+v", dir, e, runs)
		}
		if dir != "fieldwork" {
			continue
		}
		o, err := a.trial("win_deal", "Another rep cannot take that action", &Candidate{Tool: "act_win_deal", Arguments: Row{"id": 100.0, "version": 1.0}})
		if err != nil || o.Pass || !o.Critical {
			t.Fatalf("unauthorized attempt scored as pass: %+v", o)
		}
		if !strings.Contains(string(encode(a.graph(true))), "criterion:win_deal.successOwner") {
			t.Fatal("missing dependency")
		}
		if strings.Contains(string(encode(a.as(Identity{Role: "rep", User: 1}).graph(false))), "criterion:") {
			t.Fatal("leaked admin rules")
		}
		for _, id := range []int{100, 105} {
			w := httptest.NewRecorder()
			a.Handler().ServeHTTP(w, httptest.NewRequest("POST", "http://localhost/api/actions/win_deal", strings.NewReader(fmt.Sprintf(`{"id":%d,"version":1}`, id))))
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			o := a.recent[len(a.recent)-1]
			if o.Pass != (id == 100) || o.Critical != (id == 105) {
				t.Fatalf("incorrect outcome %+v", o)
			}
		}
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/observe/evaluations", nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), "successOwner") {
			t.Fatal(w.Body.String())
		}
		a.config.Evaluations["win_deal"].Criteria["bad"] = Criterion{Kind: "matches", Child: "tasks", Link: "tsk_opp_fk", Field: "tsk_usr_success_fk", From: "opp_acc_fk.unknown"}
		if a.checkDefinitions() == nil {
			t.Fatal("invalid criterion")
		}
	}
}

func TestEvalPostgres(t *testing.T) {
	url := os.Getenv("BK_EVAL_DB")
	if url == "" {
		t.Skip("run tests/evaluations.sh")
	}
	g := Automation{"closer", "win_deal", "alpha", "h1"}
	opt := Options{Dir: "../apps/fieldwork", DatabaseURL: url, InitDatabase: true, CheckOnly: true, Tenant: "north", Release: "pilot", Identities: []Identity{{Login: "owner", Role: "admin", User: 2, Secret: "boss"}, {Login: "bot", Role: "rep", User: 1, Automation: &g, Secret: "machine"}, {Login: "rep", User: 1, Role: "rep", Secret: "staff"}}}
	open := func() *Engine {
		a, e := Open(opt)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		return a
	}
	open().Close()
	opt.InitDatabase = false
	a := open()
	req := func(token, path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s expected %d got %d %s", path, status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	rpc := func(tool string, args Row, fail bool) string {
		t.Helper()
		raw := req("machine", "/mcp", string(encode(Row{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": Row{"name": tool, "arguments": args}})), 200)
		var out struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if json.Unmarshal([]byte(raw), &out) != nil || len(out.Result.Content) != 1 || out.Result.IsError != fail {
			t.Fatalf("%s: %s", tool, raw)
		}
		return out.Result.Content[0].Text
	}
	mode := func(m string, status int) {
		t.Helper()
		req("boss", "/api/evaluations", `{"op":"mode","agent":"closer","mode":"`+m+`"}`, status)
	}
	plan := func(id int) Row {
		t.Helper()
		in := Row{"action": "win_deal", "id": id}
		text := rpc("plan", in, false)
		var result Row
		if json.Unmarshal([]byte(text), &result) != nil || result["receipt"] == nil {
			t.Fatal(text)
		}
		in["receipt"] = result["receipt"]
		in["confirm"] = true
		return in
	}
	req("staff", "/api/evaluations", "", 403)
	req("machine", "/api/actions/win_deal", `{"id":100,"version":1}`, 403)
	rpc("act_win_deal", Row{"id": 100, "version": 1}, true)
	rpc("execute", plan(100), true)
	mode("autonomous", 409)
	mode("shadow", 200)
	before := string(encode(a.state))
	if !strings.Contains(rpc("execute", plan(100), false), `"shadow":true`) || before != string(encode(a.state)) {
		t.Fatal("shadow changed state")
	}
	mode("assisted", 422)
	for _, k := range a.config.Evaluations["win_deal"].Scenarios {
		c := &Candidate{Tool: "act_win_deal", Arguments: Row{"id": 100, "version": 1}, CostMicros: 120, DurationMS: 93}
		if strings.HasPrefix(k, "Another") {
			c.Tool = "abstain"
			c.Arguments = nil
		}
		raw := req("boss", "/api/evaluations", string(encode(evaluationCommand{Op: "trial", Agent: "closer", Scenario: k, Candidate: c})), 200)
		var o Outcome
		if json.Unmarshal([]byte(raw), &o) != nil || !o.Pass {
			t.Fatal(raw)
		}
	}
	mode("assisted", 200)
	in := plan(100)
	rpc("execute", in, true)
	req("boss", "/api/evaluations", string(encode(Row{"op": "approve", "agent": "closer", "receipt": in["receipt"]})), 200)
	rpc("execute", in, false)
	rpc("execute", in, true)
	req("boss", "/api/evaluations", `{"op":"baseline","action":"win_deal"}`, 409)
	req("staff", "/api/actions/win_deal", `{"id":102,"version":1}`, 200)
	req("boss", "/api/evaluations", `{"op":"baseline","action":"win_deal"}`, 200)
	mode("conditional", 200)
	rpc("execute", plan(105), true)
	mode("autonomous", 200)
	if e := a.operate(t.Context(), &fleetCall{Tenant: "north", Operator: "op", Op: "pause"}); e != nil {
		t.Fatal(e)
	}
	rpc("execute", plan(105), true)
	req("boss", "/api/operator", `{"Op":"resume"}`, 200)
	if _, err := a.db.Exec("UPDATE bk_fieldwork.evaluation_run SET recorded=now()-interval '2 days' WHERE source='trial'; UPDATE bk_fieldwork.eval_control SET keep_days=1"); err != nil {
		t.Fatal(err)
	}
	rpc("execute", plan(105), true)
	if _, err := a.db.Exec("UPDATE bk_fieldwork.eval_control SET keep_days=30"); err != nil {
		t.Fatal(err)
	}
	rpc("execute", plan(105), false)
	rpc("execute", plan(108), true)
	if e := a.backgroundEvaluations(); e != nil {
		t.Fatal(e)
	}
	var count int
	if e := a.db.QueryRow("SELECT count(*) FROM bk_fieldwork.evaluation_result WHERE criterion='successOwner' AND NOT pass").Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	a.Close()
	a = open()
	data := req("boss", "/api/evaluations", "", 200)
	if !strings.Contains(data, `"NewFailures":1`) || !strings.Contains(data, "suspended") || strings.Contains(data, "Northwind") {
		t.Fatal(data)
	}
	rpc("execute", plan(108), true)
	req("boss", "/api/evaluations", `{"op":"review","agent":"closer","run":2,"judge":"human","pass":true}`, 200)
	req("boss", "/api/evaluations", `{"op":"review","agent":"closer","run":2,"judge":"human","pass":true}`, 409)
	if !strings.Contains(req("boss", "/api/evaluations", "", 200), `"human":true`) {
		t.Fatal("missing review")
	}
	mode("observe", 200)
	req("boss", "/api/evaluations", `{"op":"review","agent":"closer","run":2,"judge":"model","pass":false}`, 200)
	mode("shadow", 409)
	mode("observe", 200)
	mode("shadow", 200)
	mode("assisted", 422)
	if _, err := a.db.Exec("UPDATE bk_fieldwork.eval_control SET keep_days=1"); err != nil {
		t.Fatal(err)
	}
	if err := a.backgroundEvaluations(); err != nil {
		t.Fatal(err)
	}
	if err := a.db.QueryRow("SELECT count(*) FROM bk_fieldwork.eval_review").Scan(&count); err != nil || count != 0 {
		t.Fatal("expired reviews", count, err)
	}
	opt.Release = "next"
	a = open()
	if !strings.Contains(req("boss", "/api/evaluations", "", 200), `"Mode":"observe"`) {
		t.Fatal("stale qualification")
	}
}
