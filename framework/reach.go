package binnenkern

import (
	"maps"
	"math/big"
	"slices"
	"strings"
)

// Trail lets a line rule find records about every number that a source reaches,
// such as the customers of a batch and of all that was made from it. Of names
// the trace, and the Link of the rule names the number on those records. The
// source is a number itself, or By links the moves to it, such as a receipt.
// Deep names a yes or no of the new document. With no, the trail stops at the
// first numbers.
type Trail struct {
	Of   string
	By   string `json:"By,omitempty"`
	Deep string `json:"Deep,omitempty"`
}

// checkTrail accepts a trail from a source to records with a link to a number.
func (a *Engine) checkTrail(r *Resource, rule LineRule, link *Field) bool {
	c, ok := a.config.Traces[rule.Trail.Of]
	if !ok || len(rule.Match) != 0 || link == nil || link.protected() || (link.Key != "id" || rule.Each != c.Numbers.Resource) && link.Ref != c.Numbers.Resource {
		return false
	}
	if rule.Trail.By == "" {
		if r.Route != c.Numbers.Resource {
			return false
		}
	} else if f := a.resource(c.Moves.Resource).fieldOrNil(rule.Trail.By); f == nil || f.protected() || f.Ref != r.Route {
		return false
	}
	if rule.Trail.Deep == "" {
		return true
	}
	f := a.resource(a.config.Lines[rule.Into].Parent).fieldOrNil(rule.Trail.Deep)
	return f != nil && f.Type == "boolean" && !f.protected()
}

// trailOf lists the numbers a rule is about, the nearest first.
func (a *Engine) trailOf(s *State, source record, rule LineRule, values Row) []int {
	t := a.tracing(rule.Trail.Of)
	starts := []int{num(source.row["id"])}
	if rule.Trail.By != "" {
		starts = t.brought(s, rule.Trail.By, source.row["id"])
	}
	if rule.Trail.Deep != "" {
		document := a.unsaved(rule, values)
		if document.row[document.resource.field(rule.Trail.Deep).Key] != true {
			return starts
		}
	}
	out := slices.Clone(starts)
	for _, x := range t.follow(s, starts, true) {
		out = append(out, x.number)
	}
	return out
}

// brought lists the numbers that came in with a document. One that went back
// later still belongs to it.
func (t *tracing) brought(s *State, link string, id any) []int {
	var out []int
	e := t.entries
	for _, m := range s.where(t.moves.Route, t.moves.field(link).Key, id) {
		for _, x := range s.where(e.Route, e.field(t.Entries.Move).Key, m["id"]) {
			n := num(x[e.field(t.Entries.Number).Key])
			if decimal(x[e.field(t.Entries.In).Key]).Sign() > 0 && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// tally is how much of one number a move brought in, or took out below zero.
type tally struct {
	number int
	sum    *big.Rat
}

// amounts reads what a move did with each number. Stock from before its item had
// numbers gets one on the way out. That is written down as something that came
// in, which it did not, and as something the stand-in lost.
func (t *tracing) amounts(s *State, m Row) []tally {
	e := t.entries
	rows := s.where(e.Route, e.field(t.Entries.Move).Key, m["id"])
	named := new(big.Rat)
	leaves := decimal(m[t.moves.field(t.Moves.Out).Key]).Sign() > 0 && !t.has(m, t.Counts)
	var out []tally
	for _, x := range rows {
		in, gone := decimal(x[e.field(t.Entries.In).Key]), decimal(x[e.field(t.Entries.Out).Key])
		if leaves {
			named.Add(named, in)
			in = new(big.Rat)
		}
		k, net := num(x[e.field(t.Entries.Number).Key]), new(big.Rat).Sub(in, gone)
		if i := slices.IndexFunc(out, func(a tally) bool { return a.number == k }); i >= 0 {
			out[i].sum.Add(out[i].sum, net)
		} else {
			out = append(out, tally{k, net})
		}
	}
	if named.Sign() > 0 {
		for _, x := range out {
			if n := s.find(t.numbers.Route, x.number); n != nil && t.open(n) {
				x.sum.Add(x.sum, named)
			}
		}
	}
	return out
}

// movesOf lists the moves of a document that turns goods into others, with those
// that took something of it back.
func (t *tracing) movesOf(s *State, p passage) []Row {
	moves := slices.Clone(s.where(t.moves.Route, p.link.Key, p.id))
	for _, path := range slices.Sorted(maps.Values(t.Undone)) {
		if f, _ := t.full().trace(t.moves, path); f == nil || f.Ref != p.link.Ref {
			continue
		}
		for _, m := range t.full().leading(s, t.moves, path, p.id) {
			if m[p.link.Key] != p.id {
				moves = append(moves, m)
			}
		}
	}
	return moves
}

// passage is a document that turns goods into others.
type passage struct {
	link *Field
	id   any
}

// passages lists the documents a number went through, the oldest first.
func (t *tracing) passages(s *State, number int) []passage {
	var out []passage
	e := t.entries
	for _, entry := range s.where(e.Route, e.field(t.Entries.Number).Key, float64(number)) {
		m := s.find(t.moves.Route, num(entry[e.field(t.Entries.Move).Key]))
		if m == nil {
			continue
		}
		for _, name := range t.Through {
			f := t.moves.field(name)
			if id := m[f.Key]; id != nil && !slices.ContainsFunc(out, func(p passage) bool { return p.link.Key == f.Key && p.id == id }) {
				out = append(out, passage{f, id})
			}
		}
	}
	return out
}

// sums adds up what each number brought into a document's result, or was used
// for it, with the last move of each.
func (t *tracing) sums(s *State, p passage) (map[int]*big.Rat, map[int]Row) {
	sums, about := map[int]*big.Rat{}, map[int]Row{}
	for _, m := range t.movesOf(s, p) {
		for _, x := range t.amounts(s, m) {
			if sums[x.number] == nil {
				sums[x.number] = new(big.Rat)
			}
			sums[x.number].Add(sums[x.number], x.sum)
			about[x.number] = m
		}
	}
	return sums, about
}

// summer remembers those sums, since many numbers can share a document.
func (t *tracing) summer(s *State) func(passage) (map[int]*big.Rat, map[int]Row) {
	type found struct {
		sums  map[int]*big.Rat
		about map[int]Row
	}
	known := map[string]found{}
	return func(p passage) (map[int]*big.Rat, map[int]Row) {
		key := p.link.Key + " " + plain(p.id)
		x, ok := known[key]
		if !ok {
			x.sums, x.about = t.sums(s, p)
			known[key] = x
		}
		return x.sums, x.about
	}
}

// hop is one number that a trail came to.
type hop struct {
	number, from, depth int
	quantity            *big.Rat
	date                any
	passage
}

// follow walks from numbers to what they went into, or to what they were made
// from, however many steps. Each number appears once.
func (t *tracing) follow(s *State, starts []int, into bool) []hop {
	var out []hop
	seen, next := map[int]bool{}, starts
	known := t.summer(s)
	for _, n := range starts {
		seen[n] = true
	}
	want := 1
	if !into {
		want = -1
	}
	for depth := 1; len(next) > 0; depth++ {
		from := next
		next = nil
		for _, n := range from {
			for _, p := range t.passages(s, n) {
				// What went in and did not come back is an ingredient. What came out
				// is a result.
				sums, about := known(p)
				if sums[n] == nil || sums[n].Sign() != -want {
					continue
				}
				for _, k := range slices.Sorted(maps.Keys(sums)) {
					if seen[k] || sums[k].Sign() != want || t.standsIn(s, k) {
						continue
					}
					seen[k] = true
					next = append(next, k)
					out = append(out, hop{k, n, depth, new(big.Rat).Abs(sums[k]), about[k][t.moves.field(t.Moves.Date).Key], p})
				}
			}
		}
	}
	return out
}

// standsIn tells whether a number is the one for stock without a number. Units of
// it have nothing in common, so no trail leads through it.
func (t *tracing) standsIn(s *State, number int) bool {
	x := s.find(t.numbers.Route, number)
	return x != nil && t.open(x)
}

func (t *tracing) in(view string, x Row) bool {
	return t.full().eligible(Action{Resource: t.numbers.Route, Scope: view}, x)
}

// called tells whether a number hands its hold on to what is made from it.
func (t *tracing) called(x Row) bool { return t.Passes != nil && x != nil && t.in(t.Passes.From, x) }

// passAction marks a hold that a number hands on. The lifecycle names the
// actions of people, and none of them ran on this number.
const passAction = "@pass"

// pass puts what came out of a document on hold when it used such a number.
func (t *tracing) pass(s *State, move Row, enter []lot) error {
	if t.Passes == nil || len(enter) == 0 {
		return nil
	}
	for _, name := range t.Through {
		f := t.moves.field(name)
		if move[f.Key] == nil {
			continue
		}
		sums, _ := t.sums(s, passage{f, move[f.Key]})
		if !slices.ContainsFunc(slices.Collect(maps.Keys(sums)), func(k int) bool {
			return sums[k].Sign() < 0 && t.called(s.find(t.numbers.Route, k))
		}) {
			continue
		}
		for _, l := range enter {
			x := s.find(t.numbers.Route, num(l.row["id"]))
			// What only came back unused was not made here.
			if x == nil || t.open(x) || t.in(t.Numbers.Held, x) || sums[num(x["id"])].Sign() <= 0 {
				continue
			}
			values := maps.Clone(t.Passes.Set)
			values[t.numbers.prefix()+"_version"] = x["version"]
			if _, e := t.full().applyOperation(s, *t.numbers, num(x["id"]), values, false, passAction); e != nil {
				return e
			}
		}
	}
	return nil
}

// asSeen reads one record as the role of this engine sees it, or nil.
func (a *Engine) asSeen(route string, id any) Row {
	if r := a.resource(route); r != nil {
		if row := a.state.find(route, num(id)); row != nil {
			return a.context(*r, row, 0)
		}
	}
	return nil
}

// numberTrail follows one number across the documents that turn goods into
// others: what it went into, and what it was made from, however many steps.
func (a *Engine) numberTrail(name string, id int) (Row, error) {
	reach, e := a.numberReach(name, "", id)
	if e != nil {
		return nil, e
	}
	return Row{"id": id, "into": reach["into"], "from": reach["from"]}, nil
}

// numberReach follows a number, or all that a document brought in, both ways.
// Besides the numbers it lists every document that used one of them on the way
// down, with what came out of it without a number, who holds any of them, and
// where they and what they were made from came from. Hidden counts the numbers
// that a role cannot see, and unseen what is with parties it cannot see.
func (a *Engine) numberReach(name, by string, id int) (Row, error) {
	t := a.tracing(name)
	if t == nil || a.resource(t.numbers.Route) == nil {
		return nil, missing
	}
	s := &t.full().state
	starts, plainly := []int{id}, []Row{}
	if by == "" {
		if a.state.find(t.numbers.Route, id) == nil {
			return nil, missing
		}
	} else {
		f := t.moves.field(by)
		if f == nil || f.Ref == "" || a.resource(f.Ref) == nil || a.state.find(f.Ref, id) == nil {
			return nil, missing
		}
		starts = t.brought(s, by, float64(id))
		plainly = a.unnumbered(t, s, passage{f, float64(id)})
	}
	hidden := map[int]bool{}
	number := func(n int) Row {
		x := a.asSeen(t.numbers.Route, float64(n))
		if x == nil {
			hidden[n] = true
		}
		return x
	}
	holders := t.holders(s)
	first := []Row{}
	for _, n := range starts {
		if x := number(n); x != nil {
			first = append(first, Row{"depth": 0, "number": x, "out": holders.count(n)})
		}
	}
	about := func(row Row, p passage) Row {
		if x := a.asSeen(p.link.Ref, p.id); x != nil {
			row["about"], row["route"] = x, p.link.Ref
		}
		return row
	}
	list := func(steps []hop) []Row {
		out := []Row{}
		for _, x := range steps {
			if row := number(x.number); row != nil {
				out = append(out, about(Row{"depth": x.depth, "number": row, "from": x.from, "quantity": asNumber(x.quantity), "date": x.date, "out": holders.count(x.number)}, x.passage))
			}
		}
		return out
	}
	into := t.follow(s, starts, true)
	uses := []Row{}
	all := slices.Clone(starts)
	for _, x := range into {
		all = append(all, x.number)
	}
	known := t.summer(s)
	// loose is all that came out without a number, once for each document.
	loose, counted := []Row{}, map[string]bool{}
	for _, n := range all {
		for _, p := range t.passages(s, n) {
			sums, _ := known(p)
			if sums[n] == nil || sums[n].Sign() >= 0 {
				continue
			}
			ends := a.unnumbered(t, s, p)
			if key := p.link.Key + " " + plain(p.id); !counted[key] {
				counted[key] = true
				for _, end := range ends {
					if i := slices.IndexFunc(loose, func(x Row) bool { return num(x["item"].(Row)["id"]) == num(end["item"].(Row)["id"]) }); i >= 0 {
						loose[i]["quantity"] = asNumber(new(big.Rat).Add(decimal(loose[i]["quantity"]), decimal(end["quantity"])))
					} else {
						loose = append(loose, maps.Clone(end))
					}
				}
			}
			x := number(n)
			if x == nil {
				continue
			}
			made := false
			for _, v := range sums {
				made = made || v.Sign() > 0
			}
			uses = append(uses, about(Row{"number": x, "quantity": asNumber(new(big.Rat).Neg(sums[n])), "made": made, "loose": ends}, p))
		}
	}
	from := t.follow(s, starts, false)
	origins := []Row{}
	sources := slices.Clone(starts)
	for _, x := range from {
		sources = append(sources, x.number)
	}
	for _, n := range sources {
		if x := number(n); x != nil {
			for _, o := range t.origins(s, n) {
				o["number"], o["move"] = x, a.asSeen(t.moves.Route, o["move"])
				origins = append(origins, o)
			}
		}
	}
	out := Row{"id": id, "start": first, "into": list(into), "from": list(from), "uses": uses, "loose": loose, "without": plainly, "origins": origins, "hidden": len(hidden)}
	maps.Copy(out, a.withParties(holders, all))
	return out, nil
}

// withParties lists who holds any of some numbers, as far as a role may see.
func (a *Engine) withParties(h holders, numbers []int) Row {
	t := h.t
	parties, unknown, unseen, unsure := []Row{}, new(big.Rat), new(big.Rat), new(big.Rat)
	for _, n := range numbers {
		for _, maybe := range h.at(n).maybe {
			unsure.Add(unsure, maybe)
		}
	}
	for _, x := range h.of(numbers) {
		if x.party == nil {
			unknown.Add(unknown, x.sum)
			continue
		}
		who := a.asSeen(t.entries.field(t.Parties.Field).Ref, x.party)
		if who == nil {
			unseen.Add(unseen, x.sum)
			continue
		}
		list := []Row{}
		for _, n := range x.numbers {
			if number := a.asSeen(t.numbers.Route, float64(n.number)); number != nil {
				list = append(list, Row{"number": number, "quantity": asNumber(n.quantity)})
			}
		}
		parties = append(parties, Row{"id": x.party, "party": who, "quantity": asNumber(x.sum), "numbers": list})
	}
	return Row{"parties": parties, "unknown": asNumber(unknown), "unseen": asNumber(unseen), "unsure": asNumber(unsure)}
}

// numberHolders tells who holds the numbers that some records name now, such
// as those of a recall.
func (a *Engine) numberHolders(name string, rows []Row, field string) (Row, error) {
	t := a.tracing(name)
	if t == nil || a.resource(t.numbers.Route) == nil {
		return nil, missing
	}
	var numbers []int
	for _, x := range rows {
		if n := num(x[field]); n > 0 && !slices.Contains(numbers, n) && a.state.find(t.numbers.Route, n) != nil {
			numbers = append(numbers, n)
		}
	}
	return a.withParties(t.holders(&t.full().state), numbers), nil
}

// origins lists what brought a number in from outside: not what it was made
// from, and not what came back or moved.
func (t *tracing) origins(s *State, number int) []Row {
	var out []Row
	e := t.entries
	for _, x := range s.where(e.Route, e.field(t.Entries.Number).Key, float64(number)) {
		in, id := decimal(x[e.field(t.Entries.In).Key]), x[e.field(t.Entries.Move).Key]
		if in.Sign() <= 0 {
			continue
		}
		row := Row{"move": id, "quantity": asNumber(in), "date": nil}
		if m := s.find(t.moves.Route, num(id)); m != nil {
			if decimal(m[t.moves.field(t.Moves.Out).Key]).Sign() > 0 && !t.has(m, t.Counts) {
				// It was here before its item had numbers.
				row["move"], row["before"] = nil, true
				out = append(out, row)
				continue
			}
			if t.has(m, t.Through) || t.has(m, slices.Collect(maps.Keys(t.Back))) {
				continue
			}
			row["date"] = m[t.moves.field(t.Moves.Date).Key]
		}
		out = append(out, row)
	}
	return out
}

// holders finds who holds numbers that left, and remembers it per number.
type holders struct {
	t     *tracing
	s     *State
	known map[int]*held
}

// held is what each party can have of one number. Maybe is how much of that came
// back without a word on who had it. It counts as back, but it takes nobody off
// the list: better one letter too many than a customer who hears nothing.
type held struct {
	by, maybe map[any]*big.Rat
}

func (h *held) of(who any) (has, maybe *big.Rat) {
	if h.by[who] == nil {
		h.by[who], h.maybe[who] = new(big.Rat), new(big.Rat)
	}
	return h.by[who], h.maybe[who]
}

// back takes an amount from the party that brings it, and from nobody else.
func (h *held) back(who any, n *big.Rat) {
	least := func(x, y *big.Rat) *big.Rat {
		if x.Cmp(y) < 0 {
			return new(big.Rat).Set(x)
		}
		return new(big.Rat).Set(y)
	}
	left := new(big.Rat).Set(n)
	var others []any
	for other, has := range h.by {
		if other != who && has.Sign() > 0 {
			others = append(others, other)
		}
	}
	// Without a name it can be anybody, unless nobody with a name has any.
	if who != nil || len(others) == 0 {
		has, maybe := h.of(who)
		take := least(has, left)
		has.Sub(has, take)
		left.Sub(left, take)
		maybe.Set(least(maybe, has))
	} else {
		others = append(others, who)
	}
	slices.SortFunc(others, func(x, y any) int { return num(x) - num(y) })
	for _, other := range others {
		has, maybe := h.of(other)
		take := least(new(big.Rat).Sub(has, maybe), left)
		maybe.Add(maybe, take)
		left.Sub(left, take)
	}
}

// heldBy is what one party has of some numbers.
type heldBy struct {
	party   any
	sum     *big.Rat
	numbers []hop
}

func (t *tracing) holders(s *State) holders { return holders{t, s, map[int]*held{}} }

func (h holders) at(number int) *held {
	if sums, ok := h.known[number]; ok {
		return sums
	}
	sums, t, e := &held{map[any]*big.Rat{}, map[any]*big.Rat{}}, h.t, h.t.entries
	h.known[number] = sums
	if t.Parties == nil {
		return sums
	}
	seen := map[int]bool{}
	rows := slices.Clone(h.s.where(e.Route, e.field(t.Entries.Number).Key, float64(number)))
	slices.SortFunc(rows, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	for _, x := range rows {
		id := num(x[e.field(t.Entries.Move).Key])
		m := h.s.find(t.moves.Route, id)
		if m == nil || seen[id] || !t.has(m, t.Parties.Links) {
			continue
		}
		seen[id] = true
		who := t.full().sourced(h.s, e, x, e.field(t.Parties.Field), 0)
		for _, y := range t.amounts(h.s, m) {
			if y.number != number {
				continue
			}
			if y.sum.Sign() > 0 {
				sums.back(who, y.sum)
				continue
			}
			has, _ := sums.of(who)
			has.Sub(has, y.sum)
		}
	}
	return sums
}

// sourced reads a field that follows another one. A record from before the field
// followed that path has nothing there, so this looks along the path itself.
func (a *Engine) sourced(s *State, r *Resource, x Row, f *Field, depth int) any {
	if v := x[f.Key]; v != nil || f.From == "" || depth > 4 {
		return v
	}
	for _, path := range strings.Split(f.From, ",") {
		at, row := r, x
		parts := strings.Split(strings.TrimSpace(path), ".")
		for i, part := range parts {
			next := at.fieldOrNil(part)
			if next == nil || row == nil {
				break
			}
			if i == len(parts)-1 {
				if v := a.sourced(s, at, row, next, depth+1); v != nil {
					return v
				}
				break
			}
			at, row = a.resource(next.Ref), s.find(next.Ref, num(row[next.Key]))
			if at == nil {
				break
			}
		}
	}
	return nil
}

// with lists an entry for each party and number that is still with it: Out holds
// how much, and In nothing.
func (h holders) with(numbers []int) []Row {
	var out []Row
	e := h.t.entries
	for _, who := range h.of(numbers) {
		for _, n := range who.numbers {
			rows := h.s.where(e.Route, e.field(h.t.Entries.Number).Key, float64(n.number))
			x := maps.Clone(rows[len(rows)-1])
			x[e.field(h.t.Parties.Field).Key] = who.party
			x[e.field(h.t.Entries.In).Key], x[e.field(h.t.Entries.Out).Key] = 0.0, asNumber(n.quantity)
			out = append(out, x)
		}
	}
	return out
}

// count is how much of a number is with parties.
func (h holders) count(number int) float64 {
	sum, x := new(big.Rat), h.at(number)
	for who, n := range x.by {
		sum.Add(sum, n)
		sum.Sub(sum, x.maybe[who])
	}
	return asNumber(sum)
}

// of lists every party that still has some of these numbers, the one that is
// not known last.
func (h holders) of(numbers []int) []heldBy {
	found := map[any]*heldBy{}
	for _, n := range numbers {
		for who, sum := range h.at(n).by {
			if sum.Sign() <= 0 {
				continue
			}
			if found[who] == nil {
				found[who] = &heldBy{party: who, sum: new(big.Rat)}
			}
			found[who].sum.Add(found[who].sum, sum)
			found[who].numbers = append(found[who].numbers, hop{number: n, quantity: sum})
		}
	}
	var out []heldBy
	for _, x := range found {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(x, y heldBy) int {
		if (x.party == nil) != (y.party == nil) {
			if x.party == nil {
				return 1
			}
			return -1
		}
		return num(x.party) - num(y.party)
	})
	return out
}

// unnumbered lists what came out of a document without a number, so that nothing
// can follow it any further: all that came out, less what has a number.
func (a *Engine) unnumbered(t *tracing, s *State, p passage) []Row {
	sums := map[int]*big.Rat{}
	add := func(item any, n *big.Rat) {
		if k := num(item); sums[k] == nil {
			sums[k] = new(big.Rat).Set(n)
		} else {
			sums[k].Add(sums[k], n)
		}
	}
	for _, m := range t.movesOf(s, p) {
		add(m[t.moves.field(t.Moves.Item).Key], new(big.Rat).Sub(decimal(m[t.moves.field(t.Moves.In).Key]), decimal(m[t.moves.field(t.Moves.Out).Key])))
	}
	numbered, _ := t.sums(s, p)
	for k, n := range numbered {
		if x := s.find(t.numbers.Route, k); x != nil && !t.open(x) && n.Sign() > 0 {
			add(x[t.numbers.field(t.Numbers.Item).Key], new(big.Rat).Neg(n))
		}
	}
	out := []Row{}
	for _, k := range slices.Sorted(maps.Keys(sums)) {
		if sums[k].Sign() > 0 {
			if x := a.asSeen(t.items.Route, float64(k)); x != nil {
				out = append(out, Row{"item": x, "quantity": asNumber(sums[k])})
			}
		}
	}
	return out
}

// reachPath reads which document a request starts from, such as mov_rcp_fk:12.
func reachPath(text string) (by string, id int) {
	by, tail, ok := strings.Cut(text, ":")
	if !ok {
		return "", parseID(text)
	}
	return by, parseID(tail)
}

// beyond leaves out the numbers of a trail that some records name already.
func beyond(trail, known []Row, field string) []Row {
	named := map[int]bool{}
	for _, x := range known {
		named[num(x[field])] = true
	}
	out := []Row{}
	for _, x := range trail {
		if n, ok := x["number"].(Row); ok && !named[num(n["id"])] {
			out = append(out, x)
		}
	}
	return out
}

// naming keeps the rows whose text names a number, such as the inspections of a batch.
func naming(rows []Row, field, name string) []Row {
	out := []Row{}
	for _, x := range rows {
		text, _ := x[field].(string)
		if lots, e := readLots(text); e == nil && slices.ContainsFunc(lots, func(y lot) bool { return strings.EqualFold(y.name, name) }) {
			out = append(out, x)
		}
	}
	return out
}
