package binnenkern

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Agreements live through steps in any order. Every day stays on one charge,
// nobody pays for more than they had, and planning again changes nothing. Set
// BK_BILLINGS_ROUNDS for more of them.
func TestBillingsInAnyOrder(t *testing.T) {
	rounds := 60
	if n, e := strconv.Atoi(os.Getenv("BK_BILLINGS_ROUNDS")); e == nil {
		rounds = n
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	dir := leases(t)
	var a *Engine
	defer func() { a.Close() }()
	file := ""
	begin := func() (e error) {
		if a != nil {
			a.Close()
		}
		a, e = Open(Options{Dir: dir, File: file, Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
		return
	}
	text := func(day time.Time) string { return day.Format(time.DateOnly) }
	first := 1
	if n, e := strconv.Atoi(os.Getenv("BK_BILLINGS_FIRST")); e == nil {
		first = n
	}
	var seeds []int
	for n := range rounds {
		seeds = append(seeds, first+n)
	}
	if first == 1 {
		// Rounds that went wrong once: days that were never billed again, a
		// change that was right only when it was planned twice, and days after a
		// pause that took the whole first period.
		seeds = append(seeds, 1372, 7106, 8308, 12499, 13905)
	}
	for n, seed := range seeds {
		if n%20 == 0 {
			file = filepath.Join(t.TempDir(), "state.json")
			if e := begin(); e != nil {
				t.Fatal(e)
			}
		}
		d := desk{t, a}
		of, dues, bills := a.resource("leases"), a.resource("dues"), a.resource("bills")
		r := rand.New(rand.NewPCG(uint64(seed), 11))
		now = time.Date(2027, time.Month(1+r.IntN(12)), 1+r.IntN(31), 12, 0, 0, 0, time.UTC)
		start := now
		next, when := start, "Ahead"
		if r.IntN(2) == 0 {
			next, when = start.AddDate(0, 0, r.IntN(35)), "Later"
		}
		every := []string{"Week", "Month", "Quarter"}[r.IntN(3)]
		note := []string{fmt.Sprintf("round %d: %s %s from %s, next %s", seed, every, when, text(start), text(next))}
		d.post("boss", "/api/leases", fmt.Sprintf(`{"lse_name":"L%d","lse_every":%q,"lse_when":%q,"lse_start":%q,"lse_next":%q,"lse_rise":10,"lease_lines":[{"lsl_name":"Seat","lsl_quantity":10,"lsl_price":31},{"lsl_name":"Call","lsl_kind":"Used","lsl_price":1}]}`, seed, every, when, text(start), text(next)), 200)
		id := a.state.last("leases")
		lines := a.lineRows(a.state, "lease_lines", id)
		seat, call := num(lines[0]["id"]), num(lines[1]["id"])
		x := func() Row { return a.state.find("leases", id) }
		act := func(name, route string, id int, more string) bool {
			code, _ := d.try("POST", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, a.state.find(route, id)["version"], more))
			if code != 200 && code != 409 && code != 422 {
				t.Fatalf("%s: %s answered %d", strings.Join(note, "; "), name, code)
			}
			return code == 200
		}
		type change struct {
			day string
			to  float64
		}
		had := []change{{text(start), 10}}
		rests, asleep := map[string]bool{}, ""
		prices := []change{{"", 31}}
		get := func(y Row, name string) any { return y[dues.field(name).Key] }
		check := func() {
			t.Helper()
			fail := func(format string, args ...any) {
				t.Helper()
				for _, y := range a.state.where("dues", dues.field("due_lse_fk").Key, float64(id)) {
					note = append(note, fmt.Sprintf("\n   %v line %v %v..%v number %v was %v to %v paid %v quantity %v share %v left %v bill %v %v", get(y, "due_kind"), get(y, "due_lsl_fk"), get(y, "due_from"), get(y, "due_through"), get(y, "due_now"), get(y, "due_was"), get(y, "due_to"), get(y, "due_paid"), get(y, "due_quantity"), get(y, "due_share"), get(y, "due_left"), get(y, "due_bil_fk"), get(y, "due_state")))
				}
				t.Fatalf("%s\n%s", strings.Join(note, "; "), fmt.Sprintf(format, args...))
			}
			ended := "9"
			if day := argString(x(), of.field("lse_until").Key); day != "" {
				ended = day
			}
			// Days after the next bill come later, also when its date moved back.
			planned := "9"
			if next, ok := dated(x()[of.field("lse_next").Key]); ok {
				if when == "Ahead" {
					next = stepped(next, a.config.Schedules.Items["bills"].Repeat.length(of, x()), num(x()[of.field("lse_day").Key]), 1)
				}
				planned = text(next)
			}
			averaged := map[string]bool{}
			// over counts the periods that a change reaches.
			over := func(y Row) (n int) {
				for _, z := range a.state.where("dues", dues.field("due_lsl_fk").Key, float64(seat)) {
					if get(z, "due_kind") == "Period" && get(z, "due_share").(float64) > 0 && get(z, "due_from").(string) <= get(y, "due_through").(string) && get(z, "due_through").(string) >= get(y, "due_from").(string) {
						n++
					}
				}
				return
			}
			on, paid := map[string]int{}, map[string]float64{}
			last := ""
			for _, y := range a.state.where("dues", dues.field("due_lsl_fk").Key, float64(seat)) {
				if until := argString(x(), of.field("lse_until").Key); until != "" && get(y, "due_left") != true && (get(y, "due_bil_fk") == nil || get(y, "due_state") == "Cancelled") && argString(y, dues.field("due_through").Key) > until && get(y, "due_share").(float64) > 0 {
					fail("days after the last one, %s, are up for billing", until)
				}
				open := get(y, "due_left") != true && get(y, "due_share").(float64) > 0 && (get(y, "due_bil_fk") == nil || get(y, "due_state") == "Cancelled")
				if get(y, "due_kind") == "Period" && get(y, "due_share") == 0.0 {
					continue
				}
				if open && get(y, "due_kind") == "Period" {
					first := get(y, "due_from").(string)
					if rests[first] || rests[get(y, "due_through").(string)] || asleep != "" && first >= asleep {
						fail("days of a pause are up for billing from %s", first)
					}
					want := 0.0
					for _, p := range prices {
						if p.day <= first {
							want = p.to
						}
					}
					if day := argString(x(), of.field("lse_rises").Key); day != "" && first >= day {
						want = math.Round(want*110) / 100
					}
					got := get(y, "due_price").(float64) * get(y, "due_part").(float64)
					if want *= get(y, "due_share").(float64); math.Abs(got-want) > 0.006+want*0.005 {
						fail("from %s the price is %v, wanted %v", first, got, want)
					}
				}
				from, _ := dated(get(y, "due_from"))
				through, _ := dated(get(y, "due_through"))
				for t := from; !t.After(through); t = t.AddDate(0, 0, 1) {
					if get(y, "due_kind") == "Period" {
						on[text(t)]++
						paid[text(t)] += get(y, "due_now").(float64)
						last = max(last, text(t))
					} else if get(y, "due_share").(float64) > 0 {
						paid[text(t)] += get(y, "due_quantity").(float64)
						averaged[text(t)] = averaged[text(t)] || get(y, "due_share").(float64) > 1 || over(y) > 1
					}
				}
			}
			// The days of a line that bills use are on charges too, up to the last one,
			// as long as the agreement has no last day.
			// Use goes on the charge of its day, or on a later one when that was
			// billed before.
			used, end := map[string]bool{}, ""
			for _, y := range a.state.where("dues", dues.field("due_lsl_fk").Key, float64(call)) {
				from, _ := dated(get(y, "due_from"))
				for t := from; text(t) <= get(y, "due_through").(string); t = t.AddDate(0, 0, 1) {
					used[text(t)] = true
					end = max(end, text(t))
				}
			}
			for t := start; ended == "9" && text(t) < end; t = t.AddDate(0, 0, 1) {
				if day := text(t); !used[day] && !rests[day] && !(asleep != "" && day >= asleep) {
					fail("use on %s would be on no charge", day)
				}
			}
			for _, z := range a.state.where("uses", a.resource("uses").field("use_lsl_fk").Key, float64(call)) {
				day := argString(z, a.resource("uses").field("use_date").Key)
				if y := a.state.find("dues", num(z[a.resource("uses").field("use_due_fk").Key])); y != nil && day > get(y, "due_through").(string) {
					fail("use on %s is on the charge from %v through %v", day, get(y, "due_from"), get(y, "due_through"))
				}
			}
			for t := start; text(t) <= last; t = t.AddDate(0, 0, 1) {
				day := text(t)
				if on[day] != 1 && !(on[day] == 0 && (rests[day] || day >= planned || asleep != "" && day >= asleep || day > ended)) {
					fail("%s is on %d charges", day, on[day])
				}
				if on[day] == 0 || day > ended {
					continue
				}
				has, most := 0.0, 0.0
				for _, c := range had {
					if c.day <= day {
						has = c.to
					}
					if c.day <= day {
						most = max(most, c.to)
					}
				}
				if n := math.Round(paid[day]*1000) / 1000; n != math.Trunc(n) || averaged[day] {
					continue // An average over days with different quantities.
				}
				if paid[day] < has || paid[day] > most {
					fail("%s is billed for %v, and there were %v, at most %v", day, paid[day], has, most)
				}
			}
			s := a.state.clone()
			s.index = &index{rows: a.state.Rows}
			if e := a.settle(&s, true, true); e != nil {
				fail("%v", e)
			}
			mine := func(rows []Row) (out string) {
				for _, y := range rows {
					if num(y[dues.field("due_lse_fk").Key]) == id {
						out += fmt.Sprintln(y)
					}
				}
				return
			}
			if was, is := mine(a.state.all("dues")), mine(s.all("dues")); was != is {
				fail("planning again changes them:\n%s\n%s", was, is)
			}
		}
		check()
		for range 14 {
			switch r.IntN(14) {
			case 0, 1, 2:
				now = now.AddDate(0, 0, r.IntN(35))
				note = append(note, text(now))
				if asleep != "" {
					break
				}
				for n := 0; x()["status"] == "Active" && argString(x(), of.field("lse_next").Key) <= text(now) && n < 60; n++ {
					if !act("bill", "leases", id, "") {
						t.Fatal(strings.Join(note, "; "), ": no bill")
					}
					note = append(note, "bill")
				}
			case 3:
				if act("bill", "leases", id, "") {
					note = append(note, "early bill")
				}
			case 4:
				if all := a.state.where("bills", bills.field("bil_lse_fk").Key, float64(id)); len(all) > 0 {
					y := all[r.IntN(len(all))]
					if y["status"] != "Cancelled" && act("cancel", "bills", num(y["id"]), "") {
						note = append(note, fmt.Sprintf("cancel %v", y["id"]))
					}
				}
			case 5, 6:
				day, to := text(now.AddDate(0, 0, r.IntN(50)-20)), float64(r.IntN(20))
				if act("extend", "leases", id, fmt.Sprintf(`,"due_lsl_fk":%d,"due_to":%v,"due_from":%q`, seat, to, day)) {
					had = append(had, change{day, to})
					note = append(note, fmt.Sprintf("%v from %s", to, day))
				}
			case 7:
				if asleep == "" {
					if act("pause", "leases", id, "") {
						asleep = text(now)
						note = append(note, "pause")
					}
				} else if act("resume", "leases", id, fmt.Sprintf(`,"lse_next":%q`, text(now))) {
					for t, _ := time.Parse(time.DateOnly, asleep); text(t) < text(now); t = t.AddDate(0, 0, 1) {
						rests[text(t)] = true
					}
					asleep = ""
					note = append(note, "go on")
				}
			case 8:
				// Use from after the last day is refused.
				day := text(now.AddDate(0, 0, -r.IntN(40)))
				if code, _ := d.try("POST", "/api/uses", fmt.Sprintf(`{"use_lsl_fk":%d,"use_count":7,"use_date":%q}`, call, day)); code == 200 {
					note = append(note, "use on "+day)
				}
			case 9:
				if x()["status"] == "Ended" {
					break
				}
				until := "null"
				if r.IntN(3) > 0 {
					until = fmt.Sprintf("%q", text(now.AddDate(0, 0, r.IntN(60)-10)))
				}
				if code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_until":%s}`, x()["version"], until)); code == 200 {
					note = append(note, "until "+until)
				}
			case 10:
				day := argString(x(), of.field("lse_rises").Key)
				if act("raise", "leases", id, "") {
					note = append(note, "raise from "+day)
					prices = append(prices, change{day, math.Round(prices[len(prices)-1].to*110) / 100})
				}
			case 11:
				every := []string{"Week", "Month", "Quarter"}[r.IntN(3)]
				if code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_every":%q}`, x()["version"], every)); code == 200 {
					note = append(note, every)
				}
			case 12:
				// A price that was wrong is put right.
				price := float64(20 + r.IntN(20))
				if code, _ := d.try("PATCH", fmt.Sprintf("/api/lease_lines/%d", seat), fmt.Sprintf(`{"lsl_version":%v,"lsl_price":%v}`, a.state.find("lease_lines", seat)["version"], price)); code == 200 {
					note = append(note, fmt.Sprintf("price %v", price))
					prices[len(prices)-1].to = price
				}
			case 13:
				if next, ok := dated(x()[of.field("lse_next").Key]); ok && asleep == "" {
					day := text(next.AddDate(0, 0, r.IntN(30)-8))
					if code, _ := d.try("PATCH", fmt.Sprintf("/api/leases/%d", id), fmt.Sprintf(`{"lse_version":%v,"lse_next":%q}`, x()["version"], day)); code == 200 {
						note = append(note, "next "+day)
					}
				}
			}
			check()
		}
		// Starting again changes nothing.
		was := saved(a, id)
		if e := begin(); e != nil {
			t.Fatal(strings.Join(note, "; "), ": ", e)
		}
		d.a = a
		if is := saved(a, id); was != is {
			t.Fatalf("%s: starting again changes\n%s\ninto\n%s", strings.Join(note, "; "), was, is)
		}
		// In the end everything that was used is on a bill.
		if asleep != "" || x()["status"] != "Active" {
			continue
		}
		now = now.AddDate(0, 8, 0)
		if next, _ := dated(x()[of.field("lse_next").Key]); next.After(now) {
			now = next.Add(12 * time.Hour)
		}
		for n := 0; argString(x(), of.field("lse_next").Key) <= text(now) && n < 60; n++ {
			act("bill", "leases", id, "")
		}
		check()
		for _, y := range a.state.where("uses", a.resource("uses").field("use_lsl_fk").Key, float64(call)) {
			if until := argString(x(), of.field("lse_until").Key); until != "" && argString(y, a.resource("uses").field("use_date").Key) > until {
				continue
			}
			z := a.state.find("dues", num(y[a.resource("uses").field("use_due_fk").Key]))
			if z != nil && x()["status"] == "Ended" {
				continue // It is up for billing, and somebody has to do that.
			}
			if z == nil || z[dues.field("due_bil_fk").Key] == nil || get(z, "due_state") == "Cancelled" {
				t.Fatalf("%s: use of %v is on no bill", strings.Join(note, "; "), y[a.resource("uses").field("use_date").Key])
			}
		}
	}
}

// saved is everything there is of an agreement.
func saved(a *Engine, id int) string {
	return fmt.Sprintln(a.state.find("leases", id)) + fmt.Sprintln(a.lineRows(a.state, "lease_lines", id)) + strings.Join(strings.Split(fmt.Sprint(a.state.where("dues", a.resource("dues").field("due_lse_fk").Key, float64(id))), "] map["), "\n")
}

func (d desk) try(method, path, body string) (int, string) {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer boss")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	d.a.Handler().ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// The last day of an agreement from before its billings was the last one on
// which a bill was made. The days of that bill still count.
func TestBillingsKeepLastDays(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	dir := leases(t)
	path := filepath.Join(dir, "app.json")
	full, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var app map[string]any
	if e := json.Unmarshal(full, &app); e != nil {
		t.Fatal(e)
	}
	delete(app, "Billings")
	before, _ := json.Marshal(app)
	if e := os.WriteFile(path, before, 0o600); e != nil {
		t.Fatal(e)
	}
	o := Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	d := desk{t, a}
	want := map[int]string{}
	for _, x := range [][4]string{
		{"Month", "2027-01-01", "2027-01-01", "2027-01-31"},
		{"Month", "2027-01-31", "2027-03-30", "2027-03-30"},
		{"Month", "2027-01-31", "2027-03-31", "2027-04-29"},
		{"Quarter", "2027-02-01", "2028-01-15", "2028-01-31"},
		{"Week", "2027-01-04", "2027-01-12", "2027-01-17"},
		{"Month", "2027-01-05", "", ""},
	} {
		until := "null"
		if x[2] != "" {
			until = fmt.Sprintf("%q", x[2])
		}
		d.post("boss", "/api/leases", fmt.Sprintf(`{"lse_name":"L","lse_every":%q,"lse_next":%q,"lse_until":%s,"lease_lines":[{"lsl_name":"Rent","lsl_price":100}]}`, x[0], x[1], until), 200)
		want[a.state.last("leases")] = x[3]
	}
	a.Close()
	if e := os.WriteFile(path, full, 0o600); e != nil {
		t.Fatal(e)
	}
	// Opening it again changes nothing more, nor an agreement without a charge yet.
	for n := range 3 {
		if a, e = Open(o); e != nil {
			t.Fatal(e)
		}
		if n == 1 {
			desk{t, a}.post("boss", "/api/leases", `{"lse_name":"L","lse_when":"Later","lse_start":"2027-01-01","lse_next":"2027-01-01","lse_until":"2027-06-15","lease_lines":[{"lsl_name":"Rent","lsl_price":100}]}`, 200)
		} else if n == 2 {
			id := a.state.last("leases")
			if got := argString(a.state.find("leases", id), a.resource("leases").field("lse_until").Key); got != "2027-06-15" {
				t.Errorf("a new agreement ends on %q", got)
			}
		}
		for id, last := range want {
			if got := argString(a.state.find("leases", id), a.resource("leases").field("lse_until").Key); got != last {
				t.Errorf("agreement %d ends on %q, wanted %q", id, got, last)
			}
			if n := len(a.state.where("dues", a.resource("dues").field("due_lse_fk").Key, float64(id))); n != 1 {
				t.Errorf("agreement %d has %d charges", id, n)
			}
		}
		a.Close()
	}
}

// A pause holds back days that are billed already. When their document is taken
// back during the pause, the days after it are owed again.
func TestBillingsTakenBackDuringAPause(t *testing.T) {
	for _, stop := range []string{"2027-03-01", "2027-03-10"} {
		now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
		a, e := Open(Options{Dir: leases(t), File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
		if e != nil {
			t.Fatal(e)
		}
		d := desk{t, a}
		d.post("boss", "/api/leases", `{"lse_name":"L","lse_start":"2027-03-01","lse_next":"2027-03-01","lease_lines":[{"lsl_name":"Seat","lsl_quantity":2,"lsl_price":31}]}`, 200)
		act := func(name, route string, id int, more string) {
			t.Helper()
			d.post("boss", "/api/actions/"+name, fmt.Sprintf(`{"id":%d,"version":%v%s}`, id, a.state.find(route, id)["version"], more), 200)
		}
		dues := a.resource("dues")
		open := func() (out string) {
			for _, y := range a.state.all("dues") {
				get := func(name string) any { return y[dues.field(name).Key] }
				if get("due_share").(float64) > 0 {
					out += fmt.Sprintln(get("due_from"), get("due_through"), get("due_quantity"), get("due_share"), get("due_bil_fk"))
				}
			}
			return
		}
		act("bill", "leases", 1, "")
		act("bill", "leases", 1, "")
		act("pause", "leases", 1, "")
		act("cancel", "bills", 1, "")
		if got := open(); got != "2027-04-01 2027-04-30 2 1 2\n" {
			t.Errorf("during the pause: %s", got)
		}
		now, _ = time.Parse(time.DateOnly, stop)
		act("resume", "leases", 1, fmt.Sprintf(`,"lse_next":%q`, stop))
		share := map[string]string{"2027-03-01": "1", "2027-03-10": "0.709677"}[stop]
		for _, want := range []string{"2027-04-01 2027-04-30 2 1 2\n", stop + " 2027-03-31 2 " + share + " <nil>\n"} {
			if got := open(); !strings.Contains(got, want) || strings.Count(got, "\n") != 2 {
				t.Errorf("after the pause until %s: %s, wanted %s", stop, got, want)
			}
		}
		a.Close()
	}
}

// Taking away the first day of a line that joined later does not bill it from
// the start of the agreement, also when there was a pause.
func TestBillingsFirstDayTakenAway(t *testing.T) {
	for _, during := range []bool{true, false} {
		now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		a, e := Open(Options{Dir: leases(t), File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return now }, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
		if e != nil {
			t.Fatal(e)
		}
		d := desk{t, a}
		d.post("boss", "/api/leases", `{"lse_name":"L","lse_start":"2027-01-01","lse_next":"2027-01-01","lease_lines":[{"lsl_name":"Seat","lsl_quantity":1,"lsl_price":31}]}`, 200)
		act := func(name, more string) {
			t.Helper()
			d.post("boss", "/api/actions/"+name, fmt.Sprintf(`{"id":1,"version":%v%s}`, a.state.find("leases", 1)["version"], more), 200)
		}
		lines := func(second string) {
			t.Helper()
			d.patch("boss", "/api/leases/1", fmt.Sprintf(`{"lse_version":%v,"lease_lines":[{"lsl_id":1},%s]}`, a.state.find("leases", 1)["version"], second))
		}
		for range 3 {
			act("bill", "")
		}
		now = time.Date(2027, 3, 20, 12, 0, 0, 0, time.UTC)
		act("pause", "")
		now = time.Date(2027, 4, 10, 12, 0, 0, 0, time.UTC)
		join := `{"lsl_name":"Help","lsl_quantity":1,"lsl_price":310}`
		if during {
			lines(join)
		}
		act("resume", `,"lse_next":"2027-04-15"`)
		if !during {
			lines(join)
		}
		lines(`{"lsl_id":2,"lsl_from":null}`)
		dues := a.resource("dues")
		for _, y := range a.state.where("dues", dues.field("due_lsl_fk").Key, 2.0) {
			if from := y[dues.field("due_from").Key].(string); from < "2027-04-15" {
				t.Errorf("added during the pause %v: billed from %s", during, from)
			}
		}
		if n := len(a.state.where("dues", dues.field("due_lsl_fk").Key, 2.0)); n == 0 {
			t.Error("the line is not billed at all")
		}
		a.Close()
	}
}
