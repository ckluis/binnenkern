package binnenkern

import (
	"cmp"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Forecast says how a period will end: what is won, what people are sure of,
// what may come on top, and how far that is from the goal. Every figure can be
// told apart by person, team or any other subject with goals of its own.
type Forecast struct {
	Label       string
	Description string `json:"Description,omitempty"`
	// Resource has the deals, and Value what each is worth. Open and Won are
	// views. An open one counts on the day in Due, a won one on the day in On.
	Resource, Value, Open, Won, Due, On string
	// Weight is a choice with probabilities, such as the stage.
	Weight string `json:"Weight,omitempty"`
	// Judgment is a choice that a person makes for each deal. Sure and Likely
	// list what they can say, and Apart is what stays out of the forecast.
	Judgment string   `json:"Judgment,omitempty"`
	Sure     []string `json:"Sure,omitempty"`
	Likely   []string `json:"Likely,omitempty"`
	Apart    []string `json:"Apart,omitempty"`
	Subjects []Aimed
	Goals    *Goals `json:"Goals,omitempty"`
}

// Aimed is a subject of a forecast. Path leads to it from a deal. Circle names
// a circle, and then Path leads to a person and the subject is their team.
type Aimed struct {
	Subject
	Path   string
	Circle string `json:"Circle,omitempty"`
	// Goal is the field of a goal that says whose it is.
	Goal string `json:"Goal,omitempty"`
}

// Goals are records with an amount for a period, such as 2026-Q4 or 2026-11.
// One that names no subject is for everybody together. Call is what the person
// it belongs to expects, in their own words.
type Goals struct {
	Resource, Period, Amount string
	Call                     string `json:"Call,omitempty"`
}

func (a *Engine) checkForecasts() error {
	for _, name := range sortedKeys(a.config.Forecasts) {
		d := a.config.Forecasts[name]
		bad := func(why string) error { return fmt.Errorf("forecast %s %s", name, why) }
		_, one := a.config.Analyses[name]
		_, two := a.config.Outlooks[name]
		r := a.resource(d.Resource)
		if !ident.MatchString(name) || d.Label == "" || r == nil || len(d.Subjects) == 0 || one || two {
			return bad("needs a name of its own, a label, records and subjects")
		}
		views := a.config.Views[d.Resource]
		if views[d.Open] == nil || views[d.Won] == nil {
			return bad("needs a view with what is open and one with what is won")
		}
		amount := func(r *Resource, name string) bool {
			f := r.field(name)
			return f != nil && f.Type == "number" && !f.protected() && f.CurrencyField == ""
		}
		if !amount(r, d.Value) {
			return bad("needs an amount in one currency, not " + d.Value)
		}
		if f := r.field(d.Due); f == nil || f.Type != "date" || f.protected() {
			return bad("needs a day to expect a deal on, not " + d.Due)
		}
		if f := r.field(d.On); f == nil || f.Type != "date" && f.Type != "string" || f.protected() {
			return bad("needs the day or moment a deal was won, not " + d.On)
		}
		if f := r.field(d.Weight); d.Weight != "" && (f == nil || len(f.Probabilities) == 0) {
			return bad("needs probabilities in " + d.Weight)
		}
		f := r.field(d.Judgment)
		if d.Judgment != "" && (f == nil || len(f.Enum) == 0 || f.protected()) {
			return bad("needs a choice to judge a deal by, not " + d.Judgment)
		}
		said := map[string]bool{}
		for _, word := range slices.Concat(d.Sure, d.Likely, d.Apart) {
			if f == nil || !slices.Contains(f.Enum, word) || said[word] {
				return bad("cannot judge a deal as " + word)
			}
			said[word] = true
		}
		var goals *Resource
		if g := d.Goals; g != nil {
			goals = a.resource(g.Resource)
			if goals == nil || !amount(goals, g.Amount) || g.Call != "" && !amount(goals, g.Call) {
				return bad("needs goals with an amount")
			}
			if p := goals.field(g.Period); p == nil || p.Type != "string" || p.protected() {
				return bad("needs the period of a goal, not " + g.Period)
			}
		}
		for i, x := range d.Subjects {
			if !ident.MatchString(x.Name) || x.Label == "" || slices.Contains(askedWith, x.Name) || slices.ContainsFunc(d.Subjects[:i], func(y Aimed) bool { return y.Name == x.Name }) {
				return bad("needs a name and a label for every subject")
			}
			_, to, _ := a.way(r, x.Path)
			if to == nil || to.Any || to.Type != "integer" && to.Type != "string" {
				return bad("cannot tell deals apart by " + x.Path)
			}
			ref := to.Ref
			if x.Circle != "" {
				if _, ok := a.config.Circles[x.Circle]; !ok || a.config.IdentityResource == "" || ref != a.config.IdentityResource {
					return bad("needs a person to find the team of in " + x.Name)
				}
				ref = x.Circle
			}
			if x.Goal != "" {
				if goals == nil {
					return bad("has no goals for " + x.Name)
				}
				if f := goals.field(x.Goal); f == nil || !f.Optional || f.protected() || f.Ref != ref || f.Type != to.Type {
					return bad("needs an optional link to the same subject in " + x.Goal)
				}
			}
		}
	}
	return nil
}

func (d Forecast) subject(name string) *Aimed {
	if i := slices.IndexFunc(d.Subjects, func(x Aimed) bool { return x.Name == name }); i >= 0 {
		return &d.Subjects[i]
	}
	return nil
}

// parts of a forecast, from certain to out of it.
const (
	isWon    = "Won"
	isSure   = "Sure"
	isLikely = "Likely"
	isRest   = "Rest"
	isApart  = "Apart"
	isLost   = "Lost"
	isOut    = ""
)

// placing says in which part of a period a deal belongs.
type placing struct {
	a           *Engine
	d           Forecast
	r           *Resource
	from, until string
	open, won   func(Row) bool
}

func (a *Engine) placing(d Forecast, from, until string) placing {
	r := a.resource(d.Resource)
	view := func(name string) func(Row) bool {
		var rules []Condition
		for _, rule := range a.config.Views[d.Resource][name] {
			values := make([]string, len(rule.Values))
			for i, v := range rule.Values {
				values[i] = a.resolveDay(v)
			}
			rules = append(rules, Condition{r.field(rule.Field).Key, rule.Op, values})
		}
		return func(x Row) bool {
			return !slices.ContainsFunc(rules, func(c Condition) bool { return !c.holds(x[c.Field]) })
		}
	}
	return placing{a, d, r, from, until, view(d.Open), view(d.Won)}
}
func (p placing) of(x Row) string {
	within := func(day string) bool { return day != "" && p.from <= day && day <= p.until }
	if p.won(x) {
		if on := x[p.r.field(p.d.On).Key]; on != nil && within(p.a.localDate(on)) {
			return isWon
		}
		return isOut
	}
	if !p.open(x) {
		return isLost
	}
	if !within(argString(x, p.r.field(p.d.Due).Key)) {
		return isOut
	}
	if p.d.Judgment != "" {
		switch said := argString(x, p.r.field(p.d.Judgment).Key); {
		case slices.Contains(p.d.Apart, said):
			return isApart
		case slices.Contains(p.d.Sure, said):
			return isSure
		case slices.Contains(p.d.Likely, said):
			return isLikely
		}
	}
	return isRest
}

// tallying adds up the deals of one subject.
type tallying struct {
	sums        map[string]*big.Rat
	weighted    *big.Rat
	late        *big.Rat
	count, slow int
}

func newTallying() *tallying {
	return &tallying{map[string]*big.Rat{}, new(big.Rat), new(big.Rat), 0, 0}
}
func (t *tallying) add(part string, n, chance *big.Rat, late bool) {
	if t.sums[part] == nil {
		t.sums[part] = new(big.Rat)
	}
	t.sums[part].Add(t.sums[part], n)
	if part == isApart {
		return
	}
	t.count++
	t.weighted.Add(t.weighted, new(big.Rat).Mul(n, chance))
	if late {
		t.slow++
		t.late.Add(t.late, n)
	}
}

// row gives the figures next to a goal.
func (t *tallying) row(goal any) Row {
	total := func(parts ...string) *big.Rat {
		n := new(big.Rat)
		for _, part := range parts {
			if x := t.sums[part]; x != nil {
				n.Add(n, x)
			}
		}
		return n
	}
	out := Row{"Goal": goal, "Count": t.count, "Late": t.slow, "LateAmount": asAmount(t.late), "Weighted": asAmount(t.weighted),
		"Won": asAmount(total(isWon)), "Sure": asAmount(total(isSure)), "Likely": asAmount(total(isLikely)), "Rest": asAmount(total(isRest)), "Apart": asAmount(total(isApart)),
		"Open": asAmount(total(isSure, isLikely, isRest)), "Expected": asAmount(total(isWon, isSure)), "Best": asAmount(total(isWon, isSure, isLikely)),
		"Reached": nil, "Heading": nil, "Left": nil, "Cover": nil}
	if g := asFloat(goal); goal != nil && g > 0 {
		out["Reached"] = tidy(asFloat(out["Won"]) * 100 / g)
		out["Heading"] = tidy(asFloat(out["Expected"]) * 100 / g)
		left := max(0, tidy(g-asFloat(out["Won"])))
		if out["Left"] = left; left > 0 {
			out["Cover"] = tidy(asFloat(out["Open"]) / left)
		}
	}
	return out
}

// aims reads the goals of a period. A longer period adds up the goals of its
// quarters or months, and a goal for the whole of it goes first.
type aims struct {
	a    *Engine
	d    Forecast
	at   map[string]Row // by period, subject and key
	keys map[string][]any
}

func (a *Engine) aims(d Forecast) *aims {
	g := &aims{a, d, map[string]Row{}, map[string][]any{}}
	if d.Goals == nil {
		return g
	}
	r := a.resource(d.Goals.Resource)
	for _, x := range a.state.all(r.Route) {
		about, key, many := "", any(nil), 0
		for _, s := range d.Subjects {
			if s.Goal == "" {
				continue
			}
			if v := x[r.field(s.Goal).Key]; v != nil {
				about, key, many = s.Name, v, many+1
			}
		}
		if many > 1 {
			// Such a goal is for a part that no row here stands for.
			continue
		}
		period := argString(x, r.field(d.Goals.Period).Key)
		g.at[period+"/"+about+"/"+keyText(key)] = x
		if !slices.Contains(g.keys[about], key) {
			g.keys[about] = append(g.keys[about], key)
		}
	}
	return g
}

// partsOf splits a year in quarters and a quarter in months.
func (a *Engine) partsOf(period string) []string {
	from, _, ok := a.span(period)
	first, known := dated(from)
	var out []string
	switch {
	case !ok || !known:
	case yearPattern.MatchString(period):
		for i := range 4 {
			out = append(out, a.quarterAt(first, i))
		}
	case quarterPattern.MatchString(period):
		for i := range 3 {
			out = append(out, first.AddDate(0, i, 0).Format("2006-01"))
		}
	}
	return out
}

// sum gives the amount in a field of the goals, or nothing when none is set.
func (g *aims) sum(period, about string, key any, field string) *big.Rat {
	if g.d.Goals == nil || field == "" {
		return nil
	}
	if x := g.at[period+"/"+about+"/"+keyText(key)]; x != nil {
		if v := x[g.a.resource(g.d.Goals.Resource).field(field).Key]; v != nil {
			return decimal(v)
		}
		return nil
	}
	var out *big.Rat
	for _, part := range g.a.partsOf(period) {
		if n := g.sum(part, about, key, field); n != nil {
			if out == nil {
				out = new(big.Rat)
			}
			out.Add(out, n)
		}
	}
	return out
}
func amountOrNone(n *big.Rat) any {
	if n == nil {
		return nil
	}
	return asAmount(n)
}

// crews lists the teams of each person. A private one shows only to whoever
// may read it.
func (a *Engine) crews(reader *Engine, circle string) map[any][]any {
	c := a.config.Circles[circle]
	r, m := a.resource(circle), a.resource(c.Members)
	out := map[any][]any{}
	for _, x := range a.state.all(c.Members) {
		if c.Active != "" && x[m.field(c.Active).Key] != true {
			continue
		}
		team := x[m.field(c.Of).Key]
		y := a.state.find(circle, num(team))
		if y == nil || reader.policy != nil && c.Private != "" && y[r.field(c.Private).Key] == true && !reader.reads(circle, num(team)) {
			continue
		}
		who := x[m.field(c.Who).Key]
		out[who] = append(out[who], team)
	}
	return out
}

const (
	mostDeals = 200
	mostMoved = 100
)

// forecast answers one question about a forecast. The address names the
// period, the subject to tell deals apart by, the ones already chosen, and how
// many days back to look for what changed.
func (a *Engine) forecast(name string, ask url.Values, editor bool) (Row, error) {
	if _, ok := a.config.Forecasts[name]; !ok || !a.mayFigure(name, editor) {
		return nil, forbidden
	}
	main := a.main()
	d := a.config.Forecasts[name]
	r := main.resource(d.Resource)
	period := cmp.Or(ask.Get("period"), "current")
	if period == "current" {
		period = a.quarter(0)
	}
	from, until, ok := a.span(period)
	if !ok || from == "" || until == "" {
		return nil, fmt.Errorf("use a period such as 2026-11, 2026-Q4, 2026 or 2026-11-01..2026-11-15")
	}
	days := 7
	if text := ask.Get("since"); text != "" {
		n, e := strconv.Atoi(text)
		if e != nil || n < 1 || n > 366 {
			return nil, fmt.Errorf("look back between 1 and 366 days")
		}
		days = n
	}

	// Who may be seen, and what was chosen.
	own := ""
	if a.policy != nil {
		own = a.policy.Figures[name]
	}
	only, chosen := map[string][]any{}, []Row{}
	for _, x := range d.Subjects {
		text := ask.Get(x.Name)
		if text == "" {
			continue
		}
		_, f, _ := main.way(r, x.Path)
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
		only[x.Name] = []any{key}
		chosen = append(chosen, Row{"Name": x.Name, "Label": x.Label, "Key": text, "Title": a.aimedTitle(x, f, key)})
	}
	if own != "" {
		mine := a.mine()
		if want := only[own]; want != nil && !slices.Contains(mine, want[0]) {
			return nil, forbidden
		} else if want == nil {
			only[own] = mine
		}
	}
	by := ask.Get("by")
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
	reads := map[string]func(Row) []any{}
	for _, x := range d.Subjects {
		read := main.reader(r, x.Path, main.state.find)
		reads[x.Name] = func(y Row) []any { return []any{read(y)} }
		if x.Circle != "" {
			teams := main.crews(a, x.Circle)
			reads[x.Name] = func(y Row) []any {
				if list := teams[read(y)]; len(list) > 0 {
					return list
				}
				return []any{nil}
			}
		}
	}
	counts := func(x Row) bool {
		for name, keys := range only {
			if !slices.ContainsFunc(reads[name](x), func(k any) bool { return slices.Contains(keys, k) }) {
				return false
			}
		}
		return true
	}

	// What is open now, and what was won around these days.
	place := main.placing(d, from, until)
	rules := slices.Clone(main.config.Views[d.Resource][d.Won])
	rules = append(rules, Condition{d.On, "gte", []string{shift(from, -1)}}, Condition{d.On, "lt", []string{shift(until, 2)}})
	deals := main.narrowed(&main.state, d.Resource, d.Open)
	seen := map[int]bool{}
	for _, x := range deals {
		seen[num(x["id"])] = true
	}
	for _, x := range main.narrowedBy(&main.state, d.Resource, rules) {
		if !seen[num(x["id"])] {
			deals = append(deals, x)
		}
	}
	value, due := r.field(d.Value).Key, r.field(d.Due).Key
	chance := func(x Row) *big.Rat {
		if d.Weight == "" {
			return new(big.Rat)
		}
		f := r.field(d.Weight)
		if i := slices.Index(f.Enum, argString(x, f.Key)); i >= 0 {
			return big.NewRat(int64(f.Probabilities[i]), 100)
		}
		return new(big.Rat)
	}
	today := a.day(0)
	total, lines, order := newTallying(), map[any]*tallying{}, []any{}
	line := func(key any) *tallying {
		if lines[key] == nil {
			lines[key] = newTallying()
			order = append(order, key)
		}
		return lines[key]
	}
	list, before := []Row{}, newTallying()
	for _, x := range deals {
		if !counts(x) {
			continue
		}
		part, n := place.of(x), decimal(x[value])
		late := part != isWon && argString(x, due) < today
		if part == isOut {
			// An older deal that is still open needs a new day or an end.
			if place.open(x) && argString(x, due) < from && from <= today {
				before.add(isRest, n, new(big.Rat), true)
			}
			continue
		}
		if part == isLost {
			continue
		}
		odds := big.NewRat(1, 1)
		if part != isWon {
			odds = chance(x)
		}
		total.add(part, n, odds, late)
		for _, key := range reads[by](x) {
			line(key).add(part, n, odds, late)
		}
		if a.policy != nil && !a.reads(d.Resource, num(x["id"])) {
			continue
		}
		day := argString(x, due)
		if part == isWon {
			day = main.localDate(x[r.field(d.On).Key])
		}
		list = append(list, Row{"ID": num(x["id"]), "Title": main.recordTitle(*r, x), "Part": part, "Amount": asAmount(n), "Chance": asAmount(new(big.Rat).Mul(odds, big.NewRat(100, 1))), "Day": day, "Late": late, "Version": x["version"], "Open": a.recordPath(d.Resource, num(x["id"]))})
	}

	// Goals, also of who has no deal yet.
	goals := main.aims(d)
	goal := func(about string, key any) any {
		if d.Goals == nil {
			return nil
		}
		return amountOrNone(goals.sum(period, about, key, d.Goals.Amount))
	}
	mayAim := func(s Aimed, key any) bool { return own == "" || s.Name == own && slices.Contains(a.mine(), key) }
	aimed := false
	for _, key := range goals.keys[by] {
		if !mayAim(*about, key) || goal(by, key) == nil || len(only[by]) > 0 && !slices.Contains(only[by], key) {
			continue
		}
		if len(chosen) == 0 || ask.Get(by) != "" {
			line(key)
		}
		aimed = true
	}
	_, field, _ := main.way(r, about.Path)
	rows := []Row{}
	for _, key := range order {
		var g any
		if key != nil && mayAim(*about, key) && len(chosen) == 0 {
			g = goal(by, key)
		}
		// People are in teams for other reasons too. Those with a goal count.
		if about.Circle != "" && aimed && len(chosen) == 0 && g == nil && key != nil {
			continue
		}
		row := lines[key].row(g)
		row["Key"], row["Title"], row["Record"], row["Call"] = keyText(key), a.aimedTitle(*about, field, key), nil, nil
		if g != nil {
			if x := goals.at[period+"/"+by+"/"+keyText(key)]; x != nil {
				row["Record"] = x["id"]
			}
			row["Call"] = amountOrNone(goals.sum(period, by, key, d.Goals.Call))
		}
		rows = append(rows, row)
	}
	slices.SortStableFunc(rows, func(x, y Row) int {
		if (x["Key"] == "none") != (y["Key"] == "none") {
			return cmp.Compare(btoi(x["Key"] == "none"), btoi(y["Key"] == "none"))
		}
		return cmp.Or(cmp.Compare(asFloat(y["Expected"]), asFloat(x["Expected"])), cmp.Compare(asFloat(y["Open"]), asFloat(x["Open"])), strings.Compare(x["Title"].(string), y["Title"].(string)))
	})

	// The goal of everything on the page.
	var all, call any
	summed := false
	add := func(s Aimed, field string) any {
		var sum *big.Rat
		for _, key := range goals.keys[s.Name] {
			if n := goals.sum(period, s.Name, key, field); n != nil && mayAim(s, key) {
				if sum == nil {
					sum = new(big.Rat)
				}
				sum.Add(sum, n)
			}
		}
		return amountOrNone(sum)
	}
	if d.Goals != nil {
		if len(chosen) == 1 {
			s := d.subject(chosen[0]["Name"].(string))
			if key := only[s.Name][0]; mayAim(*s, key) && key != nil {
				all = goal(s.Name, key)
				call = amountOrNone(goals.sum(period, s.Name, key, d.Goals.Call))
			}
		} else if len(chosen) == 0 {
			if own == "" {
				all = goal("", nil)
				call = amountOrNone(goals.sum(period, "", nil, d.Goals.Call))
			}
			for _, s := range d.Subjects {
				if all == nil && s.Goal != "" {
					all = add(s, d.Goals.Amount)
					summed = all != nil
				}
			}
		}
	}
	sum := total.row(all)
	sum["Call"], sum["Summed"] = call, summed
	rank := map[string]int{isWon: 3, isSure: 0, isLikely: 1, isRest: 2, isApart: 4}
	slices.SortStableFunc(list, func(x, y Row) int {
		return cmp.Or(cmp.Compare(rank[x["Part"].(string)], rank[y["Part"].(string)]), cmp.Compare(y["Amount"].(float64), x["Amount"].(float64)))
	})
	count := len(list)
	moved, effect := main.movedSince(a, d, place, counts, days)
	subjects := []Row{}
	for _, x := range d.Subjects {
		subjects = append(subjects, Row{"Name": x.Name, "Label": x.Label, "Chosen": ask.Get(x.Name) != ""})
	}
	gone := 100.0
	if today < from {
		gone = 0
	} else if today < until {
		gone = tidy(float64(daysBetween(from, today)+1) * 100 / float64(daysBetween(from, until)+1))
	}
	return Row{"Name": name, "Label": d.Label, "Description": d.Description, "Unit": r.field(d.Value).Unit, "By": by, "About": about.Label, "Period": period, "From": from, "Until": until, "Gone": gone, "Total": sum, "Rows": rows, "Subjects": subjects, "Only": chosen, "Own": own != "",
		"Deals": list[:min(count, mostDeals)], "Count": count, "Before": Row{"Count": before.slow, "Amount": asAmount(before.late)}, "Since": days, "Moved": moved, "Effect": effect}, nil
}

// aimedTitle names a subject of a forecast.
func (a *Engine) aimedTitle(x Aimed, f *Field, key any) string {
	if x.Circle != "" {
		f = &Field{Ref: x.Circle}
	}
	return a.subjectTitle(x.Subject, f, key)
}

// movedSince compares a forecast with what it was some days ago. The history
// of the deals says what they were then.
func (a *Engine) movedSince(reader *Engine, d Forecast, place placing, counts func(Row) bool, days int) ([]Row, Row) {
	r := place.r
	since := a.now().AddDate(0, 0, -days).UTC().Format(time.RFC3339Nano)
	var events []Row
	if a.state.past > 0 {
		for _, x := range a.pastEvents(&a.state, "body->>'kind'=$1 AND body->>'at'>=$2", r.Alias, since) {
			events = append(events, x.body)
		}
	}
	a.state.reads().everything()
	for _, e := range a.state.Events {
		if argString(e, "kind") == r.Alias && argString(e, "at") >= since {
			events = append(events, e)
		}
	}
	watched := map[string]string{}
	for _, name := range slices.Concat([]string{d.Value, d.Due, d.On, d.Judgment}, viewFields(a.config.Views[d.Resource][d.Open]), viewFields(a.config.Views[d.Resource][d.Won])) {
		if f := r.field(name); name != "" && f != nil {
			watched[name] = f.Key
		}
	}
	type past struct {
		values Row
		born   bool
		day    string
	}
	was := map[int]*past{}
	order := []int{}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		id := num(e["id"])
		changes, _ := e["changes"].([]any)
		born := strings.HasPrefix(argString(e, "text"), "Created ")
		if !born && len(changes) == 0 {
			continue
		}
		p := was[id]
		if p == nil {
			p = &past{Row{}, false, a.localDate(e["at"])}
			was[id] = p
			order = append(order, id)
		}
		p.born = p.born || born
		for _, c := range changes {
			c, _ := c.(map[string]any)
			if key, ok := watched[argString(c, "field")]; ok && c["line"] == nil {
				p.values[key] = c["from"]
			}
		}
	}
	list, sums := []Row{}, map[string]*big.Rat{}
	value := r.field(d.Value).Key
	inside := func(part string) bool { return part != isOut && part != isLost && part != isApart }
	for _, id := range order {
		x, p := a.state.find(d.Resource, id), was[id]
		if x == nil || !counts(x) {
			continue
		}
		old := Row{}
		for k, v := range x {
			old[k] = v
		}
		for k, v := range p.values {
			old[k] = v
		}
		now, then := place.of(x), place.of(old)
		if p.born {
			then = isOut
		}
		n, m := decimal(x[value]), decimal(old[value])
		kind, by := "", new(big.Rat)
		switch {
		case inside(now) && !inside(then):
			kind = "In"
			if p.born {
				kind = "New"
			}
			if now == isWon {
				kind = "Won"
			}
			by.Set(n)
		case !inside(now) && inside(then):
			kind = "Out"
			if now == isLost {
				kind = "Lost"
			}
			by.Neg(m)
		case !inside(now):
			continue
		case now == isWon && then != isWon:
			kind = "Won"
			by.Sub(n, m)
		case n.Cmp(m) > 0:
			kind = "Up"
			by.Sub(n, m)
		case n.Cmp(m) < 0:
			kind = "Down"
			by.Sub(n, m)
		case now != then:
			kind = "Judged"
		default:
			continue
		}
		if sums[kind] == nil {
			sums[kind] = new(big.Rat)
		}
		sums[kind].Add(sums[kind], by)
		if reader.policy != nil && !reader.reads(d.Resource, id) {
			continue
		}
		list = append(list, Row{"Kind": kind, "ID": id, "Title": a.recordTitle(*r, x), "Amount": asAmount(n), "Before": asAmount(m), "By": asAmount(by), "From": then, "To": now, "Day": p.day, "Due": x[r.field(d.Due).Key], "WasDue": old[r.field(d.Due).Key], "Open": reader.recordPath(d.Resource, id)})
	}
	effect, total := Row{}, new(big.Rat)
	for kind, n := range sums {
		effect[kind] = asAmount(n)
		total.Add(total, n)
	}
	effect["Total"] = asAmount(total)
	return list[:min(len(list), mostMoved)], effect
}
func viewFields(rules []Condition) []string {
	var out []string
	for _, rule := range rules {
		out = append(out, rule.Field)
	}
	return out
}
