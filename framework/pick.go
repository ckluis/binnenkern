package binnenkern

import (
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	syntax "text/template/parse"
	"unicode"
)

// list is a selection of records that stay in PostgreSQL. A template narrows,
// sorts and counts it like the rows of a small list, and the records are read
// when it shows them. What PostgreSQL cannot do in the same way is done here,
// on the records selected so far.
type list struct {
	v *view
	clauses
	order []string
	rows  []Row
	read  bool
}

// distant finds a list that stays in PostgreSQL. A transaction reads records
// one by one, because it sees its own changes.
func (s State) distant(route string) *far {
	if s.scope != nil {
		s = s.scope.root
	}
	if len(s.touched) > 0 || len(s.over) > 0 {
		return nil
	}
	return s.far(route)
}

// lazily starts a selection, or tells that the list is in memory.
func (v *view) lazily(route string) *list {
	h, r := v.a.state.distant(route), v.a.resource(route)
	if h == nil || r == nil || v.cache[route] != nil {
		return nil
	}
	l := &list{v: v, clauses: clauses{h: h, r: r}}
	if v.a.policy != nil {
		if owner := v.a.ownerSQL(r, "t", l.bind); owner != "" {
			l.add(owner)
		}
	}
	return l
}

// with copies the selection, so that a template can use one list twice.
func (l *list) with() *list {
	c := *l
	c.list, c.args, c.order = slices.Clone(l.list), slices.Clone(l.args), slices.Clone(l.order)
	c.rows, c.read = nil, false
	return &c
}
func (l *list) from() string {
	return " FROM " + l.h.a.db.schema + q(l.r.Table) + " t WHERE " + l.where()
}

// all reads the selected records and prepares them for the template.
func (l *list) all() []Row {
	if !l.read {
		l.rows, l.read = l.some(0, 0), true
	}
	return l.rows
}
func (l *list) some(limit, skip int) []Row {
	text := l.where() + " ORDER BY " + strings.Join(append(slices.Clone(l.order), l.h.id()), ",")
	if limit > 0 {
		text += fmt.Sprintf(" LIMIT %d OFFSET %d", limit, skip)
	} else if len(l.list) == 0 {
		l.h.noticed()
	}
	return l.shown(l.h.read(text, l.args...))
}
func (l *list) shown(rows []Row) []Row {
	l.linked(rows)
	out := make([]Row, 0, len(rows))
	for _, x := range rows {
		if scope := l.v.a.state.scope; scope != nil {
			x = scope.project(l.r.Route, x)
		}
		if x != nil {
			out = append(out, l.v.a.context(*l.r, x, 0))
		}
	}
	return out
}

// linked reads the records that these ones link to at once, because a page
// shows their names.
func (l *list) linked(rows []Row) { l.v.a.ahead(l.r, rows) }
func (a *Engine) ahead(r *Resource, rows []Row) {
	if len(rows) < 2 {
		return
	}
	for _, f := range r.Fields {
		h := a.main().state.distant(f.Ref)
		if h == nil {
			continue
		}
		ids := map[int]bool{}
		for _, x := range rows {
			if id := num(x[f.Key]); id > 0 {
				ids[id] = true
			}
		}
		if len(ids) < keptRows/4 {
			h.some(slices.Sorted(maps.Keys(ids)))
		}
	}
}

var places = regexp.MustCompile(`\$\d+`)

// bound keeps the values that a query uses. A count leaves out the order of a
// list, and PostgreSQL refuses a value that has no place.
func bound(text string, args []any) (string, []any) {
	var out []any
	at := map[string]string{}
	text = places.ReplaceAllStringFunc(text, func(old string) string {
		if at[old] == "" {
			out = append(out, args[parseID(old[1:])-1])
			at[old] = "$" + strconv.Itoa(len(out))
		}
		return at[old]
	})
	return text, out
}

// answer reads one value. It stays right until something is saved.
func (l *list) answer(expr string, from ...string) string {
	rest := l.from()
	if len(from) > 0 {
		rest = from[0]
	}
	text := "SELECT coalesce((" + expr + ")::text,'') AS body" + rest
	text, args := bound(text, l.args)
	key := text + "\x00" + string(encode(args))
	h := l.h
	h.mu.Lock()
	if h.told == nil || h.toldAt != h.a.state.index.revision || len(h.told) > 1000 {
		h.told, h.toldAt = map[string]string{}, h.a.state.index.revision
	}
	out, ok := h.told[key]
	h.mu.Unlock()
	if ok {
		return out
	}
	h.ask(text, args, func(raw []byte) error { out = string(raw); return nil })
	h.mu.Lock()
	h.told[key] = out
	h.mu.Unlock()
	return out
}
func (l *list) count() int {
	if l.read {
		return len(l.rows)
	}
	if len(l.list) == 0 {
		return l.h.count()
	}
	return parseID(l.answer("count(*)"))
}

// place is what a key of a template names: a field of the record, or one
// of a record it links to. A field that the caller cannot see is always empty.
type place struct {
	Field
	expr string
	// in tests a linked record from its own table.
	in func(test func(col string) string) string
}

func (l *list) column(key string) (place, bool) {
	own, next, linked := strings.Cut(key, ".")
	empty := place{Field: Field{Type: "string"}, expr: "NULL::text"}
	f := l.r.field(own)
	if f == nil {
		main := l.v.a.main().resource(l.r.Route)
		return empty, main.field(own) != nil
	}
	if !linked {
		return place{Field: *f, expr: "t." + q(f.Name)}, l.plain(*f)
	}
	to := l.v.a.resource(f.Ref)
	if f.Ref == "" || f.Managed || !l.plain(*f) {
		return empty, false
	}
	if to == nil {
		return empty, true
	}
	g := to.field(next)
	if g == nil {
		return empty, l.v.a.main().resource(to.Route).field(next) != nil
	}
	if !l.plain(*g) {
		return empty, false
	}
	source := l.h.a.db.schema + q(to.Table) + " o WHERE "
	if l.v.a.policy != nil {
		if owner := l.v.a.ownerSQL(to, "o", l.bind); owner != "" {
			source += "(" + owner + ") AND "
		}
	}
	id, link := "o."+q(to.prefix()+"_id"), "t."+q(f.Name)
	return place{Field: *g, expr: "(SELECT o." + q(g.Name) + " FROM " + source + id + "=" + link + ")", in: func(test func(string) string) string {
		return link + " IN (SELECT " + id + " FROM " + source + test("o."+q(g.Name)) + ")"
	}}, true
}

// plain tells whether the caller reads a field just as it is stored.
func (l *list) plain(f Field) bool {
	return !l.h.sealed(f) && !l.v.a.closed(f) && !l.v.a.partly(f) && (l.v.a.policy == nil || !f.protected())
}

// filter is filterRows. The result is nil when PostgreSQL cannot do it.
func (l *list) filter(key, op string, args ...any) *list {
	c := l.with()
	at, ok := c.column(key)
	if !ok {
		return nil
	}
	if at.in != nil && op != "not" && op != "missing" && !slices.Contains(args, nil) {
		c.add(at.in(func(col string) string {
			text, able := testSQL(at.Field, col, op, args, c.bind)
			ok = able
			return text
		}))
	} else {
		var text string
		text, ok = testSQL(at.Field, at.expr, op, args, c.bind)
		c.add(text)
	}
	if !ok {
		return nil
	}
	return c
}

// scoped applies a view, also for choices that the server itself makes. What a
// person asks for has to be told to them first, as in scopeOf.
func (l *list) scoped(route, name string) *list {
	for _, rule := range l.v.a.config.Views[route][name] {
		args := []any{}
		for _, s := range rule.Values {
			args = append(args, l.v.a.resolveDay(s))
		}
		if l = l.filter(rule.Field, rule.Op, args...); l == nil {
			return nil
		}
	}
	return l
}

// during is periodRows.
func (l *list) during(key, period string) *list {
	if period == "" || period == "all" {
		return l
	}
	if period == "current" {
		period = l.v.a.quarter(0)
	}
	if at, ok := l.with().column(key); !ok || at.Type != "date" {
		return nil
	}
	if period == "unknown" {
		return l.filter(key, "missing")
	}
	from, until, ok := l.v.a.span(period)
	if !ok {
		c := l.with()
		c.add("false")
		return c
	}
	if l = l.filter(key, "gte", from); l != nil && until != "" {
		l = l.filter(key, "lte", until)
	}
	return l
}

// sorted is orderBy, or the order of a list page when empty has a text.
func (l *list) sorted(key, empty string) *list {
	key, down := strings.CutPrefix(key, "-")
	c := l.with()
	at, ok := c.column(key)
	if !ok {
		return nil
	}
	expr, first := at.expr, true
	switch {
	case at.Type == "number" || at.Type == "integer" || at.Type == "date":
		// The page of a list puts what is empty behind the numbers. An index
		// serves a field that is never empty in its own order.
		first = empty == "" && (at.Optional || at.in != nil)
	case at.Type == "boolean":
		expr = "(" + expr + `::text COLLATE "C")`
	default:
		expr = "(coalesce(" + expr + ",'" + empty + `') COLLATE "C")`
	}
	return c.by(expr, down, first)
}
func (l *list) by(expr string, down, first bool) *list {
	if down {
		expr, first = expr+" DESC", !first
	}
	if first {
		expr += " NULLS FIRST"
	} else {
		expr += " NULLS LAST"
	}
	l.order = slices.Insert(l.order, 0, expr)
	return l
}

// sortedByName sorts by the name of the linked record, as people read it.
func (l *list) sortedByName(f Field, down bool) *list {
	to, c := l.v.a.resource(f.Ref), l.with()
	if to == nil || f.Any || !l.plain(f) || !l.h.a.unicode {
		return nil
	}
	p := l.v.a.config.Presentation[to.Route]
	name := to.field(p.Title)
	if p.Title == "" {
		name = to.field(to.prefix() + "_name")
	}
	if p.Named != "" || name == nil || name.historyExcluded() || name.Type != "string" {
		return nil
	}
	id, link, visible := "o."+q(to.prefix()+"_id"), "t."+q(f.Name), ""
	if l.v.a.policy != nil {
		if owner := l.v.a.ownerSQL(to, "o", c.bind); owner != "" {
			visible = " AND (" + owner + ")"
		}
	}
	text := "coalesce(nullif(btrim(o." + q(name.Name) + `,E' \t\n\r'),''),` + c.bind(to.noun()+" #") + "::text||" + id + ")"
	expr := "(SELECT " + text + " FROM " + l.h.a.db.schema + q(to.Table) + " o WHERE " + id + "=" + link + visible + ")"
	expr = "coalesce(" + expr + ",'#'||" + link + ",'')"
	return c.by(lowered(expr)+` COLLATE "C"`, down, true)
}

// lowered turns a text into small letters in the way Go does.
func lowered(expr string) string { return "lower((" + expr + `) COLLATE "und-x-icu")` }

// total adds up a field.
func (l *list) total(key string, weight ...string) (float64, bool) {
	f := l.r.field(key)
	if f == nil || !numeric(f) || !l.plain(*f) {
		return 0, false
	}
	c, value := l.with(), "t."+q(f.Name)
	if isMoney(f.Unit) {
		value = "round(" + value + "," + strconv.Itoa(moneyScale(f.Unit)) + ")"
	}
	if len(weight) > 0 {
		w := l.r.field(weight[0])
		if w == nil || !l.plain(*w) || len(w.Probabilities) == 0 {
			return 0, false
		}
		cases := ""
		for i, p := range w.Probabilities {
			if i < len(w.Enum) {
				cases += " WHEN " + c.bind(w.Enum[i]) + " THEN " + strconv.Itoa(p)
			}
		}
		value += "*(CASE t." + q(w.Name) + cases + " ELSE 0 END)/100"
	}
	n, ok := new(big.Rat).SetString(c.answer("coalesce(sum(" + value + "),0)"))
	if !ok {
		return 0, false
	}
	out, _ := n.Float64()
	return out, true
}

// addUp adds up a field without rounding each value.
func (l *list) addUp(key string) (float64, bool) {
	f := l.r.field(key)
	if f == nil || !numeric(f) || !l.plain(*f) {
		return 0, false
	}
	n, ok := new(big.Rat).SetString(l.answer("coalesce(sum(t." + q(f.Name) + "),0)"))
	if !ok {
		return 0, false
	}
	out, _ := n.Float64()
	return out, true
}

// found keeps the records that a person finds by the words they typed.
func (l *list) found(text string) *list {
	if text == "" {
		return l
	}
	if !l.h.a.unicode || strings.ContainsRune(text, 0) {
		return nil
	}
	c := l.with()
	c.add(c.mentions(l.r, "t", text, 0))
	return c
}
func (l *list) mentions(r *Resource, alias, word string, depth int) string {
	var either []string
	pattern := ""
	// Every field looks for the same text, so it is bound once.
	bind := func(v any) string {
		if pattern == "" {
			pattern = l.bind(v)
		}
		return pattern
	}
	for _, f := range l.v.a.searched(r, depth) {
		col := alias + "." + q(f.Name)
		switch {
		case !l.plain(f), l.v.outward && f.withheld():
		case f.Ref != "":
			to := l.v.a.resource(f.Ref)
			if to == nil {
				continue
			}
			if depth == 0 {
				if ids, few := l.means(to, word); few {
					if len(ids) > 0 {
						either = append(either, col+"=ANY("+l.bind("{"+strings.Join(ids, ",")+"}")+"::text::bigint[])")
					}
					continue
				}
			}
			o, visible := "o"+strconv.Itoa(depth), ""
			if l.v.a.policy != nil {
				if owner := l.v.a.ownerSQL(to, o, l.bind); owner != "" {
					visible = "(" + owner + ") AND "
				}
			}
			either = append(either, col+" IN (SELECT "+o+"."+q(to.prefix()+"_id")+" FROM "+l.h.a.db.schema+q(to.Table)+" "+o+" WHERE "+visible+l.mentions(to, o, word, depth+1)+")")
		case len(f.Enum) > 0:
			// The few values are compared here, so an index can find them.
			for _, value := range f.Enum {
				if strings.Contains(strings.ToLower(value), word) {
					either = append(either, col+"="+l.bind(value))
				}
			}
		case f.Type == "string":
			either = append(either, partOf(lowered(col), word, bind))
		case strings.Trim(word, "0123456789.-") != "":
			// Dates and numbers have no letters.
		case f.Type == "date":
			either = append(either, partOf("to_char("+col+",'YYYY-MM-DD')", word, bind))
		case numeric(&f):
			either = append(either, partOf("trim_scale("+col+"::numeric)::text", word, bind))
		}
	}
	if len(either) == 0 {
		return "false"
	}
	return "(" + strings.Join(either, " OR ") + ")"
}

// means finds the records of another list that a search means. A few can be
// looked up by their numbers, which is faster than comparing every record.
func (l *list) means(to *Resource, word string) ([]string, bool) {
	c, where := l.with(), ""
	c.args = nil
	if l.v.a.policy != nil {
		if owner := l.v.a.ownerSQL(to, "o0", c.bind); owner != "" {
			where = "(" + owner + ") AND "
		}
	}
	where += c.mentions(to, "o0", word, 1)
	var ids []string
	l.h.a.query("SELECT o0."+q(to.prefix()+"_id")+"::text AS body FROM "+l.h.a.db.schema+q(to.Table)+" o0 WHERE "+where+" LIMIT "+strconv.Itoa(maxLinked+1), c.args, func(raw []byte) error {
		ids = append(ids, string(raw))
		return nil
	})
	return ids, len(ids) <= maxLinked
}

const maxLinked = 1000

// searched lists the fields that a search looks at: all values of the record,
// and what gives a linked record its name.
func (a *Engine) searched(r *Resource, depth int) []Field {
	var out []Field
	if depth == 0 {
		for _, f := range r.Fields {
			if f.Many == "" && f.Key != "version" && (!f.Managed || f.Key == "id") {
				out = append(out, f)
			}
		}
		return out
	}
	p := a.config.Presentation[r.Route]
	for _, m := range namedField.FindAllStringSubmatch(p.Named, -1) {
		if f := r.field(m[1]); f != nil && (f.Ref == "" || depth < 3) {
			out = append(out, *f)
		}
	}
	name := p.Title
	if name == "" {
		name = r.prefix() + "_name"
	}
	if f := r.field(name); f != nil && f.Ref == "" {
		out = append(out, *f)
	}
	return out
}

// mentions tells whether a record in memory has the words of a search. For a
// model what is private does not count.
func (a *Engine) mentions(r *Resource, x Row, word string, depth int, outward bool) bool {
	for _, f := range a.searched(r, depth) {
		value := x[f.Key]
		if value == nil || a.closed(f) || a.policy != nil && f.protected() || outward && f.withheld() {
			continue
		}
		if to := a.resource(f.Ref); f.Ref != "" {
			if to != nil {
				if y := a.state.find(f.Ref, num(value)); y != nil && a.mentions(to, y, word, depth+1, outward) {
					return true
				}
			}
		} else if f.Type != "boolean" && strings.Contains(strings.ToLower(plain(value)), word) {
			return true
		}
	}
	return false
}

// firstMatches is how many records of a long list a search looks through.
const firstMatches = 200

// titled lists the records whose title has a part of a text, the newest last.
// It reads up to a number of those that begin with it, and as many of the others.
func (a *Engine) titled(r Resource, f Field, text string, most int) []Row {
	v := view{a: a}
	l := v.lazily(r.Route)
	if l == nil || !a.unicodeText() || !l.plain(f) || strings.ContainsRune(text, 0) {
		return a.state.all(r.Route)
	}
	if text == "" {
		out := l.newest(most)
		inOrder(out)
		return out
	}
	title := lowered("t." + q(f.Name))
	begins, inside := l.with(), l.with()
	begins.add(partOf(title, text, begins.bind) + " AND " + partOf("(' '||"+title+")", " "+text, begins.bind))
	inside.add(partOf(title, text, inside.bind) + " AND NOT " + partOf("(' '||"+title+")", " "+text, inside.bind))
	out := slices.Concat(begins.newest(most), inside.newest(most))
	inOrder(out)
	return out
}

// newest gives the last records of a selection as they are stored. What many
// records have is found among the last ones, and what few have by its index.
// PostgreSQL would have to guess which of the two it is.
func (l *list) newest(limit int) []Row {
	id := q(l.r.prefix() + "_id")
	end := " DESC LIMIT " + strconv.Itoa(limit)
	since := "coalesce((SELECT " + id + " FROM " + l.h.a.db.schema + q(l.r.Table) + " ORDER BY " + id + " DESC OFFSET 10000 LIMIT 1),0)"
	rows := l.h.read(l.where()+" AND "+l.h.id()+">="+since+" ORDER BY "+l.h.id()+end, l.args...)
	if len(rows) < limit && l.h.count() > 10000 {
		rows = l.h.read(l.where()+" ORDER BY "+l.h.id()+"+0"+end, l.args...)
	}
	return l.stored(rows)
}

// latest is view.latest for a list with many records.
func (l *list) latest(n int, day, in, out Field) (Row, bool) {
	if !l.plain(day) || !l.plain(in) || !l.plain(out) || day.Type != "date" || !numeric(&in) || !numeric(&out) {
		return nil, false
	}
	balance, ok := new(big.Rat).SetString(l.answer("coalesce(sum(t." + q(in.Name) + "),0)-coalesce(sum(t." + q(out.Name) + "),0)"))
	if !ok {
		return nil, false
	}
	order := " DESC NULLS LAST,"
	if !day.Optional {
		order = " DESC,"
	}
	rows := l.stored(l.h.read(l.where()+" ORDER BY t."+q(day.Name)+order+l.h.id()+" DESC LIMIT "+strconv.Itoa(n), l.args...))
	var shown []Row
	for _, x := range rows {
		row := l.v.a.context(*l.r, x, 0)
		row["balance"], _ = balance.Float64()
		balance.Sub(balance, decimal(x[in.Key]))
		balance.Add(balance, decimal(x[out.Key]))
		shown = append(shown, row)
	}
	return Row{"rows": shown, "count": l.count()}, true
}
func (l *list) stored(rows []Row) []Row {
	scope := l.v.a.state.scope
	if scope == nil {
		return rows
	}
	out := rows[:0]
	for _, x := range rows {
		if y := scope.project(l.r.Route, x); y != nil {
			out = append(out, y)
		}
	}
	return out
}
func (a *Engine) unicodeText() bool { return a.main().unicode }

// sameText lists the records with a text, whatever its capitals.
func (a *Engine) sameText(r *Resource, name, text string) []Row {
	f := r.field(name)
	l := (&view{a: a}).lazily(r.Route)
	if l == nil || f == nil || !a.unicodeText() || !l.plain(*f) || strings.ContainsRune(text, 0) {
		return a.state.all(r.Route)
	}
	l.add(lowered("t."+q(f.Name)) + "=" + lowered(l.bind(text)+"::text"))
	return l.stored(l.h.read(l.where()+" ORDER BY "+l.h.id(), l.args...))
}

// named lists the records whose name has a part of a text, for a choice.
func (v *view) named(f Field, text, parent string, depends Row) []Row {
	l := v.lazily(f.Ref)
	if l == nil || !v.a.unicodeText() || strings.ContainsRune(text, 0) {
		return v.a.state.all(f.Ref)
	}
	if depends != nil && parent != "" {
		if l = l.filter(depends["ref"].(string), "eq", parent); l == nil {
			return v.a.state.all(f.Ref)
		}
	}
	if fits := l.scoped(f.Ref, f.Fits); fits != nil {
		l = fits
	}
	if text != "" {
		l = l.with()
		found := l.mentions(l.r, "t", text, 1)
		if id := parseID(text); id > 0 {
			found = "(" + found + " OR " + l.h.id() + "=" + l.bind(id) + ")"
		}
		l.add(found)
	}
	return l.stored(l.h.read(l.where()+" ORDER BY "+l.h.id()+" LIMIT "+strconv.Itoa(firstMatches), l.args...))
}

// values reads one field of every record.
func (h *far) values(f Field, use func(string)) {
	r := *h.a.resource(h.route)
	h.ask("SELECT json_build_object('"+f.Name+"',t."+q(f.Name)+",'"+r.prefix()+"_id',"+h.id()+")::text AS body FROM "+h.a.db.schema+q(r.Table)+" t WHERE t."+q(f.Name)+" IS NOT NULL", nil, func(raw []byte) error {
		var one Row
		if e := json.Unmarshal(raw, &one); e != nil {
			return e
		}
		r.Fields = []Field{f}
		if e := h.a.protectRow(r, one, false); e != nil {
			return e
		}
		use(argString(one, f.Name))
		return nil
	})
}

// holding lists the records whose text can have one of the private values that
// a transaction adds.
func (a *Engine) holding(s *State, route string, f Field, added *vocabulary, recheck bool) []Row {
	h := s.far(route)
	if h == nil || !recheck || h.sealed(f) {
		return s.all(route)
	}
	c := clauses{h: h}
	text, ok := a.holds("t."+q(f.Name), added, c.bind)
	if !ok {
		return s.all(route)
	}
	return s.corrected(route, h.read("("+text+") ORDER BY "+h.id(), c.args...), func(Row) bool { return true })
}

// holds is the condition that a text can have one of some private values.
func (a *Engine) holds(col string, words *vocabulary, bind func(any) string) (string, bool) {
	if !a.unicode || len(words.count) > 50 {
		return "", false
	}
	var either []string
	for _, word := range slices.Sorted(maps.Keys(words.count)) {
		// These letters have more than one small form.
		if strings.ContainsRune(word, 0) || strings.ContainsAny(word, "ΣſKİİẞ") && !ascii(word) {
			return "", false
		}
		either = append(either, partOf(lowered(col), strings.ToLower(word), bind))
	}
	return strings.Join(either, " OR "), len(either) > 0
}
func ascii(v string) bool {
	return strings.IndexFunc(v, func(r rune) bool { return r > unicode.MaxASCII }) < 0
}

// each goes over the records of a list without holding them all.
func each(rows any, use func(Row)) {
	l, ok := rows.(*list)
	if !ok || l.read {
		for _, x := range rowsOf(rows) {
			use(x)
		}
		return
	}
	var some []Row
	pass := func() {
		for _, x := range l.shown(some) {
			use(x)
		}
		some = some[:0]
	}
	l.h.stream(l.where()+" ORDER BY "+strings.Join(append(slices.Clone(l.order), l.h.id()), ","), l.args, func(x Row) {
		if some = append(some, x); len(some) == 1000 {
			pass()
		}
	})
	pass()
}

// What follows gives the functions of a template both kinds of lists.

func rowsOf(value any) []Row {
	switch rows := value.(type) {
	case *list:
		return rows.all()
	case []Row:
		return rows
	}
	return nil
}

// either uses the list in PostgreSQL when it can, and its records otherwise.
func either(value any, far func(*list) *list, near func([]Row) []Row) any {
	if l, ok := value.(*list); ok && !l.read {
		if out := far(l); out != nil {
			return out
		}
	}
	return near(rowsOf(value))
}
func (v *view) listOf(route string) any {
	if l := v.lists[route]; l != nil {
		return l
	}
	if l := v.lazily(route); l != nil {
		if v.lists == nil {
			v.lists = map[string]*list{}
		}
		v.lists[route] = l
		return l
	}
	return v.rows(route)
}
func (v *view) scopeOf(rows any, route, name string) any {
	if !v.a.tells(route, name) {
		return []Row(nil)
	}
	return either(rows, func(l *list) *list { return l.scoped(route, name) }, func(rows []Row) []Row { return v.scope(rows, route, name) })
}
func whereOf(rows any, key, op string, args ...any) any {
	return either(rows, func(l *list) *list { return l.filter(key, op, args...) }, func(rows []Row) []Row { return filterRows(rows, key, op, args...) })
}
func (v *view) periodOf(rows any, key, period string) any {
	return either(rows, func(l *list) *list { return l.during(key, period) }, func(rows []Row) []Row { return v.a.periodRows(rows, key, period) })
}
func orderOf(rows any, key string) any {
	return either(rows, func(l *list) *list { return l.sorted(key, "") }, func(rows []Row) []Row { return orderBy(rows, key) })
}
func (v *view) searchIn(rows any) any {
	word := strings.ToLower(strings.TrimSpace(v.args.Get("q")))
	return either(rows, func(l *list) *list { return l.found(word) }, v.search)
}
func (v *view) totalOf(rows any, key string, weights ...string) (float64, error) {
	if v.field(key).CurrencyField != "" {
		return 0, fmt.Errorf("%s can be in several currencies. Use totalIn, or total with home", key)
	}
	if l, ok := rows.(*list); ok && !l.read {
		if n, done := l.total(key, weights...); done {
			return n, nil
		}
	}
	return v.total(rowsOf(rows), key, weights...), nil
}

// totalIn adds up the amounts that are in one currency, such as the invoices of
// a customer.
func (v *view) totalIn(rows any, key, currency string) (float64, error) {
	f := v.field(key)
	if f.CurrencyField == "" || !isMoney(currency) {
		if len(rowsOf(rows)) == 0 {
			// A role may add up an empty list of records that it cannot see.
			return 0, nil
		}
		return 0, fmt.Errorf("totalIn needs an amount in the currency of its record, and a currency")
	}
	if l, ok := rows.(*list); ok && !l.read && l.r.field(f.CurrencyField) != nil {
		own := []*list{l.filter(f.CurrencyField, "eq", currency)}
		if currency == v.a.config.AccountingCurrency {
			// An empty code stands for the currency of the company.
			own = append(own, l.filter(f.CurrencyField, "missing"))
		}
		sum := new(big.Rat)
		for _, x := range own {
			n, done := 0.0, false
			if x != nil {
				n, done = x.total(key)
			}
			if !done {
				sum = nil
				break
			}
			sum.Add(sum, decimal(n))
		}
		if sum != nil {
			n, _ := sum.Float64()
			return n, nil
		}
	}
	var out []Row
	for _, x := range rowsOf(rows) {
		if unit, e := v.a.unitFor(f, []any{x}); e != nil {
			return 0, e
		} else if unit == currency {
			out = append(out, x)
		}
	}
	return v.total(out, key), nil
}

// windowed gives one page of a list.
func (v *view) windowed(rows any, size int) ([]Row, string, string) {
	l, ok := rows.(*list)
	if !ok || l.read {
		return v.window(rowsOf(rows), size)
	}
	start, prev, next := v.pageAt(l.count(), size)
	return l.some(size, start), prev, next
}

// chosen is selected for a page, which shows only a part of a long list.
func (v *view) chosen(r *Resource) (any, error) {
	l := v.lazily(r.Route)
	if l == nil {
		return v.selected(r)
	}
	filters, e := v.filters(r)
	if e != nil {
		return nil, e
	}
	if l = v.pick(l, r, filters); l == nil {
		return v.selected(r)
	}
	return l, nil
}

// fits applies conditions that all have to hold.
func (v *view) fits(l *list, filters []listFilter) *list {
	next := func(step func(*list) *list) {
		if l != nil {
			l = step(l)
		}
	}
	same, fields := map[string][]any{}, map[string]*Field{}
	for _, c := range filters {
		key := c.field.Name
		fields[key] = c.field
		switch c.op {
		case "missing", "present":
			next(func(l *list) *list { return l.filter(key, c.op) })
		case "in":
			next(func(l *list) *list { return l.during(key, v.a.moving(c.value)) })
		case "has":
			next(func(l *list) *list { return l.has(*c.field, strings.ToLower(c.value)) })
		case "eq":
			same[key] = append(same[key], v.operand(listFilter{field: c.field, value: c.value}))
		default:
			if c.field.Many != "" {
				next(func(l *list) *list { return l.holding(*c.field, c.op, []string{c.value}) })
				continue
			}
			next(func(l *list) *list { return l.filter(key, c.op, v.operand(c)) })
		}
	}
	// The same question has the same text, so that its answer is found again.
	for _, key := range sortedKeys(same) {
		values := same[key]
		if f := fields[key]; f.Many != "" {
			var ids []string
			for _, value := range values {
				ids = append(ids, fmt.Sprint(value))
			}
			next(func(l *list) *list { return l.holding(*f, "eq", ids) })
			continue
		}
		next(func(l *list) *list { return l.filter(key, "eq", values...) })
	}
	return l
}

// pick applies the address of a list page in the same steps as selected.
func (v *view) pick(l *list, r *Resource, filters []listFilter) *list {
	next := func(step func(*list) *list) {
		if l != nil {
			l = step(l)
		}
	}
	next(func(l *list) *list { return l.found(strings.ToLower(strings.TrimSpace(v.args.Get("q")))) })
	next(func(l *list) *list {
		if !v.a.tells(r.Route, v.args.Get("scope")) {
			return nil
		}
		return l.scoped(r.Route, v.args.Get("scope"))
	})
	plain, groups := grouped(filters)
	next(func(l *list) *list { return v.fits(l, plain) })
	for _, group := range groups {
		next(func(l *list) *list {
			c := l.with()
			var either []string
			for _, one := range group {
				// The values go on in one row, so every text keeps its numbers.
				part := c.with()
				part.list = nil
				if part = v.fits(part, []listFilter{one}); part == nil {
					return nil
				}
				c.args, either = part.args, append(either, "("+part.where()+")")
			}
			c.add("(" + strings.Join(either, " OR ") + ")")
			return c
		})
	}
	for _, f := range r.Fields {
		if value := v.args.Get(f.Name); value == "missing" && f.Optional {
			next(func(l *list) *list { return l.filter(f.Name, "missing") })
		} else if value != "" && f.Many != "" {
			next(func(l *list) *list { return l.holding(f, "eq", []string{value}) })
		} else if value != "" {
			next(func(l *list) *list { return l.filter(f.Name, "eq", value) })
		}
	}
	if key := v.args.Get("dateField"); key != "" && v.a.dateField(r, key) {
		next(func(l *list) *list { return l.during(key, v.args.Get("period")) })
	}
	if key := v.args.Get("fromToday"); r.field(key) != nil {
		next(func(l *list) *list { return l.filter(key, "gte", v.a.day(0)) })
	}
	parts, group, stage := v.orders(r), v.groupField(r), v.stageOf(r)
	for i := len(parts) - 1; i >= 0; i-- {
		key, down := strings.CutPrefix(parts[i], "-")
		if home := r.homeOf(key); home != key && r.field(home) != nil {
			parts[i], key = strings.TrimSuffix(parts[i], key)+home, home
		}
		if f := r.field(key); f != nil && f.Ref != "" {
			if group != nil && group.Name == f.Name {
				next(func(l *list) *list { return l.with().by("t."+q(f.Name), down, true) })
			}
			next(func(l *list) *list { return l.sortedByName(*f, down) })
			if stage != nil && group.Name == f.Name {
				next(func(l *list) *list { return l.inOrder(*stage, down) })
			}
		} else if f != nil && len(f.Enum) > 0 {
			next(func(l *list) *list { return l.inOrder(*f, down) })
		} else if f != nil {
			next(func(l *list) *list { return l.sorted(parts[i], "<nil>") })
		}
	}
	return l
}

// has finds a part of a text, or of the name of a linked record.
func (l *list) has(f Field, text string) *list {
	if !l.h.a.unicode || !l.plain(f) || strings.ContainsRune(text, 0) || f.Any {
		return nil
	}
	c, col := l.with(), "t."+q(f.Name)
	switch f.kind() {
	case "text":
		// A moment is searched as it is shown.
		c.add(partOf(lowered(col), text, c.bind) + " AND " + col + ` !~ '^\d{4}-\d\d-\d\dT'`)
		if l.moments(f) {
			return nil
		}
	case "link":
		c = l.sortedByName(f, false)
		if c == nil {
			return nil
		}
		name := strings.TrimSuffix(strings.TrimSuffix(c.order[0], " NULLS FIRST"), ` COLLATE "C"`)
		c.order = c.order[1:]
		c.add(col + " IS NOT NULL AND " + partOf(name, text, c.bind))
	default:
		return nil
	}
	return c
}

// moments tells whether a text field holds points in time.
func (l *list) moments(f Field) bool {
	c := l.with()
	c.add("t." + q(f.Name) + ` ~ '^\d{4}-\d\d-\d\dT'`)
	return c.answer("count(*)>0") == "true"
}

// whenNeeded reads the records of a list where a template walks over it. Until
// then, a chain such as scope, orderBy and window is still one question.
func whenNeeded(t *template.Template) {
	for _, part := range t.Templates() {
		if part.Tree != nil && part.Tree.Root != nil {
			needed(part.Tree.Root)
		}
	}
}
func call(name string) *syntax.CommandNode {
	return &syntax.CommandNode{NodeType: syntax.NodeCommand, Args: []syntax.Node{syntax.NewIdentifier(name)}}
}

// neededArgs are the functions of the language that look into a list.
var neededArgs = map[string]string{"and": "forced", "or": "forced", "not": "anyOf", "index": "forced", "slice": "forced"}

func needed(n syntax.Node) {
	pipe := func(p *syntax.PipeNode, last string) {
		if p == nil {
			return
		}
		needed(p)
		if last != "" && couldList(p) {
			p.Cmds = append(p.Cmds, call(last))
		}
	}
	list := func(l *syntax.ListNode) {
		if l != nil {
			needed(l)
		}
	}
	switch n := n.(type) {
	case *syntax.ListNode:
		for _, x := range n.Nodes {
			needed(x)
		}
	case *syntax.ActionNode:
		pipe(n.Pipe, "")
	case *syntax.TemplateNode:
		pipe(n.Pipe, "")
	case *syntax.IfNode:
		pipe(n.Pipe, "anyOf")
		list(n.List)
		list(n.ElseList)
	case *syntax.WithNode:
		pipe(n.Pipe, "forced")
		list(n.List)
		list(n.ElseList)
	case *syntax.RangeNode:
		pipe(n.Pipe, "forced")
		list(n.List)
		list(n.ElseList)
	case *syntax.PipeNode:
		for _, c := range n.Cmds {
			name, ok := c.Args[0].(*syntax.IdentifierNode)
			for i, x := range c.Args {
				if chain, inner := x.(*syntax.ChainNode); inner {
					// The parentheses of (index $rows 0).name.
					needed(chain.Node)
				} else if p, inner := x.(*syntax.PipeNode); inner {
					needed(p)
				}
				if ok && i > 0 && neededArgs[name.Ident] != "" && couldBeList(x) {
					c.Args[i] = &syntax.PipeNode{NodeType: syntax.NodePipe, Cmds: []*syntax.CommandNode{{NodeType: syntax.NodeCommand, Args: []syntax.Node{x}}, call(neededArgs[name.Ident])}}
				}
			}
		}
	}
}

// couldList leaves out the pipelines that clearly give something else.
func couldList(p *syntax.PipeNode) bool {
	last := p.Cmds[len(p.Cmds)-1]
	if name, ok := last.Args[0].(*syntax.IdentifierNode); ok {
		return !slices.Contains([]string{"eq", "ne", "lt", "gt", "le", "ge", "not", "len", "may", "and", "or", "query", "words"}, name.Ident)
	}
	return couldBeList(last.Args[0])
}
func couldBeList(n syntax.Node) bool {
	switch n := n.(type) {
	case *syntax.VariableNode, *syntax.FieldNode, *syntax.ChainNode, *syntax.DotNode, *syntax.IdentifierNode:
		return true
	case *syntax.PipeNode:
		return couldList(n)
	}
	return false
}

// forced turns a list into its records and leaves any other value alone.
func forced(value reflect.Value) reflect.Value {
	x := value
	if x.IsValid() && x.Kind() == reflect.Interface {
		x = x.Elem()
	}
	if x.IsValid() && x.Type() == lazyType {
		return reflect.ValueOf(x.Interface().(*list).all())
	}
	return value
}

var lazyType, rowsType, anyType = reflect.TypeFor[*list](), reflect.TypeFor[[]Row](), reflect.TypeFor[any]()

// takeLists lets a function that wants rows also take a list.
func takeLists(funcs template.FuncMap) {
	for name, f := range funcs {
		t := reflect.TypeOf(f)
		in, changed := make([]reflect.Type, t.NumIn()), false
		for i := range in {
			if in[i] = t.In(i); in[i] == rowsType {
				in[i], changed = anyType, true
			} else if in[i] == reflect.SliceOf(rowsType) {
				in[i], changed = reflect.SliceOf(anyType), true
			}
		}
		if !changed {
			continue
		}
		var out []reflect.Type
		for i := range t.NumOut() {
			out = append(out, t.Out(i))
		}
		real := reflect.ValueOf(f)
		funcs[name] = reflect.MakeFunc(reflect.FuncOf(in, out, t.IsVariadic()), func(args []reflect.Value) []reflect.Value {
			for i := range args {
				if in[i] == t.In(i) {
					continue
				}
				if t.In(i) == rowsType {
					args[i] = reflect.ValueOf(rowsOf(args[i].Interface()))
					continue
				}
				many := make([][]Row, args[i].Len())
				for j := range many {
					many[j] = rowsOf(args[i].Index(j).Interface())
				}
				args[i] = reflect.ValueOf(many)
			}
			if t.IsVariadic() {
				return real.CallSlice(args)
			}
			return real.Call(args)
		}).Interface()
	}
}

// length is len for both kinds of lists.

// anyOf tells an if whether a list has a record, without reading it.
func anyOf(value reflect.Value) reflect.Value {
	x := value
	if x.IsValid() && x.Kind() == reflect.Interface {
		x = x.Elem()
	}
	if x.IsValid() && x.Type() == lazyType {
		l := x.Interface().(*list)
		if l.read {
			return reflect.ValueOf(l.rows)
		}
		return reflect.ValueOf(l.answer("true", l.from()+" LIMIT 1") != "")
	}
	return value
}

// top gives the first records in the order of a list.
func top(n int, rows any) ([]Row, error) {
	switch rows := rows.(type) {
	case *list:
		if !rows.read && n > 0 {
			return rows.some(n, 0), nil
		}
		return firstOf(rows.all(), n), nil
	case []Row:
		return firstOf(rows, n), nil
	case nil:
		return nil, nil
	}
	return nil, fmt.Errorf("top of type %T", rows)
}
func firstOf(rows []Row, n int) []Row { return rows[:max(0, min(n, len(rows)))] }

// subtotals adds up fields for each value of another. PostgreSQL does so for a
// long list.
func (v *view) subtotals(rows any, key string, values ...string) ([]Row, error) {
	l, ok := rows.(*list)
	if !ok {
		list, _ := rows.([]Row)
		return subtotals(list, key, values...), nil
	}
	by := l.r.field(key)
	able := !l.read && by != nil && l.plain(*by)
	fields, sums := "", ""
	for i, name := range values {
		f := l.r.field(name)
		if able = able && numeric(f) && l.plain(*f); able {
			fields += fmt.Sprintf(",t.%s AS s%d", q(f.Name), i)
			sums += fmt.Sprintf(",coalesce(sum(s%d),0)", i)
		}
	}
	if !able {
		return subtotals(l.all(), key, values...), nil
	}
	// The groups come in the order in which the list first has them.
	order := strings.Join(append(slices.Clone(l.order), l.h.id()), ",")
	var out []Row
	l.h.ask("SELECT json_build_array(k"+sums+")::text AS body FROM (SELECT t."+q(by.Name)+" AS k"+fields+",row_number() OVER (ORDER BY "+order+") AS at"+l.from()+") y GROUP BY k ORDER BY min(at)", l.args, func(raw []byte) error {
		var got []any
		if e := json.Unmarshal(raw, &got); e != nil {
			return e
		}
		row := Row{key: got[0]}
		for i, name := range values {
			row[name] = got[i+1]
		}
		out = append(out, row)
		return nil
	})
	return out, nil
}
func length(value any) (int, error) {
	if l, ok := value.(*list); ok {
		return l.count(), nil
	}
	x := reflect.ValueOf(value)
	switch x.Kind() {
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return x.Len(), nil
	}
	return 0, fmt.Errorf("len of type %T", value)
}

// rowOf finds which list a prepared row comes from, by its number.
func (v *view) rowOf(x Row) *Resource {
	for i := range v.a.model {
		if r := &v.a.model[i]; x[r.prefix()+"_id"] != nil {
			return r
		}
	}
	return nil
}
