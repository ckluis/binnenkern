package binnenkern_test

import (
	"encoding/json"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestGuidedDiscovery(t *testing.T) {
	for _, dir := range []string{"fieldwork", "dispatch", "reading"} {
		t.Run(dir, func(t *testing.T) {
			a := open(t, bk.Options{Dir: "../apps/" + dir})
			home := a.rpc("tools/call", `{"name":"guide","arguments":{}}`)
			has(t, home, "resources", "operationNames", "tasks", "add a new entity")
			if strings.TrimSpace(a.get("/help?mode=goal")) != home {
				t.Fatal("HTTP and MCP menus differ")
			}
			var menu struct{ Tasks, Resources, Build []struct{ Query string } }
			if json.Unmarshal([]byte(home), &menu) != nil || len(menu.Tasks) == 0 {
				t.Fatal(home)
			}
			for _, entry := range append(append(menu.Tasks, menu.Resources...), menu.Build...) {
				path := "/help?q=" + url.QueryEscape(entry.Query)
				got := a.get(path)
				if strings.Contains(got, `"unanswered":true`) {
					t.Errorf("dead end %s", entry.Query)
				}
				supportHTML(t, a, path)
			}
			has(t, a.get("/help?q=How+do+I+add+an+entity"), "registry.json")
			if got := a.rpc("tools/call", `{"name":"run_checks","arguments":{"topics":true}}`); got != strings.TrimSpace(a.get("/api/checks?topics=1")) || !strings.Contains(got, "phrases exercised") || strings.Contains(got, `"pass":false`) {
				t.Fatal(got)
			}
			has(t, a.get("/app/help?mode=fields"), "description")
			has(t, a.rpc("resources/read", `{"uri":"binnenkern://help"}`), "operationNames")
			has(t, a.get("/help"), "Inspect record", "Build with Binnenkern")
		})
	}
	a := open(t, scopedOptions(""))
	a.token = "agent"
	m := a.do("POST", "/mcp?focus=guide", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200)
	var list struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if json.Unmarshal([]byte(m), &list) != nil || len(list.Result.Tools) != 8 {
		t.Fatal(m)
	}
	for _, name := range []string{"guide", "ask", "explain", "explore", "plan", "execute", "feedback", "inspect"} {
		has(t, m, `"name":"`+name+`"`)
	}
	for _, s := range []string{a.get("/help"), a.get("/help?mode=guide"), a.rpc("tools/call", `{"name":"explore","arguments":{}}`), a.rpc("resources/list", "{}")} {
		if strings.Contains(s, "win_deal") || strings.Contains(s, "binnenkern://framework") || strings.Contains(s, "registry.json") {
			t.Fatal("restricted discovery")
		}
	}
	a.do("GET", "/help?mode=framework", "", 403)
	a.token = "r1"
	has(t, a.get("/help?q=Why+can%27t+I+complete+task+301"), "complete_task", "access")
	has(t, a.get("/help?q=why+deal+100"), "win_deal", "access")
	has(t, a.get("/help?q=opp_amount"), "field:opp_amount", "impact")
	has(t, a.get("/help?q=won&previous=How+do+I+close+a+deal"), "act_win_deal")
}
func TestGuidedPlan(t *testing.T) {
	o := scopedOptions(os.Getenv("BK_GUIDE_TEST_DATABASE"))
	o.InitDatabase = o.DatabaseURL != ""
	a := open(t, o)
	a.token = "r1"
	plan := a.rpc("tools/call", `{"name":"plan","arguments":{"action":"win_deal","id":100}}`)
	var p struct{ Receipt string }
	if json.Unmarshal([]byte(plan), &p) != nil || p.Receipt == "" {
		t.Fatal(plan)
	}
	has(t, plan, "Sales stage", "Proposal", "Closed won", "May create tasks")
	has(t, a.rpc("tools/call", `{"name":"plan","arguments":{"action":"log_call","id":100,"inputs":{"message":"sensitive draft"}}}`), "May add an activity entry")
	has(t, a.get("/help?resource=opportunities&id=100"), `"version":1`)
	admin := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, admin.rpc("tools/call", `{"name":"plan","arguments":{"action":"apply_discount","id":100}}`), "$185,000", "$157,250")
	has(t, admin.get("/api/opportunities/100"), `"opp_amount":185000`, `"opp_version":1`)

	execute := func(confirm bool, receipt string, fail bool) {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"execute","arguments":{"action":"win_deal","id":100,"receipt":%q,"confirm":%t}}}`, receipt, confirm)
		has(t, a.do("POST", "/mcp?focus=guide", body, 200), fmt.Sprintf(`"isError":%t`, fail))
	}
	execute(false, p.Receipt, true)
	execute(true, "changed", true)
	a.token = "agent"
	execute(true, p.Receipt, true)
	a.token = "r1"
	execute(true, p.Receipt, false)
	execute(true, p.Receipt, true)
	has(t, a.get("/help?q=Why+can%27t+I+complete+task+301"), "On hold", `"status":"blocked"`)
	a = open(t, bk.Options{Dir: "../apps/dispatch"})
	for _, inputs := range []string{"{}", `{"ord_tec_owner_fk":9999}`} {
		has(t, a.rpc("tools/call", `{"name":"plan","arguments":{"action":"dispatch","id":401,"inputs":`+inputs+`}}`), "needs_input")
	}
	has(t, a.rpc("tools/call", `{"name":"plan","arguments":{"action":"dispatch","id":401,"inputs":{"ord_tec_owner_fk":2}}}`), "receipt")
}
func TestGuidedFeedback(t *testing.T) {
	o := scopedOptions("")
	o.Identities = append(o.Identities, bk.Identity{Login: "admin", Role: "admin", User: 1, Secret: "review"})
	a := open(t, o)
	a.token = "r1"
	var x struct{ Suggestion json.RawMessage }
	answer := a.get("/help?q=How+do+I+sign+off+a+sale")
	if json.Unmarshal([]byte(answer), &x) != nil || x.Suggestion == nil {
		t.Fatal(answer)
	}
	has(t, a.rpc("tools/call", `{"name":"feedback","arguments":`+string(x.Suggestion)+`}`), `"id":1`)
	a.token = "r2"
	a.do("GET", "/help?retry=1", "", 404)
	has(t, a.do("POST", "/mcp?focus=guide", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"guide","arguments":{"retry":1}}}`, 200), `"isError":true`)
	if strings.Contains(a.get("/feedback"), "sign off") {
		t.Fatal("cross-user feedback")
	}
	a.token = "review"
	has(t, supportHTML(t, a, "/feedback"), "Suggested test for rep")
	a.do("POST", "/feedback", `{"id":1,"status":"draft"}`, 200)
	resolve := `{"id":1,"status":"resolved","resolution":"Added a reviewed phrase."}`
	a.do("POST", "/feedback", resolve, 422)
	a.do("POST", "/feedback", `{"level":"action","target":"win_deal","message":"Use this synonym","alias":"sign off a sale"}`, 200)
	a.do("POST", "/feedback", `{"id":2,"status":"accepted"}`, 200)
	a.do("POST", "/feedback", resolve, 200)
	a.token = "r1"
	has(t, supportHTML(t, a, "/feedback"), "Try this question again", "Added a reviewed phrase")
	has(t, a.get("/help?retry=1"), "act_win_deal")
	if a.rpc("tools/call", `{"name":"guide","arguments":{"retry":1}}`) != strings.TrimSpace(a.get("/help?retry=1")) {
		t.Fatal("retry answers differ")
	}
	has(t, a.rpc("tools/call", `{"name":"guide","arguments":{"section":"feedback"}}`), "resolved")
	has(t, supportHTML(t, a, "/feedback"), "Still blocked")
	retry := `{"retest":1,"review":1,"outcome":"still_blocked"}`
	a.token = "r2"
	a.do("POST", "/feedback", retry, 404)
	a.token = "r1"
	a.do("POST", "/feedback", retry, 200)
	a.token = "review"
	a.do("POST", "/feedback", resolve, 200)
	a.token = "r1"
	a.do("POST", "/feedback", retry, 409)
	has(t, a.rpc("tools/call", `{"name":"feedback","arguments":{"retest":1,"review":2,"outcome":"fixed"}}`), `"verified":true`)
	has(t, supportHTML(t, a, "/feedback"), "Confirmed by reporter")
}

func TestGuidanceOutcomes(t *testing.T) {
	a := open(t, scopedOptions(""))
	a.token = "r1"
	for q, want := range map[string]string{"Delete deal 100": "unknown", "Change close date on deal 100": "unknown", "Export deal 100": "unknown", "I didn't win a deal": "ambiguous", "How do I close a deal as won or lost?": "ambiguous", "How do I close a deal as lost?": "available", "Log a call on deal 100": "available"} {
		got := strings.TrimSpace(a.get("/help?mode=goal&q=" + url.QueryEscape(q)))
		other := a.rpc("tools/call", fmt.Sprintf(`{"name":"ask","arguments":{"query":%q}}`, q))
		if got != other || !strings.Contains(got, `"status":"`+want+`"`) || strings.Contains(got, "act_win_deal") {
			t.Errorf("%s: HTTP %s MCP %s", q, got, other)
		}
	}
	for token, owner := range map[string]string{"r1": "rep", "leader": "manager"} {
		a.token = token
		body := a.get("/api/quality")
		var issues []struct {
			Owner             string
			Count, Population int
		}
		if json.Unmarshal([]byte(body), &issues) != nil || len(issues) == 0 {
			t.Fatal(body)
		}
		for _, issue := range issues {
			if issue.Owner != owner || issue.Count > issue.Population {
				t.Fatal(body)
			}
		}
	}
	a.token = "r1"
	has(t, supportHTML(t, a, "/app/opportunities"), "Views", "Sort")
	has(t, supportHTML(t, a, "/app/contacts"), "Contact #201")
	has(t, supportHTML(t, a, "/app/opportunities?mode=board"), "Show empty stages", "$383,000", "Target close date")
	a.do("GET", "/api/checks?topics=1", "", 404)
}
