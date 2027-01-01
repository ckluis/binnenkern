package binnenkern

import (
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Aims are goals next to an analysis, one record per period such as 2027,
// 2027-Q1 or 2027-03. Links says which field names each subject. A goal that
// names two is for what they share, and one that names none is for everything.
type Aims struct {
	Resource, Period, Amount string
	// Measure is what the goal is for. Without it that is the first one.
	Measure string            `json:"Measure,omitempty"`
	Links   map[string]string `json:"Links,omitempty"`
}

func (a *Engine) checkAims(d Analysis, units map[string]string) error {
	g := d.Goals
	if g == nil {
		return nil
	}
	r := a.resource(g.Resource)
	if r == nil || a.isLine(g.Resource) {
		return errors.New("needs records with its goals")
	}
	unit, ok := units[g.measure(d)]
	f := r.field(g.Amount)
	if !ok || unit == "%" || f == nil || f.Type != "number" || f.protected() || f.Derived || f.CurrencyField != "" || f.Unit != unit {
		return errors.New("needs goals in the unit of the measure they are for")
	}
	p := r.field(g.Period)
	if p == nil || p.Type != "string" || p.protected() || p.Derived {
		return errors.New("needs the period of a goal, not " + g.Period)
	}
	for _, name := range sortedKeys(g.Links) {
		f, to := r.field(g.Links[name]), a.about(d, name)
		if to == nil || f == nil || !f.Optional || f.protected() || f.Ref != to.Ref || f.Type != to.Type {
			return errors.New("needs an optional link to the same subject in " + g.Links[name])
		}
		if !slices.Contains(p.Within, f.Name) {
			return errors.New("needs one goal per period, so " + g.Period + " is within " + f.Name)
		}
	}
	if len(g.Links) == 0 && !p.Unique {
		return errors.New("needs one goal per period, so " + g.Period + " is unique")
	}
	return nil
}

func (g *Aims) measure(d Analysis) string {
	if g.Measure != "" {
		return g.Measure
	}
	return d.Measures[0].Name
}

// goalbook has the goals of an analysis as one caller reads them. Somebody who
// is kept to own figures reads only goals that name them or their team.
type goalbook struct {
	a    *Engine
	d    Analysis
	r    *Resource
	at   map[string]Row // by period and subjects
	own  string
	mine []any
}

func (a *Engine) goalbook(d Analysis, own string) *goalbook {
	if d.Goals == nil {
		return nil
	}
	main := a.main()
	t := &goalbook{main, d, main.resource(d.Goals.Resource), map[string]Row{}, own, a.mine()}
	for _, x := range main.state.all(d.Goals.Resource) {
		t.at[t.name(argString(x, t.r.field(d.Goals.Period).Key), t.about(x))] = x
	}
	return t
}

// about gives the subjects that a goal names.
func (t *goalbook) about(x Row) map[string]any {
	out := map[string]any{}
	for name, link := range t.d.Goals.Links {
		if v := x[t.r.field(link).Key]; v != nil {
			out[name] = v
		}
	}
	return out
}
func (t *goalbook) name(period string, about map[string]any) string {
	out := period
	for _, name := range sortedKeys(about) {
		out += "/" + name + "=" + keyText(about[name])
	}
	return out
}

// reads tells whether a goal could show at all, whoever it names.
func (t *goalbook) reads(about map[string]any) bool {
	for name, key := range about {
		if t.d.Goals.Links[name] == "" || key == nil {
			return false
		}
	}
	if t.own == "" {
		return true
	}
	key, named := about[t.own]
	return named && slices.Contains(t.mine, key)
}

// sum gives the goal for exactly these subjects. A longer period adds up its
// parts, and a goal for the whole of it goes first.
func (t *goalbook) sum(period string, about map[string]any) *big.Rat {
	if x := t.at[t.name(period, about)]; x != nil {
		if v := x[t.r.field(t.d.Goals.Amount).Key]; v != nil {
			return decimal(v)
		}
		return nil
	}
	var out *big.Rat
	for _, part := range t.a.partsOf(period) {
		if n := t.sum(part, about); n != nil {
			if out == nil {
				out = new(big.Rat)
			}
			out.Add(out, n)
		}
	}
	return out
}

// of gives the goal that a caller reads. One who is kept to own figures and
// chose no person reads the goals of the whole team together.
func (t *goalbook) of(period string, about map[string]any) *big.Rat {
	if t.own != "" && t.d.Goals.Links[t.own] != "" {
		if _, named := about[t.own]; !named {
			var out *big.Rat
			for _, key := range t.mine {
				each := with(about, t.own, key)
				if !t.reads(each) {
					return nil
				}
				if n := t.sum(period, each); n != nil {
					if out == nil {
						out = new(big.Rat)
					}
					out.Add(out, n)
				}
			}
			return out
		}
	}
	if !t.reads(about) {
		return nil
	}
	return t.sum(period, about)
}
func with(about map[string]any, name string, key any) map[string]any {
	out := map[string]any{name: key}
	for k, v := range about {
		if k != name {
			out[k] = v
		}
	}
	return out
}

// keys lists whoever has a goal in a period, next to what is chosen.
func (t *goalbook) keys(period string, chosen map[string]any, by string) []any {
	var out []any
	if t.d.Goals.Links[by] == "" {
		return nil
	}
	for _, x := range t.at {
		key := t.about(x)[by]
		if key == nil || slices.Contains(out, key) || t.own == by && !slices.Contains(t.mine, key) {
			continue
		}
		if v, fixed := chosen[by]; fixed && v != key {
			continue
		}
		if t.of(period, with(chosen, by, key)) != nil {
			out = append(out, key)
		}
	}
	return out
}

// progress puts a goal next to what was reached.
func progress(goal *big.Rat, now any) Row {
	if goal == nil {
		return nil
	}
	n, g := asFloat(now), asAmount(goal)
	out := Row{"Amount": g, "Reached": nil, "Left": max(0, tidy(g-n))}
	if g > 0 {
		out["Reached"] = tidy(n * 100 / g)
	}
	return out
}

// gone says how much of a period has passed, today included.
func (a *Engine) gone(from, until string) float64 {
	switch today := a.day(0); {
	case today < from:
		return 0
	case today >= until:
		return 100
	default:
		return tidy(float64(daysBetween(from, today)+1) * 100 / float64(daysBetween(from, until)+1))
	}
}

// goalsAt says where goals of an analysis can be set and divided. At has them
// by the number of whom they are for, with what a year earlier came to.
func (a *Engine) goalsAt(name string, ask url.Values, editor bool) (Row, error) {
	d := a.config.Analyses[name]
	if d.Goals == nil {
		return nil, errors.New("there are no goals for these figures")
	}
	ask = askedAs(ask, "compare", "none")
	now, e := a.analysis(name, ask, editor)
	if e != nil {
		return nil, e
	}
	d = a.main().config.Analyses[name]
	period, by := now["Period"].(string), now["By"].(string)
	t := a.goalbook(d, a.ownFigures(name))
	chosen := t.chosen(ask)
	at := map[string]any{}
	entry := func(about map[string]any) Row {
		row := Row{"Amount": amountOrNone(t.of(period, about)), "Record": nil, "Version": nil, "Parts": 0, "Before": nil}
		if x := t.at[t.name(period, about)]; x != nil && t.reads(about) {
			row["Record"], row["Version"] = x["id"], x["version"]
		}
		for _, part := range t.within(period) {
			if t.at[t.name(part, about)] != nil && t.reads(about) {
				row["Parts"] = row["Parts"].(int) + 1
			}
		}
		return row
	}
	total := entry(chosen)
	from, until, part, _ := a.beside(period, "year")
	if part {
		// A goal is for the whole period, so what counts is all of the other.
		from, until = yearBack(a, period, 1)
	}
	ask = askedAs(ask, "period", from+".."+until)
	before, e := a.analysis(name, askedAs(ask, "limit", "10000"), editor)
	if e != nil {
		return nil, e
	}
	measure := d.Goals.measure(d)
	for _, x := range before["Rows"].([]Row) {
		if key, ok := t.key(by, x["Key"].(string)); ok {
			row := entry(with(chosen, by, key))
			row["Before"] = x["Values"].(Row)[measure]
			at[x["Key"].(string)] = row
		}
	}
	for _, x := range t.at {
		if key := t.about(x)[by]; key != nil && at[keyText(key)] == nil && t.reads(with(chosen, by, key)) {
			at[keyText(key)] = entry(with(chosen, by, key))
		}
	}
	unit := ""
	for _, m := range before["Measures"].([]Row) {
		if m["Name"] == measure {
			total["Before"], unit = m["Now"], m["Unit"].(string)
		}
	}
	links := Row{}
	for k, v := range d.Goals.Links {
		links[k] = v
	}
	may := a.mayWrite(d.Goals.Resource, false, editor) && a.mayWrite(d.Goals.Resource, true, editor)
	return Row{"Period": period, "By": by, "Subjects": now["Subjects"], "Only": now["Only"], "Unit": unit, "Set": links, "At": at, "Total": total, "BeforeFrom": from, "BeforeUntil": until, "Months": len(t.months(period)), "May": may}, nil
}

func askedAs(ask url.Values, name, value string) url.Values {
	out := url.Values{}
	for k, v := range ask {
		out[k] = v
	}
	out.Set(name, value)
	return out
}

// ownFigures is the subject that a role is kept to.
func (a *Engine) ownFigures(name string) string {
	if a.policy == nil {
		return ""
	}
	return a.policy.Figures[name]
}

// key reads the number or word that an address names a subject by.
func (t *goalbook) key(name, text string) (any, bool) {
	f := t.a.about(t.d, name)
	if f == nil || text == "" || text == "none" {
		return nil, false
	}
	if f.Type != "integer" {
		return text, true
	}
	n := parseID(text)
	return float64(n), n > 0
}
func (t *goalbook) chosen(ask url.Values) map[string]any {
	out := map[string]any{}
	for _, x := range t.d.Subjects {
		if text := ask.Get(x.Name); text != "" {
			out[x.Name], _ = t.key(x.Name, text)
		}
	}
	return out
}

// months of a year or a quarter.
func (t *goalbook) months(period string) []string {
	var out []string
	for _, part := range t.a.partsOf(period) {
		if monthPattern.MatchString(part) {
			out = append(out, part)
		} else {
			out = append(out, t.months(part)...)
		}
	}
	return out
}

// within lists the quarters and months in a period.
func (t *goalbook) within(period string) []string {
	var out []string
	for _, part := range t.a.partsOf(period) {
		out = append(append(out, part), t.within(part)...)
	}
	return out
}

// yearBack gives the days of a period some years earlier.
func yearBack(a *Engine, period string, years int) (from, until string) {
	from, until, _ = a.span(period)
	x, _ := dated(from)
	y, _ := dated(until)
	return dayText(x.AddDate(-years, 0, 0)), dayText(y.AddDate(0, 0, 1).AddDate(-years, 0, 0).AddDate(0, 0, -1))
}

// divide gives every month of a year or a quarter its part of the goal: the
// same for each, or like the same months of a year earlier. The parts add up to
// the whole to the cent.
func (a *Engine) divideGoal(name string, in Row, editor bool) (Row, error) {
	if !a.mayFigure(name, editor) || a.config.Analyses[name].Goals == nil {
		return nil, forbidden
	}
	d := a.main().config.Analyses[name]
	g := d.Goals
	if !a.mayWrite(g.Resource, false, editor) || !a.mayWrite(g.Resource, true, editor) {
		return nil, forbidden
	}
	t := a.goalbook(d, a.ownFigures(name))
	period, how := argString(in, "divide"), argString(in, "like")
	months := t.months(period)
	if len(months) == 0 {
		return nil, errors.New("choose a year or a quarter to divide")
	}
	if how != "" && how != "even" && how != "before" {
		return nil, errors.New("divide it even or like the year before")
	}
	ask := url.Values{}
	only, _ := in["only"].(map[string]any)
	if x, ok := in["only"].(Row); ok {
		only = x
	}
	for k, v := range only {
		if g.Links[k] == "" || plain(v) == "" {
			return nil, fmt.Errorf("there are no goals by %s", k)
		}
		ask.Set(k, plain(v))
	}
	about := t.chosen(ask)
	if !t.reads(about) {
		return nil, forbidden
	}
	whole := t.at[t.name(period, about)]
	if whole == nil || whole[t.r.field(g.Amount).Key] == nil {
		return nil, fmt.Errorf("set the goal for %s first", period)
	}
	if a.state.find(g.Resource, num(whole["id"])) == nil {
		return nil, missing
	}
	taken := 0
	for _, part := range t.within(period) {
		if t.at[t.name(part, about)] != nil {
			taken++
		}
	}
	if taken > 0 && in["replace"] != true {
		return nil, fmt.Errorf("%d parts of %s have a goal already, so say that they may be replaced", taken, period)
	}
	shares := make([]*big.Rat, len(months))
	for i := range shares {
		shares[i] = big.NewRat(1, 1)
	}
	if how == "before" {
		if shares = a.main().sharesBefore(d, g.measure(d), months, about); shares == nil {
			return nil, errors.New("there are no figures of a year earlier to divide it like")
		}
	}
	all, done, given := new(big.Rat), new(big.Rat), new(big.Rat)
	for _, n := range shares {
		all.Add(all, n)
	}
	amount := decimal(whole[t.r.field(g.Amount).Key])
	each := map[string]*big.Rat{}
	for i, n := range shares {
		done.Add(done, n)
		upto := cents(new(big.Rat).Quo(new(big.Rat).Mul(amount, done), all), 2)
		if i == len(shares)-1 {
			upto = amount
		}
		each[months[i]] = new(big.Rat).Sub(upto, given)
		given = upto
	}
	// A quarter with a goal of its own would hide its months, so it follows them.
	for _, part := range t.within(period) {
		if each[part] == nil && t.at[t.name(part, about)] != nil {
			each[part] = new(big.Rat)
			for _, m := range t.months(part) {
				each[part].Add(each[part], each[m])
			}
		}
	}
	full := a.writer()
	r := *full.resource(g.Resource)
	s := full.state.clone()
	added, changed := 0, 0
	for _, part := range sortedKeys(each) {
		id, values := 0, Row{g.Amount: asAmount(each[part])}
		if x := t.at[t.name(part, about)]; x != nil {
			if decimal(x[t.r.field(g.Amount).Key]).Cmp(each[part]) == 0 {
				continue
			}
			id = num(x["id"])
			values[r.prefix()+"_version"] = x["version"]
			changed++
		} else {
			values[g.Period] = part
			for k, v := range about {
				values[g.Links[k]] = v
			}
			added++
		}
		if a.policy != nil {
			if e := a.checkRoleInput(*a.resource(g.Resource), id, values); e != nil {
				return nil, e
			}
		}
		x, e := full.applyDocument(&s, r, id, values, true, "")
		if e != nil {
			return nil, e
		}
		for _, f := range r.Fields {
			if !f.check(x[f.Key]) {
				return nil, fmt.Errorf("%s is missing", f.Label)
			}
		}
		if a.policy != nil && a.state.scope.show(g.Resource, x) == nil {
			return nil, forbidden
		}
	}
	if added+changed > 0 {
		if e := a.main().commit(s); e != nil {
			return nil, e
		}
	}
	return Row{"added": added, "changed": changed}, nil
}

// sharesBefore says what each month came to a year earlier. A month that is not
// over yet takes the year before that. One from before the first figures says
// nothing about the season, so it takes the average.
func (a *Engine) sharesBefore(d Analysis, measure string, months []string, about map[string]any) []*big.Rat {
	only := map[string][]any{}
	for k, v := range about {
		only[k] = a.branch(&a.state, a.about(d, k).Ref, v)
	}
	between := func(from, until string) (sums map[string]*big.Rat, any bool) {
		sums = map[string]*big.Rat{}
		for _, src := range d.Sources {
			for _, f := range a.facts(&a.state, src, question{from: from, until: until, only: only}) {
				for k, n := range f.sums {
					if sums[k] == nil {
						sums[k] = new(big.Rat)
					}
					sums[k].Add(sums[k], n)
					any = any || n.Sign() != 0
				}
			}
		}
		return
	}
	out := make([]*big.Rat, len(months))
	total, known := new(big.Rat), int64(0)
	for i, month := range months {
		years := 1
		from, until := yearBack(a, month, years)
		for ; until >= a.day(0) && years < 10; years++ {
			from, until = yearBack(a, month, years+1)
		}
		sums, some := between(from, until)
		if !some {
			if _, earlier := between("0001-01-01", until); !earlier {
				continue
			}
		}
		// One with more taken back than sold gets no goal below zero.
		out[i] = new(big.Rat)
		if n := decimal(asFloat(d.values(sums)[measure])); n.Sign() > 0 {
			out[i] = n
		}
		total.Add(total, out[i])
		known++
	}
	if total.Sign() <= 0 {
		return nil
	}
	for i := range out {
		if out[i] == nil {
			out[i] = new(big.Rat).Quo(total, big.NewRat(known, 1))
		}
	}
	return out
}

// goalsHTTP takes the division of a goal, as JSON or from a form.
func (a *Engine) goalsHTTP(w http.ResponseWriter, r *http.Request, name string, editor bool) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		in, e := parse(r)
		if e != nil {
			result(w, nil, e)
			return
		}
		out, e := a.divideGoal(name, in, editor)
		result(w, out, e)
		return
	}
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	only := map[string]any{}
	for k := range r.PostForm {
		if about, ok := strings.CutPrefix(k, "only."); ok {
			only[about] = r.PostForm.Get(k)
		}
	}
	out, e := a.divideGoal(name, Row{"divide": r.PostForm.Get("divide"), "like": r.PostForm.Get("like"), "replace": r.PostForm.Get("replace") == "yes", "only": only}, editor)
	if e == nil && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), http.StatusSeeOther)
		return
	}
	result(w, out, e)
}
