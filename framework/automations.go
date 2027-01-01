package binnenkern

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// Automations are rules that an administrator makes while the application runs:
// when this happens to a record, and it looks like that, then do these things.
//
// A rule and every run of it are records of ordinary resources, so they are
// stored and backed up with the rest, and each company has its own. What starts
// a run is saved together with the change that caused it. The run itself comes
// right after, in a transaction of its own, so a rule that fails never stops
// anybody from saving.
type Automations struct {
	Rules AutomationRules
	Runs  AutomationRuns
	// Services are the outside services that rules can call, and Calls is what
	// goes to them. Leave both out when rules stay inside.
	Services *AutomationServices `json:"Services,omitempty"`
	Calls    *AutomationCalls    `json:"Calls,omitempty"`
	// Page is the page that lists the rules, such as automations.
	Page string `json:"Page,omitempty"`
	// Resources are the records that rules can follow and change. The lists
	// that an administrator added take part as well.
	Resources []string
	// Codes are texts with only numbers of goods, such as serial numbers. An
	// event sends them as they are, although they can look like telephone numbers.
	Codes []string `json:"Codes,omitempty"`
}
type AutomationRules struct {
	Resource, Name, On, Rule, Person string
	// Since is the day the rule was last switched on. Days before it do not count.
	Since string
}
type AutomationRuns struct {
	Resource, Rule, About, Status, At string
	// By is who pressed the button of a rule. Leave it out for no buttons.
	By string `json:"By,omitempty"`
	// Through lists the rules that led to this run. None of them starts again.
	Through string
	// Detail says what a run did, or why it could not.
	Detail string
	// Until is when a run that waits goes on, and Left holds the steps it still
	// has. Leave both out when rules do not wait.
	Until string `json:"Until,omitempty"`
	Left  string `json:"Left,omitempty"`
}

// automation is a rule as it is stored.
type automation struct {
	// Of names the records. It is empty for a rule that follows the calendar and
	// only adds something new.
	Of   string           `json:"of,omitempty"`
	When automationWhen   `json:"when"`
	Any  bool             `json:"any,omitempty"`
	If   []automationTest `json:"if,omitempty"`
	Then []automationStep `json:"then"`
}
type automationWhen struct {
	// Kind is created, changed, any, fits, date, every or button. With any a run starts
	// when anything on a record changes, and with fits when a record begins to
	// meet the conditions.
	Kind  string `json:"kind"`
	Field string `json:"field,omitempty"`
	// To limits a change to these new values.
	To []string `json:"to,omitempty"`
	// Days moves a run away from the date: -3 is three days before it.
	Days  int    `json:"days,omitempty"`
	Every string `json:"every,omitempty"`
	On    string `json:"on,omitempty"`
	// Label is what the button on a record says, and Roles are who gets it.
	Label string   `json:"label,omitempty"`
	Roles []string `json:"roles,omitempty"`
}
type automationTest struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitempty"`
}
type automationStep struct {
	// Do is set, turns, run, create, write, email, call, event, wait or choose.
	Do string `json:"do"`
	// Values are what set and create fill in. A text such as $tsk_name takes a
	// value of the record, and $in7days a day from now.
	Values Row `json:"values,omitempty"`
	// Field and People give the next record to the next person in turn.
	Field  string `json:"field,omitempty"`
	People []int  `json:"people,omitempty"`
	Action string `json:"action,omitempty"`
	Create string `json:"create,omitempty"`
	// Text is a message on the record, or the text of an email. {tsk_name}
	// stands for a value of it.
	Text string `json:"text,omitempty"`
	// To holds the addresses of an email. Without them it goes to the customer,
	// supplier or person of the record.
	To      string `json:"to,omitempty"`
	Subject string `json:"subject,omitempty"`
	// Document adds the document of the record, such as an invoice.
	Document bool `json:"document,omitempty"`
	// Service gets a call with what Send lists. Path goes behind its address.
	Service int              `json:"service,omitempty"`
	Method  string           `json:"method,omitempty"`
	Path    string           `json:"path,omitempty"`
	Send    []automationPart `json:"send,omitempty"`
	// Event is what an event holds. Its Service gets it.
	Event *eventStep `json:"event,omitempty"`
	// Days and Hours are how long a step waits. With a date in Field, Days
	// moves the end away from it: -2 is two days before that date.
	Days  int `json:"days,omitempty"`
	Hours int `json:"hours,omitempty"`
	// Time is the time of day when a wait of days ends, as 09:00. Without days
	// it is the next time that the clock says so.
	Time string `json:"time,omitempty"`
	// Branches are for choose. The first one that fits does its steps, and the
	// others do nothing.
	Branches []automationBranch `json:"branches,omitempty"`
}

// automationBranch without conditions fits always, so it comes last.
type automationBranch struct {
	Any  bool             `json:"any,omitempty"`
	If   []automationTest `json:"if,omitempty"`
	Then []automationStep `json:"then"`
}
type automationPart struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

const (
	runWaiting = "Waiting"
	runDone    = "Done"
	runSkipped = "Skipped"
	runFailed  = "Failed"

	mostAutomations = 200
	mostSteps       = 20
	mostBranches    = 6
	mostTests       = 10
	// mostThrough ends a chain of rules that start each other.
	mostThrough = 5
	// mostRuns is how much of its history a rule keeps.
	mostRuns = 1000
)

var automationStates = []string{runWaiting, runDone, runSkipped, runFailed}

func (a *Engine) checkAutomations() error {
	c := a.config.Automations
	if c == nil {
		return nil
	}
	if a.config.IdentityResource == "" {
		return fmt.Errorf("automations need people")
	}
	u, n := c.Rules, c.Runs
	if e := a.checkKept("automations", u.Resource, []wantedField{
		{u.Name, "string", "", false, false, ""}, {u.On, "boolean", "", false, false, ""}, {u.Rule, "string", "", false, false, ""},
		{u.Person, "integer", a.config.IdentityResource, false, true, ""}, {u.Since, "date", "", false, true, ""},
	}); e != nil {
		return e
	}
	if e := a.checkKept("automations", n.Resource, []wantedField{
		{n.Rule, "integer", u.Resource, false, false, ""}, {n.About, "string", "", true, true, ""}, {n.Status, "string", "", false, false, ""},
		{n.At, "string", "", false, false, ""}, {n.Through, "string", "", false, true, ""}, {n.Detail, "string", "", false, true, ""},
	}); e != nil {
		return e
	}
	if n.By != "" {
		if e := a.checkKept("automations", n.Resource, []wantedField{{n.By, "integer", a.config.IdentityResource, false, true, ""}}); e != nil {
			return e
		}
	}
	wanted := automationStates
	if n.Until != "" || n.Left != "" {
		if e := a.checkKept("automations", n.Resource, []wantedField{{n.Until, "string", "", false, true, ""}, {n.Left, "string", "", false, true, ""}}); e != nil {
			return e
		}
		wanted = append(slices.Clone(wanted), runPaused)
	}
	if states := a.resource(n.Resource).field(n.Status).Enum; !slices.Equal(states, wanted) {
		return fmt.Errorf("%s needs the values %v", n.Status, wanted)
	}
	if e := a.checkServices(); e != nil {
		return e
	}
	for _, name := range c.Codes {
		if !slices.ContainsFunc(a.model, func(r Resource) bool {
			f := r.field(name)
			return f != nil && isPlainText(f) && f.Privacy == nil && !f.Private
		}) {
			return fmt.Errorf("automations cannot send %q as numbers of goods", name)
		}
	}
	for _, route := range c.Resources {
		if a.resource(route) == nil || a.isLine(route) || slices.Contains(a.guarded(), route) {
			return fmt.Errorf("automations cannot follow %s", route)
		}
	}
	return nil
}

// automates tells whether rules can follow and change these records.
func (a *Engine) automates(route string) bool {
	c, r := a.config.Automations, a.resource(route)
	return c != nil && r != nil && (slices.Contains(c.Resources, route) || r.Own != nil && r.Own.Archived == "")
}

// automating reads and writes the rules and their runs.
type automating struct {
	*Automations
	full                                   *Engine
	rules, runs                            *Resource
	name, on, rule, person, since          string
	of, about, status, at, through, detail string
	until, left                            string
}

func (a *Engine) automating() *automating {
	c := a.config.Automations
	if c == nil {
		return nil
	}
	full := a.writer()
	u, n := full.resource(c.Rules.Resource), full.resource(c.Runs.Resource)
	k := func(r *Resource, name string) string { return r.field(name).Key }
	out := &automating{Automations: c, full: full, rules: u, runs: n,
		name: k(u, c.Rules.Name), on: k(u, c.Rules.On), rule: k(u, c.Rules.Rule), person: k(u, c.Rules.Person), since: k(u, c.Rules.Since),
		of: k(n, c.Runs.Rule), about: k(n, c.Runs.About), status: k(n, c.Runs.Status), at: k(n, c.Runs.At), through: k(n, c.Runs.Through), detail: k(n, c.Runs.Detail)}
	if c.waits() {
		out.until, out.left = k(n, c.Runs.Until), k(n, c.Runs.Left)
	}
	return out
}

func (c *automating) read(x Row) (automation, error) {
	var out automation
	e := json.Unmarshal([]byte(argString(x, c.rule)), &out)
	return out, e
}

// isPlainText tells whether people write a field in their own words.
func isPlainText(f *Field) bool {
	return f.Type == "string" && len(f.Enum) == 0 && f.Many == "" && !f.Any
}

// sought splits what somebody looks for: water, leak finds either of them.
func sought(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r == ',' || r == '\n' }) {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

func mentions(text, words string) bool {
	text = strings.ToLower(text)
	return slices.ContainsFunc(sought(words), func(w string) bool {
		return strings.Contains(text, w)
	})
}

// settable tells whether a rule can fill in a field.
func settable(f *Field) bool {
	return f != nil && !f.Managed && !f.Derived && f.Formula == "" && !f.protected() && f.Key != "id" && f.Key != "version"
}

// testable tells whether a rule can look at a field.
func testable(f *Field) bool { return f != nil && !f.protected() && f.Key != "version" }

// proveAutomation refuses a rule that cannot work, in words for its maker.
func (a *Engine) proveAutomation(x automation) error {
	w := x.When
	r := a.resource(x.Of)
	if x.Of == "" {
		if w.Kind != "every" || len(x.If) > 0 {
			return fmt.Errorf("choose which records this is about")
		}
	} else if !a.automates(x.Of) {
		return fmt.Errorf("automations cannot follow %s", inside(a.labelOf(x.Of)))
	}
	switch w.Kind {
	case "created", "any":
	case "fits":
		if len(x.If) == 0 {
			return fmt.Errorf("add a condition, so that it is clear when a record starts to fit")
		}
	case "changed":
		f := r.fieldOrNil(w.Field)
		if !testable(f) {
			return fmt.Errorf("choose the field that has to change")
		}
		for _, v := range w.To {
			if _, e := a.automaticValue(*f, v); e != nil {
				return e
			}
		}
	case "button":
		if a.config.Automations.Runs.By == "" {
			return fmt.Errorf("choose what starts this automation")
		}
		if n := utf8.RuneCountInString(w.Label); n == 0 || n > 30 || w.Label != strings.Join(strings.Fields(w.Label), " ") {
			return fmt.Errorf("say in up to 30 characters what is on the button")
		}
		if len(w.Roles) == 0 {
			return fmt.Errorf("choose who gets the button")
		}
		for _, role := range w.Roles {
			if p, ok := a.config.Policies[role]; role != "admin" && (!ok || !p.sees(x.Of)) {
				return fmt.Errorf("%s does not see %s", a.roleLabel(role), inside(a.labelOf(x.Of)))
			}
		}
	case "date":
		f := r.fieldOrNil(w.Field)
		if !testable(f) || f.Type != "date" {
			return fmt.Errorf("choose a date to follow")
		}
		if w.Days < -365 || w.Days > 365 {
			return fmt.Errorf("stay within a year of the date")
		}
	case "every":
		n := parseID(w.On)
		if !(w.Every == "day" && w.On == "" || w.Every == "week" && slices.Contains(weekdays, w.On) || w.Every == "month" && n >= 1 && n <= 31) {
			return fmt.Errorf("choose every day, a day of the week or a day of the month")
		}
	default:
		return fmt.Errorf("choose what starts this automation")
	}
	if e := a.proveTests(r, x.If); e != nil {
		return e
	}
	if n := countSteps(x.Then); n == 0 || n > mostSteps {
		return fmt.Errorf("add 1 to %d things to do", mostSteps)
	}
	return a.proveSteps(r, x.Then, false)
}

// countSteps also counts the steps inside a choice.
func countSteps(list []automationStep) int {
	n := len(list)
	for _, step := range list {
		for _, b := range step.Branches {
			n += countSteps(b.Then)
		}
	}
	return n
}

func (a *Engine) proveSteps(r *Resource, list []automationStep, inside bool) error {
	for i, step := range list {
		if step.Do == "wait" {
			if e := a.proveWait(r, step, i == len(list)-1, inside); e != nil {
				return e
			}
			continue
		}
		if r == nil && step.Do != "create" && step.Do != "call" {
			return fmt.Errorf("without records, an automation can only add something new or call a service")
		}
		if step.Do != "choose" {
			if len(step.Branches) > 0 {
				return fmt.Errorf("only a choice has branches")
			}
			if e := a.proveStep(r, step); e != nil {
				return e
			}
			continue
		}
		if inside {
			return fmt.Errorf("a choice cannot hold another choice. Add a branch instead")
		}
		if n := len(step.Branches); n == 0 || n > mostBranches {
			return fmt.Errorf("a choice has 1 to %d branches", mostBranches)
		}
		for i, b := range step.Branches {
			if len(b.If) == 0 && (i == 0 || i < len(step.Branches)-1) {
				return fmt.Errorf("add a condition to branch %d. Only the last one can do without", i+1)
			}
			if len(b.Then) == 0 {
				return fmt.Errorf("choose what branch %d does", i+1)
			}
			if e := a.proveTests(r, b.If); e != nil {
				return e
			}
			if e := a.proveSteps(r, b.Then, true); e != nil {
				return e
			}
		}
	}
	return nil
}

// proveTests refuses conditions that nobody can test on these records.
func (a *Engine) proveTests(r *Resource, tests []automationTest) error {
	if len(tests) > mostTests {
		return fmt.Errorf("there is room for %d conditions", mostTests)
	}
	for _, t := range tests {
		_, f := a.tested(r, t.Field)
		if !testable(f) {
			return fmt.Errorf("choose a field for each condition")
		}
		bare := t.Op == "missing" || t.Op == "present"
		words := (t.Op == "contains" || t.Op == "without") && isPlainText(f)
		if !bare && !words && orders[t.Op] == "" {
			return fmt.Errorf("choose how to compare %s", f.Label)
		}
		if bare != (len(t.Values) == 0) {
			return fmt.Errorf("choose a value to compare %s with", f.Label)
		}
		for _, v := range t.Values {
			if words && len(sought(v)) == 0 {
				return fmt.Errorf("write the words to look for in %s", f.Label)
			}
			if f.Type == "date" && (isRelativeDay("$"+v) || daysBack.MatchString(v)) {
				continue
			}
			if _, e := a.automaticValue(*f, v); e != nil {
				return e
			}
		}
	}
	return nil
}

func (a *Engine) proveStep(r *Resource, step automationStep) error {
	fill := func(to *Resource) error {
		for _, k := range slices.Sorted(maps.Keys(step.Values)) {
			f := to.fieldOrNil(k)
			if !settable(f) {
				return fmt.Errorf("an automation cannot fill in %s", k)
			}
			v := step.Values[k]
			if source, ok := strings.CutPrefix(fmt.Sprint(v), "$"); ok && r != nil && r.fieldOrNil(source) != nil {
				g := r.field(source)
				if !testable(g) || g.Type != f.Type || g.Ref != f.Ref && !(g.Key == "id" && f.Ref == r.Route) || g.Many != f.Many {
					return fmt.Errorf("%s cannot take over %s", f.Label, g.Label)
				}
				continue
			}
			if relativeDay(*f, v) || v == nil && f.Optional {
				continue
			}
			if !f.check(v) {
				return fmt.Errorf("%s cannot be %v%s", f.Label, v, f.because(v))
			}
			if f.Ref != "" && a.main().state.find(f.Ref, num(v)) == nil {
				return fmt.Errorf("%s names a record that is not there", f.Label)
			}
		}
		return nil
	}
	switch step.Do {
	case "set":
		if len(step.Values) == 0 {
			return fmt.Errorf("choose what to fill in")
		}
		return fill(r)
	case "turns":
		f := r.fieldOrNil(step.Field)
		if !settable(f) || f.Ref != a.config.IdentityResource {
			return fmt.Errorf("choose the field for the person")
		}
		if len(step.People) == 0 {
			return fmt.Errorf("choose who takes turns")
		}
		for _, id := range step.People {
			if a.main().state.find(f.Ref, id) == nil {
				return fmt.Errorf("somebody who takes turns is not there any more")
			}
		}
	case "run":
		d, ok := a.config.Actions[step.Action]
		if !ok || d.Resource != r.Route || !a.automatic(d) {
			return fmt.Errorf("choose an action that needs nothing from a person")
		}
	case "create":
		if !a.automates(step.Create) {
			return fmt.Errorf("choose what to add")
		}
		return fill(a.resource(step.Create))
	case "write":
		if a.config.Discussions == nil {
			return fmt.Errorf("this application has no messages")
		}
		if n := utf8.RuneCountInString(strings.TrimSpace(step.Text)); n == 0 || n > 2000 {
			return fmt.Errorf("write a message of up to 2000 characters")
		}
		for _, m := range inBraces.FindAllString(step.Text, -1) {
			if !testable(r.spoken(m)) {
				return fmt.Errorf("the message names %s, which is not on the record", m)
			}
		}
	case "email":
		return a.proveLetter(r, step)
	case "call":
		return a.proveCall(r, step)
	case "event":
		return a.proveEvent(r, step)
	default:
		return fmt.Errorf("choose what to do")
	}
	return nil
}

// automatic tells whether a rule can run an action. It needs nothing from a
// person, and it does not matter who does it.
func (a *Engine) automatic(d Action) bool { return d.unattended() && !d.Told && d.Self == "" }

// automaticValue reads a text of a rule as a value of a field.
func (a *Engine) automaticValue(f Field, text string) (any, error) {
	var v any = text
	if to := a.resource(f.Ref); to != nil {
		id := parseID(text)
		if id < 1 || a.state.find(to.Route, id) == nil {
			return nil, fmt.Errorf("there is no %s %s for %s", inside(to.noun()), text, f.Label)
		}
		return float64(id), nil
	}
	switch f.Type {
	case "number", "integer":
		n := json.Number(text)
		x, e := n.Float64()
		if e != nil {
			return nil, fmt.Errorf("%s needs a number", f.Label)
		}
		v = x
	case "boolean":
		if text != "true" && text != "false" {
			return nil, fmt.Errorf("%s is yes or no", f.Label)
		}
		v = text == "true"
	case "date":
		if _, ok := dated(text); !ok {
			return nil, fmt.Errorf("%s needs a date", f.Label)
		}
	}
	if len(f.Enum) > 0 && !slices.Contains(f.Enum, text) {
		return nil, fmt.Errorf("%s cannot be %s", f.Label, text)
	}
	return v, nil
}

// tested finds the field that a condition looks at. sor_acc_fk.acc_limit is a
// field of the record that a link names, such as the customer of an order. It
// comes with its link, and with a label that names both.
func (a *Engine) tested(r *Resource, name string) (link, f *Field) {
	near, there, linked := strings.Cut(name, ".")
	if !linked {
		return nil, r.fieldOrNil(name)
	}
	if lines := a.linesNamed(r, name); lines != nil {
		g := a.lineField(lines, name)
		if g == nil {
			return nil, nil
		}
		far := *g
		far.Name, far.Label = name, a.oneLine(lines)+": "+g.Label
		return nil, &far
	}
	link = r.fieldOrNil(near)
	if !a.looksThrough(link) {
		return nil, nil
	}
	g := a.resource(link.Ref).fieldOrNil(there)
	if !testable(g) || g.withheld() || g.Key == "id" {
		return nil, nil
	}
	far := *g
	far.Name, far.Label = name, link.Label+": "+g.Label
	return link, &far
}

// looksThrough tells whether conditions can look at the record that a link names. What
// is known about people stays out, and so do records with rights of their own.
func (a *Engine) looksThrough(link *Field) bool {
	return testable(link) && link.Ref != "" && link.Many == "" && link.Ref != a.config.IdentityResource && a.resource(link.Ref) != nil && !slices.Contains(a.guarded(), link.Ref)
}

// meets tells whether a record looks the way a rule asks for. A record that a
// link names is read as it is in the same state.
func (a *Engine) meets(s *State, r *Resource, x automation, row Row) bool {
	return a.met(s, r, x, row, false)
}

// met does so for a record as it is, or with past for the lines it had before.
func (a *Engine) met(s *State, r *Resource, x automation, row Row, past bool) bool {
	if row == nil {
		return false
	}
	if len(x.If) == 0 {
		return true
	}
	for _, t := range x.If {
		if lines := a.linesNamed(r, t.Field); lines != nil {
			held, tests := false, a.aboutOneLine(r, x, t)
			if s != nil {
				held = slices.ContainsFunc(a.linesAt(s, lines, num(row["id"]), past), func(y Row) bool { return a.lineMeets(lines, tests, y) })
			}
			if held == x.Any {
				return held
			}
			continue
		}
		link, f := a.tested(r, t.Field)
		held, from := false, row
		if link != nil {
			// Without a customer, nothing is known about the customer.
			from = nil
			if s != nil && row[link.Key] != nil {
				from = s.find(link.Ref, num(row[link.Key]))
			}
		}
		if f != nil && from != nil {
			held = a.testHolds(f, t, from)
		}
		if held == x.Any {
			return held
		}
	}
	return !x.Any
}

// testHolds tests one field of one record.
func (a *Engine) testHolds(f *Field, t automationTest, row Row) bool {
	values := slices.Clone(t.Values)
	for i := range values {
		values[i] = a.resolveDay(values[i])
	}
	value := row[f.Key]
	// A text of nothing but spaces is empty for who reads it.
	if text, ok := value.(string); ok && strings.TrimSpace(text) == "" {
		value = nil
	}
	return has(*f, Condition{Field: t.Field, Op: t.Op, Values: values}, value)
}

// has tests one value. One of several, such as a label, counts on its own.
func has(f Field, rule Condition, v any) bool {
	if rule.Op == "contains" || rule.Op == "without" {
		text, _ := v.(string)
		return slices.ContainsFunc(rule.Values, func(words string) bool { return mentions(text, words) }) == (rule.Op == "contains")
	}
	if f.Many == "" || rule.Op != "eq" && rule.Op != "not" {
		return rule.holds(v)
	}
	found := slices.ContainsFunc(several(v), func(id int) bool { return slices.Contains(rule.Values, fmt.Sprint(id)) })
	return found == (rule.Op == "eq")
}

// starts tells whether a change of a record starts a rule.
func (a *Engine) starts(s *State, r *Resource, x automation, before, after Row) bool {
	if after == nil {
		return false
	}
	switch x.When.Kind {
	case "created":
		return before == nil && a.meets(s, r, x, after)
	case "any":
		return before != nil && moved(r, before, after) && a.meets(s, r, x, after)
	case "fits":
		return !a.met(s, r, x, before, true) && a.meets(s, r, x, after)
	case "changed":
		f := r.fieldOrNil(x.When.Field)
		if f == nil || before == nil || before[f.Key] == after[f.Key] {
			return false
		}
		if len(x.When.To) > 0 && !has(*f, Condition{Op: "eq", Values: x.When.To}, after[f.Key]) {
			return false
		}
		return a.meets(s, r, x, after)
	}
	return false
}

// moved tells whether something on a record changed that a rule can see.
func moved(r *Resource, before, after Row) bool {
	for i := range r.Fields {
		if f := &r.Fields[i]; f.Key != "version" && !f.Private && !sameValue(before[f.Key], after[f.Key]) {
			return true
		}
	}
	return false
}

// active lists the rules that are on, by what they follow.
func (c *automating) active(s *State) map[string][]Row {
	out := map[string][]Row{}
	for _, x := range s.all(c.rules.Route) {
		if x[c.on] != true {
			continue
		}
		if rule, e := c.read(x); e == nil {
			out[rule.Of] = append(out[rule.Of], x)
		}
	}
	return out
}

// followedByRules tells whether a change of these records can start a rule. It
// then has to go through the whole workspace.
func (a *Engine) followedByRules(route string) bool {
	m := a.main()
	c := m.automating()
	return c != nil && m.automates(route) && (len(c.active(&m.state)[route]) > 0 || c.resting(&m.state, route))
}

// queueRuns notes which rules the changes of a transaction start.
func (a *Engine) queueRuns(s *State) error {
	c := a.automating()
	if c == nil || s.touched == nil || s.index == nil {
		return nil
	}
	rules := c.active(s)
	if len(rules) == 0 {
		return nil
	}
	for _, route := range slices.Sorted(maps.Keys(s.touched)) {
		if !c.waits() || !a.automates(route) {
			continue
		}
		for _, id := range slices.Sorted(maps.Keys(s.touched[route])) {
			if e := a.moveWaits(s, c, a.resource(route), id); e != nil {
				return e
			}
		}
	}
	through := wordsOf(a.chain)
	if len(through) >= mostThrough {
		return nil
	}
	for _, route := range slices.Sorted(maps.Keys(rules)) {
		if route == "" || !a.automates(route) {
			continue
		}
		r, tests := a.resource(route), []automationTest{}
		for _, rule := range rules[route] {
			if x, _ := c.read(rule); x.When.Kind == "fits" {
				tests = append(tests, x.If...)
			}
		}
		for _, id := range a.changedWithLines(s, r, tests) {
			before, after := s.before(route, id), s.find(route, id)
			for _, rule := range rules[route] {
				x, _ := c.read(rule)
				if slices.Contains(through, fmt.Sprint(num(rule["id"]))) || !a.starts(s, r, x, before, after) {
					continue
				}
				if e := c.queue(s, rule, joinRecord(route, id), a.chain); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

func wordsOf(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' })
}

func (c *automating) queue(s *State, rule Row, about, through string) error {
	in := Row{c.Runs.Rule: rule["id"], c.Runs.Status: runWaiting, c.Runs.At: c.full.now().UTC().Format(time.RFC3339Nano)}
	if about != "" {
		in[c.Runs.About] = about
	}
	if through != "" {
		in[c.Runs.Through] = through
	}
	_, e := c.full.applyOperation(s, *c.runs, 0, in, false, keptAction)
	return e
}

// buttons lists the rules that the caller can start on a record now.
func (a *Engine) buttons(route string, id int) []Row {
	out := []Row{}
	m := a.main()
	c := m.automating()
	if c == nil || c.Runs.By == "" || !m.automates(route) || a.actor.User == 0 || a.state.find(route, id) == nil {
		return out
	}
	row, about := m.state.find(route, id), joinRecord(route, id)
	for _, rule := range c.active(&m.state)[route] {
		x, _ := c.read(rule)
		if x.When.Kind != "button" || !a.presses(x) || m.proveAutomation(x) != nil || !m.meets(&m.state, m.resource(route), x, row) {
			continue
		}
		out = append(out, Row{"id": num(rule["id"]), "label": x.When.Label, "name": argString(rule, c.name), "busy": c.busy(&m.state, num(rule["id"]), about)})
	}
	return out
}

// pausedFor lists the runs that wait to go on with a record, the first one
// first. Whoever may change the record sees them, because what comes can be of
// no use any more, and so does whoever gets the button that starts one. Only an administrator reads what the steps are.
func (a *Engine) pausedFor(route string, id int) []Row {
	out := []Row{}
	m := a.main()
	c := m.automating()
	if c == nil || !c.waits() || !m.automates(route) || a.actor.User == 0 || a.state.find(route, id) == nil {
		return out
	}
	writes := a.mayWrite(route, true, a.policy == nil)
	for _, run := range m.state.where(c.runs.Route, c.about, joinRecord(route, id)) {
		if run[c.status] != runPaused {
			continue
		}
		rule := num(run[c.of])
		made := m.state.find(c.rules.Route, rule)
		if of, e := c.read(made); !writes && (e != nil || !a.presses(of)) {
			continue
		}
		x := Row{"id": num(run["id"]), "name": argString(made, c.name), "until": argString(run, c.until), "rule": 0, "still": ""}
		if a.mayAutomate() {
			x["rule"], x["still"] = rule, a.full().stillToDo(c, m.resource(route), run)
		} else if left, e := c.remainsOf(run); e != nil || left == nil || left.Wait != nil && left.Wait.Field != "" && a.unread(route, left.Wait.Field) {
			// The moment tells what the date is.
			x["until"] = ""
		}
		out = append(out, x)
	}
	// One without a moment comes last, so its place does not tell it either.
	key := func(x Row) string { return cmp.Or(argString(x, "until"), "~") }
	slices.SortStableFunc(out, func(x, y Row) int { return cmp.Compare(key(x), key(y)) })
	return out
}

// unread tells whether a field stays away from the caller.
func (a *Engine) unread(route, name string) bool {
	if a.policy == nil {
		return false
	}
	r := a.main().resource(route)
	f := r.fieldOrNil(name)
	return f == nil || slices.Contains(a.policy.Hidden[route], name) || slices.Contains(a.policy.masked[route], name) || a.conceals(*f)
}

// presses tells whether the role of the caller gets the button of a rule. The
// steps go further than the role itself may, so its maker chooses who does.
func (a *Engine) presses(x automation) bool {
	return slices.Contains(x.When.Roles, a.actor.Role)
}

// busy tells whether a rule still has to run for a record, or waits in it.
func (c *automating) busy(s *State, rule int, about string) bool {
	return slices.ContainsFunc(s.where(c.runs.Route, c.about, about), func(x Row) bool {
		return num(x[c.of]) == rule && (x[c.status] == runWaiting || x[c.status] == runPaused)
	})
}

// press starts a rule for one record. The run follows right after.
func (a *Engine) press(in Row) (Row, error) {
	id := num(in["id"])
	if text, ok := in["id"].(string); ok {
		id = parseID(text)
	}
	route, record := splitRecord(in["record"])
	at := slices.IndexFunc(a.buttons(route, record), func(b Row) bool { return b["id"] == id })
	if at < 0 {
		return nil, fmt.Errorf("this button is not there any more. Load the page again")
	}
	person, m := a.actor.User, a.main()
	c, s := m.automating(), m.state.clone()
	about := joinRecord(route, record)
	if c.busy(&s, id, about) {
		return nil, fmt.Errorf("this is being done already")
	}
	_, e := c.full.applyOperation(&s, *c.runs, 0, Row{c.Runs.Rule: float64(id), c.Runs.Status: runWaiting, c.Runs.About: about, c.Runs.By: float64(person), c.Runs.At: c.full.now().UTC().Format(time.RFC3339Nano)}, false, keptAction)
	if e == nil {
		e = m.commit(s)
	}
	return Row{"id": id}, e
}

// automaticKey marks that a rule ran for a day, so that nothing runs twice.
func automaticKey(rule, id int, day string) string {
	return fmt.Sprintf("automation/%d/%d/%s", rule, id, day)
}

// queueDays notes the runs that a date or the calendar starts today. Days
// that passed while the server was off are made up for.
func (a *Engine) queueDays(c *automating) error {
	today, _ := dated(a.day(0))
	s, found := a.state.clone(), false
	mark := func(key string) {
		s.Fired = maps.Clone(s.Fired)
		if s.Fired == nil {
			s.Fired = map[string]bool{}
		}
		s.Fired[key], found = true, true
	}
	for _, rows := range c.active(&a.state) {
		for _, rule := range rows {
			x, _ := c.read(rule)
			since, id, w := argString(rule, c.since), num(rule["id"]), x.When
			r := a.resource(x.Of)
			switch {
			case w.Kind == "every":
				on := dayText(Routine{Every: w.Every, On: w.On}.occurrence(today))
				if key := automaticKey(id, 0, on); on >= since && !s.Fired[key] {
					mark(key)
					if x.Of == "" {
						if e := c.queue(&s, rule, "", ""); e != nil {
							return e
						}
						continue
					}
					for _, row := range a.state.all(x.Of) {
						if a.meets(&s, r, x, row) {
							if e := c.queue(&s, rule, joinRecord(x.Of, num(row["id"])), ""); e != nil {
								return e
							}
						}
					}
				}
			case w.Kind == "date" && r != nil && r.fieldOrNil(w.Field) != nil:
				date := r.field(w.Field).Key
				last := dayText(today.AddDate(0, 0, -w.Days))
				first := ""
				if t, ok := dated(since); ok {
					first = dayText(t.AddDate(0, 0, -w.Days))
				}
				for _, row := range a.narrowedBy(&a.state, x.Of, []Condition{{Field: w.Field, Op: "gte", Values: []string{first}}, {Field: w.Field, Op: "lte", Values: []string{last}}}) {
					on := argString(row, date)
					key := automaticKey(id, num(row["id"]), on)
					if on == "" || on < first || on > last || s.Fired[key] || !a.meets(&s, r, x, row) {
						continue
					}
					mark(key)
					if e := c.queue(&s, rule, joinRecord(x.Of, num(row["id"])), ""); e != nil {
						return e
					}
				}
			}
		}
	}
	if !found {
		return nil
	}
	return a.commit(s)
}

// waitingRuns lists the runs that did not happen yet, the oldest first. Those
// that wake from a wait come after the new ones, which can take their place, and
// those that lost the database before come last.
func (c *automating) waitingRuns(s *State) []Row {
	list := slices.Clone(s.where(c.runs.Route, c.status, runWaiting))
	woke := func(run Row) int {
		if n := c.full.lostRuns[num(run["id"])]; n > 0 {
			return 1 + n
		}
		if c.waits() && argString(run, c.left) != "" {
			return 1
		}
		return 0
	}
	slices.SortStableFunc(list, func(x, y Row) int { return woke(x) - woke(y) })
	return list
}

// runAutomations does a part of what waits, and tells whether there is more.
func (a *Engine) runAutomations() (bool, error) {
	release, e := a.acquire(true)
	if e != nil {
		return false, e
	}
	at := fmt.Sprintf("%d %d %s", a.version, a.state.Revision, a.day(0))
	idle := a.config.Automations == nil || a.automatedAt == at && (a.wakesAt == "" || a.wakesAt > instant(a.now()))
	release()
	if idle {
		return false, nil
	}
	done, e := a.beginDecision()
	if e != nil {
		return false, e
	}
	defer done()
	if a.lostRuns == nil {
		a.lostRuns = map[int]int{}
	}
	c := a.automating()
	if c == nil {
		return false, nil
	}
	who := a.actor
	a.actor = Identity{Role: "admin", Login: "automation"}
	a.principal = "worker"
	defer func() { a.actor, a.chain = who, "" }()
	a.origin, a.chain = "automations", ""
	if e = a.queueDays(c); e != nil {
		return false, e
	}
	if e = a.wakeRuns(c); e != nil {
		return false, e
	}
	list := c.waitingRuns(&a.state)
	for _, run := range list[:min(len(list), atOnce)] {
		if e = a.automate(c, num(run["id"])); e != nil {
			return false, e
		}
	}
	// What ran can wait now. The next round looks when that ends.
	if len(list) > 0 {
		return true, nil
	}
	a.automatedAt = fmt.Sprintf("%d %d %s", a.version, a.state.Revision, a.day(0))
	return false, nil
}

// automate does one run. Everything it changes is saved at once with the
// outcome, or nothing is.
func (a *Engine) automate(c *automating, id int) error {
	run := a.state.find(c.runs.Route, id)
	if run == nil || run[c.status] != runWaiting {
		// One before it took its place.
		return nil
	}
	rule := a.state.find(c.rules.Route, num(run[c.of]))
	a.origin = "automation " + argString(rule, c.name)
	// The history of a record says which automation it was.
	a.actor.Login = argString(rule, c.name) + " (automation)"
	a.chain = strings.Join(append(wordsOf(argString(run, c.through)), fmt.Sprint(num(rule["id"]))), ",")
	defer func() { a.chain = "" }()
	finish := func(s *State, x outcome) error {
		e := c.mark(s, id, x)
		if e == nil {
			c.forget(s, num(rule["id"]))
		}
		return e
	}
	s := a.state.clone()
	a.untold = nil
	left, failure := c.remainsOf(run)
	// A person who switched the rule off does not want what still waits.
	x := outcome{status: runSkipped, lines: []string{"The automation was switched off"}}
	if left != nil {
		x.lines = append(slices.Clip(left.Lines), x.lines...)
	}
	if failure == nil && rule[c.on] == true && left != nil && c.replaced(&s, run, rule) {
		x.lines[len(x.lines)-1] = replacedRun
	} else if failure == nil && rule[c.on] == true {
		if x, failure = a.obey(&s, c, run, rule, left); failure == nil && x.status != runSkipped {
			failure = a.takePlace(&s, c, run, rule)
		}
	}
	if failure == nil {
		if failure = finish(&s, x); failure == nil {
			if failure = a.commit(s); failure == nil {
				delete(a.lostRuns, id)
				return a.tellNow()
			}
		}
	}
	// A database that is away for a moment is no fault of the rule. The next
	// round tries again, a few times.
	if distantFault(failure) && !tooSlow(failure) && a.lostRuns[id] < 5 {
		a.lostRuns[id]++
		return failure
	}
	delete(a.lostRuns, id)
	s = a.state.clone()
	// It can go again from where it stood. What it did before a wait stays.
	x = outcome{status: runFailed, lines: []string{a.inWords(failure.Error())}, rest: left}
	if left != nil && len(left.Lines) > 0 {
		x.lines = append(append(x.lines, "Done before that:"), left.Lines...)
	}
	if e := finish(&s, x); e != nil {
		return e
	}
	return a.commit(s)
}

const replacedRun = "Another run for this record took its place"

// tooSlow tells that the database gave up on a step. That happens again.
func tooSlow(e error) bool {
	var said *pgconn.PgError
	return errors.As(e, &said) && said.Code == "57014"
}

// alone tells whether each run of a rule stands by itself. What the calendar
// starts comes back, and does not take the place of the one before.
func (c *automating) alone(rule Row) bool {
	x, e := c.read(rule)
	return e != nil || x.When.Kind == "every" || x.When.Kind == "date"
}

// takePlace ends the earlier waits of the same rule for the same record, so that
// two changes in a row do not both lead to a reminder.
func (a *Engine) takePlace(s *State, c *automating, run, rule Row) error {
	if c.alone(rule) {
		return nil
	}
	return c.endWaits(s, num(rule["id"]), argString(run, c.about), num(run["id"]), replacedRun)
}

// replaced tells whether a later run of the rule waits for the same record. The
// two can belong to records that became one, or somebody runs an old one again.
func (c *automating) replaced(s *State, run, rule Row) bool {
	return !c.alone(rule) && argString(run, c.about) != "" && slices.ContainsFunc(s.where(c.runs.Route, c.about, run[c.about]), func(x Row) bool {
		return x[c.of] == run[c.of] && num(x["id"]) > num(run["id"]) && c.rests(x)
	})
}

type untold struct {
	user  int
	about string
	seen  int
}

// tellLater keeps who has to hear of a message of an automation, but cannot
// open the record as it is stored now.
func (a *Engine) tellLater(user int, about string, seen int) {
	if a.chain != "" {
		a.untold = append(a.untold, untold{user, about, seen})
	}
}

// tellNow lets them hear it after all, when the run gave them the record.
func (a *Engine) tellNow() error {
	list, t := a.untold, a.talk()
	a.untold = nil
	if len(list) == 0 || t == nil {
		return nil
	}
	s, told := a.state.clone(), false
	for _, x := range list {
		if route, id := splitRecord(x.about); a.canRead(x.user, route, id) && t.follow(&s, x.user, x.about) == nil {
			if e := t.hear(&s, x.user, x.about, x.seen, false); e != nil {
				return e
			}
			told = true
		}
	}
	if !told {
		return nil
	}
	return a.commit(s)
}

// forget drops the oldest runs of a rule with a long history. What failed or
// still waits stays.
func (c *automating) forget(s *State, rule int) {
	runs := s.where(c.runs.Route, c.of, float64(rule))
	over := len(runs) - mostRuns
	for _, x := range slices.Clone(runs) {
		if over <= 0 {
			return
		}
		if (x[c.status] == runDone || x[c.status] == runSkipped) && c.dropCalls(s, num(x["id"]), false) {
			s.remove(c.runs.Route, num(x["id"]))
			over--
		}
	}
}

// broken lists the rules with runs that failed, for the inbox of who makes
// them. It ends when somebody runs them again or lets them be.
func (a *Engine) broken() []Row {
	if !a.mayAutomate() || a.config.Automations.Page == "" {
		return nil
	}
	m := a.main()
	c := m.automating()
	count, last, order := map[int]int{}, map[int][2]string{}, []int{}
	note := func(rule int, key, detail string) {
		if count[rule]++; count[rule] == 1 {
			order = append(order, rule)
		}
		last[rule] = [2]string{key, detail}
	}
	for _, x := range m.state.where(c.runs.Route, c.status, runFailed) {
		note(num(x[c.of]), fmt.Sprint(num(x["id"])), argString(x, c.detail))
	}
	if d := c.dialing(); d != nil {
		for _, x := range m.state.where(d.calls.Route, d.status, runFailed) {
			if run := m.state.find(c.runs.Route, num(x[d.run])); run != nil {
				note(num(run[c.of]), fmt.Sprintf("call-%d", num(x["id"])), d.nameOf(&m.state, x)+": "+argString(x, d.detail))
			}
		}
	}
	var out []Row
	for _, id := range order {
		detail, _, _ := strings.Cut(last[id][1], "\n")
		out = append(out, Row{"key": fmt.Sprintf("automations/%d-%s", id, last[id][0]), "resource": c.rules.Route, "id": 0, "title": fmt.Sprintf("%s: %d not done", argString(m.state.find(c.rules.Route, id), c.name), count[id]), "number": "", "detail": detail, "value": "", "due": "", "href": fmt.Sprintf("/%s?id=%d&status=Failed", c.Page, id), "actions": []Row{}})
	}
	return out
}

// obey takes the steps of a rule on a copy of the workspace.
func (a *Engine) obey(s *State, c *automating, run, rule Row, left *remains) (outcome, error) {
	if left != nil {
		return a.goOn(s, c, run, rule, *left)
	}
	x, e := c.read(rule)
	if e == nil {
		// Fields and lists can go away after somebody made the rule.
		e = a.proveAutomation(x)
	}
	if e != nil {
		return outcome{}, e
	}
	route, id := splitRecord(run[c.about])
	r := a.resource(route)
	if x.Of != "" {
		row := s.find(route, id)
		if row == nil {
			return outcome{status: runSkipped, lines: []string{"The record is not there any more"}}, nil
		}
		// Somebody may have changed it since.
		if !a.meets(s, r, x, row) {
			return outcome{status: runSkipped, lines: []string{"The record did not meet the conditions any more"}}, nil
		}
	}
	rest := remains{Any: x.Any, If: x.If, Then: x.Then}
	if x.When.Kind == "changed" && len(x.When.To) > 0 {
		rest.To = []automationTest{{Field: x.When.Field, Op: "eq", Values: x.When.To}}
	}
	return a.takeUntilWait(s, c, r, id, run, rule, rest)
}

// takeSteps says what it did, also when a later step fails.
func (a *Engine) takeSteps(s *State, c *automating, r *Resource, id int, run, rule Row, list []automationStep) ([]string, error) {
	lines := []string{}
	for _, step := range list {
		var row Row
		if r != nil {
			row = s.find(r.Route, id)
		}
		if step.Do != "choose" {
			line, e := a.takeStep(s, c, r, row, run, rule, step)
			if e != nil {
				return lines, e
			}
			lines = append(lines, line)
			continue
		}
		// It looks at the record as the steps before left it.
		at := slices.IndexFunc(step.Branches, func(b automationBranch) bool {
			return a.meets(s, r, automation{If: b.If, Any: b.Any}, row)
		})
		if at < 0 {
			lines = append(lines, "No branch fitted")
			continue
		}
		b := step.Branches[at]
		if words := a.testWords(r, b.If, b.Any); words == "" {
			lines = append(lines, "Otherwise:")
		} else {
			lines = append(lines, "Because "+words+":")
		}
		more, e := a.takeSteps(s, c, r, id, run, rule, b.Then)
		if lines = append(lines, more...); e != nil {
			return lines, e
		}
	}
	return lines, nil
}

// nextInTurn is who comes after the last person that a rule gave a record to.
// Branches with the same people share the turns.
func (a *Engine) nextInTurn(s *State, c *automating, rule any, people []int) int {
	names := map[string]int{}
	for i, id := range people {
		names[gaveTo+a.named(id)] = i
	}
	for _, y := range slices.Backward(s.where(c.runs.Route, c.of, rule)) {
		for _, line := range slices.Backward(strings.Split(argString(y, c.detail), "\n")) {
			if i, ok := names[line]; ok {
				return people[(i+1)%len(people)]
			}
		}
	}
	return people[0]
}

const gaveTo = "Gave it to "

func (a *Engine) takeStep(s *State, c *automating, r *Resource, row, run, rule Row, step automationStep) (string, error) {
	w := a.writer()
	set := func(values Row) error {
		values[r.prefix()+"_version"] = row["version"]
		_, e := w.applyDocument(s, *r, num(row["id"]), values, true, "")
		return e
	}
	labels := func(to *Resource) string {
		var out []string
		for _, k := range slices.Sorted(maps.Keys(step.Values)) {
			out = append(out, to.field(k).Label)
		}
		return strings.Join(out, ", ")
	}
	switch step.Do {
	case "set":
		return "Filled in " + labels(r), set(a.filledIn(r, r, row, step.Values))
	case "turns":
		person := a.nextInTurn(s, c, rule["id"], step.People)
		return gaveTo + a.named(person), set(Row{step.Field: float64(person)})
	case "run":
		d := a.config.Actions[step.Action]
		if why := a.unavailable(step.Action, row, true); why != "" {
			return "", fmt.Errorf("%s: %s", a.heading(d, step.Action), why)
		}
		_, e := w.runOn(s, r, row, step.Action, nil)
		return a.heading(d, step.Action), e
	case "create":
		to := w.resource(step.Create)
		made, e := w.applyDocument(s, *to, 0, a.filledIn(to, r, row, step.Values), true, "")
		if e != nil {
			return "", e
		}
		return "Added " + numberOf(to, num(made["id"])), nil
	case "email":
		return a.writeFor(s, c, r, row, rule, step)
	case "call":
		return a.callFor(s, c, r, row, run, rule, step)
	case "event":
		return a.sendEvent(s, c, r, row, run, rule, step)
	case "wait":
		// Only a trial comes here. It shows what follows as well.
		return label(a.waitWords(r, step)), nil
	case "write":
		text := inBraces.ReplaceAllStringFunc(step.Text, func(m string) string {
			f := r.spoken(m)
			v := row[f.Key]
			if to := a.resource(f.Ref); to != nil && v != nil {
				return a.recordTitle(*to, s.find(f.Ref, num(v)))
			}
			return plain(v)
		})
		return "Wrote a message", a.writeAs(s, num(rule[c.person]), joinRecord(r.Route, num(row["id"])), text, argString(rule, c.name))
	}
	return "", fmt.Errorf("unknown step %s", step.Do)
}

// filledIn works out the values of a step for one record.
func (a *Engine) filledIn(to, r *Resource, row, values Row) Row {
	out := Row{}
	for k, v := range values {
		f := to.field(k)
		if source, ok := strings.CutPrefix(fmt.Sprint(v), "$"); ok && r != nil && r.fieldOrNil(source) != nil {
			v = row[r.field(source).Key]
		} else if relativeDay(*f, v) {
			v = a.relative(fmt.Sprint(v))
		}
		out[k] = v
	}
	return out
}

// inBraces finds {Due} in a message, which stands for a value of the record.
var inBraces = regexp.MustCompile(`\{[^{}\n]{1,80}\}`)

// spoken finds a field by what people call it, or by its name.
func (r *Resource) spoken(m string) *Field {
	name := strings.TrimSpace(strings.Trim(m, "{}"))
	if f := r.fieldOrNil(name); f != nil {
		return f
	}
	for i := range r.Fields {
		if f := &r.Fields[i]; strings.EqualFold(f.Label, name) && testable(f) {
			return f
		}
	}
	return nil
}

// writeAs puts a message on a record in the name of whoever made the rule. The
// message also names the rule.
func (a *Engine) writeAs(s *State, person int, about, text, rule string) error {
	t := a.talk()
	if t == nil {
		return missing
	}
	if a.state.find(a.config.IdentityResource, person) == nil {
		return errNobody
	}
	if text = strings.TrimSpace(text); text == "" {
		return fmt.Errorf("the message is empty")
	}
	limit := cmp.Or(t.messages.field(t.Messages.Text).Limit, maxMessage)
	if letters := []rune(text); len(letters) > limit {
		text = string(letters[:limit])
	}
	_, e := t.write(a, s, person, about, text, rule, 0)
	return e
}

func (a *Engine) startAutomations() {
	if a.config.Automations == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopAutomations, a.automationsDone = cancel, make(chan struct{})
	go func() {
		defer close(a.automationsDone)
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
				if e := steady(func() (e error) { more, e = a.runAutomations(); return }); !more || e != nil {
					break
				}
			}
		}
	}()
}
