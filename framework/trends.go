package binnenkern

import (
	"fmt"
	"maps"
	"math/big"
	"slices"
)

// Trend names a resource that writes down how a number of a record goes up
// and down, such as what a subscription brings in each month. The framework
// adds one record a save, with the reason, and nobody edits them. The changes
// of all records add up to the total of today, and those of a month say why it
// is not the total of the month before.
type Trend struct {
	// These are fields of the movement. Of links to the record.
	Of, Day, Kind, Before, After, Change string
	// Value is the number to follow. It is in the currency of the books.
	Value string
	// Own is the same number in the currency of the record. When only the rate
	// moved, the reason is Rate. Kept holds it on the movement.
	Own  string `json:"Own,omitempty"`
	Kept string `json:"Kept,omitempty"`
	Rate string `json:"Rate,omitempty"`
	// Start is the day of the first movement of a record from before this was
	// kept.
	Start string `json:"Start,omitempty"`
	// These are values of Kind: the first number, one after nothing, more, less
	// and nothing at all.
	New, Again, More, Less, Stopped string
	// Ends names another reason for nothing at all while the record is in a
	// view, such as one that is only paused.
	Ends map[string]string `json:"Ends,omitempty"`
	// Causes names fields whose change explains the movement, each with its
	// reason, such as the day on which a price rose.
	Causes map[string]string `json:"Causes,omitempty"`
}

func (a *Engine) checkTrends() error {
	for route, m := range a.config.Trends {
		bad := func(why string) error { return fmt.Errorf("trend %s %s", route, why) }
		link := a.resource(route).fieldOrNil(m.Of)
		if link == nil || link.Ref == "" || link.Optional || a.isLine(route) {
			return bad("needs a link to its record")
		}
		of := a.resource(link.Ref)
		want := []wantedField{{m.Day, "date", "", false, false, ""}, {m.Kind, "string", "", false, false, ""}, {m.Before, "number", "", false, false, ""}, {m.After, "number", "", false, false, ""}, {m.Change, "number", "", false, false, ""}}
		if m.Own != "" {
			want = append(want, wantedField{m.Kept, "number", "", false, false, ""})
		}
		if e := a.checkFields("movements", route, want); e != nil {
			return e
		}
		value := of.fieldOrNil(m.Value)
		if !numeric(value) || value.protected() || value.CurrencyField != "" || m.Own != "" && !numeric(of.fieldOrNil(m.Own)) {
			return bad("needs a number to follow, in the currency of the books")
		}
		for _, name := range []string{m.Before, m.After, m.Change} {
			if a.resource(route).field(name).Unit != value.Unit {
				return bad("needs the unit of that number in " + name)
			}
		}
		if f := of.fieldOrNil(m.Start); m.Start != "" && (f == nil || f.Type != "date") {
			return bad("cannot begin on " + m.Start)
		}
		kinds := []string{m.New, m.Again, m.More, m.Less, m.Stopped}
		if m.Own != "" {
			kinds = append(kinds, m.Rate)
		}
		for view, kind := range m.Ends {
			if a.config.Views[of.Route][view] == nil {
				return bad("has an unknown view " + view)
			}
			kinds = append(kinds, kind)
		}
		for name, kind := range m.Causes {
			if f := of.fieldOrNil(name); f == nil || f.protected() {
				return bad("has an unknown cause " + name)
			}
			kinds = append(kinds, kind)
		}
		for _, kind := range kinds {
			if !slices.Contains(a.resource(route).field(m.Kind).Enum, kind) {
				return bad("has no reason " + kind)
			}
		}
	}
	return nil
}

func (a *Engine) movesOn(route string) bool {
	for name, m := range a.config.Trends {
		if name == route || a.resource(name).field(m.Of).Ref == route {
			return true
		}
	}
	return false
}

// noteTrends writes down the numbers that changed since the last movement.
func (a *Engine) noteTrends(s *State, all bool) error {
	for _, route := range slices.Sorted(maps.Keys(a.config.Trends)) {
		m := a.config.Trends[route]
		r := a.resource(route)
		of := a.resource(r.field(m.Of).Ref)
		link := r.field(m.Of).Key
		var ids []int
		if all || s.touched == nil {
			for x := range a.each(s, of.Route) {
				ids = append(ids, num(x["id"]))
			}
		} else {
			ids = slices.Sorted(maps.Keys(s.touched[of.Route]))
		}
		for id := range rested(a, s, a.near(s, of.Route, ids, column{route, link})) {
			if x := s.find(of.Route, id); x != nil {
				if e := a.moveOne(s, m, r, of, x, all); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

func (a *Engine) moveOne(s *State, m Trend, r, of *Resource, x Row, all bool) error {
	key := func(name string) string { return r.field(name).Key }
	id := num(x["id"])
	var last, earlier Row
	for _, y := range s.where(r.Route, key(m.Of), float64(id)) {
		if last == nil || num(y["id"]) > num(last["id"]) {
			last, earlier = y, last
		} else if earlier == nil || num(y["id"]) > num(earlier["id"]) {
			earlier = y
		}
	}
	saved := func(y Row) bool { return y != nil && a.state.find(r.Route, num(y["id"])) != nil }
	// Within one save the last movement is still open.
	own := last != nil && !all && !saved(last)
	base := last
	if own {
		base = earlier
	}
	before, mine := new(big.Rat), new(big.Rat)
	if base != nil {
		before = decimal(base[key(m.After)])
		if m.Own != "" {
			mine = decimal(base[key(m.Kept)])
		}
	}
	after := decimal(x[of.field(m.Value).Key])
	change := new(big.Rat).Sub(after, before)
	// What stood still and then stops for good has a movement without a number.
	stopped := false
	if base != nil && after.Sign() == 0 && change.Sign() == 0 {
		now := m.Stopped
		for view, kind := range m.Ends {
			stopped = stopped || base[key(m.Kind)] == kind
			if a.inView(of, view)(x) {
				now = kind
			}
		}
		stopped = stopped && now == m.Stopped
	}
	if change.Sign() == 0 && !stopped {
		if own {
			s.remove(r.Route, num(last["id"]))
		}
		return nil
	}
	kind := m.More
	switch {
	case after.Sign() == 0:
		kind = m.Stopped
		for _, view := range slices.Sorted(maps.Keys(m.Ends)) {
			if a.inView(of, view)(x) {
				kind = m.Ends[view]
			}
		}
	case base == nil:
		kind = m.New
	case before.Sign() == 0:
		kind = m.Again
	case m.Own != "" && decimal(x[of.field(m.Own).Key]).Cmp(mine) == 0:
		kind = m.Rate
	default:
		if change.Sign() < 0 {
			kind = m.Less
		}
		if old := a.state.find(of.Route, id); old != nil {
			for _, name := range slices.Sorted(maps.Keys(m.Causes)) {
				if f := of.field(name); old[f.Key] != x[f.Key] {
					kind = m.Causes[name]
				}
			}
		}
	}
	day := a.day(0)
	if all && base == nil && m.Start != "" {
		if first := argString(x, of.field(m.Start).Key); first != "" && first < day {
			day = first
		}
	}
	number := func(name string, v *big.Rat) float64 { return r.field(name).round(v) }
	want := Row{key(m.Of): float64(id), key(m.Day): day, key(m.Kind): kind, key(m.Before): number(m.Before, before), key(m.After): number(m.After, after), key(m.Change): number(m.Change, change)}
	if m.Own != "" {
		want[key(m.Kept)] = x[of.field(m.Own).Key]
	}
	current := []Row{}
	if own {
		current = append(current, last)
	}
	return a.keepPart(s, r, current, 0, want)
}
