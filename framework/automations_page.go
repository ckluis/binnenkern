package binnenkern

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:embed automations.js
var automationsJS string

// mayAutomate tells whether the caller makes automations. They run without the
// limits of a role, so only an administrator does.
func (a *Engine) mayAutomate() bool {
	return a.config.Automations != nil && a.policy == nil && a.actor.User > 0
}

func (a *Engine) automationsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if a.main().config.Automations == nil {
		return false
	}
	if r.URL.Path == "/api/automations/press" {
		a.pressHTTP(w, r, editor)
		return true
	}
	if r.URL.Path != "/api/automations" {
		return false
	}
	if !a.mayAutomate() {
		result(w, nil, forbidden)
		return true
	}
	if route := r.URL.Query().Get("find"); route != "" && r.Method == "GET" {
		reply(w, a.main().nameable(route, r.URL.Query().Get("q")))
		return true
	}
	a.answerOwn(w, r, editor, func() any { return a.automations() }, a.changeAutomation)
	return true
}

// pressHTTP starts the rule of a button. Everybody who gets one can.
func (a *Engine) pressHTTP(w http.ResponseWriter, r *http.Request, editor bool) {
	if !editor && a.policy == nil || a.actor.User == 0 {
		result(w, nil, forbidden)
		return
	}
	if r.Method != "POST" {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var in Row
	var e error
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		in, e = parse(r)
	} else if form, ok := formOf(w, r); ok {
		in = ownForm(form)
	} else {
		return
	}
	var out Row
	if e == nil {
		out, e = a.press(in)
	}
	if e == nil && strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, a.formReturn(r), http.StatusSeeOther)
		return
	}
	result(w, out, e)
}

// changeAutomation is what the page with automations asks for.
func (a *Engine) changeAutomation(in Row) (Row, error) {
	if !a.mayAutomate() {
		return nil, forbidden
	}
	// The main engine acts for the default user, and a rule belongs to whoever saves it.
	person := a.actor.User
	a = a.main()
	c := a.automating()
	op, id := argString(in, "op"), num(in["id"])
	if text, ok := in["id"].(string); ok {
		id = parseID(text)
	}
	if strings.HasPrefix(op, "service-") || strings.HasPrefix(op, "call-") {
		return a.changeService(in)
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
	if op == "again" || op == "leave" || op == "now" {
		run := s.find(c.runs.Route, id)
		if run == nil {
			return nil, missing
		}
		// A page can show the wait before this one. Nobody means to skip the next.
		if until, ok := in["until"].(string); op == "now" && (run[c.status] != runPaused || ok && until != argString(run, c.until)) {
			return nil, fmt.Errorf("this run does not wait any more. Load the page again")
		}
		if op == "leave" && run[c.status] != runFailed && run[c.status] != runPaused {
			return nil, fmt.Errorf("this run goes on or is done, so it cannot be stopped")
		}
		if op == "again" && run[c.status] != runFailed {
			return nil, fmt.Errorf("only a run that failed can go again")
		}
		left, e := c.remainsOf(run)
		switch {
		case e != nil:
		case op == "leave" && run[c.status] == runPaused:
			e = c.stop(&s, run, "Somebody stopped it")
		case op == "leave":
			e = c.mark(&s, id, outcome{status: runSkipped, lines: strings.Split(argString(run, c.detail), "\n")})
		default:
			x := outcome{status: runWaiting, rest: left}
			if left != nil {
				x.lines = left.Lines
				if op == "now" {
					left.Wait = nil
				}
			}
			e = c.mark(&s, id, x)
		}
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
		if e == nil {
			e = a.typed(&x)
		}
		if e != nil {
			return nil, e
		}
		if op == "try" {
			return a.tryAutomation(x, person)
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
		values := Row{c.Rules.Name: name, c.Rules.Rule: string(encode(x)), c.Rules.Person: float64(person)}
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
		if e := c.endWaits(&s, id, "", 0, "The automation was switched off"); e != nil {
			return nil, e
		}
		_, e := save(id, Row{c.Rules.On: false})
		return Row{"id": id}, e
	case "delete":
		for _, x := range slices.Clone(s.where(c.runs.Route, c.of, float64(id))) {
			c.dropCalls(&s, num(x["id"]), true)
			s.remove(c.runs.Route, num(x["id"]))
		}
		s.remove(c.rules.Route, id)
		return Row{"id": id}, a.commit(s)
	}
	return nil, fmt.Errorf("expected save, try, on, off, again, leave, delete, or a service or a call")
}

// titledIn finds records of one kind by a part of their title.
func (a *Engine) titledIn(route, q string) []Row {
	r := a.resource(route)
	if r == nil {
		return nil
	}
	f := r.field(cmp.Or(a.config.Presentation[route].Title, r.prefix()+"_name"))
	if q = strings.ToLower(strings.TrimSpace(q)); f == nil || f.Type != "string" || f.protected() || q == "" || len(q) > 80 {
		return nil
	}
	var out []Row
	for _, x := range a.titled(*r, *f, q, maxFoundEach) {
		if strings.Contains(strings.ToLower(argString(x, f.Key)), q) {
			out = append(out, x)
		}
	}
	return out
}

// nameable are the records that somebody may mean while they type.
func (a *Engine) nameable(route, q string) []string {
	out, r := []string{}, a.resource(route)
	rows := a.titledIn(route, q)
	for i := len(rows) - 1; i >= 0 && len(out) < 8; i-- {
		out = append(out, a.numbered(r, rows[i]))
	}
	return out
}

func (a *Engine) numbered(r *Resource, x Row) string {
	return numberOf(r, num(x["id"])) + " " + a.recordTitle(*r, x)
}

// meant turns ACC-12, ACC-12 Harbor or the whole name of one record into its id.
func (a *Engine) meant(f *Field, text string) string {
	r := a.resource(f.Ref)
	if r == nil || parseID(text) > 0 {
		return text
	}
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	if m := recordNumber.FindStringSubmatch(strings.ToLower(first)); m != nil && r.answersTo(m[1]) {
		return m[2]
	}
	found := ""
	for _, x := range a.titledIn(r.Route, text) {
		if strings.EqualFold(a.recordTitle(*r, x), strings.TrimSpace(text)) {
			if found != "" {
				return text
			}
			found = plain(x["id"])
		}
	}
	return cmp.Or(found, text)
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

// typed turns the texts of a form into the values that the fields hold.
func (a *Engine) typed(x *automation) error {
	r := a.resource(x.Of)
	if f := r.fieldOrNil(x.When.Field); f != nil {
		for i, v := range x.When.To {
			x.When.To[i] = a.meant(f, v)
		}
	}
	a.typedTests(r, x.If)
	return a.typedSteps(r, x.Then)
}

func (a *Engine) typedSteps(r *Resource, list []automationStep) error {
	for i := range list {
		step := &list[i]
		for n := range step.Branches {
			a.typedTests(r, step.Branches[n].If)
			if e := a.typedSteps(r, step.Branches[n].Then); e != nil {
				return e
			}
		}
		to := r
		if step.Do == "create" {
			to = a.resource(step.Create)
		}
		values := Row{}
		for k, v := range step.Values {
			values[k] = v
			f := to.fieldOrNil(k)
			text, ok := v.(string)
			if f == nil || !ok {
				continue
			}
			if text = strings.TrimSpace(text); f.Type == "date" && isRelativeDay("$"+text) {
				text = "$" + text
			}
			if text == "" {
				values[k] = nil
				continue
			}
			if source, linked := strings.CutPrefix(text, "$"); linked && (relativeDay(*f, text) || r.fieldOrNil(source) != nil) {
				values[k] = text
				continue
			}
			typed, e := a.automaticValue(*f, a.meant(f, text))
			if e != nil {
				return e
			}
			values[k] = typed
		}
		if len(values) == 0 {
			values = nil
		}
		step.Values = values
	}
	return nil
}

// typedTests does so for conditions.
func (a *Engine) typedTests(r *Resource, tests []automationTest) {
	for i := range tests {
		t := &tests[i]
		_, f := a.tested(r, t.Field)
		if f != nil {
			for n, v := range t.Values {
				t.Values[n] = a.meant(f, v)
			}
		}
		if t.Op == "" {
			t.Op = "eq"
			if f != nil && isPlainText(f) {
				t.Op = "contains"
			}
		}
	}
}

// tryAutomation says which records a rule would touch now, and what it would
// do with the latest of them. Nothing is saved.
func (a *Engine) tryAutomation(x automation, person int) (Row, error) {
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
			if a.meets(&a.state, r, x, y) {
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
	lines, e := a.takeSteps(&s, c, r, num(row["id"]), nil, Row{"id": 0.0, c.person: float64(person), c.rule: string(encode(x))}, x.Then)
	if e != nil {
		out["problem"] = a.inWords(e.Error())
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
	a = a.full()
	c := a.automating()
	d := c.dialing()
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
			for _, x := range a.callRows(d, num(y["id"])) {
				switch x["status"] {
				case runFailed:
					tally[runFailed]++
				case runWaiting, callCalling:
					tally[runWaiting]++
				}
			}
		}
		at := ""
		if last != nil {
			at = argString(last, c.at)
		}
		out = append(out, Row{"id": num(rule["id"]), "name": argString(rule, c.name), "on": rule[c.on] == true, "of": x.Of, "words": a.ruleWords(x), "tells": tells(x.Then),
			"done": tally[runDone], "failed": tally[runFailed], "waiting": tally[runWaiting], "paused": tally[runPaused], "last": at, "problem": problem, "by": a.named(num(rule[c.person]))})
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
	a = a.full()
	c := a.automating()
	d := c.dialing()
	rows := a.state.all(c.runs.Route)
	if id > 0 {
		rows = a.state.where(c.runs.Route, c.of, float64(id))
	}
	for _, y := range slices.Backward(rows) {
		if len(out) == most {
			break
		}
		calls := a.callRows(d, num(y["id"]))
		if status != "" && argString(y, c.status) != status && !slices.ContainsFunc(calls, func(x Row) bool { return x["status"] == status }) {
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
			for _, line := range strings.Split(text, "\n") {
				lines = append(lines, a.runLine(line))
			}
		}
		of, by := num(y[c.of]), ""
		if c.Runs.By != "" && y[c.runs.field(c.Runs.By).Key] != nil {
			by = a.named(num(y[c.runs.field(c.Runs.By).Key]))
		}
		until, still := "", ""
		if y[c.status] == runPaused {
			until = argString(y, c.until)
			still = a.stillToDo(c, a.resource(route), y)
		}
		out = append(out, Row{"id": num(y["id"]), "until": until, "still": still, "rule": of, "name": argString(a.state.find(c.rules.Route, of), c.name), "status": y[c.status], "state": a.word(argString(y, c.status)), "at": argString(y, c.at), "title": title, "number": number, "href": href, "lines": lines, "by": by, "calls": calls, "after": len(wordsOf(argString(y, c.through)))})
	}
	return out
}

// stillToDo says what a run does after its wait.
func (a *Engine) stillToDo(c *automating, r *Resource, run Row) string {
	x, e := c.remainsOf(run)
	if e != nil || x == nil {
		return ""
	}
	var then []string
	for _, step := range x.Then {
		then = append(then, a.stepWords(r, step))
	}
	return strings.Join(then, a.say(", then")+" ")
}

// runLine puts a line of a run in the language of the reader. It is stored in
// English, like the rest of the history.
func (a *Engine) runLine(line string) string {
	if a.words() == nil {
		return line
	}
	if verb, names, ok := strings.Cut(line, " in "); ok && verb == "Filled" {
		list := strings.Split(names, ", ")
		for i := range list {
			list[i] = a.words().said(list[i])
		}
		return a.sayWith("Filled in {1}", strings.Join(list, ", "))
	}
	return a.words().said(line)
}

var compareWords = map[string]string{"contains": "contains", "without": "does not contain", "eq": "is", "not": "is not", "gt": "is more than", "lt": "is less than", "gte": "is at least", "lte": "is at most", "missing": "is empty", "present": "is filled in"}
var compareDays = map[string]string{"gte": "is on or after", "lte": "is on or before", "gt": "is after", "lt": "is before"}

// valueWords writes a value of a rule for people.
func (a *Engine) valueWords(f *Field, v any) string {
	text := plain(v)
	if day := strings.TrimPrefix(text, "$"); f.Type == "date" && isRelativeDay("$"+day) {
		switch m := daysAhead.FindStringSubmatch(day); {
		case m != nil:
			return a.sayWith("{1} days from now", m[1])
		case day == "today":
			return a.say("today")
		case day == "tomorrow":
			return a.say("tomorrow")
		}
		return a.say(map[string]string{"monthStart": "the first of the month", "monthEnd": "the end of the month", "lastMonthEnd": "the end of last month"}[day])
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
		return a.say(map[string]string{"true": "yes", "false": "no"}[text])
	}
	if v == nil {
		return a.say("nothing")
	}
	if len(f.Enum) > 0 && slices.Contains(f.Enum, text) {
		return a.word(text)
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
	one := a.say("a record")
	if r != nil {
		name := a.midSentence(r.noun())
		if one = a.sayWith("a {1} (record)", name); strings.ContainsRune("aeiou", rune(strings.ToLower(r.noun())[0])) {
			one = a.sayWith("an {1} (record)", name)
		}
		one = strings.TrimSuffix(one, " (record)")
	}
	w, start := x.When, ""
	switch w.Kind {
	case "created":
		start = a.sayWith("When {1} is added", one)
	case "any":
		start = a.sayWith("When anything changes on {1}", one)
	case "button":
		start = a.sayWith("When somebody presses {1} on {2}", w.Label, one)
	case "fits":
		start = a.sayWith("When {1} starts to fit", one)
	case "changed":
		start = a.sayWith("When {1} of {2} changes", name(w.Field), one)
		if f := r.fieldOrNil(w.Field); f != nil && len(w.To) > 0 {
			var to []string
			for _, v := range w.To {
				to = append(to, a.valueWords(f, v))
			}
			start = a.sayWith("When {1} of {2} changes to {3}", name(w.Field), one, a.either(to))
		}
	case "date":
		switch {
		case w.Days < 0:
			start = a.sayWith("{1} days before {2} of {3}", strconv.Itoa(-w.Days), name(w.Field), one)
		case w.Days > 0:
			start = a.sayWith("{1} days after {2} of {3}", strconv.Itoa(w.Days), name(w.Field), one)
		default:
			start = a.sayWith("On {1} of {2}", name(w.Field), one)
		}
	case "every":
		switch w.Every {
		case "day":
			start = a.say("Every day")
		case "month":
			start = a.sayWith("Every month on day {1}", w.On)
		default:
			start = a.sayWith("Every {1}", lowerIn(a, w.On))
		}
	}
	if tests := a.testWords(r, x.If, x.Any); tests != "" {
		start = a.both(start, tests)
	}
	var then []string
	for _, step := range x.Then {
		then = append(then, a.stepWords(r, step))
	}
	return start + ": " + strings.Join(then, a.say(", then")+" ") + "."
}

// both and either write a list the way people do.
func (a *Engine) both(parts ...string) string {
	return strings.Join(parts, " "+a.say("and")+" ")
}
func (a *Engine) either(parts []string) string {
	return strings.Join(parts, " "+a.say("or")+" ")
}

// lowerIn writes the name of a day as it stands in the middle of a sentence.
func lowerIn(a *Engine, day string) string {
	if a.words().english() {
		return label(day)
	}
	return strings.ToLower(a.word(day))
}

// comparison says how a value compares. Only what stands between the two gets
// translated: as a text with gaps, "{1} is {2}" would fit half of all messages.
func (a *Engine) comparison(words, field, value string) string {
	return strings.TrimSpace(field + " " + a.say(words) + " " + value)
}

// testWords says which conditions count.
func (a *Engine) testWords(r *Resource, list []automationTest, anyOf bool) string {
	name := func(key string) string {
		if _, f := a.tested(r, key); f != nil {
			return f.Label
		}
		return a.say("a field that is gone")
	}
	var tests []string
	for _, t := range list {
		if strings.HasSuffix(t.Field, ".") {
			continue // somebody still chooses what to look at
		}
		words := ""
		if _, f := a.tested(r, t.Field); f != nil && len(t.Values) > 0 {
			var values []string
			for _, v := range t.Values {
				values = append(values, a.valueWords(f, v))
			}
			words = a.either(values)
		}
		tests = append(tests, a.comparison(compareWords[t.Op], name(t.Field), words))
	}
	if anyOf {
		return a.either(tests)
	}
	return a.both(tests...)
}

func (a *Engine) stepWords(r *Resource, step automationStep) string {
	switch step.Do {
	case "set", "create":
		to, out := r, []string{}
		if step.Do == "create" {
			to = a.resource(step.Create)
		}
		if to == nil {
			return a.say("add something")
		}
		for _, k := range slices.Sorted(maps.Keys(step.Values)) {
			f := to.fieldOrNil(k)
			if f == nil {
				continue
			}
			value := ""
			if source, ok := strings.CutPrefix(fmt.Sprint(step.Values[k]), "$"); ok && r != nil && r.fieldOrNil(source) != nil {
				value = a.sayWith("{1} of the record", r.field(source).Label)
			} else {
				value = a.valueWords(f, step.Values[k])
			}
			// A language may have another word here than for a period.
			out = append(out, strings.TrimSuffix(a.sayWith("{1} to {2} (set)", f.Label, value), " (set)"))
		}
		if step.Do == "set" {
			return a.sayWith("set {1}", a.both(out...))
		}
		if len(out) == 0 {
			return a.sayWith("add to {1}", inside(to.plural()))
		}
		return a.sayWith("add to {1} with {2}", inside(to.plural()), a.both(out...))
	case "turns":
		var people []string
		for _, id := range step.People {
			people = append(people, a.named(id))
		}
		return a.sayWith("give it in turn to {1}", strings.Join(people, ", "))
	case "run":
		return inside(a.heading(a.config.Actions[step.Action], step.Action))
	case "wait":
		return a.waitWords(r, step)
	case "email":
		to := a.say("the customer or supplier")
		if step.To != "" {
			list, _ := addresses(step.To)
			to = namesOf(joinAddresses(list))
		}
		if step.Document {
			return a.sayWith("email “{1}” with the document to {2}", excerpt(step.Subject, 60), to)
		}
		return a.sayWith("email “{1}” to {2}", excerpt(step.Subject, 60), to)
	case "call":
		if d := a.automating().dialing(); d != nil {
			if x := a.state.find(d.services.Route, step.Service); x != nil {
				return a.sayWith("call {1}", argString(x, d.title))
			}
		}
		return a.say("call a service")
	case "event":
		name := a.say("a service")
		if d := a.automating().dialing(); d != nil {
			if x := a.state.find(d.services.Route, step.Service); x != nil {
				name = argString(x, d.title)
			}
		}
		return a.eventWords(r, step, name)
	case "choose":
		var ways []string
		for i, b := range step.Branches {
			var then []string
			for _, x := range b.Then {
				then = append(then, a.stepWords(r, x))
			}
			way := a.both(then...)
			if len(b.If) > 0 || i == 0 {
				way = a.sayWith("if {1}, {2}", a.testWords(r, b.If, b.Any), way)
			}
			ways = append(ways, way)
		}
		return strings.Join(ways, "; "+a.say("otherwise")+" ")
	case "write":
		return a.sayWith("write “{1}”", excerpt(step.Text, 60))
	}
	return a.say("choose what to do")
}

// automation is what a form needs to show one rule: the rule itself and what
// can be chosen. A draft from the page goes before what is stored.
func (a *Engine) automation(id int, draft, of string) (Row, error) {
	if !a.mayAutomate() {
		return nil, nil
	}
	a = a.full()
	c := a.automating()
	x, out := automation{When: automationWhen{Kind: "created"}, Then: []automationStep{{Do: "set"}}}, Row{"id": id, "name": "", "on": true, "paused": 0}
	if id > 0 {
		rule := a.state.find(c.rules.Route, id)
		if rule == nil {
			return nil, missing
		}
		x, _ = c.read(rule)
		out["name"], out["on"] = argString(rule, c.name), rule[c.on] == true
		out["paused"] = len(slices.DeleteFunc(slices.Clone(a.state.where(c.runs.Route, c.of, rule["id"])), func(x Row) bool { return x[c.status] != runPaused }))
	} else if a.automates(of) {
		x.Of = of
	}
	if draft != "" {
		var e error
		if x, e = draftOf(draft); e != nil {
			return nil, e
		}
		// Whoever still types gets the reason below, not a broken page.
		a.typed(&x)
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
	out["raw"], out["lists"], out["of"], out["any"], out["words"], out["problem"] = string(encode(x)), lists, "", x.Any, a.ruleWords(x), ""
	if r != nil {
		out["of"] = r.Route
	}
	if e := a.proveAutomation(x); e != nil {
		out["problem"] = a.inWords(e.Error())
	}
	fields, w := a.ruleFields(r, testable), x.When
	out["through"], out["waits"] = a.links(r), c.waits()
	out["fields"], out["talks"] = fields, a.config.Discussions != nil
	kinds := []Row{}
	for _, k := range [][2]string{{"created", "One is added"}, {"changed", "A field changes"}, {"any", "Anything on it changes"}, {"fits", "One starts to meet the conditions"}, {"date", "A date comes near or passes"}, {"every", "On a fixed day"}, {"button", "Somebody presses a button on it"}} {
		if k[0] == "button" && (c.Runs.By == "" || r == nil) {
			continue
		}
		kinds = append(kinds, Row{"value": k[0], "label": a.say(k[1]), "on": k[0] == w.Kind})
	}
	when := Row{"kinds": kinds, "kind": w.Kind, "field": w.Field, "every": w.Every, "on": w.On, "days": max(w.Days, -w.Days), "side": "after", "to": a.chosenIn(fields, w.Field, w.To)}
	if w.Days <= 0 {
		when["side"] = "before"
	}
	roles := []Row{}
	for role, p := range a.config.Policies {
		if r != nil && role != "admin" && p.sees(r.Route) {
			roles = append(roles, Row{"value": role, "label": a.roleLabel(role), "on": slices.Contains(w.Roles, role)})
		}
	}
	slices.SortFunc(roles, func(x, y Row) int { return strings.Compare(x["label"].(string), y["label"].(string)) })
	when["label"], when["roles"] = w.Label, append([]Row{{"value": "admin", "label": a.roleLabel("admin"), "on": slices.Contains(w.Roles, "admin")}}, roles...)
	out["when"], out["dates"] = when, a.ruleFields(r, func(f *Field) bool { return testable(f) && f.Type == "date" })
	out["tests"] = a.testRows(r, fields, x.If)
	out["persons"] = a.ruleFields(r, func(f *Field) bool { return settable(f) && f.Ref == a.config.IdentityResource })
	actions := []Row{}
	for _, name := range slices.Sorted(maps.Keys(a.config.Actions)) {
		if d := a.config.Actions[name]; r != nil && d.Resource == r.Route && a.automatic(d) {
			actions = append(actions, Row{"name": name, "label": a.heading(d, name), "description": d.Description})
		}
	}
	out["actions"] = actions
	out["services"], out["reaches"] = a.services(), a.automating().dialing() != nil
	out["letters"], out["document"] = a.writesLetters(r), false
	if r != nil {
		_, out["document"] = a.config.Prints[r.Route]
	}
	out["sayable"] = a.sayWords(r)
	out["steps"] = a.stepRows(r, x.Of, fields, a.ruleFields(r, settable), x.Then, "")
	return out, nil
}

// sayWords lists what a text of an email or a call can name.
func (a *Engine) sayWords(r *Resource) []string {
	out := []string{}
	if r == nil {
		return out
	}
	out = append(out, "number", "title")
	if a.config.Mail != nil {
		out = append(out, slices.Sorted(maps.Keys(a.config.Mail.Records[r.Route].Words))...)
	}
	return append(out, "first name", "company", "me", "today")
}

// stepRows is how a form shows steps. at says where each one stands: 2 is the
// third step, and 2_0_1 the second one in its first branch.
func (a *Engine) stepRows(r *Resource, route string, fields, own []Row, list []automationStep, at string) []Row {
	steps := []Row{}
	for i, step := range list {
		here := fmt.Sprintf("%s%d", at, i)
		branches := []Row{}
		for n, b := range step.Branches {
			inside := fmt.Sprintf("%s_%d", here, n)
			branches = append(branches, Row{"at": inside, "n": n, "place": n + 1, "any": b.Any, "last": n == len(step.Branches)-1, "tests": a.testRows(r, fields, b.If), "steps": a.stepRows(r, route, fields, own, b.Then, inside+"_")})
		}
		otherwise := len(step.Branches) > 1 && len(step.Branches[len(step.Branches)-1].If) == 0
		send := []Row{}
		for n, p := range step.Send {
			send = append(send, Row{"n": n, "name": p.Name, "text": p.Text})
		}
		unit, side := "days", "after"
		if step.Hours > 0 {
			unit = "hours"
		}
		if step.Days <= 0 {
			side = "before"
		}
		to := own
		if step.Do == "create" {
			to = nil
			if a.automates(step.Create) {
				to = a.ruleFields(a.resource(step.Create), settable)
			}
		} else if step.Do != "set" {
			to = nil
		}
		values, rest := []Row{}, []Row{}
		for _, f := range to {
			name := f["name"].(string)
			v, given := step.Values[name]
			if !given {
				rest = append(rest, f)
				continue
			}
			text := []string{}
			if v != nil {
				text = append(text, plain(v))
			}
			in := a.chosenIn(to, name, text)
			// A value can come from the record that started the rule.
			from := []Row{}
			if target := a.resource(cmp.Or(step.Create, route)).fieldOrNil(name); r != nil && target != nil {
				for _, g := range fields {
					source := r.field(g["name"].(string))
					if step.Do == "set" && source.Name == name || source.Type != target.Type || source.Many != target.Many || source.Ref != target.Ref && !(source.Key == "id" && target.Ref == r.Route) {
						continue
					}
					from = append(from, Row{"value": "$" + source.Name, "label": source.Label, "on": in["value"] == "$"+source.Name})
				}
			}
			in["from"] = from
			values = append(values, in)
		}
		people := []Row{}
		for _, p := range a.people() {
			people = append(people, Row{"id": p.id, "name": p.name, "on": slices.Contains(step.People, p.id)})
		}
		steps = append(steps, Row{"unit": unit, "side": side, "length": max(step.Days, -step.Days, step.Hours), "time": step.Time, "at": here, "inside": at != "", "many": len(list) > 1, "branches": branches, "otherwise": otherwise, "to": step.To, "subject": step.Subject, "document": step.Document, "service": step.Service, "method": step.Method, "path": step.Path, "send": send, "event": a.eventRows(r, step.Event),
			"n": i, "place": i + 1, "do": step.Do, "field": step.Field, "action": step.Action, "create": step.Create, "text": step.Text, "people": people, "values": values, "rest": rest})
	}
	return steps
}

// testRows is how a form shows conditions.
func (a *Engine) testRows(r *Resource, fields []Row, list []automationTest) []Row {
	tests := []Row{}
	for i, t := range list {
		in, chosen, far, there := a.chosenIn(fields, t.Field, t.Values), t.Field, []Row(nil), ""
		_, f := a.tested(r, t.Field)
		if near, rest, linked := strings.Cut(t.Field, "."); linked {
			chosen, there, far = near+".", rest, a.linkedFields(r, near)
			if f != nil {
				in = a.chosenIn([]Row{a.fieldRow(f)}, t.Field, t.Values)
			}
		}
		ops := []Row{}
		if in != nil {
			names := []string{"eq", "not"}
			if isPlainText(f) {
				names = []string{"contains", "without", "eq", "not"}
			}
			if in["kind"] == "date" || in["kind"] == "number" || in["kind"] == "integer" {
				names = append(names, "gte", "lte", "gt", "lt")
			}
			if in["optional"] == true {
				names = append(names, "present", "missing")
			}
			for _, op := range names {
				words := compareWords[op]
				if in["kind"] == "date" {
					words = cmp.Or(compareDays[op], words)
				}
				ops = append(ops, Row{"value": op, "label": a.say(words), "on": op == t.Op})
			}
		}
		tests = append(tests, Row{"n": i, "field": chosen, "far": far, "there": there, "in": in, "ops": ops, "bare": t.Op == "present" || t.Op == "missing", "line": a.linesNamed(r, t.Field) != nil})
	}
	return tests
}

// chosenIn is a field of a form with the values that somebody chose for it.
func (a *Engine) chosenIn(fields []Row, name string, values []string) Row {
	at := slices.IndexFunc(fields, func(f Row) bool { return f["name"] == name })
	if at < 0 {
		return nil
	}
	out, first := maps.Clone(fields[at]), ""
	if len(values) > 0 {
		first = values[0]
	}
	choices := []Row{}
	for _, c := range out["choices"].([]Row) {
		c = maps.Clone(c)
		c["on"] = slices.Contains(values, c["value"].(string))
		choices = append(choices, c)
	}
	out["choices"], out["value"], out["values"] = choices, first, values
	if out["kind"] == "record" {
		if to := a.resource(out["to"].(string)); to != nil {
			if x := a.state.find(to.Route, parseID(first)); x != nil {
				out["value"] = a.numbered(to, x)
			}
		}
	}
	if out["type"] == "date" {
		day, days := strings.TrimPrefix(first, "$"), []Row{}
		for _, d := range [][2]string{{"today", "Today"}, {"tomorrow", "Tomorrow"}, {"in3days", "In 3 days"}, {"in7days", "In a week"}, {"in14days", "In two weeks"}, {"in30days", "In 30 days"}, {"monthEnd", "End of the month"}} {
			days = append(days, Row{"value": d[0], "label": a.say(d[1]), "on": d[0] == day})
		}
		// Another number of days than the usual ones stays what it is.
		if m := daysAhead.FindStringSubmatch(day); m != nil && !slices.ContainsFunc(days, func(d Row) bool { return d["on"] == true }) {
			days = append(days, Row{"value": day, "label": a.sayWith("In {1} days", m[1]), "on": true})
		}
		_, fixed := dated(first)
		out["days"], out["fixed"] = days, fixed || first == "pick"
	}
	return out
}

// tellApart adds where a choice belongs when several have the same name, such
// as the step To do of each team.
func (a *Engine) tellApart(f *Field, to *Resource, choices []Row) {
	seen := map[any]int{}
	for _, c := range choices {
		seen[c["label"]]++
	}
	if len(seen) == len(choices) {
		return
	}
	for _, own := range slices.Sorted(maps.Values(f.Agrees)) {
		g := to.fieldOrNil(own)
		if g == nil || g.Ref == "" {
			continue
		}
		for _, c := range choices {
			if x := a.state.find(g.Ref, num(a.state.find(to.Route, parseID(c["value"].(string)))[g.Key])); x != nil && seen[c["label"]] > 1 {
				c["label"] = fmt.Sprintf("%s · %s", c["label"], a.recordTitle(*a.resource(g.Ref), x))
			}
		}
		return
	}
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
		out = append(out, a.fieldRow(f))
	}
	return out
}

// links lists what conditions can look at through a link, such as the customer
// of an order.
func (a *Engine) links(r *Resource) []Row {
	out := []Row{}
	if r == nil {
		return out
	}
	for i := range r.Fields {
		if f := &r.Fields[i]; !f.Quiet && a.looksThrough(f) && len(a.linkedFields(r, f.Name)) > 0 {
			out = append(out, Row{"name": f.Name + ".", "label": f.Label})
		}
	}
	for _, route := range a.linesOf(r.Route) {
		if len(a.linkedFields(r, route)) > 0 {
			out = append(out, Row{"name": route + ".", "label": a.oneLine(a.resource(route))})
		}
	}
	return out
}

// oneLine is how a condition calls a line, as in "One order line".
func (a *Engine) oneLine(lines *Resource) string {
	return a.sayWith("One {1}", a.midSentence(lines.noun()))
}

// linkedFields lists the fields of the record that a link names, or of a line.
func (a *Engine) linkedFields(r *Resource, link string) []Row {
	if lines := a.linesNamed(r, link+"."); lines != nil {
		out := []Row{}
		for i := range lines.Fields {
			if f := &lines.Fields[i]; !f.Quiet && a.lineField(lines, link+"."+f.Name) != nil {
				out = append(out, Row{"name": f.Name, "label": f.Label})
			}
		}
		return out
	}
	out, l := []Row{}, r.fieldOrNil(link)
	if !a.looksThrough(l) {
		return out
	}
	to := a.resource(l.Ref)
	for i := range to.Fields {
		if f := &to.Fields[i]; !f.Quiet {
			if _, g := a.tested(r, link+"."+f.Name); g != nil {
				out = append(out, Row{"name": f.Name, "label": f.Label})
			}
		}
	}
	return out
}

// fieldRow is a field as a form offers it.
func (a *Engine) fieldRow(f *Field) Row {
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
			a.tellApart(f, to, choices)
		}
	case len(f.Enum) > 0:
		kind = "choice"
		for _, v := range f.Enum {
			choices = append(choices, Row{"value": v, "label": a.word(v)})
		}
	case f.Type == "boolean":
		kind = "choice"
		choices = []Row{{"value": "true", "label": a.say("Yes")}, {"value": "false", "label": a.say("No")}}
	}
	return Row{"name": f.Name, "label": f.Label, "kind": kind, "type": f.Type, "to": ref, "several": f.Many != "", "choices": choices, "optional": f.Optional}
}
