package binnenkern

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// Coupons are codes that people enter in a document to get a promotion. A code
// can run for a while, count a number of times, or belong to one customer.
type Coupons struct {
	// Resource is the list of codes. Code is a unique text, Promotion the link to
	// what it gives, and Active a boolean. From and Until are the first and last
	// day.
	Resource, Code, Promotion, Active, From, Until string
	// Most is how many documents can use it, and Each how many of one customer.
	// Customer is the only one who can use it. Each of them can be empty.
	Most     string `json:"Most,omitempty"`
	Each     string `json:"Each,omitempty"`
	Customer string `json:"Customer,omitempty"`
}

// notTheirs is about a code for somebody else. A customer who tries codes does
// not hear that it exists.
type notTheirs struct{ error }

func (n notTheirs) Unwrap() error { return n.error }

func (a *Engine) checkCoupons() error {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	for _, x := range [][2]string{{p.Off, "number"}, {p.Extra, "boolean"}, {p.Coded, "boolean"}} {
		if f := r.field(x[0]); x[0] != "" && (f == nil || f.Type != x[1] || f.Ref != "") {
			return fmt.Errorf("promotions cannot use %q of %s", x[0], r.Route)
		}
	}
	c := p.Coupons
	if (c == nil) != (p.Coded == "") {
		return fmt.Errorf("a promotion with a code needs both Coded and Coupons")
	}
	for route, l := range p.Lines {
		if (l.Coupon != "" || l.Party != "" || l.Counts != "") && (c == nil || l.Coupon == "" || l.Party == "") {
			return fmt.Errorf("codes in %s need Coupons, Coupon and Party", route)
		}
	}
	if c == nil {
		return nil
	}
	of := a.resource(c.Resource)
	if of == nil || a.isLine(c.Resource) || slices.Contains(a.internal(), c.Resource) {
		return fmt.Errorf("codes need a list of their own instead of %q", c.Resource)
	}
	if f := of.field(c.Code); f == nil || f.Type != "string" || !f.Unique || f.Formula != "" || f.Derived || f.protected() {
		return fmt.Errorf("%q has to be a unique text", c.Code)
	}
	if f := of.field(c.Promotion); f == nil || f.Ref != p.Resource || f.Optional {
		return fmt.Errorf("%q has to be a link to %s", c.Promotion, p.Resource)
	}
	for _, x := range []struct {
		name, kind string
		optional   bool
	}{{c.Active, "boolean", false}, {c.From, "date", false}, {c.Until, "date", false}, {c.Most, "number", true}, {c.Each, "number", true}} {
		if x.name == "" && x.optional {
			continue
		}
		if f := of.field(x.name); f == nil || f.Type != x.kind || f.Ref != "" {
			return fmt.Errorf("codes cannot use %q of %s", x.name, of.Route)
		}
	}
	for route, l := range p.Lines {
		if l.Coupon == "" {
			continue
		}
		parent := a.resource(a.config.Lines[route].Parent)
		if f := parent.field(l.Coupon); f == nil || f.Ref != c.Resource || !f.Optional || f.Derived {
			return fmt.Errorf("%q has to be an optional link to %s", l.Coupon, c.Resource)
		}
		f := parent.field(l.Party)
		if f == nil || f.Ref == "" {
			return fmt.Errorf("%q is no customer of %s", l.Party, parent.Route)
		}
		if g := of.field(c.Customer); c.Customer != "" && (g == nil || g.Ref != f.Ref || !g.Optional) {
			return fmt.Errorf("%q has to be an optional link to %s", c.Customer, f.Ref)
		}
		if l.Counts != "" && len(a.config.Views[parent.Route][l.Counts]) == 0 {
			return fmt.Errorf("%q is no view of %s", l.Counts, parent.Route)
		}
	}
	return nil
}

// plainCode is how a code is kept. People can type it in small letters, or with
// spaces around it.
func plainCode(v any) string {
	return strings.ToUpper(strings.Join(strings.Fields(plain(v)), ""))
}

// evenCode puts the code of a coupon in the form in which it is kept.
func (a *Engine) evenCode(r Resource, input Row) Row {
	if a.config.Promotions == nil || a.config.Promotions.Coupons == nil || a.config.Promotions.Coupons.Resource != r.Route {
		return input
	}
	name := a.config.Promotions.Coupons.Code
	if text, ok := input[name].(string); ok && text != plainCode(text) {
		out := Row{}
		for k, v := range input {
			out[k] = v
		}
		out[name] = plainCode(text)
		return out
	}
	return input
}

// couponOf finds a code as somebody typed it.
func (a *Engine) couponOf(s *State, text string) Row {
	c := a.config.Promotions.Coupons
	if text = plainCode(text); text == "" {
		return nil
	}
	for _, x := range s.where(c.Resource, a.resource(c.Resource).field(c.Code).Key, text) {
		return x
	}
	return nil
}

// couponLines are the lines of a document in which codes work.
func (a *Engine) couponLines(r Resource) *PromotionLines {
	if a.config.Promotions == nil || a.config.Promotions.Coupons == nil {
		return nil
	}
	for _, route := range a.linesOf(r.Route) {
		if l := a.config.Promotions.Lines[route]; l.Coupon != "" {
			return &l
		}
	}
	return nil
}

// allowsCoupon refuses a code that does not count for a document. It looks when
// somebody enters the code or changes the customer, and when a document counts
// again. What was promised before stays, so an order that follows from a
// quotation keeps its discount.
func (a *Engine) allowsCoupon(s *State, r Resource, before, x Row, action string) error {
	l := a.couponLines(r)
	if l == nil {
		return nil
	}
	link, party := r.field(l.Coupon), r.field(l.Party)
	id := num(x[link.Key])
	if id == 0 || before == nil && action != "" {
		return nil
	}
	p := a.config.Promotions
	c, counts := p.Coupons, a.inView(&r, l.Counts)
	entered := before == nil || before[link.Key] != x[link.Key] || before[party.Key] != x[party.Key]
	again := before != nil && counts != nil && counts(x) && !counts(before)
	if !entered && !again {
		return nil
	}
	of := a.resource(c.Resource)
	y := s.find(c.Resource, id)
	if y == nil {
		return missing
	}
	code := argString(y, of.field(c.Code).Key)
	value := func(name string) any {
		if name == "" {
			return nil
		}
		return y[of.field(name).Key]
	}
	if entered {
		deal, on, today := s.find(p.Resource, num(value(c.Promotion))), a.resource(p.Resource), a.day(0)
		if deal == nil {
			return missing
		}
		starts := max(argString(y, of.field(c.From).Key), argString(deal, on.field(p.From).Key))
		ends := argString(y, of.field(c.Until).Key)
		if other := argString(deal, on.field(p.Until).Key); ends == "" || other != "" && other < ends {
			ends = other
		}
		where := l.Where
		for own, name := range l.Instead {
			if x[r.field(own).Key] != nil {
				where = name
			}
		}
		switch {
		// Whoever tries the code of somebody else hears nothing about its dates.
		case value(c.Customer) != nil && value(c.Customer) != x[party.Key] || !a.dealFor(s, *l, &r, x, deal):
			return notTheirs{refuse("the code %s is not for this customer", code)}
		case value(c.Active) != true || deal[on.field(p.Active).Key] != true || deal[on.field(p.Coded).Key] != true:
			return refuse("the code %s is not in use", code)
		case starts > today:
			return refuse("the code %s does not count yet", code)
		case ends != "" && ends < today:
			return refuse("the code %s has ended", code)
		case where != "" && deal[on.field(where).Key] != true:
			return refuse("the code %s does not count here", code)
		}
	}
	most, _ := value(c.Most).(float64)
	each, _ := value(c.Each).(float64)
	if most <= 0 && each <= 0 {
		return nil
	}
	used, own := 0.0, 0.0
	for route, l := range p.Lines {
		if l.Counts == "" {
			continue
		}
		parent := a.resource(a.config.Lines[route].Parent)
		counts := a.inView(parent, l.Counts)
		for _, z := range s.where(parent.Route, parent.field(l.Coupon).Key, float64(id)) {
			if parent.Route == r.Route && num(z["id"]) == num(x["id"]) || !counts(z) {
				continue
			}
			if used++; z[parent.field(l.Party).Key] == x[party.Key] {
				own++
			}
		}
	}
	if most > 0 && used >= most {
		return refuse("the code %s has been used as often as it can be", code)
	}
	if each > 0 && own >= each {
		return refuse("this customer has used the code %s already", code)
	}
	return nil
}

// onTop are the promotions that come on top of other discounts: those that say
// so, and those that take a fixed amount off. A percentage goes before an amount.
func (a *Engine) onTop(list []Row) (usual, top []Row) {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	for _, x := range list {
		if p.Extra != "" && x[r.field(p.Extra).Key] == true || a.offOf(x) > 0 {
			top = append(top, x)
		} else {
			usual = append(usual, x)
		}
	}
	slices.SortStableFunc(top, func(x, y Row) int { return cmp.Compare(min(a.offOf(x), 1), min(a.offOf(y), 1)) })
	return
}
func (a *Engine) offOf(x Row) float64 {
	p := a.config.Promotions
	if p.Off == "" {
		return 0
	}
	n, _ := x[a.resource(p.Resource).field(p.Off).Key].(float64)
	return n
}

// topped is a line while promotions come on top of what it costs already.
type topped struct {
	*goods
	quantity, price *big.Rat
	// net is what it costs, in the currency of the document, and first the
	// discount it had. Fixed lines have a discount that somebody entered.
	net     *big.Rat
	first   float64
	fixed   bool
	by      any
	percent float64
}

func (g *topped) start(percent float64) {
	g.first, g.percent, g.by = percent, percent, nil
	g.net = cents(new(big.Rat).Mul(new(big.Rat).Mul(g.quantity, g.price), new(big.Rat).Quo(new(big.Rat).Sub(hundred, decimal(percent)), hundred)), g.places)
}

// now is the discount the line would have, or the usual one.
func (g *topped) now(usual any) any {
	if g.by != nil && g.percent > g.first {
		return g.percent
	}
	return usual
}

var hundred = big.NewRat(100, 1)

func cents(n *big.Rat, places int) *big.Rat {
	out, _ := new(big.Rat).SetString(n.FloatString(places))
	return out
}

// addOnTop lets one promotion after the other lower what the lines cost. An
// amount is shared by what they cost, and the shares add up to the cent.
func (a *Engine) addOnTop(l PromotionLines, top []Row, child *Resource, list []*topped) {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	// Of the steps of one promotion only the one that gives most counts.
	gives := func(x Row) float64 {
		n, _ := x[r.field(p.Percent).Key].(float64)
		return cmp.Or(a.offOf(x), n)
	}
	reached := map[any]int{}
	for i, x := range top {
		if best, ok := reached[x["id"]]; a.reachesStep(l, x, child, list) && (!ok || gives(x) > gives(top[best])) {
			reached[x["id"]] = i
		}
	}
	for i, x := range top {
		if best, ok := reached[x["id"]]; ok && i != best {
			continue
		}
		of := func(name string) float64 { n, _ := x[r.field(name).Key].(float64); return n }
		var lines []*topped
		units, value, another := 0.0, 0.0, false
		for _, g := range list {
			if fits, _ := a.covers(l.Covers, x, child, g.row); fits && g.units > tiny {
				net, _ := g.net.Float64()
				units, value = units+g.units, value+net*g.worth
			}
			fits, named := a.covers(l.Gets, x, child, g.row)
			if another = another || named; !named {
				fits, _ = a.covers(l.Covers, x, child, g.row)
			}
			if fits && !g.fixed && g.units > tiny && g.net.Sign() > 0 {
				lines = append(lines, g)
			}
		}
		if len(lines) == 0 || units <= tiny || units+tiny < of(p.Buy) || value+0.005 < of(p.Amount) {
			continue
		}
		if off := a.offOf(x); off > 0 {
			total := new(big.Rat)
			for _, g := range lines {
				total.Add(total, g.net)
			}
			left := cents(new(big.Rat).Quo(decimal(off), new(big.Rat).SetFloat64(lines[0].worth)), lines[0].places)
			if left.Cmp(total) > 0 {
				left.Set(total)
			}
			// Each line takes its part of what is still left, so the last one takes
			// the rest.
			for _, g := range lines {
				part := cents(new(big.Rat).Quo(new(big.Rat).Mul(left, g.net), total), g.places)
				total.Sub(total, g.net)
				left.Sub(left, part)
				if g.net.Sub(g.net, part); part.Sign() > 0 {
					g.by = x["id"]
				}
			}
			continue
		}
		percent := decimal(x[r.field(p.Percent).Key])
		if percent.Sign() <= 0 {
			continue
		}
		for _, g := range lines {
			g.net = cents(new(big.Rat).Quo(new(big.Rat).Mul(g.net, new(big.Rat).Sub(hundred, percent)), hundred), g.places)
			g.by = x["id"]
		}
	}
	for _, g := range list {
		full := new(big.Rat).Mul(g.quantity, g.price)
		if g.by == nil || full.Sign() <= 0 {
			continue
		}
		exact := new(big.Rat).Sub(hundred, new(big.Rat).Quo(new(big.Rat).Mul(g.net, hundred), full))
		g.percent = shortest(exact, g.places, g.quantity, g.price, g.net.FloatString(g.places))
	}
}

// reachesStep tells whether there is enough for one step of a promotion on top.
func (a *Engine) reachesStep(l PromotionLines, x Row, child *Resource, list []*topped) bool {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	units, value := 0.0, 0.0
	for _, g := range list {
		if fits, _ := a.covers(l.Covers, x, child, g.row); fits && g.units > tiny {
			net, _ := g.net.Float64()
			units, value = units+g.units, value+net*g.worth
		}
	}
	buy, _ := x[r.field(p.Buy).Key].(float64)
	amount, _ := x[r.field(p.Amount).Key].(float64)
	return units > tiny && units+tiny >= buy && value+0.005 >= amount
}

// couponWorks tells whether the code of a document lowers its price now.
func (v *view) couponWorks(route string, id any) bool {
	r := v.a.resource(route)
	if r == nil {
		return false
	}
	l := v.a.couponLines(*r)
	x := v.a.state.find(route, idIn(id))
	if l == nil || x == nil || x[r.field(l.Coupon).Key] == nil {
		return false
	}
	p := v.a.config.Promotions
	y := v.a.state.find(p.Coupons.Resource, num(x[r.field(l.Coupon).Key]))
	if y == nil {
		return false
	}
	deal := y[v.a.resource(p.Coupons.Resource).field(p.Coupons.Promotion).Key]
	for line, own := range p.Lines {
		if v.a.config.Lines[line].Parent != route {
			continue
		}
		key := v.a.resource(line).field(own.Link).Key
		if slices.ContainsFunc(v.a.lineRows(v.a.state, line, idIn(id)), func(z Row) bool { return z[key] == deal }) {
			return true
		}
	}
	return false
}
