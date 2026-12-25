package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// A list of an administrator can be looked at as a table, as a board with a
// lane for each value of a field, or as a calendar by a day. The administrator
// says how it opens, and the address of the page can ask for another one.

const (
	mostLanes    = 30
	cardsPerLane = 60
	cardsPerDay  = 4
	mostInMonth  = 1000
)

// laneable fields divide records over the lanes of a board.
func (a *Engine) laneable(f Field) bool {
	switch f.kind() {
	case "choice":
		return len(f.Enum) <= mostLanes
	case "yesno":
		return true
	case "link":
		return !f.Any && a.resource(f.Ref) != nil && a.state.size(f.Ref) <= mostLanes
	}
	return false
}

// laneFields and dayFields are what a board and a calendar can go by. The first
// one is the best guess.
func (a *Engine) laneFields(r *Resource) []Field {
	var out []Field
	for _, kind := range []string{"choice", "yesno", "link"} {
		for _, f := range r.listed() {
			if f.kind() == kind && f.Name != r.prefix()+"_active" && !f.historyExcluded() && f.Formula == "" && a.laneable(f) {
				out = append(out, f)
			}
		}
	}
	return out
}

func (a *Engine) dayFields(r *Resource) []Field {
	var out []Field
	for _, f := range r.listed() {
		if f.kind() == "date" && !f.Quiet && !f.historyExcluded() {
			out = append(out, f)
		}
	}
	return out
}

func namedIn(list []Field, names ...string) *Field {
	for _, name := range names {
		if i := slices.IndexFunc(list, func(f Field) bool { return f.Name == name }); i >= 0 {
			return &list[i]
		}
	}
	if len(list) > 0 {
		return &list[0]
	}
	return nil
}

// shows tells whether a list is a list, a board or a calendar now. Lists of the
// application choose that on their own pages.
func (v *view) shows(r *Resource) string {
	if r.Own == nil {
		return "list"
	}
	mode := v.args.Get("mode")
	if mode == "" {
		mode = r.Own.Opens
	}
	if mode == "board" && len(v.a.laneFields(r)) > 0 || mode == "calendar" && len(v.a.dayFields(r)) > 0 {
		return mode
	}
	return "list"
}

// listMode tells how to show a list now, and what else there is.
func (v *view) listMode(route string) Row {
	r := v.a.resource(route)
	if r == nil || r.Own == nil {
		return nil
	}
	mode, lanes := v.shows(r), v.a.laneFields(r)
	modes, by := []Row{}, ""
	for _, name := range []string{"list", "board", "calendar"} {
		if name == "list" || name == "board" && len(lanes) > 0 || name == "calendar" && len(v.a.dayFields(r)) > 0 {
			modes = append(modes, Row{"name": name, "active": name == mode, "href": v.url("mode", name)})
		}
	}
	if mode == "board" {
		by = namedIn(lanes, v.args.Get("group"), r.Own.Lanes).Label
	}
	return Row{"mode": mode, "modes": modes, "by": by}
}

// letter gives a page the key that changes one field, when the viewer can.
func (v *view) letter(route, key string, f *Field) string {
	if !slices.ContainsFunc(v.a.inlineFields(route), func(g Field) bool { return g.Name == f.Name }) {
		return ""
	}
	b, _ := json.Marshal(Row{"route": route, "keys": []Row{{"key": key, "field": f.Name, "label": f.Label}}})
	return string(b)
}

// card is what a board and a calendar show of one record. Moves tells whether
// the viewer may change the field that places it.
func (v *view) card(r *Resource, x Row, by *Field, moves bool, shown []Field) Row {
	id := x[r.prefix()+"_id"]
	title := v.nameOn(r, x)
	out := Row{"id": id, "title": title, "about": v.aboutOn(r, x, title), "moves": moves && slices.Contains(strings.Fields(v.edits(r.Route, id)), by.Name)}
	details := []Row{}
	for _, f := range shown {
		if x[f.Name] == nil || x[f.Name] == "" || len(details) == 4 {
			continue
		}
		details = append(details, Row{"label": f.Label, "text": v.cell(f, x)})
	}
	out["details"] = details
	return out
}

// aboutOn is who a record is about, such as the customer of an invoice or the
// person who is away. The title of the record may say that already.
func (v *view) aboutOn(r *Resource, x Row, title string) string {
	names := choices(v.a.config.Presentation[r.Route].Party)
	if g, ok := v.a.config.Ranges[r.Route]; ok {
		names = append(names, g.Person)
	}
	for _, name := range names {
		if f := r.listedField(name); f != nil && x[name] != nil {
			if text := v.cell(*f, x); !strings.Contains(title, text) {
				return text
			}
		}
	}
	return ""
}

// nameOn is what a card calls a record: its title, or its number without one.
func (v *view) nameOn(r *Resource, x Row) string {
	p := v.a.config.Presentation[r.Route]
	if f := r.field(p.Title); f != nil && p.Named == "" && x[f.Name] != nil {
		if text := v.cell(*f, x); text != "" {
			return text
		}
	}
	if x := v.a.state.find(r.Route, num(x[r.prefix()+"_id"])); x != nil {
		return v.a.readTitle(*r, x)
	}
	return numberOf(r, num(x[r.prefix()+"_id"]))
}

// listBoard divides a list over lanes. Every lane counts all its records and
// brings the first ones.
func (v *view) listBoard(route string, rows any) (Row, error) {
	r := v.a.resource(route)
	if r == nil || r.Own == nil {
		return nil, nil
	}
	fields := v.a.laneFields(r)
	f := namedIn(fields, v.args.Get("group"), r.Own.Lanes)
	if f == nil {
		return nil, nil
	}
	type lane struct {
		value any
		label string
		shut  bool
	}
	var lanes []lane
	switch f.kind() {
	case "choice":
		for _, one := range f.Enum {
			lanes = append(lanes, lane{one, v.a.word(one), f.Own != nil && slices.Contains(f.Own.Closed, one)})
		}
		if f.Own != nil {
			// What an administrator wrote stays as it is.
			for i := range lanes {
				lanes[i].label = lanes[i].value.(string)
			}
		}
	case "yesno":
		lanes = []lane{{true, "Yes", false}, {false, "No", false}}
	case "link":
		to := *v.a.resource(f.Ref)
		for _, x := range v.a.state.all(f.Ref) {
			lanes = append(lanes, lane{x["id"], v.a.readTitle(to, x), x["active"] == false})
		}
		slices.SortStableFunc(lanes, func(x, y lane) int { return strings.Compare(strings.ToLower(x.label), strings.ToLower(y.label)) })
	}
	lanes = append(lanes, lane{nil, "Without " + strings.ToLower(f.Label), true})
	may := v.a.mayWrite(route, false, v.a.policy == nil)
	keys := v.letter(route, "s", f)
	shown := []Field{}
	title := v.a.config.Presentation[route].Title
	for _, c := range v.columns(route) {
		if g := c["field"].(Field); g.Name != f.Name && g.Name != title && g.Name != r.prefix()+"_active" {
			shown = append(shown, g)
		}
	}
	out := []Row{}
	for _, l := range lanes {
		some := whereOf(rows, f.Name, "missing")
		if l.value != nil {
			some = whereOf(rows, f.Name, "eq", l.value)
		}
		n, e := length(some)
		if e != nil {
			return nil, e
		}
		// A lane for what is not set, or for a choice of before, is only there
		// while it has something.
		if n == 0 && l.shut {
			continue
		}
		first, e := top(cardsPerLane, some)
		if e != nil {
			return nil, e
		}
		cards := []Row{}
		for _, x := range first {
			cards = append(cards, v.card(r, x, f, keys != "", shown))
		}
		key, more := "", v.url("mode", "list", "group", "", "filter", f.Name, "op", "missing")
		one := Row{"label": l.label, "count": n, "cards": cards, "put": "", "add": ""}
		if l.value != nil {
			key, more = plain(l.value), v.url("mode", "list", "group", "", "filter", f.Name, "op", "eq", "value", plain(l.value))
			if may && !l.shut {
				one["add"] = "/create?" + url.Values{"resource": {route}, f.Name: {key}}.Encode()
			}
		}
		if one["more"], one["key"] = "", key; n > len(first) {
			one["more"] = more
		}
		if keys != "" && !(l.shut && l.value != nil) && !(l.value == nil && !f.Optional) {
			one["put"] = url.Values{f.Name: {key}}.Encode()
		}
		out = append(out, one)
	}
	return Row{"field": f.Name, "label": f.Label, "lanes": out, "keys": keys, "words": f.kind() == "choice"}, nil
}

// monthIn reads the month a calendar shows.
func (v *view) monthIn() time.Time {
	if t, e := time.Parse("2006-01", v.args.Get("month")); e == nil && t.Year() >= 1900 && t.Year() < 2200 {
		return t
	}
	t, _ := time.Parse(time.DateOnly, v.a.day(0))
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// usualDays are the first and the last day by which a calendar shows a list
// until somebody picks another one.
func (v *view) usualDays(r *Resource) (day, until string) {
	if r.Own != nil {
		return r.Own.Day, r.Own.Until
	}
	p := v.a.config.Presentation[r.Route]
	if p.Day != "" {
		return p.Day, p.Until
	}
	if g, ok := v.a.config.Ranges[r.Route]; ok {
		return g.From, g.Until
	}
	fields := v.a.dayFields(r)
	for _, name := range append([]string{p.Due}, p.List...) {
		if name != "" && slices.ContainsFunc(fields, func(f Field) bool { return f.Name == name }) {
			return name, ""
		}
	}
	return "", ""
}

// onCalendar tells whether a list has a day that people see, so that a calendar
// of it makes sense.
func (v *view) onCalendar(route string) bool {
	r := v.a.resource(route)
	if r == nil {
		return false
	}
	day, _ := v.usualDays(r)
	return day != "" && r.listedField(day) != nil
}

// listCalendar puts a list on the days of a month. A record with a last day
// takes up every day until then.
func (v *view) listCalendar(route string, rows any) (Row, error) {
	r := v.a.resource(route)
	if r == nil {
		return nil, nil
	}
	fields := v.a.dayFields(r)
	day, end := v.usualDays(r)
	f := namedIn(fields, v.args.Get("day"), day)
	if f == nil {
		return nil, nil
	}
	var last *Field
	if i := slices.IndexFunc(fields, func(g Field) bool { return g.Name == end && g.Name != f.Name }); i >= 0 && f.Name == day {
		last = &fields[i]
	}
	month := v.monthIn()
	from := month.AddDate(0, 0, -(int(month.Weekday())+6)%7)
	until := month.AddDate(0, 1, -1)
	until = until.AddDate(0, 0, (7-int(until.Weekday()))%7)
	text := func(t time.Time) string { return t.Format(time.DateOnly) }
	in := whereOf(whereOf(rows, f.Name, "gte", text(from)), f.Name, "lte", text(until))
	found, e := top(mostInMonth, in)
	if e != nil {
		return nil, e
	}
	if last != nil {
		// What began before and goes on.
		before, e := top(mostInMonth, whereOf(whereOf(rows, f.Name, "lt", text(from)), last.Name, "gte", text(from)))
		if e != nil {
			return nil, e
		}
		found = slices.Concat(before, found)
	}
	type event struct {
		card       Row
		start, end string
	}
	keys := v.letter(route, "d", f)
	moves := keys != "" && (last == nil || v.letter(route, "d", last) != "")
	var events []event
	for _, x := range found {
		one := event{card: v.card(r, x, f, moves, nil)}
		one.start, _ = x[f.Name].(string)
		if one.end = one.start; last != nil {
			if to, ok := x[last.Name].(string); ok && to > one.start {
				one.end = to
			}
		}
		events = append(events, one)
	}
	// Longer ones go first, so that they stay on one line through the week.
	slices.SortStableFunc(events, func(x, y event) int {
		if n := strings.Compare(x.start, y.start); n != 0 {
			return n
		}
		return strings.Compare(y.end, x.end)
	})
	may := v.a.mayWrite(route, false, v.a.policy == nil)
	today := v.a.day(0)
	weeks := []Row{}
	for start := from; !start.After(until); start = start.AddDate(0, 0, 7) {
		first, end := text(start), text(start.AddDate(0, 0, 6))
		var slots [7][]*event
		for i := range events {
			one := &events[i]
			if one.start > end || one.end < first {
				continue
			}
			var on []int
			for d := range 7 {
				if day := text(start.AddDate(0, 0, d)); day >= one.start && day <= one.end {
					on = append(on, d)
				}
			}
			at := 0
			for slices.ContainsFunc(on, func(d int) bool { return at < len(slots[d]) && slots[d][at] != nil }) {
				at++
			}
			for _, d := range on {
				for len(slots[d]) <= at {
					slots[d] = append(slots[d], nil)
				}
				slots[d][at] = one
			}
		}
		days := []Row{}
		for d := range 7 {
			at := start.AddDate(0, 0, d)
			day := text(at)
			cards, every, more, first := []Row{}, []Row{}, 0, 0
			for i, one := range slots[d] {
				if one != nil {
					every = append(every, one.card)
					if one.start == day || d == 0 {
						first++
					}
				}
				if i >= cardsPerDay {
					if one != nil {
						more++
					}
					continue
				}
				if one == nil {
					cards = append(cards, nil)
					continue
				}
				length, until := 0, ""
				if last != nil && one.end > one.start {
					until = one.end
				}
				if x, e := time.Parse(time.DateOnly, one.start); e == nil {
					if y, e := time.Parse(time.DateOnly, one.end); e == nil {
						length = int(y.Sub(x).Hours() / 24)
					}
				}
				cards = append(cards, Row{"id": one.card["id"], "title": one.card["title"], "about": one.card["about"], "moves": one.card["moves"], "begins": one.start == day, "ends": one.end == day, "shows": one.start == day || d == 0, "until": until, "length": length})
			}
			x := Row{"day": day, "number": at.Day(), "name": v.a.when(at, "Monday, January 2"), "short": v.a.when(at, "Mon"), "here": at.Month() == month.Month(), "today": day == today, "weekend": d > 4, "cards": cards, "more": more, "every": every, "first": first, "add": "", "put": ""}
			if may {
				x["add"] = "/create?" + url.Values{"resource": {route}, f.Name: {day}}.Encode()
			}
			if moves {
				x["put"] = url.Values{f.Name: {day}}.Encode()
			}
			days = append(days, x)
		}
		weeks = append(weeks, Row{"days": days})
	}
	undated, e := length(whereOf(rows, f.Name, "missing"))
	if e != nil {
		return nil, e
	}
	others := []Row{}
	for _, g := range fields {
		others = append(others, Row{"label": g.Label, "active": g.Name == f.Name, "href": v.url("day", g.Name)})
	}
	also := ""
	if last != nil {
		also = last.Name
	}
	return Row{"field": f.Name, "label": f.Label, "until": also, "month": v.a.when(month, "January 2006"), "weeks": weeks, "keys": keys,
		"fields": others, "total": len(events), "full": len(found) >= mostInMonth, "undated": undated, "undatedHref": v.url("mode", "list", "month", "", "day", "", "filter", f.Name, "op", "missing"),
		"before": v.url("month", month.AddDate(0, -1, 0).Format("2006-01")), "after": v.url("month", month.AddDate(0, 1, 0).Format("2006-01")), "now": v.url("month", ""), "present": today[:7] == month.Format("2006-01")}, nil
}

// describeViews reads how a list opens. A list without fields has nothing to go
// by yet, so that comes with a change.
func (a *Engine) describeViews(o *OwnList, route string, in Row) error {
	r := a.resource(route)
	for _, x := range []struct {
		key   string
		to    *string
		kinds []string
		words string
	}{{"lanes", &o.Lanes, []string{"choice", "yesno", "link"}, "a choice, a yes or no or a link"}, {"day", &o.Day, []string{"date"}, "a day"}, {"until", &o.Until, []string{"date"}, "a day"}} {
		v, given := in[x.key]
		if !given {
			continue
		}
		name, _ := v.(string)
		if f := r.fieldOrNil(name); name != "" && (f == nil || !slices.Contains(x.kinds, f.kind())) {
			return fmt.Errorf("choose %s of this list", x.words)
		}
		*x.to = name
	}
	if o.Until != "" && o.Until == o.Day {
		return fmt.Errorf("the first and the last day are two fields")
	}
	if v, given := in["opens"]; given {
		text, _ := v.(string)
		if !slices.Contains([]string{"", "list", "board", "calendar"}, text) {
			return fmt.Errorf("a list opens as a list, a board or a calendar")
		}
		if o.Opens = text; text == "list" {
			o.Opens = ""
		}
	}
	return nil
}
