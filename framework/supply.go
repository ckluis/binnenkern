package binnenkern

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Supply compares what is needed with what is there and what is coming, day
// by day, and says what to make and what to buy so that nothing runs out. What
// is made needs its parts earlier, so it works through a structure from top to
// bottom.
type Supply struct {
	Label string
	// Structure names the entry in Structures that says what things are made of.
	Structure string
	// Scope limits the items that are planned. Stock is what is there, Least is
	// what should stay, and Lot is the smallest amount worth ordering.
	Scope string `json:"Scope,omitempty"`
	Stock string
	Least string `json:"Least,omitempty"`
	Lot   string `json:"Lot,omitempty"`
	// Days is how long it takes to get an item. Made tells items that are made
	// here from those that are bought.
	Days string `json:"Days,omitempty"`
	Made string `json:"Made,omitempty"`
	// Given tells items that a customer brings. Nobody buys those, so the plan
	// says what to ask for.
	Given string `json:"Given,omitempty"`
	// Together puts needs of the same item within this many days in one order.
	Together int `json:"Together,omitempty"`
	// Needs take from the stock and Coming adds to it.
	Needs, Coming []Flowing
}

// Flowing is a list of open amounts. Date can be a path such as
// sol_sor_fk.sor_due, or several separated by commas. The first with a value
// counts. About names the link to the document people know it by.
type Flowing struct {
	Resource       string
	Scope          string `json:"Scope,omitempty"`
	Item, Quantity string
	Date           string `json:"Date,omitempty"`
	About          string `json:"About,omitempty"`
}

func (a *Engine) checkSupply() error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Supply)) {
		c := a.config.Supply[name]
		bad := func(why string) error { return fmt.Errorf("supply %s %s", name, why) }
		t, ok := a.config.Structures[c.Structure]
		if !ident.MatchString(name) || c.Label == "" || !ok || c.Together < 0 || c.Together > 90 {
			return bad("needs a label and a structure")
		}
		items := a.resource(a.resource(t.Resource).field(t.Item).Ref)
		if c.Scope != "" && a.config.Views[items.Route][c.Scope] == nil || !countable(items.field(c.Stock)) {
			return bad("needs the stock of its items")
		}
		for _, k := range []string{c.Least, c.Lot, c.Days} {
			if k != "" && !countable(items.field(k)) {
				return bad(fmt.Sprintf("names unknown field %s", k))
			}
		}
		if f := items.field(c.Made); c.Made != "" && (f == nil || f.Type != "boolean") {
			return bad("needs a yes/no field for what is made")
		}
		if f := items.field(c.Given); c.Given != "" && (f == nil || f.Type != "boolean") {
			return bad("needs a yes/no field for what customers bring")
		}
		if len(c.Needs) == 0 {
			return bad("needs something to plan for")
		}
		for _, x := range slices.Concat(c.Needs, c.Coming) {
			r := a.resource(x.Resource)
			item := r.fieldOrNil(x.Item)
			if item == nil || item.Ref != items.Route || !countable(r.field(x.Quantity)) || x.Scope != "" && a.config.Views[x.Resource][x.Scope] == nil {
				return bad(fmt.Sprintf("cannot read %s", x.Resource))
			}
			if about := r.field(x.About); x.About != "" && (about == nil || about.Ref == "") {
				return bad(fmt.Sprintf("needs a link in About of %s", x.Resource))
			}
			for _, path := range x.dates() {
				if f, _ := a.trace(r, path); f == nil || f.Type != "date" {
					return bad(fmt.Sprintf("needs a date instead of %s", path))
				}
			}
		}
	}
	return nil
}
func (x Flowing) dates() []string {
	return strings.FieldsFunc(x.Date, func(r rune) bool { return r == ',' || r == ' ' })
}

// planning answers one question about structures, supplies, capacity or load. Pages,
// the API and MCP ask it the same way, and nothing is changed by it.
func (a *Engine) planning(kind, name string, id, days int, quantity float64) (Row, error) {
	switch kind {
	case "structure":
		return a.exploded(name, id, quantity)
	case "supply":
		return a.proposals(name)
	case "load":
		return a.load(name, id, (days+6)/7)
	}
	if days == 0 {
		days = 14
	}
	return a.workload(name, days)
}
func planningPath(path string) (kind, name string, ok bool) {
	for prefix, kind := range map[string]string{"/api/structures/": "structure", "/api/supply/": "supply", "/api/capacity/": "capacity", "/api/load/": "load"} {
		if name, ok := strings.CutPrefix(path, prefix); ok {
			return kind, name, true
		}
	}
	return "", "", false
}

// quantityOf reads an amount from an address or a template. Zero means that
// none was given.
func quantityOf(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	}
	n, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
	return n
}

// planningTools offers only what this role can read.
func (a *Engine) planningTools() []Row {
	var out []Row
	add := func(kind, about string, names []string, fields Row, required ...string) {
		if len(names) == 0 {
			return
		}
		fields["name"] = Row{"type": "string", "enum": names}
		out = append(out, tool(kind, about, schema(fields, append([]string{"name"}, required...)...)))
	}
	var structures, supplies, capacities, loads []string
	for _, name := range slices.Sorted(maps.Keys(a.config.Structures)) {
		t := a.config.Structures[name]
		if r := a.resource(t.Resource); r != nil && a.resource(a.main().resource(t.Resource).field(t.Item).Ref) != nil {
			structures = append(structures, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Supply)) {
		c := a.config.Supply[name]
		t := a.main().config.Structures[c.Structure]
		if r := a.resource(a.main().resource(t.Resource).field(t.Item).Ref); r != nil && r.field(c.Stock) != nil {
			supplies = append(supplies, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Capacity)) {
		c := a.config.Capacity[name]
		if a.resource(c.Station) != nil && a.resource(a.main().resource(c.Work).field(c.Job).Ref) != nil {
			capacities = append(capacities, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(a.config.Loads)) {
		if a.resource(a.config.Loads[name].Work) != nil && a.resource(a.config.People.Resource) != nil {
			loads = append(loads, name)
		}
	}
	add("structure", "List everything a structure is made of, on every level, for a quantity: how much goes in, what is short and what it costs.", structures, Row{"id": Row{"type": "integer", "minimum": 1}, "quantity": Row{"type": "number", "exclusiveMinimum": 0}}, "id")
	add("supply", "Say what to make and what to buy, how much and by when, so that open orders can be met. Names the orders behind each proposal.", supplies, Row{})
	add("capacity", "Plan open work into the hours of each station. Says when each job is done, which ones are late, and how full each station is.", capacities, Row{"days": Row{"type": "integer", "minimum": 1, "maximum": ahead}})
	add("load", "Say how busy people are in the coming weeks: the hours each has after leave, holidays and shifts, and the open work that falls in them. The id is a group to choose the people by.", loads, Row{"id": Row{"type": "integer", "minimum": 1}, "days": Row{"type": "integer", "minimum": 1, "maximum": ahead}})
	return out
}

// flow is an amount that leaves or arrives on a day.
type flow struct {
	day      string
	quantity *big.Rat
	route    string
	id       int
	// parent is the proposal this need comes from, counted from 1.
	parent int
}

// proposal is something to make or to buy.
type proposal struct {
	item, structure int
	quantity        *big.Rat
	start, due      string
	reasons         []flow
	low             bool
}

// sooner is an order that arrives after it is needed.
type sooner struct {
	item int
	flow
	need string
}

func shift(day string, n int) string {
	t, ok := dated(day)
	if !ok {
		return day
	}
	return dayText(t.AddDate(0, 0, n))
}

func (a *Engine) supply(name string) ([]proposal, []sooner, error) {
	c, ok := a.config.Supply[name]
	if !ok {
		return nil, nil, fmt.Errorf("unknown supply %s", name)
	}
	s := &a.state
	t, e := a.structured(c.Structure, s)
	if e != nil {
		return nil, nil, e
	}
	today := a.day(0)
	collect := func(list []Flowing) map[int][]flow {
		out := map[int][]flow{}
		for _, x := range list {
			r := a.resource(x.Resource)
			item, quantity := r.field(x.Item).Key, r.field(x.Quantity).Key
			counts := a.inView(r, x.Scope)
			for _, row := range a.narrowed(s, x.Resource, x.Scope) {
				if n, _ := row[quantity].(float64); n <= 0 || counts != nil && !counts(row) || row[item] == nil {
					continue
				}
				f := flow{day: today, quantity: decimal(row[quantity]), route: x.Resource, id: num(row["id"])}
				for _, path := range x.dates() {
					if day, _ := a.follow(r, row, path).(string); day != "" {
						// What is late is needed now, and what should be here is expected now.
						f.day = max(day, today)
						break
					}
				}
				if x.About != "" {
					f.route, f.id = r.field(x.About).Ref, num(row[r.field(x.About).Key])
				}
				out[num(row[item])] = append(out[num(row[item])], f)
			}
		}
		return out
	}
	needs, coming := collect(c.Needs), collect(c.Coming)
	key := func(name string) string {
		if f := t.things.field(name); f != nil {
			return f.Key
		}
		return ""
	}
	stock, least, lot, days, made := key(c.Stock), key(c.Least), key(c.Lot), key(c.Days), key(c.Made)
	levels := t.depths()
	counts := a.inView(t.things, c.Scope)
	var items []Row
	for _, x := range a.narrowed(s, t.things.Route, c.Scope) {
		if counts == nil || counts(x) {
			items = append(items, x)
		}
	}
	slices.SortStableFunc(items, func(x, y Row) int { return cmp.Compare(levels[num(x["id"])], levels[num(y["id"])]) })
	var out []proposal
	var late []sooner
	for _, x := range items {
		id := num(x["id"])
		structure := 0
		if made == "" || x[made] == true {
			structure = num(x[t.usual])
		}
		wait := 0
		if days != "" {
			wait = max(0, num(x[days]))
		}
		keep := decimal(x[least])
		balance := new(big.Rat).Sub(decimal(x[stock]), keep)
		wants, comes := needs[id], coming[id]
		byDay := func(x, y flow) int {
			return cmp.Or(cmp.Compare(x.day, y.day), cmp.Compare(x.route, y.route), cmp.Compare(x.id, y.id))
		}
		slices.SortFunc(wants, byDay)
		slices.SortFunc(comes, byDay)
		first, next := len(out), 0
		// short covers what is missing on a day: an order that comes later is
		// asked for sooner, and the rest is proposed.
		short := func(day string, why *flow) {
			if balance.Sign() >= 0 {
				return
			}
			for next < len(comes) && balance.Sign() < 0 {
				balance.Add(balance, comes[next].quantity)
				if comes[next].day > day && why != nil {
					late = append(late, sooner{id, comes[next], day})
				}
				next++
			}
			if balance.Sign() >= 0 {
				return
			}
			missing := new(big.Rat).Neg(balance)
			last := len(out) - 1
			if last < first || c.Together == 0 && out[last].due != day || out[last].due < shift(day, -c.Together) {
				out = append(out, proposal{item: id, structure: structure, quantity: new(big.Rat), start: max(today, shift(day, -wait)), due: day, low: why == nil})
				last++
				if amount := decimal(x[lot]); missing.Cmp(amount) < 0 {
					missing = new(big.Rat).Set(amount)
				}
			}
			p := &out[last]
			p.quantity.Add(p.quantity, missing)
			if why != nil {
				p.reasons = append(p.reasons, *why)
			}
			balance.Add(balance, missing)
		}
		if len(wants) == 0 || wants[0].day > today {
			// Below the level that should stay, although nobody asks for it today.
			short(shift(today, wait), nil)
		}
		for i := range wants {
			for next < len(comes) && comes[next].day <= wants[i].day {
				balance.Add(balance, comes[next].quantity)
				next++
			}
			balance.Sub(balance, wants[i].quantity)
			short(wants[i].day, &wants[i])
		}
		for i := first; i < len(out); i++ {
			p := out[i]
			if p.structure == 0 {
				continue
			}
			of := s.find(t.Resource, p.structure)
			for _, line := range a.lineRows(*s, t.Lines, p.structure) {
				part := num(line[t.part])
				needs[part] = append(needs[part], flow{day: p.start, quantity: t.needs(of, line, p.quantity), route: t.things.Route, id: id, parent: i + 1})
			}
		}
	}
	return out, late, nil
}

// proposals is the plan for pages and API clients, the most urgent first.
func (a *Engine) proposals(name string) (Row, error) {
	full := a.main()
	list, late, e := full.supply(name)
	if e != nil {
		return nil, e
	}
	c := full.config.Supply[name]
	t, _ := full.structured(c.Structure, &full.state)
	own := a.resource(t.things.Route)
	if own == nil || own.field(c.Stock) == nil {
		return nil, forbidden
	}
	today := full.day(0)
	plainly := Field{Type: "number"}
	mention := func(route string, id int, quantity *big.Rat, day string) Row {
		row := Row{"route": route, "id": id, "quantity": plainly.round(quantity), "date": day, "title": "", "number": "", "href": ""}
		if r := full.resource(route); r != nil {
			row["number"] = numberOf(r, id)
		}
		if a.reads(route, id) {
			row["title"], row["href"] = a.recordTitle(*a.resource(route), a.state.find(route, id)), a.recordPath(route, id)
		}
		return row
	}
	item := func(id int) Row {
		x := a.state.find(t.things.Route, id)
		return Row{"item": id, "title": a.recordTitle(*own, x), "href": a.recordPath(t.things.Route, id), "row": a.context(*own, x, 1)}
	}
	out := Row{"label": c.Label, "today": today}
	rows, earlier := []Row{}, []Row{}
	for i, p := range list {
		if a.state.find(t.things.Route, p.item) == nil {
			continue
		}
		row := item(p.item)
		kind, wait := "buy", 0
		if p.structure > 0 {
			kind = "make"
		} else if f := t.things.field(c.Given); f != nil && full.state.find(t.things.Route, p.item)[f.Key] == true {
			kind = "ask"
		}
		if f := t.things.field(c.Days); f != nil {
			wait = max(0, num(full.state.find(t.things.Route, p.item)[f.Key]))
		}
		reasons := []Row{}
		for _, why := range p.reasons {
			reasons = append(reasons, mention(why.route, why.id, why.quantity, why.day))
		}
		maps.Copy(row, Row{"number": i + 1, "kind": kind, "structure": p.structure, "quantity": plainly.round(p.quantity), "start": p.start, "due": p.due, "ready": max(p.due, shift(p.start, wait)), "late": p.due < shift(today, wait), "low": p.low, "reasons": reasons})
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(x, y Row) int {
		return cmp.Or(cmp.Compare(plain(x["start"]), plain(y["start"])), cmp.Compare(plain(x["due"]), plain(y["due"])))
	})
	for _, x := range late {
		if a.state.find(t.things.Route, x.item) == nil {
			continue
		}
		row := item(x.item)
		maps.Copy(row, mention(x.route, x.id, x.quantity, x.day))
		row["name"], row["need"] = item(x.item)["title"], x.need
		earlier = append(earlier, row)
	}
	out["rows"], out["sooner"] = rows, earlier
	return out, nil
}
