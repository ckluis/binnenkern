package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
)

// Promotions are discounts that depend on what else is in a document, such as
// three for the price of two or ten percent from an order of 500. A price
// list looks at one line, a promotion looks at all of them.
type Promotions struct {
	// Resource is the list of promotions. Active is a boolean, and From and
	// Until are the first and last day.
	Resource, Active, From, Until string
	// Buy is how many units somebody buys, Get how many more they get for less,
	// and Percent how much less. Without Get everything the promotion covers has
	// the discount once there are that many units, or once it costs Amount.
	Buy, Get, Percent, Amount string
	// Off is a fixed amount off instead of a percentage, in the currency of the
	// books. It is shared by what the lines cost, and comes on top of other
	// discounts. Extra is a boolean that puts a percentage on top as well.
	Off   string `json:"Off,omitempty"`
	Extra string `json:"Extra,omitempty"`
	// Coded is a boolean for promotions that need a code, and Coupons the list
	// of codes.
	Coded   string   `json:"Coded,omitempty"`
	Coupons *Coupons `json:"Coupons,omitempty"`
	// Steps give more to whoever buys more, and Bundles are products that are
	// sold together for a price of their own.
	Steps   *PromotionSteps `json:"Steps,omitempty"`
	Bundles *Bundles        `json:"Bundles,omitempty"`
	// Lines names the document lines that promotions work on.
	Lines map[string]PromotionLines
}

// PromotionLines says what a promotion reads from a line and writes to it.
type PromotionLines struct {
	// Link is the promotion that a line uses. Offer is the discount promotions
	// give it, also when somebody entered another one in Percent.
	Link, Offer, Percent string
	// Price is the price of one quantity, and Size how many units that is.
	Price, Quantity string
	Size            string `json:"Size,omitempty"`
	// Day decides which promotions run. Worth is what one unit of the currency
	// is worth in the books, to compare with the amount of a promotion.
	Day   string
	Worth string `json:"Worth,omitempty"`
	// Covers names what a promotion is about, from its field to the one of the
	// line, such as a product or a group. An empty field covers everything. Gets
	// does the same for what is cheaper, when that is something else.
	Covers map[string]string
	Gets   map[string]string `json:"Gets,omitempty"`
	// For limits a promotion to some documents, from its field to the one of the
	// document or of a record it links to, such as "sor_acc_fk.acc_cgr_fk".
	For map[string]string `json:"For,omitempty"`
	// Where is a boolean of the promotion that says whether it counts here. When
	// a document has a value in one of the fields of Instead, that boolean does.
	Where   string            `json:"Where,omitempty"`
	Instead map[string]string `json:"Instead,omitempty"`
	// Coupon is the link of the document to a code, and Party the one to the
	// customer. Counts is the view of documents that use up a code.
	Coupon string `json:"Coupon,omitempty"`
	Party  string `json:"Party,omitempty"`
	Counts string `json:"Counts,omitempty"`
	// Bundle links a line to the bundle it is a part of, Item to its product, and
	// Unit to what its quantity counts. Terms is a derived text in which the line
	// keeps what the bundle was when it came on the document.
	Bundle string `json:"Bundle,omitempty"`
	Item   string `json:"Item,omitempty"`
	Unit   string `json:"Unit,omitempty"`
	Terms  string `json:"Terms,omitempty"`
}

func (a *Engine) checkPromotions() error {
	p := a.config.Promotions
	if p == nil {
		return nil
	}
	r := a.resource(p.Resource)
	if r == nil || a.isLine(p.Resource) || slices.Contains(a.internal(), p.Resource) {
		return fmt.Errorf("promotions need a list of their own instead of %q", p.Resource)
	}
	is := func(r *Resource, name, kind string, optional bool) error {
		if name == "" && optional {
			return nil
		}
		if f := r.field(name); f == nil || f.Type != kind || f.Ref != "" {
			return fmt.Errorf("promotions cannot use %q of %s", name, r.Route)
		}
		return nil
	}
	for _, x := range [][2]string{{p.Active, "boolean"}, {p.From, "date"}, {p.Until, "date"}, {p.Buy, "number"}, {p.Get, "number"}, {p.Percent, "number"}, {p.Amount, "number"}} {
		if e := is(r, x[0], x[1], false); e != nil {
			return e
		}
	}
	if len(p.Lines) == 0 {
		return fmt.Errorf("promotions need lines to work on")
	}
	for route, l := range p.Lines {
		child := a.resource(route)
		if child == nil || !a.isLine(route) || a.config.Lines[route].Position == "" {
			return fmt.Errorf("promotions need document lines with a position instead of %q", route)
		}
		for _, x := range []struct {
			name, kind string
			optional   bool
		}{{l.Offer, "number", false}, {l.Percent, "number", false}, {l.Price, "number", false}, {l.Quantity, "number", false}, {l.Size, "number", true}, {l.Day, "date", false}, {l.Worth, "number", true}} {
			if e := is(child, x.name, x.kind, x.optional); e != nil {
				return e
			}
		}
		if f := child.field(l.Link); f == nil || f.Ref != p.Resource || !f.Derived || !f.Optional || f.From != "" || f.Follows != "" {
			return fmt.Errorf("%q has to be a derived and optional link to %s", l.Link, p.Resource)
		}
		if f := child.field(l.Offer); !f.Derived || !f.Optional || f.From != "" || f.Follows != "" || f.Formula != "" {
			return fmt.Errorf("%q has to be a derived and optional number", l.Offer)
		}
		if f := child.field(l.Percent); f.Derived || f.Formula != "" || f.Default == nil {
			return fmt.Errorf("%q has to be a discount that people can change", l.Percent)
		}
		if len(l.Covers) == 0 {
			return fmt.Errorf("promotions on %s cover nothing", route)
		}
		for _, pairs := range []map[string]string{l.Covers, l.Gets} {
			for own, theirs := range pairs {
				if f, g := r.field(own), child.field(theirs); f == nil || g == nil || f.Ref == "" || f.Ref != g.Ref {
					return fmt.Errorf("promotions cannot compare %q with %q", own, theirs)
				}
			}
		}
		parent := a.resource(a.config.Lines[route].Parent)
		for own, theirs := range l.For {
			link, key, further := strings.Cut(theirs, ".")
			f, g := r.field(own), parent.field(link)
			if further && g != nil && g.Ref != "" {
				g = a.resource(g.Ref).field(key)
			}
			if f == nil || g == nil || f.Ref != g.Ref || f.Type != g.Type || !f.Optional {
				return fmt.Errorf("promotions cannot compare %q with %q", own, theirs)
			}
		}
		if e := is(r, l.Where, "boolean", true); e != nil {
			return e
		}
		for own, name := range l.Instead {
			if parent.field(own) == nil {
				return fmt.Errorf("promotions cannot use %q of %s", own, parent.Route)
			}
			if e := is(r, name, "boolean", false); e != nil {
				return e
			}
		}
	}
	if e := a.checkPromotionSteps(); e != nil {
		return e
	}
	return a.checkCoupons()
}

// bettered is a copied discount, or the one of a promotion when that is better.
func (a *Engine) bettered(r Resource, f Field, x Row, v any) any {
	if a.config.Promotions == nil {
		return v
	}
	l, ok := a.config.Promotions.Lines[r.Route]
	if !ok || l.Percent != f.Name {
		return v
	}
	offer := r.field(l.Offer)
	if offer == nil {
		return v
	}
	if deal, ok := x[offer.Key].(float64); ok {
		if n, _ := v.(float64); deal > n {
			return deal
		}
	}
	return v
}

// isDeal tells whether a field of a line is the discount promotions work on.
func (a *Engine) isDeal(route, name string) bool {
	return a.config.Promotions != nil && a.config.Promotions.Lines[route].Percent == name && name != ""
}

// goods is a line while promotions are shared out over it.
type goods struct {
	row                 Row
	price, units, worth float64
	// left are the units that no promotion used yet. off adds up units times
	// percent, and best is the promotion that gave the most.
	left  float64
	off   *big.Rat
	most  float64
	best  any
	usual float64
	// places is how many decimals the currency of the line has.
	places int
}

// share is what one promotion does to one line.
type share struct{ uses, cheaper float64 }

const tiny = 1e-9

// promoted are the promotions that count for a document on a day.
func (a *Engine) promoted(s *State, l PromotionLines, parent *Resource, doc Row, day string) []Row {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	where := l.Where
	for _, own := range slices.Sorted(maps.Keys(l.Instead)) {
		if doc[parent.field(own).Key] != nil {
			where = l.Instead[own]
		}
	}
	var code any
	if p.Coupons != nil && l.Coupon != "" {
		if y := s.find(p.Coupons.Resource, num(doc[parent.field(l.Coupon).Key])); y != nil {
			code = y[a.resource(p.Coupons.Resource).field(p.Coupons.Promotion).Key]
		}
	}
	var out []Row
	list := s.where(p.Resource, r.field(p.Active).Key, true)
	if y := s.find(p.Resource, num(code)); y != nil && y[r.field(p.Active).Key] != true && y[r.field(p.Coded).Key] == true {
		// It was in use when somebody entered the code.
		list = append(slices.Clone(list), y)
	}
	for _, x := range list {
		if p.Coded != "" && x[r.field(p.Coded).Key] == true {
			// The days and the place were checked when somebody entered the code.
			if code == x["id"] && a.dealFor(s, l, parent, doc, x) {
				out = append(out, x)
			}
			continue
		}
		if p.Coupons != nil && l.Coupon == "" {
			// Where codes do not work, neither does what comes on top.
			if _, top := a.onTop([]Row{x}); len(top) > 0 {
				continue
			}
		}
		from, until := argString(x, r.field(p.From).Key), argString(x, r.field(p.Until).Key)
		if from > day || until != "" && until < day || where != "" && x[r.field(where).Key] != true {
			continue
		}
		if a.dealFor(s, l, parent, doc, x) {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	return out
}

// dealFor tells whether a promotion is for the customer of a document.
func (a *Engine) dealFor(s *State, l PromotionLines, parent *Resource, doc, x Row) bool {
	r := a.resource(a.config.Promotions.Resource)
	for own, theirs := range l.For {
		want := x[r.field(own).Key]
		if want == nil {
			continue
		}
		link, _, further := strings.Cut(theirs, ".")
		has := doc[parent.field(link).Key]
		if further {
			has = a.copied(*s, *parent, theirs, doc)
		}
		if has != want {
			return false
		}
	}
	return true
}

// covers tells whether a promotion is about a line. Named is false when the
// promotion leaves all these fields empty.
func (a *Engine) covers(pairs map[string]string, x Row, child *Resource, line Row) (fits, named bool) {
	r := a.resource(a.config.Promotions.Resource)
	fits = true
	for own, theirs := range pairs {
		if want := x[r.field(own).Key]; want != nil {
			named = true
			fits = fits && line[child.field(theirs).Key] == want
		}
	}
	return
}

// sharesOut works out what a promotion would do with the units that are left,
// and how much it saves on top of the usual discounts.
func (a *Engine) sharesOut(l PromotionLines, x Row, child *Resource, list []*goods) (map[*goods]share, float64) {
	p := a.config.Promotions
	r := a.resource(p.Resource)
	of := func(name string) float64 { n, _ := x[r.field(name).Key].(float64); return n }
	buy, get, percent, amount := of(p.Buy), of(p.Get), of(p.Percent), of(p.Amount)
	var bought, cheaper []*goods
	units, value := 0.0, 0.0
	another := false
	for _, g := range list {
		if fits, named := a.covers(l.Gets, x, child, g.row); named {
			if another = true; fits && g.left > tiny {
				cheaper = append(cheaper, g)
				continue
			}
		}
		if fits, _ := a.covers(l.Covers, x, child, g.row); fits && g.left > tiny {
			bought = append(bought, g)
			units, value = units+g.left, value+g.left*g.price*g.worth
		}
	}
	if percent <= 0 || len(bought) == 0 || units+tiny < buy || value+0.005 < amount {
		return nil, 0
	}
	out, saved := map[*goods]share{}, 0.0
	// take uses units of some lines, the cheapest or the dearest first.
	take := func(from []*goods, n float64, cheapest, less bool) {
		from = slices.Clone(from)
		slices.SortStableFunc(from, func(x, y *goods) int {
			if cheapest {
				return cmp.Compare(x.price*x.worth, y.price*y.worth)
			}
			return cmp.Compare(y.price*y.worth, x.price*x.worth)
		})
		for _, g := range from {
			have := out[g]
			m := min(n, g.left-have.uses)
			if m <= tiny {
				continue
			}
			have.uses += m
			if less {
				have.cheaper += m
				saved += m * g.price * g.worth * percent
			}
			out[g], n = have, n-m
		}
	}
	switch {
	case get <= 0 && another:
		// Whoever buys enough of one thing gets all of the other for less.
		take(bought, units, false, false)
		for _, g := range cheaper {
			take([]*goods{g}, g.left, true, true)
		}
	case get <= 0:
		take(bought, units, true, true)
	case another:
		there := 0.0
		for _, g := range cheaper {
			there += g.left
		}
		times := 1.0
		if buy > 0 {
			times = math.Floor(units/buy + tiny)
		}
		less := min(times*get, there)
		take(cheaper, less, true, true)
		take(bought, min(units, math.Ceil(less/get-tiny)*buy), false, false)
	default:
		times := math.Floor(units/(buy+get) + tiny)
		take(bought, times*get, true, true)
		take(bought, times*buy, false, false)
	}
	for g, x := range out {
		// A usual discount of the price list is no saving of the promotion.
		saved -= min(x.cheaper*percent, g.units*g.usual) * g.price * g.worth
	}
	return out, saved
}

// deal shares the promotions out over the lines of a document. The one that
// saves most goes first, and no unit counts twice.
func (a *Engine) deal(l PromotionLines, promotions []Row, child *Resource, list []*goods) {
	p := a.config.Promotions
	percent := a.resource(p.Resource).field(p.Percent).Key
	for range 100 {
		var best map[*goods]share
		var by Row
		most := 0.005
		for _, x := range promotions {
			if out, saved := a.sharesOut(l, x, child, list); saved > most {
				best, by, most = out, x, saved
			}
		}
		if best == nil {
			return
		}
		for g, x := range best {
			g.left -= x.uses
			if x.cheaper <= 0 {
				continue
			}
			g.off.Add(g.off, new(big.Rat).Mul(new(big.Rat).SetFloat64(x.cheaper), decimal(by[percent])))
			if n := x.cheaper * by[percent].(float64); n > g.most {
				g.most, g.best = n, by["id"]
			}
		}
	}
}

// percent is the discount of a line.
func (g *goods) percent(places int, quantity, price *big.Rat) float64 {
	exact := new(big.Rat).Quo(g.off, new(big.Rat).SetFloat64(g.units))
	if exact.Cmp(hundred) > 0 {
		exact.Set(hundred)
	}
	return shortest(exact, places, quantity, price, costs(exact, places, quantity, price))
}
func costs(percent *big.Rat, places int, quantity, price *big.Rat) string {
	n := new(big.Rat).Sub(hundred, percent)
	n.Mul(n, quantity).Mul(n, price)
	return n.Quo(n, hundred).FloatString(places)
}

// mostDecimals is enough for a cent of a line of a hundred million.
const mostDecimals = 11

// shortest is a percentage with as few decimals as give the amount that is wanted.
func shortest(exact *big.Rat, places int, quantity, price *big.Rat, want string) float64 {
	for n := 2; n < mostDecimals; n++ {
		if short, ok := new(big.Rat).SetString(exact.FloatString(n)); ok && costs(short, places, quantity, price) == want {
			return rounded(short)
		}
	}
	short, _ := new(big.Rat).SetString(exact.FloatString(mostDecimals))
	return rounded(short)
}

// promote gives the lines of a document the promotions that count for it.
// Given are the lines as somebody sent them. A discount they entered stays.
func (a *Engine) promote(s *State, r Resource, doc Row, given map[string][]Row) (bool, error) {
	p, moved := a.config.Promotions, false
	if p == nil {
		return false, nil
	}
	for _, route := range a.linesOf(r.Route) {
		l, ok := p.Lines[route]
		rows := a.lineRows(*s, route, num(doc["id"]))
		if !ok || len(rows) == 0 {
			continue
		}
		child := a.resource(route)
		terms := a.bundleTerms(s, l, child, rows)
		out, e := a.unbundled(s, l, child, rows, terms)
		if e != nil {
			return moved, e
		}
		if out {
			moved, rows = true, a.lineRows(*s, route, num(doc["id"]))
		}
		link, offer, percent := child.field(l.Link), child.field(l.Offer), *child.field(l.Percent)
		list := make([]*goods, len(rows))
		read := func(x Row, name string) float64 {
			if name == "" {
				return 1
			}
			f := child.field(name)
			if n, ok := x[f.Key].(float64); ok {
				return n
			}
			n, _ := f.Default.(float64)
			return n
		}
		for i, x := range rows {
			g := &goods{row: x, units: read(x, l.Quantity) * read(x, l.Size), worth: 1, off: new(big.Rat)}
			if l.Worth != "" && read(x, l.Worth) > 0 {
				g.worth = read(x, l.Worth)
			}
			if g.units > tiny {
				g.price, g.left = read(x, l.Price)*read(x, l.Quantity)/g.units, g.units
			}
			bare := maps.Clone(x)
			delete(bare, offer.Key)
			g.usual, _ = a.usual(*s, *child, percent, bare).(float64)
			unit := percent.Unit
			if f := child.field(l.Price); f.CurrencyField != "" {
				unit = a.currencyOf(*child, f.CurrencyField, x)
			} else if f.Unit != "" {
				unit = f.Unit
			}
			g.places = max(moneyScale(unit), 0)
			list[i] = g
		}
		running := a.promoted(s, l, &r, doc, argString(rows[0], child.field(l.Day).Key))
		running, top := a.onTop(a.stepped(s, running))
		a.giveBundles(s, l, child, list, terms)
		if s.single {
			// A list of prices shows what one costs, without an amount off a whole
			// order.
			top = slices.DeleteFunc(top, func(x Row) bool { return a.offOf(x) > 0 })
			for _, g := range list {
				a.deal(l, running, child, []*goods{g})
			}
		} else {
			a.deal(l, running, child, list)
		}
		sent := given[route]
		// Offers are what promotions give a line, and usual what it has when nobody
		// entered a discount.
		auto, offers, usual := make([]bool, len(list)), make([]any, len(list)), make([]any, len(list))
		all := make([]*topped, len(list))
		for i, g := range list {
			x := maps.Clone(g.row)
			auto[i] = x[percent.Key] == a.usual(*s, *child, percent, x)
			delete(x, offer.Key)
			quantity, price := decimal(x[child.field(l.Quantity).Key]), decimal(x[child.field(l.Price).Key])
			if g.off.Sign() > 0 {
				if n := g.percent(g.places, quantity, price); n > 0 {
					x[offer.Key] = n
				}
			}
			offers[i], usual[i] = x[offer.Key], a.usual(*s, *child, percent, x)
			all[i] = &topped{goods: g, quantity: quantity, price: price}
		}
		// A line whose discount somebody entered takes no part in what comes on
		// top. Whether they did shows once it is worked out.
		typed := func(i int, now any) bool {
			x := list[i].row
			if s.follows[route][i] || x[percent.Key] == now {
				return false
			}
			known := i < len(sent) && num(sent[i][child.prefix()+"_id"]) > 0
			if i < len(sent) && sent[i][l.Percent] != nil && !known {
				return true
			}
			return !auto[i]
		}
		for again := len(top) > 0; again; {
			again = false
			for i, g := range all {
				n, _ := usual[i].(float64)
				if g.fixed {
					n, _ = g.row[percent.Key].(float64)
				}
				g.start(n)
			}
			if s.single {
				for _, g := range all {
					a.addOnTop(l, top, child, []*topped{g})
				}
			} else {
				a.addOnTop(l, top, child, all)
			}
			for i, g := range all {
				if !g.fixed && typed(i, g.now(usual[i])) {
					g.fixed, again = true, true
				}
			}
		}
		for i, g := range list {
			x := maps.Clone(g.row)
			auto := auto[i]
			delete(x, offer.Key)
			if offers[i] != nil {
				x[offer.Key] = offers[i]
			}
			if y := all[i]; y.by != nil && y.percent > y.first {
				x[offer.Key], g.best = y.percent, y.by
			}
			now := a.usual(*s, *child, percent, x)
			if i < len(sent) && sent[i][l.Percent] != nil {
				known := num(sent[i][child.prefix()+"_id"]) > 0
				auto = x[percent.Key] == now || known && auto
			}
			if s.follows[route][i] {
				auto = true
			}
			values := Row{l.Offer: x[offer.Key], l.Link: nil}
			if auto {
				values[l.Percent] = now
			}
			if g.best != nil && x[offer.Key] != nil && (auto || x[percent.Key] == now) && now == x[offer.Key] {
				values[l.Link] = g.best
			}
			if x[offer.Key] == g.row[offer.Key] && values[l.Link] == g.row[link.Key] && (!auto || now == g.row[percent.Key]) {
				continue
			}
			values[child.prefix()+"_version"] = g.row["version"]
			if _, e := a.applyOperation(s, *child, num(g.row["id"]), values, false, "@lines"); e != nil {
				return moved, fmt.Errorf("line %d: %w", i+1, e)
			}
			moved = true
		}
	}
	return moved, nil
}

// asksPromotion tells whether a document changed in what promotions look at.
func (a *Engine) asksPromotion(r Resource, before, x Row) bool {
	if a.config.Promotions == nil {
		return false
	}
	for _, route := range a.linesOf(r.Route) {
		l := a.config.Promotions.Lines[route]
		for _, theirs := range l.For {
			link, _, _ := strings.Cut(theirs, ".")
			if key := r.field(link).Key; before[key] != x[key] {
				return true
			}
		}
		if l.Coupon != "" {
			if key := r.field(l.Coupon).Key; before[key] != x[key] {
				return true
			}
		}
		for own := range l.Instead {
			if key := r.field(own).Key; before[key] != x[key] {
				return true
			}
		}
	}
	return false
}

// promotionsOn lists the promotions that cover a line, whether or not there is
// enough of it yet, to tell people about them.
func (a *Engine) promotionsOn(s *State, route string, doc, line Row) []Row {
	if a.config.Promotions == nil {
		return nil
	}
	l, ok := a.config.Promotions.Lines[route]
	if !ok {
		return nil
	}
	child := a.resource(route)
	var out []Row
	for _, x := range a.promoted(s, l, a.resource(a.config.Lines[route].Parent), doc, argString(line, child.field(l.Day).Key)) {
		if fits, named := a.covers(l.Covers, x, child, line); fits && named {
			out = append(out, x)
		} else if fits, named := a.covers(l.Gets, x, child, line); fits && named {
			out = append(out, x)
		}
	}
	return out
}
