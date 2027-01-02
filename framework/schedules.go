package binnenkern

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Schedules run actions without a person. One kind follows a date of each
// record, such as the next bill of a contract. The other follows the calendar,
// such as every Monday. Both run an ordinary action, with its conditions and
// the workflows it starts, once for every record that is due.
//
// The log is an ordinary resource, so it is stored and backed up with the
// rest. It also remembers which schedule a person paused.
type Schedules struct {
	Log ScheduleLog
	// Page is the page that lists the schedules, such as schedules.
	Page  string             `json:"Page,omitempty"`
	Items map[string]Routine `json:"Items"`
}

type ScheduleLog struct {
	Resource, Schedule, Status, Day, At, Person, Done, Failed, Detail string
}

type Routine struct {
	Label, Description string
	// Resource and Scope name the records, and Do the action that runs on them.
	Resource, Scope, Do string
	// Having and Without look at the records that refer to this one: a customer
	// having overdue invoices, without a recent reminder. Each names a resource
	// and a view. Of looks at the record a field links to instead.
	Having  map[string]string `json:"Having,omitempty"`
	Without map[string]string `json:"Without,omitempty"`
	Of      string            `json:"Of,omitempty"`
	// Date names the field to follow. It can also be the end of a clock, and
	// the action runs once that moment has passed.
	// Days moves the run away from that day:
	// -3 is three days before it.
	Date string `json:"Date,omitempty"`
	Days int    `json:"Days,omitempty"`
	// Within is for how many days after that it still makes sense. A record that
	// was passed over for longer is left alone.
	Within int `json:"Within,omitempty"`
	// Past also takes days from before the schedule began, or was paused.
	Past bool `json:"Past,omitempty"`
	// Off waits until a person starts it, such as emails to customers that not
	// every company wants.
	Off bool `json:"Off,omitempty"`
	// Repeat moves the date on once the action is done.
	Repeat *Repeat `json:"Repeat,omitempty"`
	// Every is day, week or month. On is the weekday, or the day of the month.
	Every string `json:"Every,omitempty"`
	On    string `json:"On,omitempty"`
	// With gives the action values it would ask a person for, such as the last
	// day an invoice covers. A day can be relative, such as $lastMonthEnd.
	With Row `json:"With,omitempty"`
	// Roles may pause the schedule and run it now. An administrator always can.
	Roles []string `json:"Roles,omitempty"`
	// Result is the page with what the schedule made.
	Result string `json:"Result,omitempty"`
}

// Repeat describes how the date of a record moves. Steps gives the length of
// each value of the Every field: 7d is seven days and 3m three months.
type Repeat struct {
	Every string            `json:"Every,omitempty"`
	Steps map[string]string `json:"Steps,omitempty"`
	// Length stands in for both when every record moves by the same time, such
	// as 12m for a price that rises once a year.
	Length string `json:"Length,omitempty"`
	// Day keeps the day of the month, so that a date on the 31st comes back to
	// the 31st after a shorter month.
	Day string `json:"Day,omitempty"`
	// Until names the last day. After it, the date is cleared and Last is set.
	Until string `json:"Until,omitempty"`
	Last  Row    `json:"Last,omitempty"`
	// Rest keeps one more date after the last day, for what can be billed only
	// when it is over.
	Rest bool `json:"Rest,omitempty"`
	// First fills an empty date, one length after another one.
	First *First `json:"First,omitempty"`
}

// First counts from the first of the From fields that has a date, until the
// day lies ahead. A record without a value in With has no such date, such as
// one without a fixed term.
type First struct {
	From []string `json:"From"`
	With string   `json:"With"`
}

// firstDate is the day that a schedule starts with for a record. It is empty
// when no schedule fills the field.
func (a *Engine) firstDate(r Resource, f Field, x Row) string {
	if a.config.Schedules == nil || f.Type != "date" {
		return ""
	}
	for _, item := range a.config.Schedules.Items {
		if item.Resource != r.Route || item.Date != f.Name || item.Repeat == nil || item.Repeat.First == nil {
			continue
		}
		p := item.Repeat
		if with := x[r.field(p.First.With).Key]; with == nil || with == "" || with == 0.0 {
			return ""
		}
		length := p.length(&r, x)
		for _, name := range p.First.From {
			day, ok := dated(x[r.field(name).Key])
			if !ok || length == "" {
				continue
			}
			today, _ := dated(a.day(0))
			next, anchor := following(day, length, day.Day())
			for !next.After(today) {
				next, anchor = following(next, length, anchor)
			}
			return dayText(next)
		}
	}
	return ""
}

// again tells whether a schedule runs an action again and again on one
// record. The date then moves on, even when there was nothing to make.
func (a *Engine) again(action string) bool {
	if a.config.Schedules != nil {
		for _, x := range a.config.Schedules.Items {
			if x.Do == action && x.Repeat != nil {
				return true
			}
		}
	}
	return false
}

// length says how far the date of a record moves.
func (p Repeat) length(r *Resource, x Row) string {
	if p.Length != "" {
		return p.Length
	}
	return p.Steps[argString(x, r.field(p.Every).Key)]
}

const (
	scheduleRunning = "Running"
	scheduleRan     = "Ran"
	schedulePaused  = "Paused"
	scheduleResumed = "Resumed"

	// mostMissed stops a wrong first date from making hundreds of documents.
	mostMissed = 60
	// atOnce lets other work in between the records of a long run.
	atOnce = 20
)

var (
	scheduleStates = []string{scheduleRunning, scheduleRan, schedulePaused, scheduleResumed}
	stepLength     = regexp.MustCompile(`^([1-9][0-9]{0,2})([dm])$`)
	fieldName      = regexp.MustCompile(`\b[a-z][a-z0-9]{2}_[A-Za-z0-9_]+\b`)
	weekdays       = []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
)

func (a *Engine) checkSchedules() error {
	c := a.config.Schedules
	if c == nil {
		return nil
	}
	l := c.Log
	if a.config.IdentityResource == "" {
		return fmt.Errorf("schedules need people")
	}
	if e := a.checkKept("schedules", l.Resource, []wantedField{
		{l.Schedule, "string", "", false, false, ""}, {l.Status, "string", "", false, false, ""}, {l.Day, "date", "", false, false, ""},
		{l.At, "string", "", false, false, ""}, {l.Person, "integer", a.config.IdentityResource, false, true, ""},
		{l.Done, "integer", "", false, false, ""}, {l.Failed, "integer", "", false, false, ""}, {l.Detail, "string", "", false, true, ""},
	}); e != nil {
		return e
	}
	if states := a.resource(l.Resource).field(l.Status).Enum; !slices.Equal(states, scheduleStates) {
		return fmt.Errorf("%s needs the values %v", l.Status, scheduleStates)
	}
	for name, x := range c.Items {
		bad := func(why string) error { return fmt.Errorf("schedule %s %s", name, why) }
		r, d := a.resource(x.Resource), a.config.Actions[x.Do]
		if !ident.MatchString(name) || x.Label == "" || r == nil || x.Scope != "" && a.config.Views[x.Resource][x.Scope] == nil {
			return bad("needs a label, a resource and one of its views")
		}
		at := x.Resource
		if x.Of != "" {
			f := r.field(x.Of)
			if f == nil || f.Ref == "" {
				return bad("looks at no record through " + x.Of)
			}
			at = f.Ref
		}
		for _, list := range []map[string]string{x.Having, x.Without} {
			for route, view := range list {
				if a.linkTo(route, at) == nil || a.config.Views[route][view] == nil {
					return bad(fmt.Sprintf("needs one link from %s to %s, and a view", route, at))
				}
			}
		}
		if d.Resource != x.Resource || d.Event != "" || d.Extension != nil || d.watched() || d.Self != "" || d.Attach.asks() && d.Attach.Suggest == "" {
			return bad("needs an action of " + x.Resource + " that runs without a person")
		}
		for _, k := range d.Inputs {
			_, suggested := d.Suggest[k]
			if v, given := x.With[k]; given {
				if f := a.input(d, k); f == nil || !f.check(v) && !relativeDay(*f, v) {
					return bad("gives a wrong value for " + k)
				}
				suggested = true
			}
			if f := a.input(d, k); !suggested && !slices.Contains(d.Optional, k) && !d.Choices[k].First && (f == nil || f.Default == nil || a.isMe(*f)) {
				return bad("cannot fill in " + k)
			}
		}
		for k := range x.With {
			if !slices.Contains(d.Inputs, k) {
				return bad("gives a value the action does not ask for: " + k)
			}
		}
		for _, role := range x.Roles {
			if _, ok := a.config.Policies[role]; !ok {
				return bad("names unknown role " + role)
			}
		}
		if (x.Date == "") == (x.Every == "") || x.Date == "" && (x.Days != 0 || x.Repeat != nil) || x.Every == "" && x.On != "" {
			return bad("follows either a Date or the calendar with Every")
		}
		if x.Every != "" {
			n, e := strconv.Atoi(x.On)
			if !(x.Every == "day" && x.On == "" || x.Every == "week" && slices.Contains(weekdays, x.On) || x.Every == "month" && e == nil && n >= 1 && n <= 31) {
				return bad("runs every day, week or month, on a weekday or a day of the month")
			}
			continue
		}
		plain := func(name, kind string) *Field {
			if f := r.field(name); f != nil && f.Type == kind && f.Formula == "" && !f.Managed && !f.protected() {
				return f
			}
			return nil
		}
		if x.Within < 0 || x.Within > 365 || x.Within > 0 && (x.Date == "" || x.Repeat != nil || a.isTarget(x.Resource, x.Date)) {
			return bad("can wait for up to 365 days after a date that does not repeat")
		}
		if a.isTarget(x.Resource, x.Date) && x.Days == 0 && x.Repeat == nil {
			continue
		}
		date := plain(x.Date, "date")
		if date == nil || x.Days < -365 || x.Days > 365 {
			return bad("follows no date of " + x.Resource)
		}
		p := x.Repeat
		if p == nil {
			continue
		}
		if !date.Optional || x.Days != 0 {
			return bad("repeats by a date that can be empty")
		}
		if p.Length != "" {
			if p.Every != "" || len(p.Steps) > 0 || !stepLength.MatchString(p.Length) {
				return bad("needs either one length such as 12m or a field with fixed values")
			}
		} else {
			every := plain(p.Every, "string")
			if every == nil || len(every.Enum) == 0 {
				return bad("repeats by a field with fixed values")
			}
			// Without a value there is no next date.
			for _, view := range []string{x.Scope, a.config.Actions[x.Do].Scope} {
				if every.Optional && !slices.ContainsFunc(a.config.Views[x.Resource][view], func(c Condition) bool { return c.Field == p.Every && c.Op == "present" }) {
					return bad("needs " + p.Every + " to be present in its view")
				}
			}
			for _, v := range every.Enum {
				if !stepLength.MatchString(p.Steps[v]) {
					return bad("needs a length such as 7d or 1m for " + v)
				}
			}
		}
		if s := p.First; s != nil {
			at := func(name string) int {
				return slices.IndexFunc(r.Fields, func(f Field) bool { return f.Name == name })
			}
			with := r.field(s.With)
			if with == nil || with.protected() || !with.Optional && with.Type != "number" || at(s.With) > at(x.Date) || p.Every != "" && at(p.Every) > at(x.Date) || len(s.From) == 0 {
				return bad("starts by a field that can be empty and comes before its date")
			}
			for _, name := range s.From {
				if plain(name, "date") == nil || name == x.Date || at(name) > at(x.Date) {
					return bad("starts from a date that comes before its own")
				}
			}
		}
		if p.Rest && p.Until == "" {
			return bad("needs a last day to go on after it")
		}
		if p.Day != "" && (plain(p.Day, "integer") == nil || !r.field(p.Day).Optional) || p.Until != "" && plain(p.Until, "date") == nil {
			return bad("names a wrong field to repeat by")
		}
		for k, v := range p.Last {
			if f := r.field(k); f == nil || k == x.Date || !f.check(v) {
				return bad("cannot set " + k + " after the last date")
			}
		}
	}
	return nil
}

// linkTo is the only field of a resource that refers to another. A link that is
// copied from a record it follows only counts when there is no other. One that a
// company added itself does not count next to one of the application, whose
// rules mean their own.
func (a *Engine) linkTo(route, to string) *Field {
	links := a.linksInto(a.resource(route), to)
	for _, copied := range []bool{false, true} {
		var link *Field
		for _, f := range links {
			if (f.Follows != "") == copied {
				if link != nil {
					return nil
				}
				link = f
			}
		}
		if link != nil {
			return link
		}
	}
	return nil
}

// linksInto lists the fields of a resource that refer to another: those of the
// application, or without any those that a company added.
func (a *Engine) linksInto(r *Resource, to string) (ours []*Field) {
	if r == nil {
		return nil
	}
	var theirs []*Field
	for i := range r.Fields {
		if f := &r.Fields[i]; f.Ref != to {
			continue
		} else if f.Own != nil {
			theirs = append(theirs, f)
		} else {
			ours = append(ours, f)
		}
	}
	if ours == nil {
		return theirs
	}
	return ours
}

// chosenBy lists the records a schedule concerns today.
func (a *Engine) chosenBy(x Routine) []Row {
	rows := a.inScope(x.Resource, x.Scope)
	if len(x.Having)+len(x.Without) == 0 {
		return rows
	}
	at, key := x.Resource, "id"
	if x.Of != "" {
		f := a.resource(x.Resource).field(x.Of)
		at, key = f.Ref, f.Key
	}
	keep := func(list map[string]string, want bool) {
		for route, view := range list {
			link, linked := a.linkTo(route, at).Key, map[int]bool{}
			for _, y := range a.inScope(route, view) {
				linked[num(y[link])] = true
			}
			out := []Row{}
			for _, y := range rows {
				if linked[num(y[key])] == want {
					out = append(out, y)
				}
			}
			rows = out
		}
	}
	keep(x.Having, true)
	keep(x.Without, false)
	return rows
}

// checkActionWaits looks at what holds an action back.
func (a *Engine) checkActionWaits() error {
	for _, name := range sortedKeys(a.config.Actions) {
		d := a.config.Actions[name]
		if len(d.Without) == 0 {
			if d.Of != "" {
				return fmt.Errorf("action %s has Of without Without", name)
			}
			continue
		}
		r, at := a.resource(d.Resource), d.Resource
		if d.Of != "" && r != nil {
			f := r.field(d.Of)
			if f == nil || f.Ref == "" {
				return fmt.Errorf("action %s looks at no record through %s", name, d.Of)
			}
			at = f.Ref
		}
		for _, route := range sortedKeys(d.Without) {
			if r == nil || a.resource(route) == nil || a.linkTo(route, at) == nil || a.config.Views[route][d.Without[route]] == nil {
				return fmt.Errorf("action %s needs one link from %s to %s, and a view", name, route, at)
			}
		}
	}
	return nil
}

// linkedAs looks again at the records that refer to one of them.
func (a *Engine) linkedAs(x Routine, row Row) bool {
	at, key := x.Resource, row["id"]
	if x.Of != "" {
		f := a.resource(x.Resource).field(x.Of)
		at, key = f.Ref, row[f.Key]
	}
	for i, list := range []map[string]string{x.Having, x.Without} {
		for route, view := range list {
			some := slices.ContainsFunc(a.state.where(route, a.linkTo(route, at).Key, key), func(y Row) bool {
				return a.eligible(Action{Resource: route, Scope: view}, y)
			})
			if some == (i == 1) {
				return false
			}
		}
	}
	return true
}

// isTarget tells whether a field is the moment at which a clock runs out.
func (a *Engine) isTarget(route, name string) bool {
	return slices.ContainsFunc(a.clocks(route), func(c clockKeys) bool { return c.Due == name })
}

// quiet names the state in which nothing was due. Schedules that follow a
// clock look again every minute.
func (a *Engine) quiet() string {
	at := a.day(0)
	for _, x := range a.config.Schedules.Items {
		if a.isTarget(x.Resource, x.Date) {
			at = a.now().Format("2006-01-02T15:04")
		}
	}
	return fmt.Sprintf("%d %d %s", a.version, a.state.Revision, at)
}

func dated(v any) (time.Time, bool) {
	t, e := time.Parse(time.DateOnly, fmt.Sprint(v))
	return t, e == nil
}
func dayText(t time.Time) string { return t.Format(time.DateOnly) }

// monthDay is a day of a month, or the last one when the month is shorter.
func monthDay(year int, month time.Month, n int) time.Time {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
	return last.AddDate(0, 0, min(n, last.Day())-last.Day())
}

// following is the date after from, and the day of the month it aims for.
func following(from time.Time, length string, anchor int) (time.Time, int) {
	m := stepLength.FindStringSubmatch(length)
	n, _ := strconv.Atoi(m[1])
	if m[2] == "d" {
		return from.AddDate(0, 0, n), from.Day()
	}
	// A person may have moved the date, and then its own day counts.
	if anchor <= from.Day() || from.AddDate(0, 0, 1).Day() != 1 {
		anchor = from.Day()
	}
	return monthDay(from.Year(), from.Month()+time.Month(n), anchor), anchor
}

// occurrence is the latest day on or before today that the calendar names.
func (x Routine) occurrence(today time.Time) time.Time {
	switch x.Every {
	case "week":
		return today.AddDate(0, 0, -(int(today.Weekday())-slices.Index(weekdays, x.On)+7)%7)
	case "month":
		n, _ := strconv.Atoi(x.On)
		if t := monthDay(today.Year(), today.Month(), n); !t.After(today) {
			return t
		}
		return monthDay(today.Year(), today.Month()-1, n)
	}
	return today
}

// after is the next day the calendar names once day has passed.
func (x Routine) after(day time.Time) time.Time {
	for t := day.AddDate(0, 0, 1); ; t = t.AddDate(0, 0, 1) {
		if x.occurrence(t).Equal(t) {
			return t
		}
	}
}

// scheduling reads and writes the log.
type scheduling struct {
	*Schedules
	full                                                *Engine
	r                                                   *Resource
	name, status, day, at, person, done, failed, detail string
}

func (a *Engine) scheduling() *scheduling {
	c := a.config.Schedules
	if c == nil {
		return nil
	}
	full := a.writer()
	r, l := full.resource(c.Log.Resource), c.Log
	k := func(name string) string { return r.field(name).Key }
	return &scheduling{Schedules: c, full: full, r: r, name: k(l.Schedule), status: k(l.Status), day: k(l.Day), at: k(l.At), person: k(l.Person), done: k(l.Done), failed: k(l.Failed), detail: k(l.Detail)}
}

// entries lists the log of one schedule, the latest last.
func (c *scheduling) entries(s *State, name string) []Row {
	out := slices.Clone(s.where(c.r.Route, c.name, name))
	slices.SortFunc(out, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	return out
}

// standing tells whether a schedule is on, and since which day. Days that
// passed before then are not made up for.
func (c *scheduling) standing(s *State, name string) (on bool, since string) {
	for _, x := range slices.Backward(c.entries(s, name)) {
		switch x[c.status] {
		case schedulePaused:
			return false, argString(x, c.day)
		case scheduleResumed:
			return true, argString(x, c.day)
		}
	}
	return !c.Items[name].Off, ""
}

func (c *scheduling) write(s *State, name, status, day string, person int) (Row, error) {
	in := Row{c.Log.Schedule: name, c.Log.Status: status, c.Log.Day: day, c.Log.At: c.full.now().Format(time.RFC3339Nano), c.Log.Done: 0.0, c.Log.Failed: 0.0}
	if person > 0 {
		in[c.Log.Person] = float64(person)
	}
	x, e := c.full.applyDocument(s, *c.r, 0, in, true, keptAction)
	if e != nil {
		return nil, e
	}
	return s.edit(c.r.Route, num(x["id"])), nil
}

// open finds or adds the entry of a day that the schedule itself writes.
func (c *scheduling) open(s *State, name, status, day string) (Row, error) {
	for _, x := range c.entries(s, name) {
		if x[c.day] == day && x[c.person] == nil && (x[c.status] == scheduleRunning || x[c.status] == scheduleRan) {
			return s.edit(c.r.Route, num(x["id"])), nil
		}
	}
	return c.write(s, name, status, day, 0)
}

// note counts one record in an entry. A record that failed before and is done
// now leaves the list of failures.
func (c *scheduling) note(x Row, title, reason string) {
	lines := []string{}
	for line := range strings.SplitSeq(argString(x, c.detail), "\n") {
		if line != "" && !strings.HasPrefix(line, title+": ") {
			lines = append(lines, line)
		}
	}
	if reason == "" {
		x[c.done] = float64(num(x[c.done]) + 1)
	} else {
		text := []rune(strings.Join(strings.Fields(reason), " "))
		lines = append(lines, title+": "+string(text[:min(len(text), 200)]))
	}
	x[c.failed] = float64(len(lines))
	for limit := cmp.Or(c.r.field(c.Log.Detail).Limit, 4000); len(strings.Join(lines, "\n")) > limit; {
		lines = lines[1:]
	}
	delete(x, c.detail)
	if len(lines) > 0 {
		x[c.detail] = strings.Join(lines, "\n")
	}
	x[c.at] = c.full.now().Format(time.RFC3339Nano)
	x["version"] = float64(num(x["version"]) + 1)
}

// firedKey marks that a schedule was done with a record for one day. It is
// saved together with what the action did, so nothing runs twice.
func firedKey(name string, id int, day string) string {
	return fmt.Sprintf("schedule/%s/%d/%s", name, id, day)
}

// due lists the records a schedule has to run on, and the day it runs for.
func (a *Engine) due(c *scheduling, name string, x Routine) (rows []Row, on string) {
	today, _ := dated(a.day(0))
	running, since := c.standing(&a.state, name)
	if !running || since == "" {
		return nil, ""
	}
	all := a.chosenBy(x)
	if x.Every != "" {
		on = dayText(x.occurrence(today))
		if on < since {
			return nil, ""
		}
		for _, y := range c.entries(&a.state, name) {
			if y[c.day] == on && y[c.person] == nil && y[c.status] == scheduleRan {
				return nil, ""
			}
		}
		for _, y := range all {
			if !a.state.Fired[firedKey(name, num(y["id"]), on)] {
				rows = append(rows, y)
			}
		}
		return rows, on
	}
	on = dayText(today)
	key, last := a.resource(x.Resource).field(x.Date).Key, dayText(today.AddDate(0, 0, -x.Days))
	first := ""
	if t, ok := dated(since); ok && x.Repeat == nil && !x.Past {
		first = dayText(t.AddDate(0, 0, -x.Days))
	}
	if x.Within > 0 {
		first = max(first, dayText(today.AddDate(0, 0, -x.Days-x.Within)))
	}
	if a.isTarget(x.Resource, x.Date) {
		last = a.now().Format(momentText)
	}
	for _, y := range all {
		if at := argString(y, key); at != "" && at <= last && at >= first && (x.Repeat != nil || !a.state.Fired[firedKey(name, num(y["id"]), at)]) {
			rows = append(rows, y)
		}
	}
	return rows, on
}

// runSchedule runs the action of a schedule on one record. The marker or the
// next date is saved in the same commit, and so is the line in the log.
func (a *Engine) runSchedule(name string, x Routine, row Row, on string, person int) error {
	// It stays the work of the application when somebody starts it early.
	defer func(was bool) { a.itself = was }(a.itself)
	a.itself = true
	c, r, d := a.scheduling(), a.resource(x.Resource), a.config.Actions[x.Do]
	id := num(row["id"])
	title := strings.TrimSpace(numberOf(r, id) + " " + a.recordTitle(*r, row))
	entry := func(s *State) (Row, error) {
		if person > 0 {
			list := c.entries(s, name)
			return s.edit(c.r.Route, num(list[len(list)-1]["id"])), nil
		}
		status := scheduleRan
		if x.Every != "" {
			status = scheduleRunning
		}
		return c.open(s, name, status, on)
	}
	var date any
	if x.Date != "" {
		date = row[r.field(x.Date).Key]
	}
	run := func() error {
		// What this run did for another record can matter, such as a customer
		// with two deliveries who was asked something a moment ago.
		if !a.linkedAs(x, row) {
			return nothingLeft
		}
		if p := x.Repeat; p != nil {
			from, ok := dated(date)
			if !ok {
				return fmt.Errorf("the next date is missing")
			}
			for n := 0; dayText(from) <= a.day(0); n++ {
				if n == mostMissed {
					return fmt.Errorf("more than %d dates have passed. Set a later date", mostMissed)
				}
				from, _ = following(from, p.length(r, row), 0)
			}
		}
		if reason := a.unavailable(x.Do, row, true); reason != "" {
			return fmt.Errorf("%s", reason)
		}
		in := Row{"id": float64(id), "version": row["version"]}
		for _, k := range d.Inputs {
			if d.keeps(k) {
				continue
			}
			if v := a.suggest(d, k, row); v != nil {
				in[k] = v
			}
		}
		a.also = func(s *State) error {
			switch {
			case x.Repeat != nil:
				// The action moved the date.
			case x.Date != "":
				s.Fired[firedKey(name, id, fmt.Sprint(date))] = true
			case person == 0:
				s.Fired[firedKey(name, id, on)] = true
			}
			y, e := entry(s)
			if e == nil {
				c.note(y, title, "")
			}
			return e
		}
		defer func() { a.also = nil }()
		for k, v := range x.With {
			if in[k] = v; relativeDay(*a.input(a.config.Actions[x.Do], k), v) {
				in[k] = a.relative(fmt.Sprint(v))
			}
		}
		_, e := a.act(x.Do, in, true, nil)
		return e
	}
	failure := run()
	if failure == nil {
		return nil
	}
	if errors.Is(failure, nothingLeft) && x.Repeat == nil {
		if person > 0 {
			return nil
		}
		if x.Date != "" {
			on = fmt.Sprint(date)
		}
		s := a.state.clone()
		if s.Fired == nil {
			s.Fired = map[string]bool{}
		}
		s.Fired[firedKey(name, id, on)] = true
		return a.commit(s)
	}
	s := a.state.clone()
	y, e := entry(&s)
	if e != nil {
		return e
	}
	c.note(y, title, a.inWords(failure.Error()))
	if e = a.commit(s); e != nil {
		return e
	}
	return failure
}

// inWords replaces the names of fields in a refusal with their labels.
func (a *Engine) inWords(text string) string {
	return fieldName.ReplaceAllStringFunc(text, func(name string) string {
		for i := range a.model {
			if f := a.model[i].field(name); f != nil {
				return strings.ToLower(a.model[i].noun() + " " + f.Label)
			}
		}
		return name
	})
}

// moveOn sets the date of a record to the next one after the action that
// belongs to it, and tells whether there was one.
func (a *Engine) moveOn(s *State, action string, id int) (bool, error) {
	if a.config.Schedules == nil {
		return false, nil
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Schedules.Items)) {
		x := a.config.Schedules.Items[name]
		if x.Do != action || x.Repeat == nil {
			continue
		}
		r, p, row := a.resource(x.Resource), x.Repeat, s.find(x.Resource, id)
		from, ok := dated(row[r.field(x.Date).Key])
		if !ok {
			return false, fmt.Errorf("set the next date first")
		}
		anchor := 0
		if p.Day != "" {
			anchor = num(row[r.field(p.Day).Key])
		}
		next, anchor := following(from, p.length(r, row), anchor)
		values := Row{r.prefix() + "_version": row["version"], x.Date: dayText(next)}
		if p.Day != "" {
			values[p.Day] = float64(anchor)
		}
		if p.Until != "" {
			last := next
			if p.Rest {
				last = from
			}
			if until := argString(row, r.field(p.Until).Key); until != "" && dayText(last) > until {
				values[x.Date] = nil
				maps.Copy(values, p.Last)
			}
		}
		if e := a.closeBill(s, name, id); e != nil {
			return true, e
		}
		if values[x.Date] == nil {
			if e := a.endBill(s, name, id, dayText(from)); e != nil {
				return true, e
			}
		}
		if y := s.find(x.Resource, id); y != nil {
			values[r.prefix()+"_version"] = y["version"]
		}
		_, e := a.applyOperation(s, *r, id, values, false, x.Do)
		return true, e
	}
	return false, nil
}

func (a *Engine) startSchedules() {
	if a.config.Schedules == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopSchedules, a.schedulesDone = cancel, make(chan struct{})
	go func() {
		defer close(a.schedulesDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var more bool
				if e := steady(func() (e error) { more, e = a.runSchedules(); return }); !more || e != nil {
					break
				}
			}
		}
	}()
}

// runSchedules does a part of what is due, and tells whether there is more. A
// record that failed waits until it changes, a person asks, or the next day.
func (a *Engine) runSchedules() (bool, error) {
	release, e := a.acquire(true)
	if e != nil {
		return false, e
	}
	idle := a.config.Schedules == nil || a.quietAt == a.quiet()
	release()
	if idle {
		return false, nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return false, e
	}
	defer done()
	c := a.scheduling()
	if c == nil {
		return false, nil
	}
	who := a.actor
	a.actor = Identity{Role: "admin"}
	a.principal = "worker"
	defer func() { a.actor = who }()
	today := a.day(0)
	left := atOnce
	for _, name := range slices.Sorted(maps.Keys(c.Items)) {
		x := c.Items[name]
		a.origin = "schedule " + name
		if on, since := c.standing(&a.state, name); on && since == "" {
			// A new schedule starts today and leaves the past alone.
			s := a.state.clone()
			if _, e = c.write(&s, name, scheduleResumed, today, 0); e == nil {
				e = a.commit(s)
			}
			if e != nil {
				return false, e
			}
		}
		if e = a.closeFinished(c, name, x); e != nil {
			return false, e
		}
		rows, on := a.due(c, name, x)
		if on == "" {
			continue
		}
		waiting := false
		for _, row := range rows {
			tried := fmt.Sprintf("%s/%v/%v/%s", name, row["id"], row["version"], today)
			if a.tried[tried] {
				continue
			}
			if left == 0 {
				waiting = true
				break
			}
			left--
			if a.runSchedule(name, x, row, on, 0) != nil {
				if a.tried == nil {
					a.tried = map[string]bool{}
				}
				a.tried[tried] = true
			}
		}
		if x.Every == "" || waiting {
			continue
		}
		s := a.state.clone()
		y, e := c.open(&s, name, scheduleRan, on)
		if e != nil {
			return false, e
		}
		if y[c.status] != scheduleRan {
			// Without a new version the database would keep the old status, and an
			// engine that opens later would run it again.
			y[c.status], y["version"] = scheduleRan, float64(num(y["version"])+1)
		}
		if e = a.commit(s); e != nil {
			return false, e
		}
	}
	if left == 0 {
		return true, nil
	}
	// A record can be due again at once, after the server was off for long.
	for name, x := range c.Items {
		rows, _ := a.due(c, name, x)
		for _, row := range rows {
			if !a.tried[fmt.Sprintf("%s/%v/%v/%s", name, row["id"], row["version"], today)] {
				return true, nil
			}
		}
	}
	a.quietAt = a.quiet()
	return false, nil
}

// closeFinished ends the entry of a schedule that an earlier release had
// finished. That release saved the end without the entry itself, so the entry
// still says that it runs, and records that fit only since then would get their
// turn too. Such a save changed no record and marked none as done, which no
// other save of a schedule does. One that was really broken off has none, and
// goes on. An engine looks once for each day.
func (a *Engine) closeFinished(c *scheduling, name string, x Routine) error {
	if a.db == nil || x.Every == "" {
		return nil
	}
	today, _ := dated(a.day(0))
	on := dayText(x.occurrence(today))
	at := name + "/" + on
	if a.endings[at] {
		return nil
	}
	if a.endings == nil {
		a.endings = map[string]bool{}
	}
	for _, y := range c.entries(&a.state, name) {
		if y[c.day] != on || y[c.person] != nil || y[c.status] != scheduleRunning {
			continue
		}
		ns, ended := a.db.schema, false
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// A save of the origin history wrote all markers again, so what is
		// before it cannot be told.
		if e := a.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM `+ns+`commits m WHERE m.origin=$1 AND m.principal='worker'
 AND m.revision>(SELECT min(revision) FROM `+ns+`record_changes WHERE resource=$2 AND record_id=$3)
 AND m.revision>(SELECT coalesce(max(revision),0) FROM `+ns+`commits WHERE origin='history' AND principal='system')
 AND NOT EXISTS(SELECT FROM `+ns+`record_changes r WHERE r.revision=m.revision)
 AND NOT EXISTS(SELECT FROM `+ns+`history h WHERE h.revision=m.revision))`, "schedule "+name, c.r.Route, num(y["id"])).Scan(&ended); e != nil {
			return e
		}
		if !ended {
			continue
		}
		s := a.state.clone()
		z := s.edit(c.r.Route, num(y["id"]))
		z[c.status], z["version"] = scheduleRan, float64(num(z["version"])+1)
		if e := a.commit(s); e != nil {
			return e
		}
	}
	a.endings[at] = true
	return nil
}

// maySchedule tells whether the caller pauses a schedule and runs it now.
func (a *Engine) maySchedule(x Routine) bool {
	return a.actor.User > 0 && (a.policy == nil || slices.Contains(x.Roles, a.actor.Role))
}

// schedule pauses a schedule, starts it again or runs it now.
func (a *Engine) schedule(name, do string) (Row, error) {
	c := a.scheduling()
	if c == nil {
		return nil, missing
	}
	x, ok := c.Items[name]
	if !ok {
		return nil, missing
	}
	if !a.maySchedule(x) {
		return nil, forbidden
	}
	root, today := a.main(), a.day(0)
	on, _ := c.standing(&root.state, name)
	s := root.state.clone()
	switch {
	case do == "pause" && on:
		_, e := c.write(&s, name, schedulePaused, today, a.actor.User)
		if e == nil {
			e = root.commit(s)
		}
		return Row{"name": name, "on": false}, e
	case do == "resume" && !on:
		_, e := c.write(&s, name, scheduleResumed, today, a.actor.User)
		if e == nil {
			e = root.commit(s)
		}
		return Row{"name": name, "on": true}, e
	case do == "run":
		if x.Date != "" && !on {
			return nil, fmt.Errorf("start the schedule again first")
		}
	default:
		return nil, conflict
	}
	rows := root.chosenBy(x)
	if x.Date != "" {
		rows, _ = root.due(c, name, x)
	}
	if len(rows) > maxBatch {
		rows = rows[:maxBatch]
	}
	y, e := c.write(&s, name, scheduleRan, today, a.actor.User)
	if e != nil {
		return nil, e
	}
	entry := num(y["id"])
	if e = root.commit(s); e != nil {
		return nil, e
	}
	who := root.actor
	root.actor = Identity{User: a.actor.User, Role: "admin"}
	defer func() { root.actor = who }()
	for _, row := range rows {
		root.runSchedule(name, x, root.state.find(x.Resource, num(row["id"])), today, a.actor.User)
	}
	y = root.state.find(c.r.Route, entry)
	done, failed := []Row{}, []Row{}
	for range num(y[c.done]) {
		done = append(done, Row{})
	}
	for line := range strings.SplitSeq(argString(y, c.detail), "\n") {
		if title, reason, ok := strings.Cut(line, ": "); ok {
			failed = append(failed, Row{"title": title, "reason": reason})
		}
	}
	return Row{"name": name, "label": x.Label, "done": done, "failed": failed}, nil
}

// schedules is what the page about schedules shows. Everyone who can read the
// records of a schedule sees when it runs.
func (a *Engine) schedules() []Row {
	c := a.scheduling()
	out := []Row{}
	if c == nil {
		return out
	}
	full, today := a.main(), a.day(0)
	now, _ := dated(today)
	for _, name := range slices.Sorted(maps.Keys(c.Items)) {
		x := c.Items[name]
		r := a.resource(x.Resource)
		if r == nil || !a.maySchedule(x) {
			continue
		}
		on, since := c.standing(&full.state, name)
		next, count := "", 0
		if x.Every != "" {
			next = dayText(x.after(now))
			count = len(full.chosenBy(x))
		} else {
			key := full.resource(x.Resource).field(x.Date).Key
			for _, row := range full.chosenBy(x) {
				if text := argString(row, key); full.isTarget(x.Resource, x.Date) {
					if text > a.now().Format(momentText) {
						count++
						if next == "" || text < next {
							next = text
						}
					}
					continue
				}
				t, ok := dated(row[key])
				if !ok {
					continue
				}
				at := dayText(t.AddDate(0, 0, x.Days))
				if x.Repeat == nil && at <= today {
					continue
				}
				count++
				if next == "" || at < next {
					next = at
				}
			}
		}
		if full.isTarget(x.Resource, x.Date) && next != "" {
			next = a.moment(next)
		}
		runs := []Row{}
		for _, y := range slices.Backward(c.entries(&full.state, name)) {
			if len(runs) == 12 {
				break
			}
			by := ""
			if person := num(y[c.person]); person > 0 {
				by = a.named(person)
			}
			failures := []string{}
			if text := argString(y, c.detail); text != "" {
				failures = strings.Split(text, "\n")
			}
			runs = append(runs, Row{"status": y[c.status], "day": argString(y, c.day), "at": argString(y, c.at), "by": by, "done": num(y[c.done]), "failed": num(y[c.failed]), "failures": failures})
		}
		failing := 0
		if len(runs) > 0 {
			failing = runs[0]["failed"].(int)
		}
		if x.Date != "" && failing > 0 {
			// Whoever fixes or pauses the record takes care of it.
			rows, _ := full.due(c, name, x)
			failing = len(rows)
		}
		every := ""
		switch x.Every {
		case "day":
			every = a.say("Every day")
		case "week":
			every = a.sayWith("Every {1}", lowerIn(a, x.On))
		case "month":
			every = a.sayWith("Every month on day {1}", x.On)
		}
		out = append(out, Row{"name": name, "label": x.Label, "description": x.Description, "resource": x.Resource, "every": every, "on": on, "new": x.Off && !on && since == "", "since": since, "next": next, "count": count, "runs": runs, "failing": failing, "result": x.Result, "href": address("/"+x.Resource, url.Values{"scope": {x.Scope}}), "may": a.maySchedule(x), "held": full.opt.HoldSchedules})
	}
	return out
}

// upcoming lists the next dates of a record that repeats.
func (a *Engine) upcoming(name string, id, n int) []string {
	c := a.config.Schedules
	if c == nil {
		return nil
	}
	x := c.Items[name]
	r := a.resource(x.Resource)
	if r == nil || x.Repeat == nil || r.field(x.Date) == nil {
		return nil
	}
	row, p := a.state.find(x.Resource, id), x.Repeat
	at, ok := dated(row[r.field(x.Date).Key])
	if !ok {
		return nil
	}
	anchor, until := 0, ""
	if p.Day != "" {
		anchor = num(row[r.field(p.Day).Key])
	}
	if p.Until != "" {
		until = argString(row, r.field(p.Until).Key)
	}
	out := []string{}
	for len(out) < min(n, mostMissed) && (until == "" || dayText(at) <= until) {
		out = append(out, dayText(at))
		at, anchor = following(at, p.length(r, row), anchor)
	}
	return out
}

// stuck lists the schedules whose last run left something undone.
func (a *Engine) stuck() []Row {
	c := a.scheduling()
	if c == nil || c.Page == "" || !a.opens(c.Page) {
		return nil
	}
	if !a.main().hasPage(c.Page, "index.html") && !a.main().hasPage(c.Page+".html") {
		return nil
	}
	var out []Row
	for _, x := range a.schedules() {
		if n := x["failing"].(int); n > 0 && x["on"] == true {
			run := x["runs"].([]Row)[0]
			detail := ""
			if list := run["failures"].([]string); len(list) > 0 {
				detail = list[0]
			}
			out = append(out, Row{"key": fmt.Sprintf("schedules/%v-%v", x["name"], run["day"]), "resource": x["resource"], "id": 0, "title": fmt.Sprintf("%v: %d not done", x["label"], n), "number": "", "detail": detail, "value": "", "due": "", "href": "/" + c.Page + "#" + argString(x, "name"), "actions": []Row{}})
		}
	}
	return out
}

func (a *Engine) schedulesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/schedules" || a.config.Schedules == nil || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		reply(w, a.schedules())
	case "POST":
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.schedule(r.PostForm.Get("name"), r.PostForm.Get("do"))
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
