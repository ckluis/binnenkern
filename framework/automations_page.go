package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

// mayAutomate tells whether the caller makes automations. They run without the
// limits of a role, so only an administrator does.
func (a *Engine) mayAutomate() bool {
	return a.config.Automations != nil && a.policy == nil && a.actor.User > 0
}

func (a *Engine) automationsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/automations" || a.main().config.Automations == nil {
		return false
	}
	if !a.mayAutomate() {
		result(w, nil, forbidden)
		return true
	}
	a.answerOwn(w, r, editor, func() any { return a.automations() }, a.changeAutomation)
	return true
}

// changeAutomation is what the page with automations asks for.
func (a *Engine) changeAutomation(in Row) (Row, error) {
	if !a.mayAutomate() {
		return nil, forbidden
	}
	a = a.main()
	c := a.automating()
	op, id := argString(in, "op"), num(in["id"])
	if text, ok := in["id"].(string); ok {
		id = parseID(text)
	}
	s := a.state.clone()
	save := func(id int, values Row) (int, error) {
		if id > 0 {
			values[c.rules.prefix()+"_version"] = s.find(c.rules.Route, id)["version"]
		}
		x, e := c.full.applyOperation(&s, *c.rules, id, values, false, keptAction)
		if e == nil {
			e = a.commit(s)
		}
		return num(x["id"]), e
	}
	if op == "again" {
		run := s.find(c.runs.Route, id)
		if run == nil {
			return nil, missing
		}
		if run[c.status] != runFailed {
			return nil, fmt.Errorf("only a run that failed can go again")
		}
		_, e := c.full.applyOperation(&s, *c.runs, id, Row{c.runs.prefix() + "_version": run["version"], c.Runs.Status: runWaiting, c.Runs.Detail: nil}, false, keptAction)
		if e == nil {
			e = a.commit(s)
		}
		return Row{"id": id}, e
	}
	rule := s.find(c.rules.Route, id)
	if op != "save" && op != "try" && rule == nil || id > 0 && rule == nil {
		return nil, missing
	}
	switch op {
	case "save", "try":
		x, e := draftOf(in["rule"])
		if e != nil {
			return nil, e
		}
		if op == "try" {
			return a.tryAutomation(x)
		}
		name := strings.Join(strings.Fields(argString(in, "name")), " ")
		if n := utf8.RuneCountInString(name); n == 0 || n > 80 {
			return nil, fmt.Errorf("give the automation a name of up to 80 characters")
		}
		if e = a.proveAutomation(x); e != nil {
			return nil, e
		}
		if id == 0 && s.size(c.rules.Route) >= mostAutomations {
			return nil, fmt.Errorf("there is room for %d automations", mostAutomations)
		}
		values := Row{c.Rules.Name: name, c.Rules.Rule: string(encode(x)), c.Rules.Person: float64(a.actor.User)}
		if id == 0 {
			values[c.Rules.On], values[c.Rules.Since] = true, a.day(0)
		} else if old, e := c.read(rule); e != nil || string(encode(old.When)) != string(encode(x.When)) || old.Of != x.Of {
			// Another day to follow does not reach back.
			values[c.Rules.Since] = a.day(0)
		}
		id, e = save(id, values)
		return Row{"id": id}, e
	case "on":
		x, e := c.read(rule)
		if e == nil {
			e = a.proveAutomation(x)
		}
		if e != nil {
			return nil, e
		}
		if rule[c.on] == true {
			return Row{"id": id}, nil
		}
		_, e = save(id, Row{c.Rules.On: true, c.Rules.Since: a.day(0)})
		return Row{"id": id}, e
	case "off":
		_, e := save(id, Row{c.Rules.On: false})
		return Row{"id": id}, e
	case "delete":
		for _, x := range slices.Clone(s.where(c.runs.Route, c.of, float64(id))) {
			s.remove(c.runs.Route, num(x["id"]))
		}
		s.remove(c.rules.Route, id)
		return Row{"id": id}, a.commit(s)
	}
	return nil, fmt.Errorf("expected save, try, on, off, again or delete")
}

// draftOf reads a rule from a form, which sends text, or from an API client.
func draftOf(v any) (automation, error) {
	var x automation
	text, ok := v.(string)
	if !ok {
		text = string(encode(v))
	}
	if len(text) > 16000 || strictJSON([]byte(text), &x) != nil {
		return x, fmt.Errorf("the automation is not complete")
	}
	return x, nil
}

// tryAutomation says which records a rule would touch now, and what it would
// do with the latest of them. Nothing is saved.
func (a *Engine) tryAutomation(x automation) (Row, error) {
	if e := a.proveAutomation(x); e != nil {
		return nil, e
	}
	c, r := a.automating(), a.resource(x.Of)
	out := Row{"count": 0, "records": []Row{}, "lines": []string{}, "problem": ""}
	s := a.state.clone()
	var row Row
	if r != nil {
		var fit []Row
		for _, y := range a.state.all(x.Of) {
			if a.meets(r, x, y) {
				fit = append(fit, y)
			}
		}
		out["count"] = len(fit)
		if len(fit) == 0 {
			return out, nil
		}
		records := []Row{}
		for _, y := range slices.Backward(fit[max(0, len(fit)-5):]) {
			records = append(records, Row{"title": a.recordTitle(*r, y), "number": numberOf(r, num(y["id"])), "href": a.recordPath(x.Of, num(y["id"]))})
		}
		out["records"], row = records, fit[len(fit)-1]
	}
	lines := []string{}
	for _, step := range x.Then {
		if r != nil {
			row = s.find(x.Of, num(row["id"]))
		}
		line, e := a.takeStep(&s, c, r, row, Row{"id": 0.0, c.person: float64(a.actor.User)}, step)
		if e != nil {
			out["problem"] = a.inWords(e.Error())
			break
		}
		lines = append(lines, line)
	}
	if out["problem"] == "" {
		if e := a.settle(&s, false, false); e != nil {
			out["problem"] = a.inWords(e.Error())
		}
	}
	out["lines"] = lines
	return out, nil
}

// automations lists the rules with how they are doing.
func (a *Engine) automations() []Row {
	out := []Row{}
	if !a.mayAutomate() {
		return out
	}
	a = a.main()
	c := a.automating()
	for _, rule := range a.state.all(c.rules.Route) {
		x, e := c.read(rule)
		if e == nil {
			e = a.proveAutomation(x)
		}
		problem := ""
		if e != nil {
			problem = a.inWords(e.Error())
		}
		tally := map[string]int{}
		last := Row(nil)
		for _, y := range a.state.where(c.runs.Route, c.of, rule["id"]) {
			tally[argString(y, c.status)]++
			last = y
		}
		at := ""
		if last != nil {
			at = argString(last, c.at)
		}
		out = append(out, Row{"id": num(rule["id"]), "name": argString(rule, c.name), "on": rule[c.on] == true, "of": x.Of, "words": a.ruleWords(x),
			"done": tally[runDone], "failed": tally[runFailed], "waiting": tally[runWaiting], "last": at, "problem": problem, "by": a.named(num(rule[c.person]))})
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(x["name"].(string)), strings.ToLower(y["name"].(string)))
	})
	return out
}

// automationRuns lists what a rule did, the latest first. Zero stands for all.
func (a *Engine) automationRuns(id int, status string, most int) []Row {
	out := []Row{}
	if !a.mayAutomate() {
		return out
	}
	a = a.main()
	c := a.automating()
	rows := a.state.all(c.runs.Route)
	if id > 0 {
		rows = a.state.where(c.runs.Route, c.of, float64(id))
	}
	for _, y := range slices.Backward(rows) {
		if len(out) == most {
			break
		}
		if status != "" && argString(y, c.status) != status {
			continue
		}
		route, record := splitRecord(y[c.about])
		title, number, href := "", "", ""
		if r := a.resource(route); r != nil {
			number = numberOf(r, record)
			if x := a.state.find(route, record); x != nil {
				title, href = a.recordTitle(*r, x), a.recordPath(route, record)
			}
		}
		lines := []string{}
		if text := argString(y, c.detail); text != "" {
			lines = strings.Split(text, "\n")
		}
		of := num(y[c.of])
		out = append(out, Row{"id": num(y["id"]), "rule": of, "name": argString(a.state.find(c.rules.Route, of), c.name), "status": y[c.status], "at": argString(y, c.at), "title": title, "number": number, "href": href, "lines": lines, "after": len(wordsOf(argString(y, c.through)))})
	}
	return out
}

var compareWords = map[string]string{"eq": "is", "not": "is not", "gt": "is more than", "lt": "is less than", "gte": "is at least", "lte": "is at most", "missing": "is empty", "present": "is filled in"}

// valueWords writes a value of a rule for people.
func (a *Engine) valueWords(f *Field, v any) string {
	text := plain(v)
	if day := strings.TrimPrefix(text, "$"); f.Type == "date" && isRelativeDay("$"+day) {
		switch m := daysAhead.FindStringSubmatch(day); {
		case m != nil:
			return "in " + m[1] + " days"
		case day == "today" || day == "tomorrow":
			return day
		}
		return map[string]string{"monthStart": "the first of the month", "monthEnd": "the end of the month", "lastMonthEnd": "the end of last month"}[day]
	}
	route := f.Ref
	if route == "" {
		route = f.Many
	}
	if to := a.resource(route); to != nil && v != nil {
		if x := a.state.find(route, int(quantityOf(v))); x != nil {
			return a.recordTitle(*to, x)
		}
	}
	if f.Type == "boolean" {
		return map[string]string{"true": "yes", "false": "no"}[text]
	}
	if v == nil {
		return "nothing"
	}
	return text
}

// ruleWords says in one sentence what a rule does.
func (a *Engine) ruleWords(x automation) string {
	r := a.resource(x.Of)
	name := func(key string) string {
		if f := r.fieldOrNil(key); f != nil {
			return f.Label
		}
		return key
	}
	one := "a record"
	if r != nil {
		one = "a " + inside(r.noun())
		if strings.ContainsRune("aeiou", rune(strings.ToLower(r.noun())[0])) {
			one = "an " + inside(r.noun())
		}
	}
	w, start := x.When, ""
	switch w.Kind {
	case "created":
		start = "When " + one + " is added"
	case "fits":
		start = "When " + one + " starts to fit"
	case "changed":
		start = "When " + name(w.Field) + " of " + one + " changes"
		if f := r.fieldOrNil(w.Field); f != nil && len(w.To) > 0 {
			var to []string
			for _, v := range w.To {
				to = append(to, a.valueWords(f, v))
			}
			start += " to " + strings.Join(to, " or ")
		}
	case "date":
		switch {
		case w.Days < 0:
			start = fmt.Sprintf("%d days before %s of %s", -w.Days, name(w.Field), one)
		case w.Days > 0:
			start = fmt.Sprintf("%d days after %s of %s", w.Days, name(w.Field), one)
		default:
			start = "On " + name(w.Field) + " of " + one
		}
	case "every":
		start = "Every " + map[string]string{"day": "day", "week": label(w.On), "month": "month on day " + w.On}[w.Every]
	}
	var tests []string
	for _, t := range x.If {
		words := name(t.Field) + " " + compareWords[t.Op]
		if f := r.fieldOrNil(t.Field); f != nil && len(t.Values) > 0 {
			var values []string
			for _, v := range t.Values {
				values = append(values, a.valueWords(f, v))
			}
			words += " " + strings.Join(values, " or ")
		}
		tests = append(tests, words)
	}
	if len(tests) > 0 {
		start += " and " + strings.Join(tests, map[bool]string{true: " or ", false: " and "}[x.Any])
	}
	var then []string
	for _, step := range x.Then {
		then = append(then, a.stepWords(r, step))
	}
	return start + ": " + strings.Join(then, ", then ") + "."
}

func (a *Engine) stepWords(r *Resource, step automationStep) string {
	switch step.Do {
	case "set", "create":
		to, out := r, []string{}
		if step.Do == "create" {
			to = a.resource(step.Create)
		}
		if to == nil {
			return "add something"
		}
		for _, k := range slices.Sorted(maps.Keys(step.Values)) {
			f := to.fieldOrNil(k)
			if f == nil {
				continue
			}
			value := ""
			if source, ok := strings.CutPrefix(fmt.Sprint(step.Values[k]), "$"); ok && r != nil && r.fieldOrNil(source) != nil {
				value = r.field(source).Label + " of the record"
			} else {
				value = a.valueWords(f, step.Values[k])
			}
			out = append(out, f.Label+" to "+value)
		}
		if step.Do == "set" {
			return "set " + strings.Join(out, " and ")
		}
		if len(out) == 0 {
			return "add to " + inside(to.plural())
		}
		return "add to " + inside(to.plural()) + " with " + strings.Join(out, " and ")
	case "turns":
		var people []string
		for _, id := range step.People {
			people = append(people, a.named(id))
		}
		return "give it in turn to " + strings.Join(people, ", ")
	case "run":
		return inside(a.config.Actions[step.Action].heading(step.Action))
	case "write":
		return "write “" + excerpt(step.Text, 60) + "”"
	}
	return "choose what to do"
}

// automation is what a form needs to show one rule: the rule itself and what
// can be chosen. A draft from the page goes before what is stored.
func (a *Engine) automation(id int, draft, of string) (Row, error) {
	if !a.mayAutomate() {
		return nil, nil
	}
	a = a.main()
	c := a.automating()
	x, out := automation{When: automationWhen{Kind: "created"}, Then: []automationStep{{Do: "set"}}}, Row{"id": id, "name": "", "on": true}
	if id > 0 {
		rule := a.state.find(c.rules.Route, id)
		if rule == nil {
			return nil, missing
		}
		x, _ = c.read(rule)
		out["name"], out["on"] = argString(rule, c.name), rule[c.on] == true
	} else if a.automates(of) {
		x.Of = of
	}
	if draft != "" {
		var e error
		if x, e = draftOf(draft); e != nil {
			return nil, e
		}
	}
	lists := []Row{}
	for _, r := range a.model {
		if a.automates(r.Route) {
			lists = append(lists, Row{"route": r.Route, "label": r.plural()})
		}
	}
	r := a.resource(x.Of)
	if !a.automates(x.Of) {
		r = nil
	}
	raw := Row{}
	json.Unmarshal(encode(x), &raw)
	out["rule"], out["raw"], out["lists"], out["words"], out["problem"] = raw, string(encode(x)), lists, a.ruleWords(x), ""
	if e := a.proveAutomation(x); e != nil {
		out["problem"] = a.inWords(e.Error())
	}
	out["fields"], out["dates"], out["settable"], out["persons"], out["actions"], out["talks"] = a.ruleFields(r, testable), []Row{}, a.ruleFields(r, settable), []Row{}, []Row{}, a.config.Discussions != nil
	if r != nil {
		out["dates"] = a.ruleFields(r, func(f *Field) bool { return testable(f) && f.Type == "date" })
		out["persons"] = a.ruleFields(r, func(f *Field) bool { return settable(f) && f.Ref == a.config.IdentityResource })
		actions := []Row{}
		for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
			if d := a.config.Actions[name]; d.Resource == r.Route && a.automatic(d) {
				actions = append(actions, Row{"name": name, "label": d.heading(name), "description": d.Description})
			}
		}
		out["actions"] = actions
	}
	people := []Row{}
	for _, p := range a.people() {
		people = append(people, Row{"id": p.id, "name": p.name})
	}
	out["people"] = people
	// Each step that adds something has the fields of what it adds.
	adds := map[string][]Row{}
	for _, step := range x.Then {
		if step.Do == "create" && a.automates(step.Create) {
			adds[step.Create] = a.ruleFields(a.resource(step.Create), settable)
		}
	}
	out["adds"] = adds
	return out, nil
}

// ruleFields lists the fields of a resource that a form offers, with the values
// to choose from when there are few.
func (a *Engine) ruleFields(r *Resource, fits func(*Field) bool) []Row {
	out := []Row{}
	if r == nil {
		return out
	}
	for i := range r.Fields {
		f := &r.Fields[i]
		if !fits(f) || f.Quiet {
			continue
		}
		kind, ref, choices := f.Type, f.Ref, []Row{}
		if f.Many != "" {
			ref = f.Many
		}
		switch {
		case ref != "":
			kind = "record"
			if to := a.resource(ref); to != nil && a.state.size(ref) <= 200 {
				kind = "choice"
				for _, y := range a.state.all(ref) {
					choices = append(choices, Row{"value": plain(y["id"]), "label": a.recordTitle(*to, y)})
				}
			}
		case len(f.Enum) > 0:
			kind = "choice"
			for _, v := range f.Enum {
				choices = append(choices, Row{"value": v, "label": v})
			}
		case f.Type == "boolean":
			kind = "choice"
			choices = []Row{{"value": "true", "label": "Yes"}, {"value": "false", "label": "No"}}
		}
		out = append(out, Row{"name": f.Name, "label": f.Label, "kind": kind, "type": f.Type, "to": ref, "several": f.Many != "", "choices": choices, "optional": f.Optional})
	}
	return out
}
