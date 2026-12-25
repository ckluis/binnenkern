package binnenkern

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var extraKinds = struct{ Clock, Closed, Day, Week string }{"Clock", "Closed", "Day", "Week"}

// shared runs the rules over times such as "2027-01-04 22:00 06:00".
func shared(t *testing.T, zone string, rules []extraRule, closed string, before int, times ...string) string {
	t.Helper()
	place, e := time.LoadLocation(zone)
	if e != nil {
		t.Fatal(e)
	}
	list := []worked{}
	for _, text := range times {
		part := strings.Fields(text)
		day, _ := dated(part[0])
		start, _ := atClock(day, part[1], place)
		end, _ := atClock(day, part[2], place)
		if part[2] <= part[1] {
			end, _ = atClock(day.AddDate(0, 0, 1), part[2], place)
		}
		list = append(list, worked{start, end, part[0]})
	}
	for i := range rules {
		rules[i].id = i + 1
		if rules[i].days == nil {
			rules[i].days = []int{1, 2, 3, 4, 5, 6, 7}
		}
	}
	out := []string{}
	for _, x := range shareExtras(rules, extraKinds, map[string]bool{closed: true}, list, before, place) {
		out = append(out, fmt.Sprintf("%d:%d+%d", x.rule.id, x.hours, x.base))
	}
	return strings.Join(out, " ")
}

func TestSharingExtras(t *testing.T) {
	night := extraRule{kind: "Clock", from: "22:00", to: "06:00", percent: 25}
	weekend := extraRule{kind: "Clock", days: []int{6, 7}, percent: 50}
	holiday := extraRule{kind: "Closed", percent: 100}
	long := extraRule{kind: "Day", above: 480, percent: 50, whole: true}
	week := extraRule{kind: "Week", above: 2400, percent: 50, whole: true}
	also := func(r extraRule) extraRule { r.also = true; return r }
	since := func(r extraRule, from, until string) extraRule { r.since, r.until = from, until; return r }
	full := []string{"2027-01-04 08:00 18:00", "2027-01-05 08:00 18:00", "2027-01-06 08:00 18:00", "2027-01-07 08:00 18:00"}
	for name, x := range map[string]struct {
		rules  []extraRule
		times  []string
		zone   string
		before int
		want   string
	}{
		"nothing worked":                       {rules: []extraRule{night}, want: ""},
		"a day without extras":                 {rules: []extraRule{night, weekend}, times: []string{"2027-01-04 09:00 17:00"}, want: ""},
		"a night over midnight":                {rules: []extraRule{night}, times: []string{"2027-01-04 20:00 07:00"}, want: "1:480+0"},
		"the end of a night that began before": {rules: []extraRule{night}, times: []string{"2027-01-04 05:00 09:00"}, want: "1:60+0"},
		"two pieces of one night":              {rules: []extraRule{night}, times: []string{"2027-01-04 21:00 23:30", "2027-01-05 00:00 02:00"}, want: "1:210+0"},
		"friday into the weekend":              {rules: []extraRule{weekend}, times: []string{"2027-01-08 22:00 06:00"}, want: "1:360+0"},
		"sunday into monday":                   {rules: []extraRule{weekend}, times: []string{"2027-01-10 22:00 06:00"}, want: "1:120+0"},
		"only the highest":                     {rules: []extraRule{night, weekend}, times: []string{"2027-01-08 22:00 06:00"}, want: "1:120+0 2:360+0"},
		"both together":                        {rules: []extraRule{also(night), weekend}, times: []string{"2027-01-08 22:00 06:00"}, want: "1:480+0 2:360+0"},
		"a night rule for fridays":             {rules: []extraRule{{kind: "Clock", days: []int{5}, from: "22:00", to: "06:00"}}, times: []string{"2027-01-08 22:00 06:00", "2027-01-09 22:00 06:00"}, want: "1:480+0"},
		"a closed day until midnight":          {rules: []extraRule{holiday}, times: []string{"2027-01-06 20:00 04:00"}, want: "1:240+0"},
		"a long day":                           {rules: []extraRule{long}, times: []string{"2027-01-04 08:00 12:00", "2027-01-04 13:00 19:30"}, want: "1:150+150"},
		"a week above the contract":            {rules: []extraRule{week}, times: append(slices.Clone(full), "2027-01-08 08:00 10:00"), want: "1:120+120"},
		"hours before the week":                {rules: []extraRule{week}, before: 2370, times: []string{"2027-01-04 08:00 09:00"}, want: "1:30+30"},
		"the hour itself is paid once":         {rules: []extraRule{long, week}, before: 2000, times: []string{"2027-01-04 08:00 18:00"}, want: "1:120+120 2:80+80"},
		"a higher rule leaves the hour itself": {rules: []extraRule{holiday, long}, times: []string{"2027-01-06 08:00 18:00"}, want: "1:600+0 2:0+120"},
		"in any order":                         {rules: []extraRule{night}, times: []string{"2027-01-05 22:00 23:00", "2027-01-04 22:00 23:00"}, want: "1:120+0"},
		"a rule that has not begun":            {rules: []extraRule{since(weekend, "2027-01-10", "")}, times: []string{"2027-01-09 10:00 11:00", "2027-01-10 10:00 11:00"}, want: "1:60+0"},
		"a rule that ended":                    {rules: []extraRule{since(weekend, "", "2027-01-09")}, times: []string{"2027-01-09 10:00 11:00", "2027-01-10 10:00 11:00"}, want: "1:60+0"},
		"the clocks go forward":                {zone: "Europe/Berlin", rules: []extraRule{night}, times: []string{"2027-03-27 22:00 06:00"}, want: "1:420+0"},
		"the clocks go back":                   {zone: "Europe/Berlin", rules: []extraRule{night}, times: []string{"2027-10-30 22:00 06:00"}, want: "1:540+0"},
		"midnight of the place":                {zone: "America/New_York", rules: []extraRule{weekend}, times: []string{"2027-01-08 20:00 02:00"}, want: "1:120+0"},
	} {
		zone := x.zone
		if zone == "" {
			zone = "UTC"
		}
		if got := shared(t, zone, x.rules, "2027-01-06", x.before, x.times...); got != x.want {
			t.Errorf("%s: %q, wanted %q", name, got, x.want)
		}
	}
}

func extraApp(t *testing.T, change ...string) string {
	const clock = `"optional":true,"pattern":"^([01][0-9]|2[0-3]):[0-5][0-9]$"`
	f := func(name, kind, more string) string {
		if more != "" {
			more = "," + more
		}
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]},`, route, table, strings.Join(append([]string{f(prefix+"_id", "integer", ""), f(prefix+"_version", "integer", "")}, fields...), ","))
	}
	model := table("rules", "rule_rul", "rul", f("rul_name", "string", ""), f("rul_kind", "string", `"enum":["Clock","Closed","Day","Week"]`), f("rul_days", "string", `"optional":true,"enum":["All","Weekend"]`), f("rul_from", "string", clock), f("rul_to", "string", clock),
		f("rul_above", "number", `"optional":true,"minimum":0`), f("rul_percent", "number", `"minimum":0`), f("rul_also", "boolean", `"default":false`), f("rul_whole", "boolean", `"default":false`), f("rul_since", "date", `"default":"2026-01-01"`), f("rul_until", "date", `"optional":true`), f("rul_used", "boolean", `"default":true`)) +
		table("more", "more_mor", "mor", f("mor_she_fk", "integer", ""), f("mor_rul_fk", "integer", ""), f("mor_percent", "number", ""), f("mor_hours", "number", ""), f("mor_whole", "number", ""))
	return rosterApp(t, append([]string{
		`[{"route":"teams"`, `[` + model + `{"route":"teams"`,
		`{"name":"sta_name"`, f("sta_gets", "boolean", `"default":false`) + `,{"name":"sta_name"`,
		`{"name":"she_week"`, f("she_sta_fk", "integer", `"optional":true`) + `,` + f("she_contract", "number", `"default":10`) + `,` + f("she_extra", "number", `"formula":"sum(mor_hours)"`) + `,{"name":"she_week"`,
		`{"name":"clk_date"`, f("clk_she_fk", "integer", `"optional":true`) + `,{"name":"clk_date"`,
		`"Stretches":{`, `"Extras":{"sheets":{"Label":"Extra pay","Scope":"approved","Times":"clock","Link":"clk_she_fk","Person":"she_sta_fk","Gets":"sta_gets","Calendar":"sta_tbl_fk","Contract":"she_contract",
			"Rules":{"Resource":"rules","Scope":"used","Sort":"rul_id","Kind":"rul_kind","Kinds":{"Clock":"Clock","Closed":"Closed","Day":"Day","Week":"Week"},"Days":"rul_days","Weekdays":{"All":[1,2,3,4,5,6,7],"Weekend":[6,7]},"From":"rul_from","To":"rul_to","Above":"rul_above","Percent":"rul_percent","Also":"rul_also","Whole":"rul_whole","Since":"rul_since","Until":"rul_until"},
			"Hours":{"Resource":"more","Link":"mor_she_fk","Rule":"mor_rul_fk","Percent":"mor_percent","Hours":"mor_hours","Whole":"mor_whole"}}},"Stretches":{`,
		`"sheets":{"open"`, `"rules":{"used":[{"Field":"rul_used","Op":"eq","Values":["true"]}]},"sheets":{"approved":[{"Field":"she_status","Op":"eq","Values":["Approved"]}],"open"`,
		`"accept":{`, `"back":{"Description":"Give it back.","Resource":"sheets","Set":{"she_status":"Open"}},"accept":{`,
	}, change...)...)
}

func TestExtrasAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Scope":"approved","Times"`, `"Scope":"none","Times"`, "steady view"},
		{`"Link":"clk_she_fk"`, `"Link":"clk_usr_fk"`, "stretches that link"},
		{`"Person":"she_sta_fk"`, `"Person":"she_usr_fk"`, "a link to a person"},
		{`"Gets":"sta_gets"`, `"Gets":"sta_name"`, "a yes or no on the person"},
		{`"Calendar":"sta_tbl_fk","Contract"`, `"Calendar":"sta_name","Contract"`, "opening hours"},
		{`"Contract":"she_contract"`, `"Contract":"she_week"`, "number of hours in the contract"},
		{`"Kinds":{"Clock":"Clock"`, `"Kinds":{"Clock":"Day"`, "four kinds"},
		{`"Weekend":[6,7]`, `"Weekend":[6,8]`, "choice of days"},
		{`"From":"rul_from","To":"rul_to","Above"`, `"From":"rul_name","To":"rul_to","Above"`, "times with a pattern"},
		{`"Above":"rul_above"`, `"Above":"rul_percent"`, "optional number"},
		{`"Percent":"rul_percent"`, `"Percent":"rul_name"`, "a percentage"},
		{`"Also":"rul_also"`, `"Also":"rul_name"`, "yes or no on the rules"},
		{`"Since":"rul_since"`, `"Since":"rul_name"`, "optional last day"},
		{`"Rule":"mor_rul_fk"`, `"Rule":"mor_she_fk"`, "the document and the rule"},
		{`"Whole":"mor_whole"`, `"Whole":"mor_rul_name"`, "numbers for the hours"},
	} {
		_, e := Open(Options{Dir: extraApp(t, x[0], x[1]), File: filepath.Join(t.TempDir(), "s.json")})
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PEOPLE_TEST_DATABASE to repeat this on PostgreSQL.
func TestExtrasOfAWeek(t *testing.T) {
	o := Options{Dir: extraApp(t, `"DefaultUser":1`, `"DefaultUser":1,"TimeZone":"Europe/Berlin"`), DatabaseURL: os.Getenv("BK_PEOPLE_TEST_DATABASE"), HoldSchedules: true,
		Now:        func() time.Time { return time.Date(2027, 1, 20, 9, 0, 0, 0, time.UTC) },
		Identities: []Identity{{Login: "bo", User: 1, Role: "admin", Secret: "bo"}, {Login: "lea", User: 2, Role: "worker", Secret: "lea"}, {Login: "tim", User: 3, Role: "worker", Secret: "tim"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	d := desk{t, a}
	rule := func(text string, want int) string { return d.post("bo", "/api/rules", text, want) }
	rule(`{"rul_name":"Night","rul_kind":"Clock","rul_from":"22:00","rul_to":"06:00","rul_percent":25,"rul_above":3}`, 200)
	rule(`{"rul_name":"Closed","rul_kind":"Closed","rul_percent":100,"rul_from":"08:00"}`, 200)
	rule(`{"rul_name":"Over","rul_kind":"Week","rul_percent":50,"rul_whole":true}`, 200)
	if x := a.state.find("rules", 2); x["from"] != nil || a.state.find("rules", 1)["above"] != nil {
		t.Fatal("what a kind does not look at stays empty: ", x)
	}
	holds(t, rule(`{"rul_name":"Half","rul_kind":"Clock","rul_from":"22:00","rul_percent":25}`, 422), "enter both times")
	holds(t, rule(`{"rul_name":"Same","rul_kind":"Clock","rul_from":"22:00","rul_to":"22:00","rul_percent":25}`, 422), "for the whole day")
	holds(t, rule(`{"rul_name":"Day","rul_kind":"Day","rul_percent":25}`, 422), "how many hours a day")
	holds(t, rule(`{"rul_name":"Ends","rul_kind":"Closed","rul_percent":25,"rul_until":"2025-01-01"}`, 422), "is before")

	d.post("bo", "/api/sheets", `{"she_usr_fk":3,"she_sta_fk":13,"she_week":"2026-12-21"}`, 200)
	id := len(a.state.all("sheets"))
	for _, x := range []string{`"clk_date":"2026-12-23","clk_from":"20:00","clk_to":"04:00"`, `"clk_date":"2026-12-24","clk_from":"10:00","clk_to":"14:00"`} {
		d.post("bo", "/api/clock", fmt.Sprintf(`{"clk_usr_fk":3,"clk_she_fk":%d,%s}`, id, x), 200)
	}
	d.post("bo", "/api/clock", fmt.Sprintf(`{"clk_usr_fk":3,"clk_she_fk":%d,"clk_date":"2026-12-25","clk_from":"22:00","clk_to":"23:00","clk_off":true}`, id), 200)
	act := func(who, name string, want int) {
		t.Helper()
		d.post(who, "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v}`, id, a.state.find("sheets", id)["version"]), want)
	}
	lines := func() string {
		x, e := a.extraList("sheets", float64(id))
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal([]any{x["fixed"], x["gets"], x["lines"]})
		return string(b)
	}
	if got := lines(); got != `[false,false,[]]` {
		t.Fatal("somebody without extra pay: ", got)
	}
	d.send("bo", "PATCH", "/api/staff/13", "application/json", strings.NewReader(`{"sta_version":1,"sta_gets":true}`), 200)
	// The closed day begins at midnight in Berlin. From the tenth hour on the
	// hour itself is paid as well, at the percentage of the closed day.
	const want = `[{"hours":2,"name":"Night","percent":25,"whole":0,"worth":0.5},{"hours":8,"name":"Closed","percent":100,"whole":0,"worth":8},{"hours":0,"name":"Over","percent":50,"whole":2,"worth":0}]`
	if got := lines(); got != `[false,true,`+want+`]` {
		t.Fatal("before it is accepted: ", got)
	}
	if n := len(a.state.all("more")); n != 0 {
		t.Fatal("nothing is written down yet: ", n)
	}
	act("tim", "hand_in", 200)
	act("lea", "accept", 200)
	if got := lines(); got != `[true,true,`+want+`]` {
		t.Fatal("after it was accepted: ", got)
	}
	if got := a.state.find("sheets", id)["extra"]; got != 10.0 {
		t.Fatal("the sheet adds them up: ", got)
	}
	// They stay when the rule changes, and nobody writes them.
	d.send("bo", "PATCH", "/api/rules/1", "application/json", strings.NewReader(`{"rul_version":1,"rul_percent":40}`), 200)
	if got := lines(); got != `[true,true,`+want+`]` {
		t.Fatal("after the rule changed: ", got)
	}
	holds(t, d.post("bo", "/api/more", fmt.Sprintf(`{"mor_she_fk":%d,"mor_rul_fk":1,"mor_percent":1,"mor_hours":1,"mor_whole":0}`, id), 422), "follow from the rules")
	d.send("bo", "PATCH", "/api/more/1", "application/json", strings.NewReader(`{"mor_version":1,"mor_hours":99}`), 422)
	act("bo", "back", 200)
	if n, got := len(a.state.all("more")), a.state.find("sheets", id)["extra"]; n != 0 || got != 0.0 {
		t.Fatal("a sheet that came back: ", n, got)
	}
	act("tim", "hand_in", 200)
	act("lea", "accept", 200)
	if got := lines(); !strings.Contains(got, `"percent":40`) {
		t.Fatal("accepted again: ", got)
	}

	try := func(q string) Row {
		x, e := a.extraTrial("sheets", func(name string) string {
			for _, part := range strings.Split(q, "&") {
				if k, v, _ := strings.Cut(part, "="); k == name {
					return v
				}
			}
			return ""
		})
		if e != nil {
			t.Fatal(e)
		}
		return x
	}
	if x := try("day=2027-01-04&from=20:00&to=02:00&before=39"); fmt.Sprint(x["hours"], len(x["lines"].([]Row))) != "6 1" {
		t.Fatal(x)
	}
	if x := try("from=20:00&to=20:00"); x["problem"] == "" {
		t.Fatal(x)
	}
	if x := try("day=x&from=99:99&to=<b>&before=NaN&contract=-1"); x["day"] != "2027-01-20" || x["from"] != "14:00" || x["contract"] != 40.0 {
		t.Fatal(x)
	}
}
