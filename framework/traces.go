package binnenkern

import (
	"cmp"
	_ "embed"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed traces.js
var tracesJS string

// Traces follow goods by number. An item has batches or serial numbers, and
// every move of that item says which ones moved. The text of a move, such as
// "B-2401 x 10, B-2402 x 4", is all a person or a scanner has to give. The
// framework finds or makes the numbers, writes an entry for each, and keeps
// how many of a number are in a place equal to the stock there.
//
// Without a text it chooses by itself where that is safe: the batch that
// expires first goes out, and what comes back is what went. It never guesses
// which serial number somebody has in their hands.
type Traces struct {
	Label string
	// Kind of an item is None, Batch or Serial. Prefix numbers what arrives
	// without a number, and Shelf is how many days a new batch keeps.
	Items struct {
		Resource, Kind string
		Prefix         string `json:"Prefix,omitempty"`
		Shelf          string `json:"Shelf,omitempty"`
	}
	// Numbers are the batches and serial numbers. Open marks the one that
	// stands for stock from before its item had numbers. Held is a view of
	// those that nobody may use.
	Numbers struct {
		Resource, Name, Item, Expiry, Open string
		Held                               string `json:"Held,omitempty"`
	}
	Moves struct {
		Resource, Item, Place, In, Out, Numbers, Date string
	}
	// Entries tie numbers to moves. Places add the entries up for each number
	// in each place. Only the framework writes either of them.
	Entries struct {
		Resource, Number, Move, Place, In, Out string
	}
	Places struct {
		Resource, Number, Place, Quantity string
	}
	// New lists links of a move, such as a receipt, that may bring new numbers.
	New []string `json:"New,omitempty"`
	// Counts lists links whose text is everything somebody found in a place.
	Counts []string `json:"Counts,omitempty"`
	// Free lists links that may also move held numbers, such as a return.
	Free []string `json:"Free,omitempty"`
	// Stay keeps numbers where they are, such as a batch that is being inspected.
	Stay *Stay `json:"Stay,omitempty"`
	// Back says what a move reverses, by its link. A return to stock follows a
	// path to the delivery, and only takes numbers that left on it. The first
	// of several paths that leads to such numbers counts.
	Back map[string][]Back `json:"Back,omitempty"`
	// Among leads from a link to a text with numbers, such as those of an
	// inspection. The move takes no others. Of several paths the first text that
	// names any counts, and all are allowed when none does.
	Among map[string]Names `json:"Among,omitempty"`
	// Names lists records that name numbers without moving them, such as an
	// inspection of goods in a warehouse.
	Names []Naming `json:"Names,omitempty"`
	// Claims lists records that still wait for a decision about the batches they
	// name. A Split that is Unclaimed leaves those alone.
	Claims []Claim `json:"Claims,omitempty"`
	// Through lists links of documents that turn goods into other goods, such
	// as a work order. A trail follows numbers across them.
	Through []string `json:"Through,omitempty"`
	// Outside is a path from a move to the place of somebody who works for us,
	// through the document that goods go through. What they used is gone, so it
	// can be a number that Passes its hold on to what they made of it.
	Outside string `json:"Outside,omitempty"`
	// Undone names links of moves that take back what came out of such a
	// document, with the path to it.
	Undone map[string]string `json:"Undone,omitempty"`
	// Passes puts a number on hold when it comes out of such a document that used
	// a number in the view From, such as a recalled batch. Set is what it gets.
	// Numbers that are held already stay as they are.
	Passes *Passes `json:"Passes,omitempty"`
	// Parties tells who holds a number that left, such as the customers of a
	// batch. Field names them on an entry. Links are the moves that bring numbers
	// to them and back, also when nobody wrote down who it was.
	Parties *Parties `json:"Parties,omitempty"`
}

// Parties are the outsiders who can hold a number.
type Parties struct {
	Field string
	Links []string
}

// Stay names a view of numbers that cannot leave with these links, such as on a
// transfer. What came on the same document may go on, so goods that are on
// their way still arrive.
type Stay struct {
	View  string
	Links []string
}

// Passes hands a hold on to what was made from a number.
type Passes struct {
	From string
	Set  Row
}

// Naming is a record that says which numbers an amount is about. They have to
// be in its Place and free to use, or, with Among, to stand in the first text
// at the end of these paths that names any. Scope limits it to a view.
type Naming struct {
	Resource, Item, Quantity, Numbers string
	Place                             string `json:"Place,omitempty"`
	Among                             Names  `json:"Among,omitempty"`
	Scope                             string `json:"Scope,omitempty"`
}

// Claim is a record that holds on to the batches of its Item in the text Numbers
// while it is in the view Scope. It has no hold on a serial number, which is one
// thing: what was written about it before it left and came back is past.
type Claim struct {
	Resource, Item, Numbers, Scope string
}

// Back finds the moves that another one reverses: those whose Link holds the
// value at the end of Path.
type Back struct {
	Path string
	Link string
}

// Split makes one record for each number of a line, or of a document that has
// no lines, instead of a single one. Values can use $number.id, $number.name, $number.quantity and
// $number.expiry next to those of the rule. A line without numbers still makes
// one plain record. Unclaimed leaves out the batches that a record in Claims
// holds on to, other than the one that the step is about.
type Split struct {
	Trace, Item, Numbers string
	Values               Row  `json:"Values,omitempty"`
	Unclaimed            bool `json:"Unclaimed,omitempty"`
}

func (a *Engine) checkTraces() error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Traces)) {
		c := a.config.Traces[name]
		bad := func(why string) error { return fmt.Errorf("trace %s %s", name, why) }
		items, numbers, moves, entries, places := a.resource(c.Items.Resource), a.resource(c.Numbers.Resource), a.resource(c.Moves.Resource), a.resource(c.Entries.Resource), a.resource(c.Places.Resource)
		if !ident.MatchString(name) || c.Label == "" || items == nil || numbers == nil || moves == nil || entries == nil || places == nil {
			return bad("needs a label, items, numbers, moves, entries and places")
		}
		if f := items.field(c.Items.Kind); f == nil || !slices.Equal(f.Enum, []string{"None", "Batch", "Serial"}) || f.protected() {
			return bad("needs a kind of None, Batch or Serial on its items")
		}
		if f := items.field(c.Items.Prefix); c.Items.Prefix != "" && (f == nil || f.Type != "string" || f.protected()) {
			return bad("needs a text as prefix")
		}
		if c.Items.Shelf != "" && !countable(items.field(c.Items.Shelf)) {
			return bad("needs a number of days as shelf life")
		}
		type want struct {
			r         *Resource
			name      string
			kind, ref string
			optional  bool
		}
		for _, w := range []want{
			{numbers, c.Numbers.Name, "string", "", false}, {numbers, c.Numbers.Item, "integer", items.Route, false}, {numbers, c.Numbers.Expiry, "date", "", true}, {numbers, c.Numbers.Open, "boolean", "", false},
			{moves, c.Moves.Item, "integer", items.Route, false}, {moves, c.Moves.In, "number", "", false}, {moves, c.Moves.Out, "number", "", false}, {moves, c.Moves.Numbers, "string", "", true}, {moves, c.Moves.Date, "date", "", false},
			{entries, c.Entries.Number, "integer", numbers.Route, false}, {entries, c.Entries.Move, "integer", moves.Route, true}, {entries, c.Entries.In, "number", "", false}, {entries, c.Entries.Out, "number", "", false},
			{places, c.Places.Number, "integer", numbers.Route, false},
		} {
			if f := w.r.field(w.name); f == nil || f.Type != w.kind || f.Ref != w.ref || f.Optional != w.optional || f.protected() || f.Formula != "" {
				return bad(fmt.Sprintf("cannot use %q of %s", w.name, w.r.Route))
			}
		}
		at := moves.field(c.Moves.Place)
		for _, w := range []want{{entries, c.Entries.Place, "", "", false}, {places, c.Places.Place, "", "", false}} {
			if f := w.r.field(w.name); at == nil || at.Ref == "" || f == nil || f.Ref != at.Ref || f.protected() {
				return bad(fmt.Sprintf("needs the same places in %s and %s", moves.Route, w.r.Route))
			}
		}
		if !countable(places.field(c.Places.Quantity)) || places.field(c.Places.Quantity).Formula == "" {
			return bad("needs a quantity that adds up the entries of a place")
		}
		if c.Numbers.Held != "" && a.config.Views[numbers.Route][c.Numbers.Held] == nil {
			return bad(fmt.Sprintf("names unknown view %s", c.Numbers.Held))
		}
		if p := c.Stay; p != nil {
			if a.config.Views[numbers.Route][p.View] == nil || len(p.Links) == 0 {
				return bad("needs a view of numbers that stay and links of moves")
			}
			for _, name := range p.Links {
				if f := moves.field(name); f == nil || f.Ref == "" {
					return bad(fmt.Sprintf("needs a link %s on its moves", name))
				}
			}
		}
		if p := c.Passes; p != nil {
			if a.config.Views[numbers.Route][p.From] == nil || len(p.Set) == 0 || c.Numbers.Held == "" || len(c.Through) == 0 {
				return bad("needs held numbers, documents they go through, a view and values to pass a hold on")
			}
			for name, value := range p.Set {
				if f := numbers.field(name); f == nil || f.protected() || !a.checkValue(f, value, nil) {
					return bad(fmt.Sprintf("cannot set %q of %s", name, numbers.Route))
				}
			}
		}
		if c.Outside != "" {
			own, _, _ := strings.Cut(c.Outside, ".")
			if f, _ := a.trace(moves, c.Outside); f == nil || f.Ref == "" || c.Passes == nil || !slices.Contains(c.Through, own) {
				return bad(fmt.Sprintf("cannot follow %s to somebody outside", c.Outside))
			}
		}
		for link, path := range c.Undone {
			own, _, _ := strings.Cut(path, ".")
			to, _ := a.trace(moves, path)
			if own != link || to == nil || !slices.ContainsFunc(c.Through, func(name string) bool { f := moves.field(name); return f != nil && f.Ref == to.Ref }) {
				return bad(fmt.Sprintf("cannot follow %s back to a document that goods go through", path))
			}
		}
		var held []string
		if p := c.Parties; p != nil {
			if f := entries.field(p.Field); f == nil || f.Ref == "" || f.protected() || len(p.Links) == 0 {
				return bad("needs a link on its entries and moves to parties")
			}
			held = p.Links
		}
		for _, link := range slices.Concat(held, c.New, c.Counts, c.Free, c.Through, slices.Collect(maps.Keys(c.Back)), slices.Collect(maps.Keys(c.Among))) {
			if f := moves.field(link); f == nil || f.Ref == "" || !f.Optional {
				return bad(fmt.Sprintf("names unknown link %s", link))
			}
		}
		for _, link := range slices.Sorted(maps.Keys(c.Among)) {
			for _, path := range c.Among[link] {
				if f, _ := a.trace(moves, path); f == nil || f.Type != "string" {
					return bad(fmt.Sprintf("finds no text with numbers for %s", link))
				}
			}
		}
		for _, n := range c.Names {
			r := a.resource(n.Resource)
			if r == nil || (n.Place == "") == (len(n.Among) == 0) || n.Scope != "" && a.config.Views[n.Resource][n.Scope] == nil {
				return bad("needs a known resource, and a place or a text, to name numbers")
			}
			item, quantity, numbers := r.fieldOrNil(n.Item), r.fieldOrNil(n.Quantity), r.fieldOrNil(n.Numbers)
			if item == nil || item.Ref != items.Route || !numeric(quantity) || numbers == nil || numbers.Type != "string" || !numbers.Optional || numbers.protected() || numbers.Formula != "" {
				return bad(fmt.Sprintf("cannot name numbers on %s", n.Resource))
			}
			if n.Place != "" {
				if f := r.fieldOrNil(n.Place); f == nil || at == nil || f.Ref != at.Ref {
					return bad(fmt.Sprintf("needs the same places in %s", n.Resource))
				}
			}
			for _, path := range n.Among {
				if f, _ := a.trace(r, path); f == nil || f.Type != "string" {
					return bad(fmt.Sprintf("finds no text with numbers for %s", n.Resource))
				}
			}
		}
		for _, x := range c.Claims {
			r := a.resource(x.Resource)
			if r == nil || a.config.Views[x.Resource][x.Scope] == nil {
				return bad("needs a known resource and a view for its claims")
			}
			if f := r.fieldOrNil(x.Item); f == nil || f.Ref != items.Route {
				return bad(fmt.Sprintf("finds no item on %s", x.Resource))
			}
			if f := r.fieldOrNil(x.Numbers); f == nil || f.Type != "string" || f.protected() {
				return bad(fmt.Sprintf("finds no text with numbers for %s", x.Resource))
			}
		}
		for _, link := range slices.Sorted(maps.Keys(c.Back)) {
			for _, b := range c.Back[link] {
				from, _ := a.trace(moves, b.Path)
				if to := moves.field(b.Link); from == nil || to == nil || from.Ref == "" || from.Ref != to.Ref {
					return bad(fmt.Sprintf("cannot follow %s back", link))
				}
			}
		}
	}
	return nil
}

// checkSplit accepts a rule that repeats over the numbers of its source.
func (a *Engine) checkSplit(p *Split, to *Resource, made []string, from ...*Resource) bool {
	c, ok := a.config.Traces[p.Trace]
	if !ok || p.Unclaimed && len(c.Claims) == 0 || !a.checkValue(&Field{Type: "integer", Ref: c.Items.Resource}, p.Item, made, from...) || !a.checkValue(&Field{Type: "string"}, p.Numbers, made, from...) {
		return false
	}
	for name, v := range p.Values {
		f := to.fieldOrNil(name)
		ref, _ := v.(string)
		if !strings.HasPrefix(ref, "$number.") {
			if !a.checkValue(f, v, made, from...) {
				return false
			}
			continue
		}
		want := map[string]Field{"$number.id": {Type: "integer", Ref: c.Numbers.Resource}, "$number.name": {Type: "string"}, "$number.quantity": {Type: "number"}, "$number.expiry": {Type: "date"}}[ref]
		if f != nil && f.Key == "id" && ref == "$number.id" && to.Route == c.Numbers.Resource {
			continue
		}
		if f == nil || want.Type == "" || f.Type != want.Type || f.Ref != want.Ref || f.protected() {
			return false
		}
	}
	return true
}

// tracing is a trace with its fields looked up.
type tracing struct {
	Traces
	a                                      *Engine
	items, numbers, moves, entries, places *Resource
}

func (a *Engine) tracing(name string) *tracing {
	full := a
	if a.root != nil {
		full = a.root
	}
	c, ok := full.config.Traces[name]
	if !ok {
		return nil
	}
	return &tracing{c, a, full.resource(c.Items.Resource), full.resource(c.Numbers.Resource), full.resource(c.Moves.Resource), full.resource(c.Entries.Resource), full.resource(c.Places.Resource)}
}

// lot is an amount of one number. A row without an id is still to be made.
type lot struct {
	row      Row
	name     string
	expiry   string
	quantity *big.Rat
}

var lotText = regexp.MustCompile(`(?i)^(.+?)(?:\s+[x×*]\s*([0-9]+(?:\.[0-9]+)?))?(?:\s+(?:exp\.?|expires|until)\s+(\d{4}-\d{2}-\d{2}))?$`)
var lotRange = regexp.MustCompile(`^(.*?)(\d+)\s*\.\.\s*(.*?)(\d+)$`)

const mostNumbers = 1000

// readLots reads a list of numbers. They are separated by commas, semicolons
// or lines, and a..b stands for a run of them.
func readLots(text string) ([]lot, error) {
	var out []lot
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' }) {
		part = strings.Join(strings.Fields(part), " ")
		if part == "" {
			continue
		}
		m := lotText.FindStringSubmatch(part)
		x := lot{name: m[1], expiry: m[3]}
		if m[2] != "" {
			x.quantity, _ = new(big.Rat).SetString(m[2])
			if x.quantity.Sign() == 0 {
				continue
			}
		}
		if _, ok := dated(x.expiry); x.expiry != "" && !ok {
			return nil, fmt.Errorf("%s is not a date", x.expiry)
		}
		if len(x.name) > 80 {
			return nil, fmt.Errorf("%.20s… is too long for a number", x.name)
		}
		run := lotRange.FindStringSubmatch(x.name)
		if run == nil {
			out = append(out, x)
		} else {
			first, e1 := strconv.Atoi(run[2])
			last, e2 := strconv.Atoi(run[4])
			if e1 != nil || e2 != nil || !strings.EqualFold(run[1], run[3]) || last < first || last-first >= mostNumbers {
				return nil, fmt.Errorf("%s is not a run of numbers", x.name)
			}
			for n := first; n <= last; n++ {
				next := x
				next.name = fmt.Sprintf("%s%0*d", run[1], len(run[2]), n)
				out = append(out, next)
			}
		}
		if len(out) > mostNumbers {
			return nil, fmt.Errorf("give at most %d numbers at once", mostNumbers)
		}
	}
	return out, nil
}

// write is the text that readLots reads back.
func (t *tracing) write(lots []lot, serial bool) string {
	var out []string
	for _, x := range lots {
		if serial {
			out = append(out, x.name)
		} else {
			out = append(out, x.name+" x "+plain(asNumber(x.quantity)))
		}
	}
	return strings.Join(out, ", ")
}
func asNumber(n *big.Rat) float64 { return Field{Type: "number"}.round(n) }

// at lists what a place holds of an item, the first to expire first.
func (t *tracing) at(s *State, item, place any) []lot {
	var out []lot
	quantity := t.places.field(t.Places.Quantity).Key
	number := t.places.field(t.Places.Number).Key
	for _, p := range s.where(t.places.Route, t.places.field(t.Places.Place).Key, place) {
		if n := decimal(p[quantity]); n.Sign() > 0 {
			if x := s.find(t.numbers.Route, num(p[number])); x != nil && x[t.numbers.field(t.Numbers.Item).Key] == item {
				out = append(out, t.lot(x, n))
			}
		}
	}
	slices.SortFunc(out, func(x, y lot) int {
		return cmp.Or(cmp.Compare(cmp.Or(x.expiry, "9999"), cmp.Or(y.expiry, "9999")), cmp.Compare(num(x.row["id"]), num(y.row["id"])))
	})
	return out
}
func (t *tracing) lot(x Row, n *big.Rat) lot {
	expiry, _ := x[t.numbers.field(t.Numbers.Expiry).Key].(string)
	return lot{x, argString(x, t.numbers.field(t.Numbers.Name).Key), expiry, n}
}
func (t *tracing) open(x Row) bool { return x[t.numbers.field(t.Numbers.Open).Key] == true }

// held tells why nobody may use a number on a day.
func (t *tracing) held(x lot, day string) string {
	if x.expiry != "" && x.expiry < day {
		return "expired on " + x.expiry
	}
	if t.Numbers.Held != "" && t.full().eligible(Action{Resource: t.numbers.Route, Scope: t.Numbers.Held}, x.row) {
		return onHold
	}
	return ""
}

const onHold = "is on hold"

func (t *tracing) full() *Engine {
	if t.a.root != nil {
		return t.a.root
	}
	return t.a
}

// named finds a number of an item. Case makes no difference.
func (t *tracing) named(s *State, item any, name string) Row {
	key := t.numbers.field(t.Numbers.Name).Key
	for _, x := range s.where(t.numbers.Route, t.numbers.field(t.Numbers.Item).Key, item) {
		if strings.EqualFold(argString(x, key), name) && !t.open(x) {
			return x
		}
	}
	return nil
}

// through adds up what the moves with a link brought into a place, or into
// all of them. What left counts against it.
func (t *tracing) through(s *State, item any, link string, id, place any) map[int]*big.Rat {
	sums := map[int]*big.Rat{}
	for _, m := range t.reversing(s, link, id, map[string]bool{}) {
		if m[t.moves.field(t.Moves.Item).Key] != item || place != nil && m[t.moves.field(t.Moves.Place).Key] != place {
			continue
		}
		for _, x := range t.amounts(s, m) {
			if sums[x.number] == nil {
				sums[x.number] = new(big.Rat)
			}
			sums[x.number].Add(sums[x.number], x.sum)
		}
	}
	return sums
}

// reversing lists the moves of a document with those that brought them back.
// What was brought back by mistake is out again, so it follows that as well.
func (t *tracing) reversing(s *State, link string, id any, seen map[string]bool) []Row {
	key := fmt.Sprint(link, " ", id)
	if seen[key] {
		return nil
	}
	seen[key] = true
	moves := slices.Clone(s.where(t.moves.Route, t.moves.field(link).Key, id))
	for _, own := range slices.Sorted(maps.Keys(t.Back)) {
		for _, b := range t.Back[own] {
			if b.Link != link || b.Path == link {
				continue
			}
			for _, m := range t.full().leading(s, t.moves, b.Path, id) {
				moves = append(moves, t.reversing(s, own, m[t.moves.field(own).Key], seen)...)
			}
		}
	}
	return moves
}

// reverses finds the link and the record whose moves this one takes back.
func (t *tracing) reverses(s *State, move Row) []reversed {
	var out []reversed
	for _, link := range slices.Sorted(maps.Keys(t.Back)) {
		if move[t.moves.field(link).Key] == nil {
			continue
		}
		for _, b := range t.Back[link] {
			if _, value := t.a.traced(s, t.moves, move, b.Path); value != nil {
				out = append(out, reversed{b.Link, value})
			}
		}
	}
	return out
}

type reversed struct {
	link string
	id   any
}

func (t *tracing) has(move Row, links []string) bool {
	return slices.ContainsFunc(links, func(link string) bool { return move[t.moves.field(link).Key] != nil })
}

// traced walks a path such as mov_crd_fk.crd_inv_fk.inv_dlv_fk in a
// transaction that is not saved yet.
func (a *Engine) traced(s *State, r *Resource, x Row, path string) (*Field, any) {
	if a.root != nil {
		a = a.root
	}
	parts := strings.Split(path, ".")
	for i, part := range parts {
		f := r.fieldOrNil(part)
		if f == nil || x == nil {
			return f, nil
		}
		if i == len(parts)-1 {
			return f, x[f.Key]
		}
		r, x = a.resource(f.Ref), s.find(f.Ref, num(x[f.Key]))
	}
	return nil, nil
}

// leading lists the records from which a path ends at a value.
func (a *Engine) leading(s *State, r *Resource, path string, value any) []Row {
	own, rest, linked := strings.Cut(path, ".")
	f := r.field(own)
	if !linked {
		return s.where(r.Route, f.Key, value)
	}
	var out []Row
	for _, x := range a.leading(s, a.resource(f.Ref), rest, value) {
		out = append(out, s.where(r.Route, f.Key, x["id"])...)
	}
	return out
}

// outstanding lists what a returning move can bring back.
func (t *tracing) outstanding(s *State, item any, move Row) ([]lot, bool) {
	ways := t.reverses(s, move)
	var out []lot
	for _, way := range ways {
		sums := t.through(s, item, way.link, way.id, nil)
		for _, n := range slices.Sorted(maps.Keys(sums)) {
			if sums[n].Sign() < 0 {
				out = append(out, t.lot(s.find(t.numbers.Route, n), new(big.Rat).Neg(sums[n])))
			}
		}
		if len(out) > 0 {
			break
		}
	}
	return out, len(ways) > 0
}

// stillOut tells whether a serial number is out because of the document that
// this move takes back. A number that is here, or that left with something else
// after that, is not. What a count said is no reason: it only corrects what the
// books knew, and nobody has the number because of it.
func (t *tracing) stillOut(s *State, item any, move, number Row) bool {
	e := t.entries
	here := new(big.Rat)
	last, by := 0, 0
	for _, x := range s.where(e.Route, e.field(t.Entries.Number).Key, number["id"]) {
		in, out := decimal(x[e.field(t.Entries.In).Key]), decimal(x[e.field(t.Entries.Out).Key])
		here.Add(here, in).Sub(here, out)
		id, m := num(x["id"]), num(x[e.field(t.Entries.Move).Key])
		if out.Sign() > 0 && id > last && !t.has(s.find(t.moves.Route, m), t.Counts) {
			last, by = id, m
		}
	}
	if here.Sign() > 0 {
		return false
	}
	for _, way := range t.reverses(s, move) {
		for _, m := range t.reversing(s, way.link, way.id, map[string]bool{}) {
			if num(m["id"]) == by {
				return true
			}
		}
	}
	return last == 0
}

// ready lists what a move can take out of its place. A receipt that goes back
// only gives up what came with it.
func (t *tracing) ready(s *State, item any, move Row) []lot {
	here := t.at(s, item, move[t.moves.field(t.Moves.Place).Key])
	var came map[int]*big.Rat
	limited := false
	for _, way := range t.reverses(s, move) {
		came = t.through(s, item, way.link, way.id, move[t.moves.field(t.Moves.Place).Key])
		for _, n := range came {
			limited = limited || n.Sign() > 0
		}
		if limited {
			break
		}
	}
	if !limited {
		return here
	}
	var out []lot
	for _, x := range here {
		if n := came[num(x.row["id"])]; n != nil && n.Sign() > 0 {
			if n.Cmp(x.quantity) < 0 {
				x.quantity = n
			}
			out = append(out, x)
		}
	}
	return out
}

// takes chooses the numbers of a move without being told. The second result
// is what it could not cover.
// among keeps the numbers a text names, or all of them when it names none.
func among(lots []lot, text any) []lot {
	names, _ := text.(string)
	given, e := readLots(names)
	if e != nil || len(given) == 0 {
		return lots
	}
	return slices.DeleteFunc(lots, func(x lot) bool {
		return !slices.ContainsFunc(given, func(g lot) bool { return strings.EqualFold(g.name, x.name) })
	})
}
func takes(from []lot, want *big.Rat) ([]lot, *big.Rat) {
	left := new(big.Rat).Set(want)
	var out []lot
	for _, x := range from {
		if left.Sign() == 0 {
			break
		}
		if x.quantity.Cmp(left) > 0 {
			x.quantity = new(big.Rat).Set(left)
		}
		left.Sub(left, x.quantity)
		out = append(out, x)
	}
	return out, left
}
func together(lots []lot) *big.Rat {
	sum := new(big.Rat)
	for _, x := range lots {
		sum.Add(sum, x.quantity)
	}
	return sum
}

// numbersMove writes down which numbers a new move of a numbered item is
// about. The rest of the move has already been saved in this transaction.
func (a *Engine) numbersMove(s *State, r Resource, x Row) error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Traces)) {
		if a.config.Traces[name].Moves.Resource != r.Route {
			continue
		}
		t := a.tracing(name)
		if e := t.move(s, x); e != nil {
			return e
		}
	}
	return nil
}
func (t *tracing) move(s *State, x Row) error {
	m := func(name string) string { return t.moves.field(name).Key }
	item := x[m(t.Moves.Item)]
	thing := s.find(t.items.Route, num(item))
	kind := argString(thing, t.items.field(t.Items.Kind).Key)
	text, _ := x[m(t.Moves.Numbers)].(string)
	title := t.a.recordTitle(*t.items, thing)
	given, e := readLots(text)
	if e != nil {
		return e
	}
	if kind != "Batch" && kind != "Serial" {
		if len(given) > 0 {
			return fmt.Errorf("%s has no batches or serial numbers", title)
		}
		return nil
	}
	serial := kind == "Serial"
	in, out := decimal(x[m(t.Moves.In)]), decimal(x[m(t.Moves.Out)])
	if serial && (!in.IsInt() || !out.IsInt()) {
		return fmt.Errorf("%s has serial numbers, so move whole units", title)
	}
	day, _ := x[m(t.Moves.Date)].(string)
	place := x[m(t.Moves.Place)]
	counts := t.has(x, t.Counts) && len(given) > 0
	var enter, leave []lot
	switch {
	case counts:
		enter, leave, e = t.count(s, x, thing, given, serial, new(big.Rat).Sub(in, out))
	case out.Sign() > 0:
		leave, e = t.leave(s, x, thing, given, serial, out, day)
	case in.Sign() > 0:
		enter, e = t.enter(s, x, thing, given, serial, in)
	default:
		return nil
	}
	if e != nil {
		return e
	}
	for i := range enter {
		if enter[i].row == nil {
			if enter[i].row, e = t.make(s, thing, enter[i], day); e != nil {
				return e
			}
		}
	}
	var shifted *big.Rat
	for i := range leave {
		if leave[i].row == nil {
			// Stock from before the numbers gets one on its way out.
			if leave[i].row, e = t.make(s, thing, leave[i], day); e != nil {
				return e
			}
			if shifted == nil {
				shifted = new(big.Rat)
			}
			shifted.Add(shifted, leave[i].quantity)
			if e = t.enterRow(s, leave[i].row, x["id"], place, leave[i].quantity, nil); e != nil {
				return e
			}
		}
	}
	if shifted != nil {
		if e = t.enterRow(s, t.unnumbered(s, item), x["id"], place, nil, shifted); e != nil {
			return e
		}
	}
	for _, l := range leave {
		if e = t.enterRow(s, l.row, x["id"], place, nil, l.quantity); e != nil {
			return e
		}
	}
	for _, l := range enter {
		if e = t.enterRow(s, l.row, x["id"], place, l.quantity, nil); e != nil {
			return e
		}
	}
	if e = t.pass(s, x, enter); e != nil {
		return e
	}
	list := leave
	if counts {
		list = given
	} else if in.Sign() > 0 {
		list = enter
	}
	x[m(t.Moves.Numbers)] = t.write(list, serial)
	return nil
}

func (t *tracing) enterRow(s *State, number Row, move, place any, in, out *big.Rat) error {
	values := Row{t.Entries.Number: number["id"], t.Entries.Place: place, t.Entries.In: 0.0, t.Entries.Out: 0.0}
	if move != nil {
		values[t.Entries.Move] = move
	}
	if in != nil {
		values[t.Entries.In] = asNumber(in)
	}
	if out != nil {
		values[t.Entries.Out] = asNumber(out)
	}
	_, e := t.a.applyOperation(s, *t.entries, 0, values, false, keptAction)
	return e
}

// make adds a number to an item.
func (t *tracing) make(s *State, thing Row, x lot, day string) (Row, error) {
	values := Row{t.Numbers.Name: x.name, t.Numbers.Item: thing["id"], t.Numbers.Open: false}
	expiry := x.expiry
	if days := 0; expiry == "" && t.Items.Shelf != "" {
		if days = num(thing[t.items.field(t.Items.Shelf).Key]); days > 0 {
			expiry = shift(day, days)
		}
	}
	if expiry != "" {
		values[t.Numbers.Expiry] = expiry
	}
	return t.a.applyDocument(s, *t.numbers, 0, values, false, "@workflow")
}

// unnumbered is the stand-in for stock without a number, or nil.
func (t *tracing) unnumbered(s *State, item any) Row {
	for _, x := range s.where(t.numbers.Route, t.numbers.field(t.Numbers.Item).Key, item) {
		if t.open(x) {
			return x
		}
	}
	return nil
}

// settleAmounts gives every number an amount and compares the sum.
func settleAmounts(lots []lot, serial bool, want *big.Rat, title string) error {
	sum, missing := new(big.Rat), -1
	seen := map[string]bool{}
	for i := range lots {
		key := strings.ToLower(lots[i].name)
		if seen[key] {
			return fmt.Errorf("%s is listed twice", lots[i].name)
		}
		seen[key] = true
		if lots[i].quantity == nil && serial {
			lots[i].quantity = big.NewRat(1, 1)
		}
		switch {
		case lots[i].quantity == nil && missing >= 0:
			return fmt.Errorf("say how many of %s, such as %s x 5", lots[i].name, lots[i].name)
		case lots[i].quantity == nil:
			missing = i
		case serial && lots[i].quantity.Cmp(big.NewRat(1, 1)) != 0:
			return fmt.Errorf("%s is a serial number, so there is only one", lots[i].name)
		default:
			sum.Add(sum, lots[i].quantity)
		}
	}
	if missing >= 0 {
		if rest := new(big.Rat).Sub(want, sum); rest.Sign() > 0 {
			lots[missing].quantity = rest
			return nil
		}
		return fmt.Errorf("nothing is left for %s", lots[missing].name)
	}
	if sum.Cmp(want) != 0 {
		return fmt.Errorf("the numbers of %s add up to %s, but %s are needed", title, plain(asNumber(sum)), plain(asNumber(want)))
	}
	return nil
}

// stays tells which numbers cannot leave with this move, because somebody has to
// decide about them where they are.
func (t *tracing) stays(s *State, item any, move Row) func(Row) bool {
	if t.Stay != nil {
		for _, link := range t.Stay.Links {
			if id := move[t.moves.field(link).Key]; id != nil {
				came := t.through(s, item, link, id, move[t.moves.field(t.Moves.Place).Key])
				return func(x Row) bool {
					n := came[num(x["id"])]
					return x != nil && t.in(t.Stay.View, x) && (n == nil || n.Sign() <= 0)
				}
			}
		}
	}
	return func(Row) bool { return false }
}
func (t *tracing) leave(s *State, move, thing Row, given []lot, serial bool, want *big.Rat, day string) ([]lot, error) {
	title := t.a.recordTitle(*t.items, thing)
	here := t.ready(s, thing["id"], move)
	for _, link := range slices.Sorted(maps.Keys(t.Among)) {
		if move[t.moves.field(link).Key] != nil {
			here = among(here, t.a.naming(s, t.moves, move, t.Among[link]))
		}
	}
	free, gone, stays := t.has(move, t.Free), t.outside(s, move), t.stays(s, thing["id"], move)
	why := func(x lot) string {
		if stays(x.row) {
			return onHold
		} else if free || gone && t.called(x.row) {
			return ""
		}
		return t.held(x, day)
	}
	var usable, open []lot
	held := new(big.Rat)
	for _, x := range here {
		if t.open(x.row) {
			open = append(open, x)
		} else if why(x) != "" {
			held.Add(held, x.quantity)
		} else {
			usable = append(usable, x)
		}
	}
	if t.shifts(move) {
		t.heldLast(usable, day)
	}
	if len(given) == 0 {
		have := together(usable)
		if serial && have.Cmp(want) != 0 && have.Sign() > 0 {
			return nil, fmt.Errorf("say which serial numbers of %s leave. %s can be chosen", title, plain(asNumber(have)))
		}
		out, left := takes(append(usable, open...), want)
		if left.Sign() > 0 {
			if held.Sign() > 0 {
				return nil, fmt.Errorf("only %s of %s can be used here. %s are on hold or expired", plain(asNumber(new(big.Rat).Sub(want, left))), title, plain(asNumber(held)))
			}
			return nil, fmt.Errorf("there are only %s of %s here", plain(asNumber(new(big.Rat).Sub(want, left))), title)
		}
		return out, nil
	}
	if e := settleAmounts(given, serial, want, title); e != nil {
		return nil, e
	}
	spare := together(open)
	for i := range given {
		x := &given[i]
		j := slices.IndexFunc(here, func(h lot) bool { return strings.EqualFold(h.name, x.name) })
		if j < 0 {
			known := t.named(s, thing["id"], x.name)
			if known == nil && spare.Cmp(x.quantity) >= 0 {
				spare.Sub(spare, x.quantity)
				continue
			}
			if known == nil {
				return nil, fmt.Errorf("%s has no number %s", title, x.name)
			}
			return nil, fmt.Errorf("%s of %s is not here", x.name, title)
		}
		found := here[j]
		if found.quantity.Cmp(x.quantity) < 0 {
			return nil, fmt.Errorf("there are only %s of %s here", plain(asNumber(found.quantity)), found.name)
		}
		if stays(found.row) {
			return nil, fmt.Errorf("%s of %s stays here until somebody decides about it", found.name, title)
		}
		if held := why(found); held != "" {
			return nil, fmt.Errorf("%s of %s cannot be used. It %s", found.name, title, held)
		}
		x.row, x.name = found.row, found.name
	}
	return given, nil
}

// shifts tells whether a move only brings goods to another place: what goes out
// comes in again on the same document.
func (t *tracing) shifts(move Row) bool {
	for _, link := range t.Free {
		if move[t.moves.field(link).Key] != nil && slices.Contains(t.Back[link], Back{link, link}) {
			return true
		}
	}
	return false
}

// heldLast puts what is on hold after the rest. Goods that only change place
// leave it where it is while there are others.
func (t *tracing) heldLast(lots []lot, day string) {
	slices.SortStableFunc(lots, func(x, y lot) int {
		if (t.held(x, day) != "") == (t.held(y, day) != "") {
			return 0
		} else if t.held(x, day) != "" {
			return 1
		}
		return -1
	})
}

// outside tells whether somebody else already used these goods.
func (t *tracing) outside(s *State, move Row) bool {
	if t.Outside == "" {
		return false
	}
	_, who := t.a.traced(s, t.moves, move, t.Outside)
	return who != nil
}

// used tells whether an item went into the document of a move that may also
// bring new numbers. What it only took back does not count.
func (t *tracing) used(s *State, item any, move Row) bool {
	for _, link := range t.New {
		f := t.moves.field(link)
		if move[f.Key] == nil {
			continue
		}
		for _, m := range s.where(t.moves.Route, f.Key, move[f.Key]) {
			if m[t.moves.field(t.Moves.Item).Key] == item && decimal(m[t.moves.field(t.Moves.Out).Key]).Sign() > 0 {
				return true
			}
		}
	}
	return false
}

// strays tells whether a party brings something back without the document it left on.
func (t *tracing) strays(move Row, reverses bool) bool {
	return !reverses && t.Parties != nil && t.has(move, t.Parties.Links)
}

func (t *tracing) enter(s *State, move, thing Row, given []lot, serial bool, want *big.Rat) ([]lot, error) {
	title := t.a.recordTitle(*t.items, thing)
	back, reverses := t.outstanding(s, thing["id"], move)
	fresh := t.has(move, t.New)
	if reverses && len(back) > 0 && fresh {
		if fresh = !t.used(s, thing["id"], move); fresh && len(given) > 0 {
			back = nil
		}
	}
	// Nobody may sell again what was called back.
	unclear := false
	if t.strays(move, reverses) {
		h := t.holders(s)
		for _, x := range s.where(t.numbers.Route, t.numbers.field(t.Numbers.Item).Key, thing["id"]) {
			unclear = unclear || t.called(x) && h.count(num(x["id"])) > 0
		}
	}
	which := fmt.Errorf("say which number of %s comes back, because some of it was called back", title)
	if len(given) == 0 {
		if serial && len(back) > 0 && together(back).Cmp(want) > 0 {
			return nil, fmt.Errorf("say which serial numbers of %s come back. %s are out", title, plain(asNumber(together(back))))
		}
		out, left := takes(back, want)
		for _, x := range out {
			if serial && !t.stillOut(s, thing["id"], move, x.row) {
				return nil, fmt.Errorf("%s of %s came in again after this and is somewhere else now. Undo what came later first", x.name, title)
			}
		}
		if left.Sign() == 0 {
			return out, nil
		}
		if fresh {
			return t.generate(s, move, thing, serial, left)
		}
		if unclear {
			return nil, which
		}
		// It went out before the item had numbers.
		open, e := t.opened(s, thing)
		if e != nil {
			return nil, e
		}
		return append(out, t.lot(open, left)), nil
	}
	if e := settleAmounts(given, serial, want, title); e != nil {
		return nil, e
	}
	for i := range given {
		x := &given[i]
		if j := slices.IndexFunc(back, func(b lot) bool { return strings.EqualFold(b.name, x.name) }); j >= 0 {
			if back[j].quantity.Cmp(x.quantity) < 0 {
				return nil, fmt.Errorf("only %s of %s went out", plain(asNumber(back[j].quantity)), back[j].name)
			}
			if serial && !t.stillOut(s, thing["id"], move, back[j].row) {
				return nil, fmt.Errorf("%s of %s came in again after this and is somewhere else now. Undo what came later first", back[j].name, title)
			}
			x.row, x.name = back[j].row, back[j].name
			continue
		}
		known := t.named(s, thing["id"], x.name)
		if known == nil && unclear {
			return nil, which
		}
		if !fresh {
			// What went out without a number can come back with one.
			if j := slices.IndexFunc(back, func(b lot) bool { return t.open(b.row) }); known == nil && (j >= 0 || len(back) == 0) {
				continue
			}
			if known != nil && t.strays(move, reverses) && decimal(t.holders(s).count(num(known["id"]))).Cmp(x.quantity) >= 0 && (!serial || t.holding(s, known).Sign() == 0) {
				x.row, x.name = known, t.lot(known, nil).name
				continue
			}
			return nil, fmt.Errorf("%s of %s did not go out here, so it cannot come back", x.name, title)
		}
		if e := t.meets(s, known, *x, serial); e != nil {
			return nil, e
		}
		if known != nil {
			x.row, x.name = known, t.lot(known, nil).name
		}
	}
	return given, nil
}

// meets checks a number that arrives against the one that is already known.
func (t *tracing) meets(s *State, known Row, x lot, serial bool) error {
	if known == nil {
		return nil
	}
	is := t.lot(known, nil)
	if x.expiry != "" && is.expiry != "" && x.expiry != is.expiry {
		return fmt.Errorf("%s is known with the expiry date %s, not %s", is.name, is.expiry, x.expiry)
	}
	if serial && t.holding(s, known).Sign() > 0 {
		return fmt.Errorf("%s is already in stock", is.name)
	}
	return nil
}

// holding is how many of a number there are in all places.
func (t *tracing) holding(s *State, number Row) *big.Rat {
	sum := new(big.Rat)
	for _, p := range s.where(t.places.Route, t.places.field(t.Places.Number).Key, number["id"]) {
		sum.Add(sum, decimal(p[t.places.field(t.Places.Quantity).Key]))
	}
	return sum
}

// generate numbers what arrives without a number.
func (t *tracing) generate(s *State, move, thing Row, serial bool, want *big.Rat) ([]lot, error) {
	title := t.a.recordTitle(*t.items, thing)
	prefix := ""
	if t.Items.Prefix != "" {
		prefix = argString(thing, t.items.field(t.Items.Prefix).Key)
	}
	if prefix == "" {
		if serial {
			return nil, fmt.Errorf("enter the serial numbers of %s", title)
		}
		return nil, fmt.Errorf("enter the batch of %s", title)
	}
	names := map[string]bool{}
	last := 0
	for _, x := range s.where(t.numbers.Route, t.numbers.field(t.Numbers.Item).Key, thing["id"]) {
		name := t.lot(x, nil).name
		names[strings.ToLower(name)] = true
		if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			if n, e := strconv.Atoi(name[len(prefix):]); e == nil {
				last = max(last, n)
			}
		}
	}
	if !serial {
		day, _ := move[t.moves.field(t.Moves.Date).Key].(string)
		name := prefix + strings.ReplaceAll(day, "-", "")[2:]
		for n, base := 2, name; names[strings.ToLower(name)]; n++ {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		return []lot{{name: name, quantity: want}}, nil
	}
	n := int(want.Num().Int64())
	if n > mostNumbers {
		return nil, fmt.Errorf("take in at most %d serial numbers at once", mostNumbers)
	}
	var out []lot
	for i := 1; i <= n; i++ {
		out = append(out, lot{name: fmt.Sprintf("%s%05d", prefix, last+i), quantity: big.NewRat(1, 1)})
	}
	return out, nil
}

// count compares what somebody found in a place with what should be there.
func (t *tracing) count(s *State, move, thing Row, given []lot, serial bool, net *big.Rat) (enter, leave []lot, e error) {
	here := t.at(s, thing["id"], move[t.moves.field(t.Moves.Place).Key])
	after := new(big.Rat).Add(together(here), net)
	if e = settleAmounts(given, serial, after, t.a.recordTitle(*t.items, thing)); e != nil {
		return
	}
	found := map[int]bool{}
	for i := range given {
		x := &given[i]
		j := slices.IndexFunc(here, func(h lot) bool { return strings.EqualFold(h.name, x.name) })
		if j < 0 {
			known := t.named(s, thing["id"], x.name)
			if e = t.meets(s, known, *x, serial); e != nil {
				return
			}
			if known != nil {
				x.name = t.lot(known, nil).name
			}
			enter = append(enter, lot{known, x.name, x.expiry, x.quantity})
			continue
		}
		found[j] = true
		x.name = here[j].name
		more := new(big.Rat).Sub(x.quantity, here[j].quantity)
		if more.Sign() > 0 {
			enter = append(enter, lot{here[j].row, x.name, "", more})
		} else if more.Sign() < 0 {
			leave = append(leave, lot{here[j].row, x.name, "", more.Neg(more)})
		}
	}
	for j, x := range here {
		if !found[j] {
			leave = append(leave, x)
		}
	}
	return
}

const unnumberedName = "Not numbered"

// opened finds or makes the stand-in for stock without a number.
func (t *tracing) opened(s *State, thing Row) (Row, error) {
	if x := t.unnumbered(s, thing["id"]); x != nil {
		return x, nil
	}
	return t.a.applyDocument(s, *t.numbers, 0, Row{t.Numbers.Name: unnumberedName, t.Numbers.Item: thing["id"], t.Numbers.Open: true}, false, "@workflow")
}

// naming is the first text at the end of some paths that names a number.
func (a *Engine) naming(s *State, r *Resource, x Row, paths []string) string {
	for _, path := range paths {
		_, v := a.traced(s, r, x, path)
		text, _ := v.(string)
		if given, e := readLots(text); e == nil && len(given) > 0 {
			return text
		}
	}
	return ""
}

// namesNumbers settles which numbers a new record is about, before it is saved.
func (a *Engine) namesNumbers(s *State, r Resource, x Row) error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Traces)) {
		t := a.tracing(name)
		for _, n := range t.Names {
			if n.Resource != r.Route || n.Scope != "" && !t.full().eligible(Action{Resource: r.Route, Scope: n.Scope}, x) {
				continue
			}
			thing := s.find(t.items.Route, num(x[r.field(n.Item).Key]))
			want := decimal(x[r.field(n.Quantity).Key])
			if thing == nil || want.Sign() <= 0 {
				continue
			}
			kind := cmp.Or(argString(thing, t.items.field(t.Items.Kind).Key), "None")
			if kind == "None" {
				continue
			}
			key := r.field(n.Numbers).Key
			text, _ := x[key].(string)
			given, e := readLots(text)
			if e != nil {
				return e
			}
			var chosen []lot
			if n.Place != "" {
				chosen, e = t.here(s, thing, x[r.field(n.Place).Key], given, kind == "Serial", want)
			} else if from := t.full().naming(s, &r, x, n.Among); from != "" {
				chosen, e = t.outOf(thing, from, given, kind == "Serial", want)
			} else {
				continue
			}
			if e != nil {
				return e
			}
			x[key] = t.write(chosen, kind == "Serial")
			if f := r.field(n.Numbers); !f.check(x[key]) {
				return fmt.Errorf("invalid %s%s", f.Name, f.because(x[key]))
			}
		}
	}
	return nil
}

// which asks for numbers when there is more than one way to choose them.
func (t *tracing) which(thing Row, serial bool) error {
	title := t.a.recordTitle(*t.items, thing)
	if serial {
		return fmt.Errorf("say which serial numbers of %s it is about", title)
	}
	return fmt.Errorf("say which batches of %s it is about, such as B-12 x 5", title)
}

// here settles numbers that lie in a place and that nobody holds.
func (t *tracing) here(s *State, thing Row, place any, given []lot, serial bool, want *big.Rat) ([]lot, error) {
	move := Row{t.moves.field(t.Moves.Place).Key: place}
	if len(given) == 0 {
		usable := slices.DeleteFunc(t.at(s, thing["id"], place), func(x lot) bool { return !t.open(x.row) && t.held(x, t.a.day(0)) != "" })
		if len(usable) != 1 && together(usable).Cmp(want) != 0 || together(usable).Cmp(want) < 0 {
			return nil, t.which(thing, serial)
		}
		out, _ := takes(usable, want)
		return out, nil
	}
	out, e := t.leave(s, move, thing, given, serial, want, t.a.day(0))
	for _, x := range out {
		if e == nil && x.row == nil {
			return nil, fmt.Errorf("%s has no number %s", t.a.recordTitle(*t.items, thing), x.name)
		}
	}
	return out, e
}

// outOf settles numbers that have to stand in a text.
func (t *tracing) outOf(thing Row, text string, given []lot, serial bool, want *big.Rat) ([]lot, error) {
	from, e := readLots(text)
	if e != nil {
		return nil, e
	}
	for i := range from {
		if from[i].quantity == nil && (serial || len(from) > 1) {
			from[i].quantity = big.NewRat(1, 1)
		} else if from[i].quantity == nil {
			from[i].quantity = want
		}
	}
	if len(given) == 0 {
		if len(from) == 1 && !serial {
			from[0].quantity = want
			return from, nil
		}
		if together(from).Cmp(want) != 0 {
			return nil, t.which(thing, serial)
		}
		return from, nil
	}
	if e = settleAmounts(given, serial, want, t.a.recordTitle(*t.items, thing)); e != nil {
		return nil, e
	}
	for i := range given {
		j := slices.IndexFunc(from, func(x lot) bool { return strings.EqualFold(x.name, given[i].name) })
		if j < 0 {
			return nil, fmt.Errorf("%s is not one of these numbers: %s", given[i].name, text)
		}
		if from[j].quantity.Cmp(given[i].quantity) < 0 {
			return nil, fmt.Errorf("there are only %s of %s here", plain(asNumber(from[j].quantity)), from[j].name)
		}
		given[i].name = from[j].name
	}
	return given, nil
}

// numbersItem follows an item that starts or stops having numbers. The stock
// it has keeps its amount, under a stand-in that later moves replace.
func (a *Engine) numbersItem(s *State, r Resource, before, x Row) error {
	for _, name := range slices.Sorted(maps.Keys(a.config.Traces)) {
		c := a.config.Traces[name]
		if c.Items.Resource != r.Route {
			continue
		}
		key := r.field(c.Items.Kind).Key
		was, is := cmp.Or(argString(before, key), "None"), cmp.Or(argString(x, key), "None")
		if was == is {
			continue
		}
		t := a.tracing(name)
		m := func(name string) string { return t.moves.field(name).Key }
		stock := map[any]*big.Rat{}
		var order []any
		for _, move := range s.where(t.moves.Route, m(c.Moves.Item), x["id"]) {
			at := move[m(c.Moves.Place)]
			if stock[at] == nil {
				stock[at] = new(big.Rat)
				order = append(order, at)
			}
			stock[at].Add(stock[at], new(big.Rat).Sub(decimal(move[m(c.Moves.In)]), decimal(move[m(c.Moves.Out)])))
		}
		for _, at := range order {
			for _, l := range t.at(s, x["id"], at) {
				if e := t.enterRow(s, l.row, nil, at, nil, l.quantity); e != nil {
					return e
				}
			}
			if is == "None" || stock[at].Sign() <= 0 {
				continue
			}
			open, e := t.opened(s, x)
			if e != nil {
				return e
			}
			if e = t.enterRow(s, open, nil, at, stock[at], nil); e != nil {
				return e
			}
		}
	}
	return nil
}

// fixedMove refuses to change a move after its numbers are written down.
func (a *Engine) fixedMove(s *State, r Resource, before, x Row) error {
	for name, c := range a.config.Traces {
		if c.Moves.Resource != r.Route {
			continue
		}
		t := a.tracing(name)
		for _, k := range []string{c.Moves.Item, c.Moves.Place, c.Moves.In, c.Moves.Out, c.Moves.Numbers} {
			if key := r.field(k).Key; before[key] != x[key] && len(s.where(t.entries.Route, t.entries.field(c.Entries.Move).Key, x["id"])) > 0 {
				return fmt.Errorf("the numbers of this move are written down. Reverse it with another one")
			}
		}
	}
	return nil
}

// writeBack puts the numbers a move ended up with on the line or the document
// that asked for it, so that people see them where they look.
func (a *Engine) writeBack(s *State, w *Rule, made map[string]int, created Row, from ...record) error {
	for _, c := range a.config.Traces {
		ref, _ := w.Values[c.Moves.Numbers].(string)
		if c.Moves.Resource != w.Create || !strings.HasPrefix(ref, "$") {
			continue
		}
		text := created[a.resource(w.Create).field(c.Moves.Numbers).Key]
		r, id, key := from[0].resource, num(from[0].row["id"]), ref[1:]
		if rest, ok := strings.CutPrefix(ref, newRecord); ok {
			route, name, _ := strings.Cut(rest, ".")
			r, id, key = a.resource(route), made[route], name
		}
		f := r.fieldOrNil(key)
		if f == nil || text == nil || s.find(r.Route, id)[f.Key] == text {
			continue
		}
		if _, e := a.settleRow(s, *r, id, Row{f.Key: text}); e != nil {
			return e
		}
	}
	return nil
}

// split lists the numbers of a source for a rule that repeats over them.
func (a *Engine) split(s *State, p *Split, made map[string]int, from ...record) ([]Row, error) {
	t := a.tracing(p.Trace)
	text, _ := a.valueOf(s, p.Numbers, made, from...).(string)
	lots, e := readLots(text)
	if e != nil {
		return nil, e
	}
	item := a.valueOf(s, p.Item, made, from...)
	claimed := map[string]bool{}
	if p.Unclaimed {
		claimed = t.claimed(s, item, from...)
	}
	var out []Row
	for _, x := range lots {
		row := t.named(s, item, x.name)
		if row == nil && strings.EqualFold(x.name, unnumberedName) {
			row = t.unnumbered(s, item)
		}
		if row == nil || claimed[strings.ToLower(x.name)] {
			continue
		}
		if x.quantity == nil {
			x.quantity = big.NewRat(1, 1)
		}
		l := t.lot(row, x.quantity)
		number := Row{"id": row["id"], "name": l.name, "quantity": asNumber(l.quantity)}
		if l.expiry != "" {
			number["expiry"] = l.expiry
		}
		out = append(out, number)
	}
	return out, nil
}

// claimed lists the batches of an item that other records hold on to, in small
// letters.
func (t *tracing) claimed(s *State, item any, but ...record) map[string]bool {
	out := map[string]bool{}
	if thing := s.find(t.items.Route, num(item)); thing == nil || thing[t.items.field(t.Items.Kind).Key] == "Serial" {
		return out
	}
	for _, c := range t.Claims {
		r := t.full().resource(c.Resource)
		for _, x := range s.where(r.Route, r.field(c.Item).Key, item) {
			if slices.ContainsFunc(but, func(b record) bool { return b.resource.Route == r.Route && b.row["id"] == x["id"] }) || !t.full().eligible(Action{Resource: r.Route, Scope: c.Scope}, x) {
				continue
			}
			lots, _ := readLots(argString(x, r.field(c.Numbers).Key))
			for _, l := range lots {
				out[strings.ToLower(l.name)] = true
			}
		}
	}
	return out
}

// valuesOf fills in the values of a split rule for one number.
func (a *Engine) valuesOf(s *State, p *Split, number Row, made map[string]int, from ...record) Row {
	out := Row{}
	for k, v := range p.Values {
		ref, _ := v.(string)
		if name, ok := strings.CutPrefix(ref, "$number."); ok {
			v = number[name]
		} else {
			v = a.valueOf(s, v, made, from...)
		}
		if v != nil {
			out[k] = v
		}
	}
	return out
}

// numbersFor is what a form needs to offer numbers: those that can leave a
// place, or those that can come back, and the ones it would take by itself.
// With names a link of the move, such as mov_dlv_fk:12.
func (a *Engine) numbersFor(name string, item, place int, with, way, only string, quantity float64) (Row, error) {
	t := a.tracing(name)
	if t == nil || a.resource(t.numbers.Route) == nil || a.resource(t.items.Route) == nil {
		return nil, missing
	}
	s := &t.full().state
	thing := a.state.find(t.items.Route, item)
	if thing == nil {
		return nil, missing
	}
	kind := cmp.Or(argString(s.find(t.items.Route, item), t.items.field(t.Items.Kind).Key), "None")
	id := float64(item)
	move := Row{t.moves.field(t.Moves.Place).Key: float64(place)}
	if link, value, ok := strings.Cut(with, ":"); ok {
		f := t.moves.field(link)
		if f == nil || f.Ref == "" {
			return nil, fmt.Errorf("unknown link %s", link)
		}
		move[f.Key] = float64(parseID(value))
	}
	var lots []lot
	if way == "in" {
		lots, _ = t.outstanding(s, id, move)
	} else {
		lots = among(t.ready(s, id, move), only)
	}
	free, day := t.has(move, t.Free) || way == "in", a.day(0)
	gone, stays := t.outside(s, move), t.stays(s, id, move)
	list, usable := []Row{}, []lot{}
	var open []lot
	for _, x := range lots {
		why := ""
		if way != "in" && stays(x.row) {
			why = onHold
		} else if !free && !(gone && t.called(x.row)) {
			why = t.held(x, day)
		}
		row := Row{"id": x.row["id"], "name": x.name, "quantity": asNumber(x.quantity), "expiry": x.expiry, "held": why, "open": t.open(x.row)}
		list = append(list, row)
		if t.open(x.row) {
			open = append(open, x)
		} else if why == "" {
			usable = append(usable, x)
		}
	}
	if t.shifts(move) {
		t.heldLast(usable, day)
	}
	out := Row{"kind": kind, "numbers": list, "suggestion": "", "usable": asNumber(new(big.Rat).Add(together(usable), together(open)))}
	want := decimal(quantity)
	if want.Sign() > 0 && (kind == "Batch" || together(usable).Cmp(want) == 0) {
		if chosen, left := takes(append(usable, open...), want); left.Sign() == 0 {
			out["suggestion"] = t.write(chosen, kind == "Serial")
		}
	}
	return out, nil
}

// numberHistory is every move of one number, the oldest first. A role sees the
// moves and places it can read, and the amounts of all of them.
func (a *Engine) numberHistory(name string, id int) (Row, error) {
	t := a.tracing(name)
	if t == nil || a.resource(t.numbers.Route) == nil {
		return nil, missing
	}
	x := a.state.find(t.numbers.Route, id)
	if x == nil {
		return nil, missing
	}
	s := &t.full().state
	e := t.entries
	read := func(route string, id any) any {
		r := a.resource(route)
		if r == nil {
			return nil
		}
		if row := a.state.find(route, num(id)); row != nil {
			return a.context(*r, row, 0)
		}
		return nil
	}
	rows, left := []Row{}, new(big.Rat)
	for _, entry := range s.where(e.Route, e.field(t.Entries.Number).Key, x["id"]) {
		in, out := entry[e.field(t.Entries.In).Key], entry[e.field(t.Entries.Out).Key]
		left.Add(left, decimal(in))
		left.Sub(left, decimal(out))
		place := t.entries.field(t.Entries.Place)
		rows = append(rows, Row{"in": in, "out": out, "left": asNumber(left), "move": read(t.moves.Route, entry[e.field(t.Entries.Move).Key]), "place": read(place.Ref, entry[place.Key])})
	}
	where := []Row{}
	for _, p := range s.where(t.places.Route, t.places.field(t.Places.Number).Key, x["id"]) {
		if n, _ := p[t.places.field(t.Places.Quantity).Key].(float64); n != 0 {
			place := t.places.field(t.Places.Place)
			where = append(where, Row{"quantity": n, "place": read(place.Ref, p[place.Key])})
		}
	}
	return Row{"id": id, "rows": rows, "places": where, "left": asNumber(left)}, nil
}

// Code is a field that people scan, such as the code of a product.
type Code struct {
	Resource, Field string
	// Upper names another field to show with it, such as the product of a
	// serial number.
	About string `json:"About,omitempty"`
}

func (a *Engine) checkCodes() error {
	for _, c := range a.config.Codes {
		r := a.resource(c.Resource)
		f := r.fieldOrNil(c.Field)
		if f == nil || f.Type != "string" || f.protected() || a.isLine(c.Resource) {
			return fmt.Errorf("codes cannot use %s of %s", c.Field, c.Resource)
		}
		if g := r.field(c.About); c.About != "" && (g == nil || g.Ref == "") {
			return fmt.Errorf("codes need a link instead of %s", c.About)
		}
	}
	return nil
}

// scanned finds the records a scanned code stands for. A document number such
// as DLV-12 works as well.
func (a *Engine) scanned(code string) []Row {
	code = strings.TrimSpace(code)
	out := []Row{}
	add := func(r *Resource, x Row, about string) {
		row := Row{"route": r.Route, "id": x["id"], "title": a.recordTitle(*r, x), "href": a.recordPath(r.Route, num(x["id"])), "noun": r.noun(), "about": ""}
		if f := r.field(about); f != nil {
			if to := a.state.find(f.Ref, num(x[f.Key])); to != nil {
				row["about"], row["of"], row["ofRoute"] = a.recordTitle(*a.resource(f.Ref), to), to["id"], f.Ref
			}
		}
		out = append(out, row)
	}
	if code == "" || len(code) > 200 {
		return out
	}
	for _, c := range a.config.Codes {
		r := a.resource(c.Resource)
		if r == nil || r.field(c.Field) == nil {
			continue
		}
		key, code := r.field(c.Field).Key, code
		if r.field(c.Field).Bare {
			code, _ = bared(code).(string)
		}
		for _, x := range a.sameText(r, c.Field, code) {
			if len(out) < 20 && strings.EqualFold(argString(x, key), code) {
				add(r, x, c.About)
			}
		}
	}
	if prefix, id, ok := strings.Cut(code, "-"); ok && parseID(id) > 0 {
		for i := range a.model {
			r := &a.model[i]
			if strings.EqualFold(r.prefix(), prefix) && !a.isLine(r.Route) && !slices.Contains(a.internal(), r.Route) {
				if x := a.state.find(r.Route, parseID(id)); x != nil {
					add(r, x, "")
				}
			}
		}
	}
	return out
}

// traceTools offers what this role can read.
func (a *Engine) traceTools() []Row {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(a.config.Traces)) {
		if a.resource(a.config.Traces[name].Numbers.Resource) != nil {
			names = append(names, name)
		}
	}
	var out []Row
	if len(names) > 0 {
		of := Row{"type": "string", "enum": names}
		id := Row{"type": "integer", "minimum": 1}
		out = append(out, tool("number_history", "Follow one batch or serial number from where it came to where it went, and say where it is now.", schema(Row{"name": of, "id": id}, "name", "id")),
			tool("number_trail", "List the numbers that a batch or serial number was made from, and those it went into, across work orders.", schema(Row{"name": of, "id": id}, "name", "id")),
			tool("number_reach", "Trace a batch or serial number, or everything that one document brought in, both ways: all numbers it reached or was made from, and the documents that used them.", schema(Row{"name": of, "id": id, "by": Row{"type": "string", "description": "Link of a move to the document, such as mov_rcp_fk. Leave it out to start from a number."}}, "name", "id")),
			tool("numbers_available", "List the batches or serial numbers of an item that can leave a place, the first to expire first, and suggest which to take.", schema(Row{"name": of, "item": id, "place": id, "quantity": Row{"type": "number", "minimum": 0}}, "name", "item", "place")))
	}
	if len(a.config.Codes) > 0 {
		out = append(out, tool("find_code", "Find the record a scanned code stands for, such as a product code, a serial number or DLV-12.", schema(Row{"code": Row{"type": "string"}}, "code")))
	}
	return out
}
