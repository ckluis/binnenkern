package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
)

// Structure describes things that are made of other things: a product and its
// parts, a dish and its ingredients. A part can have a structure of its own,
// so amounts and costs work through every level.
type Structure struct {
	Label string
	// Resource holds one way to make an item. Item links to what it makes and
	// Makes is how many come out at once.
	Resource, Item, Makes string
	// Usual is the link on an item to the structure it is normally made with.
	Usual string
	// Lines are the parts: Part links to the item, Quantity is how much goes in
	// for Makes. Extra adds a share in percent for waste, and Whole names a
	// yes/no field that rounds the amount up to whole units.
	Lines, Part, Quantity string
	Extra                 string `json:"Extra,omitempty"`
	Whole                 string `json:"Whole,omitempty"`
	// Price is what one unit of a bought item costs. Stock is what is free.
	Price string `json:"Price,omitempty"`
	Stock string `json:"Stock,omitempty"`
	Work  *Labor `json:"Work,omitempty"`
	// Overhead of this level: Share is a percentage of what the parts cost, and
	// Unit an amount for each unit that is made. Both are fields of Resource.
	Share string `json:"Share,omitempty"`
	Unit  string `json:"Unit,omitempty"`
}

// Labor is the work a structure takes. Setup and Each are minutes: once per
// run, and for every unit that is made. Rate is a field of the station, for
// one hour, and Overhead is another one, for what an hour costs beside the work.
type Labor struct {
	Lines, Station, Rate, Each string
	Setup                      string `json:"Setup,omitempty"`
	Overhead                   string `json:"Overhead,omitempty"`
}

// maximumLevels keeps a structure readable and stops one that contains itself.
const maximumLevels = 12

func (a *Engine) checkStructures() error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Structures)) {
		t := a.config.Structures[name]
		bad := func(why string) error { return fmt.Errorf("structure %s %s", name, why) }
		r, lines := a.resource(t.Resource), a.resource(t.Lines)
		if !ident.MatchString(name) || t.Label == "" || r == nil || lines == nil || a.config.Lines[t.Lines].Parent != t.Resource {
			return bad("needs a label, a resource and its lines")
		}
		item := r.field(t.Item)
		if item == nil || item.Ref == "" || item.Optional || item.protected() || !countable(r.field(t.Makes)) {
			return bad("needs a link to what it makes and how many")
		}
		things := a.resource(item.Ref)
		if f := things.fieldOrNil(t.Usual); f == nil || f.Ref != t.Resource || !f.Optional {
			return bad(fmt.Sprintf("needs an optional link from %s to the usual one", item.Ref))
		}
		if f := lines.field(t.Part); f == nil || f.Ref != item.Ref || f.protected() || !countable(lines.field(t.Quantity)) || t.Extra != "" && !countable(lines.field(t.Extra)) {
			return bad("needs lines with a part and a quantity")
		}
		if f := lines.field(t.Whole); t.Whole != "" && (f == nil || f.Type != "boolean") {
			return bad("needs a yes/no field for whole units")
		}
		if t.Price != "" && !countable(things.field(t.Price)) || t.Stock != "" && !countable(things.field(t.Stock)) {
			return bad("names an unknown price or stock")
		}
		if t.Share != "" && !countable(r.field(t.Share)) || t.Unit != "" && !countable(r.field(t.Unit)) {
			return bad("names an unknown overhead")
		}
		if w := t.Work; w != nil {
			steps := a.resource(w.Lines)
			station := steps.fieldOrNil(w.Station)
			if a.config.Lines[w.Lines].Parent != t.Resource || station == nil || station.Ref == "" || !countable(a.resource(station.Ref).fieldOrNil(w.Rate)) || w.Overhead != "" && !countable(a.resource(station.Ref).fieldOrNil(w.Overhead)) || !countable(steps.field(w.Each)) || w.Setup != "" && !countable(steps.field(w.Setup)) {
				return bad("needs lines of work with a station, its rate and the minutes for each unit")
			}
		}
	}
	return nil
}

// countable tells whether a field holds a number that rules can count with.
func countable(f *Field) bool { return numeric(f) && !f.protected() }

// structure is one definition with its fields looked up.
type structure struct {
	Structure
	a                            *Engine
	s                            *State
	things                       *Resource
	item, makes, usual           string
	part, quantity, extra, whole string
	price, stock                 string
	station, rate, setup, each   string
	stations, overhead           string
	share, unit                  string
	money                        Field
}

func (a *Engine) structured(name string, s *State) (*structure, error) {
	t, ok := a.config.Structures[name]
	if !ok {
		return nil, fmt.Errorf("unknown structure %s", name)
	}
	r, lines := a.resource(t.Resource), a.resource(t.Lines)
	key := func(r *Resource, name string) string {
		if f := r.fieldOrNil(name); f != nil {
			return f.Key
		}
		return ""
	}
	things := a.resource(r.field(t.Item).Ref)
	out := &structure{Structure: t, a: a, s: s, things: things, item: key(r, t.Item), makes: key(r, t.Makes), usual: key(things, t.Usual),
		part: key(lines, t.Part), quantity: key(lines, t.Quantity), extra: key(lines, t.Extra), whole: key(lines, t.Whole),
		price: key(things, t.Price), stock: key(things, t.Stock), share: key(r, t.Share), unit: key(r, t.Unit), money: Field{Type: "number"}}
	if f := things.field(t.Price); f != nil {
		out.money = *f
	}
	if w := t.Work; w != nil {
		steps := a.resource(w.Lines)
		out.stations = steps.field(w.Station).Ref
		out.station, out.setup, out.each, out.rate = key(steps, w.Station), key(steps, w.Setup), key(steps, w.Each), key(a.resource(out.stations), w.Rate)
		out.overhead = key(a.resource(out.stations), w.Overhead)
	}
	return out, nil
}

// overheads tells whether anything besides parts and work costs money.
func (t *structure) overheads() bool { return t.share+t.unit+t.overhead != "" }

// needs is how much of a part goes into a quantity.
func (t *structure) needs(of, line Row, quantity *big.Rat) *big.Rat {
	made := decimal(of[t.makes])
	if made.Sign() <= 0 {
		made = big.NewRat(1, 1)
	}
	n := new(big.Rat).Mul(decimal(line[t.quantity]), quantity)
	n.Quo(n, made)
	if t.extra != "" {
		n.Mul(n, new(big.Rat).Add(big.NewRat(1, 1), new(big.Rat).Quo(decimal(line[t.extra]), big.NewRat(100, 1))))
	}
	if t.whole != "" && line[t.whole] == true {
		n = ceil(n)
	}
	return n
}

// explodedPart is one row of an exploded structure.
type explodedPart struct {
	level                  int
	item, of, structure    int
	quantity, short        *big.Rat
	price, material, labor *big.Rat
	hours, overhead        *big.Rat
	loops                  bool
}

// cost is everything together.
func (p *explodedPart) cost() *big.Rat {
	return new(big.Rat).Add(new(big.Rat).Add(p.material, p.labor), p.overhead)
}

// explode walks through every level below a structure. It returns the parts
// from top to bottom, with what the parts and the work of the top cost.
func (t *structure) explode(id int, quantity *big.Rat, level int, above map[int]bool) ([]explodedPart, explodedPart) {
	of := t.s.find(t.Resource, id)
	top := explodedPart{item: num(of[t.item]), structure: id, quantity: quantity, material: new(big.Rat), labor: new(big.Rat), hours: new(big.Rat), overhead: new(big.Rat)}
	if of == nil || above[top.item] || level > maximumLevels {
		top.loops = of != nil
		return nil, top
	}
	above = maps.Clone(above)
	if above == nil {
		above = map[int]bool{}
	}
	above[top.item] = true
	var rows []explodedPart
	parts := new(big.Rat)
	for _, line := range t.a.lineRows(*t.s, t.Lines, id) {
		x := t.s.find(t.things.Route, num(line[t.part]))
		p := explodedPart{level: level, item: num(line[t.part]), of: id, quantity: t.needs(of, line, quantity), structure: num(x[t.usual]), labor: new(big.Rat), hours: new(big.Rat), overhead: new(big.Rat)}
		p.price = decimal(x[t.price])
		var below []explodedPart
		if p.structure > 0 {
			var sum explodedPart
			below, sum = t.explode(p.structure, p.quantity, level+1, above)
			p.loops = sum.loops
			p.material, p.labor, p.hours, p.overhead = sum.material, sum.labor, sum.hours, sum.overhead
			if p.quantity.Sign() > 0 {
				p.price = new(big.Rat).Quo(sum.cost(), p.quantity)
			}
		} else {
			p.material = new(big.Rat).Mul(p.price, p.quantity)
		}
		top.material.Add(top.material, p.material)
		top.labor.Add(top.labor, p.labor)
		top.hours.Add(top.hours, p.hours)
		top.overhead.Add(top.overhead, p.overhead)
		if t.share != "" {
			// A part that is made costs its work and overhead as well.
			parts.Add(parts, p.cost())
		}
		top.loops = top.loops || p.loops
		rows = append(append(rows, p), below...)
	}
	if t.Work != nil {
		for _, step := range t.a.lineRows(*t.s, t.Work.Lines, id) {
			minutes := new(big.Rat).Mul(decimal(step[t.each]), quantity)
			if t.setup != "" {
				minutes.Add(minutes, decimal(step[t.setup]))
			}
			hours := minutes.Quo(minutes, big.NewRat(60, 1))
			top.hours.Add(top.hours, hours)
			station := t.s.find(t.stations, num(step[t.station]))
			top.labor.Add(top.labor, new(big.Rat).Mul(hours, decimal(station[t.rate])))
			if t.overhead != "" {
				top.overhead.Add(top.overhead, new(big.Rat).Mul(hours, decimal(station[t.overhead])))
			}
		}
	}
	if t.share != "" {
		top.overhead.Add(top.overhead, parts.Quo(parts.Mul(parts, decimal(of[t.share])), big.NewRat(100, 1)))
	}
	if t.unit != "" {
		top.overhead.Add(top.overhead, new(big.Rat).Mul(quantity, decimal(of[t.unit])))
	}
	return rows, top
}

// unlooped refuses a structure that contains the item it makes, on any level.
// It looks at a changed structure, and at an item with another usual one.
func (a *Engine) unlooped(s *State, r Resource, x Row) error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Structures)) {
		t, e := a.structured(name, s)
		if e != nil {
			return e
		}
		id, item := num(x["id"]), num(x[t.item])
		if r.Route == t.things.Route {
			id, item = num(x[t.usual]), num(x["id"])
		} else if r.Route != t.Resource {
			continue
		}
		if id == 0 {
			continue
		}
		if made := num(s.find(t.Resource, id)[t.item]); r.Route == t.things.Route && made != item {
			return fmt.Errorf("%s makes something else", a.recordTitle(*a.resource(t.Resource), s.find(t.Resource, id)))
		}
		if via := t.path(id, item, map[int]bool{}, 1); via > 0 {
			title := func(id int) string { return a.recordTitle(*t.things, s.find(t.things.Route, id)) }
			if via == item {
				return fmt.Errorf("%s cannot be a part of itself", title(item))
			}
			return fmt.Errorf("%s cannot be a part here, because it is made of %s", title(via), title(item))
		}
	}
	return nil
}

// path finds the part through which a structure leads back to an item.
func (t *structure) path(id, item int, seen map[int]bool, level int) int {
	if seen[id] || level > maximumLevels || id == 0 {
		return 0
	}
	seen[id] = true
	for _, line := range t.a.lineRows(*t.s, t.Lines, id) {
		part := num(line[t.part])
		if part == item {
			return part
		}
		if t.path(num(t.s.find(t.things.Route, part)[t.usual]), item, seen, level+1) > 0 {
			return part
		}
	}
	return 0
}

// depths gives the level at which each item is needed, counted from the top.
// Whatever is made of an item comes before it.
func (t *structure) depths() map[int]int {
	out := map[int]int{}
	var visit func(item, level int)
	visit = func(item, level int) {
		if level > maximumLevels || out[item] >= level && level > 0 {
			return
		}
		out[item] = max(out[item], level)
		id := num(t.s.find(t.things.Route, item)[t.usual])
		if id == 0 {
			return
		}
		for _, line := range t.a.lineRows(*t.s, t.Lines, id) {
			visit(num(line[t.part]), level+1)
		}
	}
	for _, x := range t.s.all(t.things.Route) {
		if x[t.usual] != nil && out[num(x["id"])] == 0 {
			visit(num(x["id"]), 0)
		}
	}
	return out
}

// exploded is what pages and API clients see. Costs are left out for a role
// that cannot see the price of an item, and parts it cannot read have no name.
func (a *Engine) exploded(name string, id int, quantity float64) (Row, error) {
	full := a.main()
	t, e := full.structured(name, &full.state)
	if e != nil {
		return nil, e
	}
	if a.resource(t.Resource) == nil || a.state.find(t.Resource, id) == nil || a.resource(t.things.Route) == nil {
		return nil, missing
	}
	of := full.state.find(t.Resource, id)
	if quantity <= 0 {
		quantity, _ = of[t.makes].(float64)
	}
	if quantity <= 0 || quantity > 1e9 || math.IsNaN(quantity) {
		return nil, fmt.Errorf("use a quantity above zero")
	}
	own := a.resource(t.things.Route)
	costs := t.price != "" && own.byKey(t.price) != nil
	stocks := t.stock != "" && own.byKey(t.stock) != nil
	rows, top := t.explode(id, decimal(quantity), 1, nil)
	left := map[int]*big.Rat{}
	plainly := Field{Type: "number"}
	list := []Row{}
	waits := 0
	for _, p := range rows {
		x := full.state.find(t.things.Route, p.item)
		row := Row{"level": p.level, "item": p.item, "structure": p.structure, "of": p.of, "quantity": plainly.round(p.quantity), "loops": p.loops, "row": Row{}, "title": numberOf(t.things, p.item), "href": ""}
		if a.state.find(t.things.Route, p.item) != nil {
			row["title"], row["href"] = a.recordTitle(*own, x), a.recordPath(t.things.Route, p.item)
			row["row"] = a.context(*own, a.state.find(t.things.Route, p.item), 2)
		}
		if stocks {
			// Two lines with the same part share what is there.
			if left[p.item] == nil {
				left[p.item] = new(big.Rat).Set(decimal(x[t.stock]))
			}
			short := new(big.Rat).Sub(p.quantity, left[p.item])
			if short.Sign() <= 0 {
				left[p.item].Sub(left[p.item], p.quantity)
				short = new(big.Rat)
			} else {
				left[p.item] = new(big.Rat)
			}
			row["free"], row["short"] = plainly.round(decimal(x[t.stock])), plainly.round(short)
			if p.level == 1 && short.Sign() > 0 {
				waits++
			}
		}
		if costs {
			row["price"], row["material"], row["labor"] = t.money.round(p.price), t.money.round(p.material), t.money.round(p.labor)
			row["cost"] = t.money.round(p.cost())
			if t.overheads() {
				row["overhead"] = t.money.round(p.overhead)
			}
		}
		list = append(list, row)
	}
	out := Row{"id": id, "item": top.item, "quantity": quantity, "rows": list, "hours": plainly.round(top.hours), "loops": top.loops, "short": waits, "levels": 0}
	for _, p := range rows {
		out["levels"] = max(out["levels"].(int), p.level)
	}
	if costs {
		sum := top.cost()
		out["material"], out["labor"], out["cost"] = t.money.round(top.material), t.money.round(top.labor), t.money.round(sum)
		if t.overheads() {
			out["overhead"] = t.money.round(top.overhead)
		}
		out["each"] = t.money.round(new(big.Rat).Quo(sum, decimal(quantity)))
	}
	return out, nil
}

// usedIn lists the structures that name an item as a part, nearest first by
// title. Whether they are still in use is for the page to say.
func (a *Engine) usedIn(name string, item int) ([]Row, error) {
	full := a.main()
	t, e := full.structured(name, &full.state)
	if e != nil {
		return nil, e
	}
	r := a.resource(t.Resource)
	if r == nil {
		return nil, nil
	}
	link := full.resource(t.Lines).field(full.config.Lines[t.Lines].Link).Key
	seen := map[int]bool{}
	var out []Row
	for _, line := range full.state.where(t.Lines, t.part, float64(item)) {
		id := num(line[link])
		x := a.state.find(t.Resource, id)
		if x == nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, a.context(*r, x, 1))
	}
	slices.SortFunc(out, func(x, y Row) int { return cmp.Compare(num(x[r.prefix()+"_id"]), num(y[r.prefix()+"_id"])) })
	return out, nil
}

func ceil(v *big.Rat) *big.Rat {
	whole, rest := new(big.Int).DivMod(v.Num(), v.Denom(), new(big.Int))
	if rest.Sign() > 0 {
		whole.Add(whole, big.NewInt(1))
	}
	return new(big.Rat).SetInt(whole)
}
