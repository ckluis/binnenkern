package binnenkern

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// A formula is arithmetic over fields of one record, plus sum() and highest()
// over records that reference it, also those below it in one of the Trees, which
// can add up their own totals. Both can name a view, such as
// sum(sol_remaining, needed), and then count the records in it only. min(),
// max() and ratio() take two amounts, and a yes/no field counts as 1 or 0.
// given(field) is 1 when a field has a value, and is(field, Value) when a
// choice is that one. same(a, b) is 1 when two choices are equal, and by(a, b)
// when both days are there and the first is not later than the second. It holds
// no conditions and no side effects, so the catalog can publish it and every
// surface shows the same amount.
type formula struct {
	op          byte // n number, f field, s sum, h highest, < min, > max, : ratio, ^ up, g given, e is, = same, d by, or one of + - * /
	value       *big.Rat
	name        string
	view        string
	left, right *formula
}

var formulas sync.Map

func parseFormula(src string) (*formula, error) {
	if v, ok := formulas.Load(src); ok {
		return v.(*formula), nil
	}
	p := &formulaParser{src: src}
	x, e := p.sum(0)
	if e == nil && p.peek() != 0 {
		e = fmt.Errorf("unexpected %q", p.src[p.at:])
	}
	if e != nil {
		return nil, fmt.Errorf("invalid formula %q: %w", src, e)
	}
	formulas.Store(src, x)
	return x, nil
}

// up rounds an amount to the next whole number.
const roundUp = '^'

// equalChoice compares two fields with a choice, such as two currencies, or two
// links to the same list.
const equalChoice = '='

// inTime compares two days.
const inTime = 'd'

var pairs = map[string]byte{"min": '<', "max": '>', "ratio": ':'}

// These read a field of the records that refer to this one.
var overs = map[string]byte{"sum": 's', "highest": 'h'}

func (x *formula) over() bool { return x.op == 's' || x.op == 'h' }

type formulaParser struct {
	src string
	at  int
}

func (p *formulaParser) peek() byte {
	for p.at < len(p.src) && p.src[p.at] == ' ' {
		p.at++
	}
	if p.at == len(p.src) {
		return 0
	}
	return p.src[p.at]
}
func (p *formulaParser) chain(depth int, ops string, next func(int) (*formula, error)) (*formula, error) {
	x, e := next(depth)
	for e == nil {
		c := p.peek()
		if c == 0 || !strings.ContainsRune(ops, rune(c)) {
			return x, nil
		}
		p.at++
		var y *formula
		if y, e = next(depth); e == nil {
			x = &formula{op: c, left: x, right: y}
		}
	}
	return nil, e
}
func (p *formulaParser) sum(depth int) (*formula, error)     { return p.chain(depth, "+-", p.product) }
func (p *formulaParser) product(depth int) (*formula, error) { return p.chain(depth, "*/", p.term) }
func (p *formulaParser) term(depth int) (*formula, error) {
	if depth > 20 {
		return nil, fmt.Errorf("nested too deeply")
	}
	c := p.peek()
	if c == '(' {
		p.at++
		x, e := p.sum(depth + 1)
		if e == nil && p.peek() != ')' {
			e = fmt.Errorf("missing )")
		}
		p.at++
		return x, e
	}
	start := p.at
	for p.at < len(p.src) && strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.", rune(p.src[p.at])) {
		p.at++
	}
	word := p.src[start:p.at]
	if word == "" {
		return nil, fmt.Errorf("expected a field, number or sum()")
	}
	if word[0] >= '0' && word[0] <= '9' {
		n, ok := new(big.Rat).SetString(word)
		if !ok || len(word) > 20 {
			return nil, fmt.Errorf("invalid number %s", word)
		}
		return &formula{op: 'n', value: n}, nil
	}
	if op := overs[word]; op != 0 && p.peek() == '(' {
		p.at++
		x, e := p.term(depth + 1)
		out := &formula{op: op}
		if e == nil && x.op == 'f' && p.peek() == ',' {
			p.at++
			var view *formula
			if view, e = p.term(depth + 1); e == nil && view.op == 'f' {
				out.view = view.name
			} else {
				x = &formula{}
			}
		}
		if e == nil && (x.op != 'f' || p.peek() != ')') {
			e = fmt.Errorf("%s takes one field, and a view if you like", word)
		}
		if e != nil {
			return nil, e
		}
		p.at++
		out.name = x.name
		return out, nil
	}
	if (word == "given" || word == "is" || word == "same" || word == "by") && p.peek() == '(' {
		inner, _, closed := strings.Cut(p.src[p.at+1:], ")")
		name, value, two := strings.Cut(inner, ",")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !closed || !ident.MatchString(name) || two == (word == "given") || (word == "same" || word == "by") && !ident.MatchString(value) || two && value == "" {
			return nil, fmt.Errorf("write given(field), is(field, Value), same(field, field) or by(day, day)")
		}
		p.at += len(inner) + 2
		if word == "by" {
			return &formula{op: inTime, name: name, view: value}, nil
		}
		if word == "same" {
			return &formula{op: equalChoice, name: name, view: value}, nil
		}
		if two {
			return &formula{op: 'e', name: name, view: value}, nil
		}
		return &formula{op: 'g', name: name}, nil
	}
	if word == "up" && p.peek() == '(' {
		p.at++
		x, e := p.sum(depth + 1)
		if e == nil && p.peek() != ')' {
			e = fmt.Errorf("up takes one amount")
		}
		p.at++
		return &formula{op: roundUp, left: x}, e
	}
	if op := pairs[word]; op != 0 && p.peek() == '(' {
		p.at++
		x := &formula{op: op}
		var e error
		if x.left, e = p.sum(depth + 1); e == nil && p.peek() != ',' {
			e = fmt.Errorf("%s takes two amounts", word)
		}
		if e != nil {
			return nil, e
		}
		p.at++
		if x.right, e = p.sum(depth + 1); e == nil && p.peek() != ')' {
			e = fmt.Errorf("%s takes two amounts", word)
		}
		p.at++
		return x, e
	}
	return &formula{op: 'f', name: word}, nil
}
func (x *formula) walk(visit func(*formula)) {
	if x != nil {
		visit(x)
		x.left.walk(visit)
		x.right.walk(visit)
	}
}

func decimal(v any) *big.Rat {
	if v == true {
		return big.NewRat(1, 1)
	}
	n, _ := v.(float64)
	// Whole numbers and amounts with up to six places are exact without a
	// detour through text: below 15 digits a decimal and its float name each other.
	if n > -1e9 && n < 1e9 {
		if whole := int64(n); float64(whole) == n {
			return big.NewRat(whole, 1)
		}
		for _, unit := range [2]int64{100, 1000000} {
			if units := math.Round(n * float64(unit)); units/float64(unit) == n {
				return big.NewRat(int64(units), unit)
			}
		}
	}
	r, _ := new(big.Rat).SetString(strconv.FormatFloat(n, 'f', -1, 64))
	return r
}

// A result is rounded once, half away from zero, to what its field can hold.
func (f Field) round(v *big.Rat) float64 {
	places := 6
	if f.Type == "integer" {
		places = 0
	} else if isMoney(f.Unit) {
		places = moneyScale(f.Unit)
	}
	if v.IsInt() && v.Num().IsInt64() {
		if n := v.Num().Int64(); n > -1<<53 && n < 1<<53 {
			return float64(n)
		}
	}
	n, _ := strconv.ParseFloat(v.FloatString(places), 64)
	return n
}

// summed finds the child field a sum() reads and the reference that ties the
// child to its parent. Of several references, the one without a role in its
// name counts, such as prd_sup_fk next to prd_sup_work_fk, and never one that a
// company added.
func (a *Engine) summed(parent, name string) (*Resource, *Field, *Field) {
	to := a.resource(parent)
	for i := range a.model {
		r := &a.model[i]
		f := r.field(name)
		if f == nil {
			continue
		}
		links := a.linksInto(r, parent)
		if len(links) == 0 {
			continue
		}
		for _, link := range links {
			if len(links) == 1 || to != nil && link.Name == r.prefix()+"_"+to.prefix()+"_fk" {
				return r, f, link
			}
		}
		return nil, nil, nil
	}
	return nil, nil, nil
}
func numeric(f *Field) bool {
	return f != nil && (f.Type == "number" || f.Type == "integer") && f.Ref == ""
}

func (a *Engine) checkFormulas() error {
	needs := map[string][]string{}
	// A total over the records below in a tree ends at the last level, so it may
	// read itself there.
	down := func(r *Resource, n *formula) bool {
		if !n.over() {
			return false
		}
		child, _, link := a.summed(r.Route, n.name)
		return child != nil && child.Route == r.Route && link.Name == a.config.Trees[r.Route].Parent
	}
	for i := range a.model {
		r := &a.model[i]
		for j := range r.Fields {
			f := &r.Fields[j]
			for at, from := range f.sources() {
				link, key, ok := strings.Cut(from, ".")
				via := r.field(link)
				if !ok || via == nil || via.Ref == "" || f.Managed || f.Formula != "" || f.protected() {
					return fmt.Errorf("invalid source %q for %s", from, f.Name)
				}
				src := a.resource(via.Ref).field(key)
				if src == nil || src.protected() || src.Type != f.Type || (src.Ref != f.Ref && !(src.Key == "id" && r.field(link).Ref == f.Ref)) || !r.copies(f, src, a.config.AccountingCurrency, at == len(f.sources())-1) {
					return fmt.Errorf("invalid source %q for %s", from, f.Name)
				}
				if times, by := f.factors(from); times+by != "" && (f.Type != "number" || !r.scalable(times, by) || slices.ContainsFunc(f.scales(), func(name string) bool {
					return slices.IndexFunc(r.Fields, func(g Field) bool { return g.Name == name }) > j
				})) {
					return fmt.Errorf("%s cannot be multiplied by %s. Use a number that comes before it", f.Name, times+by)
				}
			}
			if f.Join != "" && (f.Type != "string" || f.From == "" || f.Enum != nil || f.Ref != "") || f.Once && (f.From == "" || f.Derived) {
				return fmt.Errorf("invalid source for %s", f.Name)
			}
			if f.None != "" {
				link, key, _ := strings.Cut(f.None, ".")
				words := r.field(link)
				if key != "" && words != nil {
					words = a.resource(words.Ref).fieldOrNil(key)
				}
				if f.Ref == "" || !f.Optional || f.Derived || len(f.Agrees) == 0 || words == nil || words.Type != "string" || words.protected() || words.Private {
					return fmt.Errorf("%s cannot name its empty choice with %s", f.Name, f.None)
				}
			}
			if f.Default != nil && (f.Managed || f.Formula != "" || f.Ref != "" && f.Type != "integer" || !relativeDay(*f, f.Default) && !a.isMe(*f) && !isNow(*f, f.Default) && !isCode(*f, f.Default) && !f.check(f.Default)) {
				return fmt.Errorf("invalid default for %s", f.Name)
			}
			if f.Finally && (f.Formula == "" || f.Minimum == nil && f.Maximum == nil) {
				return fmt.Errorf("%s has no calculated limit to judge at the end", f.Name)
			}
			if f.Yields != "" {
				if to := r.fieldOrNil(f.Yields); to == nil || to.Formula == "" || to.Unit != f.Unit || to.CurrencyField != f.CurrencyField || !numeric(f) || f.Formula != "" || f.Managed || f.Derived || f.protected() || slices.Contains(formulaNames(to.Formula), f.Name) {
					return fmt.Errorf("%s cannot yield to %s", f.Name, f.Yields)
				}
			}
			if f.Formula == "" {
				continue
			}
			x, e := parseFormula(f.Formula)
			if e != nil {
				return fmt.Errorf("%s: %w", f.Name, e)
			}
			if !numeric(f) || f.Key == "id" || f.Key == "version" || f.Unique {
				return fmt.Errorf("%s cannot be calculated", f.Name)
			}
			// Companies can share these definitions, and another one may read them
			// now.
			if !f.Managed {
				f.Managed = true
			}
			x.walk(func(n *formula) {
				var src *Field
				switch n.op {
				case 'f':
					src = r.field(n.name)
				case 's', 'h':
					_, src, _ = a.summed(r.Route, n.name)
				case equalChoice:
					for _, name := range []string{n.name, n.view} {
						if src = r.field(name); src == nil || src.protected() || len(src.Enum) == 0 && src.Ref == "" {
							e = fmt.Errorf("%s cannot look at %s", f.Name, name)
							return
						}
					}
					if one, two := r.field(n.name), r.field(n.view); one.Ref != two.Ref {
						e = fmt.Errorf("%s compares %s with %s, which are not alike", f.Name, n.name, n.view)
					}
					return
				case inTime:
					for _, name := range []string{n.name, n.view} {
						if src = r.field(name); src == nil || src.protected() || src.Type != "date" {
							e = fmt.Errorf("%s cannot compare the day in %s", f.Name, name)
						}
					}
					return
				case 'g', 'e':
					src = r.field(n.name)
					if src == nil || src.protected() || src.Formula != "" || n.op == 'e' && !slices.Contains(src.Enum, n.view) {
						e = fmt.Errorf("%s cannot look at %s", f.Name, n.name)
					}
					return
				default:
					return
				}
				if !numeric(src) && (n.op != 'f' || src == nil || src.Type != "boolean") || src.protected() {
					e = fmt.Errorf("%s cannot use %s", f.Name, n.name)
					return
				}
				if !down(r, n) {
					needs[f.Name] = append(needs[f.Name], n.name)
				}
				if n.view == "" {
					return
				}
				child, _, _ := a.summed(r.Route, n.name)
				rules := a.config.Views[child.Route][n.view]
				if rules == nil {
					e = fmt.Errorf("%s names unknown view %s of %s", f.Name, n.view, child.Route)
				}
				for _, rule := range rules {
					own := child.field(rule.Field)
					// A day would change the total without a change to a record.
					if own == nil || own.protected() || slices.ContainsFunc(rule.Values, func(v string) bool { return a.resolveDay(v) != v }) {
						e = fmt.Errorf("%s cannot total view %s. It has to depend on stored fields of %s alone", f.Name, n.view, child.Route)
						return
					}
					if !down(r, n) {
						needs[f.Name] = append(needs[f.Name], own.Name)
					}
				}
			})
			if e == nil {
				e = a.checkMoney(r, f, x)
			}
			if e != nil {
				return e
			}
		}
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(k string) error {
		if state[k] == 1 {
			return fmt.Errorf("%s depends on itself", k)
		}
		if state[k] == 2 {
			return nil
		}
		state[k] = 1
		for _, next := range needs[k] {
			if e := visit(next); e != nil {
				return e
			}
		}
		state[k] = 2
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(needs)) {
		if e := visit(k); e != nil {
			return e
		}
	}
	return nil
}

// Views name days around today: in30days, or last14days for the first of them.
var (
	daysAhead = regexp.MustCompile(`^in([1-9][0-9]{0,2})days$`)
	daysBack  = regexp.MustCompile(`^last([1-9][0-9]{0,2})days$`)
)

// isRelativeDay accepts $today, $tomorrow, the ends of this and the last month,
// and up to $in999days.
func isRelativeDay(v string) bool {
	return slices.Contains([]string{"$today", "$tomorrow", "$monthStart", "$monthEnd", "$lastMonthEnd", "$lastYearStart", "$lastYearEnd"}, v) || strings.HasPrefix(v, "$") && daysAhead.MatchString(v[1:])
}

func relativeDay(f Field, v any) bool {
	return f.Type == "date" && isRelativeDay(fmt.Sprint(v))
}

// inView tests a stored record against a view that depends on its own fields.
// Without a view every record counts, and there is no test.
func (a *Engine) inView(r *Resource, view string) func(Row) bool {
	if view == "" {
		return nil
	}
	type test struct {
		key  string
		rule Condition
	}
	var tests []test
	for _, rule := range a.config.Views[r.Route][view] {
		tests = append(tests, test{r.field(rule.Field).Key, rule})
	}
	return func(x Row) bool {
		for _, t := range tests {
			if !t.rule.holds(x[t.key]) {
				return false
			}
		}
		return true
	}
}

// calculate refreshes every formula on one record and reports a change.
func (a *Engine) calculate(s *State, r Resource, x Row) (bool, error) {
	done := map[string]*big.Rat{}
	var field func(*Field) (*big.Rat, error)
	var eval func(*formula) (*big.Rat, error)
	eval = func(n *formula) (*big.Rat, error) {
		switch n.op {
		case 'n':
			return n.value, nil
		case equalChoice:
			one, two := r.field(n.name), r.field(n.view)
			if one == nil || two == nil {
				return nil, fmt.Errorf("unknown field %s", n.name)
			}
			if one.isCode() && two.isCode() && a.currencyOf(r, one.Name, x) == a.currencyOf(r, two.Name, x) || x[one.Key] == x[two.Key] {
				return big.NewRat(1, 1), nil
			}
			return new(big.Rat), nil
		case inTime:
			one, two := r.field(n.name), r.field(n.view)
			if one == nil || two == nil {
				return nil, fmt.Errorf("unknown field %s", n.name)
			}
			// Days are written year first, so the text sorts like the calendar.
			day, _ := x[one.Key].(string)
			last, _ := x[two.Key].(string)
			if day != "" && last != "" && day <= last {
				return big.NewRat(1, 1), nil
			}
			return new(big.Rat), nil
		case 'g', 'e':
			f := r.field(n.name)
			if f == nil {
				return nil, fmt.Errorf("unknown field %s", n.name)
			}
			v := x[f.Key]
			if v == nil && n.op == 'e' && f.isCode() {
				v = a.config.AccountingCurrency
			}
			if n.op == 'g' && (present(v) || v == 0.0) || n.op == 'e' && v == n.view {
				return big.NewRat(1, 1), nil
			}
			return new(big.Rat), nil
		case 'f':
			return field(r.field(n.name))
		case 's':
			child, f, link := a.summed(r.Route, n.name)
			return s.sum(total{column{child.Route, f.Key}, link.Key, num(x["id"]), n.view}, a.inView(child, n.view)), nil
		case 'h':
			child, f, link := a.summed(r.Route, n.name)
			var out *big.Rat
			counts := a.inView(child, n.view)
			for _, row := range s.where(child.Route, link.Key, float64(num(x["id"]))) {
				if v := decimal(row[f.Key]); (counts == nil || counts(row)) && (out == nil || v.Cmp(out) > 0) {
					out = v
				}
			}
			if out == nil {
				out = new(big.Rat)
			}
			return out, nil
		}
		left, e := eval(n.left)
		if e != nil {
			return nil, e
		}
		if n.op == roundUp {
			return ceil(left), nil
		}
		right, e := eval(n.right)
		if e != nil {
			return nil, e
		}
		return combine(n.op, left, right)
	}
	field = func(f *Field) (*big.Rat, error) {
		if f.Yields != "" {
			if v, e := field(r.field(f.Yields)); e != nil || v.Sign() != 0 {
				return v, e
			}
		}
		if f.Formula == "" {
			return decimal(x[f.Key]), nil
		}
		if v := done[f.Name]; v != nil {
			return v, nil
		}
		n, e := parseFormula(f.Formula)
		if e != nil {
			return nil, e
		}
		v, e := eval(n)
		if e != nil {
			return nil, fmt.Errorf("%s: %w", f.Label, e)
		}
		done[f.Name] = decimal(a.in(r, *f, x).round(v))
		return done[f.Name], nil
	}
	changed := false
	for i := range r.Fields {
		f := &r.Fields[i]
		if f.Yields != "" {
			if v, e := field(r.field(f.Yields)); e == nil && v.Sign() == 0 {
				continue
			}
		} else if f.Formula == "" {
			continue
		}
		v, e := field(f)
		if f.Own != nil && (e != nil || !f.check(rounded(v))) {
			// A calculation of an administrator stays empty when it does not work
			// out. It never holds up a record.
			if x[f.Key] != nil {
				delete(x, f.Key)
				changed = true
			}
			continue
		}
		if e != nil {
			return changed, e
		}
		n, _ := v.Float64()
		if e := f.bounds(n); e != nil && !f.settles(n) {
			return changed, e
		}
		if x[f.Key] != n {
			x[f.Key] = n
			changed = true
		}
	}
	return changed, nil
}

// formulaNames lists the fields of the record itself that a formula reads.
func formulaNames(src string) []string {
	var names []string
	if x, e := parseFormula(src); e == nil {
		x.walk(func(n *formula) {
			if n.op == 'f' {
				names = append(names, n.name)
			}
		})
	}
	return names
}

func rounded(v *big.Rat) float64 { n, _ := v.Float64(); return n }

// bounds explains why a calculated value is refused.
func (f Field) bounds(n float64) error {
	if f.check(n) {
		return nil
	}
	if f.Refusal != "" {
		return errors.New(f.Refusal)
	}
	if n < 0 {
		return fmt.Errorf("%s cannot go below zero", f.Label)
	}
	if f.Minimum != nil && n < *f.Minimum {
		return fmt.Errorf("%s is %s and has to be at least %s", f.Label, plain(n), plain(*f.Minimum))
	}
	if f.Maximum != nil && n > *f.Maximum {
		return fmt.Errorf("%s is %s and cannot be more than %s", f.Label, plain(n), plain(*f.Maximum))
	}
	return fmt.Errorf("invalid %s", f.Name)
}

// settles reports whether the limits wait until all lines are in. A total
// that has to reach something is short while its lines are being written.
func (f Field) settles(n float64) bool {
	return f.Finally || f.Minimum != nil && *f.Minimum > 0 && n >= 0
}

// carry recalculates the records whose totals include this one. Each touched
// record gets one new version per commit, so an old form cannot overwrite it.
func (a *Engine) carry(s *State, r Resource, before, after Row) error {
	if s.held != nil {
		s.held = append(s.held, change{r, before, after})
		return nil
	}
	for i := range a.model {
		var link *Field
		for j := range a.model[i].Fields {
			f := &a.model[i].Fields[j]
			if f.Formula == "" {
				continue
			}
			n, e := parseFormula(f.Formula)
			if e != nil {
				return e
			}
			n.walk(func(n *formula) {
				if n.over() && r.field(n.name) != nil {
					_, _, link = a.summed(a.model[i].Route, n.name)
				}
			})
		}
		if link == nil || s.draft != "" && s.draft != a.model[i].Route {
			continue
		}
		parent := a.model[i]
		targets := []any{before[link.Key]}
		if after[link.Key] != before[link.Key] {
			targets = append(targets, after[link.Key])
		}
		for _, id := range targets {
			x := s.find(parent.Route, num(id))
			if x == nil {
				continue
			}
			old := x
			next := maps.Clone(x)
			changed, e := a.calculate(s, parent, next)
			if e != nil {
				return a.refusing(parent, x, e)
			}
			if changed {
				old = maps.Clone(old)
				x = s.edit(parent.Route, num(id))
				become(x, next)
				a.touch(parent, x)
				if e = a.carry(s, parent, old, x); e != nil {
					return e
				}
				if e = a.keepUp(s, parent, old, x); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// become gives a record the values of another one. A calculation that no longer
// works out is not in there, and leaves this record too.
func become(x, next Row) {
	maps.DeleteFunc(x, func(key string, _ any) bool { _, stays := next[key]; return !stays })
	maps.Copy(x, next)
}

// touch raises the version unless this commit already did.
func (a *Engine) touch(r Resource, x Row) {
	if old := a.state.find(r.Route, num(x["id"])); old != nil && old["version"] == x["version"] {
		x["version"] = float64(num(x["version"]) + 1)
	}
}

// Seed files leave calculated fields out. Children settle before the parents
// that total them because a pass repeats until nothing changes.
func (a *Engine) calculateAll(s *State) error {
	return a.inOrder(s, func(r *Resource, x Row) (bool, error) {
		trailed := a.trail(s, r, x)
		moved, e := a.calculate(s, *r, x)
		return moved || trailed, e
	})
}

// trail brings the values of a record up to date that follow a calculated one.
func (a *Engine) trail(s *State, r *Resource, x Row) bool {
	moved := false
	for _, f := range r.Fields {
		if a.followsTotal(r, f) == nil {
			continue
		}
		if v := a.trailing(s, *r, f, x); v != x[f.Key] {
			moved = true
			if v == nil {
				delete(x, f.Key)
			} else {
				x[f.Key] = v
			}
		}
	}
	return moved
}

// followsTotal gives the resource whose calculated value a field follows.
func (a *Engine) followsTotal(r *Resource, f Field) *Resource {
	link, key, ok := strings.Cut(f.Follows, ".")
	if !ok {
		return nil
	}
	to := a.resource(f.linked(r, link))
	if src := to.fieldOrNil(key); src == nil || src.Formula == "" {
		return nil
	}
	return to
}

// trailing reads the value that a field follows, or nothing outside its view.
func (a *Engine) trailing(s *State, r Resource, f Field, x Row) any {
	if f.While != "" && !a.inView(&r, f.While)(x) {
		if f.Keep {
			return x[f.Key]
		}
		return nil
	}
	return a.copied(*s, r, f.Follows, x)
}

// totalsBelow lists what the formulas of a resource add up, and by which link.
func (a *Engine) totalsBelow(r *Resource) (out []column) {
	for _, f := range r.Fields {
		n, e := parseFormula(f.Formula)
		if f.Formula == "" || e != nil {
			continue
		}
		n.walk(func(n *formula) {
			if !n.over() {
				return
			}
			if child, _, link := a.summed(r.Route, n.name); child != nil && !slices.Contains(out, column{child.Route, link.Key}) {
				out = append(out, column{child.Route, link.Key})
			}
		})
	}
	return out
}

// inOrder works through every record with a formula until nothing moves.
func (a *Engine) inOrder(s *State, calculate func(*Resource, Row) (bool, error)) error {
	order, readers := a.formulaOrder()
	waits, failed := map[string]bool{}, map[string]error{}
	for _, r := range order {
		waits[r.Route] = true
	}
	// Lines come before the documents that total them, so most resources need
	// one turn. One is repeated only when something it totals has moved since.
	// A tree that totals itself can need one turn for each level.
	for range len(a.model) + 1 + deepestTree {
		for _, r := range order {
			if !waits[r.Route] {
				continue
			}
			waits[r.Route], failed[r.Route] = false, nil
			changed := false
			below := a.totalsBelow(r)
			do := func(x Row) {
				moved, e := calculate(r, x)
				if e != nil {
					// A payment can count before the lines it pays for do.
					failed[r.Route] = fmt.Errorf("%s #%d: %w", r.Route, num(x["id"]), e)
				}
				changed = changed || moved
			}
			if s.far(r.Route) == nil && (s.index == nil || len(s.index.far) == 0) {
				for x := range a.each(s, r.Route) {
					do(x)
				}
			} else {
				var page []int
				turn := func() {
					for id := range rested(a, s, a.near(s, r.Route, page, below...)) {
						if x := s.find(r.Route, id); x != nil {
							do(x)
						}
					}
					page = page[:0]
				}
				for x := range a.each(s, r.Route) {
					if page = append(page, num(x["id"])); len(page) == pageRows {
						turn()
					}
				}
				turn()
			}
			if changed {
				for _, route := range readers[r.Route] {
					waits[route] = true
				}
			}
		}
	}
	var last error
	for _, r := range a.model {
		if e := failed[r.Route]; e != nil {
			last = e
		}
	}
	return last
}

// formulaOrder lists the resources with formulas, each after the ones it adds
// up, and names the resources that read each one.
func (a *Engine) formulaOrder() ([]*Resource, map[string][]string) {
	readers, seen := map[string][]string{}, map[string]bool{}
	var order []*Resource
	var visit func(*Resource)
	visit = func(r *Resource) {
		if seen[r.Route] {
			return
		}
		seen[r.Route] = true
		calculated := false
		for i := range r.Fields {
			if to := a.followsTotal(r, r.Fields[i]); to != nil {
				calculated = true
				visit(to)
				if !slices.Contains(readers[to.Route], r.Route) {
					readers[to.Route] = append(readers[to.Route], r.Route)
				}
			}
			if r.Fields[i].Formula == "" {
				continue
			}
			calculated = true
			n, e := parseFormula(r.Fields[i].Formula)
			if e != nil {
				continue
			}
			n.walk(func(n *formula) {
				if !n.over() {
					return
				}
				if child, _, _ := a.summed(r.Route, n.name); child != nil {
					visit(child)
					if !slices.Contains(readers[child.Route], r.Route) {
						readers[child.Route] = append(readers[child.Route], r.Route)
					}
				}
			})
		}
		if calculated {
			order = append(order, r)
		}
	}
	for i := range a.model {
		visit(&a.model[i])
	}
	return order, readers
}

// fill supplies declared defaults for values the writer left out. A copied
// value stays with the record, so later price changes do not alter it.
func (a *Engine) fill(s *State, r Resource, before, x, input Row, create bool) {
	for _, f := range r.Fields {
		if f.Infer != nil && f.Infer.Always {
			a.keep(s, r, f, before, x, create)
			continue
		}
		if f.Rate != "" && f.Follows == "" {
			a.fillRate(s, r, f, before, x, input, create)
			continue
		}
		if f.Follows != "" {
			if v := a.trailing(s, r, f, x); v != nil {
				x[f.Key] = v
			} else {
				delete(x, f.Key)
			}
			continue
		}
		if v, given := input[f.Name]; given && (v != nil || f.None != "") {
			if f.None != "" && v == 0.0 {
				delete(x, f.Key)
			}
			continue
		}
		if x[f.Key] == nil {
			if day := a.firstDate(r, f, x); day != "" {
				x[f.Key] = day
				continue
			}
		}
		if f.Starts != nil {
			delete(x, f.Key)
			if day, ok := dated(x[r.field(f.Starts.Of).Key]); ok {
				x[f.Key] = f.Starts.on(day)
			}
			continue
		}
		if f.Ends != nil {
			delete(x, f.Key)
			if from, ok := dated(x[r.field(f.Ends.From).Key]); ok && x[r.field(f.Ends.length()).Key] != nil {
				x[f.Key] = f.Ends.of(from, num(x[r.field(f.Ends.length()).Key]))
			}
			continue
		}
		if f.Lasts != nil {
			from, until := r.field(f.Lasts.From).Key, r.field(f.Lasts.Until).Key
			start, begun := momentOf(x[from])
			end, ended := momentOf(x[until])
			if begun && ended && (create || before[from] != x[from] || before[until] != x[until]) {
				x[f.Key] = hoursOf(max(0, end.Sub(start)))
			}
			continue
		}
		if f.Judges != nil {
			x[f.Key] = f.Judges.of(r, x)
			continue
		}
		if f.Once && !create {
			continue
		}
		sources, moved, looked, another := f.sources(), create, false, false
		for _, from := range sources {
			link, _, _ := strings.Cut(from, ".")
			via := r.field(link)
			if before[via.Key] == x[via.Key] {
				continue
			}
			if via.Infer != nil && via.Infer.Look {
				looked = true
			} else {
				moved = true
				another = another || !create && x[via.Key] != nil
			}
		}
		for _, name := range f.scales() {
			g := r.field(name)
			moved = moved || before[g.Key] != x[g.Key]
		}
		if f.CurrencyField != "" && !create && len(sources) > 0 && a.currencyOf(r, f.CurrencyField, before) != a.currencyOf(r, f.CurrencyField, x) {
			moved = true
		}
		if looked && !moved && (f.Derived || x[f.Key] == nil || x[f.Key] == a.usual(*s, r, f, before)) {
			// Another record applies now, such as the price from 100 pieces. What
			// somebody entered instead of the usual value stays.
			if moved = true; f.Default != nil {
				x[f.Key] = a.defaultFor(f)
			}
		}
		if moved {
			if f.Derived && f.Optional && len(sources) > 0 {
				// What the application copied does not outlive its source.
				delete(x, f.Key)
			} else if f.Derived && f.Default != nil && len(sources) > 0 {
				x[f.Key] = a.defaultFor(f)
			} else if f.None != "" && len(sources) > 0 {
				// The unit of one product is no unit of the next.
				delete(x, f.Key)
			}
			if v := a.inherited(*s, r, f, x); v != nil {
				x[f.Key] = v
			} else if another && (f.Optional || f.Default != nil) && (x[f.Key] == nil || a.gaveBefore(s, r, f, before, x[f.Key])) {
				// The tax or the address of one customer is not that of the next.
				if delete(x, f.Key); f.Default != nil {
					x[f.Key] = a.defaultFor(f)
				}
			}
		}
		if create && f.Default != nil && x[f.Key] == nil {
			x[f.Key] = a.defaultFor(f)
		}
	}
}

// ownValue is the field whose value an action copies within the record, as in
// {"iss_before": "$iss_answered"}. It reads the value from before the action.
// Filled says that the other field has a value whenever the action runs.
func (r *Resource) ownValue(f Field, v any, filled bool) *Field {
	text, _ := v.(string)
	if !strings.HasPrefix(text, "$") {
		return nil
	}
	from := r.fieldOrNil(text[1:])
	if from == nil || from.Type != f.Type || from.Ref != f.Ref || from.Optional && !f.Optional && !filled || from.protected() || !from.alike(f) {
		return nil
	}
	return from
}

// effects are the values an action sets. A date can be relative, such as $today.
func (a *Engine) effects(d Action, x Row) Row {
	r, out := a.resource(d.Resource), maps.Clone(d.Set)
	if x != nil && a.root != nil {
		// The record can hold values that this person does not see.
		if full := a.root.state.find(d.Resource, num(x["id"])); full != nil {
			r, x = a.root.resource(d.Resource), full
		}
	}
	for k, v := range out {
		if f := r.fieldOrNil(k); f != nil && relativeDay(*f, v) {
			out[k] = a.relative(fmt.Sprint(v))
		} else if f != nil && a.isWho(*f, v) {
			out[k] = a.whoever()
		} else if f != nil && isNow(*f, v) {
			out[k] = a.now().Format(momentText)
		} else if f != nil && isCode(*f, v) {
			out[k] = secretCode()
		} else if f != nil && r.laterDay(*f, v) {
			out[k] = a.later(x[r.field(laterOf(v.(string))[1:]).Key])
		} else if f != nil && r.ownValue(*f, v, true) != nil {
			out[k] = x[r.ownValue(*f, v, true).Key]
		}
	}
	return out
}

// usual is what a copied field gets when nobody enters a value.
func (a *Engine) usual(s State, r Resource, f Field, x Row) any {
	if v := a.inherited(s, r, f, x); v != nil || f.Default == nil {
		return v
	}
	return a.defaultFor(f)
}
func (a *Engine) defaultFor(f Field) any {
	if relativeDay(f, f.Default) {
		return a.relative(f.Default.(string))
	}
	if a.isMe(f) {
		return a.myself(f)
	}
	if isNow(f, f.Default) {
		return a.now().Format(momentText)
	}
	if isCode(f, f.Default) {
		return secretCode()
	}
	return f.Default
}

// isNow tells whether a value stands for the present moment, kept as text.
func isNow(f Field, v any) bool {
	return v == "$now" && f.Type == "string" && len(f.Enum) == 0
}

// isCode tells whether a value stands for a new code that nobody can guess.
func isCode(f Field, v any) bool { return v == "$code" && f.Bare }

// codeSigns leaves out what people mix up when they read a code aloud: zero and
// O, one, I and L, and U and V.
const codeSigns = "23456789ABCDEFGHJKMNPQRSTWXYZ"

// secretCode makes a code of twelve signs, about 58 bits.
func secretCode() string {
	out := make([]byte, 12)
	for i := range out {
		n, e := rand.Int(rand.Reader, big.NewInt(int64(len(codeSigns))))
		if e != nil {
			panic(e)
		}
		out[i] = codeSigns[n.Int64()]
	}
	return string(out)
}

// bared is a code as it is kept: capitals, without spaces and dashes. Text
// without any sign that counts is no code.
func bared(v any) any {
	text, ok := v.(string)
	if !ok {
		return v
	}
	text = strings.Map(func(c rune) rune {
		if unicode.IsSpace(c) || unicode.Is(unicode.Pd, c) {
			return -1
		}
		return unicode.ToUpper(c)
	}, text)
	if text == "" {
		return nil
	}
	return text
}

// whoever is the person at work, or nil when the application acts alone.
func (a *Engine) whoever() any {
	if a.actor.User <= 0 {
		return nil
	}
	return float64(a.actor.User)
}

// isWho tells whether a value stands for whoever runs an action.
func (a *Engine) isWho(f Field, v any) bool {
	return v == "$me" && f.Ref != "" && f.Ref == a.config.IdentityResource
}

// isMe tells whether a new record belongs to whoever adds it.
func (a *Engine) isMe(f Field) bool {
	return a.isWho(f, f.Default) || f.Default == "$me" && f.Ref != "" && a.config.People != nil && f.Ref == a.config.People.Resource
}

// myself is the caller, as a user or as the record of the person, whichever
// the field links to.
func (a *Engine) myself(f Field) any {
	if p := a.config.People; p == nil || f.Ref != p.Resource {
		return a.whoever()
	}
	return a.ownRecord()
}

// ownRecord is the record about whoever is at work, such as their employee.
func (a *Engine) ownRecord() any {
	p, main := a.config.People, a.main()
	if user := a.whoever(); user != nil {
		for _, x := range main.state.where(p.Resource, main.resource(p.Resource).field(p.User).Key, user) {
			return x["id"]
		}
	}
	return nil
}
func (a *Engine) relative(v string) string {
	if v == "$tomorrow" {
		return a.day(1)
	}
	return a.resolveDay(v[1:])
}

// calculated reports whether editing a record can move an amount elsewhere.
func (a *Engine) calculated(r Resource) bool {
	if a.isLine(r.Route) || len(a.linesOf(r.Route)) > 0 {
		return true
	}
	for _, other := range a.model {
		for _, f := range other.Fields {
			if f.Formula == "" {
				continue
			}
			if other.Route == r.Route {
				return true
			}
			n, e := parseFormula(f.Formula)
			found := e != nil
			n.walk(func(n *formula) { found = found || n.over() && r.field(n.name) != nil })
			if found {
				return true
			}
		}
	}
	return false
}

// plain writes a value the way an input expects it, never as 1e+06.
func plain(v any) string {
	switch n := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// Step is the smallest amount a number input should accept.
func (f Field) Step() string {
	if f.MultipleOf != nil {
		return plain(*f.MultipleOf)
	}
	if f.Type == "integer" {
		return "1"
	}
	if isMoney(f.Unit) {
		return new(big.Rat).SetFrac64(1, int64(math.Pow10(moneyScale(f.Unit)))).FloatString(moneyScale(f.Unit))
	}
	return "any"
}
