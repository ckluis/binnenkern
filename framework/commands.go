package binnenkern

import (
	"cmp"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The command menu asks for three things: what the caller can do with one
// record, what they can create, and which records match a few typed letters.

const (
	maxFound     = 12
	maxFoundEach = 5
	// The last documents of a customer or supplier whose name matches.
	maxOfParty     = 9
	maxOfPartyEach = 3
)

var recordNumber = regexp.MustCompile(`^(?:([a-z][a-z0-9]{2})[- ]?)?#?([1-9][0-9]{0,8})$`)

func (a *Engine) commandsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/commands" || !editor && a.policy == nil {
		return false
	}
	if r.Method != "GET" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(405)
		return true
	}
	q := r.URL.Query()
	out := Row{"actions": []Row{}, "create": a.creates(), "records": a.lookUp(q.Get("q")), "texts": a.inTexts(q.Get("q"), 6), "messages": a.inMessages(q.Get("q"), 4), "mails": a.inMails(q.Get("q"), 4)}
	if route := q.Get("resource"); route != "" {
		id, _ := strconv.Atoi(q.Get("id"))
		record, actions, e := a.recordCommands(route, id, editor)
		if e != nil {
			result(w, nil, e)
			return true
		}
		out["record"], out["actions"] = record, actions
	}
	reply(w, out)
	return true
}

// recordCommands lists every action the caller's role has on a record. One that
// does not fit right now says why.
func (a *Engine) recordCommands(route string, id int, editor bool) (Row, []Row, error) {
	r := a.resource(route)
	if r == nil || id < 1 {
		return nil, nil, missing
	}
	x := a.state.find(route, id)
	if x == nil {
		return nil, nil, missing
	}
	actions := []Row{}
	for _, name := range a.actionsOf(route) {
		d := a.config.Actions[name]
		if !a.permits(name, true, editor) {
			continue
		}
		// A page has its own form for an action with links or lines. The menu can
		// ask for the rest itself.
		fields, own := []Row{}, d.Attach.asks()
		if d.Creates != nil {
			own = own || len(d.Creates.Lines) > 0
		}
		for _, k := range d.Inputs {
			f := a.input(d, k)
			if k == d.Self && a.policy != nil {
				fields = append(fields, Row{"name": k, "type": "hidden", "value": a.actor.User})
				continue
			}
			own = own || f.Ref != ""
			value := a.suggest(d, k, x)
			if value == nil {
				value = f.Default
			}
			fields = append(fields, Row{"name": k, "label": f.Label, "type": f.Type, "optional": f.Optional || slices.Contains(d.Optional, k), "choices": f.Enum, "value": plain(value)})
		}
		actions = append(actions, Row{"name": name, "label": a.heading(d, name), "description": d.Description, "reason": a.words().message(a.unavailable(name, x, editor)), "fields": fields, "event": d.Event != "", "own": own})
	}
	// The menu starts on its first entry, so that is the step the work waits for
	// and never one that ends it, such as closing an order. What does not fit now
	// comes last.
	next := map[string]bool{}
	if a.config.Inbox != nil {
		for _, s := range a.config.Inbox.Sources {
			for _, name := range s.Actions {
				next[name] = true
			}
		}
	}
	slices.SortStableFunc(actions, func(x, y Row) int {
		place := func(x Row) int {
			switch {
			case x["reason"] != "":
				return 2
			case next[x["name"].(string)]:
				return 0
			}
			return 1
		}
		return place(x) - place(y)
	})
	return a.found(*r, x), actions, nil
}

func (a *Engine) found(r Resource, x Row) Row {
	id := num(x["id"])
	return Row{"resource": r.Route, "id": id, "version": x["version"], "title": a.recordTitle(r, x), "number": fmt.Sprintf("%s-%d", r.code(), id), "noun": r.noun(), "href": a.recordPath(r.Route, id)}
}

// recordPath is the page of a record, or its list when it has none.
func (a *Engine) recordPath(route string, id int) string {
	if a.policy == nil || len(a.policy.Pages) > 0 {
		if !a.hasPage(route, "[id].html") || !a.opens(route) {
			// Another page can show the record, such as what a customer owes.
			also := a.config.Presentation[route].Page
			if also == "" || !a.hasPage(also, "[id].html") || !a.opens(also) {
				return ""
			}
			route = also
		}
	}
	return fmt.Sprintf("/%s/%d", route, id)
}

// creates lists the records a caller can start from a blank form.
func (a *Engine) creates() []Row {
	out := []Row{}
	if !a.opens("create") {
		return out
	}
	hidden := append(slices.Clone(a.config.Singles), a.internal()...)
	for _, r := range a.model {
		if a.mayWrite(r.Route, false, a.policy == nil) && a.opens(r.Route) && !slices.Contains(hidden, r.Route) {
			out = append(out, Row{"resource": r.Route, "label": a.sayWith("New {1}", a.midSentence(r.noun())), "href": "/create?resource=" + r.Route})
		}
	}
	return out
}

// lookUp finds records by number, such as INV-9, or by a part of their title.
// It reads the title field only, so it stays quick with many records.
func (a *Engine) lookUp(q string) []Row {
	out := []Row{}
	q = strings.ToLower(strings.TrimSpace(q))
	if len(q) > 80 {
		return out
	}
	if m := recordNumber.FindStringSubmatch(q); m != nil {
		id, _ := strconv.Atoi(m[2])
		for _, r := range a.model {
			if m[1] != "" && !r.answersTo(m[1]) || a.isLine(r.Route) || a.recordPath(r.Route, id) == "" {
				continue
			}
			if x := a.state.find(r.Route, id); x != nil && len(out) < maxFound {
				out = append(out, a.found(r, x))
			}
		}
	}
	if len([]rune(q)) < 2 {
		return out
	}
	type hit struct {
		r Resource
		x Row
	}
	var first, later []hit
	for _, r := range a.model {
		name := a.config.Presentation[r.Route].Title
		if name == "" {
			name = r.prefix() + "_name"
		}
		f := r.field(name)
		if f == nil || f.Type != "string" || f.protected() || a.isLine(r.Route) || a.recordPath(r.Route, 1) == "" {
			continue
		}
		begins, contains := 0, 0
		// New records come first: people look for what they just worked on.
		rows := a.titled(r, *f, q, maxFoundEach)
		for i := len(rows) - 1; i >= 0 && begins < maxFoundEach; i-- {
			title := strings.ToLower(argString(rows[i], f.Key))
			at := strings.Index(title, q)
			switch {
			case at == 0 || at > 0 && title[at-1] == ' ':
				begins++
				first = append(first, hit{r, rows[i]})
			case at > 0 && contains < maxFoundEach:
				contains++
				later = append(later, hit{r, rows[i]})
			}
		}
	}
	for _, h := range first {
		if len(out) < maxFound {
			out = append(out, a.found(h.r, h.x))
		}
	}
	out = append(out, a.ofParty(q, out)...)
	for _, h := range later {
		if len(out) < maxFound {
			out = append(out, a.found(h.r, h.x))
		}
	}
	return out
}

// ofParty finds the last documents about whoever is called q, such as the
// invoices of a customer. The caller may not have a page for the customer.
func (a *Engine) ofParty(q string, had []Row) []Row {
	parties := map[string][]Row{}
	var lists [][]Row
	for _, r := range a.model {
		if a.config.Presentation[r.Route].Party == "" || a.recordPath(r.Route, 1) == "" {
			continue
		}
		var of []Row
		for _, name := range choices(a.config.Presentation[r.Route].Party) {
			f := r.field(name)
			if f == nil || f.protected() || a.resource(f.Ref) == nil {
				continue
			}
			to := *a.resource(f.Ref)
			if _, done := parties[f.Ref]; !done {
				parties[f.Ref] = a.byName(to, q)
			}
			for _, party := range parties[f.Ref] {
				for _, x := range a.lastOf(r, *f, party["id"], maxOfPartyEach) {
					row := a.found(r, x)
					row["party"] = a.recordTitle(to, party)
					if !slices.ContainsFunc(append(had, of...), func(y Row) bool { return y["resource"] == row["resource"] && y["id"] == row["id"] }) {
						of = append(of, row)
					}
				}
			}
		}
		lists = append(lists, of[:min(len(of), maxOfPartyEach)])
	}
	// One of each kind first, so many invoices do not hide the order.
	out := []Row{}
	for n := range maxOfPartyEach {
		for _, of := range lists {
			if n < len(of) && len(out) < maxOfParty {
				out = append(out, of[n])
			}
		}
	}
	return out
}

// byName finds records whose title has a word that starts with q.
func (a *Engine) byName(r Resource, q string) []Row {
	name := cmp.Or(a.config.Presentation[r.Route].Title, r.prefix()+"_name")
	f := r.field(name)
	if f == nil || f.Type != "string" || f.protected() {
		return nil
	}
	var out []Row
	for _, x := range slices.Backward(a.titled(r, *f, q, maxFoundEach)) {
		title := strings.ToLower(argString(x, f.Key))
		if strings.HasPrefix(title, q) || strings.Contains(title, " "+q) {
			out = append(out, x)
		}
		if len(out) == maxOfPartyEach {
			break
		}
	}
	return out
}

// lastOf gives the last records that link to another one, newest first.
func (a *Engine) lastOf(r Resource, f Field, id any, n int) []Row {
	v := view{a: a}
	if l := v.lazily(r.Route); l != nil {
		return l.filter(f.Name, "eq", id).newest(n)
	}
	rows := a.state.where(r.Route, f.Key, id)
	out := slices.Clone(rows[max(0, len(rows)-n):])
	slices.Reverse(out)
	return out
}

// party names who a record is about, such as the customer of an invoice.
func (v *view) party(route string, id any) string {
	r := v.a.resource(route)
	if r == nil || v.a.config.Presentation[route].Party == "" {
		return ""
	}
	x := v.a.state.find(route, idIn(id))
	for _, name := range choices(v.a.config.Presentation[route].Party) {
		f := r.field(name)
		if f == nil || x == nil || x[f.Key] == nil || v.a.resource(f.Ref) == nil {
			continue
		}
		if y := v.a.state.find(f.Ref, num(x[f.Key])); y != nil {
			return v.a.readTitle(*v.a.resource(f.Ref), y)
		}
	}
	return ""
}
