package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPlatform(t *testing.T) {
	dsn := os.Getenv("BK_PLATFORM_TEST_DATABASE")
	if dsn == "" {
		t.Skip("requires empty database")
	}
	expired := time.Now().Add(-time.Hour)
	o := Options{Dir: "../apps/fieldwork", DatabaseURL: dsn, Tenant: "alpha", InitDatabase: true, CheckOnly: true, Password: "editor", Identities: []Identity{{User: 2, Login: "staff", Secret: "staff", Role: "rep", Grants: map[string][]int{"opportunities": {100}}}, {User: 2, Login: "expired", Secret: "old", Role: "rep", Expires: &expired}}}
	open := func() *Engine {
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		return a
	}
	a := open()
	o.InitDatabase = false
	b := open()
	o.CheckOnly = false
	o.ReadAPI = true
	reader := open()
	o.CheckOnly = true
	o.ReadAPI = false
	o.Tenant = "beta"
	if c, e := Open(o); e == nil {
		c.Close()
		t.Fatal("tenant mismatch allowed")
	}
	o.Tenant = "alpha"
	request := func(a *Engine, user, method, path, body string) (int, string) {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		if user == "demo" {
			r.SetBasicAuth("demo", "editor")
		} else {
			r.Header.Set("Authorization", "Bearer "+user)
		}
		r.Header.Set("Content-Type", "application/json")
		if strings.Contains(path, "request=dedup") {
			r.Header.Set("Idempotency-Key", "client-message-001")
		}
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	check := func(a *Engine, user, method, path, body string, want int, contains string) string {
		t.Helper()
		code, v := request(a, user, method, path, body)
		if code != want || !strings.Contains(v, contains) {
			t.Fatalf("%s %d %.240s", path, code, v)
		}
		return v
	}
	check(reader, "staff", "GET", "/api/opportunities/100", "", 200, "Route optimization")
	for _, srv := range []*Engine{a, reader} {
		visible := check(srv, "staff", "GET", "/api/contacts", "", 200, "con_name")
		for _, private := range []string{"con_email", "con_phone", "@northwind.example", "202-555-0110"} {
			if strings.Contains(visible, private) {
				t.Fatal("private contact data exposed by SQL projection")
			}
		}
	}
	check(reader, "staff", "POST", "/api/opportunities", "{}", 405, "")
	check(reader, "demo", "GET", "/history", "", 404, "")
	if len(reader.state.Rows) > 0 {
		t.Fatal("read API retained business rows")
	}
	check(a, "staff", "GET", "/api/capabilities?resource=opportunities&id=100", "", 200, "explicit grant")
	check(a, "staff", "GET", "/api/opportunities/100", "", 200, "Route optimization")
	check(a, "old", "GET", "/api/opportunities", "", 401, "")
	check(a, "staff", "GET", "/api/history?resource=opportunities&id=100", "", 403, "")
	check(a, "demo", "GET", "/api/opportunities?limit=1&after=100", "", 200, "Cold storage")
	check(a, "demo", "GET", "/api/opportunities?limit=-2", "", 400, "")
	var wg sync.WaitGroup
	for _, id := range []int{100, 101} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			eng := a
			if id == 101 {
				eng = b
			}
			code, v := request(eng, "demo", "PATCH", fmt.Sprintf("/api/opportunities/%d", id), fmt.Sprintf(`{"opp_version":1,"opp_amount":%d}`, id))
			if code != 200 {
				t.Errorf("parallel writes %d %s", code, v)
			}
		}()
	}
	wg.Wait()
	check(b, "demo", "PATCH", "/api/opportunities/100", `{"opp_version":1,"opp_amount":12}`, 409, "")
	check(a, "demo", "GET", "/history?resource=opportunities&id=100", "", 200, "Deal value")
	check(a, "demo", "GET", "/history", "", 200, "Inspect record")
	check(a, "demo", "GET", "/opportunities/100", "", 200, "/history?resource=opportunities")
	check(a, "demo", "GET", "/api/history?resource=opportunities&id=100&at=1", "", 200, "185000")
	check(b, "demo", "GET", "/api/history?resource=opportunities&id=100", "", 200, "PATCH /api/opportunities/100")
	check(a, "demo", "GET", "/api/changes?consumer=sync", "", 200, "baseline")
	check(a, "demo", "POST", "/api/changes/ack?consumer=sync", `{"previous":0,"revision":3}`, 200, "3")
	check(a, "demo", "POST", "/api/changes/ack?consumer=sync", `{"previous":0,"revision":3}`, 409, "")
	check(b, "demo", "GET", "/api/changes?consumer=sync", "", 200, "[]")
	// What is no step forward leaves the place where the reader was.
	for _, body := range []string{`{"previous":3,"revision":3}`, `{"previous":3,"revision":2}`, `{"previous":-1,"revision":4}`, `{"previous":3,"revision":3.5}`, `{"revision":"4","previous":3}`, `{`, `{"previous":3,"revision":4}{}`} {
		check(a, "demo", "POST", "/api/changes/ack?consumer=sync", body, 400, "")
	}
	check(a, "demo", "POST", "/api/changes/ack?consumer=No+name", `{"previous":0,"revision":3}`, 400, "")
	check(a, "demo", "POST", "/api/changes/ack?consumer=sync", `{"previous":3,"revision":99}`, 409, "")
	check(a, "demo", "GET", "/api/changes/ack?consumer=sync", "", 405, "")
	check(a, "demo", "GET", "/api/changes?consumer=sync&after=1", "", 400, "")
	check(a, "demo", "GET", "/api/changes?after=-1", "", 400, "")
	check(a, "demo", "GET", "/api/changes?after=x", "", 400, "")
	for _, at := range []string{"0", "-1", "x"} {
		check(a, "demo", "GET", "/api/history?resource=opportunities&id=100&at="+at, "", 400, "")
	}
	check(b, "demo", "GET", "/api/changes?consumer=sync", "", 200, "[]")
	check(a, "demo", "POST", "/feedback", `{"field":"opp_amount","message":"clarify size"}`, 200, "clarify")
	check(b, "demo", "GET", "/api/improvements", "", 200, "opp_amount")
	check(b, "demo", "GET", "/review", "", 200, "Review #1")
	var state []Row
	json.Unmarshal([]byte(check(a, "demo", "GET", "/api/opportunities?limit=2", "", 200, "opp_amount")), &state)
	if len(state) != 2 || num(state[0]["opp_amount"]) != 100 || num(state[1]["opp_amount"]) != 101 {
		t.Fatal(state)
	}
	check(a, "demo", "POST", "/api/actions/log_call?request=dedup", `{"id":101,"version":2,"message":"Reached owner"}`, 200, "opp_version")
	check(b, "demo", "POST", "/api/actions/log_call?request=dedup", `{"id":101,"version":2,"message":"Reached owner"}`, 200, "replayed")
	check(b, "demo", "POST", "/api/actions/log_call?request=dedup", `{"id":101,"version":2,"message":"Different"}`, 409, "")
	check(b, "demo", "GET", "/api/diagnostics", "", 200, "suggestion")
	check(b, "demo", "POST", "/feedback", `{"id":1,"status":"draft"}`, 200, "accepted")
	check(a, "demo", "GET", "/api/checks", "", 200, "Feedback #1")
	var pkg Snapshot
	if err := strictJSON(encode(a.snapshotModel()), &pkg); err != nil {
		t.Fatal(err)
	}
	pkg.Config.Workflows["review_call"] = Flow{Resource: "opportunities", On: "Call", Steps: []Step{{Approve: "rep"}, {Emit: "A second rep reviewed the call"}}}
	pkg.Config.Views["opportunities"]["small"] = []Condition{{Field: "opp_amount", Op: "lte", Values: []string{"99"}}}
	p := pkg.Config.Policies["rep"]
	p.Gates = map[string]ActionGate{"win_deal": {Scope: "small", Explanation: "Manager approval required"}}
	pkg.Config.Policies["rep"] = p
	for i, r := range pkg.Model {
		if r.Route == "opportunities" {
			pkg.Model[i].Fields = append(r.Fields, Field{Name: "opp_region", Label: "Region", Description: "Territory for routing", Optional: true, Type: "string"})
		}
	}
	pkg.Model = append(pkg.Model, Resource{Table: "project_prj", Fields: []Field{
		{Name: "prj_id", Label: "ID", Description: "Identifier", Type: "integer"},
		{Name: "prj_version", Label: "Version", Description: "Edit version", Type: "integer"},
		{Name: "prj_name", Label: "Name", Description: "Display title", Type: "string"},
		{Name: "prj_opp_fk", Label: "Deal", Description: "Source opportunity", Type: "integer"},
	}})
	if _, err := a.publish(pkg, a.version, "test", "reject"); err == nil {
		t.Fatal("regular publication changed schema")
	}
	if _, err := a.publishPlan(pkg, a.version, "test", "extension", true); err != nil {
		t.Fatal(err)
	}
	check(a, "demo", "PATCH", "/api/opportunities/100", `{"opp_version":2,"opp_region":"East"}`, 200, "East")
	check(a, "demo", "POST", "/api/projects", `{"prj_name":"Kickoff","prj_opp_fk":100}`, 200, "Kickoff")
	check(b, "staff", "GET", "/help?resource=opportunities&id=100", "", 200, "Manager approval required")
	check(b, "staff", "GET", "/api/capabilities?resource=opportunities&id=100", "", 200, "Manager approval required")
	check(b, "staff", "POST", "/api/actions/win_deal", `{"id":100,"version":3}`, 403, "")
	check(b, "demo", "POST", "/query", `{"from":"opportunities","concept":"small"}`, 200, `"count":0`)
	check(reader, "demo", "GET", "/api/projects/1", "", 200, "Kickoff")
	check(b, "demo", "GET", "/api/projects/1", "", 200, "Kickoff")
	if b.state.find("opportunities", 100)["region"] != "East" {
		t.Fatal("new field missed by follower")
	}
	check(open(), "demo", "GET", "/api/projects/1", "", 200, "Kickoff")
	if _, err := a.Catalog("install", "../apps/fieldwork/packages/projects.json", a.version, 0); err == nil {
		t.Fatal("package overwrote local field metadata")
	}
	check(a, "demo", "POST", "/api/actions/log_call", `{"id":100,"version":3,"message":"Review this contact"}`, 200, "opp_version")
	var pending []Row
	json.Unmarshal([]byte(check(b, "staff", "GET", "/api/approvals", "", 200, "review_call")), &pending)
	if len(pending) != 1 {
		t.Fatalf("pending: %v", pending)
	}
	decision := pending[0]
	decision["decision"] = "approve"
	check(b, "staff", "GET", "/approvals", "", 200, "Route optimization")
	check(a, "demo", "POST", "/api/approvals", string(encode(decision)), 403, "")
	check(b, "staff", "POST", "/api/approvals", string(encode(decision)), 200, "saved")
	check(a, "demo", "GET", "/api/workflows", "", 200, "A second rep reviewed the call")
	check(b, "staff", "POST", "/api/approvals", string(encode(decision)), 403, "")
	o.Dir = "../apps/dispatch"
	o.Identities = nil
	o.InitDatabase = true
	c := open()
	if id, e := c.Catalog("install", "../apps/dispatch/packages/lifecycle.json", c.version, 0); e != nil || id != c.version {
		t.Fatal("package replay", id, e)
	}
	o.InitDatabase = false
	d := open()
	check(c, "demo", "PATCH", "/api/orders/401", `{"ord_version":1,"ord_status":"closed","ord_note":"skip"}`, 422, "cannot move")
	check(c, "demo", "POST", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200, "assigned")
	for _, eng := range []*Engine{c, d} {
		wg.Add(1)
		go func() { defer wg.Done(); eng.tick(time.Now().Add(time.Hour)) }()
	}
	wg.Wait()
	check(c, "demo", "GET", "/api/orders/401", "", 200, `"ord_alert":true`)
	check(d, "demo", "GET", "/api/revision", "", 200, "3")
	if len(d.state.Jobs) != 1 || d.state.Jobs[0].Attempts != 1 {
		t.Fatal("timer replay", d.state.Jobs)
	}
}
