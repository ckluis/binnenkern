package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Suggestion ranks records that probably belong to a record that is still
// open, such as the payment behind a line of a bank statement. It compares
// amounts, days and the words of a text, and says in plain words why.
type Suggestion struct {
	Description string `json:"Description,omitempty"`
	Resource    string
	Scope       string `json:"Scope,omitempty"`
	Amount      string
	Date        string
	Text        []string
	// Days is how far apart two records with the same amount can be.
	Days int
	From []Lead
	// Rules are written by people and say what to do with a record. Before
	// proposes what was done with an earlier one like it.
	Rules  *Following `json:"Rules,omitempty"`
	Before *Repeating `json:"Before,omitempty"`
}

// Lead is one place to look. A path such as inv_acc_fk.acc_name reads a
// linked record. Less turns the sign, because a bill is money that leaves.
type Lead struct {
	Resource string
	Scope    string `json:"Scope,omitempty"`
	Match    Row    `json:"Match,omitempty"`
	Amount   string
	Less     bool `json:"Less,omitempty"`
	Date     string
	// Codes are unique texts such as a payment reference. Names are a customer
	// or a title. Both are looked up in the text of the open record.
	Codes []string `json:"Codes,omitempty"`
	Names []string `json:"Names,omitempty"`
	// Number looks for the number of the record, such as INV-12.
	Number bool   `json:"Number,omitempty"`
	Label  string `json:"Label,omitempty"`
	// Action does the matching. Inputs are values it starts with.
	Action string `json:"Action,omitempty"`
	Inputs Row    `json:"Inputs,omitempty"`
}

// trace follows a path over any number of links.
func (a *Engine) trace(r *Resource, path string) (*Field, *Resource) {
	own, next, linked := strings.Cut(path, ".")
	f := r.fieldOrNil(own)
	if f == nil || f.protected() {
		return nil, nil
	}
	if !linked {
		return f, r
	}
	return a.trace(a.resource(f.Ref), next)
}
func (a *Engine) follow(r *Resource, x Row, path string) any {
	own, next, linked := strings.Cut(path, ".")
	f := r.fieldOrNil(own)
	if f == nil || x == nil {
		return nil
	}
	if !linked {
		return x[f.Key]
	}
	return a.follow(a.resource(f.Ref), a.state.find(f.Ref, num(x[f.Key])), next)
}
func (a *Engine) checkSuggestions() error {
	for name, s := range a.config.Suggestions {
		bad := fmt.Errorf("invalid suggestions %s", name)
		check := func(r *Resource, scope, amount, date string, texts ...string) bool {
			if r == nil || scope != "" && a.config.Views[r.Route][scope] == nil {
				return false
			}
			f, _ := a.trace(r, amount)
			d, _ := a.trace(r, date)
			for _, text := range texts {
				if t, _ := a.trace(r, text); t == nil || t.Type != "string" {
					return false
				}
			}
			return numeric(f) && !strings.Contains(amount, ".") && d != nil && d.Type == "date"
		}
		r := a.resource(s.Resource)
		if !ident.MatchString(name) || !check(r, s.Scope, s.Amount, s.Date, s.Text...) || len(s.From) == 0 || s.Days < 0 || s.Days > 366 {
			return bad
		}
		for _, c := range s.From {
			to := a.resource(c.Resource)
			if !check(to, c.Scope, c.Amount, c.Date, append(slices.Clone(c.Codes), c.Names...)...) || !to.field(c.Amount).alike(*r.field(s.Amount)) && !(to.field(c.Amount).money() && r.field(s.Amount).money()) {
				return bad
			}
			for key, value := range c.Match {
				if f := to.field(key); f == nil || f.protected() || !a.checkValue(f, value, nil, r) {
					return bad
				}
			}
			if c.Action == "" {
				continue
			}
			d, ok := a.config.Actions[c.Action]
			if !ok || d.Resource != s.Resource {
				return bad
			}
			for key, value := range c.Inputs {
				if !slices.Contains(d.Inputs, key) || !a.checkValue(a.input(d, key), value, nil, to) {
					return bad
				}
			}
		}
		if !a.checkFollowing(s) {
			return fmt.Errorf("invalid rules of suggestions %s", name)
		}
	}
	return nil
}

// words breaks a text into upper case words, so that punctuation and spacing
// do not matter.
func words(text string) []string {
	return strings.FieldsFunc(fold(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

var sameWords = regexp.MustCompile(`^(THE|AND|FOR|INC|LLC|LTD|CORP|GMBH|CO|BV|AG|SA|PLC)$`)

// named tells whether a text mentions a name. Long names are often cut short
// on a bank statement, so a distinctive first word is enough.
func named(text []string, name string) bool {
	list := slices.DeleteFunc(words(name), func(w string) bool { return len(w) < 3 || sameWords.MatchString(w) })
	if len(list) == 0 {
		return false
	}
	if len(list[0]) >= 5 && slices.Contains(text, list[0]) {
		return true
	}
	for _, w := range list {
		if !slices.Contains(text, w) {
			return false
		}
	}
	return true
}

type clue struct {
	row    Row
	amount float64
	unit   string
	day    string
	codes  []string
	names  []string
	number string
	match  Row
}

func apart(a, b string) int {
	x, e := time.Parse(time.DateOnly, a)
	y, f := time.Parse(time.DateOnly, b)
	if e != nil || f != nil {
		return math.MaxInt32
	}
	return int(math.Abs(x.Sub(y).Hours()) / 24)
}

// suggestions ranks candidates for every open record, best first. A sure one
// can be accepted without looking: the amount is the same, and either the text
// names it or no other pair fits.
func (a *Engine) suggestions(name string) map[int][]Row {
	s, ok := a.config.Suggestions[name]
	r := a.resource(s.Resource)
	if !ok || r == nil {
		return nil
	}
	var open []Row
	for _, x := range a.narrowed(&a.state, r.Route, s.Scope) {
		if a.eligible(Action{Resource: r.Route, Scope: s.Scope}, x) {
			open = append(open, x)
		}
	}
	out := map[int][]Row{}
	if len(open) == 0 {
		return out
	}
	rivals := map[[2]int]int{}
	texts := map[int][]string{}
	for _, x := range open {
		texts[num(x["id"])] = a.wordsOf(r, s, x)
	}
	for at, c := range s.From {
		to := a.resource(c.Resource)
		if to == nil || c.Action != "" && !a.permits(c.Action, true, a.policy == nil) {
			continue
		}
		d := a.config.Actions[c.Action]
		attaches := d.Attach != nil && d.Attach.Each == c.Resource
		var clues []clue
		free := ""
		if attaches {
			free = d.Attach.Link
		}
		rows := a.candidates(s, c, open, free)
		for i, y := range rows {
			if i%aheadRows == 0 {
				part := rows[i:min(i+aheadRows, len(rows))]
				for _, path := range slices.Concat([]string{c.Date}, c.Codes, c.Names) {
					a.aheadOf(to, part, path)
				}
			}
			if attaches && y[to.field(d.Attach.Link).Key] != nil || !a.eligible(Action{Resource: to.Route, Scope: c.Scope}, y) {
				continue
			}
			k := clue{row: y, day: plain(a.follow(to, y, c.Date)), match: Row{}}
			k.amount, _ = y[to.field(c.Amount).Key].(float64)
			k.unit = a.in(*to, *to.field(c.Amount), y).Unit
			if c.Less {
				k.amount = -k.amount
			}
			for _, path := range c.Codes {
				if v := strings.Join(words(plain(a.follow(to, y, path))), " "); len(v) >= 4 {
					k.codes = append(k.codes, v)
				}
			}
			for _, path := range c.Names {
				k.names = append(k.names, plain(a.follow(to, y, path)))
			}
			if c.Number {
				k.number = fmt.Sprintf("%s %d", fold(to.prefix()), num(y["id"]))
			}
			for key := range c.Match {
				k.match[key] = y[to.field(key).Key]
			}
			clues = append(clues, k)
		}
		for _, x := range open {
			id := num(x["id"])
			amount, _ := x[r.field(s.Amount).Key].(float64)
			unit := a.in(*r, *r.field(s.Amount), x).Unit
			day := plain(x[r.field(s.Date).Key])
			text := texts[id]
			line := " " + strings.Join(text, " ") + " "
			want := Row{}
			for key, value := range c.Match {
				want[key] = a.valueOf(&a.state, value, nil, record{r, x})
			}
			for _, k := range clues {
				if k.amount == 0 || amount == 0 || k.unit != unit || (k.amount > 0) != (amount > 0) {
					continue
				}
				fits := true
				for key, v := range want {
					fits = fits && k.match[key] == v
				}
				if !fits {
					continue
				}
				same, days := k.amount == amount, apart(day, k.day)
				var reasons []string
				score := 0.0
				if same {
					score += 4
					reasons = append(reasons, a.say("Same amount"))
				}
				coded := false
				for _, code := range k.codes {
					if strings.Contains(line, " "+code+" ") {
						coded = true
					}
				}
				if coded {
					reasons = append(reasons, a.say("Same reference"))
				}
				if k.number != "" && (strings.Contains(line, " "+k.number+" ") || strings.Contains(line, " "+strings.ReplaceAll(k.number, " ", "")+" ")) {
					coded = true
					reasons = append(reasons, a.sayWith("{1} is in the text", strings.ReplaceAll(k.number, " ", "-")))
				}
				if coded {
					score += 4
				}
				known := false
				for _, name := range k.names {
					if named(text, name) {
						known = true
						score += 2
						reasons = append(reasons, a.sayWith("{1} is in the text", name))
						break
					}
				}
				near := days <= s.Days
				if !(same && (near || coded || known) || coded || known && !attaches) {
					continue
				}
				switch {
				case days == 0:
					score += 1.5
					reasons = append(reasons, a.say("Same day"))
				case days == 1:
					score++
					reasons = append(reasons, a.say("1 day apart"))
				case near:
					score += 1 - float64(days)/float64(s.Days+1)
					reasons = append(reasons, a.sayWith("{1} days apart", strconv.Itoa(days)))
				}
				if same && attaches {
					rivals[[2]int{at, num(k.row["id"])}]++
				}
				row := Row{"resource": to.Route, "id": k.row["id"], "title": a.recordTitle(*to, k.row), "label": c.Label, "amount": k.amount, "unit": k.unit, "date": k.day,
					"same": same, "reasons": reasons, "score": score, "sure": false, "action": c.Action, "from": float64(at), "certain": coded && same, "attaches": attaches}
				if len(c.Inputs) > 0 {
					inputs := Row{}
					for key, value := range c.Inputs {
						inputs[key] = a.valueOf(&a.state, value, nil, record{to, k.row})
					}
					row["inputs"] = inputs
				}
				out[id] = append(out[id], row)
			}
		}
	}
	for _, list := range out {
		slices.SortStableFunc(list, func(x, y Row) int { return cmp.Compare(y["score"].(float64), x["score"].(float64)) })
		// Doubt remains while a second record or a second line fits as well.
		first := list[0]
		if first["attaches"] == true && first["same"] == true {
			alone := rivals[[2]int{num(first["from"]), num(first["id"])}] == 1
			for _, other := range list[1:] {
				if other["same"] == true && other["attaches"] == true && other["certain"] == first["certain"] {
					alone = false
					first["certain"] = false
				}
			}
			first["sure"] = alone || first["certain"] == true
		}
	}
	a.proposed(s, r, open, texts, out)
	for id, list := range out {
		for _, row := range list {
			delete(row, "certain")
			delete(row, "attaches")
			delete(row, "from")
		}
		out[id] = list[:min(len(list), 8)]
	}
	return out
}

const (
	// maxClues is how many records of a list are compared one by one.
	maxClues  = 20000
	aheadRows = 1000
)

// candidates reads the records that a lead can mean. Of a long list only those
// that match an open record are read. When these are still too many, the
// amount and the day have to fit as well.
func (a *Engine) candidates(s Suggestion, c Lead, open []Row, free string) []Row {
	r, to := a.resource(s.Resource), a.resource(c.Resource)
	v := view{a: a}
	l := v.lazily(to.Route)
	if l != nil {
		l = l.scoped(to.Route, c.Scope)
	}
	if l != nil && free != "" {
		l = l.filter(free, "missing")
	}
	for _, key := range slices.Sorted(maps.Keys(c.Match)) {
		var values []any
		for _, x := range open {
			if value := a.valueOf(&a.state, c.Match[key], nil, record{r, x}); !slices.Contains(values, value) {
				values = append(values, value)
			}
		}
		if l != nil {
			l = l.filter(key, "eq", values...)
		}
	}
	if l == nil {
		return a.narrowed(&a.state, to.Route, c.Scope)
	}
	if l.count() > maxClues {
		var amounts []any
		first, last := "9999-12-31", "0001-01-01"
		for _, x := range open {
			amount, _ := x[r.field(s.Amount).Key].(float64)
			if c.Less {
				amount = -amount
			}
			if !slices.Contains(amounts, any(amount)) {
				amounts = append(amounts, amount)
			}
			if day := plain(x[r.field(s.Date).Key]); day != "" {
				first, last = min(first, day), max(last, day)
			}
		}
		near := l.filter(c.Amount, "eq", amounts...)
		for _, end := range []struct {
			op, day string
			by      int
		}{{"gte", first, -s.Days}, {"lte", last, s.Days}} {
			if day, e := time.Parse(time.DateOnly, end.day); e == nil && near != nil {
				near = near.filter(c.Date, end.op, day.AddDate(0, 0, end.by).Format(time.DateOnly))
			}
		}
		if near != nil {
			l = near
		}
	}
	text := l.where()
	if l.count() > maxClues {
		// The newest ones are the likely ones. PostgreSQL would also walk the
		// list from its end for a few, so they are only put in order here.
		text += " ORDER BY " + l.h.id() + " DESC LIMIT " + strconv.Itoa(maxClues)
	}
	rows := l.stored(l.h.read(text, l.args...))
	inOrder(rows)
	return rows
}

// aheadOf reads the records along a path at once.
func (a *Engine) aheadOf(r *Resource, rows []Row, path string) {
	own, next, linked := strings.Cut(path, ".")
	f := r.fieldOrNil(own)
	if !linked || f == nil || a.resource(f.Ref) == nil {
		return
	}
	a.ahead(r, rows)
	var found []Row
	seen := map[int]bool{}
	for _, x := range rows {
		if id := num(x[f.Key]); id > 0 && !seen[id] {
			seen[id] = true
			if y := a.state.find(f.Ref, id); y != nil {
				found = append(found, y)
			}
		}
	}
	a.aheadOf(a.resource(f.Ref), found, next)
}

// sure is the record an action may take on its own, or zero.
func (a *Engine) sure(d Action, x Row) int {
	if d.Attach == nil || d.Attach.Suggest == "" {
		return 0
	}
	if a.root != nil && a.policy == nil {
		a = a.root
	}
	if list := a.suggested(d.Attach.Suggest)[num(x["id"])]; len(list) > 0 && list[0]["sure"] == true && a.config.Actions[argString(list[0], "action")].Attach == d.Attach {
		return num(list[0]["id"])
	}
	return 0
}

type ranking struct {
	mu   sync.Mutex
	key  string
	rows map[int][]Row
}

// suggested keeps the ranking while nothing changes, because one page asks
// for it once per row.
func (a *Engine) suggested(name string) map[int][]Row {
	key := fmt.Sprintf("%s@%d@%s", name, a.state.Revision, a.day(0))
	a.ranked.mu.Lock()
	defer a.ranked.mu.Unlock()
	if a.ranked.key != key {
		a.ranked.key, a.ranked.rows = key, a.suggestions(name)
	}
	return a.ranked.rows
}
func (v *view) suggestions(name string, id any) ([]Row, error) {
	if _, ok := v.a.config.Suggestions[name]; !ok {
		return nil, fmt.Errorf("unknown suggestions %s", name)
	}
	return v.a.suggested(name)[num(id)], nil
}

// suggestionsFor answers the API and the assistant for one record.
func (a *Engine) suggestionsFor(name string, id int, editor bool) (any, error) {
	s, ok := a.config.Suggestions[name]
	if !ok || !editor && a.policy == nil || a.resource(s.Resource) == nil {
		return nil, forbidden
	}
	x := a.state.find(s.Resource, id)
	if x == nil {
		return nil, missing
	}
	list := a.suggested(name)[id]
	if list == nil {
		list = []Row{}
	}
	return Row{"resource": s.Resource, "id": float64(id), "suggestions": list}, nil
}
