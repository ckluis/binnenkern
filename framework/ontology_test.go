package binnenkern_test

import (
	bk "github.com/ckluis/binnenkern/framework"
	"strings"
	"testing"
)

func TestBusinessGraph(t *testing.T) {
	a := open(t, bk.Options{Dir: "../apps/fieldwork"})
	has(t, a.get("/ontology?node=opp_amount"), "metric:forecast.attainment", "component:opportunity-table")
	has(t, a.get("/studio"), "Change impact", "</html>")
	has(t, a.get("/studio?node=field:opp_amount"), "Change impact", "Relationship directory", "</html>")
	has(t, a.rpc("tools/call", `{"name":"ontology","arguments":{"node":"opp_stage"}}`), "workflow:onboard", "concept:opportunities.open")
	input := `{"from":"opportunities","concept":"open","group":"opp_acc_fk.acc_name","sum":"opp_amount"}`
	resp := a.do("POST", "/query", input, 200)
	has(t, resp, "Northwind", `"count":9`)
	if strings.TrimSpace(resp) != a.rpc("tools/call", `{"name":"semantic_query","arguments":`+input+`}`) {
		t.Fatal("MCP parity")
	}
	a.do("POST", "/query", `{"from":"opportunities","sum":"opp_acc_fk.acc_arr"}`, 422)
	b := open(t, scopedOptions(""))
	b.token = "agent"
	if x := b.get("/ontology"); strings.Contains(x, "action:win_deal") || strings.Contains(x, "con_email") {
		t.Fatal("hidden node")
	}
	b.do("GET", "/studio", "", 404)
	b.do("POST", "/query", input, 404)
	has(t, b.do("POST", "/query", `{"from":"opportunities","concept":"open","sum":"opp_amount"}`, 200), `"count":4`)
}
