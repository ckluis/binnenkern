package binnenkern

import (
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"io"
	"log"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Dealings let one company write in another one: an order here becomes a
// purchase there, and a payment here a payment there. Each company keeps a
// record of what it sent and received. That record waits when the other side
// cannot take something in, says why, and ties both documents together.
//
// The record of the sender is saved with the change that caused it. The other
// company is told afterwards, and as often as needed, but takes it in once.
type Dealings struct {
	DealingFields
	Rules map[string]Dealing
	// Through names the link that leads to the record another company knows,
	// such as from a bill to the shipment it is for.
	Through map[string]string `json:"Through,omitempty"`
}

// DealingFields names the resource that keeps the dealings, and its fields.
type DealingFields struct {
	Resource string
	// Company is the word of the other one. Way is Sent or Received.
	Company, Way, Rule, Status string
	// Record is the one here. List and Their name the one there, Title its
	// name, and Lines ties the lines of both.
	Record, List, Their, Title, Lines string
	// Why says what the other side has against it.
	Why string
	// Number is the dealing of the sender, and Content what it says, while it
	// waits here.
	Number, Content string
	// Person is who caused it, and Taker who took it in. Day replaces the
	// day of the document, when that one is closed.
	Person, Taker, Day string
	// Over tells that the two records no longer belong together.
	Over, At string
}

// Dealing is one thing that companies tell each other. It happens when a
// record comes into a view, and names one of the companies.
type Dealing struct {
	Label          string
	Resource, When string
	// With is the customer or supplier who is one of the companies.
	With string
	// Create makes a document there. In its values, $partner is this company
	// as a customer or supplier, $number the number of the record, and
	// $there.x the record of the other company that belongs to link x. Then
	// runs an action on the new document.
	Create *Rule  `json:"Create,omitempty"`
	Then   string `json:"Then,omitempty"`
	// Do runs the first of these actions that fits, on the record that
	// belongs to Of. Of is a link here, $partner, or empty for the record
	// itself. Set writes fields of that record instead.
	Do     []string   `json:"Do,omitempty"`
	Of     string     `json:"Of,omitempty"`
	Inputs Row        `json:"Inputs,omitempty"`
	Lines  []LineRule `json:"Lines,omitempty"`
	Set    Row        `json:"Set,omitempty"`
	// Marks changes the record here at the same time, and Declined does when the
	// other company declines.
	Marks    Row `json:"Marks,omitempty"`
	Declined Row `json:"Declined,omitempty"`
	// Ask leaves the decision to a person there.
	Ask bool `json:"Ask,omitempty"`
	// Day is the value with the date, which that person can change.
	Day string `json:"Day,omitempty"`
	// Ends takes the two records apart.
	Ends bool `json:"Ends,omitempty"`
}

// Partner tells which customer or supplier is one of the companies. Values
// describe a company, from its own record, when the other one does not know it.
type Partner struct {
	Field  string
	Values Row
	// Currency is the field for the currency of the partner. A new one starts
	// with that of the document.
	Currency string `json:",omitempty"`
}

const (
	dealSending  = "Sending"
	dealWaiting  = "Waiting"
	dealTaken    = "Taken"
	dealDone     = "Done"
	dealDeclined = "Declined"
	dealDropped  = "Dropped"
	dealSent     = "Sent"
	dealReceived = "Received"

	thereRef   = "$there."
	partnerRef = "$partner"
	numberRef  = "$number"
)

// parcel is what one company hands to another.
type parcel struct {
	From    string
	Number  int
	Rule    string
	Person  int
	Title   string
	Record  string
	Target  int            `json:",omitempty"`
	Partner map[string]Row `json:",omitempty"`
	Values  Row
	Lines   map[string][]Row `json:",omitempty"`
	// Of holds the line here that each new line comes from.
	Of map[string][]int `json:",omitempty"`
	// Money holds the currency of each amount.
	Money map[string]string `json:",omitempty"`
}

// dealAnswer is what became of it.
type dealAnswer struct {
	status, list, title, why, lines string
	their                           int
}

// dealer knows the fields by their keys.
type dealer struct {
	*Dealings
	r                                                                                                                 *Resource
	company, way, rule, status, record, list, their, title, lines, why, number, content, person, taker, day, over, at string
}

func (a *Engine) dealer() *dealer {
	if a.config.Companies == nil || a.config.Companies.Dealings == nil {
		return nil
	}
	c := a.config.Companies.Dealings
	r := a.main().resource(c.Resource)
	key := func(name string) string { return r.field(name).Key }
	return &dealer{c, r, key(c.Company), key(c.Way), key(c.Rule), key(c.Status), key(c.Record), key(c.List), key(c.Their), key(c.Title), key(c.Lines), key(c.Why), key(c.Number), key(c.Content), key(c.Person), key(c.Taker), key(c.Day), key(c.Over), key(c.At)}
}

// notTheirs refuses a decision about what another company wrote to a role that
// could not write the same here: a payment is for who books payments.
func (a *Engine) notTheirs(act Action, x Row) string {
	k := a.dealer()
	if a.policy == nil || k == nil || act.Resource != k.r.Route || act.Set[k.Status] != dealTaken && act.Set[k.Status] != dealDeclined {
		return ""
	}
	d := k.Rules[argString(a.main().state.find(k.r.Route, num(x["id"])), k.rule)]
	able, someone := false, false
	for role, p := range a.config.Policies {
		can := slices.ContainsFunc(p.Actions, func(name string) bool {
			act := a.config.Actions[name]
			return slices.Contains(d.Do, name) || d.Create != nil && act.Creates != nil && act.Creates.Create == d.Create.Create
		}) || d.Create != nil && slices.Contains(p.Create, d.Create.Create)
		someone = someone || can
		able = able || can && role == a.actor.Role
	}
	if able || !someone {
		return ""
	}
	return "This is for somebody who can do the same here."
}

// dealsOn tells whether other companies may have to hear about a record.
func (a *Engine) dealsOn(route string) bool {
	c := a.config.Companies
	if c == nil || c.Dealings == nil || a.main().group == nil && !a.main().follower() {
		return false
	}
	if route == c.Dealings.Resource {
		return true
	}
	for _, d := range c.Dealings.Rules {
		if d.Resource == route {
			return true
		}
	}
	return false
}

// dealt tells whether a transaction changed a dealing.
func (a *Engine) dealt(s State) bool {
	c := a.config.Companies
	return c != nil && c.Dealings != nil && len(s.touched[c.Dealings.Resource]) > 0
}

// makes is the kind of record that a dealing is about in the other company.
func (a *Engine) makes(d Dealing) (string, bool) {
	if d.Create != nil {
		return d.Create.Create, true
	}
	if len(d.Do) > 0 {
		if act := a.config.Actions[d.Do[0]]; act.Creates != nil {
			return act.Creates.Create, true
		}
		return a.config.Actions[d.Do[0]].Resource, false
	}
	return a.worksOn(d), false
}

// worksOn is the list there that Do and Set work on.
func (a *Engine) worksOn(d Dealing) string {
	if len(d.Do) > 0 {
		return a.config.Actions[d.Do[0]].Resource
	}
	for name := range d.Set {
		if r := a.dated(name); r != nil {
			return r.Route
		}
	}
	return ""
}

// pairs lists what belongs together in two companies.
func (a *Engine) pairs() map[[2]string]bool {
	out := map[[2]string]bool{}
	add := func(x, y string) { out[[2]string{x, y}], out[[2]string{y, x}] = true, true }
	for _, d := range a.config.Companies.Dealings.Rules {
		to, _ := a.makes(d)
		add(d.Resource, to)
		if d.Create != nil {
			for _, rule := range d.Create.Lines {
				if rule.Each != "" {
					add(rule.Each, rule.Into)
				}
			}
		}
	}
	return out
}

// tied tells whether a record of one list can belong to one of another list
// in the other company.
func (a *Engine) tied(pairs map[[2]string]bool, from, to string) bool {
	for range 4 {
		if pairs[[2]string{from, to}] {
			return true
		}
		f := a.resource(from).fieldOrNil(a.config.Companies.Dealings.Through[from])
		if f == nil {
			return false
		}
		from = f.Ref
	}
	return false
}

func (a *Engine) checkDealings() error {
	c := a.config.Companies
	for route, p := range c.Partners {
		r := a.resource(route)
		if r == nil || !slices.Contains(c.Shared, route) {
			return fmt.Errorf("Companies.Partners names %s, which is not shared", route)
		}
		if f := r.field(p.Field); f == nil || f.Type != "string" || !f.Optional || !f.Unique || f.Formula != "" || slices.Contains(c.Own[route], p.Field) {
			return fmt.Errorf("invalid field %q in Companies.Partners. It is an optional and unique text", p.Field)
		}
		if p.Currency != "" && !r.fieldOrNil(p.Currency).isCode() {
			return fmt.Errorf("%q in Companies.Partners is not a choice of currencies", p.Currency)
		}
		for name, v := range p.Values {
			if f := r.field(name); f == nil || name == p.Field || f.Ref != "" && !a.isShared(f.Ref) || !a.checkValue(f, v, nil, a.resource(c.Resource)) {
				return fmt.Errorf("invalid value %q in Companies.Partners", name)
			}
		}
	}
	if c.Dealings == nil {
		return nil
	}
	k := c.Dealings
	r := a.resource(k.Resource)
	if r == nil || a.isShared(k.Resource) || a.isLine(k.Resource) {
		return fmt.Errorf("Companies.Dealings needs a resource that every company has for itself")
	}
	kinds := map[string]string{k.Company: "string", k.Way: "string", k.Rule: "string", k.Status: "string", k.Record: "string", k.List: "string", k.Their: "integer", k.Title: "string", k.Lines: "string", k.Why: "string", k.Number: "integer", k.Content: "string", k.Person: "integer", k.Taker: "integer", k.Day: "date", k.Over: "boolean", k.At: "string"}
	if len(kinds) != 17 {
		return fmt.Errorf("every field of Companies.Dealings needs a field of its own")
	}
	for name, kind := range kinds {
		f := r.field(name)
		required := name == k.Company || name == k.Way || name == k.Rule || name == k.Status || name == k.Over
		if f == nil || f.Type != kind || !f.Derived || f.Formula != "" || f.protected() || f.Optional == required {
			return fmt.Errorf("invalid field %q in Companies.Dealings", name)
		}
	}
	if !slices.Equal(r.field(k.Way).Enum, []string{dealSent, dealReceived}) || !slices.Equal(r.field(k.Status).Enum, []string{dealSending, dealWaiting, dealTaken, dealDone, dealDeclined, dealDropped}) || !r.field(k.Record).Any || !r.field(k.Content).historyExcluded() {
		return fmt.Errorf("the fields of Companies.Dealings do not fit")
	}
	for _, name := range []string{k.Person, k.Taker} {
		if r.field(name).Ref != a.config.IdentityResource {
			return fmt.Errorf("invalid field %q in Companies.Dealings", name)
		}
	}
	for route, link := range k.Through {
		if f := a.resource(route).fieldOrNil(link); f == nil || f.Ref == "" {
			return fmt.Errorf("invalid link %q in Dealings.Through", link)
		}
	}
	pairs := a.pairs()
	for name, d := range k.Rules {
		if e := a.checkDealing(pairs, d); e != nil {
			return fmt.Errorf("dealing %s: %w", name, e)
		}
	}
	return nil
}

// isTold tells whether a company runs the action in another one.
func (a *Engine) isTold(action string) bool {
	c := a.config.Companies
	if c == nil || c.Dealings == nil {
		return false
	}
	for _, d := range c.Dealings.Rules {
		if slices.Contains(d.Do, action) || d.Then == action {
			return true
		}
	}
	return false
}

func (a *Engine) checkDealing(pairs map[[2]string]bool, d Dealing) error {
	c := a.config.Companies
	r := a.resource(d.Resource)
	if r == nil || a.isShared(d.Resource) || a.isLine(d.Resource) || d.Resource == c.Dealings.Resource || d.Label == "" || a.config.Views[d.Resource][d.When] == nil {
		return fmt.Errorf("Label, Resource and When are needed, and companies keep that list for themselves")
	}
	if f := a.linkPath(r, d.With); f == nil || c.Partners[f.Ref].Field == "" {
		return fmt.Errorf("With names a link to one of Companies.Partners")
	}
	ways := 0
	for _, yes := range []bool{d.Create != nil, len(d.Do) > 0, len(d.Set) > 0} {
		if yes {
			ways++
		}
	}
	if ways != 1 || d.Create != nil && d.Of+strings.Join(d.Do, "") != "" || len(d.Do) == 0 && len(d.Inputs)+len(d.Lines) > 0 || d.Create == nil && d.Then != "" {
		return fmt.Errorf("choose one of Create, Do and Set")
	}
	fits := func(to *Resource, name string, v any, from ...*Resource) error {
		f := to.fieldOrNil(name)
		if f == nil || !a.dealValue(pairs, f, v, from...) {
			return fmt.Errorf("invalid value %v for %q", v, name)
		}
		return nil
	}
	lines := func(rules []LineRule, parent string) error {
		for _, rule := range rules {
			from := a.lineSource(r, rule, nil)
			if a.config.Lines[rule.Into].Parent != parent || from == nil || len(rule.Inputs)+len(rule.Upto)+len(rule.Net)+len(rule.Until) > 0 || rule.Merge || rule.Parts != nil || rule.Spread+rule.Marks+rule.Most != "" {
				return fmt.Errorf("invalid lines for %q", rule.Into)
			}
			for name, v := range rule.Values {
				if e := fits(a.resource(rule.Into), name, v, from...); e != nil {
					return e
				}
			}
		}
		return nil
	}
	day := map[string]any{}
	switch {
	case d.Create != nil:
		w := d.Create
		to := a.resource(w.Create)
		if to == nil || a.isShared(w.Create) || a.isLine(w.Create) || w.Each+w.If+w.Scope+w.Marks+w.Fills != "" || len(w.First)+len(w.Match) > 0 || w.Split != nil {
			return fmt.Errorf("Create makes one record of a list that every company has for itself")
		}
		for name, v := range w.Values {
			if e := fits(to, name, v, r); e != nil {
				return e
			}
		}
		if e := lines(w.Lines, w.Create); e != nil {
			return e
		}
		if act, ok := a.config.Actions[d.Then]; d.Then != "" && (!ok || !act.unattended() || act.Resource != w.Create) {
			return fmt.Errorf("Then needs an action on the new record that asks for nothing")
		}
		day = w.Values
	case len(d.Do) > 0:
		for i, name := range d.Do {
			act, ok := a.config.Actions[name]
			if !ok || act.watched() || act.Event != "" || act.Extension != nil || act.Attach != nil || act.Resource != a.config.Actions[d.Do[0]].Resource || i > 0 && act.Creates != nil {
				return fmt.Errorf("a company cannot run %s in another one", name)
			}
			for input, v := range d.Inputs {
				if f := a.input(act, input); !slices.Contains(act.Inputs, input) || f == nil || !a.dealValue(pairs, f, v, r) {
					return fmt.Errorf("invalid input %q", input)
				}
			}
			if len(d.Lines) > 0 {
				if act.Creates == nil {
					return fmt.Errorf("%s has no lines", name)
				}
				if e := lines(d.Lines, act.Creates.Create); e != nil {
					return e
				}
			}
		}
		day = d.Inputs
	default:
		to := a.resource(a.worksOn(d))
		for name, v := range d.Set {
			if e := fits(to, name, v, r); e != nil {
				return e
			}
		}
	}
	if d.Create == nil {
		about := a.worksOn(d)
		if d.Of == partnerRef {
			if c.Partners[about].Field == "" || len(d.Do) == 0 {
				return fmt.Errorf("$partner is a customer or supplier")
			}
		} else {
			route := d.Resource
			if d.Of != "" {
				f := a.linkPath(r, d.Of)
				if f == nil || f.Ref == "" {
					return fmt.Errorf("invalid link %q in Of", d.Of)
				}
				route = f.Ref
			}
			if !a.tied(pairs, route, about) {
				return fmt.Errorf("no dealing ties %s to %s", route, about)
			}
		}
	}
	for _, values := range []Row{d.Marks, d.Declined} {
		for name, v := range values {
			if !a.checkValue(r.field(name), v, nil, r) {
				return fmt.Errorf("invalid value %q in Marks or Declined", name)
			}
		}
	}
	if d.Day != "" && day[d.Day] == nil {
		return fmt.Errorf("Day names one of the values")
	}
	return nil
}

// linkPath finds the field that a reference such as $inv_acc_fk leads to.
func (a *Engine) linkPath(r *Resource, ref string) *Field {
	first, next, related := strings.Cut(strings.TrimPrefix(ref, "$"), ".")
	f := r.fieldOrNil(first)
	if f != nil && related {
		f = a.resource(f.Ref).fieldOrNil(next)
	}
	if f == nil || !strings.HasPrefix(ref, "$") {
		return nil
	}
	return f
}

// dealValue checks a value for another company. A link has to mean the same there.
func (a *Engine) dealValue(pairs map[[2]string]bool, f *Field, v any, from ...*Resource) bool {
	ref, _ := v.(string)
	switch {
	case ref == partnerRef:
		return a.config.Companies.Partners[f.Ref].Field != ""
	case ref == numberRef:
		return f.Type == "string"
	case strings.HasPrefix(ref, thereRef):
		for _, r := range from {
			if own := a.linkPath(r, "$"+ref[len(thereRef):]); own != nil {
				to := f.Ref
				if own.Key == "id" {
					return a.tied(pairs, r.Route, to)
				}
				return own.Ref != "" && a.tied(pairs, own.Ref, to)
			}
		}
		return false
	}
	return a.checkValue(f, v, nil, from...) && (f.Ref == "" || v == nil || a.isShared(f.Ref))
}

// ownWord is how other companies call this one.
func (a *Engine) ownWord() string { return cmp.Or(a.opt.Company, "first") }

// allCompanies lists every company, as this one knows them.
func (a *Engine) allCompanies() []branch {
	root := a.main()
	if root.config.Companies == nil {
		return nil
	}
	list, first := root.state.Companies, ""
	prefix, home := root.opt.AppPrefix, root.config.AccountingCurrency
	if root.follower() {
		home = root.opt.home
		if names := root.first.names.Load(); names != nil {
			list, first = *names, *root.first.name.Load()
		}
		prefix = root.opt.group.main.opt.AppPrefix
	} else if len(list) > 0 {
		first = root.nameOfCompany()
	}
	if len(list) == 0 {
		return nil
	}
	out := []branch{{"first", first, "/" + prefix + "/", !root.follower(), home}}
	for _, c := range list {
		out = append(out, branch{c.Word, c.Name, "/" + c.Word + "/", c.Word == root.opt.Company, cmp.Or(c.Books, home)})
	}
	return out
}
func (a *Engine) nameOfOther(word string) string {
	for _, c := range a.allCompanies() {
		if c.Word == word {
			return c.Name
		}
	}
	return ""
}

// partnersKnown refuses a customer or supplier that is no company.
func (a *Engine) partnersKnown(s *State) error {
	c := a.config.Companies
	if c == nil {
		return nil
	}
	for route, p := range c.Partners {
		f := a.resource(route).field(p.Field)
		for id := range s.touched[route] {
			x, old := s.find(route, id), s.before(route, id)
			if x == nil || x[f.Key] == nil || old != nil && old[f.Key] == x[f.Key] {
				continue
			}
			if a.nameOfOther(argString(x, f.Key)) == "" {
				return fmt.Errorf("%s names no company of this workspace", f.Label)
			}
		}
	}
	return nil
}

// partner is the company that a record deals with, or nothing.
func (a *Engine) partner(s *State, d Dealing, x Row) string {
	r := a.resource(d.Resource)
	f := a.linkPath(r, d.With)
	id := num(a.valueOf(s, d.With, nil, record{r, x}))
	if id == 0 {
		return ""
	}
	y := s.find(f.Ref, id)
	if y == nil {
		return ""
	}
	word := argString(y, a.resource(f.Ref).field(a.config.Companies.Partners[f.Ref].Field).Key)
	if word == a.ownWord() || a.nameOfOther(word) == "" {
		return ""
	}
	return word
}

// ties lists the dealings that a record still has with a company.
func (a *Engine) ties(s *State, route string, id int, word string) []Row {
	k := a.dealer()
	var out []Row
	for _, x := range s.where(k.r.Route, k.record, joinRecord(route, id)) {
		if (word == "" || x[k.company] == word) && x[k.over] != true && x[k.status] != dealDropped {
			out = append(out, x)
		}
	}
	return out
}

// there finds the record of another company that belongs to one here. Until it
// arrived there, it is pending.
func (a *Engine) there(s *State, route string, id int, word, to string) (their int, pending bool) {
	k := a.dealer()
	for range 4 {
		if a.isLine(route) {
			l := a.config.Lines[route]
			if x := s.find(route, id); x != nil {
				for _, tie := range a.ties(s, l.Parent, num(x[a.resource(route).field(l.Link).Key]), word) {
					for _, pair := range strings.Fields(argString(tie, k.lines)) {
						if own, other, _ := strings.Cut(pair, ":"); own == strconv.Itoa(id) {
							return parseID(other), false
						}
					}
				}
			}
		} else {
			for _, tie := range a.ties(s, route, id, word) {
				if tie[k.list] == to && num(tie[k.their]) > 0 {
					return num(tie[k.their]), false
				}
				// What belongs to it may still lead there, such as a bill that comes
				// with the goods.
				if list := argString(tie, k.list); list != "" && list != to && a.leads(to, list) {
					pending = true
				}
				if d, ok := k.Rules[argString(tie, k.rule)]; ok && tie[k.way] == dealSent && tie[k.list] == nil && tie[k.status] != dealDeclined {
					if made, fresh := a.makes(d); fresh && made == to {
						pending = true
					}
				}
			}
			if pending {
				return 0, true
			}
		}
		f := a.resource(route).fieldOrNil(k.Through[route])
		x := s.find(route, id)
		if f == nil || x == nil || x[f.Key] == nil {
			return 0, false
		}
		route, id = f.Ref, num(x[f.Key])
	}
	return 0, false
}

// leads tells whether a list goes through another one to be known elsewhere.
func (a *Engine) leads(route, to string) bool {
	for range 4 {
		f := a.resource(route).fieldOrNil(a.config.Companies.Dealings.Through[route])
		if f == nil {
			return false
		}
		if route = f.Ref; route == to {
			return true
		}
	}
	return false
}

// subject is the record there that a dealing works on.
func (a *Engine) subject(s *State, d Dealing, x Row, word string) (their int, pending bool) {
	r := a.resource(d.Resource)
	route, id := d.Resource, num(x["id"])
	if d.Of != "" {
		route, id = a.linkPath(r, d.Of).Ref, num(a.valueOf(s, d.Of, nil, record{r, x}))
	}
	if id == 0 {
		return 0, false
	}
	return a.there(s, route, id, word, a.worksOn(d))
}

// handOver notes what other companies have to hear, in the transaction that
// changes the record.
func (a *Engine) handOver(s *State) error {
	c := a.config.Companies
	if c == nil || c.Dealings == nil || len(a.allCompanies()) == 0 {
		return nil
	}
	k := a.dealer()
	// One change can matter to several rules. Each sees what was there before.
	type told struct {
		r   *Resource
		id  int
		d   Dealing
		row Row
	}
	var news []told
	for _, name := range slices.Sorted(maps.Keys(k.Rules)) {
		d := k.Rules[name]
		r := a.resource(d.Resource)
		in := a.inView(r, d.When)
		for _, id := range slices.Sorted(maps.Keys(s.touched[d.Resource])) {
			x, old := s.find(d.Resource, id), s.before(d.Resource, id)
			if x == nil || !in(x) || old != nil && in(old) {
				continue
			}
			word := a.partner(s, d, x)
			if word == "" || word == a.echo {
				continue
			}
			to, fresh := a.makes(d)
			if fresh {
				if their, pending := a.there(s, d.Resource, id, word, to); their > 0 || pending {
					continue
				}
			}
			if d.Create == nil && d.Of != partnerRef {
				if their, pending := a.subject(s, d, x, word); their == 0 && !pending {
					continue
				}
			}
			row := Row{k.Company: word, k.Way: dealSent, k.Rule: name, k.Status: dealSending, k.Record: joinRecord(d.Resource, id), k.Over: false, k.At: a.now().UTC().Format(time.RFC3339)}
			if a.acting > 0 {
				row[k.Person] = float64(a.acting)
			}
			news = append(news, told{r, id, d, row})
		}
	}
	for _, n := range news {
		if _, e := a.applyOperation(s, *k.r, 0, n.row, false, keptAction); e != nil {
			return e
		}
		if e := a.markDeal(s, n.r, n.id, n.d.Marks); e != nil {
			return e
		}
	}
	return nil
}

// markDeal changes the record that a dealing is about.
func (a *Engine) markDeal(s *State, r *Resource, id int, marks Row) error {
	x := s.find(r.Route, id)
	if len(marks) == 0 || x == nil {
		return nil
	}
	values := Row{}
	for name, v := range marks {
		values[r.field(name).Key] = a.valueOf(s, v, nil, record{r, x})
	}
	_, e := a.settleRow(s, *r, id, values)
	return e
}

// pack writes down what a dealing says, from the records as they are now. It
// is not ready while something before it is still on its way.
func (a *Engine) pack(deal Row) (p *parcel, ready bool, e error) {
	k := a.dealer()
	word := argString(deal, k.company)
	d, ok := k.Rules[argString(deal, k.rule)]
	route, id := splitRecord(deal[k.record])
	s := &a.state
	x := s.find(route, id)
	if !ok || x == nil || route != d.Resource {
		return nil, true, fmt.Errorf("the record is gone")
	}
	r := a.resource(route)
	if !a.inView(r, d.When)(x) && !d.Ends {
		return nil, true, fmt.Errorf("the record changed again before this was handed over")
	}
	source := record{r, x}
	p = &parcel{From: a.ownWord(), Number: num(deal["id"]), Rule: argString(deal, k.rule), Person: num(deal[k.person]), Title: a.recordTitle(*r, x), Record: joinRecord(route, id), Values: Row{}, Partner: map[string]Row{}, Money: map[string]string{}}
	waits := false
	value := func(to string, name string, v any, from ...record) any {
		ref, _ := v.(string)
		switch {
		case ref == partnerRef:
			return ref
		case ref == numberRef:
			return numberOf(r, id)
		case strings.HasPrefix(ref, thereRef):
			for _, src := range from {
				f := a.linkPath(src.resource, "$"+ref[len(thereRef):])
				if f == nil {
					continue
				}
				list, at := f.Ref, num(a.valueOf(s, "$"+ref[len(thereRef):], nil, from...))
				if f.Key == "id" {
					list = src.resource.Route
				}
				if at == 0 {
					return nil
				}
				their, pending := a.there(s, list, at, word, a.resource(to).field(name).Ref)
				waits = waits || pending
				if their > 0 {
					return float64(their)
				}
				return nil
			}
			return nil
		}
		if f := a.resource(to).field(name); numeric(f) {
			if code, _ := a.valueCurrency(s, v, nil, from...); code != "" {
				p.Money[to+"/"+name] = code
			}
		}
		return a.valueOf(s, v, nil, from...)
	}
	lines := func(rules []LineRule) {
		for _, rule := range rules {
			if p.Lines == nil {
				p.Lines, p.Of = map[string][]Row{}, map[string][]int{}
			}
			if p.Lines[rule.Into] == nil && len(d.Do) > 0 {
				// No lines here is no lines there. The action would otherwise
				// choose some, such as the oldest invoices for a deposit.
				p.Lines[rule.Into] = []Row{}
			}
			for _, from := range a.lineRecords(s, source, rule, nil, nil) {
				line := Row{}
				for name, v := range rule.Values {
					line[name] = value(rule.Into, name, v, from...)
				}
				if n, _ := line[rule.Nonzero].(float64); rule.Nonzero != "" && n == 0 {
					continue
				}
				p.Lines[rule.Into] = append(p.Lines[rule.Into], line)
				p.Of[rule.Into] = append(p.Of[rule.Into], num(from[0].row["id"]))
			}
		}
	}
	values, to := d.Set, a.worksOn(d)
	switch {
	case d.Create != nil:
		values, to = d.Create.Values, d.Create.Create
		lines(d.Create.Lines)
	case len(d.Do) > 0:
		values = d.Inputs
		if made, fresh := a.makes(d); fresh {
			to = made
		}
		lines(d.Lines)
	}
	for name, v := range values {
		at := to
		if a.resource(at).field(name) == nil {
			at = a.worksOn(d)
		}
		p.Values[name] = value(at, name, v, source)
	}
	if d.Create == nil && d.Of != partnerRef {
		var pending bool
		if p.Target, pending = a.subject(s, d, x, word); p.Target == 0 && !pending {
			return nil, true, fmt.Errorf("the other company has nothing that belongs to it")
		}
		waits = waits || p.Target == 0
	}
	own := a.resource(a.config.Companies.Resource)
	about := Row{}
	for _, y := range a.state.all(own.Route) {
		about = y
	}
	for list, partner := range a.config.Companies.Partners {
		one := Row{partner.Field: a.ownWord()}
		for name, v := range partner.Values {
			if one[name] = a.valueOf(s, v, nil, record{own, about}); v == "$me" {
				one[name] = nil
				if p.Person > 0 {
					one[name] = float64(p.Person)
				}
			}
		}
		if partner.Currency != "" {
			one[partner.Currency] = a.config.AccountingCurrency
			if codes := slices.Compact(slices.Sorted(maps.Values(p.Money))); len(codes) == 1 {
				one[partner.Currency] = codes[0]
			}
		}
		a.resource(list).usual(one)
		p.Partner[list] = one
	}
	return p, !waits, nil
}

// findPartner is the customer or supplier who stands for a company here.
func (a *Engine) findPartner(route, word string) int {
	f := a.resource(route).field(a.config.Companies.Partners[route].Field)
	for _, x := range a.state.where(route, f.Key, word) {
		return num(x["id"])
	}
	return 0
}

// wantsPartner lists the lists in which a dealing needs the sender.
func (a *Engine) wantsPartner(d Dealing) []string {
	var out []string
	see := func(to *Resource, values Row) {
		for name, v := range values {
			if f := to.fieldOrNil(name); v == partnerRef && f != nil && !slices.Contains(out, f.Ref) {
				out = append(out, f.Ref)
			}
		}
	}
	if d.Create != nil {
		see(a.resource(d.Create.Create), d.Create.Values)
		for _, rule := range d.Create.Lines {
			see(a.resource(rule.Into), rule.Values)
		}
	}
	if d.Of == partnerRef {
		out = append(out, a.worksOn(d))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// again tells that a failure has nothing to do with the document.
func again(e error) bool {
	var no refused
	if errors.As(e, &no) || errors.Is(e, forbidden) || errors.Is(e, missing) {
		return false
	}
	return errors.Is(e, conflict) || errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled) || distantFault(e)
}

// distantFault tells that the database could not be reached, or was busy.
func distantFault(e error) bool {
	var said *pgconn.PgError
	if errors.As(e, &said) {
		return slices.Contains([]string{"08", "40", "53", "55", "57", "58"}, said.Code[:min(2, len(said.Code))])
	}
	var line net.Error
	return errors.As(e, &line) || errors.Is(e, driver.ErrBadConn) || errors.Is(e, sql.ErrConnDone) || errors.Is(e, sql.ErrTxDone) || errors.Is(e, io.ErrUnexpectedEOF)
}

// takeIn writes what another company handed over. The caller may write here.
// Asked twice, it answers what it did the first time.
func (a *Engine) takeIn(p *parcel, take Row) (dealAnswer, error) {
	k := a.dealer()
	d, ok := k.Rules[p.Rule]
	if take == nil {
		for _, x := range a.state.where(k.r.Route, k.number, float64(p.Number)) {
			if x[k.way] == dealReceived && x[k.company] == p.From {
				return a.answerOf(x), nil
			}
		}
	}
	id := 0
	if take != nil {
		id = num(take["id"])
	}
	// put writes the record of this dealing into the same transaction.
	put := func(s *State, status, why, list string, their int, lines string) error {
		values := Row{k.Company: p.From, k.Way: dealReceived, k.Rule: p.Rule, k.Status: status, k.Number: float64(p.Number), k.Title: cut(p.Title, cmp.Or(k.r.field(k.Title).Limit, 250)), k.Over: false}
		values[k.List], values[k.Their] = splitPair(p.Record)
		if p.Person > 0 {
			values[k.Person] = float64(p.Person)
		}
		values[k.Why], values[k.Content], values[k.Record], values[k.Lines] = nil, nil, nil, nil
		if why != "" {
			values[k.Why] = cut(why, cmp.Or(k.r.field(k.Why).Limit, 250))
		}
		if their > 0 {
			values[k.Record] = joinRecord(list, their)
		}
		if lines != "" {
			values[k.Lines] = lines
		}
		if status == dealWaiting {
			text, e := json.Marshal(p)
			if e != nil {
				return e
			}
			if limit := k.r.field(k.Content).Limit; limit > 0 && utf8.RuneCount(text) > limit {
				return fmt.Errorf("this has too many lines to keep")
			}
			values[k.Content] = string(text)
		}
		if id == 0 {
			values[k.At] = a.now().UTC().Format(time.RFC3339)
		} else {
			values[k.r.prefix()+"_version"] = s.find(k.r.Route, id)["version"]
		}
		_, e := a.applyOperation(s, *k.r, id, values, false, keptAction)
		return e
	}
	wait := func(why string) (dealAnswer, error) {
		s := a.state.clone()
		e := put(&s, dealWaiting, why, "", 0, "")
		if e == nil {
			e = a.commit(s)
		}
		return dealAnswer{status: dealWaiting, why: why}, e
	}
	if !ok {
		return wait("This workspace no longer knows this kind of dealing.")
	}
	if d.Ask && take == nil {
		return wait("")
	}
	a.echo, a.acting = p.From, p.Person
	defer func() { a.echo, a.acting = "", 0 }()
	if take != nil {
		if who := num(take[k.taker]); who > 0 {
			a.acting = who
		}
		if day := take[k.day]; day != nil && d.Day != "" {
			p.Values = maps.Clone(p.Values)
			p.Values[d.Day] = day
		}
	}
	out, e := a.carryOut(p, d, put)
	if e == nil || again(e) {
		return out, e
	}
	why := e.Error()
	if errors.Is(e, forbidden) && a.acting == 0 {
		why = "Nobody started this in person, and here somebody has to. Take it in yourself."
	}
	return wait(sentence(why))
}

func splitPair(record string) (any, any) {
	route, id := splitRecord(record)
	return route, float64(id)
}

func sentence(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	s = strings.ToUpper(string(first)) + s[size:]
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "?") {
		s += "."
	}
	return s
}

// carryOut makes the document or runs the action, with the dealing next to it.
func (a *Engine) carryOut(p *parcel, d Dealing, put func(s *State, status, why, list string, their int, lines string) error) (dealAnswer, error) {
	partners := map[string]float64{}
	for _, route := range a.wantsPartner(d) {
		id := a.findPartner(route, p.From)
		if id == 0 {
			s := a.state.clone()
			x, e := a.applyDocument(&s, *a.resource(route), 0, maps.Clone(p.Partner[route]), false, "@workflow")
			if e == nil {
				e = a.commit(s)
			}
			if e != nil {
				return dealAnswer{}, fmt.Errorf("%s is not among the %s yet, and could not be added: %w", a.nameOfOther(p.From), strings.ToLower(label(route)), e)
			}
			id = num(x["id"])
		}
		partners[route] = float64(id)
	}
	fill := func(to *Resource, values Row) Row {
		values = maps.Clone(values)
		for name, v := range values {
			if f := to.field(name); v == partnerRef && f != nil {
				values[name] = partners[f.Ref]
			}
		}
		return values
	}
	who := a.as(Identity{User: a.acting, Role: "admin"})
	// An amount means nothing in another currency.
	same := func(s *State, route string, id int) error {
		check := func(at string, x Row) error {
			r := a.resource(at)
			for key, code := range p.Money {
				list, name, _ := strings.Cut(key, "/")
				f := r.field(name)
				if list != at || f == nil || decimal(x[f.Key]).Sign() == 0 {
					continue
				}
				here := f.Unit
				if f.CurrencyField != "" {
					here = a.currencyOf(*r, f.CurrencyField, x)
				}
				if isMoney(here) && here != code {
					return fmt.Errorf("%s is in %s here, and in %s there", f.Label, here, code)
				}
			}
			return nil
		}
		if e := check(route, s.find(route, id)); e != nil {
			return e
		}
		for _, into := range a.linesOf(route) {
			for _, x := range a.lineRows(*s, into, id) {
				if e := check(into, x); e != nil {
					return e
				}
			}
		}
		return nil
	}
	ends := func(s *State, route string, id int) error {
		if !d.Ends {
			return nil
		}
		return a.endTies(s, route, id, p.From)
	}
	out := dealAnswer{status: dealDone}
	if d.Create != nil {
		to := a.resource(d.Create.Create)
		values := fill(to, p.Values)
		to.usual(values)
		for into, list := range p.Lines {
			child := a.resource(into)
			lines := make([]Row, 0, len(list))
			for _, line := range list {
				line = fill(child, line)
				child.usual(line)
				lines = append(lines, line)
			}
			values[into] = lines
		}
		s := a.state.clone()
		w := who.writer()
		x, e := w.applyDocument(&s, *to, 0, values, false, "@workflow")
		if e != nil {
			return out, e
		}
		id := num(x["id"])
		if e = same(&s, to.Route, id); e != nil {
			return out, e
		}
		if d.Then != "" {
			act := a.config.Actions[d.Then]
			if x = s.find(to.Route, id); !a.eligible(act, x) {
				return out, refused{conflict, a.refusalOf(act, x)}
			}
			if _, e = w.runOn(&s, to, x, d.Then, nil); e != nil {
				return out, e
			}
		}
		var here, there []string
		for _, rule := range d.Create.Lines[:min(1, len(d.Create.Lines))] {
			for i, line := range a.lineRows(s, rule.Into, id) {
				if i < len(p.Of[rule.Into]) {
					mine, theirs := strconv.Itoa(num(line["id"])), strconv.Itoa(p.Of[rule.Into][i])
					here, there = append(here, mine+":"+theirs), append(there, theirs+":"+mine)
				}
			}
		}
		if e = put(&s, dealDone, "", to.Route, id, strings.Join(here, " ")); e != nil {
			return out, e
		}
		out.list, out.their, out.title, out.lines = to.Route, id, a.recordTitle(*to, s.find(to.Route, id)), strings.Join(there, " ")
		return out, a.commit(s)
	}
	to := a.resource(a.worksOn(d))
	id := p.Target
	if d.Of == partnerRef {
		id = int(partners[to.Route])
	}
	x := a.state.find(to.Route, id)
	if x == nil {
		return out, fmt.Errorf("the record is gone")
	}
	if len(d.Set) > 0 {
		s := a.state.clone()
		values := fill(to, p.Values)
		values[to.prefix()+"_version"] = x["version"]
		_, e := who.writer().applyOperation(&s, *to, id, values, false, "@workflow")
		if e == nil {
			e = put(&s, dealDone, "", to.Route, id, "")
		}
		if e == nil {
			e = ends(&s, to.Route, id)
		}
		out.list, out.their, out.title = to.Route, id, a.recordTitle(*to, x)
		if e != nil {
			return out, e
		}
		return out, a.commit(s)
	}
	name, why := "", ""
	for _, one := range d.Do {
		if no := who.unavailable(one, x, true); no == "" {
			name = one
			break
		} else if why == "" {
			why = no
		}
	}
	if name == "" {
		return out, refused{conflict, why}
	}
	act := a.config.Actions[name]
	in := Row{"id": float64(id), "version": x["version"]}
	given := fill(to, p.Values)
	for _, key := range act.Inputs {
		if v, ok := given[key]; ok && v != nil {
			in[key] = v
		} else if v := who.suggestWith(act, key, x, given); v != nil && (!slices.Contains(act.Optional, key) || act.Choices[key].First) {
			in[key] = v
		}
	}
	for into, list := range p.Lines {
		rows := make([]any, 0, len(list))
		for _, line := range list {
			rows = append(rows, map[string]any(line))
		}
		in[into] = rows
	}
	a.also = func(s *State) error {
		list, their := to.Route, id
		if act.Creates != nil {
			list, their = act.Creates.Create, s.made[act.Creates.Create]
		}
		if e := same(s, list, their); e != nil {
			return e
		}
		if e := put(s, dealDone, "", list, their, ""); e != nil {
			return e
		}
		r := a.resource(list)
		out.list, out.their, out.title = list, their, a.recordTitle(*r, s.find(list, their))
		return ends(s, to.Route, id)
	}
	defer func() { a.also = nil }()
	_, e := who.act(name, in, true, nil)
	return out, e
}

// endTies takes a record apart from the one of another company.
func (a *Engine) endTies(s *State, route string, id int, word string) error {
	k := a.dealer()
	for _, tie := range a.ties(s, route, id, word) {
		if _, e := a.settleRow(s, *k.r, num(tie["id"]), Row{k.over: true}); e != nil {
			return e
		}
	}
	return nil
}

// answerOf reads what became of something this company received.
func (a *Engine) answerOf(x Row) dealAnswer {
	k := a.dealer()
	out := dealAnswer{status: argString(x, k.status), why: argString(x, k.why)}
	if out.status == dealTaken {
		out.status = dealWaiting
	}
	if out.list, out.their = splitRecord(x[k.record]); out.their > 0 {
		r := a.resource(out.list)
		out.title = a.recordTitle(*r, a.state.find(out.list, out.their))
		var lines []string
		for _, pair := range strings.Fields(argString(x, k.lines)) {
			mine, theirs, _ := strings.Cut(pair, ":")
			lines = append(lines, theirs+":"+mine)
		}
		out.lines = strings.Join(lines, " ")
	}
	return out
}

// learn writes the answer next to what this company sent.
func (a *Engine) learn(id int, got dealAnswer) error {
	k := a.dealer()
	x := a.state.find(k.r.Route, id)
	if x == nil || x[k.status] == dealDone || x[k.status] == dealDropped {
		return nil
	}
	values := Row{k.r.prefix() + "_version": x["version"], k.Status: got.status, k.Why: nil}
	if got.why != "" {
		values[k.Why] = cut(got.why, cmp.Or(k.r.field(k.Why).Limit, 250))
	}
	if got.their > 0 {
		values[k.List], values[k.Their], values[k.Title] = got.list, float64(got.their), cut(got.title, cmp.Or(k.r.field(k.Title).Limit, 250))
	}
	if got.lines != "" {
		values[k.Lines] = got.lines
	}
	if x[k.status] == got.status && argString(x, k.why) == got.why {
		return nil
	}
	s := a.state.clone()
	if _, e := a.applyOperation(&s, *k.r, id, values, false, keptAction); e != nil {
		return e
	}
	d := k.Rules[argString(x, k.rule)]
	route, own := splitRecord(x[k.record])
	if got.status == dealDeclined {
		if e := a.markDeal(&s, a.resource(route), own, d.Declined); e != nil {
			return e
		}
	}
	if d.Ends && got.status == dealDone {
		if e := a.endTies(&s, route, own, argString(x, k.company)); e != nil {
			return e
		}
	}
	return a.commit(s)
}

// openDealings are those that still wait for something.
func (a *Engine) openDealings() (taken, sent []Row) {
	k := a.dealer()
	for _, x := range a.state.where(k.r.Route, k.status, dealTaken) {
		taken = append(taken, maps.Clone(x))
	}
	for _, status := range []string{dealSending, dealWaiting} {
		for _, x := range a.state.where(k.r.Route, k.status, status) {
			if x[k.way] == dealSent {
				sent = append(sent, maps.Clone(x))
			}
		}
	}
	slices.SortFunc(sent, func(x, y Row) int { return num(x["id"]) - num(y["id"]) })
	return
}

// carryOver tells the companies what they have to hear from each other. It
// holds one of them at a time.
func (g *group) carryOver() (e error) {
	g.dealing.Lock()
	defer g.dealing.Unlock()
	g.busy.Store(true)
	defer g.busy.Store(false)
	for range 20 {
		if g.late() || !g.waiting.Swap(false) {
			return nil
		}
		if e = g.carryOnce(); e != nil {
			g.waiting.Store(true)
			g.rest.Store(time.Now().Add(10 * time.Second).UnixNano())
			return e
		}
	}
	return nil
}

// late tells whether a pass has no time left for this.
func (g *group) late() bool { return !g.until.IsZero() && time.Now().After(g.until) }

// begins gives two companies in a pass their turn after they opened. On a slow
// machine that can take all the time there was, and at every pass again.
func (g *group) begins() {
	if g.until.IsZero() || g.started {
		return
	}
	g.started = true
	if at := time.Now().Add(outsideTurn); at.After(g.until) {
		g.until = at
	}
}

func (g *group) carryOnce() error {
	list, e := g.listed()
	if e != nil || len(list) == 0 {
		return e
	}
	all := map[string]*Engine{"first": g.main}
	words := []string{"first"}
	var failed error
	for _, c := range list {
		if g.only != nil && !slices.Contains(g.only, c.Word) {
			continue
		}
		m, _, e := g.member(c.Word)
		if e != nil {
			// The others need not wait for one that does not open.
			failed = errors.Join(failed, e)
			continue
		}
		all[c.Word] = m
		words = append(words, c.Word)
	}
	g.begins()
	work := func(a *Engine, do func() error) error {
		done, e := a.beginDecision()
		if e != nil {
			return e
		}
		defer done()
		a.principal, a.origin = "companies", "dealings"
		return steady(do)
	}
	one := func(word string) error {
		a := all[word]
		free, e := a.look(!a.distant())
		if e != nil {
			return e
		}
		taken, sent := a.openDealings()
		free()
		k := a.dealer()
		for _, x := range taken {
			if g.late() {
				g.waiting.Store(true)
				return nil
			}
			e = work(a, func() error {
				now := a.state.find(k.r.Route, num(x["id"]))
				if now == nil || now[k.status] != dealTaken {
					return nil
				}
				p := &parcel{}
				if e := json.Unmarshal([]byte(argString(now, k.content)), p); e != nil {
					return e
				}
				_, e := a.takeIn(p, now)
				return e
			})
			if e != nil {
				return e
			}
			g.waiting.Store(true)
		}
		// What one company cannot take in waits, and so does all that comes after
		// it for the same one. The others go on.
		var failed error
		stuck := map[string]bool{}
		for _, x := range sent {
			if g.late() {
				g.waiting.Store(true)
				return failed
			}
			to := argString(x, k.company)
			id, other := num(x["id"]), all[to]
			if other == nil || stuck[to] {
				continue
			}
			var p *parcel
			ready, problem := true, error(nil)
			if x[k.status] == dealSending {
				free, e := a.look(!a.distant())
				if e != nil {
					return errors.Join(failed, e)
				}
				problem = steady(func() (e error) {
					p, ready, e = a.pack(x)
					return
				})
				free()
				if problem != nil && again(problem) {
					return errors.Join(failed, problem)
				}
				if !ready {
					continue
				}
			}
			got := dealAnswer{status: dealDropped}
			if problem != nil {
				got.why = sentence(problem.Error())
			} else if p != nil {
				e = work(other, func() (e error) {
					other.principal, other.origin = "companies", p.From+": "+p.Rule
					got, e = other.takeIn(p, nil)
					return
				})
			} else {
				free, e = other.look(!other.distant())
				if e == nil {
					o := other.dealer()
					got.status = ""
					for _, y := range other.state.where(o.r.Route, o.number, float64(id)) {
						if y[o.way] == dealReceived && y[o.company] == word {
							got = other.answerOf(y)
						}
					}
					free()
				}
			}
			if e != nil {
				failed, stuck[to] = errors.Join(failed, e), true
				continue
			}
			if got.status == "" || got.status == x[k.status] && got.why == argString(x, k.why) {
				continue
			}
			if e = work(a, func() error { return a.learn(id, got) }); e != nil {
				return errors.Join(failed, e)
			}
		}
		return failed
	}
	for _, word := range words {
		if g.only != nil && !slices.Contains(g.only, word) {
			continue
		}
		// What goes wrong in one company keeps the others from nothing.
		failed = errors.Join(failed, steady(func() error { return one(word) }))
	}
	return failed
}

// startDealings looks after what is still on its way, also after a restart.
func (g *group) startDealings() {
	if g.main.config.Companies.Dealings == nil {
		return
	}
	g.waiting.Store(true)
	g.wake, g.stop, g.done = make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(g.done)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		n := 0
		for {
			select {
			case <-g.stop:
				return
			case <-g.wake:
			case <-tick.C:
				// Another server may have left something.
				if n++; n%60 == 0 {
					g.waiting.Store(true)
				}
			}
			g.catchUp()
		}
	}()
}

// catchUp does the same before somebody reads, unless it just failed. While it
// is being done already, the reader waits for that.
func (g *group) catchUp() {
	if g.wake == nil || !g.busy.Load() && !g.waiting.Load() || time.Now().UnixNano() < g.rest.Load() {
		return
	}
	if e := steady(g.carryOver); e != nil {
		log.Printf("Between companies: %v", e)
	}
}

// stir is called when a dealing changed.
func (g *group) stir() {
	if g == nil || g.wake == nil {
		return
	}
	g.waiting.Store(true)
	select {
	case g.wake <- struct{}{}:
	default:
	}
}

// deal is a dealing as a page shows it. Number and Link are the record over
// there, Here and HereLink the one in this company.
type deal struct {
	ID                                                                          int
	Word, Company, Label, Status, Number, Title, Link, Why, Way, Here, HereLink string
	// Dated says that whoever takes it in may choose another day.
	Dated bool
	// About is the record here that it changes, as long as it waits.
	About, AboutLink string
	Values           []dealValue
	Lines            []dealLines
}

// dealValue is something that came along.
type dealValue struct {
	Name  string
	Value any
}

// dealLines are lines that came along, with the fields a person may read.
type dealLines struct {
	Route string
	Rows  []Row
}

func (v *view) dealOf(k *dealer, x Row) (one deal) {
	a := v.a.main()
	d := k.Rules[argString(x, k.rule)]
	one = deal{ID: num(x["id"]), Word: argString(x, k.company), Status: argString(x, k.status), Title: argString(x, k.title), Why: argString(x, k.why), Way: argString(x, k.way), Label: d.Label, Dated: d.Day != ""}
	one.Company = a.nameOfOther(one.Word)
	if route, id := splitRecord(x[k.record]); a.resource(route) != nil && id > 0 {
		one.Here = numberOf(a.resource(route), id)
		if v.a.reads(route, id) {
			one.HereLink = v.a.recordPath(route, id)
		}
	}
	if r, their := a.resource(argString(x, k.list)), num(x[k.their]); r != nil && their > 0 {
		one.Number = numberOf(r, their)
		for _, p := range v.a.places(v.a.actor) {
			if p.Word == one.Word {
				if path := a.recordPath(r.Route, their); path != "" {
					one.Link = p.Address + strings.TrimPrefix(path, "/")
				}
			}
		}
	}
	return one
}

// dealingOf is one dealing with the lines that wait to be taken in.
func (v *view) dealingOf(id any) *deal {
	a := v.a.main()
	k := a.dealer()
	if k == nil || !v.a.reads(k.r.Route, num(id)) {
		return nil
	}
	x := a.state.find(k.r.Route, num(id))
	one := v.dealOf(k, x)
	p := parcel{}
	if text := argString(x, k.content); text != "" && json.Unmarshal([]byte(text), &p) == nil {
		d := k.Rules[p.Rule]
		if at := a.worksOn(d); at != "" && p.Target > 0 && v.a.reads(at, p.Target) {
			one.About, one.AboutLink = numberOf(a.resource(at), p.Target), v.a.recordPath(at, p.Target)
		}
		made, _ := a.makes(d)
		for _, name := range slices.Sorted(maps.Keys(p.Values)) {
			for _, route := range []string{made, a.worksOn(d)} {
				if r := v.a.resource(route); r != nil && r.field(name) != nil {
					if value := p.Values[name]; value != nil && value != "" && value != partnerRef {
						one.Values = append(one.Values, dealValue{name, value})
					}
					break
				}
			}
		}
		for _, route := range slices.Sorted(maps.Keys(p.Lines)) {
			r := v.a.resource(route)
			if r == nil || len(p.Lines[route]) == 0 {
				continue
			}
			sheet := dealLines{Route: route}
			for _, line := range p.Lines[route] {
				row := Row{}
				for name, value := range line {
					if r.field(name) != nil {
						row[name] = value
					}
				}
				sheet.Rows = append(sheet.Rows, row)
			}
			one.Lines = append(one.Lines, sheet)
		}
	}
	return &one
}

// dealsWith lists what other companies know about a record.
func (v *view) dealsWith(route string, id any) []deal {
	a := v.a.main()
	k := a.dealer()
	if k == nil || !v.a.reads(route, num(id)) {
		return nil
	}
	var out []deal
	seen := map[string]bool{}
	for _, x := range slices.Backward(a.state.where(k.r.Route, k.record, joinRecord(route, num(id)))) {
		one := v.dealOf(k, x)
		if x[k.over] == true {
			continue
		}
		if one.Number != "" {
			if seen[one.Word+one.Number] {
				continue
			}
			seen[one.Word+one.Number] = true
		} else if one.Status == dealDone || one.Status == dealDropped {
			continue
		}
		out = append(out, one)
	}
	return out
}
