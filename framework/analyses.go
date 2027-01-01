package binnenkern

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Analysis compares figures by any subject, such as sales by customer, product
// or person, for a period next to the one before. A choice of one subject can
// be told apart by the next one.
type Analysis struct {
	Label       string
	Description string `json:"Description,omitempty"`
	Sources     []Source
	Measures    []Measure
	Subjects    []Subject
	Goals       *Aims `json:"Goals,omitempty"`
}

// Measure is a figure of an analysis. One without Left is added up by the
// sources. Op is difference or percent of Left and Right.
type Measure struct {
	Name, Label     string
	Left, Right, Op string `json:",omitempty"`
}

// Subject tells the figures apart. None is what records without one are called.
type Subject struct {
	Name, Label string
	None        string `json:"None,omitempty"`
}

const mostSubjects = 100

func (a *Engine) checkAnalyses() error {
	for _, name := range sortedKeys(a.config.Analyses) {
		d := a.config.Analyses[name]
		bad := func(why string) error { return fmt.Errorf("analysis %s %s", name, why) }
		if _, taken := a.config.Outlooks[name]; !ident.MatchString(name) || d.Label == "" || len(d.Sources) == 0 || len(d.Measures) == 0 || len(d.Subjects) == 0 || taken {
			return bad("needs a name of its own, a label, sources, measures and subjects")
		}
		known := map[string]string{}
		added := map[string]bool{}
		for _, m := range d.Measures {
			if _, twice := known[m.Name]; twice || !ident.MatchString(m.Name) || m.Label == "" {
				return bad("needs a name and a label for every measure")
			}
			if m.Left+m.Right+m.Op == "" {
				unit, found := "", false
				for _, src := range d.Sources {
					if src.Sums[m.Name] == "" {
						continue // It says nothing about this one.
					}
					f := a.resource(src.Resource).fieldOrNil(strings.TrimPrefix(src.Sums[m.Name], "-"))
					if f == nil {
						return bad("does not add up " + m.Name + " of " + src.Resource)
					}
					if found && f.Unit != unit {
						return bad("adds " + m.Name + " up in different units")
					}
					unit, found = f.Unit, true
				}
				if !found {
					return bad("does not add up " + m.Name)
				}
				known[m.Name], added[m.Name] = unit, true
				continue
			}
			left, ok := known[m.Left]
			right, too := known[m.Right]
			if !ok || !too || left != right || m.Op != "difference" && m.Op != "percent" {
				return bad("needs two earlier measures in one unit for " + m.Name)
			}
			if known[m.Name] = left; m.Op == "percent" {
				known[m.Name] = "%"
			}
		}
		if !added[d.Measures[0].Name] {
			return bad("needs to begin with a measure that is added up")
		}
		for _, src := range d.Sources {
			if e := a.checkSource(src); e != nil {
				return bad(e.Error())
			}
			if src.Date == "" || src.Planned {
				return bad("needs a day for " + src.Resource)
			}
			for key := range src.Sums {
				if !added[key] {
					return bad("does not show " + key)
				}
			}
			for key := range src.By {
				if d.subject(key) == nil {
					return bad("has no subject " + key)
				}
			}
		}
		for i, x := range d.Subjects {
			if !ident.MatchString(x.Name) || x.Label == "" || slices.Contains(askedWith, x.Name) || slices.ContainsFunc(d.Subjects[:i], func(y Subject) bool { return y.Name == x.Name }) {
				return bad("needs a name and a label for every subject")
			}
			var first *Field
			for _, src := range d.Sources {
				if src.By[x.Name] == "" {
					continue
				}
				_, f, _ := a.way(a.resource(src.Resource), choices(src.By[x.Name])[0])
				if first != nil && (f.Ref != first.Ref || f.Type != first.Type) {
					return bad("means different things by " + x.Name)
				}
				first = f
			}
			if first == nil {
				return bad("cannot tell records apart by " + x.Name)
			}
		}
		if e := a.checkAims(d, known); e != nil {
			return bad(e.Error())
		}
	}
	return nil
}

// askedWith are words in the address that are not subjects.
var askedWith = []string{"by", "since", "period", "compare", "limit", "format", "sort", "page", "q", "scope"}

func (d Analysis) subject(name string) *Subject {
	if i := slices.IndexFunc(d.Subjects, func(x Subject) bool { return x.Name == name }); i >= 0 {
		return &d.Subjects[i]
	}
	return nil
}

// about gives the field that a subject comes from.
func (a *Engine) about(d Analysis, name string) *Field {
	for _, src := range d.Sources {
		if path := src.By[name]; path != "" {
			_, f, _ := a.way(a.resource(src.Resource), choices(path)[0])
			return f
		}
	}
	return nil
}

// addedUp lists the sources whose totals per day are worth keeping.
func (a *Engine) addedUp() []Source {
	var out []Source
	for _, name := range sortedKeys(a.config.Analyses) {
		out = append(out, a.config.Analyses[name].Sources...)
	}
	return out
}

// mayFigure tells whether the caller reads an analysis or an outlook.
func (a *Engine) mayFigure(name string, editor bool) bool {
	_, one := a.config.Analyses[name]
	_, two := a.config.Outlooks[name]
	_, three := a.config.Forecasts[name]
	if !one && !two && !three {
		return false
	}
	if a.policy == nil {
		return editor
	}
	_, ok := a.policy.Figures[name]
	return ok
}

func (a *Engine) checkFigures(p Policy) error {
	for _, name := range sortedKeys(p.Figures) {
		own := p.Figures[name]
		if d, ok := a.config.Forecasts[name]; ok {
			if x := d.subject(own); own != "" && (x == nil || x.Circle != "" || !a.leadsToPerson(d.Resource, x.Path)) {
				return fmt.Errorf("cannot be kept to its own %s by %s", name, own)
			}
			continue
		}
		d, ok := a.config.Analyses[name]
		if _, outlook := a.config.Outlooks[name]; !ok && !(outlook && own == "") {
			return fmt.Errorf("reads unknown figures %s", name)
		}
		if own == "" {
			continue
		}
		if f := a.about(d, own); f == nil || a.config.IdentityResource == "" || f.Ref != a.config.IdentityResource {
			return fmt.Errorf("cannot be kept to its own %s by %s", name, own)
		}
	}
	return nil
}

// leadsToPerson tells whether a path ends at whoever can sign in.
func (a *Engine) leadsToPerson(route, path string) bool {
	_, f, _ := a.way(a.resource(route), path)
	return f != nil && a.config.IdentityResource != "" && f.Ref == a.config.IdentityResource
}

// mine are the caller and the people of the team.
func (a *Engine) mine() []any {
	out := []any{float64(a.actor.User)}
	for _, id := range a.actor.Team {
		out = append(out, float64(id))
	}
	return out
}

// keyText is how a subject is given in an address.
func keyText(key any) string {
	if key == nil {
		return "none"
	}
	return plain(key)
}

// subjectTitle gives a subject the name that people know.
func (a *Engine) subjectTitle(x Subject, f *Field, key any) string {
	main := a.main()
	if key == nil {
		if x.None != "" {
			return x.None
		}
		return a.sayWith("Without {1}", lowerFirst(x.Label))
	}
	if f.Ref != "" {
		r := main.resource(f.Ref)
		if y := main.state.find(f.Ref, num(key)); y != nil {
			return main.recordTitle(*r, y)
		}
		return x.Label + " " + plain(key)
	}
	if len(f.Enum) > 0 {
		return a.word(plain(key))
	}
	return plain(key)
}

func asAmount(n *big.Rat) float64 {
	if n == nil {
		return 0
	}
	f, _ := n.Float64()
	return tidy(f)
}

// values works out all measures from what was added up.
func (d Analysis) values(sums map[string]*big.Rat) Row {
	out := Row{}
	for _, m := range d.Measures {
		switch m.Op {
		case "":
			out[m.Name] = asAmount(sums[m.Name])
		case "difference":
			out[m.Name] = tidy(asFloat(out[m.Left]) - asFloat(out[m.Right]))
		case "percent":
			out[m.Name] = nil
			if right := asFloat(out[m.Right]); right > 0 {
				out[m.Name] = tidy(asFloat(out[m.Left]) * 100 / right)
			}
		}
	}
	return out
}

func grown(now, before any) any {
	x, y := asFloat(now), asFloat(before)
	if y <= 0 {
		return nil
	}
	return tidy((x - y) * 100 / y)
}

// beside gives the days to compare with. A period that still runs is compared
// with as many days of the other one, because a whole one always wins.
func (a *Engine) beside(period, how string) (from, until string, part bool, ok bool) {
	first, last, ok := a.span(period)
	if !ok || first == "" || last == "" {
		return "", "", false, false
	}
	switch how {
	case "year":
		x, _ := dated(first)
		y, _ := dated(last)
		from = dayText(x.AddDate(-1, 0, 0))
		until = dayText(y.AddDate(0, 0, 1).AddDate(-1, 0, 0).AddDate(0, 0, -1))
	case "prior":
		from, until, _ = a.span(a.prior(period))
	default:
		return "", "", false, false
	}
	if now := a.day(0); first <= now && now < last {
		if end := shift(from, daysBetween(first, now)); end < until {
			until, part = end, true
		}
	}
	return from, until, part, true
}

// step is how wide the bars of a trend are.
func step(from, until string) string {
	switch n := daysBetween(from, until); {
	case n <= 45:
		return "day"
	case n <= 200:
		return "week"
	}
	return "month"
}

// barAt is the bar that a day falls in, counted from the first day.
func barAt(from, day, step string) int {
	switch step {
	case "day":
		return daysBetween(from, day)
	case "week":
		return daysBetween(from, day) / 7
	}
	x, _ := dated(from)
	y, _ := dated(day)
	return (y.Year()-x.Year())*12 + int(y.Month()) - int(x.Month())
}
func startOf(from string, i int, step string) string {
	x, _ := dated(from)
	switch step {
	case "day":
		x = x.AddDate(0, 0, i)
	case "week":
		x = x.AddDate(0, 0, 7*i)
	default:
		if i > 0 {
			x = time.Date(x.Year(), x.Month()+time.Month(i), 1, 0, 0, 0, 0, time.UTC)
		}
	}
	return dayText(x)
}

// analysis answers one question about an analysis. The address names the
// subject, the period, what to compare with, and the subjects already chosen.
func (a *Engine) analysis(name string, ask url.Values, editor bool) (Row, error) {
	d, ok := a.config.Analyses[name]
	if !ok || !a.mayFigure(name, editor) {
		return nil, forbidden
	}
	main := a.main()
	d = a.config.Analyses[name]
	by := ask.Get("by")
	only := map[string][]any{}
	chosen := []Row{}
	for _, x := range d.Subjects {
		text := ask.Get(x.Name)
		if text == "" {
			continue
		}
		f := main.about(d, x.Name)
		var key any = text
		if text == "none" {
			key = nil
		} else if f.Type == "integer" {
			n, e := strconv.Atoi(text)
			if e != nil {
				return nil, fmt.Errorf("%s is no %s", text, strings.ToLower(x.Label))
			}
			key = float64(n)
		}
		only[x.Name] = main.branch(&main.state, f.Ref, key)
		chosen = append(chosen, Row{"Name": x.Name, "Label": x.Label, "Key": text, "Title": a.subjectTitle(x, f, key)})
	}
	if a.policy != nil && a.policy.Figures[name] != "" {
		own := a.policy.Figures[name]
		mine := a.mine()
		if want := only[own]; want != nil && !slices.Contains(mine, want[0]) {
			return nil, forbidden
		} else if want != nil {
			only[own] = slices.DeleteFunc(want, func(key any) bool { return !slices.Contains(mine, key) })
		} else {
			only[own] = mine
		}
	}
	if by == "" {
		for _, x := range d.Subjects {
			if by == "" && ask.Get(x.Name) == "" {
				by = x.Name
			}
		}
		by = cmp.Or(by, d.Subjects[0].Name)
	}
	about := d.subject(by)
	if about == nil {
		return nil, fmt.Errorf("choose one of the subjects of %s", strings.ToLower(d.Label))
	}
	period := cmp.Or(ask.Get("period"), a.quarter(0))
	from, until, ok := a.span(period)
	if !ok || from == "" || until == "" {
		return nil, fmt.Errorf("use a period such as 2026-11, 2026-Q4, 2026 or 2026-11-01..2026-11-15")
	}
	how := cmp.Or(ask.Get("compare"), "prior")
	if how != "prior" && how != "year" && how != "none" {
		return nil, fmt.Errorf("compare with prior, year or none")
	}
	first, last, part, compared := a.beside(period, how)

	type line struct {
		key         any
		now, before map[string]*big.Rat
	}
	lines, order := map[any]*line{}, []any{}
	wide := step(from, until)
	bars := barAt(from, until, wide) + 1
	trend := make([][2]map[string]*big.Rat, bars)
	total := [2]map[string]*big.Rat{{}, {}}
	plus := func(to map[string]*big.Rat, sums map[string]*big.Rat) {
		for k, n := range sums {
			if to[k] == nil {
				to[k] = new(big.Rat)
			}
			to[k].Add(to[k], n)
		}
	}
	collect := func(which int, from, until string) {
		for _, src := range d.Sources {
			for _, f := range main.facts(&main.state, src, question{from: from, until: until, by: []string{by}, only: only}) {
				x := lines[f.keys[0]]
				if x == nil {
					x = &line{f.keys[0], map[string]*big.Rat{}, map[string]*big.Rat{}}
					lines[x.key] = x
					order = append(order, x.key)
				}
				if which == 0 {
					plus(x.now, f.sums)
				} else {
					plus(x.before, f.sums)
				}
				plus(total[which], f.sums)
			}
			for _, f := range main.facts(&main.state, src, question{from: from, until: until, only: only, daily: true}) {
				if i := barAt(from, f.day, wide); i >= 0 && i < bars {
					if trend[i][which] == nil {
						trend[i][which] = map[string]*big.Rat{}
					}
					plus(trend[i][which], f.sums)
				}
			}
		}
	}
	collect(0, from, until)
	if compared {
		collect(1, first, last)
	}
	lead := cmp.Or(ask.Get("sort"), d.Measures[0].Name)
	if !slices.ContainsFunc(d.Measures, func(m Measure) bool { return m.Name == lead }) {
		return nil, fmt.Errorf("sort by one of the measures")
	}
	field := main.about(d, by)
	sum, sumBefore := d.values(total[0]), d.values(total[1])
	lead1 := d.Measures[0].Name
	rows := []Row{}
	aims := a.goalbook(d, a.ownFigures(name))
	aimed := map[string]any{}
	if aims != nil {
		aimed = aims.chosen(ask)
		for _, key := range aims.keys(period, aimed, by) {
			if lines[key] == nil {
				lines[key] = &line{key, map[string]*big.Rat{}, map[string]*big.Rat{}}
				order = append(order, key)
			}
		}
	}
	// In a tree each one has what is below it too, and comes right above that.
	_, tree := main.config.Trees[field.Ref]
	over, direct, needed := map[any][]any{}, map[any]*line{}, map[any]bool{}
	if tree {
		for i := 0; i < len(order); i++ {
			key := order[i]
			over[key] = main.above(&main.state, field.Ref, key, only[by])
			if direct[key] = lines[key]; direct[key] == nil {
				direct[key] = &line{key: key}
			}
			lines[key] = &line{key, map[string]*big.Rat{}, map[string]*big.Rat{}}
			for _, up := range over[key] {
				if !slices.Contains(order, up) {
					order = append(order, up)
				}
			}
		}
		for _, key := range order {
			for _, to := range append([]any{key}, over[key]...) {
				plus(lines[to].now, direct[key].now)
				plus(lines[to].before, direct[key].before)
			}
		}
	}
	empty := func(x *line) bool {
		now, before := d.values(x.now), d.values(x.before)
		return !slices.ContainsFunc(d.Measures, func(m Measure) bool { return asFloat(now[m.Name]) != 0 || asFloat(before[m.Name]) != 0 })
	}
	for _, key := range order {
		if !empty(lines[key]) {
			for _, up := range over[key] {
				needed[up] = true
			}
		}
	}
	var goalSum *big.Rat
	for _, key := range order {
		x := lines[key]
		now, before := d.values(x.now), d.values(x.before)
		var goal Row
		if aims != nil && key != nil {
			if n := aims.of(period, with(aimed, by, key)); n != nil {
				goal = progress(n, now[d.Goals.measure(d)])
				if goalSum == nil {
					goalSum = new(big.Rat)
				}
				// One below another with a target is part of that.
				if !slices.ContainsFunc(over[key], func(up any) bool { return aims.of(period, with(aimed, by, up)) != nil }) {
					goalSum.Add(goalSum, n)
				}
			}
		}
		if empty(x) && goal == nil && !needed[key] {
			continue
		}
		row := Row{"Key": keyText(key), "Title": a.subjectTitle(*about, field, key), "Values": now, "Before": before, "Change": grown(now[lead1], before[lead1]), "Share": nil, "Open": "", "Goal": goal, "Depth": 0, "Direct": nil}
		if tree {
			if own := d.values(direct[key].now); !alike(own, now) {
				row["Direct"] = own
			}
		}
		if t := asFloat(sum[lead1]); t > 0 {
			row["Share"] = tidy(asFloat(now[lead1]) * 100 / t)
		}
		if key != nil && field.Ref != "" && a.resource(field.Ref) != nil && a.opens(field.Ref) && a.state.find(field.Ref, num(key)) != nil && a.hasPage(field.Ref, "[id].html") {
			row["Open"] = "/" + field.Ref + "/" + plain(key)
		}
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(x, y Row) int {
		for _, set := range []string{"Values", "Before"} {
			p, q := asFloat(x[set].(Row)[lead]), asFloat(y[set].(Row)[lead])
			if p != q {
				if p > q {
					return -1
				}
				return 1
			}
		}
		return strings.Compare(x["Title"].(string), y["Title"].(string))
	})
	if tree {
		rows = nested(rows, over, order)
	}
	count, limit := len(rows), parseID(ask.Get("limit"))
	if limit <= 0 || limit > 10000 {
		limit = mostSubjects
	}
	rest := Row(nil)
	if count > limit {
		now, before := map[string]*big.Rat{}, map[string]*big.Rat{}
		plus(now, total[0])
		plus(before, total[1])
		for _, m := range d.Measures {
			if m.Op != "" {
				continue
			}
			for _, row := range rows[:limit] {
				if row["Depth"] != 0 {
					continue // It is part of the one above it.
				}
				less := func(to map[string]*big.Rat, set string) {
					if to[m.Name] != nil {
						to[m.Name].Sub(to[m.Name], decimal(row[set].(Row)[m.Name]))
					}
				}
				less(now, "Values")
				less(before, "Before")
			}
		}
		rest = Row{"Count": count - limit, "Values": d.values(now), "Before": d.values(before)}
		rows = rows[:limit]
	}
	bar := []Row{}
	for i := range trend {
		at := startOf(from, i, wide)
		out := Row{"From": at, "Now": d.values(trend[i][0])[lead1], "Before": d.values(trend[i][1])[lead1], "Coming": at > a.day(0)}
		if compared {
			out["Beside"] = startOf(first, i, wide)
		}
		bar = append(bar, out)
	}
	measures := []Row{}
	units := main.units(d)
	for _, m := range d.Measures {
		measures = append(measures, Row{"Name": m.Name, "Label": m.Label, "Unit": units[m.Name], "Now": sum[m.Name], "Before": sumBefore[m.Name], "Change": grown(sum[m.Name], sumBefore[m.Name])})
	}
	subjects := []Row{}
	for _, x := range d.Subjects {
		_, fixed := only[x.Name]
		fixed = fixed && ask.Get(x.Name) != ""
		subjects = append(subjects, Row{"Name": x.Name, "Label": x.Label, "Chosen": fixed})
	}
	out := Row{"Name": name, "Label": d.Label, "Description": d.Description, "By": by, "About": about.Label, "Period": period, "From": from, "Until": until, "Compare": how, "Measures": measures, "Subjects": subjects, "Only": chosen, "Rows": rows, "Count": count, "Rest": rest, "Trend": bar, "Step": wide, "Next": d.next(by, ask), "Own": a.policy != nil && a.policy.Figures[name] != "", "Before": nil, "Goals": nil}
	if aims != nil {
		// A goal for everything on the page goes before those of its rows.
		whole := aims.of(period, aimed)
		summed := whole == nil && goalSum != nil
		if summed {
			whole = goalSum
		}
		measure := d.Goals.measure(d)
		out["Goals"] = Row{"Measure": measure, "Unit": units[measure], "Label": main.resource(d.Goals.Resource).field(d.Goals.Amount).Label, "Resource": d.Goals.Resource, "Gone": a.gone(from, until), "Summed": summed, "Rows": goalSum != nil, "Total": progress(whole, sum[measure])}
	}
	if compared {
		out["Before"] = Row{"From": first, "Until": last, "Part": part}
	}
	return out, nil
}

// nested puts each row below the one it belongs to and keeps their order.
func nested(rows []Row, over map[any][]any, order []any) []Row {
	shown := map[string]bool{}
	for _, row := range rows {
		shown[row["Key"].(string)] = true
	}
	parent := map[string]string{}
	for _, key := range order {
		for _, up := range over[key] {
			if shown[keyText(up)] {
				parent[keyText(key)] = keyText(up)
				break
			}
		}
	}
	below := map[string][]Row{}
	for _, row := range rows {
		up := parent[row["Key"].(string)]
		below[up] = append(below[up], row)
	}
	out := make([]Row, 0, len(rows))
	var walk func(up string, depth int)
	walk = func(up string, depth int) {
		for _, row := range below[up] {
			row["Depth"] = depth
			out = append(out, row)
			walk(row["Key"].(string), depth+1)
		}
	}
	walk("", 0)
	return out
}

// next is the subject to go on with once one of the current ones is chosen.
func (d Analysis) next(by string, ask url.Values) string {
	at := slices.IndexFunc(d.Subjects, func(x Subject) bool { return x.Name == by })
	for i := range d.Subjects {
		if x := d.Subjects[(at+1+i)%len(d.Subjects)]; x.Name != by && ask.Get(x.Name) == "" {
			return x.Name
		}
	}
	return by
}

// units gives the unit of each measure.
func (a *Engine) units(d Analysis) map[string]string {
	out := map[string]string{}
	for _, m := range d.Measures {
		switch m.Op {
		case "":
			for _, src := range d.Sources {
				if src.Sums[m.Name] != "" {
					out[m.Name] = a.resource(src.Resource).field(strings.TrimPrefix(src.Sums[m.Name], "-")).Unit
				}
			}
		case "percent":
			out[m.Name] = "%"
		default:
			out[m.Name] = out[m.Left]
		}
	}
	return out
}

// figuresHTTP answers for analyses, outlooks and envelopes.
func (a *Engine) figuresHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/analyses/"); ok && r.Method == "POST" && a.config.Analyses[name].Goals != nil {
		a.goalsHTTP(w, r, name, editor)
		return true
	}
	if r.Method != "GET" {
		return false
	}
	ask := r.URL.Query()
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/analyses/"); ok {
		if ask.Get("format") != "csv" {
			v, e := a.analysis(name, ask, editor)
			result(w, v, e)
			return true
		}
		ask = maps.Clone(ask)
		ask.Set("limit", "10000")
		v, e := a.analysis(name, ask, editor)
		if e != nil {
			result(w, nil, e)
			return true
		}
		a.analysisCSV(w, name, v)
		return true
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/outlooks/"); ok {
		v, e := a.outlook(name, ask, editor)
		result(w, v, e)
		return true
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/forecasts/"); ok {
		v, e := a.forecast(name, ask, editor)
		result(w, v, e)
		return true
	}
	if name, ok := strings.CutPrefix(r.URL.Path, "/api/envelopes/"); ok {
		v, e := a.figuresCall("envelope", Row{"name": name, "resource": ask.Get("resource"), "id": float64(parseID(ask.Get("id")))}, editor)
		result(w, v, e)
		return true
	}
	return false
}

func (a *Engine) analysisCSV(w http.ResponseWriter, name string, v Row) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s-%s.csv"`, name, v["By"], a.day(0)))
	fmt.Fprint(w, "\ufeff")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	head := []string{sheetText(v["About"].(string))}
	measures := v["Measures"].([]Row)
	compared := v["Before"] != nil
	for _, m := range measures {
		head = append(head, sheetText(m["Label"].(string)))
		if compared {
			head = append(head, sheetText(m["Label"].(string)+" before"))
		}
	}
	goals, _ := v["Goals"].(Row)
	if goals != nil {
		head = append(head, sheetText(goals["Label"].(string)))
	}
	out.Write(head)
	var path []string
	for _, row := range v["Rows"].([]Row) {
		// A row below another says so, because it is part of that one.
		path = append(path[:min(row["Depth"].(int), len(path))], row["Title"].(string))
		line := []string{sheetText(strings.Join(path, " / "))}
		for _, m := range measures {
			f := Field{Unit: m["Unit"].(string)}
			line = append(line, inputAmount(f, row["Values"].(Row)[m["Name"].(string)]))
			if compared {
				line = append(line, inputAmount(f, row["Before"].(Row)[m["Name"].(string)]))
			}
		}
		if goals != nil {
			text := ""
			if g, _ := row["Goal"].(Row); g != nil {
				text = inputAmount(Field{Unit: goals["Unit"].(string)}, g["Amount"])
			}
			line = append(line, text)
		}
		out.Write(line)
	}
	out.Flush()
}

// figuresCall answers the same questions for an assistant.
func (a *Engine) figuresCall(kind string, in Row, editor bool) (any, error) {
	ask := url.Values{}
	for k, v := range in {
		if text := plain(v); k != "name" && k != "only" && v != nil && text != "" && text != "0" {
			ask.Set(k, text)
		}
	}
	if only, ok := in["only"].(Row); ok {
		for k, v := range only {
			ask.Set(k, plain(v))
		}
	} else if only, ok := in["only"].(map[string]any); ok {
		for k, v := range only {
			ask.Set(k, plain(v))
		}
	}
	name := argString(in, "name")
	switch kind {
	case "analysis":
		return a.analysis(name, ask, editor)
	case "outlook":
		return a.outlook(name, ask, editor)
	case "forecast":
		return a.forecast(name, ask, editor)
	}
	if route := argString(in, "resource"); route != "" {
		return a.affects(name, route, in["id"])
	}
	if in["id"] == 0.0 || in["id"] == nil {
		return a.envelopesOf(name)
	}
	return a.envelopesOf(name, in["id"])
}

// figureTools offers only what this caller can read.
func (a *Engine) figureTools(editor bool) []Row {
	var analyses, outlooks, forecasts, envelopes []string
	for _, name := range sortedKeys(a.config.Analyses) {
		if a.mayFigure(name, editor) {
			analyses = append(analyses, name)
		}
	}
	for _, name := range sortedKeys(a.config.Outlooks) {
		if a.mayFigure(name, editor) {
			outlooks = append(outlooks, name)
		}
	}
	for _, name := range sortedKeys(a.config.Forecasts) {
		if a.mayFigure(name, editor) {
			forecasts = append(forecasts, name)
		}
	}
	for _, name := range sortedKeys(a.config.Envelopes) {
		if a.mayEnvelope(name) {
			envelopes = append(envelopes, name)
		}
	}
	text := Row{"type": "string"}
	var out []Row
	if len(analyses) > 0 {
		out = append(out, tool("analysis", "Compare figures by a subject for a period with the period before or the same one a year ago, and with the goals for them where those are set. Only keeps to chosen subjects, by their number.", schema(Row{"name": Row{"type": "string", "enum": analyses}, "by": text, "period": text, "compare": Row{"type": "string", "enum": []string{"prior", "year", "none"}}, "only": Row{"type": "object"}, "limit": Row{"type": "integer", "minimum": 1, "maximum": 10000}}, "name")))
	}
	if len(outlooks) > 0 {
		out = append(out, tool("outlook", "Say what is expected to come in and go out per week or month, and the balance after each. Late is how many days later others pay than agreed.", schema(Row{"name": Row{"type": "string", "enum": outlooks}, "by": Row{"type": "string", "enum": []string{"week", "month"}}, "count": Row{"type": "integer", "minimum": 1, "maximum": mostBuckets}, "late": Row{"type": "integer", "minimum": 0, "maximum": 365}}, "name")))
	}
	if len(forecasts) > 0 {
		out = append(out, tool("forecast", "Say how a period will end next to its goal: what is won, what people are sure of, what may come on top, and what changed in the last days. Only keeps to chosen subjects, by their number.", schema(Row{"name": Row{"type": "string", "enum": forecasts}, "by": text, "period": text, "since": Row{"type": "integer", "minimum": 1, "maximum": 366}, "only": Row{"type": "object"}}, "name")))
	}
	if len(envelopes) > 0 {
		out = append(out, tool("envelope", "Say how much of an amount such as a budget is used and left. With a resource, id is a document, and the answer says what that document does to it.", schema(Row{"name": Row{"type": "string", "enum": envelopes}, "resource": text, "id": Row{"type": "integer", "minimum": 1}}, "name")))
	}
	return out
}
