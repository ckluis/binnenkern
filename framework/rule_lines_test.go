package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lined is the bureau with jobs that have lines, and a role that misses a field
// of them.
func lined(t *testing.T) string {
	t.Helper()
	dir := strict(t)
	for name, pairs := range map[string][]string{
		"registry.json": {`{"route":"save_rules",`, `{"route":"job_lines","table":"job_line_lin","fields":[{"name":"lin_id","label":"Job line ID","type":"integer","description":"A field."},{"name":"lin_version","label":"Version","type":"integer","description":"A field."},{"name":"lin_job_fk","label":"Job","type":"integer","description":"A field."},{"name":"lin_position","label":"Position","type":"integer","description":"A field."},
			{"name":"lin_kind","label":"Kind","type":"string","enum":["Goods","Hours"],"description":"A field."},{"name":"lin_discount","label":"Discount","type":"number","minimum":0,"maximum":100,"default":0,"description":"A field."},{"name":"lin_count","label":"Count","type":"number","minimum":0,"maximum":1000,"default":1,"description":"A field."},{"name":"lin_worth","label":"Worth","type":"number","minimum":0,"maximum":10000,"formula":"lin_count * 10","description":"A field."},{"name":"lin_note","label":"Note","type":"string","optional":true,"description":"A field."}]},{"route":"save_rules",`},
		"app.json": {`"Views":{`, `"Lines":{"job_lines":{"Parent":"jobs","Link":"lin_job_fk","Position":"lin_position","Maximum":20}},"Views":{`, `"Hidden":{"jobs":["job_size"]}`, `"Hidden":{"jobs":["job_size"],"job_lines":["lin_discount"]}`},
	} {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		text := string(b)
		for i := 0; i < len(pairs); i += 2 {
			if strings.Count(text, pairs[i]) != 1 {
				t.Fatal("not once: ", pairs[i])
			}
			text = strings.Replace(text, pairs[i], pairs[i+1], 1)
		}
		if e = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// A rule for saving looks at the lines of a document. Conditions that all have
// to hold are about one and the same line.
func TestSaveRulesLookAtLines(t *testing.T) {
	w := openRuleDesk(t, lined(t))
	w.o.Identities = append(w.o.Identities, Identity{Login: "worker", User: 3, Role: "blind", Secret: "blind"})
	w.again()
	const good, cheap, bad = `{"lin_kind":"Goods","lin_discount":30}`, `{"lin_kind":"Hours","lin_discount":5}`, `{"lin_kind":"Hours","lin_discount":30}`
	try := func(rule string) string {
		t.Helper()
		return w.post("boss", "/api/save-rules", `{"op":"try","rule":`+rule+`}`, 200)
	}
	made := 0
	save := func(say, rule string, status int) int {
		t.Helper()
		w.post("boss", "/api/save-rules", fmt.Sprintf(`{"op":"save","say":%q,"rule":%s}`, say, rule), status)
		if status == 200 {
			made++
		}
		return made
	}
	old, both := w.add("jobs", `{"job_name":"Old","job_lines":[`+bad+`,`+cheap+`]}`), w.add("jobs", `{"job_name":"Both","job_lines":[`+good+`,`+cheap+`]}`)

	// The link to the document and the place of the line are no conditions.
	for _, no := range []string{"lin_job_fk", "lin_position", "lin_id", "lin_gone", ""} {
		save("No", `{"of":"jobs","if":[{"field":"job_lines.`+no+`","op":"present"}]}`, 422)
	}
	save("No", `{"of":"visits","if":[{"field":"job_lines.lin_kind","op":"eq","values":["Hours"]}]}`, 422)

	const say = "Hours get no large discount"
	const rule = `{"of":"jobs","if":[{"field":"job_lines.lin_kind","op":"eq","values":["Hours"]},{"field":"job_lines.lin_discount","op":"gt","values":["20"]}]}`
	says(t, try(rule), `"count":1`, "JOB-1")
	says(t, try(strings.Replace(rule, `"if"`, `"any":true,"if"`, 1)), `"count":2`)
	first := save(say, rule, 200)
	says(t, w.get("boss", "/jobs", 200), "One job line: Kind is Hours and One job line: Discount is more than 20 1 ]")

	add := func(token, lines string, status int) string {
		t.Helper()
		if status == 200 {
			w.made["jobs"]++
		}
		return w.post(token, "/api/jobs", `{"job_name":"New","job_lines":[`+lines+`]}`, status)
	}
	edit := func(id int, body string, status int) string {
		t.Helper()
		out, _ := w.send("clerk", "PATCH", fmt.Sprintf("/api/jobs/%d", id), "application/json", strings.NewReader(fmt.Sprintf(`{"job_version":%v,%s}`, w.a.state.find("jobs", id)["version"], body)), status)
		return out
	}
	line := func(job, at int) int {
		t.Helper()
		return num(w.a.lineRows(w.a.state, "job_lines", job)[at]["id"])
	}
	says(t, add("clerk", good+","+bad, 422), say)
	add("clerk", good+","+cheap, 200)
	// Somebody who does not see the discount reads the number of the rule.
	out, _ := w.send("blind", "PATCH", fmt.Sprintf("/api/jobs/%d", both), "application/json", strings.NewReader(fmt.Sprintf(`{"job_version":%v,"job_lines":[{"lin_id":%d,"lin_kind":"Hours"}]}`, w.a.state.find("jobs", both)["version"], line(both, 0))), 422)
	says(t, out, "Ask them about rule 1")
	keepsQuiet(t, out, say, "iscount")

	// A line that becomes so is refused, and one that was so already holds up
	// nothing that the rule is not about.
	says(t, edit(both, fmt.Sprintf(`"job_lines":[{"lin_id":%d},{"lin_id":%d,"lin_discount":40}]`, line(both, 0), line(both, 1)), 422), say)
	says(t, edit(both, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_kind":"Hours"},{"lin_id":%d}]`, line(both, 0), line(both, 1)), 422), say)
	edit(old, `"job_name":"Older"`, 200)
	edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_note":"Agreed"},{"lin_id":%d,"lin_discount":10}]`, line(old, 0), line(old, 1)), 200)
	edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d},{"lin_id":%d},`+good+`]`, line(old, 0), line(old, 1)), 200)
	edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d},{"lin_id":%d}]`, line(old, 0), line(old, 2)), 200)
	says(t, edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_discount":50},{"lin_id":%d}]`, line(old, 0), line(old, 1)), 422), say)
	says(t, edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d},{"lin_id":%d},`+bad+`]`, line(old, 0), line(old, 1)), 422), say)
	edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d}]`, line(old, 1)), 200)
	says(t, edit(old, fmt.Sprintf(`"job_lines":[{"lin_id":%d},`+bad+`]`, line(old, 0)), 422), say)
	w.post("boss", "/api/save-rules", fmt.Sprintf(`{"op":"off","id":%d}`, first), 200)

	// A number that the application works out on a line counts once somebody
	// changes what it comes from.
	worth := "Large lines need a note"
	save(worth, `{"of":"jobs","if":[{"field":"job_lines.lin_worth","op":"gt","values":["100"]},{"field":"job_note","op":"missing"}]}`, 200)
	says(t, edit(both, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_count":20},{"lin_id":%d}]`, line(both, 0), line(both, 1)), 422), worth)
	edit(both, fmt.Sprintf(`"job_note":"Ask Ada","job_lines":[{"lin_id":%d,"lin_count":20},{"lin_id":%d}]`, line(both, 0), line(both, 1)), 200)
	says(t, edit(both, `"job_note":null`, 422), worth)
	w.post("boss", "/api/save-rules", `{"op":"off","id":2}`, 200)

	// With one condition that is enough, each looks at the lines by itself.
	save("No goods, no notes", `{"of":"jobs","any":true,"if":[{"field":"job_lines.lin_kind","op":"eq","values":["Goods"]},{"field":"job_lines.lin_note","op":"contains","values":["secret"]}]}`, 200)
	add("clerk", good, 422)
	add("clerk", `{"lin_kind":"Hours","lin_note":"A secret"}`, 422)
	add("clerk", cheap, 200)
	add("clerk", "", 200)

	// The form offers the lines beside the links, without their place.
	form, e := w.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).saveRule(0, rule, "")
	if e != nil {
		t.Fatal(e)
	}
	shown := fmt.Sprint(form["through"], form["tests"])
	says(t, shown, "label:One job line name:job_lines.", "label:Discount name:lin_discount", "field:job_lines.")
	keepsQuiet(t, shown, "lin_position", "lin_job_fk")
}

// An automation starts when a line begins to fit, also when nothing else on the
// document changed.
func TestAutomationsLookAtLines(t *testing.T) {
	w := openRuleDesk(t, lined(t))
	id := w.rule("Large discount", `{"of":"jobs","when":{"kind":"fits"},"if":[{"field":"job_lines.lin_discount","op":"gt","values":["20"]}],"then":[{"do":"set","values":{"job_note":"Ask first"}}]}`, 200)
	job := w.add("jobs", `{"job_name":"A","job_lines":[{"lin_kind":"Goods","lin_discount":5}]}`)
	w.settle()
	w.saw(id)
	at := func() int { return num(w.a.lineRows(w.a.state, "job_lines", job)[0]["id"]) }
	w.edit("jobs", job, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_discount":25}]`, at()))
	w.settle()
	w.saw(id, "Done|Filled in Note|")
	w.is("jobs", job, "job_note", "Ask first")
	// It fitted already, so a larger one is no new start. Once it did not fit, it is.
	w.edit("jobs", job, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_discount":30}]`, at()))
	w.settle()
	w.saw(id, "Done|Filled in Note|")
	w.edit("jobs", job, fmt.Sprintf(`"job_lines":[{"lin_id":%d,"lin_discount":1}]`, at()))
	w.edit("jobs", job, `"job_lines":[{"lin_kind":"Hours","lin_discount":60}]`)
	w.settle()
	if got := w.ran(id); len(got) != 2 {
		t.Fatal(got)
	}
}

// A step that ends what two conditions ask of one line ends them together. The
// wait after it does not ask for them any more.
func TestAutomationsWaitWithLines(t *testing.T) {
	w := openRuleDesk(t, lined(t))
	a := w.a
	job := w.add("jobs", `{"job_name":"A","job_lines":[{"lin_kind":"Hours","lin_discount":5},{"lin_kind":"Goods","lin_discount":30}]}`)
	both := []automationTest{{Field: "job_lines.lin_kind", Op: "eq", Values: []string{"Hours"}}, {Field: "job_lines.lin_discount", Op: "gt", Values: []string{"20"}}, {Field: "job_name", Op: "present"}}
	r, row := a.resource("jobs"), a.state.find("jobs", job)
	if left := a.stillMet(&a.state, r, remains{If: both}, row); len(left.If) != 1 || left.If[0].Field != "job_name" {
		t.Fatal(left.If)
	}
	if left := a.stillMet(&a.state, r, remains{If: both[1:]}, row); len(left.If) != 2 {
		t.Fatal(left.If)
	}
	// Trying a rule counts the same records as running it would.
	w.add("jobs", `{"job_name":"B","job_note":"x","job_lines":[{"lin_kind":"Hours","lin_discount":30}]}`)
	w.add("jobs", `{"job_name":"C","job_note":"x"}`)
	for _, x := range []struct {
		rule string
		want int
	}{
		{`"if":[{"field":"job_lines.lin_kind","op":"eq","values":["Hours"]},{"field":"job_lines.lin_discount","op":"gt","values":["20"]}]`, 1},
		{`"any":true,"if":[{"field":"job_lines.lin_discount","op":"lt","values":["20"]}]`, 1},
		{`"any":true,"if":[{"field":"job_lines.lin_discount","op":"lt","values":["20"]},{"field":"job_note","op":"present"}]`, 3},
		{`"if":[{"field":"job_lines.lin_discount","op":"gt","values":["20"]},{"field":"job_note","op":"missing"}]`, 1},
		{`"if":[{"field":"job_lines.lin_note","op":"missing"}]`, 2},
		{`"if":[]`, 3},
	} {
		out := w.post("boss", "/api/automations", `{"op":"try","name":"T","rule":{"of":"jobs","when":{"kind":"created"},`+x.rule+`,"then":[{"do":"set","values":{"job_note":"y"}}]}}`, 200)
		says(t, out, fmt.Sprintf(`"count":%d`, x.want))
	}
}

// A wait of days can end at a time of day, in the time zone of the company.
func TestAutomationsWaitForATimeOfDay(t *testing.T) {
	w := openRuleDesk(t, bureau(t))
	w.o.TimeZone = "Europe/Amsterdam" // It is 13:00 there.
	w.again()
	then := func(wait string) string {
		return `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"wait",` + wait + `},{"do":"set","values":{"job_note":"Later"}}]}`
	}
	for _, bad := range []string{`"days":1,"time":"9:00"`, `"days":1,"time":"25:00"`, `"days":1,"time":"09:00:00"`, `"hours":2,"time":"09:00"`, `"time":"soon"`} {
		w.rule("Bad", then(bad), 422)
	}
	for _, x := range []struct{ wait, until, words string }{
		{`"days":1,"time":"09:00"`, "2026-12-24T08:00:00Z", "wait 1 day at 09:00"},
		{`"time":"09:00"`, "2026-12-24T08:00:00Z", "wait until 09:00"},
		{`"time":"13:00"`, "2026-12-24T12:00:00Z", "wait until 13:00"},
		{`"time":"16:30"`, "2026-12-23T15:30:00Z", "wait until 16:30"},
		{`"field":"job_due","days":-1,"time":"08:15"`, "2027-06-30T06:15:00Z", "wait until 1 days before Due at 08:15"},
		{`"field":"job_due","time":"08:15"`, "2027-07-01T06:15:00Z", "wait until Due at 08:15"},
		{`"field":"job_due"`, "2027-06-30T22:00:00Z", "wait until Due"},
	} {
		id := w.rule("Wait", then(x.wait), 200)
		w.add("jobs", `{"job_name":"A","job_due":"2027-07-01"}`)
		w.settle()
		w.saw(id, "Paused||"+x.until)
		says(t, w.get("boss", "/jobs", 200), x.words+", then set")
		w.op("off", id, 200)
	}
	id := w.rule("Morning", then(`"days":2,"time":"09:00"`), 200)
	job := w.add("jobs", `{"job_name":"B"}`)
	w.settle()
	w.later(43*time.Hour + 59*time.Minute)
	w.is("jobs", job, "job_note", nil)
	w.later(time.Minute)
	w.is("jobs", job, "job_note", "Later")
	w.saw(id, "Done|Filled in Note|")
}
