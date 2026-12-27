package binnenkern_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// aimingHouse has goals for sales by person, group and kind of good.
var aimingHouse = []string{
	`{"route":"teams"`, `{"route":"goals","table":"goal_gol","fields":[{"name":"gol_id","label":"id","type":"integer","description":"A field."},{"name":"gol_version","label":"version","type":"integer","description":"A field."},{"name":"gol_name","label":"Period","type":"string","description":"A field.","pattern":"^[0-9]{4}(-(Q[1-4]|0[1-9]|1[0-2]))?$","within":["gol_usr_fk","gol_grp_fk","gol_kind"]},{"name":"gol_usr_fk","label":"person","type":"integer","description":"A field.","optional":true},{"name":"gol_grp_fk","label":"group","type":"integer","description":"A field.","optional":true},{"name":"gol_kind","label":"kind","type":"string","enum":["Tool","Rope"],"description":"A field.","optional":true},{"name":"gol_amount","label":"Goal","type":"number","unit":"USD","description":"A field."}]},{"route":"teams"`,
	`"None":"Nobody"}]}}`, `"None":"Nobody"}],"Goals":{"Resource":"goals","Period":"gol_name","Amount":"gol_amount","Links":{"person":"gol_usr_fk","group":"gol_grp_fk","kind":"gol_kind"}}}}`,
	`"seller":{"Shared":["users","customers"]`, `"boss":{"Shared":["users","customers","goals"],"Pages":["customers"],"Create":["goals"],"Edit":["goals"],"Figures":{"sales":""}},"seller":{"Shared":["users","customers"]`,
}

func (a *suite) goals(path string) string {
	a.t.Helper()
	x := a.one(path)
	var out []string
	show := func(title string, g any) {
		if g, _ := g.(map[string]any); g != nil {
			out = append(out, fmt.Sprintf("%s %v/%v/%v", title, g["Amount"], g["Reached"], g["Left"]))
		}
	}
	for _, r := range x["Rows"].([]any) {
		r := r.(map[string]any)
		show(r["Title"].(string), r["Goal"])
	}
	if g, _ := x["Goals"].(map[string]any); g != nil {
		title := "All"
		if g["Summed"] == true {
			title = "Together"
		}
		show(title, g["Total"])
	}
	return strings.Join(out, "; ")
}

func TestGoalDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Goals":{"Resource":"goals"`, `"Goals":{"Resource":"goal"`, "records with its goals"},
		{`"Amount":"gol_amount"`, `"Amount":"gol_name"`, "unit of the measure"},
		{`"Amount":"gol_amount"`, `"Amount":"gol_amount","Measure":"count"`, "unit of the measure"},
		{`"Amount":"gol_amount"`, `"Amount":"gol_amount","Measure":"rate"`, "unit of the measure"},
		{`"Period":"gol_name"`, `"Period":"gol_kind"`, "one goal per period"},
		{`"group":"gol_grp_fk"`, `"group":"gol_usr_fk"`, "same subject in gol_usr_fk"},
		{`"group":"gol_grp_fk"`, `"place":"gol_grp_fk"`, "same subject in gol_grp_fk"},
		{`"within":["gol_usr_fk","gol_grp_fk","gol_kind"]`, `"within":["gol_usr_fk","gol_kind"]`, "within gol_grp_fk"},
	} {
		_, e := bk.Open(bk.Options{Dir: countingHouse(t, append(slices.Clone(aimingHouse), x[0], x[1])...), CheckOnly: true})
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestGoals(t *testing.T) {
	a, check := house(t, aimingHouse...)
	a.sale(1, 2, "2026-07-01", "Sent", sold(1, 2, 200, 120), sold(3, 10, 50, 20))
	a.sale(3, 1, "2026-07-10", "Sent", sold(2, 1, 300.10, 180.05))
	a.sale(2, 2, "2026-05-10", "Sent", sold(1, 1, 90, 60))
	a.sale(1, 2, "2025-01-10", "Sent", sold(1, 1, 100, 60))
	a.sale(1, 2, "2025-02-10", "Sent", sold(1, 1, 200, 60))
	a.sale(2, 1, "2025-02-10", "Sent", sold(3, 1, 50, 60))
	a.sale(1, 2, "2024-07-31", "Sent", sold(1, 1, 300, 60))
	goal := func(period, more string, amount float64) {
		t.Helper()
		a.do("POST", "/api/goals", fmt.Sprintf(`{"gol_name":%q,"gol_amount":%v%s}`, period, amount, more), 200)
	}
	goal("2026-07", "", 1000)
	goal("2026-07", `,"gol_usr_fk":2`, 500)
	goal("2026-08", `,"gol_usr_fk":2`, 100)
	goal("2026-07", `,"gol_usr_fk":3`, 80)
	goal("2026-07", `,"gol_kind":"Tool"`, 400)
	goal("2026-07", `,"gol_kind":"Tool","gol_usr_fk":2`, 250)
	goal("2026-Q3", `,"gol_grp_fk":1`, 750)
	a.do("POST", "/api/goals", `{"gol_name":"2026-07","gol_usr_fk":2,"gol_amount":1}`, 422)
	const july = "analyses/sales?period=2026-07"
	asked := []string{}
	for _, x := range [][2]string{
		{july + "&by=person", "Bo 500/50/250; Cy 80/0/80; All 1000/55.01/449.9"},
		{july + "&by=customer", "All 1000/55.01/449.9"},
		{july + "&by=kind", "Tool 400/125.025/0; All 1000/55.01/449.9"},
		// What two subjects share has goals of its own.
		{july + "&by=kind&person=2", "Tool 250/80/50; All 500/50/250"},
		{july + "&by=person&kind=Tool", "Bo 250/80/50; All 400/125.025/0"},
		{july + "&by=person&kind=Rope", ""},
		// A quarter adds up its months, and one without a goal adds its rows.
		{"analyses/sales?period=2026-Q3&by=person", "Bo 600/41.666667/350; Cy 80/0/80; All 1000/55.01/449.9"},
		{"analyses/sales?period=2026-Q3&by=group", "Dealers 750/33.333333/500; All 1000/55.01/449.9"},
		{"analyses/sales?period=2026-08&by=person", "Bo 100/0/100; Together 100/0/100"},
		{"analyses/sales?period=2026-07-01..2026-07-31&by=person", ""},
	} {
		if got := a.goals(x[0]); got != x[1] {
			t.Errorf("%s\n got %s\nwant %s", x[0], got, x[1])
		}
		asked = append(asked, "/api/"+x[0])
	}
	csv := a.get("/api/" + july + "&by=person&format=csv")
	has(t, csv, "Goal\r\n", ",500.00\r\n", ",80.00\r\n")

	// Who sees only own figures sees only own goals.
	a.token = "seller"
	for _, x := range [][2]string{
		{july + "&by=person", "Bo 500/50/250; All 500/50/250"},
		{july + "&by=kind", "Tool 250/80/50; All 500/50/250"},
		{"analyses/sales?period=2026-Q3&by=group", "All 600/41.666667/350"},
	} {
		if got := a.goals(x[0]); got != x[1] {
			t.Errorf("seller %s\n got %s\nwant %s", x[0], got, x[1])
		}
	}
	a.do("POST", "/api/analyses/sales", `{"divide":"2026-Q3","only":{"group":1}}`, 403)
	a.token = "admin"
	check(asked...)

	// Dividing a year gives each month its part, to the cent.
	months := func(year, more string) (out []float64) {
		t.Helper()
		for i := range 12 {
			x := a.one(fmt.Sprintf("analyses/sales?period=%s-%02d%s", year, i+1, more))
			g, _ := x["Goals"].(map[string]any)["Total"].(map[string]any)
			if g == nil {
				out = append(out, -1)
			} else {
				out = append(out, g["Amount"].(float64))
			}
		}
		return
	}
	divide := func(in string, status int, words ...string) {
		t.Helper()
		has(t, a.do("POST", "/api/analyses/sales", in, status), words...)
	}
	divide(`{"divide":"2027"}`, 422, "set the goal for 2027 first")
	divide(`{"divide":"2027-03"}`, 422, "a year or a quarter")
	divide(`{"divide":"2027","like":"luck"}`, 422, "even or like")
	divide(`{"divide":"2027","only":{"good":1}}`, 422, "no goals by good")
	goal("2027", "", 1000)
	divide(`{"divide":"2027"}`, 200, `"added":12`)
	if got := fmt.Sprint(months("2027", "")); got != "[83.33 83.34 83.33 83.33 83.34 83.33 83.33 83.34 83.33 83.33 83.34 83.33]" {
		t.Error(got)
	}
	divide(`{"divide":"2027"}`, 422, "12 parts of 2027")
	divide(`{"divide":"2027","replace":true}`, 200, `"changed":0`)
	// Like the year before: what is over in 2026, and before that 2025. July
	// takes 2025, in which nothing was sold.
	goal("2027", `,"gol_usr_fk":2`, 900)
	goal("2027-Q2", `,"gol_usr_fk":2`, 5)
	divide(`{"divide":"2027","only":{"person":2},"like":"before","replace":true}`, 200, `"added":12`, `"changed":1`)
	if got := fmt.Sprint(months("2027", "&person=2")); got != "[0 0 0 0 900 0 0 0 0 0 0 0]" {
		t.Error(got)
	}
	if got := a.goals("analyses/sales?period=2027-Q2&by=kind&person=2"); got != "All 900/0/900" {
		t.Error("the quarter follows its months: " + got)
	}
	goal("2026", `,"gol_kind":"Tool"`, 1000)
	divide(`{"divide":"2026","only":{"kind":"Tool"},"like":"before","replace":true}`, 200)
	if got := fmt.Sprint(months("2026", "&kind=Tool")); got != "[333.33 666.67 0 0 0 0 0 0 0 0 0 0]" {
		t.Error(got)
	}
	goal("2027", `,"gol_kind":"Rope","gol_grp_fk":1,"gol_usr_fk":3`, 10)
	divide(`{"divide":"2027","only":{"kind":"Rope","group":1,"person":3},"like":"before"}`, 422, "no figures of a year earlier")
	// What began last May says nothing about the months before.
	a.sale(3, 4, "2026-05-02", "Sent", sold(1, 1, 300, 60))
	a.sale(3, 4, "2026-06-02", "Sent", sold(1, 1, 100, 60))
	goal("2027", `,"gol_usr_fk":4`, 2400)
	divide(`{"divide":"2027","only":{"person":4},"like":"before"}`, 200)
	if got := fmt.Sprint(months("2027", "&person=4")); got != "[200 200 200 200 300 100 200 200 200 200 200 200]" {
		t.Error(got)
	}

	// Who may not write goals cannot divide them.
	a.token = "chief"
	divide(`{"divide":"2027","replace":true}`, 403)
}
