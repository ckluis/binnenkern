package binnenkern

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Days can pass between two steps, and a list can change steps that wait for
// each other. Set BK_LINES_TEST_DATABASE to repeat it on PostgreSQL.
func TestPlansWithDaysBetween(t *testing.T) {
	a := chained(t)
	version := func(id int) int { return num(a.state.find("steps", id)["version"]) }
	days := func(want ...string) {
		t.Helper()
		for i, w := range want {
			x := a.state.find("steps", i+1)
			if got := strings.ReplaceAll(argString(x, "start")+" "+argString(x, "end"), "2026-07-", ""); got != w {
				t.Fatalf("step %d is %s and not %s", i+1, got, w)
			}
		}
	}
	edit := func(id int, more string, status int) string {
		t.Helper()
		return askPlan(t, a, "admin", "PATCH", fmt.Sprintf("/api/steps/%d", id), fmt.Sprintf(`{"stp_version":%d,%s}`, version(id), more), status)
	}
	tie := func(more string, status int) string {
		t.Helper()
		return askPlan(t, a, "admin", "POST", "/api/relations/steps", more, status)
	}
	has := func(text, part string) {
		t.Helper()
		if !strings.Contains(text, part) {
			t.Fatal(part, "is not in", text)
		}
	}
	askPlan(t, a, "admin", "POST", "/api/jobs", `{"job_name":"Job"}`, 200)
	for i, x := range []string{"Pour", "Build", "Paint"} {
		askPlan(t, a, "admin", "POST", "/api/steps", fmt.Sprintf(`{"stp_name":%q,"stp_job_fk":1,"stp_start":"2026-07-%02d","stp_end":"2026-07-%02d"}`, x, 1+i*5, 2+i*5), 200)
	}
	days("01 02", "06 07", "11 12")

	// Three days between: Friday, Monday and Tuesday.
	tie(`{"id":1,"kind":"Holds up","other":2,"gap":3}`, 200)
	days("01 02", "08 09", "11 12")
	has(edit(2, `"stp_start":"2026-07-07"`, 422), "after 2026-07-07, when the days after")
	edit(2, `"stp_start":"2026-07-08"`, 200)
	edit(1, `"stp_end":"2026-07-03"`, 200)
	days("01 03", "09 10")
	// More days move it, and fewer leave it where it is.
	tie(`{"id":2,"kind":"Held up by","other":1,"gap":4}`, 200)
	days("01 03", "10 13")
	tie(`{"id":1,"kind":"Holds up","other":2,"gap":0}`, 200)
	tie(`{"id":1,"kind":"Holds up","other":2,"gap":1}`, 200)
	days("01 03", "10 13")
	if n := len(a.state.all("step_ties")); n != 1 {
		t.Fatal(n)
	}
	has(askPlan(t, a, "admin", "GET", "/api/relations/steps?id=2", "", 200), `"gap":1`)
	tie(`{"id":1,"kind":"Holds up","other":2}`, 422)
	for _, bad := range []string{`-1`, `366`, `1.5`, `"two"`, `1e300`} {
		tie(`{"id":1,"kind":"Holds up","other":2,"gap":`+bad+`}`, 422)
	}
	has(tie(`{"id":1,"kind":"Same as","other":3,"gap":2}`, 422), "no days in between")
	tie(`{"id":1,"kind":"Holds up","other":2,"gap":1,"remove":true}`, 422)

	// The same after the step in the field of the record itself.
	edit(3, `"stp_stp_after_fk":2,"stp_start":"2026-07-14","stp_end":"2026-07-15"`, 200)
	edit(3, `"stp_gap":2`, 200)
	days("01 03", "10 13", "16 17")
	edit(3, `"stp_gap":1`, 200)
	days("01 03", "10 13", "16 17")
	for _, bad := range []string{`-1`, `400`} {
		edit(3, `"stp_gap":`+bad, 422)
	}
	has(edit(3, `"stp_start":"2026-07-14"`, 422), "after 2026-07-14")
	// When both say it, the longer one counts.
	tie(`{"id":2,"kind":"Holds up","other":3,"gap":5}`, 200)
	days("01 03", "10 13", "21 22")
	l := plannedSteps(t, a)
	if len(l.Ways) != 2 || l.Ways[0].Gap+l.Ways[1].Gap != 6 || l.Ways[0].Tight || l.Ways[1].Tight {
		t.Fatalf("%+v", l.Ways)
	}
	for _, b := range l.Bars {
		if want := map[int]int{1: 3, 2: 0, 3: 0}[b.ID]; b.Spare != want {
			t.Fatal(b.Title, b.Spare)
		}
	}

	// A list changes them together. What one of them does to the next, such as
	// moving it or holding it up no longer, is no change by somebody else.
	rows := func(ids ...int) (out []any) {
		for _, id := range ids {
			out = append(out, map[string]any{"id": float64(id), "version": float64(version(id))})
		}
		return out
	}
	many := func(rows []any, values Row, done int) Row {
		t.Helper()
		out, e := a.changeMany("steps", Row{"rows": rows, "values": map[string]any(values)}, true, true)
		if e != nil || len(out["done"].([]Row)) != done || len(out["failed"].([]Row)) != len(rows)-done {
			t.Fatal(out, e)
		}
		return out
	}
	back := func(out Row, done int) {
		t.Helper()
		var rows []any
		if e := json.Unmarshal(encode(out["undo"].(Row)["rows"]), &rows); e != nil {
			t.Fatal(e)
		}
		out, e := a.takeBack("steps", Row{"undo": rows}, true, true)
		if e != nil || len(out["done"].([]Row)) != done || len(out["failed"].([]Row)) > 0 {
			t.Fatal(out, e)
		}
	}
	out := many(rows(3, 1, 2), Row{"stp_done": true}, 3)
	if a.state.find("steps", 2)["held"] == true {
		t.Fatal("still held")
	}
	back(out, 3)
	if a.state.find("steps", 2)["held"] != true || a.state.find("steps", 3)["done"] == true {
		t.Fatal(a.state.all("steps"))
	}
	// Both cannot end on one day, and the answer says why.
	first, second := a.state.find("steps", 1)["end"], a.state.find("steps", 2)["start"]
	out = many(rows(2, 1), Row{"stp_end": "2026-07-14"}, 1)
	// The one that was refused moved along with the other, so it comes back too.
	back(out, 2)
	if a.state.find("steps", 1)["end"] != first || a.state.find("steps", 2)["start"] != second {
		t.Fatal(a.state.all("steps"))
	}
	out = many(rows(2, 1), Row{"stp_end": "2026-07-14"}, 1)
	days("01 14", "16 17", "27 28")
	if text := fmt.Sprint(out["failed"]); !strings.Contains(text, "has to be after 2026-07-15") {
		t.Fatal(text)
	}
	// Somebody else did change this one.
	old := rows(1, 2)
	edit(2, `"stp_name":"Build it"`, 200)
	out = many(old, Row{"stp_done": true}, 1)
	if text := fmt.Sprint(out["failed"]); !strings.Contains(text, staleRow) {
		t.Fatal(text)
	}
	// Each comes back to where it was, also when one pushed the other.
	edit(1, `"stp_done":false`, 200)
	before := a.asTheyAre("steps", rows(1, 2, 3))
	edit(1, `"stp_end":"2026-07-20"`, 200)
	days("01 20", "22 23", "31 2026-08-03")
	back(Row{"undo": Row{"rows": a.waysBack("steps", before, []Row{{"id": 3.0}, {"id": 2.0}, {"id": 1.0}})}}, 3)
	days("01 14", "16 17", "27 28")
}
