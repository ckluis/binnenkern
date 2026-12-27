package binnenkern

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Offline lets a page go on writing one kind of document while there is no
// connection, such as the sales of a till. The page fetches what it needs
// beforehand. What was written down arrives later, and it happened, so the
// server never throws it away: it books the document, or keeps it with the
// reason for somebody to look at.
//
// The browser is not trusted. Whatever the rules normally fill in, such as a
// price, comes from the server with a signature over the session, the person,
// the item and the time, and only counts with it.
type Offline struct {
	// Resource is the document, Page the page that writes it, and Key an
	// optional and unique text by which the same document is recognized.
	Resource, Page, Key string
	// Action finishes the document, such as the payment of a sale.
	Action string
	// Session is the link to what somebody has open while they work, such as a
	// shift at a till. Open is the view of those, and Owner who works there.
	Session OfflineSession
	Lines   OfflineLines
	// Payments are optional lines with the ways to pay that are possible.
	Payments *OfflinePayments `json:"Payments,omitempty"`
	// Asks are fields of the document that somebody fills in, Keeps the fields
	// the rules filled in, and Total the amount that has to come out the same.
	Asks  []string `json:"Asks,omitempty"`
	Keeps []string `json:"Keeps,omitempty"`
	Total string
	// Days is how long the prices that were fetched count.
	Days int
	Kept OfflineKept
}
type OfflineSession struct {
	Link, Open, Owner string
	// Gives copies fields of the session to the document, such as the till.
	Gives map[string]string
}
type OfflineLines struct {
	Resource, Item, Quantity string
	// Scope is the view of the items that can be chosen.
	Scope string
	// Unit is another unit of the item, such as a box, and Size what it holds.
	Unit string `json:"Unit,omitempty"`
	Size string `json:"Size,omitempty"`
	// Asks and Keeps are as for the document.
	Asks  []string `json:"Asks,omitempty"`
	Keeps []string
	// Group sorts the items on the page.
	Group string `json:"Group,omitempty"`
}
type OfflinePayments struct {
	Resource, Way, Amount string
	// Scope is the view of the ways to pay that need no connection.
	Scope string
	// Keeps are fields the formulas need, such as whether it is cash.
	Keeps []string `json:"Keeps,omitempty"`
	// Cash is the boolean among them that says it goes into the drawer.
	Cash string `json:"Cash,omitempty"`
}

// OfflineKept is the list of what came in. Each document stays there, so that
// nothing counts twice, whoever sends it and however often.
type OfflineKept struct {
	Resource string
	// Key, Status, At, Reason, Note, Data, Amount, Session, Person and Record are
	// its fields. Waiting, Booked and Aside are values of the status.
	Key, Status, At, Reason, Note, Data, Amount, Session, Person, Record string
	Waiting, Booked, Aside                                               string
	// Cash is the part of the amount that is in the drawer.
	Cash string `json:"Cash,omitempty"`
	// Book is the action by which somebody has it booked after all. Day is a
	// field in which they can choose another day for it.
	Book string
	Day  string `json:"Day,omitempty"`
	// Late is a boolean of the document that says it came after its session was
	// closed without anybody knowing of it.
	Late string `json:"Late,omitempty"`
}

const (
	// offlineAction marks a document whose fixed values come from signed ones.
	offlineAction = "@offline"
	mostOffline   = 5000
	offlineSteps  = 12
	offlineLines  = 500
	offlineBatch  = 200
	// offlineSlack is how far the clocks of a browser and the server may differ.
	offlineSlack = 2 * time.Minute
)

var offlineKey = regexp.MustCompile(`^[A-Za-z0-9-]{16,60}$`)

func (a *Engine) checkOffline() error {
	for _, name := range sortedKeys(a.config.Offline) {
		o := a.config.Offline[name]
		if e := a.checkOfflineOne(name, &o); e != nil {
			return fmt.Errorf("Offline.%s: %w", name, e)
		}
	}
	return nil
}
func (a *Engine) checkOfflineOne(name string, o *Offline) error {
	r := a.resource(o.Resource)
	if !ident.MatchString(name) || r == nil || a.isLine(o.Resource) || slices.Contains(a.internal(), o.Resource) || slices.Contains(a.guarded(), o.Resource) {
		return fmt.Errorf("Resource names a document of the application")
	}
	if !ident.MatchString(o.Page) || reserved(o.Page) {
		return fmt.Errorf("Page names the page that writes the document")
	}
	is := func(r *Resource, name, kind string) *Field {
		f := r.fieldOrNil(name)
		if f == nil || f.Type != kind || f.protected() || f.Own != nil {
			return nil
		}
		return f
	}
	if f := is(r, o.Key, "string"); f == nil || !f.Unique || !f.Optional || f.Derived || f.Formula != "" || f.From != "" {
		return fmt.Errorf("Key is an optional and unique text of %s", o.Resource)
	}
	d, ok := a.config.Actions[o.Action]
	if !ok || d.Resource != o.Resource || !d.follows() {
		return fmt.Errorf("Action finishes a record of %s without questions", o.Resource)
	}
	if f := is(r, o.Total, "number"); f == nil || f.Formula == "" {
		return fmt.Errorf("Total is a calculated amount of %s", o.Resource)
	}
	if o.Days < 1 || o.Days > 31 {
		return fmt.Errorf("Days is a number from 1 to 31")
	}
	link := r.fieldOrNil(o.Session.Link)
	if link == nil || link.Ref == "" {
		return fmt.Errorf("Session.Link is a link of %s", o.Resource)
	}
	session := a.resource(link.Ref)
	if f := session.fieldOrNil(o.Session.Owner); f == nil || f.Ref != a.config.IdentityResource || len(a.config.Views[link.Ref][o.Session.Open]) == 0 {
		return fmt.Errorf("Session needs a view of the open ones and a link to who works there")
	}
	for own, theirs := range o.Session.Gives {
		f, g := r.fieldOrNil(own), session.fieldOrNil(theirs)
		if f == nil || g == nil || f.Derived || f.Formula != "" || f.Type != g.Type || f.Ref != g.Ref {
			return fmt.Errorf("Session.Gives cannot copy %s to %s", theirs, own)
		}
	}
	asked := func(r *Resource, list []string) error {
		for _, name := range list {
			if f := r.fieldOrNil(name); f == nil || f.Derived || f.Managed || f.Formula != "" || f.protected() || f.Ref != "" || f.Key == "id" || f.Key == "version" {
				return fmt.Errorf("nobody can fill in %s without a connection", name)
			}
		}
		return nil
	}
	fixed := func(r *Resource, list []string) error {
		for _, name := range list {
			if f := r.fieldOrNil(name); f == nil || !f.Derived || f.Formula != "" || f.Follows != "" || f.protected() || f.Private {
				return fmt.Errorf("%s is no value that the rules fill in and that a page may show", name)
			}
		}
		return nil
	}
	l := o.Lines
	child := a.resource(l.Resource)
	if child == nil || a.config.Lines[l.Resource].Parent != o.Resource || a.config.Lines[l.Resource].Position == "" {
		return fmt.Errorf("%s are no lines with a position of %s", l.Resource, o.Resource)
	}
	item := child.fieldOrNil(l.Item)
	if item == nil || item.Ref == "" || is(child, l.Quantity, "number") == nil || len(a.config.Views[item.Ref][l.Scope]) == 0 || len(l.Keeps) == 0 {
		return fmt.Errorf("Lines need an item, a quantity, a view of the items and what to keep")
	}
	if f := child.fieldOrNil(l.Unit); l.Unit != "" && (f == nil || f.None == "" || is(child, l.Size, "number") == nil || !slices.Contains(l.Keeps, l.Size)) {
		return fmt.Errorf("Lines.Unit is a short choice of an item, with its size among what is kept")
	}
	if f := a.resource(item.Ref).fieldOrNil(l.Group); l.Group != "" && (f == nil || f.Ref == "" || f.protected()) {
		return fmt.Errorf("Lines.Group is a link of %s", item.Ref)
	}
	for _, e := range []error{asked(r, o.Asks), fixed(r, o.Keeps), asked(child, l.Asks), fixed(child, l.Keeps)} {
		if e != nil {
			return e
		}
	}
	if p := o.Payments; p != nil {
		of := a.resource(p.Resource)
		if of == nil || a.config.Lines[p.Resource].Parent != o.Resource {
			return fmt.Errorf("%s are no lines of %s", p.Resource, o.Resource)
		}
		if f := of.fieldOrNil(p.Way); f == nil || f.Ref == "" || is(of, p.Amount, "number") == nil || len(a.config.Views[f.Ref][p.Scope]) == 0 {
			return fmt.Errorf("Payments need a way to pay, an amount and a view of the ways that need no connection")
		}
		if e := fixed(of, p.Keeps); e != nil {
			return e
		}
		if p.Cash != "" && (!slices.Contains(p.Keeps, p.Cash) || of.field(p.Cash).Type != "boolean") {
			return fmt.Errorf("Payments.Cash is a boolean among what is kept")
		}
	}
	return a.checkOfflineKept(o, link.Ref)
}
func (a *Engine) checkOfflineKept(o *Offline, session string) error {
	k := o.Kept
	r := a.resource(k.Resource)
	if r == nil || a.isLine(k.Resource) || k.Resource == o.Resource {
		return fmt.Errorf("Kept needs a list of its own")
	}
	for _, x := range []struct {
		name, kind, ref string
		optional        bool
	}{{k.Key, "string", "", false}, {k.Status, "string", "", false}, {k.At, "string", "", false}, {k.Reason, "string", "", true}, {k.Note, "string", "", true}, {k.Data, "string", "", false},
		{k.Amount, "number", "", false}, {k.Session, "integer", session, true}, {k.Person, "integer", a.config.IdentityResource, true}, {k.Record, "integer", o.Resource, true}} {
		f := r.fieldOrNil(x.name)
		if f == nil || f.Type != x.kind || f.Ref != x.ref || !f.Derived || f.Formula != "" || f.From != "" || f.Follows != "" || f.Optional != x.optional {
			return fmt.Errorf("%q of %s cannot keep what came in", x.name, k.Resource)
		}
	}
	if f := r.field(k.Key); !f.Unique {
		return fmt.Errorf("%s has to be unique", k.Key)
	}
	if f := r.fieldOrNil(k.Cash); k.Cash != "" && (f == nil || f.Type != "number" || !f.Derived || f.Formula != "") {
		return fmt.Errorf("%q cannot keep the cash", k.Cash)
	}
	if f := r.fieldOrNil(k.Day); k.Day != "" && (f == nil || f.Type != "date" || !f.Optional) {
		return fmt.Errorf("%q is no optional day", k.Day)
	}
	for _, v := range []string{k.Waiting, k.Booked, k.Aside} {
		if !slices.Contains(r.field(k.Status).Enum, v) {
			return fmt.Errorf("%q is no status of %s", v, k.Resource)
		}
	}
	d, ok := a.config.Actions[k.Book]
	if !ok || d.Resource != k.Resource || d.Set[k.Status] != k.Booked {
		return fmt.Errorf("Book is an action that sets %s to %s", k.Status, k.Booked)
	}
	if f := a.resource(o.Resource).fieldOrNil(k.Late); k.Late != "" && (f == nil || f.Type != "boolean" || !f.Derived || f.Default != false) {
		return fmt.Errorf("%q does not say that a record came late", k.Late)
	}
	return nil
}

// offlineHead is what the server signs once for a whole list of prices.
type offlineHead struct {
	Name    string `json:"name"`
	Made    string `json:"made"`
	Session int    `json:"session"`
	User    int    `json:"user"`
	Keeps   Row    `json:"keeps"`
	Mark    string `json:"mark"`
}

// offlineItem is one item in one unit, from a quantity on.
type offlineItem struct {
	ID    int     `json:"id"`
	Unit  int     `json:"unit"`
	From  float64 `json:"from"`
	Keeps Row     `json:"keeps"`
	Mark  string  `json:"mark"`
	// Usual is what a field that somebody fills in starts with.
	Usual Row `json:"usual,omitempty"`
}

// offlineWay is a way to pay.
type offlineWay struct {
	ID    int    `json:"id"`
	Keeps Row    `json:"keeps"`
	Mark  string `json:"mark"`
}

// offlineMark signs a part of the list. Each part names the head, so that a
// price of one company, till, session, person or day is worth nothing in
// another.
func (a *Engine) offlineMark(h offlineHead, kind string, parts any) (string, error) {
	key, e := a.main().serviceKey(true)
	if e != nil {
		return "", e
	}
	h.Mark = ""
	sum := hmac.New(sha256.New, []byte(strings.TrimSpace(key)))
	sum.Write(encode([]any{"offline", a.main().opt.Tenant, a.main().opt.Company, h, kind, parts}))
	return hex.EncodeToString(sum.Sum(nil)), nil
}
func (a *Engine) offlineTrue(h offlineHead, kind string, parts any, mark string) bool {
	want, e := a.offlineMark(h, kind, parts)
	return e == nil && hmac.Equal([]byte(want), []byte(mark))
}

// sells tells whether the caller may write such documents.
func (a *Engine) sells(o Offline) bool {
	return a.mayWrite(o.Resource, false, a.policy == nil) && a.permits(o.Action, true, a.policy == nil)
}

func (a *Engine) offlineHTTP(w http.ResponseWriter, r *http.Request) bool {
	name, ok := strings.CutPrefix(r.URL.Path, "/api/offline/")
	if !ok {
		return false
	}
	o, known := a.config.Offline[name]
	switch {
	case !known:
		http.NotFound(w, r)
	case r.Method == "GET":
		v, e := a.offlineList(name, o)
		result(w, v, e)
	case r.Method == "POST":
		in, e := parse(r)
		var v Row
		if e == nil {
			v, e = a.offlineTake(name, o, in)
		}
		result(w, v, e)
	default:
		w.WriteHeader(405)
	}
	return true
}

// offlineSessionOf is what the caller has open.
func (a *Engine) offlineSessionOf(o Offline) Row {
	full := a.writer()
	ref := full.resource(o.Resource).field(o.Session.Link).Ref
	r := full.resource(ref)
	for _, x := range full.state.where(ref, r.field(o.Session.Owner).Key, float64(a.actor.User)) {
		if full.eligible(Action{Resource: ref, Scope: o.Session.Open}, x) {
			return x
		}
	}
	return nil
}

// offlineList is everything a page needs to go on without a connection.
func (a *Engine) offlineList(name string, o Offline) (Row, error) {
	if !a.sells(o) {
		return nil, forbidden
	}
	session := a.offlineSessionOf(o)
	if session == nil {
		return Row{"name": name, "open": false, "waiting": 0}, nil
	}
	full := a.writer()
	r, child := full.resource(o.Resource), full.resource(o.Lines.Resource)
	h := offlineHead{Name: name, Made: a.now().Format(time.RFC3339), Session: num(session["id"]), User: a.actor.User, Keeps: Row{}}
	ref := child.field(o.Lines.Item).Ref
	of := full.resource(ref)
	var goods []Row
	for _, x := range full.state.all(ref) {
		if full.eligible(Action{Resource: ref, Scope: o.Lines.Scope}, x) {
			if goods = append(goods, x); len(goods) > mostOffline {
				return nil, fmt.Errorf("there are more than %d %s, which is too many to keep on a device", mostOffline, strings.ToLower(of.plural()))
			}
		}
	}
	lines, doc, e := a.offlinePrices(o, session, goods)
	if e != nil {
		return nil, e
	}
	for _, k := range o.Keeps {
		h.Keeps[k] = doc[r.field(k).Key]
	}
	if h.Mark, e = a.offlineMark(h, "head", nil); e != nil {
		return nil, e
	}
	codes := full.offlineCodes(ref, child, o)
	items := []Row{}
	for _, x := range goods {
		id := num(x["id"])
		out := Row{"id": id, "title": full.recordTitle(*of, x), "codes": codes[id], "group": nil}
		if o.Lines.Group != "" {
			out["group"] = x[of.field(o.Lines.Group).Key]
		}
		prices := []offlineItem{}
		for _, p := range lines[id] {
			if p.Mark, e = a.offlineMark(h, "item", []any{p.ID, p.Unit, p.From, p.Keeps}); e != nil {
				return nil, e
			}
			prices = append(prices, p)
		}
		out["prices"] = prices
		items = append(items, out)
	}
	out := Row{"name": name, "open": true, "head": h, "items": items, "days": o.Days, "now": a.now().Format(time.RFC3339Nano), "form": a.offlineForm(o), "waiting": a.offlineWaiting(o, num(session["id"]))}
	if o.Lines.Unit != "" {
		units := Row{}
		to := full.resource(child.field(o.Lines.Unit).Ref)
		for _, list := range lines {
			for _, p := range list {
				if x := full.state.find(to.Route, p.Unit); x != nil {
					units[fmt.Sprint(p.Unit)] = full.recordTitle(*to, x)
				}
			}
		}
		out["units"] = units
	}
	if o.Lines.Group != "" {
		groups := []Row{}
		to := full.resource(of.field(o.Lines.Group).Ref)
		for _, x := range full.state.all(to.Route) {
			if slices.ContainsFunc(items, func(i Row) bool { return i["group"] == x["id"] }) {
				groups = append(groups, Row{"id": x["id"], "title": full.recordTitle(*to, x)})
			}
		}
		out["groups"] = groups
	}
	if p := o.Payments; p != nil {
		ways := []Row{}
		pay := full.resource(p.Resource)
		to := full.resource(pay.field(p.Way).Ref)
		for _, x := range full.state.all(to.Route) {
			if !full.eligible(Action{Resource: to.Route, Scope: p.Scope}, x) {
				continue
			}
			way := offlineWay{ID: num(x["id"]), Keeps: Row{}}
			line := Row{pay.field(p.Way).Key: x["id"]}
			for _, k := range p.Keeps {
				way.Keeps[k] = full.usual(full.state, *pay, *pay.field(k), line)
			}
			if way.Mark, e = a.offlineMark(h, "way", []any{way.ID, way.Keeps}); e != nil {
				return nil, e
			}
			ways = append(ways, Row{"id": way.ID, "keeps": way.Keeps, "mark": way.Mark, "title": full.recordTitle(*to, x)})
		}
		out["ways"] = ways
	}
	return out, nil
}

// offlineCodes are the codes a scanner reads, for each item.
func (a *Engine) offlineCodes(ref string, child *Resource, o Offline) map[int][]Row {
	out := map[int][]Row{}
	for _, c := range a.config.Codes {
		r := a.resource(c.Resource)
		if r == nil || r.field(c.Field) == nil {
			continue
		}
		key := r.field(c.Field).Key
		about := r.fieldOrNil(c.About)
		packs := o.Lines.Unit != "" && child.field(o.Lines.Unit).Ref == c.Resource && about != nil && about.Ref == ref
		if c.Resource != ref && !packs {
			continue
		}
		for _, x := range a.state.all(c.Resource) {
			code := argString(x, key)
			if code == "" {
				continue
			}
			id, unit := num(x["id"]), 0
			if packs {
				id, unit = num(x[about.Key]), id
			}
			out[id] = append(out[id], Row{"code": code, "unit": unit})
		}
	}
	return out
}

// offlineForm tells the page which formulas there are. It works them out as the
// server does, and leaves out what it has no values for.
func (a *Engine) offlineForm(o Offline) Row {
	full := a.writer()
	shape := func(route string) []Row {
		out := []Row{}
		r := full.resource(route)
		for _, f := range r.Fields {
			if !numeric(&f) && f.Type != "boolean" || f.protected() || f.Private || f.Key == "id" || f.Key == "version" {
				continue
			}
			places := 6
			if f.Type == "integer" {
				places = 0
			} else if isMoney(f.Unit) {
				places = moneyScale(f.Unit)
			}
			x := Row{"name": f.Name, "places": places}
			if f.Formula != "" {
				x["formula"] = f.Formula
				if f.Minimum != nil {
					x["minimum"] = *f.Minimum
				}
				if f.Refusal != "" {
					x["refusal"] = f.Refusal
				}
			}
			if !f.Derived && f.Default != nil {
				x["default"] = f.Default
			}
			out = append(out, x)
		}
		return out
	}
	form := Row{"route": o.Resource, "fields": shape(o.Resource), "total": o.Total, "lines": Row{o.Lines.Resource: shape(o.Lines.Resource)}, "items": o.Lines, "asks": o.Asks}
	if o.Payments != nil {
		form["lines"].(Row)[o.Payments.Resource] = shape(o.Payments.Resource)
		form["payments"] = o.Payments
	}
	return form
}

// offlineWaiting counts what came in for a session and is not booked.
func (a *Engine) offlineWaiting(o Offline, session int) int {
	full := a.writer()
	r, n := full.resource(o.Kept.Resource), 0
	for _, x := range full.state.where(r.Route, r.field(o.Kept.Session).Key, float64(session)) {
		if x[r.field(o.Kept.Status).Key] == o.Kept.Waiting {
			n++
		}
	}
	return n
}

// offlineSold is a document as the browser sends it.
type offlineSold struct {
	Key  string      `json:"key"`
	At   string      `json:"at"`
	Head offlineHead `json:"head"`
	Asks Row         `json:"asks"`
	// Total is what the page asked for, and what somebody paid.
	Total    float64       `json:"total"`
	Lines    []offlineLine `json:"lines"`
	Payments []offlinePaid `json:"payments"`
	// Late is only set by the server.
	Late bool `json:"late,omitempty"`
}
type offlineLine struct {
	offlineItem
	Title    string  `json:"title"`
	Quantity float64 `json:"quantity"`
	Asks     Row     `json:"asks"`
}
type offlinePaid struct {
	offlineWay
	Amount float64 `json:"amount"`
}

// offlineEngine works for one person at one moment, so that the day, the time
// and the name on a document are those of when it was made.
func (a *Engine) offlineEngine(s State, user int, at time.Time, action string, o Offline) *Engine {
	root := a.main()
	b := &Engine{actor: Identity{User: user}, config: root.config, model: root.model, state: s, db: root.db, echo: root.echo, opt: Options{Now: func() time.Time { return at }}}
	// The session is known, and it can be closed by now.
	d := b.config.Actions[action]
	d.Choices = maps.Clone(d.Choices)
	delete(d.Choices, o.Session.Link)
	b.config.Actions = maps.Clone(b.config.Actions)
	b.config.Actions[action] = d
	return b
}

// offlinePrices lets the rules fill in a line for each item, in each unit and
// from each quantity where another price starts.
func (a *Engine) offlinePrices(o Offline, session Row, goods []Row) (map[int][]offlineItem, Row, error) {
	full := a.writer()
	r, child := full.resource(o.Resource), full.resource(o.Lines.Resource)
	from := full.resource(r.field(o.Session.Link).Ref)
	item, unit := child.field(o.Lines.Item), child.fieldOrNil(o.Lines.Unit)
	type ask struct {
		id, unit int
		many     float64
	}
	var doc Row
	try := func(list []ask) ([]Row, error) {
		in, lines := Row{}, []any{}
		for own, theirs := range o.Session.Gives {
			in[own] = session[from.field(theirs).Key]
		}
		for _, x := range list {
			line := map[string]any{item.Name: float64(x.id), o.Lines.Quantity: x.many}
			if x.unit > 0 {
				line[unit.Name] = float64(x.unit)
			}
			lines = append(lines, line)
		}
		in[o.Lines.Resource] = lines
		s := full.state.clone()
		s.draft = o.Resource
		x, e := full.applyDocument(&s, *r, 0, in, false, offlineAction)
		if e != nil {
			return nil, e
		}
		doc = maps.Clone(s.find(o.Resource, num(x["id"])))
		return full.lineRows(s, o.Lines.Resource, num(x["id"])), nil
	}
	out := map[int][]offlineItem{}
	type pair struct{ id, unit int }
	size, last := map[pair]float64{}, map[pair]offlineItem{}
	take := func(x ask, row Row) {
		p := offlineItem{ID: x.id, Unit: x.unit, From: x.many, Keeps: Row{}, Usual: Row{}}
		for _, k := range o.Lines.Keeps {
			p.Keeps[k] = row[child.field(k).Key]
		}
		for _, k := range o.Lines.Asks {
			if v := row[child.field(k).Key]; v != nil && len(child.field(k).sources()) > 0 {
				p.Usual[k] = v
			}
		}
		at := pair{x.id, x.unit}
		if x.many == 1 {
			// The first price counts below one as well.
			p.From, size[at] = 0, 1
			if o.Lines.Size != "" {
				if n, _ := row[child.field(o.Lines.Size).Key].(float64); n > 0 {
					size[at] = n
				}
			}
		} else if was, known := last[at]; !known || was.From >= p.From || string(encode([]Row{was.Keeps, was.Usual})) == string(encode([]Row{p.Keeps, p.Usual})) {
			return
		}
		last[at] = p
		out[x.id] = append(out[x.id], p)
	}
	fill := func(list []ask) {
		for part := range slices.Chunk(list, offlineBatch) {
			rows, e := try(part)
			for i, x := range part {
				if e == nil && len(rows) == len(part) {
					take(x, rows[i])
				} else if one, e := try([]ask{x}); e == nil && len(one) == 1 {
					// One item that cannot be sold does not keep the others back.
					take(x, one[0])
				}
			}
		}
	}
	var first []ask
	for _, x := range goods {
		first = append(first, ask{num(x["id"]), 0, 1})
		if unit != nil {
			for _, one := range full.offered(&full.state, *child, *unit, Row{item.Key: x["id"]}, full) {
				if n := num(one["id"]); n > 0 {
					first = append(first, ask{num(x["id"]), n, 1})
				}
			}
		}
	}
	fill(first)
	for _, step := range full.offlineStepsOf(child, o) {
		var more []ask
		for _, x := range first {
			if n := size[pair{x.id, x.unit}]; n > 0 && math.Ceil(step/n-tiny) > 1 {
				more = append(more, ask{x.id, x.unit, math.Ceil(step/n - tiny)})
			}
		}
		fill(more)
	}
	if doc == nil {
		if _, e := try(nil); e != nil {
			return nil, nil, e
		}
	}
	return out, doc, nil
}

// offlineStepsOf are the quantities from which another price can count.
func (a *Engine) offlineStepsOf(child *Resource, o Offline) []float64 {
	var out []float64
	for _, f := range child.Fields {
		if f.Infer == nil {
			continue
		}
		for theirs, ours := range f.Infer.Upto {
			if !slices.Contains(formulaNames(ours), o.Lines.Quantity) {
				continue
			}
			key := a.resource(f.Ref).field(theirs).Key
			for _, x := range a.state.all(f.Ref) {
				if n, _ := x[key].(float64); n > 0 && !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
	}
	slices.Sort(out)
	return out[:min(len(out), offlineSteps)]
}

// offlineTake receives a document that was made without a connection. It
// answers the same for one it knows already, and refuses only what no page
// can have sent.
func (a *Engine) offlineTake(name string, o Offline, in Row) (Row, error) {
	k := o.Kept
	if !a.sells(o) && !a.permits(k.Book, true, a.policy == nil) {
		return nil, forbidden
	}
	var x offlineSold
	raw := encode(in)
	if json.Unmarshal(raw, &x) != nil || !offlineKey.MatchString(x.Key) || len(x.Lines) == 0 || len(x.Lines) > offlineLines || len(x.Payments) > 50 {
		return nil, errors.New("this is not what the page sends")
	}
	root := a.main()
	r, list := root.resource(o.Resource), root.resource(k.Resource)
	known := func() Row {
		for _, y := range root.state.where(k.Resource, list.field(k.Key).Key, x.Key) {
			return Row{"key": x.Key, "status": y[list.field(k.Status).Key], "record": y[list.field(k.Record).Key], "reason": y[list.field(k.Reason).Key]}
		}
		for _, y := range root.state.where(o.Resource, r.field(o.Key).Key, x.Key) {
			// The connection broke after the server had saved it.
			return Row{"key": x.Key, "status": k.Booked, "record": y["id"], "reason": nil}
		}
		return nil
	}
	if out := known(); out != nil {
		return out, nil
	}
	now := a.now()
	odd := ""
	doubt := func(text string) { odd = cmp.Or(odd, text) }
	signed := x.Head.Name == name && a.offlineTrue(x.Head, "head", nil, x.Head.Mark)
	made, e := time.Parse(time.RFC3339, x.Head.Made)
	at, wrong := time.Parse(time.RFC3339Nano, x.At)
	switch {
	case !signed || e != nil:
		signed = false
		doubt("The prices did not come from this server for this session.")
	case wrong != nil || at.Before(made.Add(-offlineSlack)) || at.After(now.Add(offlineSlack)):
		doubt("The time on the device cannot be right.")
	case at.After(made.AddDate(0, 0, o.Days)):
		doubt("The prices were too old.")
	}
	if wrong != nil || at.After(now.Add(offlineSlack)) || at.Before(now.AddDate(-1, 0, 0)) {
		at = now
	}
	person, session := a.actor.User, Row(nil)
	from := root.resource(r.field(o.Session.Link).Ref)
	if signed {
		person = x.Head.User
		session = root.state.find(from.Route, x.Head.Session)
	} else if y := root.state.find(from.Route, x.Head.Session); y != nil && num(y[from.field(o.Session.Owner).Key]) == a.actor.User {
		// Somebody can still book it by hand in the session of who sends it.
		session = y
	}
	x.Late = session != nil && !root.eligible(Action{Resource: from.Route, Scope: o.Session.Open}, session)
	if x.Late && k.Late == "" {
		doubt("The session was closed before this arrived.")
	}
	if signed && session == nil {
		doubt("The session is not there any more.")
	}
	keep := func(s *State, status string, record any, reason, note string) error {
		x.At = at.UTC().Format(time.RFC3339Nano)
		values := Row{k.Key: x.Key, k.Status: status, k.At: at.UTC().Format(momentText), k.Data: string(encode(x)), k.Amount: math.Round(x.Total*1e4) / 1e4, k.Record: record, k.Person: float64(person)}
		if session != nil {
			values[k.Session] = session["id"]
		}
		if reason != "" {
			values[k.Reason] = clipped(reason, 400)
		}
		if note != "" {
			values[k.Note] = clipped(note, 1000)
		}
		if k.Cash != "" {
			values[k.Cash] = x.cash(o)
		}
		_, e := a.writer().applyOperation(s, *list, 0, values, true, "@workflow")
		return e
	}
	save := func(work func(*State) error) error {
		s := root.state.clone()
		if e := work(&s); e != nil {
			return e
		}
		return root.commit(s)
	}
	if odd == "" {
		e := save(func(s *State) error {
			record, note, e := a.offlineBook(s, o, x, at, person, session, false)
			if e != nil {
				return e
			}
			return keep(s, k.Booked, record, "", note)
		})
		if e == nil {
			return known(), nil
		}
		odd = e.Error()
	}
	if e := save(func(s *State) error { return keep(s, k.Waiting, nil, odd, "") }); e != nil {
		return nil, e
	}
	return known(), nil
}

// cash is what stayed in the drawer: the cash less the change.
func (x offlineSold) cash(o Offline) float64 {
	cash, all := 0.0, 0.0
	for _, p := range x.Payments {
		all += p.Amount
		if o.Payments != nil && p.Keeps[o.Payments.Cash] == true {
			cash += p.Amount
		}
	}
	return max(0, math.Round((cash-max(0, all-x.Total))*1e4)/1e4)
}

func clipped(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most-1]) + "…"
	}
	return text
}

// offlineBook saves the document and finishes it. By hand it books what the
// rules say now for everything whose price is in doubt.
func (a *Engine) offlineBook(s *State, o Offline, x offlineSold, at time.Time, person int, session Row, byHand bool) (any, string, error) {
	full := a.offlineEngine(*s, person, at, o.Action, o)
	r, child := full.resource(o.Resource), full.resource(o.Lines.Resource)
	from := full.resource(r.field(o.Session.Link).Ref)
	if session == nil {
		return nil, "", errors.New("the session is not known")
	}
	doubt := func(text string) error {
		if byHand {
			return nil
		}
		return errors.New(text)
	}
	signed := a.offlineTrue(x.Head, "head", nil, x.Head.Mark)
	in := Row{o.Key: x.Key}
	for own, theirs := range o.Session.Gives {
		in[own] = session[from.field(theirs).Key]
	}
	asks := func(into, given Row, allowed []string) {
		for _, name := range allowed {
			if v, ok := given[name]; ok && v != nil && v != "" {
				into[name] = v
			}
		}
	}
	asks(in, x.Asks, o.Asks)
	if signed {
		for _, name := range o.Keeps {
			in[name] = x.Head.Keeps[name]
		}
	}
	if o.Kept.Late != "" {
		in[o.Kept.Late] = x.Late
	}
	lines, notes := []any{}, []string{}
	for i, l := range x.Lines {
		line := map[string]any{o.Lines.Item: float64(l.ID), o.Lines.Quantity: l.Quantity}
		if o.Lines.Unit != "" && l.Unit > 0 {
			line[o.Lines.Unit] = float64(l.Unit)
		}
		asks(line, l.Asks, o.Lines.Asks)
		if signed && l.Quantity > 0 && l.Quantity >= l.From && a.offlineTrue(x.Head, "item", []any{l.ID, l.Unit, l.From, l.Keeps}, l.Mark) {
			for _, name := range o.Lines.Keeps {
				if v := l.Keeps[name]; v != nil {
					line[name] = v
				}
			}
		} else if e := doubt(fmt.Sprintf("The price on line %d did not come from this server.", i+1)); e != nil {
			return nil, "", e
		}
		lines = append(lines, line)
	}
	in[o.Lines.Resource] = lines
	if p := o.Payments; p != nil {
		paid := []any{}
		for _, y := range x.Payments {
			if !signed || !a.offlineTrue(x.Head, "way", []any{y.ID, y.Keeps}, y.Mark) {
				if e := doubt("One of the payments is not possible without a connection."); e != nil {
					return nil, "", e
				}
			}
			line := map[string]any{p.Way: float64(y.ID), p.Amount: y.Amount}
			paid = append(paid, line)
		}
		in[p.Resource] = paid
	}
	made, e := full.applyDocument(s, *r, 0, in, false, offlineAction)
	if e != nil {
		return nil, "", e
	}
	id := num(made["id"])
	if total, _ := s.find(o.Resource, id)[r.field(o.Total).Key].(float64); math.Abs(total-x.Total) > tiny {
		if e := doubt(fmt.Sprintf("The device asked for %s, and the server works out %s.", plain(x.Total), plain(total))); e != nil {
			return nil, "", e
		}
		notes = append(notes, fmt.Sprintf("The device asked for %s, and %s was booked.", plain(x.Total), plain(total)))
	}
	notes = append(notes, a.offlineChanged(o, x, child, session)...)
	full.state = *s
	run := Row{"id": float64(id), "version": s.find(o.Resource, id)["version"]}
	d := full.config.Actions[o.Action]
	for _, k := range d.Inputs {
		if k == o.Session.Link {
			run[k] = session["id"]
		} else if v := full.suggest(d, k, s.find(o.Resource, id)); v != nil {
			run[k] = v
		} else if !slices.Contains(d.Optional, k) {
			return nil, "", fmt.Errorf("%s asks for %s", d.Label, full.input(d, k).Label)
		}
	}
	if _, e = full.act(o.Action, run, true, s); e != nil {
		return nil, "", e
	}
	s.made = nil
	return float64(id), strings.Join(notes, "\n"), nil
}

// offlineChanged says which prices are different by now.
func (a *Engine) offlineChanged(o Offline, x offlineSold, child *Resource, session Row) []string {
	root := a.main()
	ref := child.field(o.Lines.Item).Ref
	var goods []Row
	for _, l := range x.Lines {
		if y := root.state.find(ref, l.ID); y != nil && !slices.ContainsFunc(goods, func(z Row) bool { return z["id"] == y["id"] }) {
			goods = append(goods, y)
		}
	}
	now, _, e := a.offlinePrices(o, session, goods)
	if e != nil {
		return nil
	}
	var out []string
	for _, l := range x.Lines {
		var at *offlineItem
		for i, y := range now[l.ID] {
			if y.Unit == l.Unit && y.From <= l.Quantity {
				at = &now[l.ID][i]
			}
		}
		if at == nil {
			continue
		}
		for _, name := range o.Lines.Keeps {
			f := child.field(name)
			if f.Type != "number" || f.Unit == "" && f.CurrencyField == "" || at.Keeps[name] == l.Keeps[name] || l.Keeps[name] == nil {
				continue
			}
			out = append(out, fmt.Sprintf("The %s of %s was %s, and is %s now.", strings.ToLower(f.Label), clipped(l.Title, 80), plain(l.Keeps[name]), plain(at.Keeps[name])))
		}
	}
	return out
}

// booksOffline has a document booked after all, by the action for that.
func (a *Engine) booksOffline(s *State, action string, id int) error {
	for _, name := range sortedKeys(a.config.Offline) {
		o := a.config.Offline[name]
		k := o.Kept
		if k.Book != action {
			continue
		}
		list := a.resource(k.Resource)
		y := s.find(k.Resource, id)
		var x offlineSold
		if json.Unmarshal([]byte(argString(y, list.field(k.Data).Key)), &x) != nil {
			return errors.New("this record cannot be read any more")
		}
		at, e := time.Parse(time.RFC3339Nano, x.At)
		if e != nil {
			return e
		}
		if day := ""; k.Day != "" {
			if day = argString(y, list.field(k.Day).Key); day != "" {
				if at, e = time.ParseInLocation(time.DateOnly+" 15:04", day+" 12:00", a.location()); e != nil {
					return e
				}
			}
		}
		link := a.resource(o.Resource).field(o.Session.Link)
		record, note, e := a.offlineBook(s, o, x, at, num(y[list.field(k.Person).Key]), s.find(link.Ref, num(y[list.field(k.Session).Key])), true)
		if e != nil {
			return e
		}
		values := Row{list.prefix() + "_version": s.find(k.Resource, id)["version"], k.Record: record}
		if note != "" {
			values[k.Note] = clipped(note, 1000)
		}
		if _, e = a.applyOperation(s, *list, id, values, false, action); e != nil {
			return e
		}
	}
	return nil
}
