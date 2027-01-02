package binnenkern

import (
	"cmp"
	"fmt"
	"math/rand"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// chained is the workshop in which steps can wait for several others.
func chained(t *testing.T, change ...string) *Engine {
	t.Helper()
	dir := workshop(t, "", append([]string{
		`"Weekdays":true}}`, `"Weekdays":true,"Gap":"stp_gap","Ties":true,"Whole":"stp_job_fk","First":{"Start":"stp_first_start","End":"stp_first_end"}}},
		"Relations":{"steps":{"List":"step_ties","From":"tie_stp_from_fk","To":"tie_stp_to_fk","Kind":"tie_kind","Gap":"tie_gap","Blocked":"stp_held","Done":"stp_done","Kinds":[{"Name":"Same as"},{"Name":"Holds up","Inverse":"Held up by","Straight":true,"Holds":true}]}}`,
		`"Edit":["hours","steps"]`, `"Edit":["hours","steps","jobs"]`,
		`{"name":"stp_done",`, `{"name":"stp_gap","label":"days between","type":"integer","description":"A field.","optional":true},{"name":"stp_held","label":"held","type":"boolean","description":"A field.","default":false,"derived":true},{"name":"stp_first_start","label":"first start","type":"date","description":"A field.","optional":true,"derived":true},{"name":"stp_first_end","label":"first end","type":"date","description":"A field.","optional":true,"derived":true},{"name":"stp_done",`,
		`{"route":"bills",`, `{"route":"step_ties","table":"step_tie_tie","fields":[{"name":"tie_id","label":"id","type":"integer","description":"A field."},{"name":"tie_version","label":"version","type":"integer","description":"A field."},{"name":"tie_stp_from_fk","label":"from","type":"integer","description":"A field."},{"name":"tie_stp_to_fk","label":"to","type":"integer","description":"A field."},{"name":"tie_kind","label":"kind","type":"string","description":"A field.","enum":["Same as","Holds up"]},{"name":"tie_gap","label":"days","type":"integer","description":"A field.","optional":true}]},{"route":"bills",`,
	}, change...)...)
	o := Options{Dir: dir, Now: func() time.Time { return time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC) }, Identities: []Identity{{Login: "ben", User: 2, Role: "maker", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	if o.DatabaseURL = os.Getenv("BK_LINES_TEST_DATABASE"); o.DatabaseURL != "" {
		o.InitDatabase = true
	} else {
		o.File = filepath.Join(t.TempDir(), "s.json")
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { a.Close() })
	return a
}

func askPlan(t *testing.T, a *Engine, who, method, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s gave %d and not %d: %s", method, path, w.Code, status, w.Body)
	}
	return w.Body.String()
}

func plannedSteps(t *testing.T, a *Engine) *Timeline {
	t.Helper()
	var rows []Row
	for _, x := range a.state.all("steps") {
		rows = append(rows, a.context(*a.resource("steps"), x, 0))
	}
	l, e := a.laidOut("steps", rows, "days")
	if e != nil {
		t.Fatal(e)
	}
	return l
}

// A step waits for all that hold it up. The timeline tells which steps decide
// when everything ends, and what moved since the first plan.
// Set BK_LINES_TEST_DATABASE to repeat it on PostgreSQL.
func TestPlansWithSeveralBefore(t *testing.T) {
	a := chained(t)
	step := func(more string) {
		t.Helper()
		askPlan(t, a, "admin", "POST", "/api/steps", more, 200)
	}
	tie := func(from, to, status int) string {
		t.Helper()
		return askPlan(t, a, "admin", "POST", "/api/relations/steps", fmt.Sprintf(`{"id":%d,"kind":"Holds up","other":%d}`, from, to), status)
	}
	version := func(id int) int { return num(a.state.find("steps", id)["version"]) }
	move := func(id int, from, until string, status int) string {
		t.Helper()
		return askPlan(t, a, "admin", "PATCH", fmt.Sprintf("/api/steps/%d", id), fmt.Sprintf(`{"stp_version":%d,"stp_start":%q,"stp_end":%q}`, version(id), from, until), status)
	}
	days := func(id int) string {
		x := a.state.find("steps", id)
		return strings.TrimPrefix(argString(x, "start"), "2026-07-") + "-" + strings.TrimPrefix(argString(x, "end"), "2026-07-")
	}
	for range 2 {
		askPlan(t, a, "admin", "POST", "/api/jobs", `{"job_name":"Job"}`, 200)
	}
	step(`{"stp_name":"Floor","stp_job_fk":1,"stp_start":"2026-07-01","stp_end":"2026-07-03"}`)
	step(`{"stp_name":"Walls","stp_job_fk":1,"stp_start":"2026-07-01","stp_end":"2026-07-07"}`)
	step(`{"stp_name":"Roof","stp_job_fk":1,"stp_start":"2026-07-06","stp_end":"2026-07-07"}`)
	step(`{"stp_name":"Keys","stp_job_fk":1,"stp_end":"2026-07-08"}`)
	step(`{"stp_name":"Elsewhere","stp_start":"2026-07-01","stp_end":"2026-07-02"}`)

	// A new relation moves the later one behind what it waits for, and keeps
	// its length. A single last day is a promise, which stays.
	tie(1, 3, 200)
	if days(3) != "06-07" {
		t.Fatal(days(3))
	}
	tie(2, 3, 200)
	tie(3, 4, 200)
	if days(3) != "08-09" || days(4) != "-08" {
		t.Fatal(days(3), days(4))
	}
	// It begins after the last of them, over a weekend too.
	move(1, "2026-07-08", "2026-07-10", 200)
	if days(3) != "13-14" {
		t.Fatal(days(3))
	}
	move(2, "2026-07-01", "2026-07-13", 200)
	if days(3) != "14-15" {
		t.Fatal(days(3))
	}
	if text := move(3, "2026-07-13", "2026-07-14", 422); !strings.Contains(text, "after 2026-07-13, when STE-2 ends") && !strings.Contains(text, "STP-2") {
		t.Fatal(text)
	}
	// Nothing waits for itself, not even when a field and a relation make it.
	askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,"stp_stp_after_fk":3}`, version(2)), 422)
	askPlan(t, a, "admin", "PATCH", "/api/steps/4", fmt.Sprintf(`{"stp_version":%d,"stp_end":"2026-07-20"}`, version(4)), 200)
	tie(4, 1, 422)

	// What only has a promised last day moves for nobody, so nothing before it
	// decides when everything ends.
	for _, b := range plannedSteps(t, a).Bars {
		if b.Title == "Roof" && (b.Critical || b.Spare != 3) {
			t.Fatal(b.Critical, b.Spare)
		}
	}
	askPlan(t, a, "admin", "PATCH", "/api/steps/4", fmt.Sprintf(`{"stp_version":%d,"stp_start":"2026-07-20"}`, version(4)), 200)
	l := plannedSteps(t, a)
	got := ""
	for _, b := range l.Bars {
		got += fmt.Sprintf("%s %d %v; ", b.Title, b.Spare, b.Critical)
	}
	// Elsewhere waits for nothing, so nothing is known about it.
	if !strings.Contains(got, "Elsewhere -1 false") || !strings.Contains(got, "Keys 0 true") || !strings.Contains(got, "Roof 2 true") || !strings.Contains(got, "Walls 2 true") || !strings.Contains(got, "Floor 3 false") {
		t.Fatal(got)
	}
	ways := ""
	for _, w := range l.Ways {
		ways += fmt.Sprint(w.Critical, w.Tight, " ")
	}
	if len(l.Ways) != 3 || len(l.Paths) != 3 || strings.Count(ways, "true false") != 2 || l.Tie != "Holds up" || !l.Chained || l.Kept {
		t.Fatal(ways, l.Tie, l.Chained)
	}

	// The first plan stays where it was when dates move.
	keep := func(who, do string, of, status int) {
		t.Helper()
		askPlan(t, a, who, "POST", "/api/timelines/steps", fmt.Sprintf(`{"of":%d,"do":%q}`, of, do), status)
	}
	keep("admin", "forget", 1, 422)
	keep("admin", "keep", 9, 404)
	keep("admin", "else", 1, 422)
	keep("ben", "keep", 1, 200)
	keep("admin", "keep", 1, 422)
	askPlan(t, a, "admin", "GET", "/api/timelines/steps", "", 405)
	askPlan(t, a, "admin", "PATCH", "/api/steps/1", fmt.Sprintf(`{"stp_version":%d,"stp_first_end":"2026-07-01"}`, version(1)), 422)
	move(2, "2026-07-01", "2026-07-15", 200)
	askPlan(t, a, "admin", "PATCH", "/api/steps/4", fmt.Sprintf(`{"stp_version":%d,"stp_end":"2026-07-23"}`, version(4)), 200)
	l = plannedSteps(t, a)
	if !l.Kept || l.Later != 3 {
		t.Fatal(l.Kept, l.Later)
	}
	for _, b := range l.Bars {
		if b.Title == "Walls" && (b.First == nil || b.First.Days != 2 || b.First.Until != "2026-07-13" || b.First.Width != 13*30) || b.Title == "Elsewhere" && b.First != nil {
			t.Fatal(b.Title, b.First)
		}
	}
	keep("admin", "forget", 1, 200)
	if plannedSteps(t, a).Kept {
		t.Fatal("the first plan is still there")
	}

	// A role sees the order among what it can open, and nothing of the rest.
	tie(5, 1, 200)
	ben := a.as(Identity{Login: "ben", User: 2, Role: "maker"})
	l = plannedSteps(t, ben)
	if len(l.Bars) != 4 || len(l.Ways) != 3 {
		t.Fatal(len(l.Bars), len(l.Ways))
	}
	// What is done holds up nothing.
	askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,"stp_done":true}`, version(2)), 200)
	move(3, "2026-07-13", "2026-07-14", 200)
}

// Dates that did not fit before relations counted can still change, several
// records can move at once, and nobody reads about what they may not open.
func TestPlansOfOldRecords(t *testing.T) {
	a := chained(t)
	step := func(more string) {
		t.Helper()
		askPlan(t, a, "admin", "POST", "/api/steps", more, 200)
	}
	tie := func(from, to int) {
		t.Helper()
		askPlan(t, a, "admin", "POST", "/api/relations/steps", fmt.Sprintf(`{"id":%d,"kind":"Holds up","other":%d}`, from, to), 200)
	}
	version := func(id int) int { return num(a.state.find("steps", id)["version"]) }
	days := func(id int) string {
		x := a.state.find("steps", id)
		return strings.TrimPrefix(argString(x, "start"), "2026-07-") + "-" + strings.TrimPrefix(argString(x, "end"), "2026-07-")
	}
	set := func(id int, from, until string) {
		t.Helper()
		s := a.state.clone()
		x := s.edit("steps", id)
		x["start"], x["end"], x["version"] = from, until, float64(num(x["version"])+1)
		if e := a.commit(s); e != nil {
			t.Fatal(e)
		}
	}
	for range 2 {
		askPlan(t, a, "admin", "POST", "/api/jobs", `{"job_name":"Job"}`, 200)
	}
	step(`{"stp_name":"First","stp_job_fk":1,"stp_start":"2026-07-06","stp_end":"2026-07-10"}`)
	step(`{"stp_name":"Second","stp_job_fk":1,"stp_start":"2026-07-13","stp_end":"2026-07-14"}`)
	tie(1, 2)
	set(2, "2026-07-07", "2026-07-08")
	for _, x := range []string{`"stp_end":"2026-07-20"`, `"stp_end":"2026-07-07"`, `"stp_start":"2026-07-08"`, `"stp_start":"2026-07-09","stp_end":"2026-07-12"`} {
		askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,%s}`, version(2), x), 200)
	}
	askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,"stp_start":"2026-07-13","stp_end":"2026-07-14"}`, version(2)), 200)
	askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,"stp_start":"2026-07-09"}`, version(2)), 422)

	batch := func(status int, more ...string) {
		t.Helper()
		var list []string
		for i := 0; i < len(more); i += 3 {
			list = append(list, fmt.Sprintf(`{"route":"steps","id":%s,"values":{"stp_version":%d,"stp_start":%q,"stp_end":%q}}`, more[i], version(parseID(more[i])), more[i+1], more[i+2]))
		}
		askPlan(t, a, "admin", "POST", "/api/batch", fmt.Sprintf(`{"revision":%d,"changes":[%s]}`, a.state.Revision, strings.Join(list, ",")), status)
	}
	batch(200, "1", "2026-07-13", "2026-07-17", "2", "2026-07-21", "2026-07-22")
	if days(1)+" "+days(2) != "13-17 21-22" {
		t.Fatal(days(1), days(2))
	}
	batch(200, "2", "2026-07-06", "2026-07-07", "1", "2026-07-01", "2026-07-03")
	if days(1)+" "+days(2) != "01-03 06-07" {
		t.Fatal(days(1), days(2))
	}
	batch(422, "2", "2026-07-06", "2026-07-07", "1", "2026-07-01", "2026-07-06")

	// Each record moves once, also when several ways lead to it.
	step(`{"stp_name":"Third","stp_job_fk":1,"stp_start":"2026-07-08","stp_end":"2026-07-08"}`)
	step(`{"stp_name":"Takeover","stp_start":"2026-07-09","stp_end":"2026-07-09"}`)
	for _, x := range [][2]int{{1, 4}, {1, 3}, {2, 3}, {2, 4}, {3, 4}} {
		tie(x[0], x[1])
	}
	was := version(4)
	askPlan(t, a, "admin", "PATCH", "/api/steps/1", fmt.Sprintf(`{"stp_version":%d,"stp_end":"2026-07-10"}`, version(1)), 200)
	if days(2)+" "+days(3)+" "+days(4) != "13-14 15-15 16-16" || version(4) != was+1 {
		t.Fatal(days(2), days(3), days(4), version(4)-was)
	}

	// Ben cannot open the last one.
	askPlan(t, a, "ben", "GET", "/api/steps/4", "", 404)
	text := askPlan(t, a, "ben", "PATCH", "/api/steps/3", fmt.Sprintf(`{"stp_version":%d,"stp_end":"9999-12-31"}`, version(3)), 422)
	if strings.Contains(text, "Takeover") || !strings.Contains(text, numberOf(a.resource("steps"), 4)) {
		t.Fatal(text)
	}
	step(`{"stp_name":"After","stp_job_fk":1,"stp_start":"2026-07-20","stp_end":"2026-07-20"}`)
	tie(4, 5)
	text = askPlan(t, a, "ben", "PATCH", "/api/steps/5", fmt.Sprintf(`{"stp_version":%d,"stp_start":"2026-07-16","stp_end":"2026-07-20"}`, version(5)), 422)
	if strings.Contains(text, "2026-07-16") || !strings.Contains(text, "something that you cannot open") {
		t.Fatal(text)
	}

	// The first plan stays with the whole it was made for.
	askPlan(t, a, "admin", "POST", "/api/timelines/steps", `{"of":1,"do":"keep"}`, 200)
	askPlan(t, a, "admin", "PATCH", "/api/steps/2", fmt.Sprintf(`{"stp_version":%d,"stp_job_fk":2}`, version(2)), 200)
	if x := a.state.find("steps", 2); x["first_start"] != nil || x["first_end"] != nil || a.state.find("steps", 3)["first_end"] == nil {
		t.Fatal(x)
	}
}

func TestPlanOrderIsChecked(t *testing.T) {
	for _, x := range [][2]string{{`"Whole":"stp_job_fk",`, `"Whole":"stp_name",`}, {`"Whole":"stp_job_fk",`, ``}, {`"End":"stp_first_end"`, `"End":"stp_first_start"`}, {`"End":"stp_first_end"`, `"End":"stp_start"`},
		{`"Straight":true,"Holds":true`, `"Straight":true`}} {
		dir := chained(t).opt.Dir
		raw, _ := os.ReadFile(filepath.Join(dir, "app.json"))
		if !strings.Contains(string(raw), x[0]) {
			t.Fatal(x[0])
		}
		os.WriteFile(filepath.Join(dir, "app.json"), []byte(strings.Replace(string(raw), x[0], x[1], 1)), 0o600)
		if b, e := Open(Options{Dir: dir}); e == nil {
			b.Close()
			t.Error("accepted", x[1])
		}
	}
}

// The days to spare are true: a step that ends that much later moves nothing at
// the end, and one day more does.
func TestDaysToSpare(t *testing.T) {
	if os.Getenv("BK_LINES_TEST_DATABASE") != "" {
		t.Skip("works on a copy in memory")
	}
	for seed := range int64(40) {
		random := rand.New(rand.NewSource(seed))
		a := chained(t, `"Weekdays":true,"Gap"`, fmt.Sprintf(`"Weekdays":%v,"Gap"`, seed%3 > 0))
		r, p := *a.resource("steps"), a.config.Plans["steps"]
		if _, e := a.write(*a.resource("jobs"), 0, Row{"job_name": "Job"}, ""); e != nil {
			t.Fatal(e)
		}
		begin := time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC)
		later := func(d time.Time, n int) time.Time {
			for ; n > 0; n-- {
				d = p.workday(d.AddDate(0, 0, 1))
			}
			return d
		}
		const many = 8
		for i := range many {
			from := p.workday(later(begin, i*2+random.Intn(4)))
			x := Row{"stp_name": fmt.Sprint(i + 1), "stp_job_fk": 1.0, "stp_start": dayText(from), "stp_end": dayText(later(from, random.Intn(4)))}
			if _, e := a.write(r, 0, x, ""); e != nil {
				t.Fatal(e)
			}
		}
		for i := 2; i <= many; i++ {
			for range 2 {
				s := a.state.clone()
				if a.relate(&s, "steps", 1+random.Intn(i-1), i, "Holds up", false, max(0, random.Intn(5)-2)) == nil {
					if e := a.commit(s); e != nil {
						t.Fatal(e)
					}
				}
			}
		}
		if seed%2 > 0 { // Old data, which does not fit everywhere, with promises.
			s := a.state.clone()
			for range 3 {
				x := s.edit("steps", 1+random.Intn(many))
				from := p.workday(later(begin, random.Intn(20)))
				x["start"], x["end"] = dayText(from), dayText(later(from, random.Intn(4)))
			}
			delete(s.edit("steps", 2+random.Intn(many-1)), "start")
			if e := a.commit(s); e != nil {
				t.Fatal(e)
			}
		}
		end := func(s *State) (last string) {
			for _, x := range s.all("steps") {
				last = max(last, argString(x, "end"))
			}
			return last
		}
		was, critical := end(&a.state), 0
		for _, b := range plannedSteps(t, a).Bars {
			if b.Spare < 0 {
				t.Fatal(seed, b.Title, "has no spare")
			}
			if b.Critical {
				critical++
			}
			for _, more := range []int{b.Spare, b.Spare + 1} {
				s := a.state.clone()
				on, _ := dated(b.Until)
				if _, e := a.applyOperation(&s, r, b.ID, Row{"stp_version": float64(b.Version), "stp_end": dayText(later(on, more))}, false, ""); e != nil {
					t.Fatal(e)
				}
				if got := cmp.Compare(end(&s), was); got != 0 && more == b.Spare && more > 0 || got <= 0 && more > b.Spare {
					t.Errorf("seed %d: step %s with %d to spare, %d later: the end goes from %s to %s", seed, b.Title, b.Spare, more, was, end(&s))
				}
			}
		}
		if critical == 0 {
			t.Error(seed, "has no critical path")
		}
	}
}
