package binnenkern

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A line joins an agreement that is on its way, and its first day is filled in,
// moved and emptied between bills and pauses. It is never billed for a period
// from before it joined, unless somebody says so or no bill counts, and never
// twice for a day. Starting the application again changes nothing.
// Set BK_BILLINGS_ROUNDS for more rounds, and BK_BILLINGS_FIRST for another
// first one.
func TestBillingsOfALineThatJoins(t *testing.T) {
	number := func(name string, or int) int {
		if n, e := strconv.Atoi(os.Getenv(name)); e == nil {
			return n
		}
		return or
	}
	rounds, first := number("BK_BILLINGS_ROUNDS", 60), number("BK_BILLINGS_FIRST", 1)
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	dir := leases(t)
	var a *Engine
	file := ""
	begin := func() (e error) {
		if a != nil {
			a.Close()
		}
		a, e = Open(Options{Dir: dir, File: file, Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
		return
	}
	defer func() { a.Close() }()
	text := func(day time.Time) string { return day.Format(time.DateOnly) }
	for seed := first; seed < first+rounds; seed++ {
		if (seed-first)%20 == 0 {
			file = filepath.Join(t.TempDir(), "state.json")
			if e := begin(); e != nil {
				t.Fatal(e)
			}
		}
		d := desk{t, a}
		of, dues, bills := a.resource("leases"), a.resource("dues"), a.resource("bills")
		r := rand.New(rand.NewPCG(uint64(seed), 12))
		start := time.Date(2027, time.Month(1+r.IntN(12)), 1+r.IntN(31), 12, 0, 0, 0, time.UTC)
		now = start
		every, when := []string{"Week", "Month", "Quarter"}[r.IntN(3)], []string{"Ahead", "Later"}[r.IntN(2)]
		note := []string{fmt.Sprintf("round %d: %s %s from %s", seed, every, when, text(start))}
		d.post("boss", "/api/leases", fmt.Sprintf(`{"lse_name":"L%d","lse_every":%q,"lse_when":%q,"lse_start":%q,"lse_next":%q,"lease_lines":[{"lsl_name":"Seat","lsl_quantity":1,"lsl_price":31}]}`, seed, every, when, text(start), text(start)), 200)
		id := a.state.last("leases")
		seat, help := num(a.lineRows(a.state, "lease_lines", id)[0]["id"]), 0
		x := func() Row { return a.state.find("leases", id) }
		act := func(name, route string, id int, more string) bool {
			code, body := d.try("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, a.state.find(route, id)["version"], more))
			if code != 200 && code != 409 && code != 422 {
				t.Fatalf("%s: %s answered %d %s", strings.Join(note, "; "), name, code, body)
			}
			return code == 200
		}
		// floor is the first day that may be billed. A line without a first day
		// is there from the start when no bill of the agreement counts.
		rests, asleep, floor := map[string]bool{}, "", "9"
		get := func(y Row, name string) any { return y[dues.field(name).Key] }
		joined := func() string {
			return argString(a.state.find("lease_lines", help), a.resource("lease_lines").field("lsl_from").Key)
		}
		period := func(n int) string {
			next, ok := dated(x()[of.field("lse_next").Key])
			if !ok {
				return "9"
			}
			return text(stepped(next, a.config.Schedules.Items["bills"].Repeat.length(of, x()), num(x()[of.field("lse_day").Key]), n))
		}
		check := func() {
			t.Helper()
			counts := slices.ContainsFunc(a.state.where("dues", dues.field("due_lse_fk").Key, float64(id)), func(y Row) bool {
				return get(y, "due_bil_fk") != nil && get(y, "due_state") != "Cancelled"
			})
			if help == 0 {
				return
			}
			if !counts && joined() == "" {
				floor = text(start)
			}
			fail := func(format string, args ...any) {
				t.Helper()
				for _, y := range a.state.where("dues", dues.field("due_lsl_fk").Key, float64(help)) {
					note = append(note, fmt.Sprintf("\n   %v %v..%v share %v left %v bill %v %v", get(y, "due_kind"), get(y, "due_from"), get(y, "due_through"), get(y, "due_share"), get(y, "due_left"), get(y, "due_bil_fk"), get(y, "due_state")))
				}
				t.Fatalf("%s\nfirst day %q\n%s", strings.Join(note, "; "), joined(), fmt.Sprintf(format, args...))
			}
			floor = min(floor, period(-1))
			on, begin, last := map[string]int{}, "9", ""
			for _, y := range a.state.where("dues", dues.field("due_lsl_fk").Key, float64(help)) {
				if get(y, "due_kind") != "Period" || get(y, "due_share") == 0.0 {
					continue
				}
				from, _ := dated(get(y, "due_from"))
				through, _ := dated(get(y, "due_through"))
				if text(from) < floor {
					fail("billed from %s, and it joined on %s or later", text(from), floor)
				}
				begin, last = min(begin, text(from)), max(last, text(through))
				for t := from; !t.After(through); t = t.AddDate(0, 0, 1) {
					on[text(t)]++
				}
			}
			for t := start; text(t) <= last; t = t.AddDate(0, 0, 1) {
				day := text(t)
				if n := on[day]; n > 1 || n == 0 && day > begin && day >= joined() && !rests[day] && (asleep == "" || day < asleep) && day < period(0) {
					fail("%s is on %d charges", day, n)
				}
			}
			s := a.state.clone()
			s.index = &index{rows: a.state.Rows}
			if e := a.settle(&s, true, true); e != nil {
				fail("%v", e)
			}
			if was, is := fmt.Sprint(a.state.all("dues")), fmt.Sprint(s.all("dues")); was != is {
				fail("planning again changes them")
			}
		}
		// lines saves the agreement with its first line and this one.
		lines := func(second string) bool {
			code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lease_lines":[{"lsl_id":%d},%s]}`, x()["version"], seat, second))
			return code == 200
		}
		for range 16 {
			switch r.IntN(12) {
			case 0, 1, 2:
				now = now.AddDate(0, 0, r.IntN(45))
				note = append(note, text(now))
				for n := 0; asleep == "" && argString(x(), of.field("lse_next").Key) <= text(now) && n < 60; n++ {
					if !act("bill", "leases", id, "") {
						t.Fatal(strings.Join(note, "; "), ": no bill")
					}
					note = append(note, "bill")
				}
			case 3, 4:
				if asleep == "" {
					if act("pause", "leases", id, "") {
						asleep, note = text(now), append(note, "pause")
					}
				} else if act("resume", "leases", id, fmt.Sprintf(`,"lse_next":%q`, text(now))) {
					for t, _ := time.Parse(time.DateOnly, asleep); text(t) < text(now); t = t.AddDate(0, 0, 1) {
						rests[text(t)] = true
					}
					asleep, note = "", append(note, "go on")
				}
			case 5, 6:
				from, said := "null", ""
				if r.IntN(3) == 0 {
					said = text(now.AddDate(0, 0, r.IntN(60)-30))
					from = strconv.Quote(said)
				}
				if help == 0 {
					if lines(fmt.Sprintf(`{"lsl_name":"Help","lsl_quantity":1,"lsl_price":310,"lsl_from":%s}`, from)) {
						all := a.lineRows(a.state, "lease_lines", id)
						help, note = num(all[len(all)-1]["id"]), append(note, "joins, first day "+from)
					}
				} else if lines(fmt.Sprintf(`{"lsl_id":%d,"lsl_from":%s}`, help, from)) {
					note = append(note, "first day "+from)
				} else {
					break
				}
				if said != "" {
					floor = min(floor, said)
				}
			case 7:
				if all := a.state.where("bills", bills.field("bil_lse_fk").Key, float64(id)); len(all) > 0 {
					y := all[r.IntN(len(all))]
					if y["status"] != "Cancelled" && act("cancel", "bills", num(y["id"]), "") {
						note = append(note, fmt.Sprintf("cancel %v", y["id"]))
					}
				}
			case 8:
				if act("bill", "leases", id, "") {
					note = append(note, "early bill")
				}
			case 9:
				every := []string{"Week", "Month", "Quarter"}[r.IntN(3)]
				if code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_every":%q}`, x()["version"], every)); code == 200 {
					note = append(note, every)
				}
			case 10:
				was := saved(a, id)
				if e := begin(); e != nil {
					t.Fatal(strings.Join(note, "; "), ": ", e)
				}
				d.a, note = a, append(note, "start again")
				if is := saved(a, id); was != is {
					t.Fatalf("%s: that changes\n%s\ninto\n%s", strings.Join(note, "; "), was, is)
				}
			case 11:
				moved := start.AddDate(0, 0, r.IntN(90)-45)
				if code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_start":%q}`, x()["version"], text(moved))); code == 200 {
					start, note = moved, append(note, "start "+text(moved))
				}
			}
			check()
		}
	}
}

// Opening the application leaves an agreement as somebody saved it: a change
// from before its first bill is not refused, no line gets a first day, and what
// is billed afterwards is the same as without opening it again.
func TestBillingsAfterStartingAgain(t *testing.T) {
	for _, again := range []bool{false, true} {
		now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		dir, file := leases(t), filepath.Join(t.TempDir(), "state.json")
		var d desk
		begin := func() {
			t.Helper()
			if d.a != nil {
				d.a.Close()
			}
			a, e := Open(Options{Dir: dir, File: file, Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
			if e != nil {
				t.Fatal(e)
			}
			d = desk{t, a}
		}
		perhaps := func() {
			t.Helper()
			if again {
				begin()
			}
		}
		act := func(name, route string, id int, more string) {
			t.Helper()
			d.post("boss", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, d.a.state.find(route, id)["version"], more), 200)
		}
		begin()
		dues := d.a.resource("dues")
		// billed gives the days, the quantity and the price of the charges of an
		// agreement that are not empty.
		billed := func(id int) (out []string) {
			for _, y := range d.a.state.where("dues", dues.field("due_lse_fk").Key, float64(id)) {
				get := func(name string) any { return y[dues.field(name).Key] }
				if get("due_share").(float64) > 0 {
					out = append(out, fmt.Sprint(get("due_kind"), " ", get("due_from"), "..", get("due_through"), " ", get("due_price")))
				}
			}
			slices.Sort(out)
			return
		}
		want := func(id int, all ...string) {
			t.Helper()
			if got := billed(id); !slices.Equal(got, all) {
				t.Errorf("started again %v, agreement %d: %q, wanted %q", again, id, got, all)
			}
		}
		one := `"lease_lines":[{"lsl_name":"Seat","lsl_quantity":1,"lsl_price":31}]}`

		// A change from before the first bill.
		d.post("boss", "/api/leases", `{"lse_name":"A","lse_next":"2027-01-01",`+one, 200)
		act("bill", "leases", 1, "")
		perhaps()
		act("extend", "leases", 1, `,"due_lsl_fk":1,"due_to":3,"due_from":"2026-12-16"`)
		before := billed(1)
		perhaps()
		want(1, before...)

		// A pause on the day of the only bill, which is taken back.
		d.post("boss", "/api/leases", `{"lse_name":"B","lse_start":"2027-01-01","lse_next":"2027-01-01",`+one, 200)
		act("bill", "leases", 2, "")
		act("pause", "leases", 2, "")
		act("cancel", "bills", 2, "")
		perhaps()
		now = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
		act("resume", "leases", 2, `,"lse_next":"2027-01-10"`)
		act("bill", "leases", 2, "")
		want(2, "Period 2027-01-10..2027-02-09 31", "Period 2027-02-10..2027-03-09 31")

		// A start that is put right.
		d.post("boss", "/api/leases", `{"lse_name":"C","lse_start":"2027-01-01","lse_next":"2027-01-01",`+one, 200)
		act("bill", "leases", 3, "")
		perhaps()
		act("cancel", "bills", 4, "")
		perhaps()
		d.patch("boss", "/api/leases/3", fmt.Sprintf(`{"lse_version":%v,"lse_start":"2026-12-01"}`, d.a.state.find("leases", 3)["version"]))
		if got := billed(3); len(got) == 0 || !strings.HasPrefix(got[0], "Period 2026-12-01..") {
			t.Errorf("started again %v: %q", again, got)
		}

		// A start that is put right first. The days are there as soon as the
		// document is taken back, and the next one has them.
		d.post("boss", "/api/leases", `{"lse_name":"D","lse_start":"2027-01-01","lse_next":"2027-01-01",`+one, 200)
		act("bill", "leases", 4, "")
		d.patch("boss", "/api/leases/4", fmt.Sprintf(`{"lse_version":%v,"lse_start":"2026-12-01"}`, d.a.state.find("leases", 4)["version"]))
		act("cancel", "bills", d.a.state.last("bills"), "")
		if got := billed(4); len(got) == 0 || got[0] != "Period 2026-12-01..2026-12-31 31" {
			t.Errorf("started again %v: %q", again, got)
		}
		perhaps()
		act("bill", "leases", 4, "")
		if got := billed(4); len(got) == 0 || got[0] != "Period 2026-12-01..2026-12-31 31" {
			t.Errorf("started again %v: %q", again, got)
		}

		// The same beside a line that is billed by use, and that nobody used. Its
		// charge is left out, and that is no bill either.
		now = time.Date(2027, 2, 1, 12, 0, 0, 0, time.UTC)
		d.post("boss", "/api/leases", `{"lse_name":"E","lse_when":"Later","lse_start":"2027-01-01","lse_next":"2027-02-01","lease_lines":[{"lsl_name":"Seat","lsl_quantity":1,"lsl_price":31},{"lsl_name":"Call","lsl_kind":"Used","lsl_quantity":1,"lsl_price":1}]}`, 200)
		for _, y := range d.a.state.where("dues", dues.field("due_lse_fk").Key, float64(5)) {
			if y[dues.field("due_kind").Key] == "Used" && y[dues.field("due_from").Key] == "2027-01-01" {
				y[dues.field("due_left").Key] = true
			}
		}
		act("bill", "leases", 5, "")
		d.patch("boss", "/api/leases/5", fmt.Sprintf(`{"lse_version":%v,"lse_start":"2026-12-15"}`, d.a.state.find("leases", 5)["version"]))
		act("cancel", "bills", d.a.state.last("bills"), "")
		perhaps()
		if got := billed(5); !slices.Contains(got, "Period 2026-12-15..2026-12-31 17") {
			t.Errorf("started again %v: %q", again, got)
		}
		d.a.Close()
	}
}

// An agreement and a change of it that are made in one save are checked like
// any other: only what was saved before is right without asking.
func TestBillingsMadeWithTheirChange(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	a, e := Open(Options{Dir: leases(t), File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d, before := desk{t, a}, a.state
	d.post("boss", "/api/leases", `{"lse_name":"A","lse_start":"2027-01-01","lse_next":"2027-01-01","lease_lines":[{"lsl_name":"Seat","lsl_quantity":1,"lsl_price":31}]}`, 200)
	d.post("boss", "/api/actions/bill", fmt.Sprintf(`{"id":1,"version":%v}`, a.state.find("leases", 1)["version"]), 200)
	d.post("boss", "/api/actions/extend", fmt.Sprintf(`{"id":1,"version":%v,"due_lsl_fk":1,"due_to":3,"due_from":"2027-01-10"}`, a.state.find("leases", 1)["version"]), 200)
	r := a.resource("dues")
	for _, c := range []struct {
		day     string
		all, ok bool
	}{{"2027-01-10", false, true}, {"2025-01-01", false, false}, {"2025-01-01", true, true}} {
		s := a.state.clone()
		s.index, s.touched = &index{rows: a.state.Rows}, nil
		found := false
		for _, y := range s.all("dues") {
			if y[r.field("due_kind").Key] == "More" {
				s.edit("dues", num(y["id"]))[r.field("due_from").Key], found = c.day, true
			}
		}
		s.touched = nil
		if !found {
			t.Fatal(s.all("dues"))
		}
		after := a.state
		a.state = before
		e := a.settle(&s, c.all, true)
		a.state = after
		if (e == nil) != c.ok {
			t.Errorf("a change from %s, opening %v: %v", c.day, c.all, e)
		}
	}
}
