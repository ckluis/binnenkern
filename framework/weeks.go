package binnenkern

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Week lets a person enter a week of small records at once, such as the hours
// of a timesheet. Rows name what one line of the week is about, and each cell
// holds the Value of one Day. A cell adds, changes or removes one record.
type Week struct {
	Day, Value, Person string
	Rows               []string
}

const mostWeekRows = 60

func (a *Engine) checkWeeks() error {
	for route, w := range a.config.Weeks {
		r := a.resource(route)
		if r == nil || a.isLine(route) || len(w.Rows) == 0 || len(w.Rows) > 5 {
			return fmt.Errorf("invalid week %s", route)
		}
		day, value, person := r.field(w.Day), r.field(w.Value), r.field(w.Person)
		if day == nil || day.Type != "date" || !numeric(value) || value.Formula != "" || value.Derived || person == nil || person.Ref == "" || person.Ref != a.config.IdentityResource {
			return fmt.Errorf("week %s needs a day, a number and a person", route)
		}
		for _, k := range w.Rows {
			if f := r.field(k); f == nil || f.Ref == "" || f.Derived || f.Managed || f.protected() {
				return fmt.Errorf("week %s cannot be about %s", route, k)
			}
		}
		for _, f := range r.Fields {
			if !f.Optional && f.Default == nil && f.From == "" && f.Formula == "" && !f.Managed && !f.Derived && f.Key != "id" && f.Key != "version" && f.Name != w.Day && f.Name != w.Value && f.Name != w.Person && !slices.Contains(w.Rows, f.Name) {
				return fmt.Errorf("week %s does not ask for %s", route, f.Name)
			}
		}
	}
	return nil
}

type weekCell struct {
	Day string
	// Name and Number head a column, such as Mon and 21.
	Name        string
	Number      int
	Today, Rest bool
	Value       float64
	Records     []Row
	// Fixed cells hold several records, or one that can no longer change.
	Fixed bool
}
type weekRow struct {
	Key   string
	IDs   []int
	Cells []weekCell
	Total float64
	// Added rows are not saved yet.
	Added bool
}
type weekSheet struct {
	Start, End, Before, Next string
	Current                  bool
	Person                   int
	Days                     []weekCell
	Rows                     []*weekRow
	Total                    float64
	Free                     bool
}

func weekKey(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, "-")
}
func (w Week) ids(key string) ([]int, bool) {
	parts := strings.Split(key, "-")
	if len(parts) != len(w.Rows) {
		return nil, false
	}
	out := make([]int, len(parts))
	for i, p := range parts {
		n, e := strconv.Atoi(p)
		if e != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// weekGrid lays out the week around a day for one person. Each extra key adds
// an empty row, such as 3-0-7 for the links 3, none and 7.
func (a *Engine) weekGrid(route, day string, person any, extra ...string) (*weekSheet, error) {
	r, w := a.resource(route), a.config.Weeks[route]
	if r == nil || w.Day == "" {
		return nil, fmt.Errorf("%s has no week", route)
	}
	if _, ok := dated(day); !ok {
		day = a.day(0)
	}
	start := weekOf(day)
	first, _ := dated(start)
	who := num(person)
	if text, ok := person.(string); ok {
		who = parseID(text)
	}
	if who == 0 {
		who = a.actor.User
	}
	s := &weekSheet{Start: start, End: dayText(first.AddDate(0, 0, 6)), Before: dayText(first.AddDate(0, 0, -7)), Next: dayText(first.AddDate(0, 0, 7)), Current: start == weekOf(a.day(0)), Person: who,
		Free: a.mayWrite(route, false, a.policy == nil) && a.mayWrite(route, true, a.policy == nil)}
	for i := range 7 {
		d := first.AddDate(0, 0, i)
		s.Days = append(s.Days, weekCell{Day: dayText(d), Name: a.when(d, "Mon"), Number: d.Day(), Today: dayText(d) == a.day(0), Rest: i > 4})
	}
	at := map[string]*weekRow{}
	row := func(key string, ids []int) *weekRow {
		if at[key] == nil {
			at[key] = &weekRow{Key: key, IDs: ids, Cells: make([]weekCell, 7)}
			for i := range 7 {
				at[key].Cells[i].Day = s.Days[i].Day
			}
			s.Rows = append(s.Rows, at[key])
		}
		return at[key]
	}
	date, value := r.field(w.Day).Key, r.field(w.Value).Key
	entries := orderBy(a.state.where(route, r.field(w.Person).Key, float64(who)), "id")
	for _, x := range entries {
		on := argString(x, date)
		if on < s.Start || on > s.End {
			continue
		}
		ids := make([]int, len(w.Rows))
		for i, k := range w.Rows {
			ids[i] = num(x[r.field(k).Key])
		}
		t, _ := dated(on)
		i := int(t.Sub(first).Hours() / 24)
		line := row(weekKey(ids), ids)
		c := &line.Cells[i]
		n, _ := x[value].(float64)
		c.Value = tidy(c.Value + n)
		c.Records = append(c.Records, a.context(*r, x, 0))
		c.Fixed = len(c.Records) > 1 || !a.editable(*r, x)
		line.Total = tidy(line.Total + n)
		s.Days[i].Value = tidy(s.Days[i].Value + n)
		s.Total = tidy(s.Total + n)
	}
	for _, key := range extra {
		ids, ok := w.ids(key)
		if ok {
			a.settleIDs(r, w, ids)
			key = weekKey(ids)
		}
		if ok && at[key] == nil && len(s.Rows) < mostWeekRows {
			row(key, ids).Added = true
		}
	}
	return s, nil
}

// settleIDs fills in the links a new record would copy from another one, such
// as the usual kind of work of a project.
func (a *Engine) settleIDs(r *Resource, w Week, ids []int) {
	x := Row{}
	for i, k := range w.Rows {
		if ids[i] > 0 {
			x[r.field(k).Key] = float64(ids[i])
		}
	}
	for i, k := range w.Rows {
		f := r.field(k)
		for from := range strings.SplitSeq(f.From, ",") {
			if ids[i] == 0 && f.From != "" {
				ids[i] = num(a.copied(a.state, *r, strings.TrimSpace(from), x))
			}
		}
	}
}

// weekPage lays out the week that the address of a page asks for: start and
// person, a row for each line that is not saved yet, add for one more with
// set.N for its Nth link, and copy for the lines of the week before.
func (v *view) weekPage(route string) (*weekSheet, error) {
	q := v.args
	extra := slices.Clone(q["row"])
	if key := q.Get("add"); key != "" {
		w := v.a.config.Weeks[route]
		if ids, ok := w.ids(key); ok {
			for i := range ids {
				if n := parseID(q.Get("set." + strconv.Itoa(i))); n > 0 {
					ids[i] = n
				}
			}
			extra = append(extra, weekKey(ids))
		}
	}
	s, e := v.a.weekGrid(route, q.Get("start"), q.Get("person"), extra...)
	if e != nil || q.Get("copy") == "" {
		return s, e
	}
	last, e := v.a.weekGrid(route, s.Before, q.Get("person"))
	if e != nil {
		return nil, e
	}
	for _, row := range last.Rows {
		extra = append(extra, row.Key)
	}
	return v.a.weekGrid(route, q.Get("start"), q.Get("person"), extra...)
}

// hours reads 1.5, 1,5 and 1:30.
func hours(text string) (float64, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	if h, m, ok := strings.Cut(text, ":"); ok {
		n, e := strconv.Atoi("0" + h)
		k, e2 := strconv.Atoi(m)
		return tidy(float64(n) + math.Round(float64(k)/60*100)/100), e == nil && e2 == nil && k >= 0 && k < 60 && len(m) == 2
	}
	n, e := strconv.ParseFloat(strings.Replace(text, ",", ".", 1), 64)
	return n, e == nil && n >= 0 && !math.IsInf(n, 0)
}

// saveWeek writes the cells that differ from what is there. Every cell comes
// with the value its writer saw, so nobody overwrites a newer one.
func (a *Engine) saveWeek(route string, form url.Values) (Row, error) {
	res, w := a.resource(route), a.config.Weeks[route]
	if res == nil || w.Day == "" {
		return nil, missing
	}
	sheet, e := a.weekGrid(route, form.Get("start"), form.Get("person"), form["row"]...)
	if e != nil {
		return nil, e
	}
	if !sheet.Free {
		return nil, forbidden
	}
	full := a.writer()
	r := *full.resource(route)
	s := full.state.clone()
	added, changed, removed := 0, 0, 0
	for _, line := range sheet.Rows {
		for i, c := range line.Cells {
			name := line.Key + "." + strconv.Itoa(i)
			if !form.Has("cell." + name) {
				continue
			}
			want, ok := hours(form.Get("cell." + name))
			if !ok {
				return nil, fmt.Errorf("%s: write %s as 1.5 or 1:30", readableDay(c.Day), strings.ToLower(res.field(w.Value).Label))
			}
			seen, _ := hours(form.Get("was." + name))
			if tidy(want) == tidy(seen) {
				continue
			}
			if seen != c.Value {
				return nil, conflict
			}
			if c.Fixed {
				return nil, fmt.Errorf("%s: change these entries one by one", readableDay(c.Day))
			}
			if len(c.Records) == 1 && want == 0 {
				removed++
				if e = full.drop(&s, r, num(c.Records[0][r.prefix()+"_id"])); e != nil {
					return nil, e
				}
				continue
			}
			in, id := Row{w.Value: want}, 0
			if len(c.Records) == 1 {
				id = num(c.Records[0][r.prefix()+"_id"])
				in[r.prefix()+"_version"] = c.Records[0][r.prefix()+"_version"]
				changed++
			} else {
				in[w.Day], in[w.Person] = c.Day, float64(sheet.Person)
				for i, k := range w.Rows {
					if line.IDs[i] > 0 {
						in[k] = float64(line.IDs[i])
					}
				}
				added++
			}
			if a.policy != nil {
				if e = a.checkRoleInput(*res, id, in); e != nil {
					return nil, e
				}
			}
			x, e := full.applyDocument(&s, r, id, in, true, "")
			if e != nil {
				return nil, fmt.Errorf("%s: %w", readableDay(c.Day), e)
			}
			for _, f := range r.Fields {
				if !f.check(x[f.Key]) {
					return nil, fmt.Errorf("%s is missing", f.Label)
				}
			}
			if a.policy != nil && a.state.scope.show(route, x) == nil {
				return nil, forbidden
			}
		}
	}
	if added+changed+removed > 0 {
		if e = a.main().commit(s); e != nil {
			return nil, e
		}
	}
	return Row{"added": added, "changed": changed, "removed": removed}, nil
}

// weekHTTP serves /api/week/ROUTE. A form keeps the page it came from.
func (a *Engine) weekHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	route, ok := strings.CutPrefix(r.URL.Path, "/api/week/")
	if !ok || !editor && a.policy == nil {
		return false
	}
	if a.resource(route) == nil || a.config.Weeks[route].Day == "" {
		http.NotFound(w, r)
		return true
	}
	switch r.Method {
	case "GET":
		q := r.URL.Query()
		s, e := a.weekGrid(route, q.Get("start"), q.Get("person"), q["row"]...)
		result(w, s, e)
	case "POST":
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.saveWeek(route, r.PostForm)
		if e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}
