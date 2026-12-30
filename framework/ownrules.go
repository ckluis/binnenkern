package binnenkern

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// An administrator can ask more of an own field than a value: one that no other
// record has, one that depends on the rest of the record, or a number within
// bounds. People hear it when they save. Records from before stay as they are
// until somebody changes what the rule is about.

//go:embed ownrules.js
var ownrulesJS string

// uniqueKinds can differ for every record.
var uniqueKinds = []string{"text", "number", "email", "phone", "web", "link"}

// tidied takes the spaces around a text away, so that two texts which look the
// same are the same.
func tidied(v any) any {
	if text, ok := v.(string); ok {
		if text = strings.TrimSpace(text); text == "" {
			return nil
		}
		return text
	}
	return v
}

// hasAnswer tells whether there is a value. No and zero are answers.
func hasAnswer(v any) bool { return v != nil && v != "" }

// looksAt names the fields that the rules of a field are about.
func (o *OwnField) looksAt() []string {
	var out []string
	if o.Depends != "" {
		out = append(out, o.Depends)
	}
	for _, t := range o.When {
		out = append(out, t.Field)
	}
	return out
}

// ruledBy names the fields with a rule about this one.
func ruledBy(list []Field, name string) []string {
	var out []string
	for _, f := range list {
		if f.Name != name && f.Own.Archived == "" && slices.Contains(f.Own.looksAt(), name) {
			out = append(out, f.Label)
		}
	}
	return out
}

// allows tells whether a choice goes with a value of the field it depends on.
func (o *OwnField) allows(by any, v string) bool {
	if o.Depends == "" || len(o.Allows) == 0 {
		return true
	}
	if by == nil {
		return false
	}
	list, limited := o.Allows[plain(by)]
	return !limited || slices.Contains(list, v)
}

// picks lists the choices that a person has for a field of this record.
func (a *Engine) picks(r *Resource, f Field, x Row, now any) []string {
	list := openChoices(f, now)
	if a.main().ownTexts() != nil {
		list = slices.DeleteFunc(slices.Clone(list), func(v string) bool { return v != now && !a.spokenChoice(f, v) })
	}
	if f.Own == nil || f.Own.Depends == "" {
		return list
	}
	full := a.main().resource(r.Route)
	g := full.fieldOrNil(f.Own.Depends)
	if g == nil {
		return list
	}
	by := x[g.Key]
	if y := a.main().state.find(r.Route, num(x["id"])); y != nil {
		by = y[g.Key]
	}
	return slices.DeleteFunc(slices.Clone(list), func(v string) bool { return v != now && !f.Own.allows(by, v) })
}

// needs tells whether a record without a value for this field lacks one.
func (a *Engine) needs(r *Resource, f Field, x Row) bool {
	return f.Own != nil && f.Own.Required && f.Formula == "" && a.meets(nil, r, automation{If: f.Own.When, Any: f.Own.Any}, x)
}

// unseen tells whether the person who writes misses a field.
func (a *Engine) unseen(route, name string) bool {
	p, limited := a.main().config.Policies[a.actor.Role]
	return limited && a.actor.Role != "admin" && slices.Contains(p.Hidden[route], name)
}

// refuseOwn keeps to what an administrator allows when a person writes.
func (a *Engine) refuseOwn(r Resource, before, x, input Row) error {
	for _, f := range r.Fields {
		if f.Own == nil || f.Formula != "" {
			continue
		}
		o, v := f.Own, x[f.Key]
		_, given := input[f.Name]
		if v == nil {
			continue
		}
		moved := given && v != before[f.Key]
		if moved && slices.Contains(o.Closed, fmt.Sprint(v)) {
			return fmt.Errorf("%s cannot be %v any more. Choose another one", f.Label, v)
		}
		if n, ok := v.(float64); ok && moved {
			if o.Lowest != nil && n < *o.Lowest {
				return fmt.Errorf("%s has to be at least %s", f.Label, plain(*o.Lowest))
			}
			if o.Highest != nil && n > *o.Highest {
				return fmt.Errorf("%s can be %s at most", f.Label, plain(*o.Highest))
			}
		}
		g := r.fieldOrNil(o.Depends)
		if g == nil || !moved && x[g.Key] == before[g.Key] {
			continue
		}
		if by := x[g.Key]; !o.allows(by, fmt.Sprint(v)) {
			switch {
			case a.unseen(r.Route, g.Name):
				return fmt.Errorf("%s cannot be %v here", f.Label, v)
			case by == nil:
				return fmt.Errorf("choose %s before %s", g.Label, f.Label)
			}
			return fmt.Errorf("%s cannot be %v when %s is %s. Choose another %s", f.Label, v, g.Label, a.valueWords(g, by), f.Label)
		}
	}
	return nil
}

// needsOwn refuses a record that a person leaves without a value it needs. What
// lacked it before can stay that way.
func (a *Engine) needsOwn(s *State, r Resource, before, x, input Row) error {
	if s.draft != "" {
		// Nobody is done yet.
		return nil
	}
	for _, f := range r.Fields {
		if f.Own == nil || !f.Own.Required || hasAnswer(x[f.Key]) || !a.mayFill(f) || !a.needs(&r, f, x) {
			continue
		}
		_, given := input[f.Name]
		if before != nil && !given && (len(f.Own.When) == 0 || !hasAnswer(before[f.Key]) && a.needs(&r, f, before)) {
			continue
		}
		if len(f.Own.When) == 0 || slices.ContainsFunc(f.Own.When, func(t automationTest) bool { return a.unseen(r.Route, t.Field) }) {
			return fmt.Errorf("Fill in %s", f.Label)
		}
		return fmt.Errorf("Fill in %s. It is needed when %s", f.Label, a.testWords(&r, f.Own.When, f.Own.Any))
	}
	return nil
}

// mayFill tells whether the person who writes can give the field a value.
func (a *Engine) mayFill(f Field) bool {
	if strings.HasPrefix(a.actor.Login, portalWord+"/") {
		// A customer cannot see what an administrator asks of colleagues.
		return false
	}
	return a.actor.Role == "" || a.actor.Role == "admin" || f.Own.changes(a.actor.Role)
}

// describeRules reads what somebody asks of a field.
func (a *Engine) describeRules(r *Resource, f *Field, in Row) error {
	o := f.Own
	if f.Unique && !slices.Contains(uniqueKinds, o.Kind) {
		return fmt.Errorf("%s cannot be different for every record", f.Label)
	}
	if o.Kind == "formula" {
		return nil
	}
	if e := a.describeNeed(r, f, in); e != nil {
		return e
	}
	for key, to := range map[string]**float64{"lowest": &o.Lowest, "highest": &o.Highest} {
		v, given := in[key]
		if text, ok := v.(string); ok {
			if v = nil; strings.TrimSpace(text) != "" {
				n, e := strconv.ParseFloat(strings.TrimSpace(text), 64)
				if e != nil {
					return fmt.Errorf("the %s value has to be a number", key)
				}
				v = n
			}
		}
		n, number := v.(float64)
		if v != nil && !number {
			return fmt.Errorf("the %s value has to be a number", key)
		}
		if given {
			if *to = nil; number {
				*to = &n
			}
		}
	}
	if o.Kind != "number" && o.Kind != "amount" {
		o.Lowest, o.Highest = nil, nil
	}
	if o.Lowest != nil && o.Highest != nil && *o.Lowest > *o.Highest {
		return fmt.Errorf("the lowest value is above the highest")
	}
	return a.describeDepends(r, f, in)
}

func (a *Engine) describeNeed(r *Resource, f *Field, in Row) error {
	o := f.Own
	needed := argString(in, "needed")
	if in["needed"] != nil {
		if needed != "" && needed != "always" && needed != "when" {
			return fmt.Errorf("%s is needed always, when something is the case, or not", f.Label)
		}
		o.Required = needed != ""
	}
	if v, given := in["when"]; given {
		var tests []automationTest
		if v != nil && strictJSON(encode(v), &tests) != nil {
			return fmt.Errorf("the conditions are not complete")
		}
		if o.When = tests; len(tests) > 0 && in["needed"] == nil {
			o.Required = true
		}
	}
	if v, given := in["any"]; given {
		o.Any = v == true
	}
	if !o.Required || needed == "always" {
		o.When = nil
	}
	if len(o.When) == 0 {
		o.When, o.Any = nil, false
		if needed == "when" {
			return fmt.Errorf("add a condition, so that it is clear when %s is needed", f.Label)
		}
		return nil
	}
	if _, given := in["when"]; !given {
		return nil
	}
	if slices.ContainsFunc(o.When, func(t automationTest) bool { return strings.Contains(t.Field, ".") }) {
		return fmt.Errorf("choose a field of the record itself")
	}
	a.typedTests(r, o.When)
	if e := a.proveTests(r, o.When); e != nil {
		return e
	}
	if slices.ContainsFunc(o.When, func(t automationTest) bool { return t.Field == f.Name }) {
		return fmt.Errorf("%s cannot decide whether it is needed itself", f.Label)
	}
	return nil
}

// deciders are the fields that choices can depend on, with what they can be.
func deciding(f *Field) []string {
	if !testable(f) {
		return nil
	}
	if f.Type == "boolean" {
		return []string{"true", "false"}
	}
	return f.Enum
}

func (a *Engine) describeDepends(r *Resource, f *Field, in Row) error {
	o := f.Own
	if v, given := in["depends"]; given && plain(v) != o.Depends {
		o.Depends, o.Allows = strings.TrimSpace(plain(v)), nil
	}
	if o.Kind != "choice" || o.Depends == "" {
		o.Depends, o.Allows = "", nil
		return nil
	}
	g := r.fieldOrNil(o.Depends)
	if len(deciding(g)) == 0 || g.Name == f.Name {
		return fmt.Errorf("choices can depend on another choice, or on a yes or no")
	}
	for at, n := g, 0; at != nil && at.Own != nil && n < mostOwnFields; n++ {
		if at.Own.Depends == f.Name {
			return fmt.Errorf("%s depends on %s already", at.Label, f.Label)
		}
		at = r.fieldOrNil(at.Own.Depends)
	}
	if v, given := in["allows"]; given {
		rows, ok := v.(map[string]any)
		if !ok && v != nil {
			return fmt.Errorf("say for each %s which choices go with it", g.Label)
		}
		o.Allows = map[string][]string{}
		for by, list := range rows {
			if !slices.Contains(deciding(g), by) {
				return fmt.Errorf("%s cannot be %s", g.Label, by)
			}
			allowed := wordsOfList(list)
			for _, one := range allowed {
				if !slices.Contains(f.Enum, one) {
					return fmt.Errorf("there is no choice %s", one)
				}
			}
			o.Allows[by] = allowed
		}
	}
	o.Allows = maps.Clone(o.Allows)
	for by, list := range o.Allows {
		// What goes with everything needs no list, also when a choice is added.
		if !slices.ContainsFunc(f.Enum, func(v string) bool { return !slices.Contains(o.Closed, v) && !slices.Contains(list, v) }) {
			delete(o.Allows, by)
		}
	}
	return nil
}

// wordsOfList reads a list of choices. They can have commas.
func wordsOfList(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []any:
		for _, one := range x {
			out = append(out, fmt.Sprint(one))
		}
	case []string:
		out = append(out, x...)
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// followChoices keeps the rules in step with choices that got another name or
// went away. The fields in the list are copies.
func followChoices(list []Field, f Field, renames []Rename) {
	now := func(v string) string {
		for _, x := range renames {
			if v == x.From {
				v = x.To
			}
		}
		return v
	}
	still := func(values []string) []string {
		out := []string{}
		for _, v := range values {
			if v = now(v); slices.Contains(f.Enum, v) {
				out = append(out, v)
			}
		}
		return out
	}
	for i := range list {
		o := *list[i].Own
		if list[i].Name == f.Name {
			allows := map[string][]string{}
			for by, values := range o.Allows {
				allows[by] = still(values)
			}
			if len(allows) > 0 {
				o.Allows = allows
			}
		}
		if o.Depends == f.Name {
			allows := map[string][]string{}
			for by, values := range o.Allows {
				if by = now(by); slices.Contains(f.Enum, by) {
					allows[by] = values
				}
			}
			o.Allows = allows
		}
		o.When = slices.Clone(o.When)
		for n, t := range o.When {
			if t.Field == f.Name {
				t.Values = slices.Clone(t.Values)
				for k := range t.Values {
					t.Values[k] = now(t.Values[k])
				}
				o.When[n] = t
			}
		}
		list[i].Own = &o
	}
}

// rulesInWords tells what is asked of a field.
func (a *Engine) rulesInWords(r *Resource, f Field) []string {
	o, out := f.Own, []string{}
	if o.Required {
		if words := a.testWords(r, o.When, o.Any); words != "" {
			out = append(out, a.sayWith("Needed when {1}", words))
		} else {
			out = append(out, a.say("Needed"))
		}
	}
	if f.Unique {
		out = append(out, a.say("Different for every record"))
	}
	if g := r.fieldOrNil(o.Depends); g != nil {
		out = append(out, a.sayWith("Choices depend on {1}", g.Label))
	}
	switch {
	case o.Lowest != nil && o.Highest != nil:
		out = append(out, a.sayWith("From {1} to {2}", plain(*o.Lowest), plain(*o.Highest)))
	case o.Lowest != nil:
		out = append(out, a.sayWith("At least {1}", plain(*o.Lowest)))
	case o.Highest != nil:
		out = append(out, a.sayWith("At most {1}", plain(*o.Highest)))
	}
	return out
}

// distinct refuses to make a field unique while two records have the same value.
func (a *Engine) distinct(s Snapshot) error {
	for i := range s.Model {
		r := &s.Model[i]
		was := a.resource(r.Route)
		if was == nil {
			continue
		}
		had := a.physical(*was)
		for _, f := range slices.Concat(r.Fields, s.Config.Shelved[r.Route]) {
			old := had.field(f.Name)
			if f.Own == nil || !f.Unique || old == nil || old.Unique {
				continue
			}
			v, ids, e := a.twice(had, f)
			if e != nil {
				return e
			}
			if len(ids) == 0 {
				continue
			}
			var names []string
			for _, id := range ids {
				if x := a.state.find(r.Route, id); x != nil {
					names = append(names, a.numbered(was, x))
				}
			}
			text := plain(v)
			if to := a.resource(f.Ref); to != nil {
				text = a.valueWords(&f, v)
			}
			return fmt.Errorf("%s have the same %s, %s. Change that first", strings.Join(names, " and "), f.Label, text)
		}
	}
	return nil
}

// twice finds a value that two records have.
func (a *Engine) twice(r Resource, f Field) (value any, ids []int, e error) {
	if h := a.state.far(r.Route); h != nil {
		pk, col, table := q(r.prefix()+"_id"), q(f.Name), a.db.schema+q(r.Table)
		var one, two int
		e = a.db.QueryRow("SELECT min("+pk+"),max("+pk+") FROM "+table+" WHERE "+col+" IS NOT NULL GROUP BY "+col+" HAVING count(*)>1 ORDER BY 1 LIMIT 1").Scan(&one, &two)
		if errors.Is(e, sql.ErrNoRows) {
			return nil, nil, nil
		}
		if x := a.state.find(r.Route, one); x != nil {
			value = x[f.Key]
		}
		return value, []int{one, two}, e
	}
	seen := map[any]int{}
	for _, x := range a.state.all(r.Route) {
		v := x[f.Key]
		if v == nil {
			continue
		}
		if first, there := seen[v]; there {
			return v, []int{first, num(x["id"])}, nil
		}
		seen[v] = num(x["id"])
	}
	return nil, nil, nil
}

// uniqueColumn lets PostgreSQL guard an own field that has to be unique, next
// to the check of every save.
func (a *Engine) uniqueColumn(ctx context.Context, tx *sql.Tx, table string, had, f Field) error {
	if f.Own == nil || had.Unique == f.Unique {
		return nil
	}
	if !f.Unique {
		if e := dropUnique(ctx, tx, table, f.Name); !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		return nil
	}
	if a.follower() {
		// The first company decides for all of them. Where records have the same
		// value already, only new ones are checked.
		var same bool
		if e := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM "+table+" WHERE "+q(f.Name)+" IS NOT NULL GROUP BY "+q(f.Name)+" HAVING count(*)>1)").Scan(&same); e != nil || same {
			return e
		}
	}
	_, e := tx.ExecContext(ctx, "ALTER TABLE "+table+" ADD UNIQUE ("+q(f.Name)+")")
	return e
}

// ruled tells what the rules ask for a record as it is filled in: whether each
// field needs a value, and which choices it has.
func (a *Engine) ruled(r *Resource, before, x Row) Row {
	full, out := a.main().resource(r.Route), Row{}
	for _, f := range r.Fields {
		if f.Own == nil || f.Formula != "" || !a.mayFill(f) || len(f.Own.When) == 0 && f.Own.Depends == "" {
			continue
		}
		// What lacked a value before can stay that way.
		lacked := before != nil && !hasAnswer(before[f.Key]) && a.main().needs(full, f, before)
		one := Row{"needed": !lacked && a.main().needs(full, f, x)}
		if g := full.fieldOrNil(f.Own.Depends); g != nil {
			by := x[g.Key]
			one["choices"] = slices.DeleteFunc(slices.Clone(openChoices(f, x[f.Key])), func(v string) bool { return !f.Own.allows(by, v) })
			one["first"] = ""
			if by == nil && len(f.Own.Allows) > 0 && r.field(g.Name) != nil {
				one["first"] = g.Label
			}
		}
		out[f.Name] = one
	}
	return out
}

// rulesHTTP answers a form that somebody fills in. The rules stay here, so the
// browser has no copy of them.
func (a *Engine) rulesHTTP(w http.ResponseWriter, req *http.Request) {
	if req.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return
	}
	form := req.PostForm
	r, id := a.resource(form.Get("_resource")), parseID(form.Get("_id"))
	if r == nil || a.isLine(r.Route) || id > 0 && a.state.find(r.Route, id) == nil || !a.mayWrite(r.Route, id > 0, a.policy == nil) {
		http.NotFound(w, req)
		return
	}
	out := Row{}
	for name, one := range a.ruled(r, a.main().state.find(r.Route, id), a.filledRow(r, id, form, func(name string) string { return name })) {
		out[name] = one
	}
	for _, route := range a.linesOf(r.Route) {
		child := a.resource(route)
		if child == nil || !slices.ContainsFunc(child.Fields, func(f Field) bool { return f.Own != nil && len(f.Own.looksAt()) > 0 }) {
			continue
		}
		seen := map[string]bool{}
		for name := range form {
			m := lineInput.FindStringSubmatch(name)
			if m == nil || m[1] != route || seen[m[2]] {
				continue
			}
			seen[m[2]] = true
			at := func(name string) string { return route + "[" + m[2] + "][" + name + "]" }
			own := parseID(form.Get(at(child.prefix() + "_id")))
			if x := a.state.find(route, own); own > 0 && (x == nil || num(x[child.field(a.config.Lines[route].Link).Key]) != id) {
				own = 0
			}
			for name, one := range a.ruled(child, a.main().state.find(route, own), a.filledRow(child, own, form, at)) {
				out[at(name)] = one
			}
		}
	}
	reply(w, out)
}

// filledRow is a record with what a form has for it so far. What makes no sense
// yet does not count.
func (a *Engine) filledRow(r *Resource, id int, form url.Values, at func(string) string) Row {
	x := maps.Clone(a.main().state.find(r.Route, id))
	if x == nil {
		x = Row{}
	}
	for i := range r.Fields {
		f := &r.Fields[i]
		values, given := form[at(f.Name)]
		if !given || f.Managed || f.Key == "id" || f.Key == "version" || a.conceals(*f) {
			continue
		}
		delete(x, f.Key)
		if one, e := valuesFor(r, url.Values{f.Name: values}); e == nil && one[f.Name] != nil && f.check(one[f.Name]) {
			x[f.Key] = one[f.Name]
		}
	}
	return x
}

// asks tells a form how a field starts.
func (v *view) asks(route string, id any, f Field) Row {
	r := v.a.resource(route)
	n := num(id)
	if n == 0 {
		n = parseID(plain(id))
	}
	x := maps.Clone(v.a.main().state.find(route, n))
	if x == nil {
		x = v.a.filledRow(r, 0, v.args, func(name string) string { return name })
	}
	o := f.Own
	must := v.a.main().needs(v.a.main().resource(route), f, x)
	if must && n > 0 && !hasAnswer(x[f.Key]) {
		// It was empty before, and can stay so until somebody knows.
		must = false
	}
	first := ""
	if g := r.fieldOrNil(o.Depends); g != nil && len(o.Allows) > 0 && x[g.Key] == nil {
		first = g.Label
	}
	return Row{"must": must, "live": len(o.When) > 0 || o.Depends != "", "first": first, "choices": v.a.picks(r, f, x, x[f.Key])}
}

// ownDraft is what the page about a field has so far.
type ownDraft struct {
	Needed  string              `json:"needed"`
	Any     bool                `json:"any,omitempty"`
	When    []automationTest    `json:"when"`
	Depends string              `json:"depends"`
	Allows  map[string][]string `json:"allows"`
}

// ownRules is what the page needs to show the rules of a field: the rules and
// what can be chosen. A draft goes before what is stored. A name that is empty
// stands for a new field.
func (v *view) ownRules(route, name string) Row {
	a := v.a.main()
	r := a.resource(route)
	if v.a.policy != nil || r == nil || !a.takesOwn(route) {
		return nil
	}
	var x ownDraft
	f := r.fieldOrNil(name)
	if f != nil && f.Own != nil {
		o := f.Own
		x = ownDraft{Any: o.Any, When: slices.Clone(o.When), Depends: o.Depends, Allows: o.Allows}
		if o.Required {
			if x.Needed = "always"; len(o.When) > 0 {
				x.Needed = "when"
			}
		}
	}
	if text := v.args.Get("_rules"); text != "" && len(text) < 16000 {
		var draft ownDraft
		if strictJSON([]byte(text), &draft) == nil {
			x = draft
			for i := range x.When {
				x.When[i].Values = slices.Clone(x.When[i].Values)
			}
			a.typedTests(r, x.When)
		}
	}
	if x.Needed == "when" && len(x.When) == 0 {
		x.When = []automationTest{{}}
	}
	if x.Needed != "when" {
		x.When, x.Any = []automationTest{}, false
	}
	line := a.config.Lines[route]
	fields := a.ruleFields(r, func(g *Field) bool {
		return testable(g) && g.Name != name && g.Name != line.Link && g.Name != line.Position && g.Key != "id"
	})
	deciders, grid := []Row{}, []Row{}
	for i := range r.Fields {
		g := &r.Fields[i]
		if len(deciding(g)) == 0 || g.Name == name || g.Quiet || g.Own != nil && g.Own.Depends == name {
			continue
		}
		deciders = append(deciders, Row{"name": g.Name, "label": g.Label})
		if g.Name != x.Depends || f == nil {
			continue
		}
		for _, by := range deciding(g) {
			if g.Own != nil && slices.Contains(g.Own.Closed, by) {
				continue
			}
			list, limited := x.Allows[by]
			choices := []Row{}
			for _, one := range openChoices(*f, nil) {
				choices = append(choices, Row{"value": one, "on": !limited || slices.Contains(list, one)})
			}
			grid = append(grid, Row{"value": by, "label": a.valueWords(g, by), "choices": choices})
		}
	}
	if x.Allows == nil {
		x.Allows = map[string][]string{}
	}
	return Row{"raw": string(encode(x)), "needed": x.Needed, "any": x.Any, "fields": fields, "tests": a.testRows(r, fields, x.When), "depends": x.Depends, "deciders": deciders, "grid": grid, "words": a.testWords(r, slices.DeleteFunc(slices.Clone(x.When), func(t automationTest) bool { return t.Field == "" }), x.Any)}
}
