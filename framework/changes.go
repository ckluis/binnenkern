package binnenkern

import (
	"encoding/csv"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The changes of all records together, for whoever has to find out who changed
// what. It reads the entries that the activity of a record shows, and with the
// same rules: a field that somebody does not see is not there, personal data is
// named without its value, and what was erased stays away.

const (
	shownChanges  = 50     // entries on a page
	mostExported  = 10000  // changes in a file
	changesAtOnce = 5000   // events that are read together
	changesLooked = 200000 // events that one file looks at, and a page without words
	wordsLooked   = 40000  // events that a page looks at for words
	quietBefore   = 5000   // events from before the first day that end the search
	// longestSave is how much of one save is read as a whole. An import can add
	// thousands of records in one.
	longestSave = 100
)

// readsChanges tells whether somebody can look at the changes of all records.
func (a *Engine) readsChanges() bool {
	return a.actor.Support == nil && (a.policy == nil || a.policy.Changes)
}

// changesAsked is what somebody looks for. Everything in it narrows.
type changesAsked struct {
	route  string
	id     int
	field  string
	person int
	// automatic asks for what nobody did by hand.
	automatic   bool
	from, until string
	words       []string
	before      int
	most        int // events to look at
}

func (v *view) changesAsked(in url.Values) (q changesAsked, e error) {
	q = changesAsked{route: in.Get("of"), id: idIn(in.Get("id")), field: in.Get("field"), person: idIn(in.Get("by")), automatic: in.Get("by") == "auto", from: in.Get("from"), until: in.Get("until"), before: idIn(in.Get("before")), most: changesLooked}
	for _, key := range []string{"id", "by", "before"} {
		// A search that leaves out what it does not understand would say too much.
		if text := in.Get(key); text != "" && idIn(text) < 1 && !(key == "by" && q.automatic) {
			return q, fmt.Errorf("the address of this search is not complete")
		}
	}
	if q.words = strings.Fields(strings.ToLower(in.Get("words"))); len(in.Get("words")) > 200 {
		return q, fmt.Errorf("look for fewer words")
	}
	if q.route != "" && !slices.ContainsFunc(v.changeLists(), func(x Row) bool { return x["route"] == q.route }) {
		return q, missing
	}
	if q.route == "" && (q.id > 0 || q.field != "") {
		return q, fmt.Errorf("choose a list first")
	}
	if q.field != "" && !slices.ContainsFunc(v.changeFields(q.route), func(x Row) bool { return x["field"] == q.field }) {
		return q, missing
	}
	for _, day := range []string{q.from, q.until} {
		if _, e := time.Parse(time.DateOnly, day); day != "" && e != nil {
			return q, fmt.Errorf("write a day such as 2026-12-31")
		}
	}
	return q, nil
}

// changeLists are the lists whose changes this person can read.
func (v *view) changeLists() []Row {
	out := []Row{}
	closed := v.a.internal()
	for i := range v.a.model {
		if r := &v.a.model[i]; !v.a.isLine(r.Route) && !slices.Contains(closed, r.Route) && !v.a.isTalk(r.Route) {
			out = append(out, Row{"route": r.Route, "name": v.a.labelOf(r.Route)})
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return strings.Compare(strings.ToLower(argString(x, "name")), strings.ToLower(argString(y, "name")))
	})
	return out
}

// changeFields are the fields of a list that can change by themselves, with
// those of its lines.
func (v *view) changeFields(route string) []Row {
	out := []Row{}
	for i := range v.a.model {
		r := &v.a.model[i]
		if route == "" || r.Route != route && v.a.config.Lines[r.Route].Parent != route {
			continue
		}
		for _, f := range r.Fields {
			if f.Formula != "" || f.Derived || f.Key == "id" || f.Key == "version" || r.Route != route && f.Managed {
				continue
			}
			label := f.Label
			if r.Route != route {
				label = v.a.labelOf(r.Route) + " · " + label
			}
			out = append(out, Row{"field": f.Name, "label": label})
		}
	}
	return out
}

// numbered is an event with its place in the history.
type numbered struct {
	at   int
	body Row
}

// newestEvents calls see for the events before a place, the latest first, until
// it has enough. The event that see refuses is the first of the next time. It
// answers with the place to go on from, or 0 at the end.
func (a *Engine) newestEvents(q changesAsked, see func(numbered) bool) int {
	s := &a.state
	at := s.past + len(s.Events)
	if q.before > 0 && q.before < at {
		at = q.before
	}
	alias, ids := "", []int{}
	if q.route != "" {
		alias = a.resource(q.route).Alias
		if q.id > 0 {
			ids = append(s.absorbed(q.route, q.id), q.id)
		}
	}
	fits := func(e Row) bool {
		return (alias == "" || e["kind"] == alias) && (len(ids) == 0 || slices.Contains(ids, num(e["id"])))
	}
	left := q.most
	early, quiet := "", 0
	if d, e := time.Parse(time.DateOnly, q.from); e == nil {
		early = d.AddDate(0, 0, -1).Format(time.DateOnly)
	}
	for ; at > s.past; at-- {
		if left--; left < 0 {
			return at
		}
		if argString(s.Events[at-1-s.past], "at") >= early {
			quiet = 0
		} else if quiet++; quiet >= quietBefore {
			return 0
		}
		if e := s.Events[at-1-s.past]; fits(e) && !see(numbered{at - 1, withoutNote(e)}) {
			return at
		}
	}
	// The rest is in PostgreSQL. One record has an index of its own there.
	for at > 0 {
		low := max(0, at-changesAtOnce)
		if len(ids) > 0 {
			low = 0
		}
		test, args := "key::bigint>=$1 AND key::bigint<$2", []any{low, at}
		and := func(text string, value any) {
			args = append(args, value)
			test += fmt.Sprintf(" AND "+text, len(args))
		}
		if alias != "" {
			and("body->>'kind'=$%d", alias)
		}
		// The rules are checked again for each event. This leaves out most of
		// the others before they travel. A day more covers every time zone.
		if q.person > 0 {
			and("body->>'actor'=$%d", strconv.Itoa(q.person))
		}
		if early != "" {
			and("left(body->>'at',10)>=$%d", early)
		}
		if d, e := time.Parse(time.DateOnly, q.until); e == nil {
			and("left(body->>'at',10)<=$%d", d.AddDate(0, 0, 1).Format(time.DateOnly))
		}
		if len(ids) > 0 {
			names := []string{}
			for _, id := range ids {
				names = append(names, strconv.Itoa(id))
			}
			and("body->>'id'=ANY(string_to_array($%d,','))", strings.Join(names, ","))
		}
		part := a.pastEvents(s, test, args...)
		left -= len(part) + (at-low)/10 // To pass over an event is cheaper than to read it.
		for _, x := range slices.Backward(part) {
			if !see(numbered{x.at, withoutNote(x.body)}) {
				return x.at + 1
			}
		}
		if low > 0 && early != "" && len(part) == 0 && len(a.pastEvents(s, "key::bigint=(SELECT max(key::bigint) FROM "+a.db.schema+"history WHERE kind='event' AND key::bigint>=$1 AND key::bigint<$2 AND left(body->>'at',10)>=$3)", low, at, early)) == 0 {
			return 0 // Everything here is from before the first day.
		}
		if at = low; left < 0 {
			return at
		}
	}
	return 0
}

// changesOf gives the entries that fit, the latest first, and where to go on.
func (v *view) changesOf(q changesAsked, most int, count func(Row) int) (out []Row, next int) {
	main := v.a.main()
	zone := main.location()
	out = []Row{}
	var save []numbered
	found := 0
	// told puts the events of one save together for each record.
	told := func() {
		open, order := map[subject]Row{}, []subject{}
		for _, x := range slices.Backward(save) {
			e := x.body
			k := subject{argString(e, "kind"), num(e["id"])}
			list, _ := e["changes"].([]any)
			y := open[k]
			if y == nil {
				y = v.entry(e)
				y["raw"], y["action"] = []any{}, ""
				open[k], order = y, append(order, k)
			}
			if y["raw"] = joinChanges(y["raw"].([]any), list); argString(e, "type") == "action" {
				y["type"], y["text"], y["action"] = "action", e["text"], e["text"]
			}
		}
		for _, k := range slices.Backward(order) {
			if x := v.changeEntry(open[k], q); x != nil {
				out = append(out, x)
				found += count(x)
			}
		}
		save = nil
	}
	key := func(e Row) string {
		if e["save"] == nil {
			return ""
		}
		return plain(e["save"]) + "/" + plain(e["actor"]) + "/" + argString(e, "login")
	}
	start := main.state.past + len(main.state.Events)
	if q.before > 0 && q.before < start {
		start = q.before
	}
	next = main.newestEvents(q, func(x numbered) bool {
		switch argString(x.body, "type") {
		case "change", "action":
		case "privacy":
			if v.a.policy != nil {
				return true // The activity of a record leaves these out as well.
			}
		default:
			return true
		}
		if len(save) > 0 && (key(x.body) == "" || key(x.body) != key(save[0].body) || len(save) >= longestSave) {
			told()
			if found >= most {
				return false // This one is the first of the next page.
			}
		}
		person, _ := strconv.Atoi(plain(x.body["actor"]))
		if q.person > 0 && person != q.person || q.automatic && (x.body["workflow"] == nil || main.clicked(x.body, person)) {
			return true
		}
		if day := moment(x.body).In(zone).Format(time.DateOnly); q.from != "" && day < q.from || q.until != "" && day > q.until {
			return true
		}
		save = append(save, x)
		return true
	})
	if len(save) > 0 {
		if first := save[0].at + 1; next > 0 && first < start {
			return out, first // The next page has this save as a whole.
		}
		told()
	}
	return out, next
}

// changeEntry writes an entry for this person, or nothing when it is not for
// them or not what they look for.
func (v *view) changeEntry(x Row, q changesAsked) Row {
	route, _ := x["route"].(string)
	id, _ := x["record"].(int)
	r := v.a.resource(route)
	if r == nil || v.a.isTalk(route) || v.a.isLine(route) {
		return nil
	}
	// A record that became another one is read where it went.
	now := id
	if to := v.a.main().state.into(route, id); to > 0 {
		now = to
	}
	// Only an administrator reads what happened to a record that is gone.
	gone := v.a.policy == nil && v.a.state.find(route, now) == nil
	if slices.Contains(v.a.internal(), route) || !gone && (!v.a.reads(route, now) || v.a.shut(route, now, v.a.actor.User)) {
		return nil
	}
	raw, _ := x["raw"].([]any)
	delete(x, "raw")
	x["changes"] = v.readable(x, raw)
	if v.a.policy != nil {
		if v.discreet(x, len(raw)); x["hidden"] == true {
			return nil
		}
	}
	for _, key := range []string{"workflow", "run", "step", "save", "kind", "owner", "login"} {
		delete(x, key)
	}
	x["opens"], x["list"], x["title"] = now, v.a.labelOf(route), ""
	if gone {
		x["opens"] = 0
	}
	if y := v.a.state.find(route, now); y != nil {
		x["title"] = v.a.readTitle(*r, y)
	}
	changes := x["changes"].([]Row)
	if q.field != "" {
		changes = slices.DeleteFunc(changes, func(c Row) bool { return c["field"] != q.field })
		if len(changes) == 0 {
			return nil
		}
	}
	if len(q.words) > 0 {
		has := func(parts ...any) bool {
			text := strings.ToLower(fmt.Sprintln(parts...))
			return !slices.ContainsFunc(q.words, func(word string) bool { return !strings.Contains(text, word) })
		}
		about := []any{x["title"], x["number"], x["who"], x["text"], v.a.say(argString(x, "text"))}
		if !has(about...) {
			changes = slices.DeleteFunc(changes, func(c Row) bool {
				return !has(append(slices.Clone(about), c["label"], c["line"], c["about"], c["from"], c["to"])...)
			})
			if len(changes) == 0 {
				return nil
			}
		}
	}
	x["changes"] = changes
	return x
}

// allChanges describes the page with the changes of all records. What somebody
// looks for stands in the address.
func (v *view) allChanges() Row {
	if !v.a.readsChanges() {
		return nil
	}
	asked := url.Values{}
	for _, key := range []string{"of", "id", "field", "by", "from", "until", "words", "before"} {
		if text := strings.TrimSpace(v.args.Get(key)); text != "" {
			asked.Set(key, text)
		}
	}
	fields := v.changeFields(asked.Get("of"))
	if !slices.ContainsFunc(fields, func(x Row) bool { return x["field"] == asked.Get("field") }) {
		// Somebody who chooses another list leaves the field of the last one.
		asked.Del("field")
	}
	// An address that is made here goes into a link as it is.
	link := func(before int) template.URL {
		x := maps.Clone(asked)
		if x.Del("before"); before > 0 {
			x.Set("before", strconv.Itoa(before))
		}
		return template.URL(x.Encode())
	}
	out := Row{"lists": v.changeLists(), "fields": fields, "people": v.changePeople(), "field": asked.Get("field"), "entries": []Row{}, "older": template.URL(""), "newest": link(0), "asked": len(asked) > 0, "wrong": "", "most": mostExported}
	q, e := v.changesAsked(asked)
	if e != nil {
		out["wrong"] = v.a.say(e.Error())
		return out
	}
	if len(q.words) > 0 {
		q.most = wordsLooked
	}
	list, next := v.changesOf(q, shownChanges, func(Row) int { return 1 })
	if out["entries"] = list; next > 0 {
		out["older"] = link(next)
	}
	return out
}

// changePeople are those who can have changed something and whom this person
// sees.
func (v *view) changePeople() []Row {
	out := []Row{}
	r := v.a.resource(v.a.config.IdentityResource)
	if r == nil {
		return out
	}
	for _, x := range v.a.state.all(r.Route) {
		out = append(out, Row{"id": num(x["id"]), "name": v.a.readTitle(*r, x)})
	}
	slices.SortStableFunc(out, func(x, y Row) int { return strings.Compare(argString(x, "name"), argString(y, "name")) })
	return out
}

// changesHTTP gives the same as data, or as a file for a spreadsheet.
func (a *Engine) changesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/record-changes" || r.Method != "GET" {
		return false
	}
	if !editor && a.policy == nil || !a.readsChanges() {
		result(w, nil, forbidden)
		return true
	}
	v := &view{a: a, args: r.URL.Query()}
	q, e := v.changesAsked(v.args)
	if e != nil {
		result(w, nil, e)
		return true
	}
	w.Header().Set("Cache-Control", "no-store")
	if v.args.Get("format") != "csv" {
		if len(q.words) > 0 {
			q.most = wordsLooked
		}
		list, next := v.changesOf(q, shownChanges, func(Row) int { return 1 })
		reply(w, Row{"entries": list, "next": next})
		return true
	}
	list, next := v.changesOf(q, mostExported, func(x Row) int { return max(1, len(x["changes"].([]Row))) })
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="changes-%s.csv"`, a.day(0)))
	if next > 0 {
		// Whoever reads the file with a program can go on from here.
		w.Header().Set("X-Next", strconv.Itoa(next))
	}
	fmt.Fprint(w, "\ufeff")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	write := func(cells ...string) {
		for i := range cells {
			cells[i] = sheetText(cells[i])
		}
		out.Write(cells)
	}
	var head []string
	for _, word := range []string{"Time (UTC)", "Who", "List", "Number", "Name", "What happened", "Line", "Field", "Before", "After"} {
		head = append(head, a.say(word))
	}
	write(head...)
	for _, x := range list {
		who, text := argString(x, "who"), a.say(argString(x, "text"))
		if x["automatic"] == true {
			who = a.say("Automatic")
		}
		if x["action"] != "" {
			text = a.word(strings.ReplaceAll(argString(x, "text"), "_", " "))
		}
		start := []string{moment(x).UTC().Format(time.DateTime), who, argString(x, "list"), argString(x, "number"), argString(x, "title"), text}
		changes := x["changes"].([]Row)
		if len(changes) == 0 {
			write(append(start, "", "", "", "")...)
		}
		for _, c := range changes {
			from, to, line := argString(c, "from"), argString(c, "to"), argString(c, "line")
			switch {
			case c["private"] == true:
				from, to = a.say("Kept private"), a.say("Kept private")
			case c["added"] == true:
				to, line = argString(c, "about"), line+" ("+a.say("Added")+")"
			case c["removed"] == true:
				from, line = argString(c, "about"), line+" ("+a.say("Removed")+")"
			}
			write(append(slices.Clone(start), line, argString(c, "label"), from, to)...)
		}
	}
	if next > 0 {
		write(a.say("There is more. Choose a shorter time."))
	}
	out.Flush()
	return true
}
