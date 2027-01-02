package binnenkern

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html/template"
	"maps"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Each render gets its own projections. No global template state or app hooks.
type view struct {
	// trouble is set on the page about a dead end.
	trouble *trouble
	visit   *visit
	door    *doorSaid
	box     Row
	// fields remembers what field found, because totals ask for every row.
	fields      map[string]Field
	a           *Engine
	path        string
	args        url.Values
	cache       map[string][]Row
	lists       map[string]*list
	outward     bool // what is found goes to a model, so private fields do not count
	byReference map[reference][]Row
	// chosenZone is the time zone somebody looks at the calendar from.
	chosenZone string
	// base is where the application is opened.
	base string
	// arranges tells that this page has parts that the reader can arrange.
	arranges bool
}
type reference struct {
	key string
	id  int
}

func (v *view) rows(route string) []Row {
	if rows, ok := v.cache[route]; ok {
		return rows
	}
	r := v.a.resource(route)
	if r == nil {
		return nil
	}
	var rows []Row
	for _, x := range v.a.state.all(route) {
		rows = append(rows, v.a.context(*r, x, 0))
	}
	v.cache[route] = rows
	return rows
}
func label(s string) string {
	if _, own := verbatim.Load(s); own {
		return s
	}
	if name := localeLabel(s); name != "" {
		return name
	}
	// A code such as EUR stays as it is.
	if s == strings.ToUpper(s) {
		return s
	}
	// Words with spaces are written for people already, such as When I choose.
	words := strings.Contains(s, " ")
	var b strings.Builder
	for i, c := range s {
		if words && i > 0 {
			b.WriteString(s[i:])
			break
		}
		if i == 0 {
			c = unicode.ToUpper(c)
		} else if c == '_' {
			c = ' '
		} else if unicode.IsUpper(c) {
			b.WriteByte(' ')
			c = unicode.ToLower(c)
		}
		b.WriteRune(c)
	}
	return b.String()
}

// tidy removes the rounding noise of adding decimals, so that a template can
// tell whether two amounts are equal.
func tidy(n float64) float64 { return math.Round(n*1e6)/1e6 + 0 }

// reach reads a field of a row, or of a record it links to.
func reach(key string) func(Row) any {
	link, remote, linked := strings.Cut(key, ".")
	return func(x Row) any {
		if !linked {
			return x[key]
		}
		target, _ := x.Links()[link].(Row)
		return target[remote]
	}
}

// orderBy sorts numbers by value and everything else as text. A key such as
// "jln_jrn_fk.jrn_date" sorts by a field of the linked record.
func orderBy(rows []Row, key string) []Row {
	// A leading minus puts the highest value first.
	key, down := strings.CutPrefix(key, "-")
	value := reach(key)
	out := slices.Clone(rows)
	slices.SortStableFunc(out, func(x, y Row) int {
		a, b := value(x), value(y)
		if down {
			a, b = b, a
		}
		n, first := a.(float64)
		m, second := b.(float64)
		if first && second {
			return cmp.Compare(n, m)
		}
		return cmp.Compare(plain(a), plain(b))
	})
	return out
}

// holds tests one stored value. It agrees with filterRows.
func (c Condition) holds(v any) bool {
	if c.Op == "missing" || c.Op == "present" {
		return (v == nil) == (c.Op == "missing")
	}
	if v == nil {
		return c.Op == "not"
	}
	found := slices.ContainsFunc(c.Values, func(y string) bool {
		n, number := v.(float64)
		order := 0
		if number {
			m, e := strconv.ParseFloat(y, 64)
			if e != nil {
				return false
			}
			order = cmp.Compare(n, m)
		} else {
			order = cmp.Compare(fmt.Sprint(v), y)
		}
		switch c.Op {
		case "gt":
			return order > 0
		case "lt":
			return order < 0
		case "gte":
			return order >= 0
		case "lte":
			return order <= 0
		}
		return order == 0
	})
	return found != (c.Op == "not")
}
func filterRows(rows []Row, key, op string, args ...any) []Row {
	var out []Row
	value := reach(key)
	for _, r := range rows {
		v := value(r)
		if op == "missing" || op == "present" {
			if (v == nil) == (op == "missing") {
				out = append(out, r)
			}
			continue
		}
		x := fmt.Sprint(v)
		ok := false
		for _, arg := range args {
			y := fmt.Sprint(arg)
			comparison := cmp.Compare(x, y)
			if n, number := v.(float64); number {
				m, e := strconv.ParseFloat(y, 64)
				if e != nil {
					continue
				}
				comparison = cmp.Compare(n, m)
			}
			if v == nil && op != "eq" && op != "not" {
				continue
			}
			switch op {
			case "eq", "not":
				ok = comparison == 0
			case "gt":
				ok = comparison > 0
			case "lt":
				ok = comparison < 0
			case "gte":
				ok = comparison >= 0
			case "lte":
				ok = comparison <= 0
			}
			if ok {
				break
			}
		}
		if ok != (op == "not") {
			out = append(out, r)
		}
	}
	return out
}

// scope applies a view. One that does not tell the caller the truth gives nothing.
func (v *view) scope(rows []Row, route, name string) []Row {
	if !v.a.tells(route, name) {
		return nil
	}
	return v.holding(rows, route, name)
}

// holding applies the rules of a view for the server itself, which has to know
// whether an action fits.
func (v *view) holding(rows []Row, route, name string) []Row {
	for _, rule := range v.a.config.Views[route][name] {
		rows = v.scopeRule(rows, rule)
	}
	return rows
}
func (v *view) scopeRule(rows []Row, rule Condition) []Row {
	if rule.Op == "missing" {
		return filterRows(rows, rule.Field, "eq", nil)
	}
	args := []any{}
	for _, s := range rule.Values {
		args = append(args, v.a.resolveDay(s))
	}
	return filterRows(rows, rule.Field, rule.Op, args...)
}
func matches(r Row, q string) bool {
	for _, value := range r {
		if linked, ok := value.(*follow); ok {
			value = linked.get()
		}
		if nested, ok := value.(Row); ok {
			if matches(nested, q) {
				return true
			}
		} else if value != nil && strings.Contains(strings.ToLower(fmt.Sprint(value)), q) {
			return true
		}
	}
	return false
}
func (v *view) search(rows []Row) []Row {
	q := strings.ToLower(strings.TrimSpace(v.args.Get("q")))
	if q == "" {
		return rows
	}
	var found []Row
	var r *Resource
	if len(rows) > 0 {
		r = v.rowOf(rows[0])
	}
	for _, x := range rows {
		if r != nil {
			if v.a.mentions(r, v.a.state.find(r.Route, num(x[r.prefix()+"_id"])), q, 0, v.outward) {
				found = append(found, x)
			}
		} else if matches(x, q) {
			found = append(found, x)
		}
	}
	return found
}

// selected returns the records that match the address of a list, in its order.
func (v *view) selected(r *Resource) ([]Row, error) {
	if !v.a.tells(r.Route, v.args.Get("scope")) {
		return nil, errUntold
	}
	rows := v.scope(v.search(v.rows(r.Route)), r.Route, v.args.Get("scope"))
	rows, e := v.narrow(r, rows)
	if e != nil {
		return nil, e
	}
	for _, f := range r.Fields {
		if val := v.args.Get(f.Name); val != "" {
			if val == "missing" && f.Optional {
				rows = filterRows(rows, f.Name, "eq", nil)
			} else if f.Many != "" {
				rows = holdsSeveral(rows, f.Name, "eq", []string{val})
			} else {
				rows = filterRows(rows, f.Name, "eq", val)
			}
		}
	}
	if key := v.args.Get("dateField"); key != "" && v.a.dateField(r, key) {
		rows = v.a.periodRows(rows, key, v.args.Get("period"))
	}
	if key := v.args.Get("fromToday"); r.field(key) != nil {
		rows = filterRows(rows, key, "gte", v.a.day(0))
	}
	orders := v.orders(r)
	group, stage := v.groupField(r), v.stageOf(r)
	for i := len(orders) - 1; i >= 0; i-- {
		order := orders[i]
		key := strings.TrimPrefix(order, "-")
		if home := r.homeOf(key); home != key && r.field(home) != nil {
			order, key = strings.TrimSuffix(order, key)+home, home
		}
		if f := r.field(key); f != nil {
			rows = slices.Clone(rows)
			// A linked record sorts by the name people see.
			if f.Ref != "" {
				// Records with the same name stay apart in groups.
				if group != nil && group.Name == key {
					sort.SliceStable(rows, func(i, j int) bool {
						if order != key {
							i, j = j, i
						}
						x, _ := rows[i][key].(float64)
						y, _ := rows[j][key].(float64)
						return x < y
					})
				}
				names := map[string]string{}
				for _, x := range rows {
					names[fmt.Sprint(x[key])] = strings.ToLower(v.cell(*f, x))
				}
				sort.SliceStable(rows, func(i, j int) bool {
					if order != key {
						i, j = j, i
					}
					return names[fmt.Sprint(rows[i][key])] < names[fmt.Sprint(rows[j][key])]
				})
				// The steps of a team come in the order of the work.
				if stage != nil && group.Name == key {
					sort.SliceStable(rows, func(i, j int) bool {
						if order != key {
							i, j = j, i
						}
						return stage.rank(rows[i][stage.Name]) < stage.rank(rows[j][stage.Name])
					})
				}
				continue
			}
			sort.SliceStable(rows, func(i, j int) bool {
				if order != key {
					i, j = j, i
				}
				x, y := rows[i][key], rows[j][key]
				if len(f.Enum) > 0 {
					return f.rank(x) < f.rank(y)
				}
				if n, ok := x.(float64); ok {
					if m, ok := y.(float64); ok {
						return n < m
					}
				}
				return fmt.Sprint(x) < fmt.Sprint(y)
			})
		}
	}
	return rows, nil
}

// closedThrough gives a page the last closed day of a lock, or nothing.
func (v *view) closedThrough(name string) (string, error) {
	a := v.a
	if a.root != nil {
		a = a.root
	}
	l, ok := a.config.Locks[name]
	if !ok {
		return "", fmt.Errorf("unknown lock %s", name)
	}
	return a.closedThrough(&a.state, l, 0), nil
}
func (v *view) field(name string) Field {
	if f, ok := v.fields[name]; ok {
		return f
	}
	if v.fields == nil {
		v.fields = map[string]Field{}
	}
	for _, r := range v.a.model {
		if f := r.field(name); f != nil {
			v.fields[name] = v.a.localized(*f)
			break
		}
	}
	return v.fields[name]
}
func (v *view) probability(key string, val any) int {
	f := v.field(key)
	i := slices.Index(f.Enum, fmt.Sprint(val))
	if i < 0 || i >= len(f.Probabilities) {
		return 0
	}
	return f.Probabilities[i]
}
func (v *view) total(rows []Row, key string, prob ...string) float64 {
	if unit := v.field(key).Unit; isMoney(unit) {
		c := Collection{Sum: key}
		if len(prob) > 0 {
			c.Weight = prob[0]
		}
		b := bucket{}
		for _, x := range rows {
			b.add(v, c, x)
		}
		b.finalizeMoney(false, unit)
		if c.Weight != "" {
			return b.Weighted
		}
		return b.Total
	}
	var total float64
	for _, x := range rows {
		n, _ := x[key].(float64)
		if len(prob) > 0 {
			n *= float64(v.probability(prob[0], x[prob[0]])) / 100
		}
		total += n
	}
	return total
}
func (v *view) url(pairs ...string) string {
	q := url.Values{}
	for k, x := range v.args {
		q[k] = x
	}
	q.Del("page")
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] == "scope" && pairs[i+1] != q.Get("scope") {
			q.Del("fromToday")
			q.Del("dateField")
			q.Del("period")
		}
		if pairs[i+1] == "" {
			q.Del(pairs[i])
		} else {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	return v.path + "?" + q.Encode()
}

// folds tells whether a row of a list is open, and gives the address that
// opens or closes it. The address keeps which rows are open, so a page that is
// sent on or drawn again shows the same.
func (v *view) folds(name string, id any) Row {
	key, open := plain(id), strings.Split(v.args.Get(name), ",")
	i := slices.Index(open, key)
	if i >= 0 {
		open = slices.Delete(open, i, i+1)
	} else {
		open = append(open, key)
	}
	open = slices.DeleteFunc(open, func(x string) bool { return parseID(x) < 1 })
	if len(open) > 300 {
		open = open[len(open)-300:]
	}
	q := maps.Clone(v.args)
	if q == nil {
		q = url.Values{}
	}
	if q.Del(name); len(open) > 0 {
		q.Set(name, strings.Join(open, ","))
	}
	return Row{"open": i >= 0, "url": v.path + "?" + q.Encode()}
}
func (v *view) window(rows []Row, size int) ([]Row, string, string) {
	start, prev, next := v.pageAt(len(rows), size)
	return rows[start:min(start+size, len(rows))], prev, next
}

// pageAt finds where the page of the address starts, and its neighbors.
func (v *view) pageAt(count, size int) (start int, prev, next string) {
	n := min(max(1, parseID(v.args.Get("page"))), max(1, (count+size-1)/size))
	start = (n - 1) * size
	if n > 1 {
		prev = v.url("page", strconv.Itoa(n-1))
	}
	if start+size < count {
		next = v.url("page", strconv.Itoa(n+1))
	}
	return start, prev, next
}

// newestLinks is how many records of a list an activity feed looks at.
const newestLinks = 200

// newestOf gives the records that link to another, and only the newest ones
// when a long list has many.
func (a *Engine) newestOf(r *Resource, f Field, id any) []Row {
	if h := a.state.distant(r.Route); h != nil && !h.few(f.Key, id) {
		if test, arg, ok := sameSQL(f, "t."+q(f.Name), id, "$1"); ok {
			return h.read(test+" ORDER BY "+h.id()+" DESC LIMIT "+strconv.Itoa(newestLinks), arg)
		}
	}
	return a.state.where(r.Route, f.Key, id)
}
func (v *view) functions(ctx Row) template.FuncMap {
	// The navigation, the list and the chat itself all ask for the rooms.
	rooms := sync.OnceValue(v.a.rooms)
	return template.FuncMap{
		"float":    func(n any) (float64, error) { return strconv.ParseFloat(fmt.Sprint(n), 64) },
		"decimal":  func(n json.Number) (float64, error) { return n.Float64() },
		"commands": v.commands, "related": v.related, "alike": v.alike, "alikeBy": v.a.alikeBy, "lines": v.lines, "editable": v.editable, "fixed": v.fixed, "lineName": lineName, "offers": v.offers, "lineReference": v.lineReference, "running": running, "exact": v.exact, "inputAmount": inputAmount, "lineRoutes": v.a.linesOf, "lineParent": func(route string) string { return v.a.config.Lines[route].Parent },
		"position": func(i int) int { return i + 1 },
		"latest":   v.latest,
		"sourceOf": v.sourceLinks,
		// These are for the pages that the framework draws itself.
		"drawnLists": v.drawnLists, "drawnColumns": v.drawnColumns, "drawnPicker": v.drawnPicker, "drawnAttached": v.drawnAttached, "drawnFields": v.drawnFields, "drawnForm": v.drawnForm, "connected": v.connected, "numeric": func(f Field) bool { return numeric(&f) },
		"spares": func(n, from int) []int {
			out := make([]int, max(0, min(n, 20)))
			for i := range out {
				out[i] = from + i
			}
			return out
		}, "human": func(s string) string { return v.a.word(strings.ReplaceAll(s, "_", " ")) },
		"recordTitle": func(route string, id any) string {
			r := v.a.resource(route)
			if x := v.a.state.find(route, idIn(id)); r != nil && x != nil {
				return v.a.readTitle(*r, x)
			}
			return ""
		},
		"party":       v.party,
		"formParts":   v.formParts,
		"placedParts": v.placedParts,
		"chosen":      v.severalChosen,
		"several":     v.severalOf,
		"states":      v.states,
		"twins":       v.twins, "duplicates": v.duplicates, "merging": v.merging, "undoable": v.joined, "couponWorks": v.couponWorks, "bundled": v.bundled, "nextSteps": v.nextSteps, "unmerging": v.unmerging, "moving": v.moving, "mayMove": func(route string) bool { return v.a.mayMove(route, v.a.policy == nil) }, "mayMerge": func(route string) bool { return v.a.mayMerge(route, v.a.policy == nil) },
		"relations":     v.relations,
		"relationWords": v.relationWords,
		"relatable":     v.relatable,
		"branches":      v.branches,
		"ancestors":     v.ancestors,
		"round":         v.round,
		"roundNow":      v.roundNow,
		"keys":          v.keys, "puts": v.puts,
		"severalOptions": v.severalOptions,
		"laidOut":        v.laidOut,
		"recordParts":    v.recordParts, "menuLists": v.menuLists, "linkedHere": v.linkedHere, "ownLists": v.a.ownLists, "languageTexts": v.languageTexts, "ownVersions": v.a.ownVersions, "addOns": v.a.addons, "addOnsOfOthers": v.a.fromOthers,
		"designOf": func(route string) (Row, error) { return v.designRow(route) },
		"layoutOf": func(route string) Row { return v.a.layoutRow(route, v.args.Get("_layout")) },
		// code starts the number that people see, and prefix the names of fields.
		"code": func(route string) string {
			if r := v.a.resource(route); r != nil {
				return r.code()
			}
			return ""
		},
		"problem": v.problem,
		"groups":  v.groupsOf, "groupBy": v.groupBy, "sorting": v.sorting,
		"sortedBy": func(name string) Row { return v.sortedBy(fmt.Sprint(ctx["route"]), name) },
		"may":      v.a.may,
		"discussion": func(route string, id any) Row {
			size := parseID(v.args.Get("messages"))
			if one := parseID(v.args.Get("message")); one > 0 {
				size = max(size, messagePage, v.a.reach(route, idIn(id), one))
			}
			return v.a.discussion(route, idIn(id), size)
		},
		"written":    func(route string, id any) Row { return v.a.writtenText(route, idIn(id), 0) },
		"textHTML":   textHTMLOf,
		"sketch":     func(route string, id any) template.HTML { return v.a.sketch(route, idIn(id)) },
		"drawing":    func(route string, id any) Row { return v.a.drawing(route, idIn(id), "") },
		"fitting":    v.fitting,
		"inMessages": func(q string) []Row { return v.a.inMessages(q, 50) },
		"inTexts":    func(q string) []Row { return v.a.inTexts(q, 50) },
		"textWords":  func(route string, id, which any) string { return v.a.textWords(route, idIn(id), which) },
		"compared": func(route string, id, which any, with ...any) Row {
			if len(with) > 0 {
				return Row{"items": v.a.compared(route, idIn(id), which, with[0])}
			}
			return Row{"items": v.a.compared(route, idIn(id), which, 0)}
		},
		"fills":        v.a.fills,
		"comments":     func(route string, id any) []Row { return v.a.comments(route, idIn(id)) },
		"edition":      func(route string, id, which any) Row { return v.a.writtenText(route, idIn(id), which) },
		"editions":     func(route string, id any) []Row { return v.a.editionsOf(route, idIn(id)) },
		"attachments":  func(route string, id any) Row { return v.a.attachments(route, idIn(id)) },
		"emails":       func(route string, id any) Row { return v.a.emails(route, idIn(id)) },
		"assistant":    func() Row { return v.a.assistant() },
		"hasAssistant": func() bool { return v.a.asks() || v.a.connects() },
		"screenAt":     func(at string) Row { return v.a.placeOf(at) },
		"assisted":     func(id any) Row { return v.a.assisted(idIn(id)) },
		"cardOf":       v.a.namedRecord,
		"recordings":   func(about ...any) []Row { return v.a.recordingsOf(about) },
		"recording":    func(id any) Row { return v.a.recordingOf(id) },
		"callOn":       func(about any) Row { return v.a.callOn(splitRecord(v.a.recordLink(about))) },
		"callsNow":     v.a.callsNow,
		"mailboxes":    func() []Row { return v.a.mailboxes() },
		"mailSignIn":   func(id any) Row { return v.mailSignIn(idIn(id)) },
		"mailApps":     v.mailApps,
		"contacted":    func(route string, id any) Row { return v.a.contacted(route, idIn(id)) },
		"draft":        func(box any, to string) Row { return v.a.draft(idIn(box), to) },
		"inBoxes":      func(box any, scope string) Row { return v.inBoxes(idIn(box), scope) },
		"around":       func(box any, scope string, id any) Row { return v.a.around(idIn(box), scope, idIn(id)) },
		"glance":       func(id any) Row { return v.a.glance(idIn(id)) },
		"inMails":      func(q string) []Row { return v.a.inMails(q, 50) },
		"conversation": func(id any) Row { return v.a.conversation(idIn(id)) },
		"mails":        func(route string) bool { return v.a.mayMail(route) },
		"writes":       func(route string, id any) bool { return v.a.goesOut(route, idIn(id)) },
		"compose": func(about, template string) Row {
			route, id := splitRecord(v.a.recordLink(about))
			return v.a.composeOver(route, id, parseID(template), v.args.Get("period"))
		},
		"pinned":    func(route string, id any) []Row { return v.a.pinned(route, idIn(id)) },
		"answersTo": func(id any) Row { return v.a.answersTo(idIn(id)) },
		"rooms":     rooms, "unread": func() Row { return unread(rooms()) },
		"room": func(route string, id any) Row { return v.a.room(route, idIn(id)) },
		// highlights are the state, the amount and the date of a record.
		"highlights": func(route string, id any) []Row {
			r, x := v.a.resource(route), v.a.state.find(route, idIn(id))
			if r == nil || x == nil {
				return nil
			}
			return v.a.highlights(*r, x)
		},
		"timeline": v.a.laidOut,
		"clocks":   v.a.clocksOf,
		// exploded lists everything a structure is made of. usedIn turns it
		// around. proposals and workload plan supplies and stations.
		"exploded": func(name string, id any, quantity ...any) (Row, error) {
			n := 0.0
			if len(quantity) == 1 {
				// Somebody can type anything into an address.
				if n = quantityOf(quantity[0]); n > 1e9 || math.IsNaN(n) {
					n = 0
				}
			}
			return v.a.exploded(name, int(quantityOf(id)), n)
		},
		"usedIn": func(name string, id any) ([]Row, error) { return v.a.usedIn(name, int(quantityOf(id))) },
		"numbersFor": func(name string, item, place any, with, way string, quantity any) (Row, error) {
			return v.a.numbersFor(name, int(quantityOf(item)), int(quantityOf(place)), with, way, "", quantityOf(quantity))
		},
		"findCode": func(code string) []Row { return v.a.scanned(code) },
		"iff": func(test, yes, no any) any {
			if ok, _ := template.IsTrue(test); ok {
				return yes
			}
			return no
		},
		"barcode":       func(v any) template.HTML { return barcode(plain(v)) },
		"numberTrail":   func(name string, id any) (Row, error) { return v.a.numberTrail(name, int(quantityOf(id))) },
		"numberReach":   func(name, by string, id any) (Row, error) { return v.a.numberReach(name, by, int(quantityOf(id))) },
		"beyond":        beyond,
		"naming":        naming,
		"numberHolders": func(name string, rows []Row, field string) (Row, error) { return v.a.numberHolders(name, rows, field) },
		"numberHistory": func(name string, id any) (Row, error) { return v.a.numberHistory(name, int(quantityOf(id))) },
		"proposals":     v.a.proposals, "workload": v.a.workload,
		"load":         v.a.load,
		"combinations": func(route string, id any) (*combinationGrid, error) { return v.a.combinations(route, num(id)) },
		"week":         v.weekPage,
		"roster":       v.a.roster,
		"proofMissing": v.proofMissing,
		"doors":        v.doors,
		"extras":       v.a.extraList,
		"tryExtras":    func(route string) (Row, error) { return v.a.extraTrial(route, v.args.Get) },
		"businessZone": func() string { return v.a.location().String() },
		"schedules":    func() []Row { return v.a.schedules() },
		"automations":  func() []Row { return v.a.automations() },
		// supportAccess is what support asked for, and supportSeen what it saw.
		"supportAccess": v.a.supportAccess, "supportSeen": v.a.supportSeen,
		"saveRules": func() []Row { return v.a.saveRules() },
		"saveRule": func(id any) (Row, error) {
			return v.a.saveRule(idIn(id), v.args.Get("_rule"), v.args.Get("of"))
		},
		// buttons are the automations that somebody can start on a record.
		"buttons":  func(route string, id any) []Row { return v.a.buttons(route, idIn(id)) },
		"paused":   func(route string, id any) []Row { return v.a.pausedFor(route, idIn(id)) },
		"services": func() []Row { return v.a.services() },
		"mailing":  v.mailingRow,
		// automation has one rule for a form, or the draft on the page.
		"automation": func(id any) (Row, error) {
			return v.a.automation(idIn(id), v.args.Get("_rule"), v.args.Get("of"))
		},
		"automationRuns": func(id any) []Row { return v.a.automationRuns(idIn(id), v.args.Get("status"), 50) },
		"upcoming":       func(name string, id any, n int) []string { return v.a.upcoming(name, idIn(id), n) },
		"letters": func(route, rows, template string) Row {
			ids := []int{}
			for part := range strings.SplitSeq(rows, ",") {
				ids = append(ids, parseID(part))
			}
			return v.a.lettersOver(route, ids, parseID(template), v.args.Get("period"))
		},
		"sentMails": func(list string) Row { return v.a.sentMails(list) },
		"mailWords": func() []Row { return v.a.mailWords() },
		// number is what people call a record by, such as INV-9.
		"number": func(route string, id any) string {
			if r := v.a.resource(route); r != nil {
				return numberOf(r, idIn(id))
			}
			return ""
		},
		// linked names the record that a link to any record points at. It is
		// empty when the caller can't read that record.
		"linked": func(link any) Row {
			route, id := splitRecord(link)
			if !v.a.reads(route, id) {
				return nil
			}
			r := v.a.resource(route)
			return Row{"route": route, "id": id, "number": numberOf(r, id), "title": v.a.readTitle(*r, v.a.state.find(route, id)), "href": v.a.recordPath(route, id)}
		},
		// keptBack tells whether the reader still owes an own judgement first.
		"keptBack":    func(route string, id any) bool { return len(v.a.keptBack(route, idIn(id))) > 0 },
		"mentionedIn": func(route string, id any) []Row { return v.a.mentionedIn(route, idIn(id)) },
		"inbox":       v.inbox, "figures": v.a.figures, "tally": v.a.tally, "tallied": v.a.tallied,
		"columns": v.columns, "listFields": v.listFields, "activeFilters": v.activeFilters, "keep": v.keep, "cell": func(field Field, row Row) string { return v.cell(field, row) },
		"subtotals": v.subtotals, "top": top, "daysSince": func(date any, on ...any) int {
			n, _ := v.a.daysSince(date)
			if len(on) == 1 {
				m, _ := v.a.daysSince(on[0])
				return n - m
			}
			return n
		},
		// calendar lays out a day, a week, a month or a list of meetings.
		"calendar":          v.calendar,
		"meeting":           v.meeting,
		"new_meeting":       v.newMeeting,
		"meetings_of":       v.meetingsOf,
		"agenda":            v.agenda,
		"outside_calendars": func() (Row, error) { return v.a.outsideCalendars() },
		"daily_rates":       func() (Row, error) { return v.a.showDailyRates() },
		"feed":              func() (Row, error) { return v.a.feed("look") },
		"languages":         v.languagesHere,
		"zones":             func(on string) []zoneChoice { return commonZones(on, v.a.location().String()) },
		"booking":           v.bookingPath,
		"form_path":         v.formPath,
		"form_link":         v.formLink,
		"form_fault":        v.formFault,
		"answer_page":       v.answerPage,
		"away": func(route, month string, people ...[]Row) (Row, error) {
			if len(people) > 0 {
				return v.a.away(route, month, slices.Concat([]Row{}, people[0]))
			}
			return v.a.away(route, month, nil)
		},
		"deciders":  v.deciders,
		"analysis":  func(name string) (Row, error) { return v.a.analysis(name, v.args, v.a.policy == nil) },
		"goals":     func(name string) (Row, error) { return v.a.goalsAt(name, v.args, v.a.policy == nil) },
		"outlook":   func(name string) (Row, error) { return v.a.outlook(name, v.args, v.a.policy == nil) },
		"envelopes": func(name string, ids ...any) ([]Row, error) { return v.a.envelopesOf(name, ids...) },
		"affects":   v.a.affects,
		"forecast":  func(name string) (Row, error) { return v.a.forecast(name, v.args, v.a.policy == nil) },
		"canFigure": func(name string) bool { return v.a.mayFigure(name, v.a.policy == nil) },
		"allowance": v.a.allowance, "openDays": v.a.openDays, "daysOff": v.a.daysOff,
		"tryRules": func(name string) (Row, error) { return v.a.ruleTrial(name, v.args.Get) },
		"below": func(reach string) []Row {
			var out []Row
			for _, x := range v.a.below(v.a.actor.User, reach) {
				if y := v.a.state.find(v.a.config.People.Resource, num(x["id"])); y != nil {
					out = append(out, v.a.context(*v.a.resource(v.a.config.People.Resource), y, 1))
				}
			}
			return out
		},
		"canState": func(name string) bool { return v.a.canState(name, v.a.policy == nil) },
		"statement": func(name string, id any, rest ...any) (Row, error) {
			// The period and how many of the newest documents to list.
			period, newest := v.args.Get("period"), 0
			for _, x := range rest {
				if text, ok := x.(string); ok {
					period = text
				} else {
					newest = parseID(fmt.Sprint(x))
				}
			}
			return v.a.statement(name, idIn(id), period, v.a.policy == nil, newest)
		}, "single": v.single, "printable": func(route string) bool { p, ok := v.a.config.Prints[route]; return ok && v.a.opens(p.page(route)) },
		"importable": v.importable, "suggestions": v.suggestions, "followed": v.followed, "steady": steadyText, "batches": v.batches, "edits": v.edits, "changes": v.changes, "runs": v.runs, "savedViews": v.savedViews, "ownReportPage": v.ownReportPage, "ownReports": v.a.ownReports, "ownBoards": v.a.ownBoards, "ownBoard": v.ownBoard, "arrangeHere": v.arrangeHere, "spans": func() [][2]string { return spans },
		// address leads to another path with what this address asks for, and with
		// what the pairs say.
		"address": func(path string, pairs ...string) string {
			q := maps.Clone(v.args)
			for i := 0; i+1 < len(pairs); i += 2 {
				q[pairs[i]] = []string{pairs[i+1]}
			}
			return address(path, q)
		},
		"presentation": v.a.presented,
		"canReport": func(name string) bool {
			_, ok := v.a.config.Reports[name]
			return ok && v.a.permits(name, false, v.a.policy == nil)
		},
		"available": func(name string, id any) bool {
			d, ok := v.a.config.Actions[name]
			return ok && v.a.unavailable(name, v.a.state.find(d.Resource, idIn(id)), v.a.policy == nil) == ""
		},
		// ready keeps the rows an action can run on with nothing left to choose.
		"ready": func(name string, rows []Row) []Row {
			d, ok := v.a.config.Actions[name]
			r := v.a.resource(d.Resource)
			if !ok || r == nil {
				return nil
			}
			var out []Row
			for _, row := range rows {
				x := v.a.state.find(r.Route, num(row[r.prefix()+"_id"]))
				if v.a.unavailable(name, x, v.a.policy == nil) == "" && v.a.alone(d, x) {
					out = append(out, row)
				}
			}
			return out
		},
		"enabled": func(name string) bool {
			f := v.a.feature(name)
			k, n, _ := strings.Cut(f.Target, ":")
			return f.Enabled && v.a.permits(n, k == "action", v.a.policy == nil)
		}, "goal": v.a.objective, "topics": v.a.topics, "quarter": v.a.quarter, "prior": v.a.prior, "yearBefore": v.a.yearBefore, "monthsOf": v.a.monthsOf, "arrange": v.arrange, "periods": v.a.periods, "periodName": v.a.periodName, "closedThrough": v.closedThrough, "periodSpan": func(period string) (Row, error) {
			from, until, ok := v.a.span(period)
			if !ok {
				return nil, fmt.Errorf("use a period such as 2026-11")
			}
			return Row{"from": from, "until": until}, nil
		}, "periodRows": v.periodOf, "groupTotals": func(rows []Row, group, key string) ([]Row, error) {
			if v.field(key).CurrencyField != "" {
				return nil, fmt.Errorf("use a grouped currency query")
			}
			return groupTotals(rows, group, key), nil
		},
		"percent": func(x, y float64) string {
			if y == 0 {
				return "—"
			}
			return v.a.readable(fmt.Sprintf("%.1f%%", 100*x/y), true)
		},
		"times": func(x, y float64) float64 { return tidy(x * y) },
		// rounded gives an amount the way a record would hold it.
		"nearest": func(n, step float64) float64 { return tidy(math.Round(n/max(step, 1e-6)) * max(step, 1e-6)) },
		"rounded": func(n float64, currency string) float64 { return Field{Unit: currency}.round(decimal(n)) },
		// whole leaves out the cents, for a table with many columns.
		"whole": func(n float64) string {
			return v.a.whole(n)
		},
		// ratio is zero when there is nothing to divide by, as in a formula.
		"ratio": func(x, y float64) float64 {
			if y == 0 {
				return 0
			}
			return tidy(x / y)
		},
		"difference": func(x, y any) float64 { return tidy(quantityOf(x) - quantityOf(y)) },
		// up gives the next whole number, such as the boxes that hold it all.
		"up":    func(x float64) float64 { return math.Ceil(tidy(x)) },
		"lower": func(s string) string { return strings.ToLower(s) },
		// sentence and lowerFirst change the first letter only, and leave words
		// such as VAT alone.
		"sentence": func(s string) string {
			first, size := utf8.DecodeRuneInString(s)
			if size == 0 {
				return s
			}
			return string(unicode.ToUpper(first)) + s[size:]
		},
		"lowerFirst": lowerFirst,
		// average leaves out the records without a value. It is nothing when
		// none has one.
		"average": func(rows []Row, key string) any {
			value, sum, n := reach(key), 0.0, 0
			for _, x := range rows {
				if v, ok := value(x).(float64); ok {
					sum, n = sum+v, n+1
				}
			}
			if n == 0 {
				return nil
			}
			return tidy(sum / float64(n))
		},
		// share is a part of several counts in whole percent, or nothing when
		// there is nothing to compare.
		"share": func(part int, others ...int) any {
			all := part
			for _, n := range others {
				all += n
			}
			if all == 0 {
				return nil
			}
			return int(math.Round(100 * float64(part) / float64(all)))
		},
		"sum": func(list ...float64) float64 {
			total := 0.0
			for _, x := range list {
				total += x
			}
			return tidy(total)
		},
		"noun": func(route string) string {
			if r := v.a.resource(route); r != nil {
				return inside(r.noun())
			}
			return "record"
		},
		"prefix": func(route string) string {
			if r := v.a.resource(route); r != nil {
				return r.prefix()
			}
			return ""
		},
		// joined puts lists after each other.
		"joined": func(lists ...any) []Row {
			var out []Row
			for _, x := range lists {
				if one, ok := x.(Row); ok {
					out = append(out, one)
				} else {
					out = append(out, rowsOf(x)...)
				}
			}
			return out
		},
		"window": func(rows any) (Row, error) {
			items, prev, next := v.windowed(rows, 40)
			count, e := length(rows)
			return Row{"items": items, "prev": prev, "next": next, "count": count}, e
		},
		"reference": v.reference,
		"picker": func(key string, value any) (Row, error) {
			for _, r := range v.a.model {
				if f := r.field(key); f != nil && f.Ref != "" {
					return v.reference(r.Route, *f, value, !f.Optional), nil
				}
			}
			return nil, fmt.Errorf("%s is not a reference", key)
		},
		"activeChildren": func(rows []Row) []Row {
			c := v.a.config.Rollup
			if c == nil || c.Phase == nil {
				return rows
			}
			var out []Row
			child := v.a.resource(c.Child)
			for _, row := range rows {
				x := v.a.state.find(c.Child, num(row[child.prefix()+"_id"]))
				if c.Phase.active(v.a.state.find(c.Parent, num(x[c.Foreign])), x) {
					out = append(out, row)
				}
			}
			return out
		},
		"fieldname": func(route, key string) string {
			if r := v.a.resource(route); r != nil {
				for _, f := range r.Fields {
					if f.Key == key {
						return f.Name
					}
				}
			}
			return ""
		},
		"defaultValue": func(f Field) any {
			if val := v.args.Get(f.Name); val != "" {
				return val
			}
			if f.Default != nil {
				return v.a.defaultFor(f)
			}
			if f.Type == "date" && !f.Optional {
				return v.a.day(0)
			}
			return nil
		},
		"coalesce": func(x any, fallback ...any) any {
			if x == nil && len(fallback) > 0 {
				return fallback[0]
			}
			if x == nil {
				return ""
			}
			return x
		},
		// hasField tells whether the viewer sees a field. A role may not.
		"hasField": func(route, name string) bool {
			r := v.a.resource(route)
			return r != nil && r.field(name) != nil
		},
		"sequence": func() []Resource { return v.a.model },
		"words":    strings.Fields, "quarters": func() []string { return []string{v.a.quarter(-1), v.a.quarter(0), v.a.quarter(1), v.a.quarter(2)} },
		"answers": v.a.helpAnswers,
		// accessPage is the content of the pages about who may sign in, and signin
		// says what a link to them needs.
		"accessPage": v.accessPage, "signin": v.signin,
		// outsidersPage is the content of the page about people outside, and
		// outsider what one of them can do.
		"outsidersPage": v.outsidersPage, "outsider": v.a.outsider,
		"principal": func() Identity { return v.a.actor },
		// ownFields lists the fields an administrator added to a kind of record,
		// takes tells whether the viewer fills one in, and choices is what they
		// can pick. ownList is for the page that manages them.
		"ownFields": v.ownOf, "takes": v.takes, "asks": v.asks, "listMode": v.listMode, "listBoard": v.listBoard, "listCalendar": v.listCalendar, "onCalendar": v.onCalendar, "ownRules": v.ownRules, "choices": openChoices, "ownList": v.a.ownList,
		"operations": func(q string) []Row { return v.a.searchOperations(v.a.policy == nil, q) },
		"report": func(name string, period ...string) (Row, error) {
			if len(period) == 0 {
				period = []string{v.args.Get("period")}
			}
			return v.a.runReport(name, period[0], v.a.policy == nil)
		},
		"feedbackTargets": v.a.feedbackTargets,
		// companies lists those the viewer may open, when there are several.
		"companies": func() []branch { return v.a.places(v.a.actor) },
		"across":    v.across,
		"between":   v.between,
		// allCompanies lists every company, companyName names one, and deals are
		// what the others know about a record.
		// books is the currency of the books here, and booksIn lists those that
		// another company can have.
		"books":        func() string { return v.a.main().config.AccountingCurrency },
		"booksIn":      v.a.booksIn,
		"allCompanies": v.a.allCompanies,
		"shipped":      v.shipped,
		"companyName":  v.a.nameOfOther,
		"takenIn":      v.takenIn,
		"paying":       v.paying,
		"deals":        v.dealsWith,
		"dealing":      v.dealingOf,
		// addsCompany tells whether the viewer may add one here, and notTaken what
		// the first company has that does not fit in this one.
		"addsCompany": func() bool { return v.a.policy == nil && v.a.main().group != nil },
		"notTaken":    v.a.late,
		"orderBy":     orderOf,
		"len":         length, "forced": forced, "anyOf": anyOf,
		"sortKey": func() string {
			if key := v.args.Get("sort"); key != "" {
				return key
			}
			return v.a.config.DefaultSort[fmt.Sprint(ctx["route"])][v.args.Get("scope")]
		},
		"query": v.args.Get, "url": v.url, "folds": v.folds, "adds": v.adds, "rows": v.listOf, "scope": v.scopeOf, "where": whereOf, "search": v.searchIn,
		"resource": v.a.resource, "field": v.field, "home": v.home, "totalIn": v.totalIn, "total": v.totalOf, "probability": v.probability,
		"today": v.a.day, "label": v.a.said, "activity": v.activity, "allChanges": v.allChanges, "readsChanges": v.a.readsChanges, "page": func() Row { return ctx },
		"feedback": func() []Feedback {
			level := v.args.Get("level")
			if level == "" {
				return v.a.state.Feedback
			}
			var filtered []Feedback
			for _, item := range v.a.state.Feedback {
				if item.Level == level {
					filtered = append(filtered, item)
				}
			}
			return filtered
		},
		"fields": func(q string) []Field { return v.a.fields(true, q) },
		"same":   func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) },
		"first": func(s string) string {
			for _, r := range s {
				return strings.ToUpper(string(r))
			}
			return ""
		},
		"initials": func(s string) string {
			out := ""
			for _, part := range strings.Fields(s) {
				out += string([]rune(part)[0])
			}
			return strings.ToUpper(out)
		},
		"date": v.a.viewerDate, "fullDate": v.a.fullDate, "monthName": v.a.monthName, "moment": v.a.moment, "stamp": v.a.stamp, "hoursSince": v.a.hoursSince, "choice": func(f Field, value any) int { return slices.Index(f.Enum, fmt.Sprint(value)) },
		"list": func(values ...string) []string { return values },
		"dict": func(pairs ...any) Row {
			r := Row{}
			for i := 0; i+1 < len(pairs); i += 2 {
				r[fmt.Sprint(pairs[i])] = pairs[i+1]
			}
			return r
		},
		"record": func(route string, id any) Row {
			// Templates pass numbers, a user id or text from the address.
			n, e := strconv.Atoi(plain(id))
			r := v.a.resource(route)
			if r == nil || e != nil {
				return nil
			}
			if x := v.a.state.find(route, n); x != nil {
				return v.a.context(*r, x, 0)
			}
			return nil
		},
		"title":    v.a.labelOf,
		"pageName": func() string { return v.path },
		// under tells whether the address is a page or one of its records.
		"under":   func(page string) bool { return v.path == "/"+page || strings.HasPrefix(v.path, "/"+page+"/") },
		"version": func() int { return v.a.state.Revision },
	}
}
func (a *Engine) newView(r *http.Request) *view {
	zone := ""
	if c, e := r.Cookie(calendarCookie); e == nil && a.config.Calendar != nil {
		zone, _ = url.QueryUnescape(c.Value)
	}
	said, _ := r.Context().Value(doorKey{}).(*doorSaid)
	return &view{a: a, door: said, path: r.URL.Path, args: r.URL.Query(), cache: map[string][]Row{}, visit: visitOf(r), trouble: troubleOf(r), chosenZone: zone, base: a.main().publicBase(r)}
}

// dependsOn names the field of a record that decides which linked records a
// form offers. A field that has to agree with another one offers what agrees,
// such as the equipment of the chosen customer. Otherwise both records belong
// to the same third one, such as a contact and a deal of an account. People
// who look after both do not count.
func (v *view) dependsOn(route string, f Field) Row {
	r, target := v.a.resource(route), v.a.resource(f.Ref)
	if r == nil || target == nil {
		return nil
	}
	for _, own := range slices.Sorted(maps.Keys(f.Agrees)) {
		if f.Common {
			// What belongs to nobody fits too, so there is more to offer.
			break
		}
		x, y := r.field(own), target.field(f.Agrees[own])
		if x != nil && y != nil && x.Ref != "" && x.Ref == y.Ref {
			return Row{"own": own, "ref": f.Agrees[own]}
		}
	}
	// What the server does not hold against a record is no reason to leave it out:
	// a manager with other working days, or a link with a role of its own.
	if f.Ref == route {
		return nil
	}
	for _, p := range target.Fields {
		if parent := v.a.resource(p.Ref); parent != nil && p.Ref != f.Ref && !p.Optional && !p.Loose && !p.Derived && p.Name == target.prefix()+"_"+parent.prefix()+"_fk" && p.Ref != v.a.config.IdentityResource {
			key := r.prefix() + "_" + parent.prefix() + "_fk"
			if own := r.field(key); own != nil && own.From == "" && own.Ref == p.Ref {
				return Row{"own": key, "ref": p.Name}
			}
		}
	}
	return nil
}
