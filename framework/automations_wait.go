package binnenkern

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A rule can wait between two steps: for hours or days, or until a date of the
// record. What came before the wait is saved when it starts. The run then rests
// with the steps it still has, so a rule that changes meanwhile does not change
// what already began.

const (
	runPaused = "Paused"

	mostWaitDays  = 365
	mostWaitHours = 240
	// mostWoken is how many runs go on in one go.
	mostWoken = 500
)

// remains is what a run still has to do after a wait.
type remains struct {
	// Any and If are the conditions of the rule, and To is the value that
	// started it. The record has to meet them still, except for those that the
	// steps before the wait ended themselves.
	Any bool             `json:"any,omitempty"`
	If  []automationTest `json:"if,omitempty"`
	To  []automationTest `json:"to,omitempty"`
	// Wait is there for a date of the record, which can move meanwhile.
	Wait *automationStep `json:"wait,omitempty"`
	// Lines say what the steps before did.
	Lines []string         `json:"lines,omitempty"`
	Then  []automationStep `json:"then"`
}

// waits tells whether rules can wait here.
func (c *Automations) waits() bool { return c != nil && c.Runs.Until != "" }

func (c *automating) remainsOf(run Row) (*remains, error) {
	if !c.waits() || argString(run, c.left) == "" {
		return nil, nil
	}
	x := &remains{}
	return x, json.Unmarshal([]byte(argString(run, c.left)), x)
}

func (a *Engine) proveWait(r *Resource, step automationStep, last, inside bool) error {
	if step.Time != "" {
		if _, e := time.Parse("15:04", step.Time); e != nil || len(step.Time) != 5 || step.Hours != 0 {
			return fmt.Errorf("write a time of day such as 09:00, for a wait of days")
		}
	}
	switch {
	case !a.config.Automations.waits():
		return fmt.Errorf("choose what to do")
	case inside:
		return fmt.Errorf("a branch cannot wait. Wait before or after the choice")
	case step.Field != "":
		if f := r.fieldOrNil(step.Field); !testable(f) || f.Type != "date" {
			return fmt.Errorf("choose a date to wait for")
		}
		if step.Hours != 0 || step.Days < -mostWaitDays || step.Days > mostWaitDays {
			return fmt.Errorf("stay within a year of the date")
		}
	case (step.Days == 0) == (step.Hours == 0) && step.Time == "" || step.Days < 0 || step.Days > mostWaitDays || step.Hours < 0 || step.Hours > mostWaitHours:
		return fmt.Errorf("wait 1 to %d hours, or 1 to %d days", mostWaitHours, mostWaitDays)
	}
	if last {
		return fmt.Errorf("add what happens after the wait")
	}
	return nil
}

func instant(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// waitEnds is the moment a wait is over. It is empty when the record has no
// date to wait for.
func (a *Engine) waitEnds(r *Resource, row Row, step automationStep) string {
	now := a.now().In(a.location())
	clock, _ := time.Parse("15:04", cmp.Or(step.Time, "00:00"))
	at := func(day time.Time, more int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day()+more, clock.Hour(), clock.Minute(), 0, 0, a.location())
	}
	if step.Field == "" && step.Time != "" {
		end := at(now, step.Days)
		if step.Days == 0 && !end.After(now) {
			end = at(now, 1)
		}
		return instant(end)
	}
	if step.Field == "" {
		return instant(now.AddDate(0, 0, step.Days).Add(time.Duration(step.Hours) * time.Hour))
	}
	f := r.fieldOrNil(step.Field)
	if f == nil {
		return ""
	}
	day, ok := dated(argString(row, f.Key))
	if !ok {
		return ""
	}
	return instant(at(day, step.Days))
}

// outcome is how a part of a run ended.
type outcome struct {
	status string
	lines  []string
	until  string
	rest   *remains
}

// takeUntilWait takes steps up to the end, or up to a wait that is not over.
func (a *Engine) takeUntilWait(s *State, c *automating, r *Resource, id int, run, rule Row, x remains) (outcome, error) {
	out := outcome{status: runDone, lines: x.Lines}
	for {
		at := slices.IndexFunc(x.Then, func(step automationStep) bool { return step.Do == "wait" })
		part := x.Then
		if at >= 0 {
			part = x.Then[:at]
		}
		lines, e := a.takeSteps(s, c, r, id, run, rule, part)
		if e != nil {
			return outcome{}, e
		}
		if out.lines = append(slices.Clip(out.lines), lines...); at < 0 {
			return out, nil
		}
		wait := x.Then[at]
		x.Then = x.Then[at+1:]
		var row Row
		if r != nil {
			row = s.find(r.Route, id)
			x = a.stillMet(s, r, x, row)
		}
		until := a.waitEnds(r, row, wait)
		if until == "" {
			out.status, out.lines = runSkipped, append(out.lines, noDate(r, wait))
			return out, nil
		}
		if until > instant(a.now()) {
			if wait.Field != "" {
				x.Wait = &wait
			}
			x.Lines = out.lines
			out.status, out.until, out.rest = runPaused, until, &x
			return out, nil
		}
	}
}

func noDate(r *Resource, wait automationStep) string {
	name := wait.Field
	if f := r.fieldOrNil(wait.Field); f != nil {
		name = f.Label
	}
	return fmt.Errorf("%s is empty, so there is nothing to wait for", name).Error()
}

// stillMet leaves out the conditions that a record does not meet when the wait
// starts. The steps before it changed that themselves, such as a rule for new
// work that opens it first.
func (a *Engine) stillMet(s *State, r *Resource, x remains, row Row) remains {
	holds := func(t ...automationTest) bool { return a.meets(s, r, automation{If: t, Any: x.Any}, row) }
	if x.Any {
		if !holds(x.If...) {
			x.If = nil
		}
	} else {
		all := automation{If: x.If}
		x.If = slices.DeleteFunc(slices.Clone(x.If), func(t automationTest) bool {
			if a.linesNamed(r, t.Field) != nil {
				return !holds(a.aboutOneLine(r, all, t)...)
			}
			return !holds(t)
		})
	}
	x.To = slices.DeleteFunc(slices.Clone(x.To), func(t automationTest) bool { return !holds(t) })
	x.If, x.To = a.onThisDay(x.If), a.onThisDay(x.To)
	return x
}

// onThisDay writes days such as today as the dates they are now. A record that
// is due today is not due today any more after a wait, though nobody changed it.
func (a *Engine) onThisDay(list []automationTest) []automationTest {
	list = slices.Clone(list)
	for i := range list {
		list[i].Values = slices.Clone(list[i].Values)
		for j, v := range list[i].Values {
			list[i].Values[j] = a.resolveDay(v)
		}
	}
	return list
}

// goOn takes up a run after its wait.
func (a *Engine) goOn(s *State, c *automating, run, rule Row, x remains) (outcome, error) {
	skip := func(why string) (outcome, error) {
		return outcome{status: runSkipped, lines: append(slices.Clip(x.Lines), why)}, nil
	}
	route, id := splitRecord(run[c.about])
	r := a.resource(route)
	if route != "" {
		if !a.automates(route) {
			return outcome{}, fmt.Errorf("automations cannot follow %s", inside(a.labelOf(route)))
		}
		row := s.find(route, id)
		if row == nil {
			return skip("The record is not there any more")
		}
		// Fields and lists can go away while a run waits.
		if e := cmp.Or(a.proveTests(r, x.If), a.proveTests(r, x.To)); e != nil {
			return outcome{}, e
		}
		if !a.meets(s, r, automation{If: x.If, Any: x.Any}, row) || !a.meets(s, r, automation{If: x.To}, row) {
			return skip("The record did not meet the conditions any more")
		}
		if x.Wait != nil {
			until := a.waitEnds(r, row, *x.Wait)
			if until == "" {
				return skip(noDate(r, *x.Wait))
			}
			if until > instant(a.now()) {
				return outcome{status: runPaused, lines: x.Lines, until: until, rest: &x}, nil
			}
		}
	}
	if e := a.proveSteps(r, x.Then, false); e != nil {
		return outcome{}, e
	}
	x.Wait = nil
	return a.takeUntilWait(s, c, r, id, run, rule, x)
}

// mark writes how a run stands. Without a rest it has nothing left to do.
func (c *automating) mark(s *State, id int, x outcome) error {
	in := Row{c.runs.prefix() + "_version": s.find(c.runs.Route, id)["version"], c.Runs.Status: x.status, c.Runs.At: c.full.now().UTC().Format(time.RFC3339Nano), c.Runs.Detail: nil}
	text := []rune(strings.Join(x.lines, "\n"))
	if limit := cmp.Or(c.runs.field(c.Runs.Detail).Limit, 4000); len(text) > 0 {
		in[c.Runs.Detail] = string(text[:min(len(text), limit)])
	}
	if c.waits() {
		in[c.Runs.Until], in[c.Runs.Left] = nil, nil
		if x.until != "" {
			in[c.Runs.Until] = x.until
		}
		if x.rest != nil {
			in[c.Runs.Left] = string(encode(x.rest))
		}
	}
	_, e := c.full.applyOperation(s, *c.runs, id, in, false, keptAction)
	return e
}

// wakeRuns lets the runs go on whose wait is over, and keeps when the next one
// ends. A server that was off finds them the same way.
func (a *Engine) wakeRuns(c *automating) error {
	if !c.waits() {
		a.wakesAt = ""
		return nil
	}
	now, next, s, woken := instant(a.now()), "", a.state.clone(), 0
	for _, run := range slices.Clone(a.state.where(c.runs.Route, c.status, runPaused)) {
		until := argString(run, c.until)
		if until > now || woken == mostWoken {
			if next == "" || until < next {
				next = until
			}
			continue
		}
		x, e := c.remainsOf(run)
		if e != nil || x == nil {
			x = &remains{}
		}
		if e := c.mark(&s, num(run["id"]), outcome{status: runWaiting, lines: x.Lines, rest: x}); e != nil {
			return e
		}
		woken++
	}
	if woken > 0 {
		if e := a.commit(s); e != nil {
			// The old moment stays, so the next round tries again.
			return e
		}
	}
	a.wakesAt = next
	return nil
}

// moveWaits lets the runs that wait for a date of a record follow that date.
func (a *Engine) moveWaits(s *State, c *automating, r *Resource, id int) error {
	if !c.waits() {
		return nil
	}
	for _, run := range slices.Clone(s.where(c.runs.Route, c.about, joinRecord(r.Route, id))) {
		if run[c.status] != runPaused {
			continue
		}
		x, e := c.remainsOf(run)
		if e != nil || x == nil || x.Wait == nil {
			continue
		}
		// Without a date it goes on at once, and then says so.
		until := instant(a.now())
		if row := s.find(r.Route, id); row != nil {
			until = cmp.Or(a.waitEnds(r, row, *x.Wait), until)
		}
		if until == argString(run, c.until) {
			continue
		}
		if e := c.mark(s, num(run["id"]), outcome{status: runPaused, lines: x.Lines, until: until, rest: x}); e != nil {
			return e
		}
	}
	return nil
}

// rests tells whether a run waits between two steps, or just woke from that.
func (c *automating) rests(run Row) bool {
	return run[c.status] == runPaused || run[c.status] == runWaiting && argString(run, c.left) != ""
}

// resting tells whether a run waits for one of these records. Its rule can be
// about other records by now.
func (c *automating) resting(s *State, route string) bool {
	return c.waits() && slices.ContainsFunc(s.where(c.runs.Route, c.status, runPaused), func(run Row) bool {
		return strings.HasPrefix(argString(run, c.about), route+"/")
	})
}

// forgetWaits ends the runs that wait about a record whose private values are
// erased, and clears what the runs say. A step can name a person.
func (c *automating) forgetWaits(s *State, about string) {
	for _, run := range slices.Clone(s.where(c.runs.Route, c.about, about)) {
		begun := c.waits() && argString(run, c.left) != ""
		if !begun && argString(run, c.detail) == "" {
			continue
		}
		x := s.edit(c.runs.Route, num(run["id"]))
		x[c.detail], x["version"] = erasedCall, float64(num(x["version"])+1)
		if begun {
			x[c.status] = runSkipped
			delete(x, c.left)
			delete(x, c.until)
		}
	}
}

// endWaits ends the runs of a rule that wait, all of them or those for one
// record that began before another run.
func (c *automating) endWaits(s *State, rule int, about string, before int, why string) error {
	if !c.waits() {
		return nil
	}
	list := s.where(c.runs.Route, c.of, float64(rule))
	if about != "" {
		list = s.where(c.runs.Route, c.about, about)
	}
	for _, run := range slices.Clone(list) {
		if num(run[c.of]) != rule || !c.rests(run) || before > 0 && num(run["id"]) >= before {
			continue
		}
		if e := c.stop(s, run, why); e != nil {
			return e
		}
	}
	return nil
}

func (c *automating) stop(s *State, run Row, why string) error {
	lines := []string{}
	if x, e := c.remainsOf(run); e == nil && x != nil {
		lines = x.Lines
	}
	return c.mark(s, num(run["id"]), outcome{status: runSkipped, lines: append(slices.Clip(lines), why)})
}

// waitWords says how long a step waits.
func (a *Engine) waitWords(r *Resource, step automationStep) string {
	if step.Time != "" {
		at := step.Time
		if step.Field == "" && step.Days == 0 {
			return a.sayWith("wait until {1}", at)
		}
		step.Time = ""
		return a.sayWith("{1} at {2}", a.waitWords(r, step), at)
	}
	if step.Field == "" {
		switch {
		case step.Hours == 1:
			return a.say("wait 1 hour")
		case step.Hours > 0:
			return a.sayWith("wait {1} hours", strconv.Itoa(step.Hours))
		case step.Days == 1:
			return a.say("wait 1 day")
		}
		return a.sayWith("wait {1} days", strconv.Itoa(step.Days))
	}
	name := step.Field
	if f := r.fieldOrNil(step.Field); f != nil {
		name = f.Label
	}
	switch {
	case step.Days < 0:
		return a.sayWith("wait until {1} days before {2}", strconv.Itoa(-step.Days), name)
	case step.Days > 0:
		return a.sayWith("wait until {1} days after {2}", strconv.Itoa(step.Days), name)
	}
	return a.sayWith("wait until {1}", name)
}
