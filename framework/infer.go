package binnenkern

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"
)

// todayText stands for the current day instead of a date of the record.
const todayText = "$today"

// Infer gives a new required link a value in the records an earlier version
// saved. Match pairs fields of the linked record with fields of this one, such
// as the tax code with the rate that a line already has. When no record
// matches, one is added. Its texts in Add can name a matched field in braces.
//
// With Always the link is also kept in every later write. It follows the
// fields it matches, such as the stock record of a product in a warehouse. If
// names a yes/no field, and the link is empty while that is no.
type Infer struct {
	Match  map[string]string `json:"match"`
	Add    Row               `json:"add,omitempty"`
	Always bool              `json:"always,omitempty"`
	If     string            `json:"if,omitempty"`
	// Look only finds a record, and leaves the link empty when there is none.
	// It can find a line, such as the hours a service level allows. Without
	// Always it only fills the link of records from before the field existed,
	// and leaves it empty when several records match.
	Look bool `json:"look,omitempty"`
	// Latest picks the last one that applies on a day, such as a salary with a
	// first day. It pairs that date with a date of this record.
	Latest map[string]string `json:"latest,omitempty"`
	// Until leaves out a record that ended before a day. It pairs an optional
	// date of that record with a date of this one.
	Until map[string]string `json:"until,omitempty"`
	// Upto picks the record with the highest number that is not above a number
	// of this one, such as the price from 100 pieces for a line of 120.
	Upto map[string]string `json:"upto,omitempty"`
	// Wide names fields in Match that can be empty in the record that is found.
	// Empty means all. A record that fills them in goes first, and the earlier
	// name weighs more: a price for the product, then one for its group, then
	// one for everything.
	Wide []string `json:"wide,omitempty"`
	// Still keeps the link as it was found, also when it was empty, until a value
	// it matches on changes. A customer who joins a scheme later does not turn
	// up on a sale that was paid before.
	Still bool `json:"still,omitempty"`
	// Live looks again when a record that could match is added or changed
	// later, such as an employee for a login that already writes hours.
	Live bool `json:"live,omitempty"`
	// Past are values for a record that is added to hold data from before it
	// existed, such as the approved state of hours of long ago. They do not
	// apply to the week or month that is still running.
	Past Row `json:"past,omitempty"`
}

// Opening finds the first day of a stretch of the calendar.
type Opening struct {
	Of    string `json:"of"`
	Every string `json:"every"`
}

func (o *Opening) on(day time.Time) string {
	if o.Every == "month" {
		return dayText(day.AddDate(0, 0, 1-day.Day()))
	}
	return weekOf(dayText(day))
}

// Span is the distance between two dates of a record, in whole months that
// another field gives. Without them there is no end.
type Span struct {
	From   string `json:"from"`
	Months string `json:"months,omitempty"`
	// Days counts days instead of months.
	Days string `json:"days,omitempty"`
	// Before counts back from the date, such as the last day to give notice.
	Before bool `json:"before,omitempty"`
}

func (p *Span) length() string { return cmp.Or(p.Days, p.Months) }

// Lapse names two moments, kept as UTC text.
type Lapse struct {
	From  string `json:"from"`
	Until string `json:"until"`
	// Most is the longest time that counts by itself. Beyond it somebody has to
	// give the hours, because the clock was probably forgotten.
	Most float64 `json:"most,omitempty"`
	// Refusal asks for the hours then, in words of the application.
	Refusal string `json:"refusal,omitempty"`
}

// Judge says how a line of a checklist turned out. It is Pass or Fail by the
// Answer of a person, or by a Value that has to lie between Low and High. A
// limit can be empty, and without an answer or a value the line is Open. With
// Is, a number field counts 1 for that result, so a document can add them up.
type Judge struct {
	Value  string `json:"value,omitempty"`
	Low    string `json:"low,omitempty"`
	High   string `json:"high,omitempty"`
	Answer string `json:"answer,omitempty"`
	Is     string `json:"is,omitempty"`
}

var verdicts = []string{"Open", "Pass", "Fail"}

func (r *Resource) checkJudge(f Field) error {
	j := f.Judges
	bad := fmt.Errorf("%s cannot judge its line", f.Name)
	if !f.Derived || f.From != "" || f.Follows != "" || f.Formula != "" || j.Value+j.Answer == "" || j.Value == "" && j.Low+j.High != "" {
		return bad
	}
	if j.Is == "" && !slices.Equal(f.Enum, verdicts) || j.Is != "" && (!numeric(&f) || !slices.Contains(verdicts, j.Is)) {
		return bad
	}
	for _, k := range []string{j.Value, j.Low, j.High} {
		if g := r.field(k); k != "" && (!countable(g) || !g.Optional) {
			return bad
		}
	}
	if g := r.field(j.Answer); j.Answer != "" && (g == nil || !g.Optional || !slices.Equal(g.Enum, verdicts[1:])) {
		return bad
	}
	return nil
}
func (j *Judge) of(r Resource, x Row) any {
	get := func(name string) any {
		if name == "" {
			return nil
		}
		return x[r.field(name).Key]
	}
	verdict := verdicts[0]
	if v := get(j.Value); v != nil {
		verdict = "Pass"
		if low := get(j.Low); low != nil && decimal(v).Cmp(decimal(low)) < 0 {
			verdict = "Fail"
		}
		if high := get(j.High); high != nil && decimal(v).Cmp(decimal(high)) > 0 {
			verdict = "Fail"
		}
	} else if v, _ := get(j.Answer).(string); v != "" {
		verdict = v
	}
	if j.Is == "" {
		return verdict
	}
	if verdict == j.Is {
		return 1.0
	}
	return 0.0
}

func (p *Span) of(from time.Time, months int) string {
	if p.Before {
		months = -months
	}
	if p.Days != "" {
		return dayText(from.AddDate(0, 0, months))
	}
	return dayText(monthDay(from.Year(), from.Month()+time.Month(months), from.Day()))
}

func (a *Engine) checkInfer() error {
	towards := a.influences()
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			for _, k := range f.Within {
				if g := r.field(k); g == nil || g.protected() || f.protected() || f.Unique {
					return fmt.Errorf("%s cannot be unique within %s", f.Name, k)
				}
			}
			if f.Derived && (f.Managed || f.Formula != "" || f.Key == "id" || f.Key == "version") {
				return fmt.Errorf("%s cannot be derived", f.Name)
			}
			if e := a.checkLinks(r, f, towards); e != nil {
				return e
			}
			if f.Infer == nil {
				continue
			}
			to := a.resource(f.Ref)
			if to == nil || f.Optional && !f.Infer.Always && !f.Infer.Look || len(f.Infer.Match) == 0 || f.Infer.Look && (!f.Optional || len(f.Infer.Add) > 0) || !f.Infer.Always && f.Infer.Look && len(f.Infer.Latest)+len(f.Infer.Until)+len(f.Infer.Upto)+len(f.Infer.Wide) > 0 {
				return fmt.Errorf("invalid inference for %s", f.Name)
			}
			if f.Infer.Always {
				if !f.Derived || f.From != "" || f.Default != nil || a.isLine(to.Route) && !f.Infer.Look || slices.ContainsFunc(to.Fields, func(g Field) bool {
					// Finding a record is safe as long as the match itself is stored.
					return g.Infer != nil && g.Infer.Always && !g.Infer.Look && (!f.Infer.Look || f.Infer.Match[g.Name] != "")
				}) {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
				for _, own := range f.Infer.Match {
					if g := r.field(own); g != nil && g.Formula != "" {
						return fmt.Errorf("%s cannot follow a calculated value", f.Name)
					}
				}
			}
			if k := f.Infer.If; k != "" {
				if g := r.field(k); !f.Infer.Always || !f.Optional || g == nil || g.Type != "boolean" || g.protected() {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			for theirs, own := range f.Infer.Match {
				x, y := to.field(theirs), r.field(own)
				itself := x != nil && y != nil && y.Key == "id" && x.Ref == r.Route
				if x == nil || y == nil || x.Type != y.Type || x.Ref != y.Ref && !itself || x.protected() || y.protected() {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			if n := len(f.Infer.Latest); n > 1 || n == 1 && !f.Infer.Look || f.Infer.Live && (!f.Infer.Look || n > 0) || f.Infer.Still && (!f.Infer.Look || f.Infer.Live) {
				return fmt.Errorf("invalid inference for %s", f.Name)
			}
			for theirs, own := range f.Infer.Latest {
				x, y := to.field(theirs), r.field(own)
				if own == todayText && x != nil && x.Type == "date" && !x.protected() {
					continue
				}
				if x == nil || y == nil || x.Type != "date" || y.Type != "date" || x.protected() || y.protected() {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			if !a.checkRates(r, to, f) {
				return fmt.Errorf("invalid inference for %s", f.Name)
			}
			for k, v := range f.Infer.Past {
				if x := to.field(k); x == nil || !x.check(v) || f.Infer.Match[k] != "" || !f.Infer.Always || f.Infer.Look {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
			for k, v := range f.Infer.Add {
				if x := to.field(k); x == nil || !x.check(v) || f.Infer.Match[k] != "" {
					return fmt.Errorf("invalid inference for %s", f.Name)
				}
			}
		}
	}
	return nil
}

// scalable tells whether fields can be factors of a copied value.
func (r *Resource) scalable(names ...string) bool {
	return !slices.ContainsFunc(names, func(name string) bool {
		f := r.field(name)
		return name != "" && (f == nil || f.Type != "number" && f.Type != "integer" || f.Ref != "" || f.Formula != "" || f.protected() || f.money())
	})
}

// checkRates verifies how a link finds one of several records that apply.
func (a *Engine) checkRates(r, to *Resource, f Field) bool {
	j := f.Infer
	if len(j.Until)+len(j.Upto)+len(j.Wide) == 0 {
		return true
	}
	// What looks again finds the records by the fields that a changed one fills
	// in, so all of them can be empty. Dates and quantities do not work that way.
	if !j.Look || j.Live && len(j.Until)+len(j.Upto) > 0 || len(j.Until) > 1 || len(j.Upto) > 1 || len(j.Wide) > 5 || len(j.Wide) == len(j.Match) && !j.Live {
		return false
	}
	pair := func(theirs, own string, fits func(*Field) bool) bool {
		x, y := to.field(theirs), r.field(own)
		return x != nil && y != nil && fits(x) && fits(y) && y.Formula == "" && !x.protected() && !y.protected()
	}
	for theirs, own := range j.Until {
		if x := to.field(theirs); own == todayText && x != nil && x.Type == "date" && x.Optional && !x.protected() {
			continue
		}
		if !pair(theirs, own, func(f *Field) bool { return f.Type == "date" }) || !to.field(theirs).Optional {
			return false
		}
	}
	for theirs, own := range j.Upto {
		what, times, by := scaling(own)
		if !pair(theirs, what, countable) || to.field(theirs).Optional || !r.scalable(times, by) {
			return false
		}
	}
	for i, name := range j.Wide {
		if x := to.field(name); j.Match[name] == "" || !x.Optional || slices.Contains(j.Wide[:i], name) {
			return false
		}
	}
	return true
}

// checkLinks verifies the rules a link can carry.
func (a *Engine) checkLinks(r *Resource, f Field, towards map[column][]column) error {
	if to := cmp.Or(f.Ref, f.Many); f.Fits != "" && (to == "" || a.config.Views[to][f.Fits] == nil) {
		return fmt.Errorf("%s names unknown view %s", f.Name, f.Fits)
	}
	if f.Differs != "" {
		if g := r.field(f.Differs); f.Ref == "" || g == nil || g.Ref != f.Ref && !(g.Key == "id" && f.Ref == r.Route) || g.Name == f.Name {
			return fmt.Errorf("%s cannot differ from %s", f.Name, f.Differs)
		}
	}
	if f.Apart != "" {
		if g := r.field(f.Apart); f.Type != "date" || g == nil || g.Type != "date" || g.Name == f.Name || f.Formula != "" || g.Formula != "" || f.protected() || g.protected() {
			return fmt.Errorf("%s cannot keep apart until %s", f.Name, f.Apart)
		}
	}
	if f.Unless != "" {
		if g := r.field(f.Unless); g == nil || g.Name == f.Name || !f.Optional || !g.Optional || f.Derived || g.protected() {
			return fmt.Errorf("%s cannot depend on %s", f.Name, f.Unless)
		}
	}
	if f.Ends != nil {
		from, months := r.field(f.Ends.From), r.field(f.Ends.length())
		if (f.Ends.Months == "") == (f.Ends.Days == "") || f.Type != "date" || !f.Derived || !f.Optional || f.From != "" || f.Follows != "" || from == nil || from.Type != "date" || from.protected() || months == nil || months.Type != "integer" || months.Ref != "" || months.protected() {
			return fmt.Errorf("%s needs a date and a number of months or days to end after", f.Name)
		}
	}
	if f.Starts != nil {
		if g := r.field(f.Starts.Of); f.Type != "date" || !f.Derived || f.From != "" || f.Follows != "" || g == nil || g.Type != "date" || g.protected() || f.Starts.Every != "week" && f.Starts.Every != "month" {
			return fmt.Errorf("%s needs a date and a week or month to start", f.Name)
		}
	}
	if f.Judges != nil {
		if e := r.checkJudge(f); e != nil {
			return e
		}
	}
	if f.Lasts != nil {
		for _, name := range []string{f.Lasts.From, f.Lasts.Until} {
			if g := r.field(name); f.Type != "number" || f.Formula != "" || f.From != "" || f.Follows != "" || g == nil || g.Type != "string" || len(g.Enum) > 0 || g.protected() {
				return fmt.Errorf("%s needs two moments to count the hours between", f.Name)
			}
		}
	}
	if f.Follows != "" {
		link, key, _ := strings.Cut(f.Follows, ".")
		via := r.field(link)
		src := a.resource(f.linked(r, link)).fieldOrNil(key)
		if !f.Derived || !f.Optional || f.From != "" || f.Default != nil || via == nil || via.protected() || src == nil || src.Managed && src.Formula == "" || src.protected() || src.Type != f.Type || src.Ref != f.Ref || !src.alike(f) {
			return fmt.Errorf("%s cannot follow %s", f.Name, f.Follows)
		}
		if src.Formula != "" && leadsTo(towards, column{r.Route, f.Name}, column{via.Ref, src.Name}) {
			return fmt.Errorf("%s cannot follow %s, which depends on it", f.Name, f.Follows)
		}
	}
	at := r.Route
	if f.Follows == "" && a.isLine(at) {
		at = a.config.Lines[at].Parent
	}
	if f.While != "" && (f.Follows == "" && (f.From == "" || f.Derived || f.Join != "" || len(f.scales()) != 0 || f.protected()) || !a.steady(at, f.While)) {
		return fmt.Errorf("%s names unknown view %s", f.Name, f.While)
	}
	if f.Keep && f.While == "" {
		return fmt.Errorf("%s keeps a value and needs a view that ends it", f.Name)
	}
	for own, theirs := range f.Agrees {
		x, y := r.field(own), a.resource(f.Ref).fieldOrNil(theirs)
		if f.Ref == "" || own == f.Name || x == nil || y == nil || x.protected() || y.protected() || x.Type != y.Type || x.Ref != y.Ref && !(x.Key == "id" && y.Ref == r.Route) {
			return fmt.Errorf("%s cannot agree on %s", f.Name, own)
		}
	}
	if f.Common && len(f.Agrees) == 0 {
		return fmt.Errorf("%s has nothing to have in common", f.Name)
	}
	if f.Fixed != "" && (r.fieldOrNil(f.Fixed) == nil || r.field(f.Fixed).protected() || f.Derived || f.Formula != "") {
		return fmt.Errorf("%s cannot be fixed by %s", f.Name, f.Fixed)
	}
	if rest := r.fieldOrNil(f.Rests); f.Rests != "" && (rest == nil || !numeric(rest) || rest.protected() || f.Derived || f.Formula != "" || rest == r.field(f.Name)) {
		return fmt.Errorf("%s cannot wait for %s", f.Name, f.Rests)
	}
	if f.Outlives && (f.Ref == "" || f.Fits == "") {
		return fmt.Errorf("%s cannot outlive a view without fits", f.Name)
	}
	if f.Loose && (f.Ref == "" || f.Derived) {
		return fmt.Errorf("%s cannot be loose", f.Name)
	}
	if f.Cleared && (!f.Optional || !a.isLine(f.Ref)) {
		return fmt.Errorf("%s cannot be cleared", f.Name)
	}
	return nil
}

// influences tells for every value which others it counts towards directly, through
// formulas, totals and the values that follow them.
func (a *Engine) influences() map[column][]column {
	out := map[column][]column{}
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			to := column{r.Route, f.Name}
			reads := func(from column) {
				if on := out[from]; len(on) == 0 || on[len(on)-1] != to {
					out[from] = append(on, to)
				}
			}
			if link, key, ok := strings.Cut(f.Follows, "."); ok {
				reads(column{f.linked(r, link), key})
			}
			if f.Formula == "" {
				continue
			}
			n, e := parseFormula(f.Formula)
			if e != nil {
				continue
			}
			n.walk(func(n *formula) {
				route := r.Route
				if n.over() {
					if child, _, _ := a.summed(r.Route, n.name); child != nil {
						route = child.Route
					}
					for _, c := range a.config.Views[route][n.view] {
						reads(column{route, c.Field})
					}
				}
				reads(column{route, n.name})
			})
		}
	}
	return out
}

// leadsTo tells whether a value counts towards another one, also through others.
func leadsTo(towards map[column][]column, from, to column) bool {
	seen, next := map[column]bool{from: true}, []column{from}
	for len(next) > 0 {
		at := next[len(next)-1]
		next = next[:len(next)-1]
		if at == to {
			return true
		}
		for _, on := range towards[at] {
			if !seen[on] {
				seen[on] = true
				next = append(next, on)
			}
		}
	}
	return false
}

func (f Field) linked(r *Resource, name string) string {
	if via := r.field(name); via != nil {
		return via.Ref
	}
	return ""
}

// keepUp passes a changed value on to the records that follow it.
func (a *Engine) keepUp(s *State, r Resource, before, x Row) error {
	if s.draft != "" {
		return nil
	}
	if e := a.moveAlong(s, r, before, x); e != nil {
		return e
	}
	for i := range a.model {
		child := &a.model[i]
		for j := range child.Fields {
			if child.Fields[j].Infer == nil && child.Fields[j].Follows == "" {
				continue
			}
			f := child.Fields[j]
			if f.Infer != nil && f.Infer.Live && f.Ref == r.Route {
				if e := a.lookAgain(s, r, *child, f, before, x); e != nil {
					return e
				}
			}
			if f.Follows == "" {
				continue
			}
			link, key, _ := strings.Cut(f.Follows, ".")
			via := child.field(link)
			if via.Ref != r.Route {
				continue
			}
			from := r.field(key).Key
			if before[from] == x[from] {
				continue
			}
			rows := slices.Clone(s.where(child.Route, via.Key, x["id"]))
			if f.While != "" {
				rows = a.sameValues(s, child, Row{via.Name: x["id"]}, a.config.Views[child.Route][f.While]...)
				in := a.inView(child, f.While)
				rows = slices.DeleteFunc(rows, func(row Row) bool { return !in(row) })
			}
			for _, row := range rows {
				if row[f.Key] == x[from] {
					continue
				}
				if _, e := a.settleRow(s, *child, num(row["id"]), Row{f.Key: x[from]}); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// lookAgain finds a link anew for the records that a changed record matched
// before, or matches now.
func (a *Engine) lookAgain(s *State, r, child Resource, f Field, before, x Row) error {
	moved := false
	for theirs := range f.Infer.Match {
		k := r.field(theirs).Key
		moved = moved || before[k] != x[k]
	}
	if !moved {
		return nil
	}
	ids := map[int]bool{}
	add := func(rows []Row) {
		for _, row := range rows {
			ids[num(row["id"])] = true
		}
	}
	for _, side := range []Row{before, x} {
		if len(f.Infer.Wide) == 0 {
			for theirs, own := range f.Infer.Match {
				if v := side[r.field(theirs).Key]; v != nil {
					add(s.where(child.Route, child.field(own).Key, v))
				}
			}
			continue
		}
		// A field that this record leaves empty stands for all.
		want := Row{}
		for theirs, own := range f.Infer.Match {
			if v := side[r.field(theirs).Key]; v != nil {
				want[own] = v
			}
		}
		add(a.sameValues(s, &child, want))
	}
	return a.linkAgain(s, child, f, ids)
}

// linkAgain finds the link of some records anew.
func (a *Engine) linkAgain(s *State, child Resource, f Field, ids map[int]bool) error {
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		row := maps.Clone(s.find(child.Route, id))
		var found any
		if to := a.kept(s, child, f, row); to != nil {
			found = to["id"]
		}
		if found == row[f.Key] {
			continue
		}
		if _, e := a.settleRow(s, child, id, Row{f.Key: found}); e != nil {
			return e
		}
	}
	return nil
}

// settleRow writes values that the application itself keeps, by key. What
// depends on them moves along. It is not a change a person made, so the
// record gets a new version and no entry in its history.
func (a *Engine) settleRow(s *State, r Resource, id int, values Row) (Row, error) {
	old := maps.Clone(s.find(r.Route, id))
	x := s.edit(r.Route, id)
	if x == nil {
		return nil, missing
	}
	maps.Copy(x, values)
	a.fill(s, r, old, x, Row{}, false)
	a.retime(s, r, old, x)
	if _, e := a.calculate(s, r, x); e != nil {
		return nil, e
	}
	a.touch(r, x)
	if e := a.carry(s, r, old, x); e != nil {
		return nil, e
	}
	return x, a.keepUp(s, r, old, x)
}

// agreeing compares a linked record with the one that names it.
func (a *Engine) agreeing(s *State, r Resource, f Field, before, x Row) error {
	for own, theirs := range f.Agrees {
		g := r.field(own)
		if x[f.Key] == nil || x[f.Key] == before[f.Key] && x[g.Key] == before[g.Key] {
			continue
		}
		// A form that is not finished yet has nothing to compare with.
		if x[g.Key] == nil && (s.trial || s.draft != "") {
			continue
		}
		target := a.resource(f.Ref)
		to := s.find(f.Ref, num(x[f.Key]))
		if to == nil || to[target.field(theirs).Key] == x[g.Key] || f.Common && to[target.field(theirs).Key] == nil {
			continue
		}
		if owner := a.resource(g.Ref); f.Common && owner != nil {
			if x := s.find(owner.Route, num(to[target.field(theirs).Key])); x != nil {
				return fmt.Errorf("%s is only for %s", a.recordTitle(*target, to), a.recordTitle(*owner, x))
			}
		}
		return fmt.Errorf("%s: %s has another %s", f.Label, a.recordTitle(*target, to), strings.ToLower(g.Label))
	}
	return nil
}

// inCommon looks at the end of a change once more at links to what only some
// records may use. The value they agree on can come from another record, such as
// the customer of an order that its lines follow.
func (a *Engine) inCommon(s *State) error {
	for _, route := range slices.Sorted(maps.Keys(s.touched)) {
		r := a.resource(route)
		if r == nil {
			continue
		}
		for i := range r.Fields {
			f := &r.Fields[i]
			if !f.Common {
				continue
			}
			for _, id := range slices.Sorted(maps.Keys(s.touched[route])) {
				if x := s.find(route, id); x != nil {
					if e := a.agreeing(s, *r, *f, s.before(route, id), x); e != nil {
						return e
					}
				}
			}
		}
	}
	return nil
}

// fitting refuses a link to a record that its field is not meant for. Values
// from before a rule existed stay.
func (a *Engine) fitting(s *State, r Resource, before, x Row, action string) error {
	if e := a.unruled(s, r, x); e != nil {
		return e
	}
	if e := a.proveRule(s, r, before, x); e != nil {
		return e
	}
	if c := a.config.Clocks; c != nil && c.Hours != nil && c.Hours.Days.Resource == r.Route {
		if from, to := r.field(c.Hours.Days.From), r.field(c.Hours.Days.To); argString(x, from.Key) >= argString(x, to.Key) {
			return fmt.Errorf("%s has to be later than %s", to.Label, strings.ToLower(from.Label))
		}
	}
	for _, f := range r.Fields {
		if f.Unless != "" && x[f.Key] == nil && x[r.field(f.Unless).Key] == nil && !(s.trial || s.draft != "") {
			return fmt.Errorf("fill in %s or %s", strings.ToLower(f.Label), strings.ToLower(r.field(f.Unless).Label))
		}
		if f.Differs != "" && x[f.Key] != nil {
			if g := r.field(f.Differs); x[f.Key] == x[g.Key] && g.Key == "id" {
				return fmt.Errorf("%s cannot be this record itself", f.Label)
			} else if x[f.Key] == x[g.Key] {
				return fmt.Errorf("%s and %s have to be different", g.Label, strings.ToLower(f.Label))
			}
		}
		if f.Rests != "" && before["id"] != nil && x[f.Key] != before[f.Key] {
			if rest := r.field(f.Rests); decimal(before[rest.Key]).Sign() != 0 {
				return fmt.Errorf("%s can change once this is zero: %s", f.Label, strings.ToLower(rest.Label))
			}
		}
		if e := a.agreeing(s, r, f, before, x); e != nil {
			return e
		}
		if e := a.staysCopied(s, r, f, before, x); e != nil {
			return e
		}
		if to := r.fieldOrNil(f.Apart); to != nil && x[f.Key] != nil && x[to.Key] != nil && (x[f.Key] != before[f.Key] || x[to.Key] != before[to.Key]) {
			for _, y := range s.all(r.Route) {
				if y["id"] != x["id"] && y[f.Key] != nil && y[to.Key] != nil && argString(y, f.Key) <= argString(x, to.Key) && argString(x, f.Key) <= argString(y, to.Key) {
					if f.Refusal != "" {
						return errors.New(f.Refusal)
					}
					return fmt.Errorf("%s already covers part of this time", a.recordTitle(r, y))
				}
			}
		}
		if f.Fits == "" || f.Ref == "" || x[f.Key] == nil || x[f.Key] == before[f.Key] || a.keepsRule(r, f, x) {
			continue
		}
		if f.Outlives && (action == "@workflow" || action == madeLines) {
			continue // It was right when somebody chose it, and chosenFits has seen what they choose now.
		}
		if e := a.stillFits(s, f, x[f.Key]); e != nil {
			return e
		}
	}
	return nil
}

// stillFits refuses a linked record outside the view it has to be in.
func (a *Engine) stillFits(s *State, f Field, key any) error {
	to := s.find(f.Ref, num(key))
	if to == nil || a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, to) {
		return nil
	}
	if f.Refusal != "" {
		return errors.New(f.Refusal)
	}
	return fmt.Errorf("%s cannot be used as %s", a.recordTitle(*a.resource(f.Ref), to), strings.ToLower(f.Label))
}

// chosenFits checks what a person chose for a record that a workflow makes, in
// the fields that the workflow itself may fill with something older.
func (a *Engine) chosenFits(s *State, r *Resource, chosen Row) error {
	for k, v := range chosen {
		if f := r.fieldOrNil(k); f != nil && f.Outlives && v != nil {
			if e := a.stillFits(s, *f, v); e != nil {
				return e
			}
		}
	}
	return nil
}

// keep sets a link that follows other fields of the record.
func (a *Engine) keep(s *State, r Resource, f Field, before, x Row, create bool) {
	moved := create || x[f.Key] == nil && !f.Infer.Still
	keys := []string{}
	if f.Infer.If != "" {
		keys = append(keys, r.field(f.Infer.If).Key)
	}
	for _, own := range f.Infer.Match {
		keys = append(keys, r.field(own).Key)
	}
	for _, pairs := range []map[string]string{f.Infer.Latest, f.Infer.Until, f.Infer.Upto} {
		for _, own := range pairs {
			what, times, by := scaling(own)
			for _, name := range []string{what, times, by} {
				if name != "" && name != todayText {
					keys = append(keys, r.field(name).Key)
				}
			}
		}
	}
	for _, k := range keys {
		moved = moved || before[k] != x[k]
	}
	if !moved {
		return
	}
	x[f.Key] = nil
	if to := a.kept(s, r, f, x); to != nil {
		x[f.Key] = to["id"]
	}
}

// kept finds the record an inferred link belongs to, and adds it when there is
// none.
func (a *Engine) kept(s *State, r Resource, f Field, x Row) Row {
	known := func(name string) any {
		if name == todayText {
			return a.day(0)
		}
		g := *r.field(name)
		v := x[g.Key]
		if v == nil {
			v = a.inherited(*s, r, g, x)
		}
		if v == nil {
			v = a.defaultFor(g)
		}
		return v
	}
	if f.Infer.If != "" && known(f.Infer.If) != true {
		return nil
	}
	to, want := a.resource(f.Ref), Row{}
	for theirs, own := range f.Infer.Match {
		if want[theirs] = known(own); want[theirs] == nil && !slices.Contains(f.Infer.Wide, theirs) {
			return nil
		}
	}
	found := a.applies(s, to, f.Infer, want, known)
	for theirs, own := range f.Infer.Latest {
		on, _ := known(own).(string)
		found = slices.DeleteFunc(found, func(x Row) bool { return on == "" || argString(x, to.field(theirs).Key) > on })
		slices.SortStableFunc(found, func(x, y Row) int {
			return strings.Compare(argString(y, to.field(theirs).Key), argString(x, to.field(theirs).Key))
		})
	}
	if len(found) > 1 && f.Infer.Look && !f.Infer.Always {
		return nil
	}
	if len(found) > 0 {
		return found[0]
	}
	if f.Infer.Look || len(f.Infer.Add) == 0 && !f.Infer.Always {
		return nil
	}
	made := Row{"id": float64(max(s.Sequences[to.Route], s.last(to.Route)) + 1), "version": 1.0}
	for k, v := range want {
		made[to.field(k).Key] = v
	}
	for k, v := range f.Infer.Add {
		if text, ok := v.(string); ok {
			for theirs, value := range want {
				text = strings.ReplaceAll(text, "{"+theirs+"}", plain(value))
			}
			v = text
		}
		made[to.field(k).Key] = v
	}
	if f.Infer.Always {
		a.fill(s, *to, Row{}, made, Row{}, true)
		// A new record has nothing to add up, so its totals are zero.
		_, _ = a.calculate(s, *to, made)
	}
	s.put(to.Route, made)
	return made
}

// applies lists the records an inferred link can choose from. With Wide, those
// that say the most about this record come alone.
func (a *Engine) applies(s *State, to *Resource, j *Infer, want Row, known func(string) any) []Row {
	if len(j.Wide)+len(j.Until)+len(j.Upto) == 0 {
		return a.sameValues(s, to, want)
	}
	// Bit n of a try leaves the field with that weight empty.
	n := len(j.Wide)
	if n > 0 && !slices.ContainsFunc(j.Wide, func(name string) bool { return want[name] != nil || to.field(name).None != "" && len(j.Wide) == 1 }) {
		// Nothing says what this record is about, such as a line that somebody
		// typed. An empty choice with a name of its own says enough.
		return nil
	}
	for try := range 1 << n {
		same, empty, rules, skip := maps.Clone(want), []string{}, []Condition{}, false
		for i, name := range j.Wide {
			if try&(1<<(n-1-i)) == 0 {
				skip = skip || want[name] == nil
				continue
			}
			delete(same, name)
			empty = append(empty, to.field(name).Key)
			rules = append(rules, Condition{Field: name, Op: "missing"})
		}
		if skip {
			continue
		}
		found := slices.DeleteFunc(a.sameValues(s, to, same, rules...), func(x Row) bool {
			return slices.ContainsFunc(empty, func(key string) bool { return x[key] != nil })
		})
		for theirs, own := range j.Until {
			on, _ := known(own).(string)
			found = slices.DeleteFunc(found, func(x Row) bool {
				end := argString(x, to.field(theirs).Key)
				return on == "" || end != "" && end < on
			})
		}
		for theirs, own := range j.Latest {
			on, _ := known(own).(string)
			found = slices.DeleteFunc(found, func(x Row) bool { return on == "" || argString(x, to.field(theirs).Key) > on })
		}
		for theirs, own := range j.Upto {
			what, times, by := scaling(own)
			key, most := to.field(theirs).Key, scaled(decimal(known(what)), times, by, known)
			found = slices.DeleteFunc(found, func(x Row) bool { return decimal(x[key]).Cmp(most) > 0 })
			top := new(big.Rat)
			for _, x := range found {
				if v := decimal(x[key]); v.Cmp(top) > 0 {
					top = v
				}
			}
			found = slices.DeleteFunc(found, func(x Row) bool { return decimal(x[key]).Cmp(top) < 0 })
		}
		if len(found) > 0 {
			return found
		}
	}
	return nil
}

// runs tells whether a record belongs to the week or month of today, or a later
// one. People still work on that, so it starts like any other.
func (a *Engine) runs(r *Resource, f Field, x Row) bool {
	today, _ := dated(a.day(0))
	for _, own := range f.Infer.Match {
		if g := r.field(own); g.Starts != nil && argString(x, g.Key) >= g.Starts.on(today) {
			return true
		}
	}
	return false
}

func (a *Engine) infer(s *State) error {
	if e := a.complete(s); e != nil {
		return e
	}
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if f.Infer == nil || f.Infer.Still || s.idle[r.Route] {
				continue
			}
			for id := range rested(a, s, a.near(s, r.Route, a.lacking(s, *r, f))) {
				last := s.last(f.Ref)
				if to := a.kept(s, *r, f, s.find(r.Route, id)); to != nil {
					if num(to["id"]) > last && !a.runs(r, f, s.find(r.Route, id)) {
						for k, v := range f.Infer.Past {
							to[a.resource(f.Ref).field(k).Key] = v
						}
					}
					x := s.edit(r.Route, id)
					if x[f.Key] = to["id"]; f.Infer.Live {
						a.takeFrom(s, *r, f, x)
					}
				}
			}
		}
	}
	return nil
}

// takeFrom fills what the application copies through a link that it just found.
func (a *Engine) takeFrom(s *State, r Resource, link Field, x Row) {
	for _, f := range r.Fields {
		if f.Derived && x[f.Key] == nil && slices.ContainsFunc(f.sources(), func(from string) bool { return strings.HasPrefix(from, link.Name+".") }) {
			if v := a.inherited(*s, r, f, x); v != nil {
				x[f.Key] = v
			}
		}
	}
}

// sources lists where a copied value can come from, in order.
func (f Field) sources() []string {
	if f.From == "" {
		return nil
	}
	out := strings.Split(f.From, ",")
	for i := range out {
		out[i], _, _ = scaling(out[i])
	}
	return out
}

// scaling takes "a * b / c" apart. Either factor can be missing.
func scaling(text string) (what, times, by string) {
	text, by, _ = strings.Cut(text, "/")
	text, times, _ = strings.Cut(text, "*")
	return strings.TrimSpace(text), strings.TrimSpace(times), strings.TrimSpace(by)
}

// factors names the fields that a copied value is multiplied and divided by.
func (f Field) factors(from string) (times, by string) {
	for _, text := range strings.Split(f.From, ",") {
		if what, times, by := scaling(text); what == from {
			return times, by
		}
	}
	return "", ""
}

// scales lists the fields of the record itself that a copied value depends on.
func (f Field) scales() []string {
	var out []string
	if strings.ContainsAny(f.From, "*/") {
		for _, from := range f.sources() {
			times, by := f.factors(from)
			for _, name := range []string{times, by} {
				if name != "" && !slices.Contains(out, name) {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

// scaled multiplies a value by the factors of its source. A factor without a
// value counts as one.
func scaled(n *big.Rat, times, by string, value func(string) any) *big.Rat {
	if times != "" {
		if v := value(times); v != nil {
			n = new(big.Rat).Mul(n, decimal(v))
		}
	}
	if by != "" {
		if m := decimal(value(by)); m.Sign() != 0 {
			n = new(big.Rat).Quo(n, m)
		}
	}
	return n
}

// valuesOf reads fields of a record, or what they start with.
func (r Resource) valuesOf(x Row) func(string) any {
	return func(name string) any {
		if f := r.field(name); x[f.Key] == nil {
			return f.Default
		} else {
			return x[f.Key]
		}
	}
}

// copied reads one source of a copied value, such as "sol_prd_fk.prd_price".
func (a *Engine) copied(s State, r Resource, from string, x Row) any {
	link, key, _ := strings.Cut(from, ".")
	via := r.field(link)
	row := s.find(via.Ref, num(x[via.Key]))
	if row == nil {
		return nil
	}
	return row[a.resource(via.Ref).field(key).Key]
}

// taken copies a value for one field. An amount changes to its currency.
func (a *Engine) taken(s State, r Resource, f Field, from string, x Row) any {
	times, by := f.factors(from)
	if f.CurrencyField == "" {
		v := a.copied(s, r, from, x)
		if n, ok := v.(float64); ok && times+by != "" {
			return f.round(scaled(decimal(n), times, by, r.valuesOf(x)))
		}
		return v
	}
	link, key, _ := strings.Cut(from, ".")
	via := r.field(link)
	row := s.find(via.Ref, num(x[via.Key]))
	if row == nil {
		return nil
	}
	to := a.resource(via.Ref)
	return a.converted(r, f, x, *to, *to.field(key), row, times, by)
}

// givenByRules refuses a value that only the rules of the application set.
func givenByRules(r Resource, in Row) error {
	for k := range in {
		if f := r.field(k); f != nil && f.Derived {
			return fmt.Errorf("%s is set by the application", f.Label)
		}
	}
	return nil
}

// passOn hands a value of a document to the lines that copy it, unless a
// line was given its own.
func (a *Engine) passOn(s *State, r Resource, before, x Row) (bool, error) {
	moved := false
	for _, route := range a.linesOf(r.Route) {
		child := *a.resource(route)
		link := a.config.Lines[route].Link
		for _, f := range child.Fields {
			key := ""
			for _, from := range f.sources() {
				if via, k, _ := strings.Cut(from, "."); via == link {
					key = r.field(k).Key
				}
			}
			if key == "" || before[key] == x[key] {
				continue
			}
			for _, line := range slices.Clone(a.lineRows(*s, route, num(x["id"]))) {
				value := func(parent Row) any {
					for _, from := range f.sources() {
						if via, _, _ := strings.Cut(from, "."); via == link {
							if parent[key] != nil {
								return parent[key]
							}
						} else if v := a.taken(*s, child, f, from, line); v != nil {
							return v
						}
					}
					return f.Default
				}
				old, next := a.bettered(child, f, line, value(before)), a.bettered(child, f, line, value(x))
				if line[f.Key] != nil && line[f.Key] != old || next == nil && !(f.Derived && f.Optional) || line[f.Key] == next {
					continue
				}
				if _, e := a.applyOperation(s, child, num(line["id"]), Row{f.Name: next, child.prefix() + "_version": line["version"]}, false, "@lines"); e != nil {
					return moved, e
				}
				moved = true
			}
		}
	}
	return moved, nil
}

// followed tells whether other records keep up with a field.
func (a *Engine) followed(route, key string) bool {
	for i := range a.model {
		r := &a.model[i]
		for _, f := range r.Fields {
			if f.Infer != nil && f.Infer.Live && f.Ref == route && f.Infer.Match[key] != "" {
				return true
			}
			if link, from, ok := strings.Cut(f.Follows, "."); ok && from == key && f.linked(r, link) == route {
				return true
			}
		}
	}
	return false
}
