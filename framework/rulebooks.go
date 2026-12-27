package binnenkern

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// A Rulebook works out the lines of a document by rules that users write, such
// as the parts of a salary. Each rule is a record with a short name and a
// calculation, such as min(gross, 5000) * 0.09. It can use the values in Names,
// the other rules by their name, and Totals of them. The application follows
// the order that this takes, and refuses rules that need each other.
type Rulebook struct {
	Label string
	Rules struct {
		Resource, Code, Rule string
		// Scope is the view of rules in use. Every document has a line for each
		// one in the view Always.
		Scope  string
		Always string `json:"Always,omitempty"`
		Sort   string `json:"Sort,omitempty"`
	}
	Lines struct {
		// Resource are the lines, Link names the rule, and Amount the result.
		Resource, Link, Amount string
		// Entered is an amount a person gives. A rule reads it as entered, and
		// a line without a rule takes it as it is.
		Entered string
		// Shown keeps the rule as it was when the line was worked out.
		Shown string `json:"Shown,omitempty"`
		// Kept is a yes/no field for lines that were copied from another document
		// to correct it. Such a line follows the rule in Shown, and a document
		// with one gets no rules that came later.
		Kept string `json:"Kept,omitempty"`
		// Keeps maps other fields of the rule to fields of the line, such as its
		// kind and its short name. A line takes them while its document is open,
		// and a kept line goes by its own.
		Keeps map[string]string `json:"Keeps,omitempty"`
	}
	// Open is the view of documents that still follow their rules.
	Open string
	// Names are the values a rule can use, each a field of the document.
	Names map[string]string
	// Totals add up the results of the rules in a view, such as gross pay.
	Totals map[string]string
}

const enteredName = "entered"

func (a *Engine) checkRulebooks() error {
	for name, b := range a.config.Rulebooks {
		bad := func(what string) error { return fmt.Errorf("rulebook %s needs %s", name, what) }
		rules, lines := a.resource(b.Rules.Resource), a.resource(b.Lines.Resource)
		if !ident.MatchString(name) || rules == nil || lines == nil || b.Label == "" {
			return bad("a label, rules and lines")
		}
		doc := a.resource(a.config.Lines[b.Lines.Resource].Parent)
		if doc == nil || a.isLine(b.Rules.Resource) {
			return bad("the lines of a document")
		}
		if f := rules.field(b.Rules.Code); f == nil || f.Type != "string" || !f.Unique || f.Optional || f.protected() {
			return bad("a unique short name")
		}
		if f := rules.field(b.Rules.Rule); f == nil || f.Type != "string" || !f.Optional || f.protected() {
			return bad("an optional text for the rule")
		}
		if f := rules.field(b.Rules.Sort); b.Rules.Sort != "" && f == nil {
			return bad("a known field to sort by")
		}
		link, amount, entered := lines.field(b.Lines.Link), lines.field(b.Lines.Amount), lines.field(b.Lines.Entered)
		if link == nil || link.Ref != b.Rules.Resource || link.Optional {
			return bad("a link from each line to its rule")
		}
		if !numeric(amount) || !amount.Derived || amount.Formula != "" || !numeric(entered) || !entered.Optional || entered.Derived {
			return bad("a derived amount and an optional one that people enter")
		}
		if f := lines.field(b.Lines.Shown); b.Lines.Shown != "" && (f == nil || f.Type != "string" || !f.Derived || !f.Optional) {
			return bad("a derived text to keep the rule in")
		}
		if f := lines.field(b.Lines.Kept); b.Lines.Kept != "" && (f == nil || f.Type != "boolean" || !f.Derived || f.Formula != "" || b.Lines.Shown == "") {
			return bad("a derived yes or no for lines that keep the rule in Shown")
		}
		for _, name := range slices.Sorted(maps.Keys(b.Lines.Keeps)) {
			from, to := rules.field(name), lines.field(b.Lines.Keeps[name])
			if from == nil || to == nil || b.Lines.Kept == "" || from.Name == b.Rules.Rule || from.Type != to.Type || from.Formula != "" || to.Formula != "" || !to.Derived || from.protected() || from.Optional && !to.Optional || !slices.Equal(from.Enum, to.Enum) {
				return bad("a derived field on the line that is like " + name)
			}
		}
		views := a.config.Views[b.Rules.Resource]
		if views[b.Rules.Scope] == nil || b.Rules.Always != "" && views[b.Rules.Always] == nil || a.config.Views[doc.Route][b.Open] == nil {
			return bad("known views")
		}
		for word, field := range b.Names {
			if f := doc.field(field); !ruleName(word) || word == enteredName || b.Totals[word] != "" || !numeric(f) || f.protected() {
				return bad("a number for " + word)
			}
		}
		for word, view := range b.Totals {
			if !ruleName(word) || word == enteredName || views[view] == nil {
				return bad("a known view for " + word)
			}
		}
	}
	return nil
}

var reservedWords = []string{"min", "max", "ratio", "up", "sum", "highest", "given", "is", enteredName}

func ruleName(v string) bool {
	return ident.MatchString(v) && v == strings.ToLower(v) && !slices.Contains(reservedWords, v)
}

// ruling works out one document. It asks for results as rules need them.
type ruling struct {
	b      Rulebook
	rules  *Resource
	amount Field
	values map[string]*big.Rat
	// lines are the entries of the document by the name of their rule.
	lines map[string]*ruleLine
	total map[string]func(Row) bool
	// strict also refuses names without a line, for checking the rules.
	known map[string]bool
	// today has the lines by the name their rule has now. A line that was copied
	// uses the names of its own time, and any other line those of today.
	today map[string]*ruleLine
}
type ruleLine struct {
	rule    Row
	source  string
	entered any
	result  *big.Rat
	busy    bool
	// kept is a line that was copied. Its rule can name one that is gone.
	kept bool
}

func (a *Engine) ruling(s *State, b Rulebook) *ruling {
	t := &ruling{b: b, rules: a.resource(b.Rules.Resource), amount: *a.resource(b.Lines.Resource).field(b.Lines.Amount), values: map[string]*big.Rat{}, lines: map[string]*ruleLine{}, total: map[string]func(Row) bool{}, known: map[string]bool{}}
	for _, x := range s.all(b.Rules.Resource) {
		t.known[argString(x, t.rules.field(b.Rules.Code).Key)] = true
	}
	for word, view := range b.Totals {
		t.total[word] = a.inView(t.rules, view)
	}
	return t
}
func (t *ruling) label(line *ruleLine) string {
	if f := t.rules.byKey("name"); f != nil {
		return argString(line.rule, f.Key)
	}
	return argString(line.rule, t.rules.field(t.b.Rules.Code).Key)
}

// line gives the result of a rule, rounded to what its amount can hold.
func (t *ruling) line(line *ruleLine) (*big.Rat, error) {
	if line.result != nil {
		return line.result, nil
	}
	if line.busy {
		return nil, fmt.Errorf("%s needs its own result", t.label(line))
	}
	line.busy = true
	defer func() { line.busy = false }()
	v := decimal(line.entered)
	if line.source != "" {
		x, e := parseFormula(line.source)
		if e == nil {
			v, e = t.eval(x, line)
		}
		if e != nil {
			return nil, fmt.Errorf("%s: %w", t.label(line), e)
		}
	}
	line.result = decimal(t.amount.round(v))
	return line.result, nil
}
func (t *ruling) eval(n *formula, line *ruleLine) (*big.Rat, error) {
	switch n.op {
	case 'n':
		return n.value, nil
	case 'f':
		return t.name(n.name, line)
	case 's', 'h', 'g', 'e':
		return nil, fmt.Errorf("use amounts by their name, min(), max(), ratio() and up()")
	}
	left, e := t.eval(n.left, line)
	if e != nil {
		return nil, e
	}
	if n.op == roundUp {
		return ceil(left), nil
	}
	right, e := t.eval(n.right, line)
	if e != nil {
		return nil, e
	}
	return combine(n.op, left, right)
}
func (t *ruling) name(name string, line *ruleLine) (*big.Rat, error) {
	if name == enteredName {
		return decimal(line.entered), nil
	}
	if v := t.values[name]; v != nil {
		return v, nil
	}
	of := t.lines[name]
	if !line.kept && t.today[name] != nil {
		of = t.today[name]
	}
	if of != nil {
		return t.line(of)
	}
	if counts := t.total[name]; counts != nil {
		sum := new(big.Rat)
		for _, code := range slices.Sorted(maps.Keys(t.lines)) {
			if of := t.lines[code]; counts(of.rule) {
				v, e := t.line(of)
				if e != nil {
					return nil, e
				}
				sum.Add(sum, v)
			}
		}
		return sum, nil
	}
	if t.known[name] || t.b.Names[name] != "" || line.kept {
		return new(big.Rat), nil
	}
	return nil, fmt.Errorf("there is no amount called %s", name)
}

// combine applies one step of a calculation to two amounts.
func combine(op byte, left, right *big.Rat) (*big.Rat, error) {
	out := new(big.Rat)
	switch op {
	case '+':
		return out.Add(left, right), nil
	case '-':
		return out.Sub(left, right), nil
	case '*':
		return out.Mul(left, right), nil
	case '<', '>':
		if (left.Cmp(right) < 0) == (op == '<') {
			return left, nil
		}
		return right, nil
	}
	if right.Sign() == 0 {
		if op == ':' {
			return out, nil
		}
		return nil, fmt.Errorf("cannot divide by zero")
	}
	return out.Quo(left, right), nil
}

// proveRule refuses a rule that cannot work, before it reaches a document.
func (a *Engine) proveRule(s *State, r Resource, before, x Row) error {
	for _, b := range a.config.Rulebooks {
		if b.Rules.Resource != r.Route {
			continue
		}
		code, rule := r.field(b.Rules.Code), r.field(b.Rules.Rule)
		word := argString(x, code.Key)
		if word == "" || s.trial && word == unanswered {
			continue
		}
		if !ruleName(word) || b.Names[word] != "" || b.Totals[word] != "" {
			return fmt.Errorf("%s: use small letters, digits and _, and no name that has a meaning already", code.Label)
		}
		if was := argString(before, code.Key); was != "" && was != word {
			for _, y := range s.all(r.Route) {
				if y["id"] != x["id"] && names(argString(y, rule.Key), was) {
					return fmt.Errorf("%s uses the name %s. Change that rule first", a.recordTitle(r, y), was)
				}
			}
		}
		// Every rule in use has to have a result, and none may need itself.
		t := a.ruling(s, b)
		t.known[word] = true
		in := a.inView(&r, b.Rules.Scope)
		for _, y := range append(slices.DeleteFunc(slices.Clone(s.all(r.Route)), func(y Row) bool { return y["id"] == x["id"] }), x) {
			if in(y) || y["id"] == x["id"] {
				t.lines[argString(y, code.Key)] = &ruleLine{rule: y, entered: 1.0}
			}
		}
		for name := range b.Names {
			t.values[name] = big.NewRat(1, 1)
		}
		if e := t.sound(); e != nil {
			return e
		}
	}
	return nil
}
func names(rule, word string) bool {
	x, e := parseFormula(rule)
	found := false
	if e == nil {
		x.walk(func(n *formula) { found = found || n.op == 'f' && n.name == word })
	}
	return found
}

// sound looks at the names in all rules. A division depends on the amounts, so
// that is left to the document.
func (t *ruling) sound() error {
	state := map[string]int{}
	var visit func(code string) error
	visit = func(code string) error {
		line := t.lines[code]
		if line == nil || state[code] == 2 {
			return nil
		}
		if state[code] == 1 {
			return fmt.Errorf("%s needs its own result", t.label(line))
		}
		state[code] = 1
		src := argString(line.rule, t.rules.field(t.b.Rules.Rule).Key)
		if src != "" {
			x, e := parseFormula(src)
			if e != nil {
				return fmt.Errorf("%s: %w", t.label(line), e)
			}
			var failed error
			x.walk(func(n *formula) {
				if failed != nil {
					return
				}
				if strings.ContainsRune("shge", rune(n.op)) || n.op == equalChoice || n.op == inTime {
					failed = fmt.Errorf("%s: use amounts by their name, min(), max(), ratio() and up()", t.label(line))
				}
				if n.op != 'f' || n.name == enteredName || t.values[n.name] != nil {
					return
				}
				if counts := t.total[n.name]; counts != nil {
					for _, other := range slices.Sorted(maps.Keys(t.lines)) {
						if failed == nil && counts(t.lines[other].rule) {
							failed = visit(other)
						}
					}
					return
				}
				if !t.known[n.name] {
					failed = fmt.Errorf("%s: there is no amount called %s", t.label(line), n.name)
					return
				}
				failed = visit(n.name)
			})
			if failed != nil {
				return failed
			}
		}
		state[code] = 2
		return nil
	}
	for _, code := range slices.Sorted(maps.Keys(t.lines)) {
		if e := visit(code); e != nil {
			return e
		}
	}
	return nil
}

// workOut brings the documents of every rulebook up to date.
func (a *Engine) workOut(s *State, all bool) error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Rulebooks)) {
		b := a.config.Rulebooks[name]
		child := a.resource(b.Lines.Resource)
		doc, link := a.resource(a.config.Lines[child.Route].Parent), child.field(a.config.Lines[child.Route].Link).Key
		open := a.inView(doc, b.Open)
		ids := map[int]bool{}
		if all || s.touched == nil || len(s.touched[b.Rules.Resource]) > 0 {
			for x := range a.each(s, doc.Route) {
				ids[num(x["id"])] = true
			}
		} else {
			for id := range s.touched[doc.Route] {
				ids[id] = true
			}
			for id := range s.touched[child.Route] {
				if x := s.find(child.Route, id); x != nil {
					ids[num(x[link])] = true
				} else if x = a.state.find(child.Route, id); x != nil {
					ids[num(x[link])] = true
				}
			}
		}
		for id := range rested(a, s, a.near(s, doc.Route, slices.Sorted(maps.Keys(ids)), column{child.Route, link})) {
			if x := s.find(doc.Route, id); x != nil && open(x) {
				if e := a.workOutOne(s, b, *doc, *child, x); e != nil {
					return fmt.Errorf("%s: %w", a.recordTitle(*doc, x), e)
				}
			}
		}
	}
	return nil
}
func (a *Engine) workOutOne(s *State, b Rulebook, doc, child Resource, x Row) error {
	l, id := a.config.Lines[child.Route], num(x["id"])
	rule, amount, entered := child.field(b.Lines.Link).Key, child.field(b.Lines.Amount).Key, child.field(b.Lines.Entered).Key
	t := a.ruling(s, b)
	code := t.rules.field(b.Rules.Code).Key
	kept := func(line Row) bool { return b.Lines.Kept != "" && line[child.field(b.Lines.Kept).Key] == true }
	if b.Rules.Always != "" && !slices.ContainsFunc(a.lineRows(*s, child.Route, id), kept) {
		have, last := map[any]bool{}, 0
		for _, line := range a.lineRows(*s, child.Route, id) {
			have[line[rule]] = true
			if l.Position != "" {
				last = max(last, num(line[child.field(l.Position).Key]))
			}
		}
		for _, r := range a.rulesIn(s, b, b.Rules.Always) {
			if have[r["id"]] {
				continue
			}
			last++
			values := Row{l.Link: x["id"], b.Lines.Link: r["id"]}
			if l.Position != "" {
				values[l.Position] = float64(last)
			}
			if _, e := a.applyOperation(s, child, 0, values, false, "@lines"); e != nil {
				return e
			}
		}
	}
	for word, field := range b.Names {
		t.values[word] = decimal(s.find(doc.Route, id)[doc.field(field).Key])
	}
	rows := slices.Clone(a.lineRows(*s, child.Route, id))
	at := map[int]*ruleLine{}
	t.today = map[string]*ruleLine{}
	// Copied lines come first, because their names were there first.
	inTurn := slices.Clone(rows)
	slices.SortStableFunc(inTurn, func(x, y Row) int {
		switch {
		case kept(x) == kept(y):
			return 0
		case kept(x):
			return -1
		}
		return 1
	})
	for _, line := range inTurn {
		of := s.find(b.Rules.Resource, num(line[rule]))
		if of == nil {
			continue
		}
		now := argString(of, code)
		if kept(line) {
			// Later changes to a rule say nothing about a document that was final.
			of = maps.Clone(of)
			for name, own := range b.Lines.Keeps {
				of[t.rules.field(name).Key] = line[child.field(own).Key]
			}
		}
		word := argString(of, code)
		if t.today[now] != nil {
			return fmt.Errorf("%s is on it twice", a.recordTitle(*t.rules, of))
		}
		source := argString(of, t.rules.field(b.Rules.Rule).Key)
		if kept(line) {
			source = argString(line, child.field(b.Lines.Shown).Key)
		}
		// A rule of today can have the name that another one had then.
		word = spare(word, func(v string) bool { return t.lines[v] != nil })
		t.lines[word] = &ruleLine{rule: of, source: source, entered: line[entered], kept: kept(line)}
		t.today[now], at[num(line["id"])] = t.lines[word], t.lines[word]
	}
	for _, line := range rows {
		of := at[num(line["id"])]
		if of == nil {
			continue
		}
		v, e := t.line(of)
		if e != nil {
			return e
		}
		n, _ := v.Float64()
		if e = child.field(b.Lines.Amount).bounds(n); e != nil {
			return fmt.Errorf("%s: %w", t.label(of), e)
		}
		values := Row{amount: n}
		if b.Lines.Shown != "" {
			var shown any
			if of.source != "" {
				shown = of.source
			}
			values[child.field(b.Lines.Shown).Key] = shown
		}
		for name, own := range b.Lines.Keeps {
			values[child.field(own).Key] = of.rule[t.rules.field(name).Key]
		}
		if !slices.ContainsFunc(slices.Collect(maps.Keys(values)), func(k string) bool { return line[k] != values[k] }) {
			continue
		}
		if _, e = a.settleRow(s, child, num(line["id"]), values); e != nil {
			return e
		}
	}
	return nil
}
func (a *Engine) rulesIn(s *State, b Rulebook, view string) []Row {
	r := a.resource(b.Rules.Resource)
	in, out := a.inView(r, view), []Row{}
	for _, x := range a.narrowed(s, r.Route, view) {
		if in(x) {
			out = append(out, x)
		}
	}
	if b.Rules.Sort != "" {
		out = orderBy(out, r.field(b.Rules.Sort).Key)
	}
	return out
}

// ruleTrial works out every rule in use for amounts that somebody tries.
func (a *Engine) ruleTrial(name string, given func(string) string) (Row, error) {
	b, ok := a.config.Rulebooks[name]
	if !ok || a.resource(b.Rules.Resource) == nil {
		return nil, fmt.Errorf("unknown rulebook %s", name)
	}
	main := a.main()
	s := &main.state
	t := main.ruling(s, b)
	code := t.rules.field(b.Rules.Code).Key
	names, words, doc := []Row{}, []Row{}, main.resource(main.config.Lines[b.Lines.Resource].Parent)
	for _, word := range slices.Sorted(maps.Keys(b.Names)) {
		v, ok := new(big.Rat).SetString(strings.TrimSpace(given(word)))
		if !ok || len(given(word)) > 20 {
			v = new(big.Rat)
		}
		t.values[word] = v
		n, _ := v.Float64()
		f := doc.field(b.Names[word])
		names = append(names, Row{"name": word, "label": a.say(f.Label), "value": plain(n), "description": f.Description, "unit": f.Unit})
	}
	for _, word := range slices.Sorted(maps.Keys(b.Totals)) {
		words = append(words, Row{"name": word, "view": b.Totals[word]})
	}
	rules := main.rulesIn(s, b, b.Rules.Scope)
	for _, x := range rules {
		var entered any
		if v, ok := new(big.Rat).SetString(strings.TrimSpace(given(argString(x, code)))); ok && len(given(argString(x, code))) <= 20 {
			entered, _ = v.Float64()
		}
		t.lines[argString(x, code)] = &ruleLine{rule: x, source: argString(x, t.rules.field(b.Rules.Rule).Key), entered: entered}
	}
	lines, totals := []Row{}, []Row{}
	for _, x := range rules {
		of := t.lines[argString(x, code)]
		row := Row{"id": x["id"], "row": a.context(*a.resource(b.Rules.Resource), x, 0), "amount": 0.0, "problem": ""}
		if v, e := t.line(of); e != nil {
			row["problem"] = e.Error()
		} else {
			row["amount"], _ = v.Float64()
		}
		lines = append(lines, row)
	}
	for _, w := range words {
		if v, e := t.name(w["name"].(string), &ruleLine{}); e == nil {
			n, _ := v.Float64()
			totals = append(totals, Row{"name": w["name"], "amount": n})
		}
	}
	return Row{"label": a.say(b.Label), "names": names, "totals": totals, "lines": lines}, nil
}

// keepsRule tells whether a line keeps the rule of the document it was copied
// from, which can be one that nobody uses any more.
func (a *Engine) keepsRule(r Resource, f Field, x Row) bool {
	for _, b := range a.config.Rulebooks {
		if b.Lines.Resource == r.Route && b.Lines.Link == f.Name && b.Lines.Kept != "" && x[r.field(b.Lines.Kept).Key] == true {
			return true
		}
	}
	return false
}

// staysCopied refuses another rule on a line that was copied. What the line had
// before belongs to its own rule.
func (a *Engine) staysCopied(s *State, r Resource, f Field, before, x Row) error {
	if f.Ref == "" || before == nil || x[f.Key] == before[f.Key] || !a.keepsRule(r, f, before) {
		return nil
	}
	name := f.Label
	if to := s.find(f.Ref, num(before[f.Key])); to != nil {
		name = a.recordTitle(*a.resource(f.Ref), to)
	}
	return fmt.Errorf("%s was copied, so this line keeps it. Enter 0 there, and add a line for another one", name)
}
