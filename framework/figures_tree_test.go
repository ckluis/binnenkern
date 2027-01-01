package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// What is below something in a tree counts for it too, in figures and in
// budgets.
func TestFiguresOfATree(t *testing.T) {
	above := func(name, prefix string) (string, string) {
		old := fmt.Sprintf(`{"name":"%s_name","label":"name","type":"string","description":"A field."}`, prefix)
		return old, old + fmt.Sprintf(`,{"name":"%s_%s_above_fk","label":"Above","type":"integer","description":"A field.","optional":true}`, prefix, prefix)
	}
	g, groups := above("groups", "grp")
	m, teams := above("teams", "tem")
	a, check := house(t, g, groups, m, teams, `"Lines":{`, `"Trees":{"groups":{"Parent":"grp_grp_above_fk"},"teams":{"Parent":"tem_tem_above_fk"}},"Lines":{`)
	// Dealers, with Large and Small below it, and Very small below that.
	for _, x := range []string{`"Large","grp_grp_above_fk":1`, `"Small","grp_grp_above_fk":1`, `"Very small","grp_grp_above_fk":3`} {
		a.do("POST", "/api/groups", `{"grp_name":`+x+`}`, 200)
	}
	a.do("PATCH", "/api/customers/2", `{"cus_version":1,"cus_grp_fk":4}`, 200)
	a.do("POST", "/api/customers", `{"cus_name":"Port","cus_grp_fk":2}`, 200)
	for customer, amount := range map[int]int{1: 10, 2: 20, 3: 40, 4: 80} {
		a.do("POST", "/api/sales", fmt.Sprintf(`{"sal_cus_fk":%d,"sal_day":"2026-07-02","sale_lines":[{"sln_god_fk":1,"sln_count":1,"sln_amount":%d}]}`, customer, amount), 200)
	}
	read := func(ask string) (out string) {
		t.Helper()
		var v struct {
			Rows []struct {
				Title          string
				Depth          int
				Values, Direct map[string]float64
			}
			Rest     *struct{ Values map[string]float64 }
			Measures []struct{ Now float64 }
		}
		if e := json.Unmarshal([]byte(a.get("/api/analyses/sales?by=group&period=2026-07&compare=none&"+ask)), &v); e != nil {
			t.Fatal(e)
		}
		for _, x := range v.Rows {
			out += fmt.Sprintf("%s%s %v", strings.Repeat("-", x.Depth), x.Title, x.Values["net"])
			if x.Direct != nil {
				out += fmt.Sprintf(" (%v)", x.Direct["net"])
			}
			out += ", "
		}
		if v.Rest != nil {
			out += fmt.Sprintf("rest %v, ", v.Rest.Values["net"])
		}
		return out + fmt.Sprint(v.Measures[0].Now)
	}
	for ask, want := range map[string]string{
		"":           "Dealers 110 (10), -Large 80, -Small 20 (0), --Very small 20, Without group 40, 150",
		"group=3":    "Small 20 (0), -Very small 20, 20",
		"group=4":    "Very small 20, 20",
		"limit=2":    "Dealers 110 (10), -Large 80, rest 40, 150",
		"customer=2": "Dealers 20 (0), -Small 20 (0), --Very small 20, 20",
	} {
		if got := read(ask); got != want {
			t.Errorf("%s: %s, not %s", ask, got, want)
		}
	}
	has(t, a.get("/api/analyses/sales?by=group&period=2026-07&compare=none&format=csv"), "Dealers,110", "Dealers / Small / Very small,20")
	check("/api/analyses/sales?by=group&period=2026-07", "/api/analyses/sales?by=customer&group=3&period=2026-07")

	// A budget of a team holds the teams below it.
	a.do("PATCH", "/api/teams/2", `{"tem_version":1,"tem_tem_above_fk":1}`, 200)
	a.do("POST", "/api/budgets", `{"bud_name":"North","bud_tem_fk":1,"bud_from":"2026-01-01","bud_until":"2026-12-31","budget_lines":[{"bul_act_fk":2,"bul_amount":100}]}`, 200)
	book := func(team, amount, status int) string {
		return a.do("POST", "/api/books", fmt.Sprintf(`{"bok_act_fk":2,"bok_tem_fk":%d,"bok_day":"2026-07-01","bok_amount":%d}`, team, amount), status)
	}
	book(1, 30, 200)
	book(2, 70, 200)
	has(t, book(2, 1, 422), "$1.00 over the budget for Travel, North")
	has(t, a.get("/api/envelopes/budget"), `"Used":100`)
	check("/api/envelopes/budget")
}

// A source can keep to a view of one of its subjects, and leave out measures
// that it says nothing about.
func TestFiguresKeepToAView(t *testing.T) {
	const back = `{"Resource":"backs","Date":"bak_day",`
	const views, kinds = `"Views":{`, `"Views":{"customers":{"dealers":[{"Field":"cus_grp_fk","Op":"present"}],"others":[{"Field":"cus_grp_fk","Op":"missing"}]},`
	const sent = `{"Resource":"sale_lines","Scope":"sent",`
	change := []string{views, kinds, sent, sent + `"Of":{"customer":"dealers"},`, back + `"Sums":{"net":"-bak_amount","count":"-bak_count","cost":"-bak_cost"}`, back + `"Of":{"customer":"others"},"Sums":{"net":"-bak_amount"}`}
	a, check := house(t, change...)
	for customer, amount := range map[int]int{1: 10, 2: 20, 3: 40} {
		a.do("POST", "/api/sales", fmt.Sprintf(`{"sal_cus_fk":%d,"sal_day":"2026-07-02","sale_lines":[{"sln_god_fk":1,"sln_count":1,"sln_amount":%d,"sln_cost":1}]}`, customer, amount), 200)
		a.do("POST", "/api/backs", fmt.Sprintf(`{"bak_cus_fk":%d,"bak_day":"2026-07-03","bak_count":1,"bak_amount":%d,"bak_cost":1}`, customer, amount/10), 200)
	}
	for ask, want := range map[string]string{
		"by=customer":            "customer,Net,Units,Cost,Margin,Margin %\r\nMill,20.00,1,1.00,19.00,95\r\nHarbor,10.00,1,1.00,9.00,90\r\nWalk in,-4.00,0,0.00,-4.00,\r\n",
		"by=customer&customer=3": "customer,Net,Units,Cost,Margin,Margin %\r\nWalk in,-4.00,0,0.00,-4.00,\r\n",
		"by=good&customer=1":     "good,Net,Units,Cost,Margin,Margin %\r\nSaw,10.00,1,1.00,9.00,90\r\n",
		"by=customer&group=1":    "customer,Net,Units,Cost,Margin,Margin %\r\nMill,20.00,1,1.00,19.00,95\r\nHarbor,10.00,1,1.00,9.00,90\r\n",
	} {
		got := strings.TrimPrefix(a.get("/api/analyses/sales?period=2026-07&compare=none&format=csv&"+ask), "\ufeff")
		if !strings.EqualFold(got, want) {
			t.Errorf("%s: %q, not %q", ask, got, want)
		}
	}
	check("/api/analyses/sales?by=customer&period=2026-07")
}
