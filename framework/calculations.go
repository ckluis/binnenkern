package binnenkern

import (
	"fmt"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A report can work out a number from others, such as a margin from sales and
// cost. It is one of the sums in the address, and starts with an equals sign:
//
//	sum==([sln_amount:sum]-[sln_cost:sum])/[sln_amount:sum]|%|Margin
//
// Names in brackets are sums as the address writes them. They do not have to be
// in the report themselves. The calculation is done for each group and again
// for the total, so the margin of the total is right and not a sum of margins.
// total([x]) is the number of the whole report, for a share of it.

const (
	// mostGathered is how many numbers are gathered for one report.
	mostGathered = 12
	mostCalcText = 500
	mostCalcName = 60
	// calcPercent and calcPlain say how a calculation reads. Without either of them
	// the framework chooses.
	calcPercent = "%"
	calcPlain   = "1"
)

// reportCalc is a number that is worked out from the parts of a report.
type reportCalc struct {
	x *formula
	// src is the calculation as the address has it, and show how it reads.
	src, show string
	refs      map[string]calcRef
	// plain tells that it only adds and takes off, so it keeps its cents.
	plain bool
}
type calcRef struct {
	key   string
	part  int
	total bool
	// share turns the 62.5 of a percentage into the part that it stands for.
	share bool
	unit  string
}

var (
	calcTotal = regexp.MustCompile(`\btotal\s*\(\s*\[([^\[\]]+)\]\s*\)`)
	calcWord  = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
)

// readCalc reads a calculation. Part gives the place of a sum that it needs.
func readCalc(text string, part func(key string) (int, reportSum, bool)) (reportSum, error) {
	m := reportSum{Key: text, How: "calc", part: -1}
	src, rest, _ := strings.Cut(strings.TrimPrefix(text, "="), "|")
	show, name, _ := strings.Cut(rest, "|")
	if len(src) > mostCalcText || utf8.RuneCountInString(name) > mostCalcName || show != "" && show != calcPercent && show != calcPlain {
		return m, errReport
	}
	c := &reportCalc{src: src, show: show, refs: map[string]calcRef{}, plain: true}
	var wrong error
	take := func(key string, total bool) string {
		i, s, ok := part(key)
		if !ok {
			wrong = errReport
			return "0"
		}
		word := "p" + strconv.Itoa(i)
		if total {
			word = "t" + strconv.Itoa(i)
		}
		c.refs[word] = calcRef{key, i, total, s.How == "share", s.Unit}
		return " " + word + " "
	}
	if word := calcWord.FindString(formulaLabel.ReplaceAllString(calcTotal.ReplaceAllString(src, " "), " ")); word != "" && word != "min" && word != "max" && word != "up" {
		return m, fmt.Errorf("put the names of numbers in brackets, such as [Total amount]. %s is not one", word)
	}
	flat := calcTotal.ReplaceAllStringFunc(src, func(s string) string { return take(calcTotal.FindStringSubmatch(s)[1], true) })
	flat = formulaLabel.ReplaceAllStringFunc(flat, func(s string) string { return take(s[1:len(s)-1], false) })
	if wrong != nil {
		return m, wrong
	}
	if len(c.refs) == 0 {
		return m, fmt.Errorf("use at least one number, such as [Total amount]")
	}
	// Anybody can write an address, so nothing of it is remembered.
	p := &formulaParser{src: flat}
	x, e := p.sum(0)
	if e == nil && p.peek() != 0 {
		e = fmt.Errorf("something is wrong near %q", strings.TrimSpace(p.src[p.at:]))
	}
	if e != nil {
		return m, fmt.Errorf("this calculation does not work: %w", e)
	}
	x.walk(func(n *formula) {
		switch n.op {
		case '*', '/', roundUp:
			c.plain = false
		case 'n', 'f', '+', '-', '<', '>':
		default:
			wrong = fmt.Errorf("a calculation can use + - * / min, max, up and total")
		}
		if n.op == 'f' && c.refs[n.name].key == "" {
			wrong = fmt.Errorf("this calculation does not work: %s has no meaning here", n.name)
		}
	})
	if wrong != nil {
		return m, wrong
	}
	u, e := c.measure(x)
	if e != nil {
		return m, e
	}
	switch m.Unit = u.unit; {
	case show == calcPercent && u.unit != "":
		return m, fmt.Errorf("this gives %s, so it cannot be a percentage. Divide it by a number of the same kind", unitWords(u.unit))
	case show == calcPercent || show == "" && u.ratio:
		m.Unit = "%"
	}
	if m.Label = strings.TrimSpace(name); m.Label == "" {
		m.Label = "Calculation"
	}
	c.x, m.calc = x, c
	return m, nil
}

// calcUnit is what a part of a calculation gives. Loose is a number that
// somebody typed, which goes with anything.
type calcUnit struct {
	unit         string
	ratio, loose bool
	only         string
}

func unitWords(unit string) string {
	switch {
	case unit == "":
		return "a plain number"
	case isMoney(unit):
		return "an amount in " + unit
	}
	return "a number of " + unit
}

// measure finds the unit of a calculation, and refuses to add days to money.
func (c *reportCalc) measure(x *formula) (calcUnit, error) {
	switch x.op {
	case 'n':
		return calcUnit{loose: true}, nil
	case 'f':
		r := c.refs[x.name]
		if r.share {
			return calcUnit{ratio: true, only: r.key}, nil
		}
		return calcUnit{unit: r.unit, only: r.key}, nil
	case roundUp:
		u, e := c.measure(x.left)
		u.ratio, u.only = false, ""
		return u, e
	}
	l, e := c.measure(x.left)
	if e != nil {
		return l, e
	}
	r, e := c.measure(x.right)
	if e != nil {
		return r, e
	}
	out := calcUnit{loose: l.loose && r.loose}
	switch x.op {
	case '*':
		if l.unit != "" && r.unit != "" {
			return out, fmt.Errorf("%s times %s means nothing", unitWords(l.unit), unitWords(r.unit))
		}
		out.unit = l.unit + r.unit
	case '/':
		switch {
		case r.loose || r.unit == "" && (l.only == "" || l.only != r.only):
			out.unit = l.unit
		case l.unit == r.unit:
			out.ratio = true
		case isMoney(l.unit):
			// What an hour or a unit costs is an amount.
			out.unit = l.unit
		}
	default:
		if l.unit != r.unit && !l.loose && !r.loose {
			return out, fmt.Errorf("%s and %s do not go together", unitWords(l.unit), unitWords(r.unit))
		}
		out.unit = l.unit
		if l.loose {
			out.unit = r.unit
		}
		out.ratio = (l.ratio || l.loose) && (r.ratio || r.loose) && !out.loose
	}
	return out, nil
}

// exact is a gathered number before it is rounded, or nil without one.
func (g *gathered) exact(m reportSum) *big.Rat {
	if g == nil {
		if m.adds() || m.How == "unique" {
			return new(big.Rat)
		}
		return nil
	}
	if g.rest && !m.adds() {
		return nil
	}
	if m.How == "count" {
		return new(big.Rat).SetInt64(int64(g.n))
	}
	s := g.of[m.part]
	switch m.How {
	case "unique":
		return new(big.Rat).SetInt64(int64(s.count))
	case "sum":
		if s.sum == nil {
			return new(big.Rat)
		}
		return s.sum
	case "min":
		return s.low
	case "max":
		return s.high
	case "med":
		return s.mid
	}
	if s.count == 0 || s.sum == nil {
		return nil
	}
	n := new(big.Rat).Quo(s.sum, big.NewRat(int64(s.count), 1))
	if m.How == "share" {
		n.Mul(n, big.NewRat(100, 1))
	}
	return n
}

// figure is a number of the report for one group, or nil when there is none.
// All is what the whole report gathered.
func (p *reportAsk) figure(g, all *gathered, m reportSum) any {
	var n *big.Rat
	if m.calc == nil {
		n = g.exact(m)
	} else {
		n = m.calc.x.figure(func(name string) *big.Rat {
			r := m.calc.refs[name]
			from := g
			if r.total {
				from = all
			}
			v := from.exact(p.parts[r.part])
			if v != nil && r.share {
				v = new(big.Rat).Quo(v, big.NewRat(100, 1))
			}
			return v
		})
		if n != nil && m.Unit == "%" {
			n = new(big.Rat).Mul(n, big.NewRat(100, 1))
		}
	}
	if n == nil {
		return nil
	}
	return asAmount(n)
}

// figure works a calculation out. Without one of its numbers, or divided by
// nothing, there is no answer.
func (x *formula) figure(value func(name string) *big.Rat) *big.Rat {
	switch x.op {
	case 'n':
		return x.value
	case 'f':
		return value(x.name)
	}
	l := x.left.figure(value)
	if l == nil {
		return nil
	}
	if x.op == roundUp {
		n, left := new(big.Int).DivMod(l.Num(), l.Denom(), new(big.Int))
		if left.Sign() != 0 {
			n.Add(n, big.NewInt(1))
		}
		return new(big.Rat).SetInt(n)
	}
	r := x.right.figure(value)
	if r == nil {
		return nil
	}
	switch x.op {
	case '+':
		return new(big.Rat).Add(l, r)
	case '-':
		return new(big.Rat).Sub(l, r)
	case '*':
		return new(big.Rat).Mul(l, r)
	case '/':
		if r.Sign() == 0 {
			return nil
		}
		return new(big.Rat).Quo(l, r)
	case '<':
		if l.Cmp(r) > 0 {
			return r
		}
		return l
	}
	if l.Cmp(r) < 0 {
		return r
	}
	return l
}

// rankSQL writes a calculation in SQL, to find the largest groups of very many.
func (c *reportCalc) rankSQL(x *formula, sorted []string) string {
	switch x.op {
	case 'n':
		return x.value.FloatString(12) + "::numeric"
	case 'f':
		return "(" + sorted[c.refs[x.name].part] + ")::numeric"
	case roundUp:
		return "ceil(" + c.rankSQL(x.left, sorted) + ")"
	}
	l, r := c.rankSQL(x.left, sorted), c.rankSQL(x.right, sorted)
	switch x.op {
	case '/':
		return "(" + l + "/nullif(" + r + ",0))"
	case '<', '>':
		name := map[byte]string{'<': "least", '>': "greatest"}[x.op]
		return "(CASE WHEN " + l + " IS NOT NULL AND " + r + " IS NOT NULL THEN " + name + "(" + l + "," + r + ") END)"
	}
	return "(" + l + string(x.op) + r + ")"
}

// wholes tells whether a calculation looks at the total of the report.
func (c *reportCalc) wholes() bool {
	for _, r := range c.refs {
		if r.total {
			return true
		}
	}
	return false
}

// left is what the groups that do not show have together.
func (p *reportAsk) left(all *gathered, shown []*gathered) *gathered {
	out := &gathered{n: all.n, of: make([]gatheredSum, len(p.parts)), rest: true}
	for i := range p.parts {
		if sum := all.of[i].sum; sum != nil {
			out.of[i].sum = new(big.Rat).Set(sum)
		}
	}
	for _, g := range shown {
		if g == nil {
			continue
		}
		out.n -= g.n
		for i := range p.parts {
			if sum := g.of[i].sum; sum != nil {
				if out.of[i].sum == nil {
					out.of[i].sum = new(big.Rat)
				}
				out.of[i].sum.Sub(out.of[i].sum, sum)
			}
		}
	}
	return out
}

// calcNumber is a number that a calculation can use, with the name that people
// write for it. In tells that the report has it already.
type calcNumber struct {
	Key, Label string
	In         bool
	src        string
}

// calcNumbers lists what a calculation about these records can use.
func (v *view) calcNumbers(r *Resource, now []reportSum) []calcNumber {
	var out []calcNumber
	add := func(x calcNumber) {
		if !slices.ContainsFunc(out, func(y calcNumber) bool { return y.src == x.src }) {
			// Two numbers with one name are told apart by the way the address
			// writes them.
			if slices.ContainsFunc(out, func(y calcNumber) bool { return strings.EqualFold(y.Label, x.Label) }) {
				if x.Label = x.Key; x.Key == "" {
					return
				}
			}
			out = append(out, x)
		}
	}
	for _, m := range now {
		if m.calc == nil {
			add(calcNumber{Key: m.Key, Label: m.Label, In: true, src: "[" + m.Key + "]"})
		}
	}
	for _, m := range now {
		if m.calc != nil && !strings.ContainsAny(m.Label, "[]") {
			add(calcNumber{Label: m.Label, In: true, src: "(" + m.calc.src + ")"})
		}
	}
	for _, pick := range v.sumMenus(r, func(key string) reportEntry { return reportEntry{Key: key} }) {
		for _, way := range pick.Ways {
			if m, ok := v.a.readSum(r, way.Key); ok {
				add(calcNumber{Key: m.Key, Label: m.Label, src: "[" + m.Key + "]"})
			}
		}
	}
	return out
}

// calcText writes a calculation the way people read it.
func calcText(src string, numbers []calcNumber) string {
	return formulaLabel.ReplaceAllStringFunc(src, func(s string) string {
		for _, x := range numbers {
			if x.src == s {
				return "[" + x.Label + "]"
			}
		}
		return s
	})
}

// writeCalc turns what somebody typed into a sum of the address.
func writeCalc(numbers []calcNumber, text, show, name string) (string, error) {
	var wrong error
	src := formulaLabel.ReplaceAllStringFunc(strings.Join(strings.Fields(text), " "), func(s string) string {
		word := strings.TrimSpace(s[1 : len(s)-1])
		for _, x := range numbers {
			if x.Key == word || strings.EqualFold(x.Label, word) {
				return x.src
			}
		}
		if strings.Contains(word, "..") {
			return "[" + word + "]"
		}
		wrong = fmt.Errorf("there is no number called %s here", word)
		return s
	})
	src = strings.NewReplacer("×", "*", "÷", "/", "–", "-", "−", "-", "|", " ").Replace(src)
	if name = strings.Join(strings.Fields(strings.ReplaceAll(name, "|", " ")), " "); wrong == nil && name == "" {
		wrong = fmt.Errorf("give it a name, such as Margin")
	}
	if wrong == nil && utf8.RuneCountInString(name) > mostCalcName {
		wrong = fmt.Errorf("give it a name of up to %d characters", mostCalcName)
	}
	if wrong == nil && strings.TrimSpace(src) == "" {
		wrong = fmt.Errorf("write a calculation, such as [Total amount] / [Number]")
	}
	if wrong == nil && len(src) > mostCalcText {
		wrong = fmt.Errorf("the calculation is too long")
	}
	return "=" + src + "|" + show + "|" + name, wrong
}

// reportFormula is the form for a calculation, as it was sent or as it is.
type reportFormula struct {
	Text, Name, Show, At, Problem string
}

// addCalc puts the calculation of a form in the address, or says what is wrong.
func (a *Engine) addCalc(q url.Values) (url.Values, error) {
	next := url.Values{}
	for _, key := range append(slices.Clone(reportKeys), "report") {
		if q.Has(key) {
			next[key] = slices.Clone(q[key])
		}
	}
	p, e := a.readReport(next, nil)
	if e != nil {
		return nil, e
	}
	key, e := writeCalc((&view{a: a, args: url.Values{}}).calcNumbers(p.r, p.sums), q.Get("calcText"), q.Get("calcShow"), q.Get("calcName"))
	if e != nil {
		return nil, e
	}
	sums := make([]string, len(p.sums))
	for i, m := range p.sums {
		sums[i] = m.Key
	}
	if at := q.Get("calcAt"); at == "" {
		if len(sums) == mostSums {
			return nil, fmt.Errorf("a report has room for %d numbers. Leave one out first", mostSums)
		}
		sums = append(sums, key)
	} else if i := parseID(at); i >= 0 && i < len(sums) && p.sums[i].calc != nil {
		if strings.TrimPrefix(next.Get("sort"), "-") == sums[i] {
			next.Del("sort")
		}
		sums[i] = key
	} else {
		return nil, errReport
	}
	next["sum"] = sums
	_, e = a.readReport(next, nil)
	return next, e
}

// calc reads a calculation, and gathers what it needs.
func (p *reportAsk) calc(text string) (reportSum, error) {
	return readCalc(text, func(key string) (int, reportSum, bool) {
		i := p.part(key)
		if i < 0 {
			return 0, reportSum{}, false
		}
		return i, p.parts[i], true
	})
}

// part gives the place of a number that has to be gathered, or -1 when it does
// not exist or the caller cannot see it.
func (p *reportAsk) part(key string) int {
	if i := slices.IndexFunc(p.parts, func(m reportSum) bool { return m.Key == key }); i >= 0 {
		return i
	}
	m, ok := p.a.readSum(p.r, key)
	if !ok || len(p.parts) == mostGathered {
		return -1
	}
	m.part = len(p.parts)
	p.parts = append(p.parts, m)
	return m.part
}
