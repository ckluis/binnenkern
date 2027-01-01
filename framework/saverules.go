package binnenkern

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// SaveRules lets an administrator refuse a record that meets certain
// conditions, such as an order above an amount without a number of the
// customer. The rules are ordinary records in a list of their own. They are
// tested where everything comes together that is saved, so they hold for a form,
// a list, an import, the API, the portal, the assistant and an automation.
//
// What the application does on its own, such as taking in an email, always goes
// through, because nobody is there to repair it. The page of the rule lists what
// breaks it.
type SaveRules struct {
	// Resource is the list of the rules. Say is the sentence that people read, and
	// Rule holds the conditions.
	Resource, Say, On, Rule, Person string
	// Page is the page that lists them.
	Page string `json:"Page,omitempty"`
	// Resources are the records that can have such rules. The lists that an
	// administrator added take part as well.
	Resources []string
}

// saveRule is one of them as it is stored.
type saveRule struct {
	Of  string           `json:"of"`
	Any bool             `json:"any,omitempty"`
	If  []automationTest `json:"if"`
	// Outside is what customers read in the portal instead of the sentence for
	// colleagues.
	Outside string `json:"outside,omitempty"`

	id  int
	say string
}

const (
	mostSaveRules = 200
	// mostBreaking is how many records that break a rule its page names.
	mostBreaking = 20
)

func (x saveRule) tests() automation { return automation{If: x.If, Any: x.Any} }

func (a *Engine) checkSaveRules() error {
	c := a.config.SaveRules
	if c == nil {
		return nil
	}
	if a.config.IdentityResource == "" {
		return fmt.Errorf("rules for saving need people")
	}
	if e := a.checkKept("rules for saving", c.Resource, []wantedField{
		{c.Say, "string", "", false, false, ""}, {c.On, "boolean", "", false, false, ""}, {c.Rule, "string", "", false, false, ""},
		{c.Person, "integer", a.config.IdentityResource, false, true, ""},
	}); e != nil {
		return e
	}
	for _, route := range c.Resources {
		if a.resource(route) == nil || a.isLine(route) || slices.Contains(a.guarded(), route) {
			return fmt.Errorf("rules for saving cannot be about %s", route)
		}
	}
	return nil
}

// haveRules tells whether these records can have rules.
func (a *Engine) haveRules(route string) bool {
	c, r := a.config.SaveRules, a.resource(route)
	// A shared list keeps to the rules of the first company.
	return c != nil && r != nil && !(a.follower() && a.isShared(route)) && (slices.Contains(c.Resources, route) || r.Own != nil && r.Own.Archived == "")
}

func (a *Engine) readSaveRule(row Row) (saveRule, error) {
	c := a.config.SaveRules
	r := a.resource(c.Resource)
	x := saveRule{}
	e := json.Unmarshal([]byte(argString(row, r.field(c.Rule).Key)), &x)
	x.id, x.say = num(row["id"]), argString(row, r.field(c.Say).Key)
	return x, e
}

// proveSaveRule refuses a rule that cannot work, in words for its maker.
func (a *Engine) proveSaveRule(x saveRule) error {
	if !a.haveRules(x.Of) {
		return fmt.Errorf("choose the records it is about")
	}
	if len(x.If) == 0 {
		return fmt.Errorf("add a condition")
	}
	if len(x.If) > mostTests {
		return fmt.Errorf("there is room for %d conditions", mostTests)
	}
	r := a.resource(x.Of)
	for _, t := range x.If {
		if f := r.fieldOrNil(t.Field); f != nil && f.withheld() && t.Op != "missing" && t.Op != "present" {
			return fmt.Errorf("a rule can only ask whether %s is filled in, because it is personal", f.Label)
		}
	}
	return a.proveTests(r, slices.DeleteFunc(slices.Clone(x.If), func(t automationTest) bool {
		return (t.Op == "missing" || t.Op == "present") && len(t.Values) == 0 && onlyFilled(r.fieldOrNil(t.Field))
	}))
}

// onlyFilled tells whether a rule can only ask if a field has a value. What a
// personal field says never gets into a rule.
func onlyFilled(f *Field) bool {
	return f != nil && f.withheld() && !f.Private && f.Optional
}

// saveRulesOn lists the rules that are on and can work, by their records.
func (a *Engine) saveRulesOn(s *State) map[string][]saveRule {
	c := a.config.SaveRules
	if c == nil {
		return nil
	}
	on, out := a.resource(c.Resource).field(c.On).Key, map[string][]saveRule{}
	for _, row := range s.all(c.Resource) {
		if row[on] != true {
			continue
		}
		// A field that is gone takes its rule along. The page says so.
		if x, e := a.readSaveRule(row); e == nil && a.proveSaveRule(x) == nil {
			out[x.Of] = append(out[x.Of], x)
		}
	}
	return out
}

// hasSaveRules tells whether a change of these records has to go through the
// whole workspace.
func (a *Engine) hasSaveRules(route string) bool {
	m := a.main()
	return m.haveRules(route) && len(m.saveRulesOn(&m.state)[route]) > 0
}

// breaks tells whether a change makes a record break a rule. One that broke it
// before can still change in everything that the rule is not about. A number
// that the application works out changes with other records: a payment must not
// wait for a rule about what a customer owes. So it only counts together with
// something that changed in the record itself or its lines.
func (a *Engine) breaks(s *State, r *Resource, x saveRule, before, after Row) bool {
	if after == nil || !a.meets(s, r, x.tests(), after) {
		return false
	}
	if before == nil {
		return true
	}
	if a.met(s, r, x.tests(), before, true) {
		return slices.ContainsFunc(x.If, func(t automationTest) bool {
			if lines := a.linesNamed(r, t.Field); lines != nil {
				return a.lineChanged(s, lines, a.aboutOneLine(r, x.tests(), t), num(after["id"]))
			}
			// Another customer is a change of what the rule asks about the customer.
			f, own := a.tested(r, t.Field)
			if f == nil {
				f = own
			}
			return before[f.Key] != after[f.Key] && !a.keptByApp(f)
		})
	}
	return a.changedItself(s, r, before, after)
}

// keptByApp tells whether the application fills in a number, or a yes or no, on
// its own. One that people fill in with an action, such as a credit limit, is
// theirs, although nobody writes it directly.
func (a *Engine) keptByApp(f *Field) bool {
	if f.Formula != "" {
		return true
	}
	if !f.Derived && !f.Managed || !numeric(f) && f.Type != "boolean" {
		return false
	}
	for _, d := range a.config.Actions {
		if _, sets := d.Set[f.Name]; sets || slices.Contains(d.Inputs, f.Name) {
			return false
		}
	}
	return true
}

// changedItself tells whether something other than a number that the application
// works out changed in a record or in one of its lines.
func (a *Engine) changedItself(s *State, r *Resource, before, after Row) bool {
	if before == nil || after == nil {
		return true
	}
	for i := range r.Fields {
		if f := &r.Fields[i]; f.Key != "id" && f.Key != "version" && before[f.Key] != after[f.Key] && !a.keptByApp(f) {
			return true
		}
	}
	for route, l := range a.config.Lines {
		if l.Parent != r.Route {
			continue
		}
		line := a.resource(route)
		link := line.field(l.Link).Key
		for id := range s.touched[route] {
			x, y := s.before(route, id), s.find(route, id)
			if (x != nil && num(x[link]) == num(after["id"]) || y != nil && num(y[link]) == num(after["id"])) && a.changedItself(s, line, x, y) {
				return true
			}
		}
	}
	return false
}

// unattended tells whether the application itself makes this change, with nobody
// there who can repair it. An automation is no such thing: its run fails, and
// the inbox of who makes them says so.
func (a *Engine) unattended() bool {
	if a.itself || a.echo != "" {
		return true
	}
	return !a.byPerson && a.chain == "" && a.acting == 0 && a.caller.Role == "" && (a.principal == "worker" || a.principal == "companies" || a.principal == "restore" || strings.HasPrefix(a.principal, "operator"))
}

// brokenRule is a record that a change makes break a rule.
type brokenRule struct {
	r    *Resource
	id   int
	rule saveRule
}

// breaksRules lists the records that break a rule by what somebody changed.
func (a *Engine) breaksRules(s *State) []brokenRule {
	// The right to be forgotten comes before any rule.
	if a.config.SaveRules == nil || s.touched == nil || s.index == nil || s.unruled || s.pendingCleanup != nil || a.unattended() {
		return nil
	}
	rules := a.saveRulesOn(s)
	var out []brokenRule
	for i := range a.model {
		r := &a.model[i]
		if len(rules[r.Route]) == 0 {
			continue
		}
		tests := []automationTest{}
		for _, x := range rules[r.Route] {
			tests = append(tests, x.If...)
		}
		for _, id := range a.changedWithLines(s, r, tests) {
			for _, x := range rules[r.Route] {
				if a.breaks(s, r, x, s.before(r.Route, id), s.find(r.Route, id)) {
					out = append(out, brokenRule{r, id, x})
				}
			}
		}
	}
	return out
}

// keepsRules refuses a transaction with a record that still breaks a rule after
// the application filled in what follows from other records, such as the next
// step of a deal from its first open task. What only that makes empty is no
// reason to refuse: somebody who finishes a task did not touch the deal.
func (a *Engine) keepsRules(s *State, broken []brokenRule) error {
	for _, b := range broken {
		before, after := s.before(b.r.Route, b.id), s.find(b.r.Route, b.id)
		if !a.breaks(s, b.r, b.rule, before, after) {
			continue
		}
		number := ""
		if before != nil && a.seesEach(b.r) && a.changesMore(s, b.r.Route, b.id) {
			// Somebody who changes many has to know which one it is.
			number = numberOf(b.r, b.id)
		}
		return a.refusal(b.r, b.rule, a.caller, a.principal, number)
	}
	return nil
}

// seesEach tells whether the caller may open every record of a list, also those
// that a view or a private group keeps from others.
func (a *Engine) seesEach(r *Resource) bool {
	p, limited := a.config.Policies[a.caller.Role]
	return !strings.HasPrefix(a.principal, portalWord+"/") && (!limited || slices.Contains(p.Shared, r.Route) && p.Only[r.Route] == "" && !slices.Contains(p.apart, r.Route))
}

// changesMore tells whether a transaction changes other records of the lists
// that people work with as well.
func (a *Engine) changesMore(s *State, route string, id int) bool {
	for i := range a.model {
		r := &a.model[i]
		if a.isLine(r.Route) || !slices.Contains(a.config.SaveRules.Resources, r.Route) && r.Own == nil {
			continue
		}
		for other := range s.touched[r.Route] {
			if (r.Route != route || other != id) && a.changedItself(s, r, s.before(r.Route, other), s.find(r.Route, other)) {
				return true
			}
		}
	}
	return false
}

// refusal is what somebody reads. The sentence can name a field, so whoever
// misses a field of the rule reads one that tells nothing.
func (a *Engine) refusal(r *Resource, x saveRule, who Identity, login, number string) error {
	if strings.HasPrefix(login, portalWord+"/") {
		if x.Outside != "" {
			ownSentences.Store(x.Outside, true)
			return refuse("%s", x.Outside)
		}
		return refuse("This cannot be saved like this. Contact us and we will help you")
	}
	if a.misses(r, x, who) {
		if number != "" {
			return fmt.Errorf("%s: A rule of an administrator does not allow this. Ask them about rule %d", number, x.id)
		}
		return fmt.Errorf("A rule of an administrator does not allow this. Ask them about rule %d", x.id)
	}
	ownSentences.Store(x.say, true)
	if number != "" {
		return errors.New(number + ": " + x.say)
	}
	return errors.New(x.say)
}

// misses tells whether somebody does not see every field of a rule. Personal
// fields are for who has their purpose.
func (a *Engine) misses(r *Resource, x saveRule, who Identity) bool {
	p, limited := a.config.Policies[who.Role]
	return limited && who.Role != "admin" && (!p.sees(r.Route) || a.outOfSight(r, x, who.Role) || slices.ContainsFunc(x.If, func(t automationTest) bool {
		_, f := a.tested(r, t.Field)
		return (&Engine{actor: who}).conceals(*f)
	}))
}

// outOfSight tells whether a role as a whole misses a field of a rule.
func (a *Engine) outOfSight(r *Resource, x saveRule, role string) bool {
	return slices.ContainsFunc(x.If, func(t automationTest) bool {
		p := a.config.Policies[role]
		if lines := a.linesNamed(r, t.Field); lines != nil {
			f := a.lineField(lines, t.Field)
			return f == nil || slices.Contains(p.Hidden[lines.Route], f.Name)
		}
		if link, f := a.tested(r, t.Field); link != nil {
			// The sentence can tell something about a customer that is not theirs.
			_, there, _ := strings.Cut(f.Name, ".")
			return slices.Contains(p.Hidden[r.Route], link.Name) || !p.sees(link.Ref) || !slices.Contains(p.Shared, link.Ref) || p.Only[link.Ref] != "" || slices.Contains(p.apart, link.Ref) || slices.Contains(p.Hidden[link.Ref], there)
		}
		return slices.Contains(p.Hidden[r.Route], t.Field)
	})
}

// refusesNew says why a new record cannot be saved, for a list of many that
// tells it about each of them.
func (a *Engine) refusesNew(s *State, r *Resource, x Row) error {
	m := a.main()
	for _, rule := range m.saveRulesOn(&m.state)[r.Route] {
		if m.breaks(s, r, rule, nil, x) {
			return m.refusal(r, rule, a.actor, a.actor.Login, "")
		}
	}
	return nil
}

// blank tells whether a condition counts a text of only spaces as empty, which
// a database does not.
func blank(t automationTest, f *Field) bool {
	return (t.Op == "missing" || t.Op == "present") && f.Type == "string"
}

// breaking lists the records that break a rule now.
func (a *Engine) breaking(x saveRule) []Row {
	r, rules := a.resource(x.Of), []Condition{}
	if !x.Any {
		for _, t := range x.If {
			if !strings.Contains(t.Field, ".") && narrows(t, r.field(t.Field)) {
				rules = append(rules, Condition{Field: t.Field, Op: t.Op, Values: t.Values})
			}
		}
	}
	var out []Row
	such := a.withSuchLines(r, x.tests())
	for _, y := range a.narrowedBy(&a.state, x.Of, rules) {
		if such != nil && !such[num(y["id"])] {
			continue
		}
		if a.meets(&a.state, r, x.tests(), y) {
			out = append(out, y)
		}
	}
	return out
}

// breakingRows shows the latest of them.
func (a *Engine) breakingRows(x saveRule, list []Row, most int) []Row {
	r, out := a.resource(x.Of), []Row{}
	for _, y := range slices.Backward(list[max(0, len(list)-most):]) {
		out = append(out, Row{"title": a.recordTitle(*r, y), "number": numberOf(r, num(y["id"])), "href": a.recordPath(x.Of, num(y["id"]))})
	}
	return out
}

// mayRule tells whether the caller makes these rules.
func (a *Engine) mayRule() bool {
	return a.config.SaveRules != nil && a.policy == nil && a.actor.User > 0
}

func (a *Engine) saveRulesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/save-rules" || a.main().config.SaveRules == nil {
		return false
	}
	if !a.mayRule() {
		result(w, nil, forbidden)
		return true
	}
	if route := r.URL.Query().Get("find"); route != "" && r.Method == "GET" {
		reply(w, a.main().nameable(route, r.URL.Query().Get("q")))
		return true
	}
	a.answerOwn(w, r, editor, func() any { return a.saveRules() }, a.changeSaveRule)
	return true
}

// saveRuleOf reads a rule from a form. The form is the one of automations, so
// what starts one and what it does can come along, and mean nothing here.
func (a *Engine) saveRuleOf(v any) (saveRule, error) {
	draft, e := draftOf(v)
	if e != nil {
		return saveRule{}, fmt.Errorf("the rule is not complete")
	}
	x := saveRule{Of: draft.Of, Any: draft.Any, If: draft.If}
	r := a.resource(x.Of)
	a.typedTests(r, x.If)
	for i, t := range x.If {
		if onlyFilled(r.fieldOrNil(t.Field)) && t.Op != "present" {
			x.If[i] = automationTest{Field: t.Field, Op: "missing"}
		}
	}
	return x, nil
}

func (a *Engine) changeSaveRule(in Row) (Row, error) {
	if !a.mayRule() {
		return nil, forbidden
	}
	person := a.actor.User
	a = a.main()
	c, op, id := a.config.SaveRules, argString(in, "op"), num(in["id"])
	if text, ok := in["id"].(string); ok {
		id = parseID(text)
	}
	r := a.resource(c.Resource)
	s := a.state.clone()
	row := s.find(c.Resource, id)
	if op != "save" && op != "try" && row == nil || id > 0 && row == nil {
		return nil, missing
	}
	write := func(values Row) (Row, error) {
		if id > 0 {
			values[r.prefix()+"_version"] = row["version"]
		}
		x, e := a.writer().applyOperation(&s, *r, id, values, false, keptAction)
		if e == nil {
			e = a.commit(s)
		}
		return Row{"id": num(x["id"])}, e
	}
	switch op {
	case "save", "try":
		x, e := a.saveRuleOf(in["rule"])
		if e == nil {
			e = a.proveSaveRule(x)
		}
		if e != nil {
			return nil, e
		}
		if op == "try" {
			list := a.breaking(x)
			return Row{"count": len(list), "records": a.breakingRows(x, list, 5), "lines": []string{}, "problem": ""}, nil
		}
		say := strings.TrimRight(strings.Join(strings.Fields(argString(in, "say")), " "), ".")
		x.Outside = strings.TrimRight(strings.Join(strings.Fields(argString(in, "outside")), " "), ".")
		if n := utf8.RuneCountInString(say); n == 0 || n > 200 || utf8.RuneCountInString(x.Outside) > 200 {
			return nil, fmt.Errorf("write a sentence of up to 200 characters that says what to do")
		}
		if id == 0 && s.size(c.Resource) >= mostSaveRules {
			return nil, fmt.Errorf("there is room for %d rules", mostSaveRules)
		}
		values := Row{c.Say: say, c.Rule: string(encode(x)), c.Person: float64(person)}
		if id == 0 {
			values[c.On] = true
		}
		return write(values)
	case "on":
		x, e := a.readSaveRule(row)
		if e == nil {
			e = a.proveSaveRule(x)
		}
		if e != nil {
			return nil, e
		}
		return write(Row{c.On: true})
	case "off":
		return write(Row{c.On: false})
	case "delete":
		s.remove(c.Resource, id)
		return Row{"id": id}, a.commit(s)
	}
	return nil, fmt.Errorf("expected save, try, on, off or delete")
}

// stoppedRules lists the rules that are on and no longer work, for the inbox:
// a record that they name was merged, a choice got another name, or a field is
// gone.
func (a *Engine) stoppedRules() []Row {
	if !a.mayRule() || a.config.SaveRules.Page == "" {
		return nil
	}
	m := a.main()
	c := m.config.SaveRules
	r, out := m.resource(c.Resource), []Row(nil)
	for _, row := range m.state.where(c.Resource, r.field(c.On).Key, true) {
		x, e := m.readSaveRule(row)
		if e == nil {
			e = m.proveSaveRule(x)
		}
		if e != nil {
			out = append(out, Row{"key": fmt.Sprintf("rules/%d", x.id), "resource": c.Resource, "id": 0, "title": x.say, "number": "", "detail": a.words().message(a.inWords(e.Error())), "value": "", "due": "", "href": fmt.Sprintf("/%s?id=%d", c.Page, x.id), "actions": []Row{}})
		}
	}
	return out
}

// saveRules lists the rules for the page of an administrator.
func (a *Engine) saveRules() []Row {
	out := []Row{}
	if !a.mayRule() {
		return out
	}
	a = a.full()
	c := a.config.SaveRules
	r := a.resource(c.Resource)
	for _, row := range a.state.all(c.Resource) {
		x, e := a.readSaveRule(row)
		if e == nil {
			e = a.proveSaveRule(x)
		}
		y := Row{"id": x.id, "say": x.say, "on": row[r.field(c.On).Key] == true, "of": x.Of, "label": "", "words": "", "breaking": 0, "problem": "", "by": a.named(num(row[r.field(c.Person).Key]))}
		if to := a.resource(x.Of); to != nil {
			y["label"], y["words"] = to.plural(), a.testWords(to, x.If, x.Any)
		}
		if e != nil {
			y["problem"] = a.words().message(a.inWords(e.Error()))
		} else {
			y["breaking"] = len(a.breaking(x))
		}
		out = append(out, y)
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(strings.Compare(x["label"].(string), y["label"].(string)), strings.Compare(strings.ToLower(x["say"].(string)), strings.ToLower(y["say"].(string))))
	})
	return out
}

// saveRule is what a form needs for one rule, for the draft on the page, or for
// a new one.
func (a *Engine) saveRule(id int, draft, of string) (Row, error) {
	if !a.mayRule() {
		return nil, nil
	}
	a = a.full()
	x, out := saveRule{If: []automationTest{{}}}, Row{"id": id, "say": "", "outside": "", "on": true}
	if id > 0 {
		row := a.state.find(a.config.SaveRules.Resource, id)
		if row == nil {
			return nil, missing
		}
		x, _ = a.readSaveRule(row)
		out["say"], out["outside"], out["on"] = x.say, x.Outside, row[a.resource(a.config.SaveRules.Resource).field(a.config.SaveRules.On).Key] == true
	} else if a.haveRules(of) {
		x.Of = of
	}
	if draft != "" {
		y, e := a.saveRuleOf(draft)
		if e != nil {
			return nil, e
		}
		x.Of, x.Any, x.If = y.Of, y.Any, y.If
	}
	lists := []Row{}
	for _, r := range a.model {
		if a.haveRules(r.Route) {
			lists = append(lists, Row{"route": r.Route, "label": r.plural()})
		}
	}
	slices.SortStableFunc(lists, func(x, y Row) int { return strings.Compare(x["label"].(string), y["label"].(string)) })
	r := a.resource(x.Of)
	if !a.haveRules(x.Of) {
		r = nil
	}
	out["raw"] = string(encode(automation{Of: x.Of, Any: x.Any, If: x.If, Then: []automationStep{}}))
	first := []string{}
	if a.follower() {
		for _, route := range a.config.SaveRules.Resources {
			if a.isShared(route) {
				first = append(first, a.resource(route).plural())
			}
		}
	}
	out["first"] = first
	out["lists"], out["of"], out["any"], out["words"], out["problem"], out["breaking"], out["records"], out["unseen"] = lists, "", x.Any, "", "", 0, []Row{}, []string{}
	fields := a.ruleFields(r, func(f *Field) bool { return testable(f) || onlyFilled(f) })
	tests := a.testRows(r, fields, x.If)
	for i, t := range x.If {
		if r != nil && onlyFilled(r.fieldOrNil(t.Field)) {
			tests[i]["ops"] = slices.DeleteFunc(tests[i]["ops"].([]Row), func(op Row) bool { return op["value"] != "missing" && op["value"] != "present" })
		}
	}
	out["fields"], out["tests"], out["through"] = fields, tests, a.links(r)
	if r != nil {
		out["of"], out["one"] = r.Route, r.noun()
		out["words"] = a.testWords(r, slices.DeleteFunc(slices.Clone(x.If), func(t automationTest) bool { return t.Field == "" }), x.Any)
	}
	if e := a.proveSaveRule(x); e != nil {
		out["problem"] = a.words().message(a.inWords(e.Error()))
		return out, nil
	}
	list := a.breaking(x)
	out["breaking"], out["records"] = len(list), a.breakingRows(x, list, mostBreaking)
	unseen := []string{}
	for role, p := range a.config.Policies {
		if p.sees(r.Route) && a.outOfSight(r, x, role) {
			unseen = append(unseen, a.roleLabel(role))
		}
	}
	slices.Sort(unseen)
	out["unseen"], out["personal"] = unseen, slices.ContainsFunc(x.If, func(t automationTest) bool { _, f := a.tested(r, t.Field); return f.withheld() })
	return out, nil
}
