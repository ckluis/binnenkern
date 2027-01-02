package binnenkern

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
)

// PromotionSteps are the further steps of a promotion, such as 10% from 25 units
// after 5% from 10. They are lines of the promotion. Each has the least number
// of units in Buy and the least amount in Amount, and its own Percent or Off.
type PromotionSteps struct {
	Lines, Buy, Amount, Percent string
	Off                         string `json:"Off,omitempty"`
}

// Bundles are products that are sold together. Somebody puts a bundle on a
// document, and each part becomes a line. So stock, tax and figures keep looking
// at the products, and the lines together cost what the bundle costs.
type Bundles struct {
	// Resource is the list of bundles, and Active a boolean.
	Resource, Active string
	// Price is what all needed parts of one bundle cost together, in the currency
	// of the books. Percent counts when that is empty, and is how much less than
	// by themselves the parts cost.
	Price, Percent string
	// Parts are the lines of a bundle. Item links to the product, Quantity is how
	// many go into one bundle, counted in Unit, and Units how many pieces that is.
	Parts, Item, Quantity string
	Unit                  string `json:"Unit,omitempty"`
	Units                 string `json:"Units,omitempty"`
	// Optional is a boolean for a part that somebody can leave out. It costs extra
	// when the bundle has a price.
	Optional string `json:"Optional,omitempty"`
	// Copies are lines that come from others, such as those of an invoice. Each
	// path leads to what the line it came from says.
	Copies map[string]BundleCopy `json:"Copies,omitempty"`
}

// BundleCopy tells where a copied line finds its bundle, its product and how many
// pieces it is about. Terms leads to what the bundle was then.
type BundleCopy struct{ Bundle, Item, Units, Terms string }

func (a *Engine) checkPromotionSteps() error {
	p := a.config.Promotions
	if c := p.Steps; c != nil {
		r := a.resource(c.Lines)
		if r == nil || a.config.Lines[c.Lines].Parent != p.Resource {
			return fmt.Errorf("the steps of promotions have to be lines of %s", p.Resource)
		}
		for _, name := range []string{c.Buy, c.Amount, c.Percent, c.Off} {
			if f := r.field(name); (name != "" || name == c.Buy) && (f == nil || f.Type != "number") || name == "" && p.Off != "" {
				return fmt.Errorf("the steps of promotions cannot use %q", name)
			}
		}
	}
	c := p.Bundles
	for _, route := range slices.Sorted(maps.Keys(p.Lines)) {
		l, child := p.Lines[route], a.resource(route)
		if l.Bundle == "" {
			continue
		}
		if c == nil {
			return fmt.Errorf("%s needs a list of bundles", route)
		}
		if f := child.field(l.Bundle); f == nil || f.Ref != c.Resource || !f.Optional || f.Derived {
			return fmt.Errorf("%q has to be an optional link to %s", l.Bundle, c.Resource)
		}
		if f := child.field(l.Terms); f == nil || f.Type != "string" || !f.Derived || !f.Optional || f.Limit > 0 || f.From != "" || f.Follows != "" || f.Formula != "" {
			return fmt.Errorf("%q has to be a derived and optional text without a limit", l.Terms)
		}
		parts := a.resource(c.Parts)
		if f := child.field(l.Item); f == nil || parts == nil || parts.field(c.Item) == nil || f.Ref == "" || f.Ref != parts.field(c.Item).Ref {
			return fmt.Errorf("%q has to link to what a bundle is made of", l.Item)
		}
		if c.Unit != "" {
			if f := child.field(l.Unit); f == nil || parts.field(c.Unit) == nil || f.Ref != parts.field(c.Unit).Ref || f.Derived {
				return fmt.Errorf("%q has to be the unit of a line", l.Unit)
			}
		}
	}
	if c == nil {
		return nil
	}
	r, parts := a.resource(c.Resource), a.resource(c.Parts)
	if r == nil || a.isLine(c.Resource) || parts == nil || a.config.Lines[c.Parts].Parent != c.Resource {
		return fmt.Errorf("bundles need a list of their own with lines")
	}
	for _, x := range []struct {
		r          *Resource
		name, kind string
		optional   bool
	}{{r, c.Active, "boolean", false}, {r, c.Price, "number", false}, {r, c.Percent, "number", false}, {parts, c.Quantity, "number", false}, {parts, c.Units, "number", true}, {parts, c.Optional, "boolean", true}} {
		if f := x.r.field(x.name); (f == nil || f.Type != x.kind) && (x.name != "" || !x.optional) {
			return fmt.Errorf("bundles cannot use %q of %s", x.name, x.r.Route)
		}
	}
	for _, route := range slices.Sorted(maps.Keys(c.Copies)) {
		x, child := c.Copies[route], a.resource(route)
		if child == nil || !a.isLine(route) {
			return fmt.Errorf("%q is no list of lines that copies a bundle", route)
		}
		bundle, _ := a.trace(child, x.Bundle)
		item, _ := a.trace(child, x.Item)
		units, _ := a.trace(child, x.Units)
		terms, _ := a.trace(child, x.Terms)
		if terms == nil || terms.Type != "string" || bundle == nil || bundle.Ref != c.Resource || item == nil || item.Ref != parts.field(c.Item).Ref || units == nil || units.Type != "number" {
			return fmt.Errorf("%s cannot copy a bundle from these fields", route)
		}
	}
	if !r.field(c.Price).Optional {
		return fmt.Errorf("the price of a bundle has to be optional")
	}
	return nil
}

// stepped adds a promotion again for each of its steps, with what that step asks
// and gives. Of all of them the one that saves most counts.
func (a *Engine) stepped(s *State, list []Row) []Row {
	p := a.config.Promotions
	if p.Steps == nil {
		return list
	}
	r, steps := a.resource(p.Resource), a.resource(p.Steps.Lines)
	var out []Row
	for _, x := range list {
		out = append(out, x)
		if get, _ := x[r.field(p.Get).Key].(float64); get > 0 {
			continue
		}
		rows := a.lineRows(*s, p.Steps.Lines, num(x["id"]))
		of := func(y Row, name string) float64 { n, _ := y[steps.field(name).Key].(float64); return n }
		slices.SortStableFunc(rows, func(y, z Row) int {
			return cmp.Or(cmp.Compare(of(y, p.Steps.Buy), of(z, p.Steps.Buy)), cmp.Compare(of(y, p.Steps.Amount), of(z, p.Steps.Amount)))
		})
		for _, y := range rows {
			z := maps.Clone(x)
			z[r.field(p.Buy).Key], z[r.field(p.Amount).Key] = of(y, p.Steps.Buy), of(y, p.Steps.Amount)
			if a.offOf(x) > 0 {
				if z[r.field(p.Off).Key] = of(y, p.Steps.Off); of(y, p.Steps.Off) <= 0 {
					continue
				}
			} else {
				z[r.field(p.Percent).Key] = of(y, p.Steps.Percent)
			}
			out = append(out, z)
		}
	}
	return out
}

// bundlePart is what one bundle needs of a product, in pieces.
type bundlePart struct {
	Item     any     `json:"item"`
	Units    float64 `json:"units"`
	Optional bool    `json:"extra,omitempty"`
}

// bundleTerms is what a bundle was when it came on a document, which keeps it
// when somebody changes the bundle. Without a price the percentage counts.
type bundleTerms struct {
	Name    string       `json:"name"`
	Price   *float64     `json:"price,omitempty"`
	Percent float64      `json:"percent,omitempty"`
	Parts   []bundlePart `json:"parts"`
}

func (a *Engine) bundleNow(s *State, id int) *bundleTerms {
	c := a.config.Promotions.Bundles
	r, x := a.resource(c.Resource), s.find(c.Resource, id)
	if x == nil {
		return nil
	}
	t := &bundleTerms{Name: a.recordTitle(*r, x), Parts: a.bundleParts(s, id)}
	if n, ok := x[r.field(c.Price).Key].(float64); ok {
		t.Price = &n
	}
	t.Percent, _ = x[r.field(c.Percent).Key].(float64)
	return t
}

func (t *bundleTerms) has(item any) bool {
	return t != nil && slices.ContainsFunc(t.Parts, func(p bundlePart) bool { return p.Item == item })
}

func readTerms(text any) *bundleTerms {
	t := &bundleTerms{}
	if x, _ := text.(string); x == "" || json.Unmarshal([]byte(x), t) != nil || len(t.Parts) == 0 {
		return nil
	}
	return t
}

// bundleTerms gives what each bundle on a document is there. That is what it was
// when it came there, unless somebody added a product that it got since then.
func (a *Engine) bundleTerms(s *State, l PromotionLines, child *Resource, rows []Row) map[int]*bundleTerms {
	out := map[int]*bundleTerms{}
	if l.Bundle == "" {
		return out
	}
	key, item, terms := child.field(l.Bundle).Key, child.field(l.Item).Key, child.field(l.Terms).Key
	for _, x := range rows {
		if id := num(x[key]); id > 0 && out[id] == nil {
			out[id] = readTerms(x[terms])
		}
	}
	for _, id := range slices.Sorted(maps.Keys(out)) {
		now := a.bundleNow(s, id)
		if out[id] == nil || slices.ContainsFunc(rows, func(x Row) bool { return num(x[key]) == id && !out[id].has(x[item]) && now.has(x[item]) }) {
			out[id] = now
		}
	}
	return out
}

func (a *Engine) bundleParts(s *State, id int) []bundlePart {
	c := a.config.Promotions.Bundles
	r := a.resource(c.Parts)
	units := r.field(cmp.Or(c.Units, c.Quantity)).Key
	var out []bundlePart
	for _, x := range a.lineRows(*s, c.Parts, id) {
		n, _ := x[units].(float64)
		p := bundlePart{Item: x[r.field(c.Item).Key], Units: n, Optional: c.Optional != "" && x[r.field(c.Optional).Key] == true}
		if i := slices.IndexFunc(out, func(y bundlePart) bool { return y.Item == p.Item && y.Optional == p.Optional }); i >= 0 {
			out[i].Units += n
		} else if n > 0 && p.Item != nil {
			out = append(out, p)
		}
	}
	return out
}

// bundlesIn counts how many whole bundles there are among some pieces.
func bundlesIn(parts []bundlePart, has map[any]float64) float64 {
	n := math.Inf(1)
	for _, p := range parts {
		if !p.Optional {
			n = min(n, math.Floor(has[p.Item]/p.Units+tiny))
		}
	}
	if math.IsInf(n, 1) {
		return 0
	}
	return n
}

// unpacked replaces a line that only names a bundle by a line for each part of
// it that is needed. A bundle that is not in use stays where it is already.
func (a *Engine) unpacked(s *State, route string, id int, list []Row) ([]Row, error) {
	p := a.config.Promotions
	if p == nil || p.Lines[route].Bundle == "" {
		return list, nil
	}
	l, c, child := p.Lines[route], p.Bundles, a.resource(route)
	parts := a.resource(c.Parts)
	there := map[int]bool{}
	if id > 0 {
		for _, x := range a.lineRows(*s, route, id) {
			there[num(x[child.field(l.Bundle).Key])] = true
		}
	}
	var out []Row
	for i, item := range list {
		if item[l.Bundle] == nil {
			out = append(out, item)
			continue
		}
		x := s.find(c.Resource, num(item[l.Bundle]))
		_, chosen := item[l.Item]
		chosen = chosen || num(item[child.prefix()+"_id"]) > 0
		if chosen && (x == nil || there[num(x["id"])]) {
			out = append(out, item)
			continue
		}
		if x == nil || x[a.resource(c.Resource).field(c.Active).Key] != true {
			return nil, fmt.Errorf("line %d: this bundle is not in use", i+1)
		}
		if chosen {
			out = append(out, item)
			continue
		}
		count := 1.0
		if v, given := item[l.Quantity]; given {
			n, ok := v.(float64)
			if !ok || n <= 0 || n != math.Trunc(n) {
				return nil, fmt.Errorf("line %d: a bundle needs a whole number", i+1)
			}
			count = n
		}
		for _, y := range a.lineRows(*s, c.Parts, num(x["id"])) {
			if c.Optional != "" && y[parts.field(c.Optional).Key] == true {
				continue
			}
			line := maps.Clone(item)
			line[l.Item] = y[parts.field(c.Item).Key]
			n, _ := new(big.Rat).Mul(decimal(y[parts.field(c.Quantity).Key]), new(big.Rat).SetFloat64(count)).Float64()
			line[l.Quantity] = n
			if c.Unit != "" {
				delete(line, l.Unit)
				// Without a unit it is counted in pieces, also when the product is
				// usually sold in boxes.
				line[l.Unit] = y[parts.field(c.Unit).Key]
				if line[l.Unit] == nil && child.field(l.Unit).None != "" {
					line[l.Unit] = 0.0
				}
			}
			out = append(out, line)
		}
	}
	return out, nil
}

// giveBundles gives the lines of each bundle the discount with which they cost
// together what the bundle costs. What the customer pays already counts when
// that is less. Pieces of a bundle do not count for a promotion.
func (a *Engine) giveBundles(s *State, l PromotionLines, child *Resource, list []*goods, terms map[int]*bundleTerms) {
	if l.Bundle == "" {
		return
	}
	key, item := child.field(l.Bundle).Key, child.field(l.Item).Key
	groups := map[int][]*goods{}
	for _, g := range list {
		if id := num(g.row[key]); id > 0 && g.units > tiny {
			groups[id] = append(groups[id], g)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(groups)) {
		t, has := terms[id], map[any]float64{}
		if t == nil {
			continue
		}
		for _, g := range groups[id] {
			has[g.row[item]] += g.units
		}
		count := bundlesIn(t.Parts, has)
		if count <= 0 {
			continue
		}
		fixed, less := t.Price != nil, decimal(t.Percent)
		if !fixed && less.Sign() <= 0 {
			continue
		}
		need := map[any]float64{}
		for _, p := range t.Parts {
			if p.Optional {
				if !fixed {
					need[p.Item] = math.Inf(1)
				}
			} else {
				need[p.Item] += p.Units * count
			}
		}
		// used is the piece of a line that is in the bundle, whole what the line
		// costs without a discount, and net what the piece costs now.
		type taken struct {
			*goods
			used, whole, net, to *big.Rat
		}
		var lines []taken
		now, to := new(big.Rat), new(big.Rat)
		for _, g := range groups[id] {
			n := min(need[g.row[item]], g.units)
			if n <= tiny {
				continue
			}
			need[g.row[item]] -= n
			t := taken{goods: g, used: new(big.Rat).Quo(new(big.Rat).SetFloat64(n), new(big.Rat).SetFloat64(g.units)), whole: new(big.Rat).Mul(decimal(g.row[child.field(l.Quantity).Key]), decimal(g.row[child.field(l.Price).Key]))}
			part := new(big.Rat).Mul(t.whole, t.used)
			t.net = part.Mul(part, new(big.Rat).Sub(hundred, decimal(g.usual)))
			t.net.Quo(t.net, hundred)
			if !fixed {
				t.to = new(big.Rat).Mul(t.whole, t.used)
				t.to.Quo(t.to.Mul(t.to, new(big.Rat).Sub(hundred, less)), hundred)
				if t.to.Cmp(t.net) > 0 {
					t.to = t.net
				}
				to.Add(to, t.to)
			}
			now.Add(now, t.net)
			lines = append(lines, t)
		}
		if fixed && len(lines) > 0 {
			to = new(big.Rat).Mul(decimal(*t.Price), new(big.Rat).SetFloat64(count))
			to = cents(to.Quo(to, new(big.Rat).SetFloat64(lines[0].worth)), lines[0].places)
			if to.Cmp(now) < 0 {
				// Each line takes its part of what is still left, so the last one takes
				// the rest.
				left, of := new(big.Rat).Set(to), new(big.Rat).Set(now)
				for i := range lines {
					t := &lines[i]
					t.to = new(big.Rat)
					if of.Sign() > 0 {
						t.to = cents(new(big.Rat).Quo(new(big.Rat).Mul(left, t.net), of), t.places)
					}
					left.Sub(left, t.to)
					of.Sub(of, t.net)
				}
			}
		}
		if to.Cmp(now) >= 0 {
			continue
		}
		for _, t := range lines {
			t.left = 0
			if t.whole.Sign() <= 0 {
				continue
			}
			rest := new(big.Rat).Sub(big.NewRat(1, 1), t.used)
			rest.Mul(rest, t.whole).Mul(rest, new(big.Rat).Sub(hundred, decimal(t.usual))).Quo(rest, hundred)
			pays := rest.Add(rest, t.to)
			off := new(big.Rat).Sub(hundred, new(big.Rat).Quo(new(big.Rat).Mul(pays, hundred), t.whole))
			t.off.Add(t.off, off.Mul(off, new(big.Rat).SetFloat64(t.units)))
		}
	}
}

// unbundled takes a line out of a bundle when its product is no part of it. The
// others keep what the bundle is.
func (a *Engine) unbundled(s *State, l PromotionLines, child *Resource, rows []Row, terms map[int]*bundleTerms) (bool, error) {
	if l.Bundle == "" {
		return false, nil
	}
	moved := false
	for i, x := range rows {
		id, had := num(x[child.field(l.Bundle).Key]), x[child.field(l.Terms).Key]
		if id == 0 && had == nil {
			continue
		}
		values := Row{child.prefix() + "_version": x["version"]}
		if t := terms[id]; t.has(x[child.field(l.Item).Key]) {
			text := string(encode(t))
			if had == text {
				continue
			}
			values[l.Terms] = text
		} else {
			values[l.Bundle], values[l.Terms] = nil, nil
		}
		if _, e := a.applyOperation(s, *child, num(x["id"]), values, false, "@lines"); e != nil {
			return moved, fmt.Errorf("line %d: %w", i+1, e)
		}
		moved = true
	}
	return moved, nil
}

// bundled puts the lines of a document that belong to one bundle together, at
// the place of the first. Count is how many whole bundles there are. Whole says
// that the lines are exactly those, so that they have one price. An extra part, a
// line by itself and those of a bundle that is not complete come with a count of
// 0. The name is part of the document, so everybody who sees that sees it.
func (v *view) bundled(route string, rows []Row) []Row {
	main := v.a.main()
	var out []Row
	alone := func(x Row) { out = append(out, Row{"count": 0.0, "whole": false, "bundle": nil, "rows": []Row{x}}) }
	p := main.config.Promotions
	child := main.resource(route)
	var copied BundleCopy
	if child != nil && p != nil && p.Bundles != nil {
		copied = p.Bundles.Copies[route]
		if l := p.Lines[route]; l.Bundle != "" {
			copied = BundleCopy{l.Bundle, l.Item, l.Quantity, l.Terms}
		}
	}
	if copied.Bundle == "" {
		for _, x := range rows {
			alone(x)
		}
		return out
	}
	id := child.prefix() + "_id"
	groups, at := map[int][]Row{}, map[int]int{}
	for _, x := range rows {
		line := main.state.find(route, num(x[id]))
		b := num(main.follow(child, line, copied.Bundle))
		if b == 0 {
			alone(x)
			continue
		}
		if _, there := at[b]; !there {
			at[b] = len(out)
			out = append(out, nil)
		}
		groups[b] = append(groups[b], x)
	}
	var whole []Row
	for i, x := range out {
		if x != nil {
			whole = append(whole, x)
			continue
		}
		for b, place := range at {
			if place != i {
				continue
			}
			has, needed := map[any]float64{}, map[any]float64{}
			var t *bundleTerms
			for _, x := range groups[b] {
				line := main.state.find(route, num(x[id]))
				if t == nil {
					t = readTerms(main.follow(child, line, copied.Terms))
				}
				n, _ := main.follow(child, line, copied.Units).(float64)
				if f := child.field(p.Lines[route].Size); f != nil {
					size, _ := line[f.Key].(float64)
					n *= size
				}
				has[main.follow(child, line, copied.Item)] += n
			}
			if t == nil {
				t = main.bundleNow(&main.state, b)
			}
			count := 0.0
			if t != nil {
				count = bundlesIn(t.Parts, has)
				for _, y := range t.Parts {
					if !y.Optional {
						needed[y.Item] += y.Units * count
					}
				}
			}
			var parts, others []Row
			exact := true
			for _, x := range groups[b] {
				item := main.follow(child, main.state.find(route, num(x[id])), copied.Item)
				if needed[item] > 0 {
					parts, exact = append(parts, x), exact && math.Abs(needed[item]-has[item]) <= tiny
				} else {
					others = append(others, x)
				}
			}
			if len(parts) > 0 {
				whole = append(whole, Row{"count": count, "whole": exact, "bundle": float64(b), "name": t.Name, "rows": parts})
			}
			for _, x := range others {
				whole = append(whole, Row{"count": 0.0, "whole": false, "bundle": nil, "rows": []Row{x}})
			}
		}
	}
	return whole
}

// sound refuses a promotion with steps that could never count, and a bundle with
// nothing in it that everybody gets.
func (a *Engine) sound(s *State, r Resource, id int) error {
	p := a.config.Promotions
	if p == nil {
		return nil
	}
	if c := p.Bundles; c != nil && r.Route == c.Resource {
		if !slices.ContainsFunc(a.bundleParts(s, id), func(x bundlePart) bool { return !x.Optional }) {
			return fmt.Errorf("a bundle needs at least one part that always comes with it")
		}
		x, of := s.find(r.Route, id), a.resource(r.Route)
		if n, ok := x[of.field(c.Price).Key].(float64); ok && n <= 0 {
			return fmt.Errorf("%s: enter more than 0, or leave it empty to take a percentage off", of.field(c.Price).Label)
		}
		return nil
	}
	if p.Steps == nil || r.Route != p.Resource {
		return nil
	}
	x, steps := s.find(r.Route, id), a.resource(p.Steps.Lines)
	of := func(r *Resource, x Row, name string) float64 {
		if name == "" {
			return 0
		}
		n, _ := x[r.field(name).Key].(float64)
		return n
	}
	for i, y := range a.lineRows(*s, p.Steps.Lines, id) {
		less, off := of(steps, y, p.Steps.Percent), of(steps, y, p.Steps.Off)
		switch {
		case of(&r, x, p.Get) > 0:
			return fmt.Errorf("step %d: a promotion where some units cost less has no steps", i+1)
		case of(steps, y, p.Steps.Buy) <= 0 && of(steps, y, p.Steps.Amount) <= 0:
			return fmt.Errorf("step %d: enter from how many units or from which amount it counts", i+1)
		case a.offOf(x) > 0 && (off <= 0 || less > 0):
			return fmt.Errorf("step %d: this promotion takes an amount off, so each step needs an amount and no percentage", i+1)
		case a.offOf(x) <= 0 && (less <= 0 || off > 0):
			return fmt.Errorf("step %d: this promotion takes a percentage off, so each step needs a percentage and no amount", i+1)
		}
	}
	return nil
}

// nextSteps tells what is missing in a document for a better discount of the
// promotions that are about something in it.
func (v *view) nextSteps(route string, id any) []Row {
	main := v.a.main()
	p, parent := main.config.Promotions, main.resource(route)
	x := v.a.state.find(route, idIn(id))
	if p == nil || parent == nil || x == nil {
		return nil
	}
	x = main.state.find(route, idIn(id))
	r := main.resource(p.Resource)
	var out []Row
	for _, name := range main.linesOf(route) {
		l, ok := p.Lines[name]
		rows := main.lineRows(main.state, name, num(x["id"]))
		if !ok || len(rows) == 0 || v.a.resource(name) == nil {
			continue
		}
		child := main.resource(name)
		read := func(x Row, name string) float64 {
			if f := child.field(name); f != nil {
				if n, ok := x[f.Key].(float64); ok {
					return n
				}
			}
			return 1
		}
		for _, deal := range main.promoted(&main.state, l, parent, x, argString(rows[0], child.field(l.Day).Key)) {
			if get, _ := deal[r.field(p.Get).Key].(float64); get > 0 {
				continue
			}
			units, value, worth := 0.0, 0.0, 1.0
			_, top := main.onTop([]Row{deal})
			for _, line := range rows {
				if fits, _ := main.covers(l.Covers, deal, child, line); !fits || len(top) == 0 && l.Bundle != "" && line[child.field(l.Bundle).Key] != nil {
					continue
				}
				if l.Worth != "" {
					worth = read(line, l.Worth)
				}
				n := read(line, l.Quantity)
				cost := n * read(line, l.Price) * worth
				if less, _ := line[child.field(l.Percent).Key].(float64); len(top) > 0 {
					cost *= 1 - less/100
				}
				units, value = units+n*read(line, l.Size), value+cost
			}
			if units <= tiny {
				continue
			}
			of := func(y Row, name string) float64 { n, _ := y[r.field(name).Key].(float64); return n }
			gives := func(y Row) float64 {
				if main.offOf(deal) > 0 {
					return main.offOf(y)
				}
				return of(y, p.Percent)
			}
			now := 0.0
			var next Row
			steps := main.stepped(&main.state, []Row{deal})
			if len(top) > 0 {
				// What the lines cost has this discount in it already. It counts from
				// what they cost before that.
				best, full := 0.0, value
				for _, y := range steps {
					before := value + main.offOf(y)
					if main.offOf(deal) <= 0 && gives(y) < 100 {
						before = value / (1 - gives(y)/100)
					}
					if gives(y) > best && units+tiny >= of(y, p.Buy) && before+0.005 >= of(y, p.Amount) {
						best, full = gives(y), before
					}
				}
				value = full
			}
			for _, y := range steps {
				if units+tiny >= of(y, p.Buy) && value+0.005 >= of(y, p.Amount) {
					now = max(now, gives(y))
				} else if next == nil && gives(y) > now {
					next = y
				}
			}
			if next == nil || gives(next) <= now {
				continue
			}
			out = append(out, Row{"promotion": deal["id"], "name": main.recordTitle(*r, deal), "units": max(0, of(next, p.Buy)-units),
				"amount": max(0, of(next, p.Amount)-value), "percent": of(next, p.Percent), "off": main.offOf(next)})
		}
	}
	return out
}
