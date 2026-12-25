package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
)

// Following is a list of rules that people write themselves, such as "a line
// with service fee goes to bank fees". A rule leads to an action with inputs.
type Following struct {
	Resource string
	Scope    string `json:"Scope,omitempty"`
	// Contains names the text a rule looks for. A comma separates texts of which
	// one is enough.
	Contains string
	// Match compares fields of a rule with the open record. One that is empty in
	// the rule fits every record.
	Match Row `json:"Match,omitempty"`
	// Least and Most limit the amount, whatever its sign. Way is a choice of
	// which Less means a negative amount and any other a positive one. An empty
	// one means both.
	Least  string `json:"Least,omitempty"`
	Most   string `json:"Most,omitempty"`
	Way    string `json:"Way,omitempty"`
	Less   string `json:"Less,omitempty"`
	Label  string `json:"Label,omitempty"`
	Action string
	Inputs Row
	// Alone is a yes or no on the rule. With yes it runs as soon as records are
	// imported, without anybody looking.
	Alone string `json:"Alone,omitempty"`
}

// Repeating proposes what was done with an earlier record with the same text.
type Repeating struct {
	Scope  string `json:"Scope,omitempty"`
	Label  string `json:"Label,omitempty"`
	Action string
	// Inputs are read from the earlier record. One without them all is no example.
	Inputs Row
}

// The newest records say best what people do now.
const maxExamples = 5000

func (a *Engine) checkFollowing(s Suggestion) bool {
	r := a.resource(s.Resource)
	leads := func(name string, inputs Row, from *Resource) bool {
		d, ok := a.config.Actions[name]
		if !ok || d.Resource != s.Resource || d.Event != "" || len(d.lineRules()) != 0 || len(inputs) == 0 {
			return false
		}
		for key, value := range inputs {
			if !slices.Contains(d.Inputs, key) || !a.checkValue(a.input(d, key), value, nil, from) {
				return false
			}
		}
		return true
	}
	if b := s.Before; b != nil && (b.Scope != "" && a.config.Views[r.Route][b.Scope] == nil || !leads(b.Action, b.Inputs, r)) {
		return false
	}
	w := s.Rules
	if w == nil {
		return true
	}
	to := a.resource(w.Resource)
	if to == nil || w.Scope != "" && a.config.Views[to.Route][w.Scope] == nil || !leads(w.Action, w.Inputs, to) {
		return false
	}
	is := func(name, kind string) bool {
		f := to.fieldOrNil(name)
		return f != nil && !f.protected() && f.Type == kind
	}
	if !is(w.Contains, "string") || w.Least != "" && !is(w.Least, "number") || w.Most != "" && !is(w.Most, "number") || w.Alone != "" && !is(w.Alone, "boolean") {
		return false
	}
	if w.Way != "" && (!is(w.Way, "string") || !slices.Contains(to.field(w.Way).Enum, w.Less)) {
		return false
	}
	for key, value := range w.Match {
		if !is(key, to.kindOf(key)) || !a.checkValue(to.field(key), value, nil, r) {
			return false
		}
	}
	return true
}

func (r *Resource) kindOf(name string) string {
	if f := r.fieldOrNil(name); f != nil {
		return f.Type
	}
	return "?"
}

// steadyWords are the words of a text that come back the next time. A date or
// a number of a payment does not.
func steadyWords(text []string) string {
	var out []string
	letters := 0
	for _, w := range text {
		if !strings.ContainsFunc(w, unicode.IsDigit) {
			out = append(out, w)
			letters += len(w)
		}
	}
	if letters < 4 {
		return ""
	}
	return strings.Join(out, " ")
}

// steadyText leaves out the words with digits, for a rule that starts from
// the text of a record.
func steadyText(text string) string {
	return strings.Join(slices.DeleteFunc(strings.Fields(strings.ReplaceAll(text, ",", " ")), func(w string) bool { return strings.ContainsFunc(w, unicode.IsDigit) }), " ")
}

func (a *Engine) wordsOf(r *Resource, s Suggestion, x Row) (out []string) {
	for _, path := range s.Text {
		out = append(out, words(plain(a.follow(r, x, path)))...)
	}
	return out
}

// byRule gives each open record the best rule for it. The rule with the longest
// text goes first, then the one with more limits, then the newest.
func (a *Engine) byRule(s Suggestion, r *Resource, open []Row, texts map[int][]string) map[int]Row {
	w, out := s.Rules, map[int]Row{}
	if w == nil {
		return out
	}
	to := a.resource(w.Resource)
	if to == nil || !a.permits(w.Action, true, a.policy == nil) {
		return out
	}
	type rule struct {
		row    Row
		phrase [][2]string
	}
	var rules []rule
	for _, y := range a.narrowed(&a.state, to.Route, w.Scope) {
		if !a.eligible(Action{Resource: to.Route, Scope: w.Scope}, y) {
			continue
		}
		k := rule{row: y}
		for _, part := range strings.Split(plain(y[to.field(w.Contains).Key]), ",") {
			if v := strings.Join(words(part), " "); v != "" {
				k.phrase = append(k.phrase, [2]string{v, strings.TrimSpace(part)})
			}
		}
		if len(k.phrase) > 0 {
			rules = append(rules, k)
		}
	}
	for _, x := range open {
		id := num(x["id"])
		amount, _ := x[r.field(s.Amount).Key].(float64)
		line := " " + strings.Join(texts[id], " ") + " "
		var best rule
		var rank [3]int
		found := ""
		for _, k := range rules {
			long, limits, text := 0, 0, ""
			for _, v := range k.phrase {
				if len(v[0]) > long && strings.Contains(line, " "+v[0]+" ") {
					long, text = len(v[0]), v[1]
				}
			}
			if long == 0 {
				continue
			}
			fits := true
			limit := func(name string, test func(any) bool) {
				if name == "" {
					return
				}
				if v := k.row[to.field(name).Key]; v != nil && v != "" {
					limits++
					fits = fits && test(v)
				}
			}
			for key, value := range w.Match {
				limit(key, func(v any) bool { return v == a.valueOf(&a.state, value, nil, record{r, x}) })
			}
			limit(w.Least, func(v any) bool { return math.Abs(amount) >= v.(float64) })
			limit(w.Most, func(v any) bool { return math.Abs(amount) <= v.(float64) })
			limit(w.Way, func(v any) bool { return (amount < 0) == (v == w.Less) })
			this := [3]int{long, limits, num(k.row["id"])}
			if fits && slices.Compare(this[:], rank[:]) > 0 {
				best, rank, found = k, this, text
			}
		}
		if found == "" {
			continue
		}
		inputs := Row{}
		for key, value := range w.Inputs {
			inputs[key] = a.valueOf(&a.state, value, nil, record{to, best.row})
		}
		row := a.ownLead(s, r, x, w.Action, inputs, w.Label, a.sayWith("{1} is in the text", found))
		row["resource"], row["id"], row["title"], row["rule"] = to.Route, best.row["id"], a.recordTitle(*to, best.row), true
		if w.Alone != "" {
			row["alone"] = best.row[to.field(w.Alone).Key] == true
		}
		out[id] = row
	}
	return out
}

// ownLead is a proposal to do something with a record itself.
func (a *Engine) ownLead(s Suggestion, r *Resource, x Row, action string, inputs Row, label, reason string) Row {
	amount, _ := x[r.field(s.Amount).Key].(float64)
	return Row{"label": label, "amount": amount, "unit": a.in(*r, *r.field(s.Amount), x).Unit, "date": plain(x[r.field(s.Date).Key]),
		"same": true, "reasons": []string{reason}, "sure": false, "action": action, "inputs": inputs, "leads": true}
}

// byExample proposes for each open record what was done with the newest earlier
// one that has the same words and goes the same way.
func (a *Engine) byExample(s Suggestion, r *Resource, open []Row, texts map[int][]string) map[int]Row {
	b, out := s.Before, map[int]Row{}
	if b == nil || !a.permits(b.Action, true, a.policy == nil) {
		return out
	}
	kind := func(x Row, text []string) string {
		amount, _ := x[r.field(s.Amount).Key].(float64)
		if v := steadyWords(text); v != "" && amount != 0 {
			return fmt.Sprint(amount > 0, v)
		}
		return ""
	}
	wanted := map[string]Row{}
	for _, x := range open {
		if k := kind(x, texts[num(x["id"])]); k != "" {
			wanted[k] = nil
		}
	}
	if len(wanted) == 0 {
		return out
	}
	var rows []Row
	v := view{a: a}
	if l := v.lazily(r.Route); l != nil {
		if l = l.scoped(r.Route, b.Scope); l != nil {
			rows = l.newest(maxExamples)
		}
	}
	if rows == nil {
		rows = a.narrowed(&a.state, r.Route, b.Scope)
		rows = rows[max(0, len(rows)-maxExamples):]
	}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(x, y Row) int { return cmp.Compare(num(y["id"]), num(x["id"])) })
	for _, y := range rows {
		if !a.eligible(Action{Resource: r.Route, Scope: b.Scope}, y) {
			continue
		}
		k := kind(y, a.wordsOf(r, s, y))
		if known, asked := wanted[k]; !asked || known != nil {
			continue
		}
		inputs := Row{}
		for key, value := range b.Inputs {
			inputs[key] = a.valueOf(&a.state, value, nil, record{r, y})
		}
		if !slices.ContainsFunc(slices.Collect(maps.Values(inputs)), func(v any) bool { return v == nil || v == "" }) {
			wanted[k] = Row{"id": y["id"], "title": a.recordTitle(*r, y), "inputs": inputs, "day": plain(y[r.field(s.Date).Key])}
		}
	}
	for _, x := range open {
		y := wanted[kind(x, texts[num(x["id"])])]
		if y == nil || y["id"] == x["id"] {
			continue
		}
		row := a.ownLead(s, r, x, b.Action, maps.Clone(y["inputs"].(Row)), b.Label, a.sayWith("Done like this for {1}", y["title"].(string)))
		row["resource"], row["id"], row["title"], row["date"] = r.Route, y["id"], y["title"], y["day"]
		out[num(x["id"])] = row
	}
	return out
}

// proposed puts what a rule or an example says among the records that fit. A
// record with the same amount goes first, because the books may have it.
func (a *Engine) proposed(s Suggestion, r *Resource, open []Row, texts map[int][]string, out map[int][]Row) {
	rules, before := a.byRule(s, r, open, texts), a.byExample(s, r, open, texts)
	for _, x := range open {
		id := num(x["id"])
		row := rules[id]
		if row == nil {
			row = before[id]
		}
		if row == nil {
			continue
		}
		list := out[id]
		at := 0
		for i, other := range list {
			if other["same"] == true || other["certain"] == true {
				at = i + 1
			}
		}
		row["sure"] = at == 0 && row["rule"] == true
		out[id] = slices.Insert(list, at, row)
	}
}

// followed lists the open records that a rule decides on.
func (v *view) followed(name string, rows any) ([]Row, error) {
	s, ok := v.a.config.Suggestions[name]
	r := v.a.resource(s.Resource)
	if !ok || r == nil {
		return nil, fmt.Errorf("unknown suggestions %s", name)
	}
	out := []Row{}
	all := v.a.suggested(name)
	for _, x := range rowsOf(rows) {
		if list := all[num(x[r.prefix()+"_id"])]; len(list) > 0 && list[0]["rule"] == true && list[0]["sure"] == true {
			out = append(out, x)
		}
	}
	return out, nil
}

// followRules does what the rules say with each of these records. Each is a
// decision of its own, with the rights of the caller, so one that is refused
// stays open and the others go on.
func (a *Engine) followRules(name string, rows any, alone, editor bool) (Row, error) {
	s, ok := a.config.Suggestions[name]
	if !ok || s.Rules == nil || a.resource(s.Resource) == nil || a.resource(s.Rules.Resource) == nil || !a.permits(s.Rules.Action, true, editor) {
		return nil, forbidden
	}
	d := a.config.Actions[s.Rules.Action]
	all := a.suggested(name)
	done, failed, e := a.eachOne(s.Resource, rows, func(b *Engine, r *Resource, x Row) (string, error) {
		list := all[num(x["id"])]
		if len(list) == 0 || list[0]["rule"] != true || list[0]["sure"] != true || alone && list[0]["alone"] != true {
			return "No rule decides on this one.", nil
		}
		return b.doOne(s.Rules.Action, d, r, x, list[0]["inputs"].(Row), editor), nil
	})
	if e != nil {
		return nil, e
	}
	return Row{"done": done, "failed": failed}, nil
}

// afterImport lets the rules that work alone take the new records. It tells
// how many they did. The records are saved already, so nothing here stops them.
func (a *Engine) afterImport(route string, made []int) int {
	b := a
	if a.root != nil {
		b = a.root.as(a.actor)
	}
	count := 0
	for _, name := range slices.Sorted(maps.Keys(a.config.Suggestions)) {
		s := a.config.Suggestions[name]
		if s.Resource != route || s.Rules == nil || s.Rules.Alone == "" || b.resource(s.Rules.Resource) == nil {
			continue
		}
		all := b.suggested(name)
		var rows []any
		for _, id := range made {
			if list := all[id]; len(list) > 0 && list[0]["alone"] == true && list[0]["sure"] == true {
				rows = append(rows, map[string]any{"id": float64(id), "version": b.state.find(route, id)["version"]})
			}
		}
		for part := range slices.Chunk(rows, maxBatch) {
			if out, e := b.followRules(name, part, true, b.policy == nil); e == nil {
				count += len(out["done"].([]Row))
			}
			if a.root != nil {
				b = a.root.as(a.actor)
			}
		}
	}
	return count
}
