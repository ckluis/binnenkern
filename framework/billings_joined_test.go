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
// from before it joined, unless somebody says so or nothing was billed yet, and
// never twice for a day.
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
	defer func() { a.Close() }()
	text := func(day time.Time) string { return day.Format(time.DateOnly) }
	for seed := first; seed < first+rounds; seed++ {
		if (seed-first)%20 == 0 {
			if a != nil {
				a.Close()
			}
			var e error
			if a, e = Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}); e != nil {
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
		// floor is the first day that may be billed. A line of an agreement of
		// which nothing was billed yet is there from the start.
		rests, asleep, floor, ever := map[string]bool{}, "", "9", false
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
			if help != 0 && !ever {
				floor = text(start)
			}
			ever = ever || slices.ContainsFunc(a.state.where("dues", dues.field("due_lse_fk").Key, float64(id)), func(y Row) bool {
				return get(y, "due_bil_fk") != nil && get(y, "due_state") != "Cancelled"
			})
			if help == 0 {
				return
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
			switch r.IntN(10) {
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
			}
			check()
		}
	}
}
