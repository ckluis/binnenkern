package binnenkern

import (
	"cmp"
	"context"
	"fmt"
	"net/mail"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Portal lets the people of a customer sign in and see what is theirs: their
// quotations, orders, invoices and questions. It is the only part of an
// application for people outside, so it shows nothing by itself. Every list,
// view and field has to be named here, and every record has to belong to the
// customer of whoever asks.
//
// Its sign-ins are kept apart from those of the people who work here. A
// customer is no role, and none of the other addresses knows one.
type Portal struct {
	// Title is the name of the portal on its pages, and Text a line below it.
	Title string
	Text  string `json:"Text,omitempty"`
	// Style is a stylesheet in the public directory that everybody can read.
	Style string `json:"Style,omitempty"`
	// People has a record for each person outside, with an email address and a
	// link to the customer.
	People, Address, Party string
	// Stewards are the roles that invite people, next to an administrator.
	Stewards []string `json:"Stewards,omitempty"`
	// Open names resources whose names a customer may read in a link, such as
	// terms of payment.
	Open    []string `json:"Open,omitempty"`
	Records []PortalRecord
	// Statement is the running account that a customer can see.
	Statement *PortalStatement `json:"Statement,omitempty"`
	// Help are texts that answer questions.
	Help *PortalHelp `json:"Help,omitempty"`
	// Forms are pages that everybody can fill in without signing in.
	Forms map[string]PortalForm `json:"Forms,omitempty"`
	// Own are forms like those, which people make while the application runs.
	Own *PortalOwnForms `json:"Own,omitempty"`
	// Answers are pages for one record behind a secret address, where somebody
	// who is asked something answers without signing in.
	Answers map[string]PortalAnswer `json:"Answers,omitempty"`
}

// PortalRecord is one kind of record that customers see.
type PortalRecord struct {
	Resource string
	// Party is the link to the customer.
	Party string
	// Label and One are the words for several and for one. Text says what an
	// empty list means.
	Label, One string
	Text       string `json:"Text,omitempty"`
	// Scope is the view with everything a customer may see. A record outside of
	// it does not exist for them, such as a draft.
	Scope string
	// Views are parts of the list.
	Views []PortalView `json:"Views,omitempty"`
	// Waits is the view of records that wait for the customer.
	Waits *PortalView `json:"Waits,omitempty"`
	// Order is the date that puts the newest first.
	Order string `json:"Order,omitempty"`
	// Columns are in the list and Fields on the page. Names gives a field
	// another label. Personal repeats the protected fields among them, so that
	// nobody shows one by mistake.
	Columns  []string          `json:"Columns,omitempty"`
	Fields   []string          `json:"Fields,omitempty"`
	Names    map[string]string `json:"Names,omitempty"`
	Personal []string          `json:"Personal,omitempty"`
	// State is the field with the state, and States its words for customers.
	// The first of Marks that fits comes before those.
	State  string                 `json:"State,omitempty"`
	States map[string]PortalState `json:"States,omitempty"`
	Marks  []PortalMark           `json:"Marks,omitempty"`
	Lines  *PortalLines           `json:"Lines,omitempty"`
	Totals []string               `json:"Totals,omitempty"`
	// Links are fields that point to other records of the portal. Both sides
	// show the other one.
	Links []string `json:"Links,omitempty"`
	// Print offers the document as a PDF.
	Print   bool           `json:"Print,omitempty"`
	Actions []PortalAction `json:"Actions,omitempty"`
	// Talk shows the emails with this customer about a record, and takes
	// messages. Owner is the colleague who hears of a message when nobody wrote
	// before.
	Talk  bool   `json:"Talk,omitempty"`
	Owner string `json:"Owner,omitempty"`
	// New lets a customer open a record by writing. About ties it to the record
	// they came from.
	New   *PortalForm       `json:"New,omitempty"`
	About map[string]string `json:"About,omitempty"`
	// Shop lets a customer make one from products and quantities.
	Shop *PortalShop `json:"Shop,omitempty"`
}
type PortalView struct{ Label, Scope string }
type PortalState struct {
	Label string
	// Tone is wait, good, bad or off.
	Tone string `json:"Tone,omitempty"`
}
type PortalMark struct {
	Scope string
	PortalState
}
type PortalLines struct {
	Resource string
	Columns  []string
}

// PortalAction is something a customer can do with a record.
type PortalAction struct {
	Action, Label string
	Text          string `json:"Text,omitempty"`
	// Values fill inputs that the customer does not see. {person} is the name of
	// whoever is signed in, and {contact} their record.
	Values map[string]string `json:"Values,omitempty"`
	Inputs []PortalInput     `json:"Inputs,omitempty"`
	// Done is what the page says afterwards.
	Done string `json:"Done,omitempty"`
	// Quiet is for the less likely choice, such as saying no.
	Quiet bool `json:"Quiet,omitempty"`
}
type PortalStatement struct {
	Statement, Label string
	Text             string `json:"Text,omitempty"`
	Print            bool   `json:"Print,omitempty"`
}

// PortalForm makes a record from what somebody writes. Values can use the
// inputs by name, such as {company}.
type PortalForm struct {
	Title  string
	Text   string `json:"Text,omitempty"`
	Button string
	Done   string `json:"Done,omitempty"`
	Opens  string `json:"Opens,omitempty"`
	Values Row
	Inputs []PortalInput
	// Talk opens the record the way an email does, so that people here can
	// answer. It needs the inputs subject and text, and for strangers address.
	Talk bool `json:"Talk,omitempty"`
	// Hourly is how many a public form takes in an hour before it is busy. A busy
	// form stays open, and asks the browsers of visitors for a little work.
	Hourly int `json:"Hourly,omitempty"`
	// Brand stands above the form instead of the title of the portal, such as the
	// name of the company for people who are no customers.
	Brand string `json:"Brand,omitempty"`
	// About lets everybody choose a record first, and Files takes files along.
	About *PortalAbout `json:"About,omitempty"`
	Files *PortalFiles `json:"Files,omitempty"`
}
type PortalInput struct {
	Name, Label string
	Hint        string `json:"Hint,omitempty"`
	// Kind is text, which is the default, email, phone, long or date. A page for
	// answers also takes a number.
	Kind     string   `json:"Kind,omitempty"`
	Choices  []string `json:"Choices,omitempty"`
	Optional bool     `json:"Optional,omitempty"`
	Limit    int      `json:"Limit,omitempty"`
}

const portalWord = "portal"

var (
	portalInput = regexp.MustCompile(`^[a-z][a-z_]{0,40}$`)
	portalTones = []string{"", "wait", "good", "bad", "off"}
	// These are words of the portal itself.
	portalPages = []string{"login", "join", "my_access", "static", "form", "meet", "answer", "stop", "statement"}
)

func (p *Portal) record(route string) *PortalRecord {
	for i := range p.Records {
		if p.Records[i].Resource == route {
			return &p.Records[i]
		}
	}
	return nil
}

// checkPortal refuses a portal that could show more than somebody meant.
func (a *Engine) checkPortal() error {
	p := a.config.Portal
	if p == nil {
		return nil
	}
	if p.Title == "" || p.Title == a.config.Name {
		return fmt.Errorf("the portal needs a title of its own")
	}
	if p.Style != "" && !regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*\.css$`).MatchString(p.Style) {
		return fmt.Errorf("the style of the portal is a stylesheet in the public directory")
	}
	people := a.resource(p.People)
	if people == nil || slices.Contains(a.internal(), p.People) {
		return fmt.Errorf("the portal needs a resource with the people outside")
	}
	address, party := people.field(p.Address), people.field(p.Party)
	if address == nil || address.Type != "string" || address.Private {
		return fmt.Errorf("the portal needs the email address of a person")
	}
	if party == nil || party.Ref == "" || a.isLine(party.Ref) {
		return fmt.Errorf("the portal needs a link from a person to the customer")
	}
	for _, role := range p.Stewards {
		if _, ok := a.config.Policies[role]; !ok {
			return fmt.Errorf("unknown role %s for the portal", role)
		}
	}
	for _, route := range p.Open {
		if a.resource(route) == nil || route == a.config.IdentityResource || route == p.People || slices.Contains(a.internal(), route) || slices.Contains(a.guarded(), route) || a.headline(route) != nil && a.headline(route).protected() {
			return fmt.Errorf("the portal cannot name records of %s", route)
		}
	}
	seen := map[string]bool{}
	for i := range p.Records {
		c := &p.Records[i]
		if seen[c.Resource] || slices.Contains(portalPages, c.Resource) {
			return fmt.Errorf("the portal cannot show %s twice", c.Resource)
		}
		seen[c.Resource] = true
		if e := a.checkPortalRecord(p, c, party.Ref); e != nil {
			return fmt.Errorf("%s in the portal: %w", c.Resource, e)
		}
	}
	if s := p.Statement; s != nil {
		if x, ok := a.config.Statements[s.Statement]; !ok || x.Party != party.Ref || s.Label == "" || s.Print && a.config.Prints[party.Ref].Component == "" {
			return fmt.Errorf("invalid statement for the portal")
		}
	}
	if p.Help != nil {
		if e := a.checkPortalHelp(p, p.Help); e != nil {
			return fmt.Errorf("the help of the portal: %w", e)
		}
	}
	for _, name := range sortedKeys(p.Forms) {
		f := p.Forms[name]
		if !segment.MatchString(name) {
			return fmt.Errorf("invalid name %q for a form", name)
		}
		if e := a.checkPortalForm(&f, false); e != nil {
			return fmt.Errorf("form %s: %w", name, e)
		}
	}
	if p.Own != nil {
		if e := a.checkOwnForms(p.Own); e != nil {
			return e
		}
	}
	about := map[string]bool{}
	for _, name := range sortedKeys(p.Answers) {
		c := p.Answers[name]
		if !segment.MatchString(name) || about[c.Resource] {
			return fmt.Errorf("invalid name %q for a page with answers, or a second one for %s", name, c.Resource)
		}
		about[c.Resource] = true
		if e := a.checkPortalAnswer(&c); e != nil {
			return fmt.Errorf("answer %s: %w", name, e)
		}
	}
	return nil
}

// titleField is the field that names a record.
func (a *Engine) headline(route string) *Field {
	r := a.resource(route)
	return r.fieldOrNil(cmpOr(a.config.Presentation[route].Title, r.prefix()+"_name"))
}

func (a *Engine) checkPortalRecord(p *Portal, c *PortalRecord, customers string) error {
	r := a.resource(c.Resource)
	if r == nil || a.isLine(c.Resource) || slices.Contains(a.internal(), c.Resource) || slices.Contains(a.guarded(), c.Resource) {
		return fmt.Errorf("people outside cannot see this")
	}
	if c.Label == "" || c.One == "" {
		return fmt.Errorf("it needs a word for one and for several")
	}
	if f := r.field(c.Party); f == nil || f.Ref != customers {
		return fmt.Errorf("%q is no link to the customer", c.Party)
	}
	if t := a.headline(c.Resource); t != nil && (t.Private || t.protected() && !slices.Contains(c.Personal, t.Name)) {
		return fmt.Errorf("its name is protected")
	}
	views := a.config.Views[c.Resource]
	scopes := []string{c.Scope}
	for _, v := range c.Views {
		scopes = append(scopes, v.Scope)
		if v.Label == "" {
			return fmt.Errorf("a view needs a label")
		}
	}
	if c.Waits != nil {
		scopes = append(scopes, c.Waits.Scope)
		if c.Waits.Label == "" {
			return fmt.Errorf("a view needs a label")
		}
	}
	for _, m := range c.Marks {
		scopes = append(scopes, m.Scope)
		if m.Label == "" || !slices.Contains(portalTones, m.Tone) {
			return fmt.Errorf("invalid mark %s", m.Scope)
		}
	}
	for _, name := range scopes {
		if len(views[name]) == 0 {
			return fmt.Errorf("it needs a view that says what customers see, and %q is none", name)
		}
	}
	shows := func(r *Resource, name string) error {
		f := r.field(name)
		switch {
		case f == nil || f.Any || f.Many != "" || f.Key == "id" || f.Key == "version":
			return fmt.Errorf("unknown field %s", name)
		case f.Private || f.Privacy != nil && f.Privacy.Class == "restricted":
			return fmt.Errorf("%s is private", name)
		case (f.protected() || f.Privacy != nil && f.Privacy.Class == "personal") && !slices.Contains(c.Personal, name):
			return fmt.Errorf("%s is personal, so it also has to be in Personal", name)
		case f.Ref != "" && p.record(f.Ref) == nil && !slices.Contains(p.Open, f.Ref):
			return fmt.Errorf("%s names a record of %s, which customers cannot see", name, f.Ref)
		}
		return nil
	}
	for _, name := range slices.Concat(c.Columns, c.Fields, c.Totals) {
		if e := shows(r, name); e != nil {
			return e
		}
	}
	for name := range c.Names {
		if !slices.Contains(slices.Concat(c.Columns, c.Fields, c.Totals), name) && (c.Lines == nil || !slices.Contains(c.Lines.Columns, name)) && (c.Shop == nil || !slices.Contains(slices.Concat(c.Shop.Columns, c.Shop.Fields), name)) {
			return fmt.Errorf("%s has a name but is not shown", name)
		}
	}
	if f := r.field(c.Order); c.Order != "" && (f == nil || f.Type != "date" && f.Type != "string") {
		return fmt.Errorf("invalid order %s", c.Order)
	}
	if c.State != "" {
		f := r.field(c.State)
		if f == nil || f.Private || len(f.Enum) == 0 {
			return fmt.Errorf("invalid state %s", c.State)
		}
		for name, s := range c.States {
			if !slices.Contains(f.Enum, name) || s.Label == "" || !slices.Contains(portalTones, s.Tone) {
				return fmt.Errorf("invalid state %s", name)
			}
		}
	}
	if l := c.Lines; l != nil {
		if a.config.Lines[l.Resource].Parent != c.Resource || len(l.Columns) == 0 {
			return fmt.Errorf("%s are not its lines", l.Resource)
		}
		for _, name := range l.Columns {
			if e := shows(a.resource(l.Resource), name); e != nil {
				return e
			}
		}
	}
	if c.Shop != nil {
		if e := a.checkPortalShop(p, c, shows); e != nil {
			return e
		}
	}
	for _, name := range c.Links {
		if f := r.field(name); f == nil || f.Private || p.record(f.Ref) == nil {
			return fmt.Errorf("%s does not lead to a record of the portal", name)
		}
	}
	if c.Print && a.config.Prints[c.Resource].Component == "" {
		return fmt.Errorf("it has no document to print")
	}
	for _, x := range c.Actions {
		if e := a.checkPortalAction(c, x); e != nil {
			return e
		}
	}
	m := a.config.Mail
	if c.Talk || c.New != nil {
		if m == nil || m.Incoming == nil || !c.Talk {
			return fmt.Errorf("messages need incoming email")
		}
		if rule, ok := m.Records[c.Resource]; !ok || rule.Party != c.Party {
			return fmt.Errorf("people here cannot answer about this by email")
		}
	}
	if f := r.field(c.Owner); c.Owner != "" && (f == nil || f.Ref != a.config.IdentityResource) {
		return fmt.Errorf("%s is no colleague", c.Owner)
	}
	if c.New != nil {
		f := *c.New
		f.Opens = cmp.Or(f.Opens, c.Resource)
		if f.Opens != c.Resource || !f.Talk {
			return fmt.Errorf("a new one opens with a message")
		}
		if e := a.checkPortalForm(&f, true); e != nil {
			return e
		}
	}
	for route, name := range c.About {
		if f := r.field(name); f == nil || f.Ref != route || p.record(route) == nil || c.New == nil || f.Derived || f.Managed {
			return fmt.Errorf("%s cannot be about %s", name, route)
		}
	}
	return nil
}

func (a *Engine) checkPortalAction(c *PortalRecord, x PortalAction) error {
	d, ok := a.config.Actions[x.Action]
	if !ok || d.Resource != c.Resource || x.Label == "" {
		return fmt.Errorf("unknown action %s", x.Action)
	}
	// Nobody here looks at it first, so an action where it matters who runs it
	// is not for people outside.
	if d.watched() || d.Told || d.Event != "" || d.Extension != nil || d.After != "" || d.Self != "" || d.Creates != nil || d.Attach != nil {
		return fmt.Errorf("%s is not for people outside", x.Action)
	}
	given := map[string]bool{}
	var who []string
	for name, text := range x.Values {
		given[name] = true
		for _, w := range incomingWord.FindAllStringSubmatch(text, -1) {
			if w[1] == "contact" && text == "{contact}" {
				who = append(who, name)
			} else if w[1] != "person" {
				return fmt.Errorf("unknown word %q for %s", w[1], x.Action)
			}
		}
	}
	for _, in := range x.Inputs {
		if given[in.Name] {
			return fmt.Errorf("%s is given twice", in.Name)
		}
		given[in.Name] = true
		if e := in.check(); e != nil {
			return e
		}
		if in.Optional && !slices.Contains(d.Optional, in.Name) {
			return fmt.Errorf("%s needs %s", x.Action, in.Name)
		}
	}
	for name := range given {
		f := a.input(d, name)
		if !slices.Contains(d.Inputs, name) || f == nil || f.Private || slices.Contains(who, name) && f.Ref != a.config.Portal.People || !slices.Contains(who, name) && f.Type != "string" {
			return fmt.Errorf("%s does not take %s from people outside", x.Action, name)
		}
	}
	for _, name := range d.Inputs {
		if !given[name] && !slices.Contains(d.Optional, name) {
			return fmt.Errorf("%s needs %s", x.Action, name)
		}
	}
	return nil
}
func (in PortalInput) check() error {
	if !portalInput.MatchString(in.Name) || in.Label == "" || !slices.Contains([]string{"", "text", "email", "phone", "long", "date"}, in.Kind) || pickName.MatchString(in.Name) || slices.Contains([]string{"do", "version", "form", "website", "files", "about"}, in.Name) {
		return fmt.Errorf("invalid input %q", in.Name)
	}
	return nil
}
func (in PortalInput) most() int {
	if in.Limit > 0 {
		return in.Limit
	}
	if in.Kind == "long" {
		return 5000
	}
	return 200
}

func (a *Engine) checkPortalForm(f *PortalForm, inside bool) error {
	r := a.resource(f.Opens)
	if r == nil || a.isLine(f.Opens) || slices.Contains(a.internal(), f.Opens) || slices.Contains(a.guarded(), f.Opens) || f.Opens == a.config.IdentityResource {
		return fmt.Errorf("a form cannot make a record of %q", f.Opens)
	}
	if f.Title == "" || f.Button == "" || len(f.Inputs) == 0 || len(f.Inputs) > 20 || f.Hourly < 0 {
		return fmt.Errorf("a form needs a title, a button and up to 20 inputs")
	}
	if e := a.checkPortalAbout(f, inside); e != nil {
		return e
	}
	names := map[string]PortalInput{}
	for _, in := range f.Inputs {
		if e := in.check(); e != nil {
			return e
		}
		if _, twice := names[in.Name]; twice {
			return fmt.Errorf("the input %s is there twice", in.Name)
		}
		names[in.Name] = in
	}
	// This word is for ordering.
	names["items"] = PortalInput{Name: "items", Optional: true}
	for name, v := range f.Values {
		x := r.field(name)
		text, _ := v.(string)
		words := incomingWord.FindAllStringSubmatch(text, -1)
		if x == nil || x.Derived || x.Formula != "" || x.Managed || x.Private || len(words) == 0 && !x.check(v) || len(words) > 0 && x.Type != "string" && !(x.Type == "date" && text == "{"+words[0][1]+"}" && names[words[0][1]].Kind == "date") {
			return fmt.Errorf("a form cannot set %s", name)
		}
		for _, w := range words {
			in, ok := names[w[1]]
			if !ok {
				return fmt.Errorf("unknown word %q in a form", w[1])
			}
			if len(x.Enum) > 0 && (text != "{"+w[1]+"}" || len(in.Choices) == 0 || slices.ContainsFunc(in.Choices, func(c string) bool { return !slices.Contains(x.Enum, c) })) {
				return fmt.Errorf("%s needs choices that %s knows", w[1], name)
			}
		}
	}
	if f.Talk {
		m := a.config.Mail
		if m == nil || m.Incoming == nil || m.Records[f.Opens].Subject == "" && m.Records[f.Opens].Body == "" {
			return fmt.Errorf("nobody can answer about a record of %s by email", f.Opens)
		}
		need := []string{"subject", "text"}
		if !inside {
			need = append(need, "address")
		}
		for _, name := range need {
			if in, ok := names[name]; !ok || in.Optional || name == "address" && in.Kind != "email" {
				return fmt.Errorf("a form that opens a conversation needs %s", name)
			}
		}
	}
	return nil
}

// openLobby opens the sign-ins of people outside. Every company has a page to
// sign in, and all of them share the book.
func (a *Engine) openLobby() error {
	p := a.config.Portal
	if p == nil || a.opt.ReadAPI {
		return nil
	}
	prefix := portalWord
	var b *book
	if a.opt.Company != "" {
		party := a.resource(p.People).field(p.Party).Ref
		if a.opt.group == nil || a.opt.group.main.lobby == nil || !a.isShared(p.People) || !a.isShared(party) {
			return nil
		}
		prefix, b = a.opt.Company+"/"+portalWord, a.opt.group.main.lobby.door
	} else {
		var store accountStore
		if a.db != nil {
			s := &accountTables{db: a.db, word: portalWord}
			if e := s.prepare(context.Background()); e != nil {
				return e
			}
			store = s
		} else {
			store = &accountFile{path: a.besideFile(portalWord + ".json")}
		}
		b = &book{store: store, version: -1, now: a.opt.Now, name: p.Title, style: p.Style}
		if _, e := b.look(context.Background(), ""); e != nil {
			return e
		}
	}
	// This engine knows no record, no role and none of the settings for people
	// who work here. All it can do is to check a password.
	a.lobby = &Engine{external: true, door: b, opt: Options{AppPrefix: prefix, Accounts: true, Dir: a.opt.Dir, Address: a.opt.Address, Mailer: a.opt.Mailer, Now: a.opt.Now, TimeZone: a.opt.TimeZone}}
	a.lobby.config.Name = p.Title
	a.lobby.config.Accounts = &Accounts{Style: p.Style}
	return nil
}

// patron is somebody outside who is signed in, as the records know them now.
type patron struct {
	// a reads without the limits of a role. Everything goes through sees.
	a        *Engine
	c        *Portal
	who      *account
	contact  int
	party    int
	customer string
	name     string
	address  string
	base     string
	// coupon is the code that goes with an order, and coded what they typed.
	coupon int
	coded  string
}

// patron finds who a sign-in belongs to. A person who left, moved to another
// customer or has another address since is nobody any more, until somebody
// invites them again.
func (a *Engine) patron(x *account, accept string) *patron {
	p := a.config.Portal
	if p == nil || a.lobby == nil || x == nil || x.Program || x.Party <= 0 || x.User <= 0 {
		return nil
	}
	who := Identity{Login: portalName(x.User), Role: "admin"}
	// Somebody outside reads in the language of the customer, or else of their
	// browser.
	if !strings.HasPrefix(accept, "=") {
		who.Preferences.Locale = a.partyChoice(p, x.Party)
	}
	who.Preferences = a.preferencesOutside(who, accept)
	b := a.as(who)
	r := b.resource(p.People)
	person := b.state.find(p.People, x.User)
	if person == nil || !strings.EqualFold(strings.TrimSpace(argString(person, r.field(p.Address).Key)), x.Login) || num(person[r.field(p.Party).Key]) != x.Party {
		return nil
	}
	to := b.state.find(r.field(p.Party).Ref, x.Party)
	if to == nil {
		return nil
	}
	g := &patron{a: b, c: b.config.Portal, who: x, contact: x.User, party: x.Party, address: x.Login, base: "/" + a.lobby.opt.AppPrefix}
	g.customer = b.recordTitle(*b.resource(r.field(p.Party).Ref), to)
	g.name = cmpOr(b.personName(person), x.Login)
	return g
}

// portalName is how the history calls somebody outside.
func portalName(contact int) string { return fmt.Sprintf("%s/contact-%d", portalWord, contact) }

// portalForm is how the history calls whoever filled in a public form.
const portalForm = portalWord + "/form"

// outsideName turns a login in the history into words. Only who may read the
// contact sees which one it was.
func (v *view) outsideName(login string) string {
	switch login {
	case portalForm:
		return v.a.say("Public form")
	case ratesLogin:
		return v.a.say("European Central Bank")
	}
	if route, id, _ := strings.Cut(strings.TrimPrefix(login, portalWord+"/"), "-"); strings.HasPrefix(login, portalWord+"/") && v.a.config.Portal.asks(v.a, route) {
		if n := parseID(id); v.a.reads(route, n) {
			return v.a.readTitle(*v.a.resource(route), v.a.state.find(route, n))
		}
		return v.a.say("Somebody outside")
	}
	rest, ok := strings.CutPrefix(login, portalWord+"/contact-")
	if p := v.a.config.Portal; ok && p != nil {
		id := parseID(rest)
		if !v.a.reads(p.People, id) {
			return v.a.say("The customer")
		}
		return cmpOr(v.a.personName(v.a.state.find(p.People, id)), v.a.say("The customer"))
	}
	return login
}

// personName is the name of a contact, which is no title for everybody.
func (a *Engine) personName(x Row) string {
	f := a.headline(a.config.Portal.People)
	if f == nil || strings.HasPrefix(argString(x, f.Key), "[") {
		return ""
	}
	return strings.TrimSpace(argString(x, f.Key))
}

// sees finds a record of this customer. One that belongs to somebody else and
// one that does not exist are the same.
func (g *patron) sees(route string, id int) Row {
	c := g.c.record(route)
	if c == nil || id <= 0 || g.party <= 0 {
		return nil
	}
	x := g.a.state.find(route, id)
	if x == nil || !g.owns(c, x) || !g.may(c, x) {
		return nil
	}
	return x
}
func (g *patron) owns(c *PortalRecord, x Row) bool {
	n, ok := x[g.a.resource(c.Resource).field(c.Party).Key].(float64)
	return ok && n == float64(g.party)
}

// may tells whether a record is one for customers: we sent it, or they did.
func (g *patron) may(c *PortalRecord, x Row) bool {
	return g.fits(c.Resource, c.Scope, x) || c.Shop != nil && g.fits(c.Resource, c.Shop.Placed, x)
}
func (g *patron) fits(route, view string, x Row) bool {
	return view != "" && len(g.a.config.Views[route][view]) > 0 && g.a.eligible(Action{Resource: route, Scope: view}, x)
}

// all lists the records of this customer in a view, the newest first.
func (g *patron) all(c *PortalRecord, view string) []Row {
	r := g.a.resource(c.Resource)
	var out []Row
	for _, x := range g.a.state.where(c.Resource, r.field(c.Party).Key, float64(g.party)) {
		if g.owns(c, x) && g.may(c, x) && (view == "" || g.fits(c.Resource, view, x)) {
			out = append(out, x)
		}
	}
	order := ""
	if f := r.field(c.Order); f != nil {
		order = f.Key
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(strings.Compare(argString(y, order), argString(x, order)), num(y["id"])-num(x["id"]))
	})
	return out
}

// partyAddresses are those of a customer: the general one and those of its
// people.
func (a *Engine) partyAddresses(party int) map[string]bool {
	p, out := a.config.Portal, map[string]bool{}
	add := func(text string) {
		if text = strings.ToLower(strings.TrimSpace(text)); strings.Contains(text, "@") {
			out[text] = true
		}
	}
	r := a.resource(p.People)
	for _, x := range a.state.where(p.People, r.field(p.Party).Key, float64(party)) {
		add(argString(x, r.field(p.Address).Key))
	}
	to := a.resource(r.field(p.Party).Ref)
	if m := a.config.Mail; m != nil {
		if f := to.field(m.Addresses[to.Route]); f != nil {
			add(argString(a.state.find(to.Route, party), f.Key))
		}
	}
	return out
}

// emails lists the emails about a record that went to or came from this
// customer, the oldest first. What people here write to each other or to
// others about it, and what was not sent, is none of them.
func (g *patron) emails(route string, id int) []Row {
	m := g.a.mailing()
	c := g.c.record(route)
	if m == nil || m.Incoming == nil || c == nil || !c.Talk || g.sees(route, id) == nil {
		return nil
	}
	theirs := g.a.partyAddresses(g.party)
	var out []Row
	for _, x := range m.full.state.where(m.r.Route, m.about, joinRecord(route, id)) {
		text := ""
		switch x[m.status] {
		case mailReceived, mailRead:
			text = argString(x, m.from)
		case mailSent:
			text = argString(x, m.to) + "," + argString(x, m.copy)
		default:
			continue
		}
		list, _ := addresses(text)
		if argString(x, m.to) != erasedMail && slices.ContainsFunc(list, func(y *mail.Address) bool { return theirs[strings.ToLower(y.Address)] }) {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(strings.Compare(argString(x, m.at), argString(y, m.at)), num(x["id"])-num(y["id"]))
	})
	return out
}

// reaches tells whether everybody an email about a record is written to can
// read it in the portal. Then it arrives without a mail server as well. With no
// address it tells whether anybody can.
func (a *Engine) reaches(route string, id int, to string) bool {
	root := a.main()
	p := root.config.Portal
	if p == nil || root.lobby == nil {
		return false
	}
	c := p.record(route)
	if c == nil || !c.Talk {
		return false
	}
	in := map[string]bool{}
	for _, x := range root.lobby.door.list() {
		if x.live(root.lobby.door.time()) {
			if g := root.patron(x, ""); g != nil && g.sees(route, id) != nil {
				in[strings.ToLower(x.Login)] = true
			}
		}
	}
	list, _ := addresses(to)
	if to == "" || len(list) == 0 {
		return to == "" && len(in) > 0
	}
	return !slices.ContainsFunc(list, func(y *mail.Address) bool { return !in[strings.ToLower(y.Address)] })
}

// lobbyName is what the portal calls itself, for a workspace without a name.
func (a *Engine) lobbyName() string {
	if a.config.Portal == nil {
		return ""
	}
	return a.config.Portal.Title
}

// in gives the portal in the language of whoever looks at it.
func (c *Portal) in(p *phrases) *Portal {
	if p == nil {
		return c
	}
	return translated(reflect.ValueOf(c), "", p).Interface().(*Portal)
}
