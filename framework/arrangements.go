package binnenkern

import (
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"time"
)

// Arrangement lets people arrange the groups of a report themselves, such as the
// ledger accounts of a profit and loss statement. A record is a layout, and its
// lines say what comes below each other. The report itself stays as it is: a
// layout only decides which groups stand where, and what is added up.
type Arrangement struct {
	// Lines are the lines of a layout, and Groups the records that the report
	// groups by, such as ledger accounts. They are put in order by their number.
	Lines, Groups string
	// These are fields of a line. Name is its text. From and Until are the first
	// and the last record it takes. Without Until it takes one.
	Name, Kind, From, Until string
	// Kinds says what the values of Kind mean: heading, groups, sum, total,
	// result or share. See laidKinds.
	Kinds map[string]string
	// Side is a choice of a group, such as the type of an account. The groups in
	// Turned count the other way around, such as income, so that both sides are
	// shown as positive numbers.
	Side   string
	Turned []string
}

// laidKinds are a heading, each group on a line of its own, a range of groups as
// one amount, the total since the last heading, the result of everything above,
// and the last total or result as a share of the first amount.
var laidKinds = []string{"heading", "groups", "sum", "total", "result", "share"}

func (a *Engine) checkArrangements() error {
	for route, l := range a.config.Arrangements {
		bad := func(what string) error { return fmt.Errorf("arrangement %s needs %s", route, what) }
		lines, groups := a.resource(l.Lines), a.resource(l.Groups)
		if a.resource(route) == nil || lines == nil || groups == nil || a.config.Lines[l.Lines].Parent != route {
			return bad("lines of its own and the records to arrange")
		}
		if f := lines.field(l.Name); f == nil || f.Type != "string" || !f.Optional || f.protected() {
			return bad("an optional text on each line")
		}
		for _, name := range []string{l.From, l.Until} {
			if f := lines.field(name); f == nil || f.Ref != l.Groups || !f.Optional {
				return bad("an optional first and last record on each line")
			}
		}
		kind, side := lines.field(l.Kind), groups.field(l.Side)
		if kind == nil || len(kind.Enum) == 0 || kind.Optional || len(kind.Enum) != len(l.Kinds) {
			return bad("a meaning for every kind of line")
		}
		for _, value := range kind.Enum {
			if !slices.Contains(laidKinds, l.Kinds[value]) {
				return bad("a meaning for every kind of line")
			}
		}
		if side == nil || len(side.Enum) == 0 || side.Optional || len(l.Turned) == 0 {
			return bad("a choice for the side of a record")
		}
		for _, value := range l.Turned {
			if !slices.Contains(side.Enum, value) {
				return bad("known values in Turned")
			}
		}
	}
	return nil
}

// ArrangedLine is a line of an arranged report. Amounts has one number for each
// period, and none in a heading. A share is a percentage, and Empty says
// that there was nothing to divide by.
type ArrangedLine struct {
	Kind, Name string
	Group      Row
	Amounts    []float64
	Empty      []bool
}

// Arranged is an arranged report, with the period of each column. Missing are groups of the same sides that have an
// amount but no place in the layout, and Twice those that have more than one.
type Arranged struct {
	Periods        []string
	Lines, Missing []ArrangedLine
	Twice          []Row
}

type laidSums []*big.Rat

func newSums(n int) laidSums {
	out := make(laidSums, n)
	for i := range out {
		out[i] = new(big.Rat)
	}
	return out
}
func (s laidSums) add(x laidSums, turn bool) {
	for i := range s {
		if turn {
			s[i].Sub(s[i], x[i])
		} else {
			s[i].Add(s[i], x[i])
		}
	}
}
func (s laidSums) zero() bool {
	return !slices.ContainsFunc(s, func(x *big.Rat) bool { return x.Sign() != 0 })
}

// amounts writes the sums, the other way around for a side that is turned.
func (s laidSums) amounts(turn bool) []float64 {
	out := make([]float64, len(s))
	for i, x := range s {
		if out[i], _ = x.Float64(); turn && out[i] != 0 {
			out[i] = -out[i]
		}
	}
	return out
}

// arrange lays a collection of a report out, with a column for each period. A
// period is a text or a list of them. An empty one is left out.
func (v *view) arrange(route string, id any, report, collection string, periods ...any) (*Arranged, error) {
	l, ok := v.a.config.Arrangements[route]
	if !ok {
		return nil, fmt.Errorf("there is no layout %s", route)
	}
	out, sets := &Arranged{}, []*collectionResult{}
	for _, x := range periods {
		some, _ := x.([]string)
		if one, ok := x.(string); ok {
			some = []string{one}
		}
		for _, period := range some {
			if period == "" {
				continue
			}
			answer, e := v.a.runReport(report, period, v.a.policy == nil)
			if e != nil {
				return nil, e
			}
			all, _ := answer["collections"].(map[string]*collectionResult)
			if all[collection] == nil {
				return nil, fmt.Errorf("unknown collection %s of the report %s", collection, report)
			}
			out.Periods, sets = append(out.Periods, period), append(sets, all[collection])
		}
	}
	lines, e := v.lines(l.Lines, id)
	if e != nil {
		return nil, e
	}
	groups := v.a.resource(l.Groups)
	if groups == nil {
		return nil, forbidden
	}
	key := groups.prefix() + "_id"
	rows := slices.Clone(v.rows(l.Groups))
	slices.SortStableFunc(rows, func(a, b Row) int { return num(a[key]) - num(b[key]) })
	nets := map[string]laidSums{}
	for i, set := range sets {
		for _, b := range set.Balances {
			if nets[b.Value] == nil {
				nets[b.Value] = newSums(len(sets))
			}
			if _, ok := nets[b.Value][i].SetString(b.Net.String()); !ok {
				return nil, fmt.Errorf("the layout %s cannot read an amount", route)
			}
		}
	}
	of := func(x Row) laidSums {
		if s := nets[plain(x[key])]; s != nil {
			return s
		}
		return newSums(len(sets))
	}
	turned := func(x Row) bool { return slices.Contains(l.Turned, argString(x, l.Side)) }
	placed, sides := map[int]int{}, map[string]bool{}
	section, all := newSums(len(sets)), newSums(len(sets))
	// A total is shown from the side of what it starts with.
	var first, last []float64
	fresh, begun, sectionTurned, allTurned := true, false, false, false
	for _, line := range lines {
		kind, name := l.Kinds[argString(line, l.Kind)], argString(line, l.Name)
		switch kind {
		case "heading":
			out.Lines = append(out.Lines, ArrangedLine{Kind: kind, Name: name})
			section, fresh = newSums(len(sets)), true
		case "groups", "sum":
			from, until := num(line[l.From]), num(line[l.Until])
			if until == 0 {
				until = from
			}
			sum, some := newSums(len(sets)), false
			for _, x := range rows {
				n := num(x[key])
				if from == 0 || n < from || n > until {
					continue
				}
				some = true
				// What is added up together is shown from one side, so a debt
				// among what a company owns is negative.
				if fresh {
					fresh, sectionTurned = false, turned(x)
				}
				if !begun {
					begun, allTurned = true, turned(x)
				}
				placed[n]++
				sides[argString(x, l.Side)] = true
				if placed[n] == 2 {
					out.Twice = append(out.Twice, x)
				}
				s := of(x)
				sum.add(s, false)
				if kind == "groups" && !s.zero() {
					out.Lines = append(out.Lines, ArrangedLine{Kind: kind, Name: argString(x, v.a.titleField(groups)), Group: x, Amounts: s.amounts(sectionTurned)})
				}
			}
			if !some {
				continue
			}
			section.add(sum, false)
			all.add(sum, false)
			if kind == "sum" {
				out.Lines = append(out.Lines, ArrangedLine{Kind: kind, Name: name, Amounts: sum.amounts(sectionTurned)})
			}
			if first == nil {
				first = section.amounts(sectionTurned)
			}
		case "total", "result":
			last = section.amounts(sectionTurned)
			if kind == "result" {
				last = all.amounts(allTurned)
			}
			if len(out.Lines) > 0 && kind == "total" && !slices.ContainsFunc(out.Lines, func(x ArrangedLine) bool { return x.Kind == "total" || x.Kind == "result" }) {
				first = last
			}
			out.Lines = append(out.Lines, ArrangedLine{Kind: kind, Name: name, Amounts: last})
			if kind == "total" {
				section, fresh = newSums(len(sets)), true
			}
		case "share":
			x := ArrangedLine{Kind: kind, Name: name, Amounts: make([]float64, len(sets)), Empty: make([]bool, len(sets))}
			for i := range sets {
				if i >= len(first) || i >= len(last) || first[i] == 0 {
					x.Empty[i] = true
				} else {
					x.Amounts[i] = last[i] / first[i] * 100
				}
			}
			out.Lines = append(out.Lines, x)
		}
	}
	for _, x := range rows {
		if s := of(x); placed[num(x[key])] == 0 && sides[argString(x, l.Side)] && !s.zero() {
			out.Missing = append(out.Missing, ArrangedLine{Kind: "groups", Name: argString(x, v.a.titleField(groups)), Group: x, Amounts: s.amounts(turned(x))})
		}
	}
	return out, nil
}

// yearBefore is the same period a year before.
func (a *Engine) yearBefore(period string) string {
	from, until, ok := a.span(period)
	if !ok || from == "" || until == "" {
		return ""
	}
	if quarterPattern.MatchString(period) || monthPattern.MatchString(period) || yearPattern.MatchString(period) {
		year, _ := strconv.Atoi(period[:4])
		return fmt.Sprintf("%04d%s", year-1, period[4:])
	}
	first, _ := time.Parse(time.DateOnly, from)
	last, _ := time.Parse(time.DateOnly, until)
	return dayText(first.AddDate(-1, 0, 0)) + ".." + dayText(last.AddDate(0, 0, 1).AddDate(-1, 0, 0).AddDate(0, 0, -1))
}

// monthsOf lists the calendar months that a period touches, twelve at most. The
// first and the last one only have the days that are in the period.
func (a *Engine) monthsOf(period string) []string {
	from, until, ok := a.span(period)
	first, e := time.Parse(time.DateOnly, from)
	out := []string{}
	for ok && e == nil && until != "" && dayText(first) <= until && len(out) < 12 {
		next := time.Date(first.Year(), first.Month()+1, 1, 0, 0, 0, 0, time.UTC)
		end := dayText(next.AddDate(0, 0, -1))
		if first.Day() == 1 && end <= until {
			out = append(out, first.Format("2006-01"))
		} else {
			out = append(out, dayText(first)+".."+min(end, until))
		}
		first = next
	}
	return out
}
