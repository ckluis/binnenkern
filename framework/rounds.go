package binnenkern

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Rounds are periods that repeat for every group, such as cycles of two weeks.
// A team says how long they are, and the framework makes them ahead of time.
// When one is closed, what is still open moves on to the next, and the round
// keeps what it achieved.
type Rounds struct {
	// Group links the round to its team. Number counts them per team, and Name
	// is a text such as Cycle 4 that somebody can change.
	Group, Number, From, Until string
	Name                       string `json:"Name,omitempty"`
	// Closed is a yes or no that an action or a schedule sets when it is over.
	Closed string
	// Weeks, Day, Gap and Ahead are fields of the group: how long a round takes,
	// the day it starts on, the weeks between two, and how many wait. Without
	// weeks a team has none. Day is a choice of weekdays.
	Weeks, Day string
	Gap        string `json:"Gap,omitempty"`
	Ahead      string `json:"Ahead,omitempty"`
	// Work is the list with Stages whose records belong to a round by Link.
	Work, Link string
	// Stay lists the kinds that do not move on, such as what nobody planned yet.
	Stay []string `json:"Stay,omitempty"`
	// Points is a number on the work. The rest are numbers on the round, kept
	// when it closes: how much there was, how much got done and how much moved.
	Points string      `json:"Points,omitempty"`
	Totals RoundTotals `json:"Totals,omitempty"`
}
type RoundTotals struct {
	Count       string `json:"Count,omitempty"`
	Done        string `json:"Done,omitempty"`
	Moved       string `json:"Moved,omitempty"`
	Points      string `json:"Points,omitempty"`
	DonePoints  string `json:"DonePoints,omitempty"`
	MovedPoints string `json:"MovedPoints,omitempty"`
}

const (
	roundAction = "@round"
	mostAhead   = 12
	mostWeeks   = 26
)

func (a *Engine) checkRounds() error {
	for route, c := range a.config.Rounds {
		r, work := a.resource(route), a.resource(c.Work)
		wrong := func(name string) error { return fmt.Errorf("invalid field %q for the rounds in %s", name, route) }
		if r == nil || work == nil || a.isLine(route) {
			return fmt.Errorf("invalid rounds %s", route)
		}
		group := r.field(c.Group)
		if group == nil || group.Ref == "" || group.Optional || group.protected() {
			return wrong(c.Group)
		}
		if f := r.field(c.Number); f == nil || f.Type != "integer" || f.Formula != "" {
			return wrong(c.Number)
		}
		for _, name := range []string{c.From, c.Until} {
			if f := r.field(name); f == nil || f.Type != "date" || f.Optional || f.Formula != "" {
				return wrong(name)
			}
		}
		if f := r.field(c.Name); c.Name != "" && (f == nil || f.Type != "string" || len(f.Enum) > 0) {
			return wrong(c.Name)
		}
		if f := r.field(c.Closed); f == nil || f.Type != "boolean" || f.Formula != "" {
			return wrong(c.Closed)
		}
		to := a.resource(group.Ref)
		for i, name := range []string{c.Weeks, c.Gap, c.Ahead} {
			if f := to.field(name); (name != "" || i == 0) && (f == nil || f.Type != "integer" || f.Formula != "") {
				return wrong(name)
			}
		}
		if f := to.field(c.Day); f == nil || len(f.Enum) == 0 || slices.ContainsFunc(f.Enum, func(day string) bool { return weekdayOf(day) < 0 }) {
			return wrong(c.Day)
		}
		stages, ok := a.config.Stages[c.Work]
		if f := work.field(c.Link); !ok || stages.Done == "" || f == nil || f.Ref != route || !f.Optional || f.protected() {
			return fmt.Errorf("the rounds in %s need work with stages and a link to them", route)
		}
		for _, kind := range c.Stay {
			if !slices.Contains(work.field(stages.Stage).Enum, kind) {
				return fmt.Errorf("the rounds in %s name an unknown stage %q", route, kind)
			}
		}
		if f := work.field(c.Points); c.Points != "" && (f == nil || !numeric(f) || f.protected()) {
			return wrong(c.Points)
		}
		for _, name := range []string{c.Totals.Count, c.Totals.Done, c.Totals.Moved, c.Totals.Points, c.Totals.DonePoints, c.Totals.MovedPoints} {
			if f := r.field(name); name != "" && (f == nil || !numeric(f) || f.Formula != "" || !f.Derived) {
				return wrong(name)
			}
		}
	}
	return nil
}

func weekdayOf(name string) int {
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.EqualFold(d.String(), name) {
			return int(d)
		}
	}
	return -1
}

// rounds keeps the periods of a team going after the team or one of its rounds
// changed.
func (a *Engine) rounds(s *State, r Resource, before, x Row, create bool) error {
	for _, route := range sortedKeys(a.config.Rounds) {
		c := a.config.Rounds[route]
		own := a.resource(route)
		if route == r.Route {
			key := r.field(c.Closed).Key
			if x[key] == true && before[key] != true && !create {
				if e := a.closeRound(s, route, x); e != nil {
					return e
				}
			}
			continue
		}
		if own.field(c.Group).Ref != r.Route {
			continue
		}
		touched := create
		for _, name := range []string{c.Weeks, c.Day, c.Gap, c.Ahead} {
			if f := r.field(name); f != nil && x[f.Key] != before[f.Key] {
				touched = true
			}
		}
		if touched {
			if e := a.roundsAhead(s, route, num(x["id"])); e != nil {
				return e
			}
		}
	}
	return nil
}

// roundsOf lists the rounds of a group in the order of their days.
func (a *Engine) roundsOf(s *State, route string, group int) []Row {
	c, r := a.config.Rounds[route], a.resource(route)
	from := r.field(c.From).Key
	rows := slices.Clone(s.where(route, r.field(c.Group).Key, float64(group)))
	slices.SortStableFunc(rows, func(x, y Row) int { return strings.Compare(argString(x, from), argString(y, from)) })
	return rows
}

// roundsAhead makes rounds until enough of them wait. The first one starts on
// the next day of the week that the team begins on, today included. Rounds that
// exist stay as they are, so somebody can move the days of one.
func (a *Engine) roundsAhead(s *State, route string, group int) error {
	c, r := a.config.Rounds[route], *a.resource(route)
	to := a.resource(r.field(c.Group).Ref)
	team := s.find(to.Route, group)
	number := func(name string, other, most int) int {
		if f := to.field(name); f != nil && team[f.Key] != nil {
			return max(0, min(num(team[f.Key]), most))
		}
		return other
	}
	weeks := number(c.Weeks, 0, mostWeeks)
	if team == nil || weeks == 0 {
		return nil
	}
	gap, ahead := number(c.Gap, 0, mostWeeks), number(c.Ahead, 2, mostAhead)
	today := a.day(0)
	waiting, last, top := 0, "", 0
	for _, x := range a.roundsOf(s, route, group) {
		top = max(top, num(x[r.field(c.Number).Key]))
		last = max(last, argString(x, r.field(c.Until).Key))
		if argString(x, r.field(c.From).Key) > today && x[r.field(c.Closed).Key] != true {
			waiting++
		}
	}
	start, _ := dated(today)
	if day, ok := dated(last); ok && last >= today {
		start = day.AddDate(0, 0, 1+7*gap)
	}
	if want := weekdayOf(argString(team, to.field(c.Day).Key)); want >= 0 {
		for int(start.Weekday()) != want {
			start = start.AddDate(0, 0, 1)
		}
	}
	// The one that runs now does not wait, so it comes on top.
	running := last >= today
	for n := 0; n <= mostAhead && (waiting < ahead || !running); n++ {
		end := start.AddDate(0, 0, 7*weeks-1)
		top++
		values := Row{c.Group: float64(group), c.Number: float64(top), c.From: dayText(start), c.Until: dayText(end)}
		if c.Name != "" {
			values[c.Name] = r.noun() + " " + fmt.Sprint(top)
		}
		if _, e := a.applyOperation(s, r, 0, values, false, roundAction); e != nil {
			return e
		}
		running = true
		if dayText(start) > today {
			waiting++
		}
		start = end.AddDate(0, 0, 1+7*gap)
	}
	return nil
}

// closeRound writes down what a round achieved and moves the rest along.
func (a *Engine) closeRound(s *State, route string, x Row) error {
	c, r := a.config.Rounds[route], *a.resource(route)
	id, group := num(x["id"]), num(x[r.field(c.Group).Key])
	if e := a.roundsAhead(s, route, group); e != nil {
		return e
	}
	var next Row
	for _, y := range a.roundsOf(s, route, group) {
		if next == nil && y[r.field(c.Closed).Key] != true && argString(y, r.field(c.From).Key) > argString(x, r.field(c.From).Key) {
			next = y
		}
	}
	work := *a.resource(c.Work)
	stages := a.config.Stages[c.Work]
	link, done, stage := work.field(c.Link).Key, work.field(stages.Done).Key, work.field(stages.Stage).Key
	var count, finished, moved int
	var points, donePoints, movedPoints float64
	for _, y := range slices.Clone(s.where(c.Work, link, float64(id))) {
		worth := 0.0
		if f := work.field(c.Points); f != nil {
			worth, _ = y[f.Key].(float64)
		}
		// What was dropped does not count as work.
		if y[done] == true && y[stage] != stages.Finished[0] {
			continue
		}
		count, points = count+1, points+worth
		if y[done] == true {
			finished, donePoints = finished+1, donePoints+worth
			continue
		}
		moved, movedPoints = moved+1, movedPoints+worth
		var to any
		if next != nil && !slices.Contains(c.Stay, argString(y, stage)) {
			to = next["id"]
		}
		if _, e := a.applyOperation(s, work, num(y["id"]), Row{work.prefix() + "_version": y["version"], c.Link: to}, false, roundAction); e != nil {
			return fmt.Errorf("%s: %w", a.recordTitle(work, y), e)
		}
	}
	x = s.edit(route, id)
	for name, n := range map[string]float64{c.Totals.Count: float64(count), c.Totals.Done: float64(finished), c.Totals.Moved: float64(moved), c.Totals.Points: points, c.Totals.DonePoints: donePoints, c.Totals.MovedPoints: movedPoints} {
		if f := r.field(name); f != nil {
			x[f.Key] = tidy(n)
		}
	}
	return nil
}

// round tells how a round stands: what is planned, begun and done, in records
// and in points, and for each of its days how much was done by then.
func (v *view) round(route string, id any) (Row, error) {
	c, ok := v.a.config.Rounds[route]
	r, work := v.a.resource(route), v.a.resource(c.Work)
	if !ok {
		return nil, fmt.Errorf("%s has no rounds", route)
	}
	if r == nil || work == nil {
		return nil, nil
	}
	x := v.a.state.find(route, idIn(id))
	if x == nil {
		return nil, nil
	}
	stages := v.a.config.Stages[c.Work]
	link, done, stage := work.field(c.Link), work.field(stages.Done), work.field(stages.Stage)
	if link == nil || done == nil || stage == nil {
		return nil, nil
	}
	stamp := work.field(stages.Ended)
	out := Row{"count": 0, "done": 0, "active": 0, "points": 0.0, "donePoints": 0.0, "activePoints": 0.0, "blank": 0}
	by := map[string][2]float64{}
	add := func(name string, points float64) {
		out[name] = out[name].(int) + 1
		out[name+"Points"] = tidy(out[name+"Points"].(float64) + points)
	}
	for _, y := range v.a.state.where(c.Work, link.Key, float64(idIn(id))) {
		if y[done.Key] == true && y[stage.Key] != stages.Finished[0] {
			continue
		}
		worth := 0.0
		if f := work.field(c.Points); f != nil {
			worth, _ = y[f.Key].(float64)
			if y[f.Key] == nil {
				out["blank"] = out["blank"].(int) + 1
			}
		}
		out["count"], out["points"] = out["count"].(int)+1, tidy(out["points"].(float64)+worth)
		switch {
		case y[done.Key] == true:
			add("done", worth)
			day := ""
			if stamp != nil {
				day = argString(y, stamp.Key)
			}
			n := by[day]
			by[day] = [2]float64{n[0] + 1, n[1] + worth}
		case slices.Contains(stages.Active, argString(y, stage.Key)):
			add("active", worth)
		}
	}
	from, until, today := argString(x, r.field(c.From).Key), argString(x, r.field(c.Until).Key), v.a.day(0)
	var days []Row
	sum := [2]float64{}
	for day, n := range by {
		if day < from {
			sum[0], sum[1] = sum[0]+n[0], sum[1]+n[1]
		}
	}
	start, okay := dated(from)
	for t := start; okay && dayText(t) <= until && len(days) < 7*mostWeeks+7; t = t.AddDate(0, 0, 1) {
		n := by[dayText(t)]
		sum[0], sum[1] = sum[0]+n[0], sum[1]+n[1]
		days = append(days, Row{"day": dayText(t), "done": sum[0], "donePoints": tidy(sum[1]), "passed": dayText(t) <= today, "rest": t.Weekday() == time.Saturday || t.Weekday() == time.Sunday})
	}
	out["days"] = days
	switch {
	case x[r.field(c.Closed).Key] == true:
		out["state"] = "closed"
	case from > today:
		out["state"] = "ahead"
	case until < today:
		out["state"] = "over"
	default:
		out["state"] = "now"
	}
	end, _ := dated(until)
	now, _ := dated(today)
	out["left"] = max(0, int(end.Sub(now).Hours()/24)+1)
	return out, nil
}

// roundNow is the record of the round that a group is in, or the first one that
// follows.
func (v *view) roundNow(route string, group any) Row {
	c, ok := v.a.config.Rounds[route]
	r := v.a.resource(route)
	if !ok || r == nil {
		return nil
	}
	for _, x := range v.a.roundsOf(&v.a.state, route, idIn(group)) {
		if x[r.field(c.Closed).Key] != true && argString(x, r.field(c.Until).Key) >= v.a.day(0) {
			return v.a.context(*r, x, 0)
		}
	}
	return nil
}

// teamwork tells whether a change to a record can change others through stages,
// trees, relations or rounds.
func (a *Engine) teamwork(route string) bool {
	if a.config.Stages[route].State != "" || a.config.Trees[route].Parent != "" || a.config.Relations[route].List != "" || a.config.Rounds[route].Group != "" {
		return true
	}
	for work, c := range a.config.Stages {
		if a.resource(work).field(c.State).Ref == route {
			return true
		}
	}
	for rounds, c := range a.config.Rounds {
		if a.resource(rounds).field(c.Group).Ref == route {
			return true
		}
	}
	return false
}
