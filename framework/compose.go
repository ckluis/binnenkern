package binnenkern

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
)

// LineRule writes lines of a created document. Each names a line resource of
// the source record and repeats the rule for every one of its lines. Merge
// adds up amounts of lines that otherwise agree. A line whose Nonzero amount
// is zero is left out, such as tax on an untaxed sale. In a rule of an action,
// Inputs are values the caller may choose for each source line. The rule's own
// value is then the suggestion.
type LineRule struct {
	Into    string   `json:"Into"`
	Each    string   `json:"Each,omitempty"`
	Nonzero string   `json:"Nonzero,omitempty"`
	Merge   bool     `json:"Merge,omitempty"`
	Inputs  []string `json:"Inputs,omitempty"`
	Values  Row      `json:"Values"`
	// With a Link, Each names records that refer to the source, such as the
	// invoices of a customer. Scope and Sort choose and order them.
	Link  string `json:"Link,omitempty"`
	Scope string `json:"Scope,omitempty"`
	Sort  string `json:"Sort,omitempty"`
	// Trail takes the records of every number the source reaches instead of the
	// source itself. Link names the number on them.
	Trail *Trail `json:"Trail,omitempty"`
	// Match finds the records by value. It can name an input of the new
	// document, such as the invoices of the customer a person picks.
	Match Row `json:"Match,omitempty"`
	// Spread names an amount of the document that has to equal the sum of the
	// chosen lines. Without a choice it covers the lines in order.
	Spread string `json:"Spread,omitempty"`
	// Early gives a line a lower amount until a day, such as an invoice with a
	// discount for paying early.
	Early *EarlyAmount `json:"Early,omitempty"`
	// Rest names an amount of the document that takes what the lines leave
	// over, such as a deposit. Without it the lines have to use up everything.
	Rest string `json:"Rest,omitempty"`
	// Net names two amounts of a line, such as debit and credit. Only their
	// difference stays, on the larger side, and an even line is left out.
	Net []string `json:"Net,omitempty"`
	// Upto lists amounts that a suggestion cannot exceed together, such as the
	// free stock of a product. Lines that link to one record share its amount.
	// Without Inputs it limits the amount itself.
	Upto []string `json:"Upto,omitempty"`
	// Within is an amount that the suggestion stays under, whatever Upto allows,
	// such as the stock that nobody holds. Lines share it like those of Upto.
	Within string `json:"Within,omitempty"`
	// Less lists amounts that serve the line where it is, such as the free stock
	// of its own warehouse. A suggestion is about the part they leave.
	Less []string `json:"Less,omitempty"`
	// Per is how many of those one unit of the line takes, such as the pieces in
	// a box. The suggestion then stays at whole units when not everything fits.
	Per string `json:"Per,omitempty"`
	// Most is what a caller could choose at most, when that is more than the
	// suggestion, such as everything issued. The line is offered even when the
	// suggestion is zero.
	Most string `json:"Most,omitempty"`
	// Adds names the amounts that Merge adds up. The others have to agree then,
	// so hours at two rates stay on two lines.
	Adds []string `json:"Adds,omitempty"`
	// Until leaves out records after a day of the new document, such as hours
	// after the end of the month it covers.
	Until map[string]string `json:"Until,omitempty"`
	// Since leaves out records from before a day of the new document, such as
	// what was paid before the year it covers.
	Since map[string]string `json:"Since,omitempty"`
	// Marks names a link on each record that takes the new document, so that a
	// later one leaves the record out.
	Marks string `json:"Marks,omitempty"`
	// Beside finds one more record for each line by its values, such as the stock
	// of the product in the warehouse a person picks. Rules read its fields like
	// those of the line, and Upto shares its amounts between lines.
	Beside map[string]Row `json:"Beside,omitempty"`
	// Follows names amounts that a person enters on the new document. A suggestion
	// that is worked out can read them, such as the materials for the units that
	// arrive, and the form changes it along with them.
	Follows []string `json:"Follows,omitempty"`
	// Parts divides a line over what the record it names is made of, such as the
	// tax of a sale over the state and the city.
	Parts *LineParts `json:"Parts,omitempty"`
	// Today names values that a line of a repeated document gets anew, such as
	// the tax of a customer that changed since. A value that somebody chose on
	// the old document stays. The history of the new document tells about both.
	Today []string `json:"Today,omitempty"`
}

// EarlyAmount is what settles a line of a Spread through the day Until, when the
// Day of the new document is not later. Value and Until are of the line's
// record. An amount of nothing is no offer, and neither is one whose If is empty.
type EarlyAmount struct {
	Value, Until, Day string
	If                string `json:"If,omitempty"`
}

// LineParts names what divides a line. Of is its link to a record with Lines.
// Each of those names another such record in As, and takes its Share of the
// Amounts. Everything else on the line stays the same on every part.
type LineParts struct {
	Of      string   `json:"Of"`
	Lines   string   `json:"Lines"`
	As      string   `json:"As"`
	Share   string   `json:"Share"`
	Amounts []string `json:"Amounts"`
}
type record struct {
	resource *Resource
	row      Row
}

const newRecord = "$new."

// wasBefore holds what a line had on the document it repeats.
const wasBefore = "@was"

// counterpart finds the field that ties at most one record of a route to a
// record of the source, such as the one bill of a receipt. The reference has
// to be unique, so a rule can never pick between several records.
func (a *Engine) counterpart(route string, source *Resource) *Field {
	var link *Field
	if r := a.resource(route); r != nil {
		for i := range r.Fields {
			if f := &r.Fields[i]; f.Unique && f.Own == nil && f.Ref == source.Route && !f.protected() {
				if link != nil {
					return nil
				}
				link = f
			}
		}
	}
	return link
}

// matching returns that one record, or nil when there is none yet.
func (a *Engine) matching(s *State, route string, source record) Row {
	link := a.counterpart(route, source.resource)
	if link == nil {
		return nil
	}
	if found := s.where(route, link.Key, source.row["id"]); len(found) == 1 {
		return found[0]
	}
	return nil
}

// thisRecord names the record a sequence runs on. A rule needs it when it goes
// over other records of the same kind, such as from warehouse to warehouse.
const thisRecord = "$this."

// checkValue verifies a constant or a $reference against its target field.
func (a *Engine) checkValue(target *Field, value any, made []string, from ...*Resource) bool {
	if target == nil || target.Managed || target.Key == "id" || target.Key == "version" {
		return false
	}
	ref, ok := value.(string)
	if sum, worked := strings.CutPrefix(ref, workedOut); worked {
		return a.checkWorked(target, sum, made, from...)
	}
	if inner := laterOf(ref); inner != "" {
		return target.Type == "date" && a.checkValue(target, inner, made, from...)
	}
	if ok && strings.HasPrefix(ref, "-$") {
		return numeric(target) && (target.Signed || target.Unit == "" && target.CurrencyField == "" && (target.Minimum == nil || *target.Minimum < 0)) && a.checkValue(target, ref[1:], made, from...)
	}
	if !ok || !strings.HasPrefix(ref, "$") {
		// A text can name fields of the source, such as "Visit for {eqp_name}".
		for _, m := range namedField.FindAllStringSubmatch(ref, -1) {
			if target.Type != "string" || len(target.Enum) > 0 || !slices.ContainsFunc(from, func(r *Resource) bool { f := r.field(m[1]); return f != nil && !f.protected() }) {
				return false
			}
		}
		return target.check(value)
	}
	if ref == "$myself" {
		return a.config.People != nil && target.Ref == a.config.People.Resource
	}
	if relativeDay(*target, ref) || a.isWho(*target, ref) || isNow(*target, ref) || isCode(*target, ref) {
		return true
	}
	if route, ok := strings.CutPrefix(ref, newRecord); ok {
		route, key, field := strings.Cut(route, ".")
		if !slices.Contains(made, route) {
			return false
		}
		if !field {
			return target.Ref == route
		}
		src := a.resource(route).field(key)
		return src != nil && !src.protected() && src.Type == target.Type && src.Ref == target.Ref && !target.mixes(src)
	}
	if own, ok := strings.CutPrefix(ref, thisRecord); ok {
		return len(from) > 0 && a.checkValue(target, "$"+own, made, from[len(from)-1])
	}
	first, next, related := strings.Cut(ref[1:], ".")
	for _, r := range from {
		src := r.field(first)
		if src == nil {
			continue
		}
		if src.protected() {
			return !related && target.keeps(*src) && src.Type == target.Type
		}
		if related {
			next := a.resource(src.Ref).fieldOrNil(next)
			return next != nil && !next.protected() && next.Type == target.Type && next.Ref == target.Ref && !target.mixes(next)
		}
		return src.Type == target.Type && !target.mixes(src)
	}
	for _, r := range from {
		if a.counterpart(first, r) == nil {
			continue
		}
		if !related {
			return target.Ref == first
		}
		src := a.resource(first).field(next)
		return src != nil && !src.protected() && src.Type == target.Type && src.Ref == target.Ref && !target.mixes(src)
	}
	return false
}

// keeps tells whether a personal value stays as closely guarded in this field
// as it was in the one it comes from.
func (f *Field) keeps(src Field) bool {
	return f.Privacy != nil && src.Privacy != nil && f.Privacy.Purpose == src.Privacy.Purpose && f.protected() && (src.Privacy.Class == "personal" || f.Privacy.Class == "restricted")
}
func (r *Resource) fieldOrNil(name string) *Field {
	if r == nil {
		return nil
	}
	return r.field(name)
}
func (a *Engine) valueOf(s *State, value any, made map[string]int, from ...record) any {
	ref, ok := value.(string)
	if sum, worked := strings.CutPrefix(ref, workedOut); worked {
		return a.valueWorked(s, sum, made, from...)
	}
	if inner := laterOf(ref); inner != "" {
		return a.later(a.valueOf(s, inner, made, from...))
	}
	if ok && strings.HasPrefix(ref, "-$") {
		// A minus in front turns an amount around, such as on a credit note.
		if n, ok := a.valueOf(s, ref[1:], made, from...).(float64); ok && n != 0 {
			return -n
		}
		return 0.0
	}
	if ok && !strings.HasPrefix(ref, "$") {
		return namedField.ReplaceAllStringFunc(ref, func(m string) string {
			for _, src := range from {
				if f := src.resource.field(m[1 : len(m)-1]); f != nil {
					return plain(src.row[f.Key])
				}
			}
			return m
		})
	}
	if !ok {
		return value
	}
	if isRelativeDay(ref) {
		return a.relative(ref)
	}
	if ref == "$me" {
		return a.whoever()
	}
	if ref == "$myself" {
		return a.ownRecord()
	}
	if ref == "$code" {
		return secretCode()
	}
	if ref == "$now" {
		return a.now().Format(momentText)
	}
	if route, ok := strings.CutPrefix(ref, newRecord); ok {
		route, key, field := strings.Cut(route, ".")
		if !field {
			return float64(made[route])
		}
		return s.find(route, made[route])[a.resource(route).field(key).Key]
	}
	if own, ok := strings.CutPrefix(ref, thisRecord); ok && len(from) > 0 {
		return a.valueOf(s, "$"+own, made, from[len(from)-1])
	}
	first, next, related := strings.Cut(ref[1:], ".")
	for _, src := range from {
		f := src.resource.field(first)
		if f == nil {
			continue
		}
		v := src.row[f.Key]
		if related {
			// A suggestion can come from a field that the caller does not see.
			if g := a.resource(f.Ref).fieldOrNil(next); g != nil {
				return s.find(f.Ref, num(v))[g.Key]
			}
			return nil
		}
		return v
	}
	for _, src := range from {
		if a.counterpart(first, src.resource) == nil {
			continue
		}
		x := a.matching(s, first, src)
		if !related {
			return x["id"]
		}
		return x[a.resource(first).field(next).Key]
	}
	return nil
}

// eachSource checks a rule that repeats over lines. They belong to the source
// record or to a document created earlier in the same run.
func (a *Engine) eachSource(r *Resource, each string, made []string) []*Resource {
	if each == "" {
		return []*Resource{r}
	}
	parent := a.config.Lines[each].Parent
	if parent == "" || parent != r.Route && !slices.Contains(made, parent) {
		return nil
	}
	return []*Resource{a.resource(each), r}
}

// lineSource checks what a line rule repeats over.
func (a *Engine) lineSource(r *Resource, rule LineRule, made []string) []*Resource {
	from := a.linesFrom(r, rule, made)
	if from == nil || len(rule.Beside)+len(rule.Follows) == 0 {
		return from
	}
	document := a.resource(a.config.Lines[rule.Into].Parent)
	for _, route := range slices.Sorted(maps.Keys(rule.Beside)) {
		found := a.resource(route)
		if found == nil || rule.Each == "" || len(rule.Beside[route]) == 0 || slices.Contains(from, found) {
			return nil
		}
		for name, value := range rule.Beside[route] {
			if f := found.field(name); f == nil || f.protected() || !a.checkValue(f, value, made, append(slices.Clone(from), document)...) || f.Ref != "" && !a.names(f, value, append(slices.Clone(from), document)...) {
				return nil
			}
		}
	}
	for _, route := range slices.Sorted(maps.Keys(rule.Beside)) {
		from = append(from, a.resource(route))
	}
	if len(rule.Follows) > 0 {
		if document == nil || len(rule.Inputs) == 0 || slices.Contains(from, document) {
			return nil
		}
		for _, k := range rule.Follows {
			if f := document.field(k); f == nil || !numeric(f) || f.protected() {
				return nil
			}
		}
		from = append(from, document)
	}
	return from
}
func (a *Engine) linesFrom(r *Resource, rule LineRule, made []string) []*Resource {
	if !rule.finds() {
		if rule.Scope+rule.Sort != "" || rule.Trail != nil {
			return nil
		}
		return a.eachSource(r, rule.Each, made)
	}
	each := a.resource(rule.Each)
	link := each.fieldOrNil(rule.Link)
	if each == nil || rule.Trail != nil && !a.checkTrail(r, rule, link) || rule.Trail == nil && rule.Link != "" && (link == nil || link.protected() || link.Ref != r.Route) || rule.Scope != "" && a.config.Views[rule.Each][rule.Scope] == nil {
		return nil
	}
	for name, value := range rule.Match {
		f := each.field(name)
		if f != nil && f.Key == "id" {
			// The one record that a link of the source names.
			link, _ := value.(string)
			own := r.fieldOrNil(strings.TrimPrefix(link, "$"))
			if !strings.HasPrefix(link, "$") || own == nil || own.protected() || own.Ref != each.Route {
				return nil
			}
			continue
		}
		if f == nil || f.protected() || !a.checkValue(f, value, made, r, a.resource(a.config.Lines[rule.Into].Parent)) {
			return nil
		}
	}
	if f := each.field(rule.Sort); rule.Sort != "" && (f == nil || f.protected()) {
		return nil
	}
	return []*Resource{each, r}
}

// fixed tells a rule that adds one line of its own, such as the shipping cost
// of an order whose other lines somebody chooses.
func (rule LineRule) fixed() bool { return rule.Each == "" && len(rule.Inputs) == 0 }

// finds tells a rule that looks records up from one that copies own lines.
func (rule LineRule) finds() bool { return rule.Link != "" || len(rule.Match) > 0 }

// planned holds the values of a document that does not exist yet.
func (a *Engine) planned(d Action, x, in Row) Row {
	values := Row{}
	if d.Creates != nil {
		for k, v := range d.Creates.Values {
			values[k] = a.valueOf(&a.state, v, nil, record{a.resource(d.Resource), x})
		}
	}
	for _, k := range d.Inputs {
		if v, ok := in[k]; ok {
			values[k] = v
		}
	}
	for _, rule := range d.lineRules() {
		for _, k := range rule.Follows {
			if values[k] == nil {
				values[k] = a.suggest(d, k, x)
			}
		}
	}
	return values
}

// lineRecords lists what a line rule repeats over, nearest record first.
// Values are those of the new document, as far as they are known.
func (a *Engine) lineRecords(s *State, source record, rule LineRule, made map[string]int, values Row) [][]record {
	out := a.linesOfRule(s, source, rule, made, values)
	if len(rule.Beside)+len(rule.Follows) == 0 {
		return out
	}
	document := a.unsaved(rule, values)
	for i, from := range out {
		for _, route := range slices.Sorted(maps.Keys(rule.Beside)) {
			found, match := a.resource(route), Row{}
			for name, value := range rule.Beside[route] {
				match[name] = a.valueOf(s, value, made, append(slices.Clone(from), document)...)
			}
			x := Row{}
			if !slices.Contains(slices.Collect(maps.Values(match)), nil) {
				if rows := a.sameValues(s, found, match); len(rows) > 0 {
					x = rows[0]
				}
			}
			out[i] = append(out[i], record{found, x})
		}
		if len(rule.Follows) > 0 {
			out[i] = append(out[i], document)
		}
	}
	return out
}

// unsaved holds what is known of a document that a rule is about to write.
func (a *Engine) unsaved(rule LineRule, values Row) record {
	document := record{a.resource(a.config.Lines[rule.Into].Parent), Row{}}
	for k, v := range values {
		if f := document.resource.field(k); f != nil {
			document.row[f.Key] = v
		}
	}
	// What nobody filled in gets its usual value when the document is written.
	for _, f := range document.resource.Fields {
		if document.row[f.Key] == nil && f.Default != nil && !f.Optional && f.From == "" {
			document.row[f.Key] = a.defaultFor(f)
		}
	}
	return document
}
func (a *Engine) linesOfRule(s *State, source record, rule LineRule, made map[string]int, values Row) [][]record {
	if !rule.finds() {
		return a.eachRecord(s, source, rule.Each, made)
	}
	each := a.resource(rule.Each)
	var rows []Row
	if rule.Trail != nil {
		numbers := a.trailOf(s, source, rule, values)
		if t := a.tracing(rule.Trail.Of); t.Parties != nil && rule.Each == t.entries.Route {
			rows, numbers = t.holders(s).with(numbers), nil
		}
		for _, n := range numbers {
			if f := each.field(rule.Link); f.Key != "id" {
				rows = append(rows, a.sameValues(s, each, Row{rule.Link: float64(n)}, a.config.Views[rule.Each][rule.Scope]...)...)
			} else if x := s.find(each.Route, n); x != nil {
				rows = append(rows, x)
			}
		}
	} else if len(rule.Match) == 0 {
		rows = a.sameValues(s, each, Row{rule.Link: source.row["id"]}, a.config.Views[rule.Each][rule.Scope]...)
	} else {
		document := a.unsaved(rule, values)
		match := Row{}
		for name, value := range rule.Match {
			if match[name] = a.valueOf(s, value, made, source, document); match[name] == nil {
				return nil
			}
		}
		if rule.Link != "" {
			match[rule.Link] = source.row["id"]
		}
		rows = a.sameValues(s, each, match, a.config.Views[rule.Each][rule.Scope]...)
	}
	if rule.Sort != "" {
		rows = orderBy(rows, each.field(rule.Sort).Key)
	}
	var out [][]record
	for _, x := range rows {
		if a.eligible(Action{Resource: rule.Each, Scope: rule.Scope}, x) && rule.covers(each, x, values) && !a.heldBack(s, source, rule, x) {
			out = append(out, []record{{each, x}, source})
		}
	}
	return out
}

func (rule LineRule) covers(each *Resource, x, values Row) bool {
	for name, limit := range rule.Until {
		if last, _ := values[limit].(string); last != "" && plain(x[each.field(name).Key]) > last {
			return false
		}
	}
	for name, limit := range rule.Since {
		if first, _ := values[limit].(string); first != "" && plain(x[each.field(name).Key]) < first {
			return false
		}
	}
	return true
}

// sameValues lists the records that hold every given value. When there are
// many, those that cannot pass the rules may be left out.
func (a *Engine) sameValues(s *State, r *Resource, want Row, rules ...Condition) []Row {
	var rows []Row
	root := *s
	if s.scope != nil {
		root = s.scope.root
	}
	if h := root.far(r.Route); h != nil && len(want)+len(rules) > 1 {
		var same []linked
		few := false
		for _, name := range slices.Sorted(maps.Keys(want)) {
			at := linked{r.field(name).Key, want[name]}
			same = append(same, at)
			few = few || at.value == nil
		}
		if len(same) > 0 && !few && !h.few(same[0].key, same[0].value) {
			return slices.DeleteFunc(slices.Clone(a.narrowedBy(s, r.Route, rules, same...)), func(x Row) bool {
				return slices.ContainsFunc(same, func(at linked) bool { return x[at.key] != at.value })
			})
		}
	}
	for i, name := range slices.Sorted(maps.Keys(want)) {
		key := r.field(name).Key
		if i == 0 {
			rows = slices.Clone(s.where(r.Route, key, want[name]))
		} else {
			rows = slices.DeleteFunc(rows, func(x Row) bool { return x[key] != want[name] })
		}
	}
	return rows
}

// eachRecord lists what a rule repeats over, nearest record first.
func (a *Engine) eachRecord(s *State, source record, each string, made map[string]int) [][]record {
	if each == "" {
		return [][]record{{source}}
	}
	id := num(source.row["id"])
	if parent := a.config.Lines[each].Parent; parent != source.resource.Route {
		id = made[parent]
	}
	var out [][]record
	for _, line := range a.lineRows(*s, each, id) {
		out = append(out, []record{{a.resource(each), line}, source})
	}
	return out
}

// eachOf also finds records that are not lines of the source.
func (a *Engine) eachOf(s *State, w *Rule, source record, made map[string]int) [][]record {
	if !w.finds() {
		return a.eachRecord(s, source, w.Each, made)
	}
	each := a.resource(w.Each)
	in := a.inView(each, w.Scope)
	rows := []Row(nil)
	if len(w.Match) > 0 {
		match := Row{}
		for name, value := range w.Match {
			if match[name] = a.valueOf(s, value, made, source); match[name] == nil {
				return nil
			}
		}
		rows = a.sameValues(s, each, match)
	} else {
		rows = a.narrowed(s, w.Each, w.Scope)
	}
	if l := a.config.Lines[w.Each]; l.Position != "" {
		rows = orderBy(rows, each.field(l.Position).Key)
	}
	var out [][]record
	for _, x := range rows {
		fits := in == nil || in(x)
		for theirs, own := range w.Until {
			fits = fits && argString(x, each.field(theirs).Key) <= argString(source.row, source.resource.field(own).Key)
		}
		for theirs, own := range w.Since {
			last := argString(x, each.field(theirs).Key)
			fits = fits && (last == "" || last >= argString(source.row, source.resource.field(own).Key))
		}
		if fits {
			out = append(out, []record{{each, x}, source})
		}
	}
	return out
}

func (w *Rule) finds() bool { return w.Scope != "" || len(w.Match) > 0 }

// checkIf accepts a reference to a number, a yes/no field or an optional value.
func (a *Engine) checkIf(value string, made []string, from ...*Resource) bool {
	for _, r := range a.model {
		for i := range r.Fields {
			f := r.Fields[i]
			f.Managed, f.Key = false, ""
			if strings.HasPrefix(value, "$") && a.checkValue(&f, value, made, from...) {
				return true
			}
		}
	}
	return false
}
func present(v any) bool {
	return v != nil && v != false && v != 0.0 && v != ""
}

func (a *Engine) checkCreate(r *Resource, w *Rule, made []string) bool {
	dest := a.resource(w.Create)
	if dest == nil || a.isLine(w.Create) || w.Marker != "" && (!dest.hasKey(w.Marker) || !dest.hasKey(w.ChildParent)) {
		return false
	}
	if w.Marks != "" && !r.marked(w.Marks, w.Create) {
		return false
	}
	each := a.eachSource(r, w.Each, made)
	if w.finds() || len(w.Until)+len(w.Since) > 0 {
		from := a.resource(w.Each)
		if from == nil || w.Split != nil || !w.finds() || w.Scope != "" && a.config.Views[w.Each][w.Scope] == nil {
			return false
		}
		for name, value := range w.Match {
			if f := from.field(name); f == nil || f.protected() || !a.checkValue(f, value, made, r) {
				return false
			}
		}
		for _, days := range []map[string]string{w.Until, w.Since} {
			for theirs, own := range days {
				if x, y := from.field(theirs), r.field(own); x == nil || y == nil || x.Type != "date" || y.Type != "date" || x.protected() || y.protected() {
					return false
				}
			}
		}
		each = []*Resource{from, r}
	}
	if w.Nothing != "" && (!w.Filled || len(w.Lines) == 0 || w.Marker+w.Fills != "") {
		return false
	}
	if w.Split != nil && (len(w.Lines) != 0 || w.Marker != "" || each == nil || !a.checkSplit(w.Split, dest, made, each...)) {
		return false
	}
	if each == nil || w.Each != "" && (w.Marker != "" || slices.ContainsFunc(w.Lines, func(x LineRule) bool { return len(x.Inputs) != 0 })) || w.If != "" && !a.checkIf(w.If, made, each...) {
		return false
	}
	for name, value := range w.Values {
		if !a.fillsIn(dest, name, value, made, each...) {
			return false
		}
	}
	for _, name := range w.Fitting {
		if f := dest.field(name); f == nil || f.Ref == "" || !f.Optional || w.Values[name] == nil || w.Each != "" || w.Split != nil {
			return false
		}
	}
	for _, rule := range w.Lines {
		into := a.resource(rule.Into)
		if into == nil || a.config.Lines[rule.Into].Parent != w.Create || len(rule.Values) == 0 {
			return false
		}
		from := a.lineSource(r, rule, made)
		if from == nil {
			return false
		}
		if rule.Spread != "" && (len(rule.Inputs) != 1 || rule.Nonzero != rule.Inputs[0] || !numeric(dest.field(rule.Spread)) || dest.field(rule.Spread).Formula != "") {
			return false
		}
		// A lower amount is of the same kind as the one it stands in for.
		if e := rule.Early; e != nil && (rule.Spread == "" || !a.checkEarly(*e, into.field(rule.Inputs[0]), dest.fieldOrNil(e.Day), from...)) {
			return false
		}
		if f := dest.field(rule.Rest); rule.Rest != "" && (rule.Spread == "" || rule.Rest == rule.Spread || !numeric(f) || f.Formula != "" || !f.alike(*dest.field(rule.Spread)) || w.Values[rule.Rest] != nil) {
			return false
		}
		if len(rule.Net) != 0 && (len(rule.Net) != 2 || !numeric(into.field(rule.Net[0])) || !numeric(into.field(rule.Net[1])) || len(rule.Inputs) != 0) {
			return false
		}
		if rule.Parts != nil && (len(rule.Inputs) != 0 || !rule.Merge || !a.checkParts(into, *rule.Parts)) {
			return false
		}
		if len(rule.Inputs) != 0 {
			if a.lineKey(rule) == "" || rule.Merge || slices.ContainsFunc(w.Lines, func(x LineRule) bool {
				return x.Into == rule.Into && !x.fixed() && !slices.Equal(x.Inputs, rule.Inputs)
			}) {
				return false
			}
			for _, k := range rule.Inputs {
				f := into.field(k)
				if _, ok := rule.Values[k]; !ok || f == nil || f.protected() || f.Ref != "" {
					return false
				}
			}
		}
		if f := into.field(rule.Nonzero); rule.Nonzero != "" && !numeric(f) {
			return false
		}
		if rule.Marks != "" && !a.resource(rule.Each).marked(rule.Marks, w.Create) || len(rule.Until)+len(rule.Since) != 0 && !rule.finds() || len(rule.Adds) != 0 && !rule.Merge {
			return false
		}
		for _, days := range []map[string]string{rule.Until, rule.Since} {
			for name, limit := range days {
				own, day := a.resource(rule.Each).fieldOrNil(name), dest.field(limit)
				if own == nil || own.protected() || own.Type != "date" || day == nil || day.Type != "date" {
					return false
				}
			}
		}
		for _, name := range rule.Adds {
			if !numeric(into.field(name)) || rule.Values[name] == nil {
				return false
			}
		}
		if len(rule.Upto) != 0 && (rule.Nonzero == "" || rule.Spread != "") {
			return false
		}
		if rule.Most != "" && (len(rule.Inputs) == 0 || rule.Nonzero == "" || strings.HasPrefix(rule.Most, newRecord) || !a.checkValue(&Field{Type: "number"}, rule.Most, made, from...)) {
			return false
		}
		if rule.Per != "" && (len(rule.Upto) == 0 || !a.checkValue(&Field{Type: "number"}, rule.Per, made, from...)) {
			return false
		}
		if len(rule.Less) != 0 && len(rule.Upto) == 0 || rule.Within != "" && (len(rule.Upto) == 0 || !strings.Contains(rule.Within, ".")) {
			return false
		}
		amounts := slices.Concat(rule.Less, rule.Upto)
		if rule.Within != "" {
			amounts = append(amounts, rule.Within)
		}
		for _, v := range amounts {
			if !strings.HasPrefix(v, "$") || strings.HasPrefix(v, newRecord) || !a.checkValue(&Field{Type: "number"}, v, made, from...) {
				return false
			}
		}
		for _, name := range rule.Today {
			if f := into.field(name); f == nil || f.Ref == "" || f.From == "" || f.protected() || rule.Values[name] == nil || rule.Merge || rule.Parts != nil || rule.Spread != "" || len(rule.Net) != 0 || len(rule.Inputs) != 0 {
				return false
			}
		}
		for name, value := range rule.Values {
			if name == a.config.Lines[rule.Into].Link || !a.fillsIn(into, name, value, made, from...) {
				return false
			}
		}
	}
	return true
}

// nothingLeft ends an action that takes over open records and finds none. For
// a schedule that is no failure.
var nothingLeft = errors.New("nothing is left")

// marked tells whether a field can take the document a record ends up on.
func (r *Resource) marked(name, route string) bool {
	f := r.fieldOrNil(name)
	return f != nil && f.Ref == route && !f.Managed && f.Optional && !f.Unique && !f.protected()
}

// elsewhere tells whether a link names something of somebody else than the rest
// of the values.
func (a *Engine) elsewhere(s *State, r *Resource, name string, values Row) bool {
	f := r.field(name)
	to := s.find(f.Ref, num(values[name]))
	if to == nil {
		return false
	}
	for _, theirs := range a.resource(f.Ref).Fields {
		if theirs.Ref == "" || theirs.Ref == f.Ref || theirs.Ref == a.config.IdentityResource || to[theirs.Key] == nil {
			continue
		}
		for _, own := range r.Fields {
			if own.Ref == theirs.Ref && own.Name == r.prefix()+"_"+a.resource(theirs.Ref).prefix()+"_fk" && values[own.Name] != nil && num(values[own.Name]) != num(to[theirs.Key]) {
				return true
			}
		}
	}
	return false
}

// create writes a document from a rule inside the caller's transaction.
func (a *Engine) create(s *State, w *Rule, r *Resource, x Row, made map[string]int, inputs Row, picks map[string][]Row) (Row, error) {
	source := record{r, x}
	values := Row{}
	for k, v := range w.Values {
		if values[k] = a.valueOf(s, v, made, source); v == "$myself" && values[k] == nil {
			return nil, fmt.Errorf("you are not in the list of %s", strings.ToLower(a.resource(a.config.People.Resource).plural()))
		}
	}
	for _, name := range w.Fitting {
		if a.elsewhere(s, a.resource(w.Create), name, values) {
			delete(values, name)
		}
	}
	wanted := a.expects(s, nil, w.Create, w.Values, made, source)
	a.resource(w.Create).usual(values)
	if e := a.chosenFits(s, a.resource(w.Create), inputs); e != nil {
		return nil, e
	}
	maps.Copy(values, inputs)
	alongOwn(s, r, x, a.resource(w.Create), values)
	lines, changed, kept := map[string][]Row{}, []any{}, false
	marks, marking := map[*Resource]map[int]string{}, false
	for _, rule := range w.Lines {
		if rule.Marks != "" {
			marking = true
		}
		if rule.fixed() && len(lines[rule.Into]) == 0 && slices.ContainsFunc(w.Lines, func(x LineRule) bool { return x.Into == rule.Into && len(x.Inputs) != 0 }) {
			// It goes along with the chosen lines, and never alone.
			continue
		}
		into := a.resource(rule.Into)
		var added []Row
		var early []any
		used := map[string]*big.Rat{}
		for _, from := range a.lineRecords(s, source, rule, made, values) {
			line := Row{}
			for k, v := range rule.Values {
				line[k] = a.valueOf(s, v, made, from...)
			}
			for _, x := range from {
				if a.isLine(x.resource.Route) {
					alongOwn(s, x.resource, x.row, into, line)
				}
			}
			wanted = a.expects(s, wanted, rule.Into, rule.Values, made, from...)
			if chosen, ok := picks[rule.Into]; ok && len(rule.Inputs) != 0 {
				key := a.lineKey(rule)
				i := slices.IndexFunc(chosen, func(pick Row) bool { return pick[key] == line[key] })
				if i < 0 {
					continue
				}
				if e := a.chosenFits(s, into, chosen[i]); e != nil {
					return nil, e
				}
				maps.Copy(line, chosen[i])
			} else if len(rule.Upto) != 0 {
				line[rule.Nonzero] = a.upto(s, rule, line[rule.Nonzero], used, from...)
			}
			if rule.Marks != "" {
				if marks[from[0].resource] == nil {
					marks[from[0].resource] = map[int]string{}
				}
				marks[from[0].resource][num(from[0].row["id"])] = rule.Marks
			}
			for _, name := range rule.Today {
				f := *into.field(name)
				if now := a.today(s, *a.resource(w.Create), values, *into, line, f); now != nil && !alike(now, line[name]) {
					// It is taken off again before the document is saved.
					was, _ := line[wasBefore].([]any)
					if a.copiedThen(s, *r, x, from[0], strings.TrimPrefix(argString(rule.Values, name), "$")) {
						line[wasBefore] = append(was, map[string]any{"field": f.Name, "from": line[name], "to": now})
						line[name] = now
					} else {
						line[wasBefore] = append(was, map[string]any{"field": f.Name, "from": now, "to": line[name]})
						kept = true
					}
				}
			}
			a.belongs(s, into, line, made, from...)
			if rule.Merge && merge(into, added, line, rule.Adds...) {
				continue
			}
			added = append(added, line)
			early = append(early, a.earlyAmount(s, rule, values, from...))
		}
		if rule.Spread != "" {
			_, chosen := picks[rule.Into]
			f := a.resource(w.Create).field(rule.Spread)
			rest, e := spread(f, rule.Inputs[0], values[rule.Spread], added, early, chosen, rule.Rest != "")
			if e != nil {
				return nil, e
			}
			if rule.Rest != "" {
				values[rule.Rest] = f.round(rest)
			}
		}
		if len(rule.Net) == 2 {
			added = netted(into, rule.Net, added)
		}
		if rule.Parts != nil {
			added = a.inParts(s, into, *rule.Parts, added)
		}
		var entered []string
		if picks[rule.Into] != nil {
			entered = rule.Inputs
		}
		for _, line := range added {
			was, _ := line[wasBefore].([]any)
			delete(line, wasBefore)
			if n, _ := line[rule.Nonzero].(float64); rule.Nonzero == "" || n != 0 {
				for _, one := range was {
					one.(map[string]any)["line"], one.(map[string]any)["id"] = rule.Into, len(lines[rule.Into])
					changed = append(changed, one)
				}
				atHome(wanted, rule.Into, line, entered...)
				lines[rule.Into] = append(lines[rule.Into], line)
			}
		}
		if len(rule.Upto) != 0 && !w.Filled && len(added) > 0 && len(lines[rule.Into]) == 0 && picks[rule.Into] == nil {
			return nil, fmt.Errorf("nothing for %s is available now", a.recordTitle(*r, x))
		}
	}
	if w.Filled && len(lines) == 0 {
		if w.Nothing != "" && w.Each == "" {
			return nil, errors.New(w.Nothing)
		}
		return nil, nil
	}
	if marking && len(lines) == 0 {
		return nil, fmt.Errorf("%w for %s", nothingLeft, a.recordTitle(*r, x))
	}
	atHome(wanted, w.Create, values, slices.Collect(maps.Keys(inputs))...)
	for route, list := range lines {
		values[route] = list
	}
	document, e := a.applyDocument(s, *a.resource(w.Create), 0, values, false, "@workflow")
	if e == nil {
		e = a.inCurrency(s, wanted, a.resource(w.Create), document)
	}
	if e != nil {
		return nil, e
	}
	for _, one := range changed {
		m := one.(map[string]any)
		m["id"] = a.lineRows(*s, m["line"].(string), num(document["id"]))[m["id"].(int)]["id"]
	}
	if len(changed) > 0 {
		text := "Took values of today"
		if kept {
			text = "Kept values that somebody chose"
		}
		a.happened(s, *a.resource(w.Create), num(document["id"]), text, changed)
	}
	for each, ids := range marks {
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			if _, e = a.settleRow(s, *each, id, Row{each.field(ids[id]).Key: document["id"]}); e != nil {
				return nil, e
			}
		}
	}
	if w.Marks != "" {
		if _, e = a.settleRow(s, *r, num(x["id"]), Row{r.field(w.Marks).Key: document["id"]}); e != nil {
			return nil, e
		}
	}
	return document, nil
}

// today reads what a line of a new document copies by itself, or nothing when
// no record gives a value.
func (a *Engine) today(s *State, doc Resource, values Row, into Resource, line Row, f Field) any {
	keyed := func(r Resource, in Row) Row {
		out := Row{}
		for name, v := range in {
			if f := r.field(name); f != nil {
				out[f.Key] = v
			}
		}
		return out
	}
	head, own := keyed(doc, values), keyed(into, line)
	for _, from := range f.sources() {
		link, key, _ := strings.Cut(from, ".")
		v := any(nil)
		if link == a.config.Lines[into.Route].Link {
			g := *doc.field(key)
			if v = head[g.Key]; v == nil && g.From != "" {
				v = a.inherited(*s, doc, g, head)
			}
		} else {
			v = a.copied(*s, into, from, own)
		}
		if v != nil {
			return v
		}
	}
	return nil
}

// usual leaves out empty values that a field can fill in by itself, such as the
// due date of an order without one.
func (r *Resource) usual(values Row) {
	for k, v := range values {
		if f := r.field(k); v == nil && f != nil && !f.Optional && (f.Default != nil || f.From != "") {
			delete(values, k)
		}
	}
}

// createFirst makes or finds the records that a new document needs. It fills
// them in and returns them, so later rules can refer to them.
func (a *Engine) createFirst(s *State, w *Rule, r *Resource, x Row, inputs Row) (map[string]int, error) {
	made := map[string]int{}
	for i := range w.First {
		rule := &w.First[i]
		if id := num(inputs[rule.Fills]); id > 0 {
			made[rule.Create] = id
			continue
		}
		if rule.If != "" && !present(a.valueOf(s, rule.If, made, record{r, x})) {
			continue
		}
		found := a.sameRecord(s, rule, record{r, x}, made)
		if found == nil {
			var e error
			if found, e = a.create(s, rule, r, x, made, nil, nil); e != nil {
				return nil, e
			}
		}
		made[rule.Create] = num(found["id"])
		inputs[rule.Fills] = found["id"]
	}
	return made, nil
}

// sameRecord finds the oldest record that a rule would only repeat. Case and
// punctuation do not make a difference.
func (a *Engine) sameRecord(s *State, w *Rule, source record, made map[string]int) Row {
	to := a.resource(w.Create)
	want := map[string]string{}
	for _, name := range w.Same {
		v := a.valueOf(s, w.Values[name], made, source)
		if !present(v) {
			return nil
		}
		want[to.field(name).Key] = normalize(plain(v))
	}
	if len(want) == 0 {
		return nil
	}
	var rows []Row
	if f := to.field(w.Same[0]); f.Ref != "" {
		rows = s.where(to.Route, f.Key, a.valueOf(s, w.Values[f.Name], made, source))
	} else {
		rows = s.all(to.Route)
	}
	var found Row
	for _, x := range rows {
		same := true
		for key, value := range want {
			same = same && x[key] != nil && normalize(plain(x[key])) == value
		}
		if same && (found == nil || num(x["id"]) < num(found["id"])) {
			found = x
		}
	}
	return found
}

// checkFirst verifies those rules and returns what they make.
func (a *Engine) checkFirst(r *Resource, w *Rule) ([]string, bool) {
	var made []string
	dest := a.resource(w.Create)
	for i := range w.First {
		rule := &w.First[i]
		f := dest.fieldOrNil(rule.Fills)
		_, fixed := w.Values[rule.Fills]
		if f == nil || f.Ref != rule.Create || fixed || slices.Contains(made, rule.Create) || rule.Create == w.Create || len(rule.First)+len(rule.Lines) != 0 || rule.Each+rule.Marker != "" || rule.Filled || !a.checkCreate(r, rule, made) {
			return nil, false
		}
		for _, name := range rule.Same {
			if rule.Values[name] == nil {
				return nil, false
			}
		}
		made = append(made, rule.Create)
	}
	return made, true
}

// upto lowers a suggestion to what is there. An amount of the line itself goes
// first. What it takes from a shared record is gone for the next line.
func (a *Engine) upto(s *State, rule LineRule, value any, used map[string]*big.Rat, from ...record) any {
	want, own, per := decimal(value), new(big.Rat), big.NewRat(1, 1)
	if rule.Per != "" {
		if n := decimal(a.valueOf(s, rule.Per, nil, from...)); n.Sign() > 0 {
			per = n
		}
	}
	want.Mul(want, per)
	pools := map[string]*big.Rat{}
	var order, less []string
	// Everything that reads one amount of one record shares it.
	pool := func(v string, n any, of any) string {
		_, field, _ := strings.Cut(v[1:], ".")
		if field == "" {
			field = v[1:]
		}
		name := field + "/" + plain(of)
		if pools[name] = decimal(n); used[name] != nil {
			pools[name].Sub(pools[name], used[name])
		}
		return name
	}
	for i, v := range slices.Concat(rule.Less, rule.Upto) {
		n := a.valueOf(s, v, nil, from...)
		link, _, shared := strings.Cut(v[1:], ".")
		at := slices.IndexFunc(from, func(x record) bool {
			return !shared && rule.Beside[x.resource.Route] != nil && x.resource.field(link) != nil
		})
		switch {
		case i < len(rule.Less) && !shared:
			want.Sub(want, decimal(n))
		case i < len(rule.Less):
			less = append(less, pool(v, n, a.valueOf(s, "$"+link, nil, from...)))
		case at >= 0:
			// Without a record beside the line there is nothing.
			order = append(order, pool(v, n, from[at].row["id"]))
		case n == nil:
			return value
		case !shared:
			own.Add(own, decimal(n))
		default:
			order = append(order, pool(v, n, a.valueOf(s, "$"+link, nil, from...)))
		}
	}
	take := func(have *big.Rat) *big.Rat {
		part := new(big.Rat).Set(want)
		if have.Cmp(part) < 0 {
			part.Set(have)
		}
		if part.Sign() < 0 {
			part = new(big.Rat)
		}
		want.Sub(want, part)
		return part
	}
	whole := func(n *big.Rat) *big.Rat {
		units := new(big.Rat).Quo(n, per)
		out := new(big.Rat).SetInt(new(big.Int).Quo(units.Num(), units.Denom()))
		return out.Mul(out, per)
	}
	for _, name := range less {
		have := new(big.Rat).Set(pools[name])
		if have.Cmp(want) < 0 {
			have = whole(have)
		}
		part := take(have)
		pools[name].Sub(pools[name], part)
		if used[name] == nil {
			used[name] = new(big.Rat)
		}
		used[name].Add(used[name], part)
	}
	if per.Cmp(big.NewRat(1, 1)) != 0 {
		have := new(big.Rat).Set(own)
		for _, pool := range order {
			if pools[pool].Sign() > 0 {
				have.Add(have, pools[pool])
			}
		}
		if have.Cmp(want) < 0 {
			want.Set(whole(have))
		}
	}
	within := ""
	if rule.Within != "" {
		if n := a.valueOf(s, rule.Within, nil, from...); n != nil {
			link, _, _ := strings.Cut(rule.Within[1:], ".")
			within = pool(rule.Within, n, a.valueOf(s, "$"+link, nil, from...))
			if pools[within].Cmp(want) < 0 {
				want.Set(pools[within])
				if per.Cmp(big.NewRat(1, 1)) != 0 {
					want.Set(whole(want))
				}
			}
		}
	}
	sum := take(own)
	for _, pool := range order {
		part := take(pools[pool])
		if used[pool] == nil {
			used[pool] = new(big.Rat)
		}
		used[pool].Add(used[pool], part)
		sum.Add(sum, part)
	}
	if within != "" {
		if used[within] == nil {
			used[within] = new(big.Rat)
		}
		used[within].Add(used[within], sum)
	}
	return a.resource(rule.Into).field(rule.Nonzero).round(sum.Quo(sum, per))
}

// checkParts verifies that a line can be divided that way.
func (a *Engine) checkParts(into *Resource, p LineParts) bool {
	of, each := into.field(p.Of), a.resource(p.Lines)
	if of == nil || each == nil || of.Ref == "" || of.protected() || a.config.Lines[p.Lines].Parent != of.Ref || len(p.Amounts) == 0 {
		return false
	}
	as, share := each.field(p.As), each.field(p.Share)
	return as != nil && as.Ref == of.Ref && as.Name != a.config.Lines[p.Lines].Link && numeric(share) && !slices.ContainsFunc(p.Amounts, func(name string) bool {
		f := into.field(name)
		return !numeric(f) || f.Formula != ""
	})
}

// inParts divides lines over the parts of the record they name. What rounding
// leaves goes to the last part, so the parts are exactly the whole. Lines of the
// same part come together again, such as a state tax in two codes.
func (a *Engine) inParts(s *State, into *Resource, p LineParts, lines []Row) []Row {
	each := a.resource(p.Lines)
	as, share := each.field(p.As), each.field(p.Share)
	var out []Row
	for _, line := range lines {
		var parts []Row
		whole := new(big.Rat)
		if id := num(line[p.Of]); id > 0 {
			for _, x := range a.lineRows(*s, p.Lines, id) {
				if v := decimal(x[share.Key]); v.Sign() > 0 && num(x[as.Key]) > 0 {
					parts = append(parts, x)
					whole.Add(whole, v)
				}
			}
		}
		if len(parts) == 0 {
			if !merge(into, out, line) {
				out = append(out, line)
			}
			continue
		}
		so, before := new(big.Rat), map[string]*big.Rat{}
		for _, x := range parts {
			so.Add(so, decimal(x[share.Key]))
			one := maps.Clone(line)
			one[p.Of] = x[as.Key]
			for _, name := range p.Amounts {
				if line[name] == nil {
					continue
				}
				upto := new(big.Rat).Mul(decimal(line[name]), so)
				now := decimal(into.field(name).round(upto.Quo(upto, whole)))
				if before[name] == nil {
					before[name] = new(big.Rat)
				}
				one[name] = into.field(name).round(new(big.Rat).Sub(now, before[name]))
				before[name] = now
			}
			if !merge(into, out, one) {
				out = append(out, one)
			}
		}
	}
	return out
}

// netted keeps the difference of two amounts on the larger side.
func netted(r *Resource, keys []string, lines []Row) []Row {
	x, y := r.field(keys[0]), r.field(keys[1])
	return slices.DeleteFunc(lines, func(line Row) bool {
		left := new(big.Rat).Sub(decimal(line[x.Name]), decimal(line[y.Name]))
		line[x.Name], line[y.Name] = 0.0, 0.0
		if left.Sign() > 0 {
			line[x.Name] = x.round(left)
		} else {
			line[y.Name] = y.round(left.Neg(left))
		}
		return left.Sign() == 0
	})
}

// spread makes lines add up to an amount. Chosen lines have to match it.
// Otherwise the amount covers the suggestions in order. With a rest, the lines
// may use less than the amount, and the result is what they leave. A line with
// an early amount asks for that first, and for the rest once every line has it.
func spread(f *Field, key string, amount any, lines []Row, early []any, chosen, rest bool) (*big.Rat, error) {
	left, sum := decimal(amount), new(big.Rat)
	if left.Sign() <= 0 {
		return nil, fmt.Errorf("enter an amount for %s", f.Label)
	}
	if chosen {
		for _, line := range lines {
			sum.Add(sum, decimal(line[key]))
		}
	} else {
		full, first := make([]*big.Rat, len(lines)), make([]*big.Rat, len(lines))
		for i, line := range lines {
			full[i] = decimal(line[key])
			first[i] = full[i]
			if i < len(early) && early[i] != nil {
				first[i] = decimal(early[i])
			}
		}
		// An amount that equals one of the lines is for that line.
		same := func(list []*big.Rat) int {
			return slices.IndexFunc(list, func(n *big.Rat) bool { return n.Cmp(left) == 0 })
		}
		exact := same(full)
		if exact < 0 {
			exact = same(first)
		}
		got := make([]*big.Rat, len(lines))
		for i := range lines {
			got[i] = new(big.Rat)
		}
		for _, most := range [][]*big.Rat{first, full} {
			for i := range lines {
				if exact >= 0 && i != exact {
					continue
				}
				part := new(big.Rat).Sub(most[i], got[i])
				if part.Cmp(left) > 0 {
					part = left
				}
				got[i].Add(got[i], part)
				left = new(big.Rat).Sub(left, part)
			}
		}
		for i, line := range lines {
			line[key], _ = got[i].Float64()
			sum.Add(sum, got[i])
		}
	}
	total := decimal(amount)
	if order := sum.Cmp(total); order > 0 || order < 0 && !rest {
		n, _ := sum.Float64()
		return nil, fmt.Errorf("%s is %s, but the lines add up to %s", f.Label, inputAmount(*f, amount), inputAmount(*f, n))
	}
	return total.Sub(total, sum), nil
}

// earlyAmount is what settles a line on the day of the new document, when that is
// less than its own amount.
func (a *Engine) earlyAmount(s *State, rule LineRule, values Row, from ...record) any {
	if rule.Early == nil {
		return nil
	}
	n, until := a.lowerUntil(s, *rule.Early, from...)
	if day := plain(values[rule.Early.Day]); day == "" || until == "" || day > until {
		return nil
	}
	return n
}

// lowerUntil is a lower amount and the last day for it, or nothing.
func (a *Engine) lowerUntil(s *State, e EarlyAmount, from ...record) (any, string) {
	n, until := a.valueOf(s, e.Value, nil, from...), plain(a.valueOf(s, e.Until, nil, from...))
	if until == "" || !present(n) || e.If != "" && !present(a.valueOf(s, e.If, nil, from...)) {
		return nil, ""
	}
	return n, until
}

// checkEarly tells whether a lower amount can stand in for an input.
func (a *Engine) checkEarly(e EarlyAmount, f *Field, day *Field, from ...*Resource) bool {
	until := from[0].fieldOrNil(strings.TrimPrefix(e.Until, "$"))
	return day != nil && day.Type == "date" && day.Formula == "" && until != nil && until.Type == "date" && strings.HasPrefix(e.Until, "$") && a.checkValue(f, e.Value, nil, from...) &&
		(e.If == "" || strings.HasPrefix(e.If, "$") && from[0].fieldOrNil(e.If[1:]) != nil)
}

// createEach writes one record for every line a rule repeats over. Without
// Each that is a single record. The If value can leave any of them out.
func (a *Engine) createEach(s *State, w *Rule, r *Resource, x Row, made map[string]int) ([]int, error) {
	var out []int
	for _, from := range a.eachOf(s, w, record{r, x}, made) {
		if w.If != "" && !present(a.valueOf(s, w.If, made, from...)) {
			continue
		}
		var created Row
		var e error
		if w.Each == "" && w.Split == nil {
			created, e = a.create(s, w, r, x, made, nil, nil)
		} else {
			values := Row{}
			for k, v := range w.Values {
				values[k] = a.valueOf(s, v, made, from...)
			}
			wanted := a.expects(s, nil, w.Create, w.Values, made, from...)
			a.resource(w.Create).usual(values)
			atHome(wanted, w.Create, values)
			if w.Split != nil {
				numbers, e := a.split(s, w.Split, made, from...)
				if e != nil {
					return nil, e
				}
				for _, number := range numbers {
					one := maps.Clone(values)
					maps.Copy(one, a.valuesOf(s, w.Split, number, made, from...))
					if created, e = a.applyDocument(s, *a.resource(w.Create), 0, one, false, "@workflow"); e != nil {
						return nil, e
					}
					if e = a.inCurrency(s, wanted, a.resource(w.Create), created); e != nil {
						return nil, e
					}
					out = append(out, num(created["id"]))
				}
				if len(numbers) > 0 {
					continue
				}
			}
			if len(w.Lines) != 0 {
				// Every document gets the lines of the source, such as one
				// request for each supplier.
				one := &Rule{Create: w.Create, Lines: w.Lines, Filled: w.Filled}
				created, e = a.create(s, one, r, x, made, values, nil)
			} else {
				created, e = a.applyDocument(s, *a.resource(w.Create), 0, values, false, "@workflow")
			}
			if e == nil && created != nil {
				e = a.inCurrency(s, wanted, a.resource(w.Create), created)
			}
		}
		if e != nil {
			return nil, e
		}
		if created != nil {
			if e = a.writeBack(s, w, made, created, from...); e != nil {
				return nil, e
			}
		}
		if created == nil {
			continue
		}
		out = append(out, num(created["id"]))
	}
	if len(out) == 0 && w.Nothing != "" {
		return nil, errors.New(w.Nothing)
	}
	return out, nil
}

// lineKey is the field that ties a chosen line to the line it came from.
func (a *Engine) lineKey(rule LineRule) string {
	each := a.resource(rule.Each)
	if each == nil {
		return ""
	}
	for _, k := range slices.Sorted(maps.Keys(rule.Values)) {
		if f := a.resource(rule.Into).fieldOrNil(k); f != nil && f.Ref == rule.Each && rule.Values[k] == "$"+each.prefix()+"_id" && !slices.Contains(rule.Inputs, k) {
			return k
		}
	}
	return ""
}

// lineRules are the lines an action lets its caller choose.
func (d Action) lineRules() []LineRule {
	var out []LineRule
	if d.Creates != nil {
		for _, rule := range d.Creates.Lines {
			if len(rule.Inputs) != 0 {
				out = append(out, rule)
			}
		}
	}
	return out
}

// pickLines separates chosen lines from the other inputs of an action. Leaving
// the list out accepts every suggestion. A given list is complete: a source
// line it does not name is left out of the new document.
func (a *Engine) pickLines(d Action, x, in Row) (Row, map[string][]Row, error) {
	rules := d.lineRules()
	if len(rules) == 0 {
		return in, nil, nil
	}
	if a.root != nil {
		a = a.root
	}
	in = maps.Clone(in)
	picks := map[string][]Row{}
	for _, rule := range rules {
		raw, ok := in[rule.Into]
		if !ok {
			continue
		}
		delete(in, rule.Into)
		var list []Row
		switch items := raw.(type) {
		case []Row:
			list = items
		case []any:
			for _, v := range items {
				item, _ := v.(map[string]any)
				list = append(list, item)
			}
		default:
			return nil, nil, fmt.Errorf("invalid %s", rule.Into)
		}
		key, into := a.lineKey(rule), a.resource(rule.Into)
		sources := a.lineRecords(&a.state, record{a.resource(d.Resource), x}, rule, nil, a.planned(d, x, in))
		seen := map[any]bool{}
		for i, item := range list {
			id := item[key]
			if !slices.ContainsFunc(sources, func(from []record) bool { return from[0].row["id"] == id }) || seen[id] {
				return nil, nil, fmt.Errorf("line %d does not match a line of this record", i+1)
			}
			seen[id] = true
			for k := range item {
				if k != key && !slices.Contains(rule.Inputs, k) {
					return nil, nil, fmt.Errorf("line %d: unknown argument %s", i+1, k)
				}
			}
			for _, k := range rule.Inputs {
				if v, given := item[k]; !given && into.field(k).Optional {
					continue
				} else if !given || !into.field(k).check(v) {
					return nil, nil, fmt.Errorf("line %d requires a valid %s", i+1, into.field(k).Label)
				}
			}
		}
		picks[rule.Into] = append([]Row{}, list...)
	}
	return in, picks, nil
}

// choices lays out the lines a caller can choose, with their suggestions. Some
// depend on an input, such as the customer, that is already given.
func (a *Engine) choices(d Action, x, given Row) []Row {
	root := a
	if a.root != nil {
		root = a.root
	}
	var out []Row
	for _, rule := range d.lineRules() {
		into, each := root.resource(rule.Into), a.resource(rule.Each)
		if each == nil {
			continue
		}
		key := root.lineKey(rule)
		rows := []Row{}
		used := map[string]*big.Rat{}
		for _, from := range root.lineRecords(&root.state, record{root.resource(d.Resource), x}, rule, nil, root.planned(d, x, given)) {
			line := from[0].row
			most := rule.Values[rule.Nonzero]
			if rule.Most != "" {
				most = rule.Most
			}
			n, _ := root.valueOf(&root.state, most, nil, from...).(float64)
			if rule.Nonzero != "" && n == 0 {
				continue
			}
			i := len(rows)
			fields := []Row{}
			for _, k := range rule.Inputs {
				f := a.localized(*into.field(k))
				f.Default = root.valueOf(&root.state, rule.Values[k], nil, from...)
				if k == rule.Nonzero && len(rule.Upto) != 0 {
					f.Default = root.upto(&root.state, rule, f.Default, used, from...)
				}
				if code, _ := root.valueCurrency(&root.state, rule.Values[k], nil, from...); code != "" && f.CurrencyField != "" {
					f.Unit, f.CurrencyField = code, ""
				}
				fields = append(fields, Row{"field": f, "name": lineName(rule.Into, i, k)})
			}
			// The amount is in the currency of the line it comes from.
			unit := ""
			if ref, _ := most.(string); each.fieldOrNil(strings.TrimPrefix(ref, "$")) != nil {
				unit = root.in(*each, *each.field(strings.TrimPrefix(ref, "$")), line).Unit
			}
			row := Row{"most": n, "unit": unit, "id": line["id"], "key": lineName(rule.Into, i, key), "title": a.recordTitle(*each, line), "from": a.context(*each, line, 0), "fields": fields}
			if rule.Early != nil {
				row["early"], row["until"] = root.lowerUntil(&root.state, *rule.Early, from...)
			}
			rows = append(rows, row)
		}
		// A known amount is laid out over the lines the way it would be saved.
		plan := root.planned(d, x, given)
		if rule.Early != nil && plan[rule.Early.Day] == nil {
			plan[rule.Early.Day] = a.suggest(d, rule.Early.Day, x)
		}
		if rule.Early != nil && plan[rule.Spread] == nil {
			plan[rule.Spread] = a.spreadable(d, rule, x, given)
		}
		if amount := plan[rule.Spread]; rule.Spread != "" && amount != nil {
			parts, early := make([]Row, len(rows)), make([]any, len(rows))
			for i, row := range rows {
				if until, _ := row["until"].(string); until != "" && plain(plan[rule.Early.Day]) <= until {
					early[i] = row["early"]
				}
				parts[i] = Row{"part": row["fields"].([]Row)[0]["field"].(Field).Default}
			}
			if _, e := spread(into.field(rule.Inputs[0]), "part", amount, parts, early, false, true); e == nil {
				for i, row := range rows {
					first := row["fields"].([]Row)[0]
					f := first["field"].(Field)
					f.Default = parts[i]["part"]
					first["field"] = f
				}
			}
		}
		var labels []string
		for _, k := range rule.Inputs {
			labels = append(labels, into.field(k).Label)
		}
		out = append(out, Row{"route": rule.Into, "each": rule.Each, "noun": each.noun(), "labels": labels, "rows": rows, "spread": rule.Spread, "rest": rule.Rest})
	}
	return out
}
func merge(r *Resource, lines []Row, line Row, adds ...string) bool {
	sums := func(k string) bool {
		return numeric(r.field(k)) && (len(adds) == 0 || slices.Contains(adds, k))
	}
	for _, x := range lines {
		same := true
		for k, v := range line {
			same = same && (sums(k) || x[k] == v)
		}
		if !same {
			continue
		}
		for k, v := range line {
			if f := r.field(k); sums(k) {
				x[k] = f.round(new(big.Rat).Add(decimal(x[k]), decimal(v)))
			}
		}
		return true
	}
	return false
}

// input finds the definition of an action input. An action that creates a
// record asks for fields of that record.
func (a *Engine) input(d Action, key string) *Field {
	root := a
	if a.root != nil {
		root = a.root
	}
	route := d.Resource
	if d.Creates != nil {
		route = d.Creates.Create
	}
	f := root.resource(route).fieldOrNil(key)
	if f == nil || root == a || a.words() == nil {
		return f
	}
	spoken := a.localized(*f)
	return &spoken
}

// Choice limits a reference input to the records that fit, such as the open
// invoices of one customer. Match compares fields of the offered record with
// values of the source record, and Scope names a view it has to be in.
type Choice struct {
	Scope string `json:"Scope,omitempty"`
	Match Row    `json:"Match,omitempty"`
	// First suggests the first record that fits, also when there are more.
	First bool `json:"First,omitempty"`
}

// chosen lists the records an input accepts. The second result tells whether
// the action limits this input at all.
func (a *Engine) chosen(d Action, key string, x Row) ([]Row, bool) {
	c, ok := d.Choices[key]
	if !ok {
		return nil, false
	}
	r := a.resource(a.input(d, key).Ref)
	if r == nil {
		return nil, true
	}
	source := record{a.resource(d.Resource), x}
	var rows []Row
	want := Row{}
	for name, value := range c.Match {
		if want[name] = a.valueOf(&a.state, value, nil, source); r.field(name) == nil || want[name] == nil {
			return nil, true
		}
	}
	rows = a.sameValues(&a.state, r, want, a.config.Views[r.Route][c.Scope]...)
	if len(want) == 0 {
		rows = slices.Clone(a.narrowed(&a.state, r.Route, c.Scope))
	}
	var other any
	if g := source.resource.fieldOrNil(a.input(d, key).Differs); g != nil {
		other = x[g.Key]
	}
	return slices.DeleteFunc(rows, func(row Row) bool {
		return row["id"] == other || !a.eligible(Action{Resource: r.Route, Scope: c.Scope}, row)
	}), true
}
func (a *Engine) checkChoices(name string, d Action) error {
	for key, c := range d.Choices {
		bad := fmt.Errorf("invalid choices for %s on action %s", key, name)
		f := a.input(d, key)
		if !slices.Contains(d.Inputs, key) || f == nil || f.Ref == "" || c.Scope == "" && len(c.Match) == 0 && !c.First || c.Scope != "" && a.config.Views[f.Ref][c.Scope] == nil {
			return bad
		}
		for field, value := range c.Match {
			to := a.resource(f.Ref).field(field)
			if to == nil || to.protected() || !a.checkValue(to, value, nil, a.resource(d.Resource)) {
				return bad
			}
		}
	}
	return nil
}

// suggest offers a starting value for an input, such as the amount still due.
func (a *Engine) suggest(d Action, key string, x Row) any { return a.suggestWith(d, key, x, nil) }

// suggestWith does so beside inputs that are already known, such as the day.
func (a *Engine) suggestWith(d Action, key string, x, given Row) any {
	if e, ok := d.Early[key]; ok {
		day := given[e.Day]
		if day == nil {
			day = a.suggest(d, e.Day, x)
		}
		if n, until := a.lowerUntil(&a.state, e, record{a.resource(d.Resource), x}); until != "" && plain(day) != "" && plain(day) <= until {
			return n
		}
	}
	if v, ok := d.Suggest[key]; ok {
		return a.valueOf(&a.state, v, nil, record{a.resource(d.Resource), x})
	}
	for _, rule := range d.lineRules() {
		if rule.Spread == key {
			return a.spreadable(d, rule, x, given)
		}
	}
	if f := a.input(d, key); f != nil && f.Default != nil {
		return a.defaultFor(*f)
	}
	if list, _ := a.chosen(d, key, x); len(list) == 1 || len(list) > 1 && d.Choices[key].First {
		return list[0]["id"]
	}
	return nil
}

// spreadable is the most an amount can cover, such as everything a customer owes.
func (a *Engine) spreadable(d Action, rule LineRule, x, given Row) any {
	if a.root != nil {
		a = a.root
	}
	sum, plan := new(big.Rat), a.planned(d, x, given)
	if rule.Early != nil && plan[rule.Early.Day] == nil {
		plan[rule.Early.Day] = a.suggest(d, rule.Early.Day, x)
	}
	for _, from := range a.lineRecords(&a.state, record{a.resource(d.Resource), x}, rule, nil, plan) {
		n := a.earlyAmount(&a.state, rule, plan, from...)
		if n == nil {
			n = a.valueOf(&a.state, rule.Values[rule.Inputs[0]], nil, from...)
		}
		sum.Add(sum, decimal(n))
	}
	return a.input(d, rule.Spread).round(sum)
}
func (a *Engine) checkCreates(name string, d Action) error {
	bad := fmt.Errorf("invalid record created by action %s", name)
	for _, k := range d.Optional {
		if !slices.Contains(d.Inputs, k) || d.Self == k {
			return bad
		}
	}
	if d.Creates == nil {
		if len(d.Suggest) > 0 && len(d.Inputs) == 0 {
			return bad
		}
	} else {
		made, ok := a.checkFirst(a.resource(d.Resource), d.Creates)
		if !ok || d.Event != "" || d.Extension != nil || d.After != "" || d.Self != "" || d.Creates.Each+d.Creates.If+d.Creates.Fills != "" || len(d.Creates.Same) != 0 || d.Creates.Filled && !a.again(name) && d.Creates.Nothing == "" || !a.checkCreate(a.resource(d.Resource), d.Creates, made) {
			return bad
		}
	}
	for key, early := range d.Early {
		if _, usual := d.Suggest[key]; !usual || key == early.Day || !slices.Contains(d.Inputs, early.Day) || !a.checkEarly(early, a.prefilled(d, key), a.input(d, early.Day), a.resource(d.Resource)) {
			return bad
		}
	}
	for key, value := range d.Suggest {
		if !slices.Contains(d.Inputs, key) || !a.checkValue(a.prefilled(d, key), value, nil, a.resource(d.Resource)) {
			return bad
		}
	}
	if d.Creates != nil {
		for _, key := range d.Inputs {
			if _, ok := d.Creates.Values[key]; ok {
				return bad
			}
		}
		for _, rule := range d.Creates.Lines {
			_, fixed := d.Creates.Values[rule.Spread]
			if rule.Spread != "" && !fixed && !slices.Contains(d.Inputs, rule.Spread) || rule.Rest != "" && slices.Contains(d.Inputs, rule.Rest) {
				return bad
			}
			if slices.ContainsFunc(rule.Follows, func(k string) bool { return !slices.Contains(d.Inputs, k) }) {
				return bad
			}
		}
	}
	return nil
}

// on names the resource a step reads its condition from and changes. Of is a
// route that refers to the source, or a $reference to one record.
func (a *Engine) on(s Step, f Flow) string {
	ref, ok := strings.CutPrefix(s.Of, "$")
	if !ok {
		if s.Of != "" {
			return s.Of
		}
		return f.Resource
	}
	r := a.resource(f.Resource)
	if s.Each != "" {
		r = a.resource(s.Each)
	}
	if made, field := strings.CutPrefix(s.Of, newRecord); field {
		route, key, linked := strings.Cut(made, ".")
		if !linked {
			return route
		}
		r, ref = a.resource(route), key
	}
	if link := r.fieldOrNil(ref); link != nil {
		return link.Ref
	}
	return ""
}

// checkOf accepts a counterpart, or a link of the source or of a new record.
func (a *Engine) checkOf(s Step, f Flow, made []string) bool {
	source := a.resource(f.Resource)
	if s.Split != nil {
		each := a.stepSource(source, s, made)
		return each != nil && a.resource(s.Of) != nil && len(s.Split.Values) > 0 && a.checkSplit(s.Split, a.resource(s.Of), made, each...)
	}
	if s.Each != "" {
		if s.Of == s.Each {
			return a.stepSource(source, s, made) != nil
		}
		// Each line has to name the record it changes, or change itself.
		if source = a.resource(s.Each); a.stepSource(a.resource(f.Resource), s, made) == nil || !strings.HasPrefix(s.Of, "$") || strings.HasPrefix(s.Of, newRecord) {
			return false
		}
	}
	if !strings.HasPrefix(s.Of, "$") {
		return a.counterpart(s.Of, source) != nil
	}
	return a.checkValue(&Field{Type: "integer", Ref: a.on(s, f)}, s.Of, made, source) && a.resource(a.on(s, f)) != nil
}

// target finds the record a step reads and changes, or nil when there is none.
func (a *Engine) target(s *State, step Step, made map[string]int, source record) Row {
	switch {
	case step.Of == "":
		return source.row
	case strings.HasPrefix(step.Of, "$"):
		return s.find(a.on(step, Flow{Resource: source.resource.Route}), num(a.valueOf(s, step.Of, made, source)))
	}
	return a.matching(s, step.Of, source)
}

// flowSets lets a lifecycle name an action whose workflow, or whose last date
// in a schedule, moves the state.
func (a *Engine) flowSets(action, route, field, value string) bool {
	if c := a.config.Schedules; c != nil {
		for _, x := range c.Items {
			if x.Do == action && x.Resource == route && x.Repeat != nil && x.Repeat.Last[field] == value {
				return true
			}
		}
	}
	for _, flow := range a.config.Workflows {
		if flow.On != action {
			continue
		}
		for _, step := range flow.Steps {
			if step.Set[field] == value && a.on(step, flow) == route {
				return true
			}
		}
	}
	return false
}
