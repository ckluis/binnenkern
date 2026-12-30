package binnenkern

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io"
	"maps"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Mail sends email about a record, such as a quotation to a customer. The
// email is an ordinary record, written in the same commit as what it needs, and
// a worker sends it afterwards. So a page never waits for a mail server, and an
// email is never sent for something that was not saved.
//
// Everyone who can read the record reads its emails. Who may write one is a
// list in the policy of the role.
type Mail struct {
	Emails    EmailFields
	Templates TemplateFields
	// Records lists what people write emails about.
	Records map[string]MailRecord
	// Addresses names the field with the general address of a customer or a
	// supplier. People are the persons who work there.
	Addresses map[string]string `json:"Addresses,omitempty"`
	People    *MailPeople       `json:"People,omitempty"`
	// Company is a field of a single record with the name of the sender.
	Company string `json:"Company,omitempty"`
	// Incoming takes answers and new emails from outside.
	Incoming *Incoming `json:"Incoming,omitempty"`
	// Boxes gives people and teams a mailbox of their own.
	Boxes *Boxes `json:"Boxes,omitempty"`
	// Mailings send an email to everybody on a list, a few at a time.
	Mailings *Mailings `json:"Mailings,omitempty"`
}

// EmailFields names the fields of an email. From and Key are for email from
// outside: who wrote it, and the name it has in every mail program.
type EmailFields struct {
	Resource, About, Author, At, To, Copy, Subject, Body, Files, Status, Detail, Tries, Next string
	From, Key                                                                                string `json:",omitempty"`
	// Then keeps the action that ran with the email, so that it can be undone.
	Then string `json:",omitempty"`
	// Rule holds the name of the automation that wrote an email.
	Rule string `json:",omitempty"`
	// Styled keeps the text with its formatting, next to the plain text.
	Styled string `json:",omitempty"`
}

// TemplateFields describes texts that people keep for the emails they write
// often. A template belongs to one kind of record.
type TemplateFields struct {
	Resource, Name, For, Subject, Body string
}
type MailRecord struct {
	// Party is the field with the customer or supplier. Without it, the record
	// is one itself, or a person.
	Party string `json:"Party,omitempty"`
	// Person is the field with the person at the party who gets the emails.
	Person string `json:"Person,omitempty"`
	// Words are the names a template uses for fields, such as {due}.
	Words map[string]string `json:"Words,omitempty"`
	// Then is an action that belongs to sending the document, such as marking
	// a quotation as sent.
	Then string `json:"Then,omitempty"`
	// Back is an action that undoes Then when the writer takes the email back,
	// such as starting the clock of an issue again.
	Back string `json:"Back,omitempty"`
	// Not names views of records that never go out, such as unapproved orders.
	Not []string `json:"Not,omitempty"`
	// Subject and Body are the text to start from before anyone writes a
	// template, and the first choice after that.
	Subject, Body string
	// Starts are other texts to start from, each for the records in a view. The
	// first that fits a record wins.
	Starts []MailStart `json:"Starts,omitempty"`
}
type MailStart struct {
	View          string
	Subject, Body string
}
type MailPeople struct {
	Resource, Address string
	// Parties names the field that links a person to a customer or supplier.
	Parties map[string]string
}

// Mailer is the mail server of an installation. It is a setting of the server
// and never part of an application.
type Mailer struct {
	// Server is the host and port of an SMTP server.
	Server         string `json:"server,omitempty"`
	User, Password string
	// From is the address emails come from. ReplyTo is where answers go.
	From    string `json:"from"`
	ReplyTo string `json:"replyTo,omitempty"`
	// Security is starttls, which is the default, or tls. A server on this
	// computer may use none.
	Security string `json:"security,omitempty"`
	// Authority is a file with the certificate of a company that signs its
	// own.
	Authority string `json:"authority,omitempty"`
	// Folder writes each email to a file instead of sending it, for tests.
	Folder string `json:"folder,omitempty"`
	// Incoming is the secret of at least 32 letters that signs email from
	// outside.
	Incoming string `json:"incoming,omitempty"`
	// Boxes are mailboxes elsewhere that the application reads.
	Boxes []BoxServer `json:"boxes,omitempty"`
}

const (
	mailQueued   = "queued"
	mailSending  = "sending"
	mailSent     = "sent"
	mailKept     = "kept"
	mailFailed   = "failed"
	mailCanceled = "canceled"

	maxRecipients = 20
	maxMailBytes  = 20 << 20
	mailTries     = 6
)

var mailStates = []string{mailQueued, mailSending, mailSent, mailKept, mailFailed, mailCanceled}

// Whoever sends an email can take it back for this long.
var mailHold = 10 * time.Second

func (m *Mailer) check() error {
	if m == nil {
		return nil
	}
	if m.Folder != "" {
		if m.Server != "" || !filepath.IsAbs(m.Folder) {
			return fmt.Errorf("the mail folder needs a full path and no server")
		}
	} else {
		host, port, e := net.SplitHostPort(m.Server)
		if e != nil || host == "" || port == "" {
			return fmt.Errorf("the mail server needs a host and a port, such as smtp.example.com:587")
		}
		if !slices.Contains([]string{"", "starttls", "tls", "none"}, m.Security) || m.Security == "none" && !localHost(host) {
			return fmt.Errorf("use starttls or tls for a mail server on another computer")
		}
		if _, e := secureTo(host, m.Authority); e != nil {
			return e
		}
	}
	if m.Incoming != "" && len(m.Incoming) < 32 {
		return fmt.Errorf("the secret for incoming email needs at least 32 letters")
	}
	if _, e := mail.ParseAddress(m.From); e != nil {
		return fmt.Errorf("the mail settings need a from address")
	}
	if _, e := mail.ParseAddress(m.ReplyTo); m.ReplyTo != "" && e != nil {
		return fmt.Errorf("invalid replyTo address in the mail settings")
	}
	return m.checkBoxes()
}
func localHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func (a *Engine) checkMail() error {
	m := a.config.Mail
	if m == nil {
		return nil
	}
	if a.config.IdentityResource == "" || a.config.Files == nil {
		return fmt.Errorf("mail needs people and files")
	}
	e := m.Emails
	author := a.resource(e.Resource).fieldOrNil(e.Author)
	if err := a.checkKept("mail", e.Resource, []wantedField{
		{e.About, "string", "", true, false, ""}, {e.Author, "integer", a.config.IdentityResource, false, author != nil && author.Optional, ""}, {e.At, "string", "", false, false, ""},
		{e.To, "string", "", false, false, "personal"}, {e.Copy, "string", "", false, true, "personal"}, {e.Subject, "string", "", false, false, "personal"}, {e.Body, "string", "", false, false, "personal"},
		{e.Files, "string", "", false, true, ""}, {e.Status, "string", "", false, false, ""}, {e.Detail, "string", "", false, true, "personal"}, {e.Tries, "integer", "", false, false, ""}, {e.Next, "string", "", false, true, ""},
	}); err != nil {
		return err
	}
	if f := a.resource(e.Resource).field(e.Then); e.Then != "" && (f == nil || f.Type != "string" || !f.Optional || f.Private) {
		return fmt.Errorf("invalid field %q for mail", e.Then)
	}
	if f := a.resource(e.Resource).field(e.Rule); e.Rule != "" && (f == nil || f.Type != "string" || !f.Optional || f.Private || f.protected()) {
		return fmt.Errorf("invalid field %q for mail", e.Rule)
	}
	if f := a.resource(e.Resource).field(e.Styled); e.Styled != "" && (f == nil || f.Type != "string" || !f.Optional || f.Private || f.Privacy == nil || f.Privacy.Class != "personal") {
		return fmt.Errorf("invalid field %q for mail", e.Styled)
	}
	states := mailStates
	if m.Incoming != nil {
		states = append(slices.Clone(states), mailReceived, mailRead)
	}
	if f := a.resource(e.Resource).field(e.Status); !slices.Equal(f.Enum, states) {
		return fmt.Errorf("%s needs the values %s", e.Status, strings.Join(states, ", "))
	}
	t := m.Templates
	r := a.resource(t.Resource)
	if r == nil {
		return fmt.Errorf("mail names unknown resource %q", t.Resource)
	}
	for _, name := range []string{t.Name, t.For, t.Subject, t.Body} {
		if f := r.field(name); f == nil || f.Type != "string" || f.Optional || f.historyExcluded() {
			return fmt.Errorf("invalid field %q for mail templates", name)
		}
	}
	for _, route := range r.field(t.For).Enum {
		if _, ok := m.Records[route]; !ok {
			return fmt.Errorf("templates for %s need them in Mail.Records", route)
		}
	}
	text := func(route, name string) bool {
		r := a.resource(route)
		f := r.fieldOrNil(name)
		return f != nil && f.Type == "string" && !f.Private
	}
	for route, name := range m.Addresses {
		if !text(route, name) {
			return fmt.Errorf("invalid address %q of %s for mail", name, route)
		}
	}
	if p := m.People; p != nil {
		if !text(p.Resource, p.Address) {
			return fmt.Errorf("invalid address %q of people for mail", p.Address)
		}
		for route, name := range p.Parties {
			if f := a.resource(p.Resource).field(name); f == nil || f.Ref != route {
				return fmt.Errorf("invalid link %q from people for mail", name)
			}
		}
	}
	for route, x := range m.Records {
		r := a.resource(route)
		if r == nil || a.isLine(route) || slices.Contains(a.internal(), route) {
			return fmt.Errorf("invalid resource %s for mail", route)
		}
		if f := r.fieldOrNil(x.Party); x.Party != "" && (f == nil || f.Ref == "") {
			return fmt.Errorf("invalid party %q of %s for mail", x.Party, route)
		}
		if f := r.fieldOrNil(x.Person); x.Person != "" && (f == nil || m.People == nil || f.Ref != m.People.Resource) {
			return fmt.Errorf("invalid person %q of %s for mail", x.Person, route)
		}
		if d, ok := a.config.Actions[x.Then]; x.Then != "" && (!ok || d.Resource != route || len(d.Inputs) > 0) {
			return fmt.Errorf("invalid action %q after an email about %s", x.Then, route)
		}
		if d, ok := a.config.Actions[x.Back]; x.Back != "" && (!ok || d.Resource != route || len(d.Inputs) > 0 || x.Then == "" || e.Then == "") {
			return fmt.Errorf("invalid action %q for an email taken back about %s", x.Back, route)
		}
		for _, view := range x.Not {
			if _, ok := a.config.Views[route][view]; !ok {
				return fmt.Errorf("unknown view %s of %s for mail", view, route)
			}
		}
		texts := x.Subject + " " + x.Body
		for _, s := range x.Starts {
			if _, ok := a.config.Views[route][s.View]; !ok || s.Subject == "" && s.Body == "" || x.Subject == "" && x.Body == "" {
				return fmt.Errorf("invalid text for the view %q of %s for mail", s.View, route)
			}
			texts += " " + s.Subject + " " + s.Body
		}
		for _, m := range mailWord.FindAllStringSubmatch(texts, -1) {
			if x.Words[m[1]] == "" && !slices.Contains(a.mailOwn(route), m[1]) {
				return fmt.Errorf("unknown word %q in the mail text for %s", m[1], route)
			}
		}
		for word, name := range x.Words {
			if f := r.field(name); !mailWord.MatchString("{"+word+"}") || slices.Contains(ownWords, word) || word == answerWord || word == "period" && a.config.Prints[route].Period != "" || f == nil || f.protected() {
				return fmt.Errorf("invalid word %q for mail about %s", word, route)
			}
		}
	}
	if e := a.checkIncoming(); e != nil {
		return e
	}
	if e := a.checkBoxes(); e != nil {
		return e
	}
	if e := a.checkMailings(); e != nil {
		return e
	}
	for role, p := range a.config.Policies {
		for _, route := range p.Email {
			if _, ok := m.Records[route]; !ok || !p.sees(route) {
				return fmt.Errorf("role %s cannot write emails about %s", role, route)
			}
		}
	}
	return nil
}

// A word in braces stands for something of the record.
var mailWord = regexp.MustCompile(`\{([a-z][a-z ]{0,30})\}`)
var ownWords = []string{"number", "title", "first name", "me", "company", "today"}

// mailOwn lists the words that every kind of record has, and the page for
// answers and the word for the period where there is one.
func (a *Engine) mailOwn(route string) []string {
	words := slices.Clone(ownWords)
	if _, c := a.config.Portal.answer(route); c != nil {
		words = append(words, answerWord)
	}
	if a.config.Prints[route].Period != "" {
		words = append(words, "period")
	}
	return words
}

type mailing struct {
	// leaves is set for the email that goes out now.
	leaves bool
	*Mail
	full                                                                           *Engine
	r                                                                              *Resource
	about, author, at, to, copy, subject, body, files, status, detail, tries, next string
	// from and key are empty in an application that takes no email.
	from, key string
	// rule is empty in an application whose automations write no email, and
	// styled in one that keeps no formatting.
	rule, styled string
}

func (a *Engine) mailing() *mailing {
	m := a.config.Mail
	if m == nil {
		return nil
	}
	full := a.writer()
	r, e := full.resource(m.Emails.Resource), m.Emails
	k := func(name string) string { return r.field(name).Key }
	out := &mailing{Mail: m, full: full, r: r, about: k(e.About), author: k(e.Author), at: k(e.At), to: k(e.To), copy: k(e.Copy), subject: k(e.Subject), body: k(e.Body), files: k(e.Files), status: k(e.Status), detail: k(e.Detail), tries: k(e.Tries), next: k(e.Next)}
	if m.Incoming != nil {
		out.from, out.key = k(e.From), k(e.Key)
	}
	if e.Rule != "" {
		out.rule = k(e.Rule)
	}
	if e.Styled != "" {
		out.styled = k(e.Styled)
	}
	return out
}

// mayMail tells whether the caller writes emails about a kind of record.
func (a *Engine) mayMail(route string) bool {
	m := a.config.Mail
	if m == nil || a.actor.User <= 0 {
		return false
	}
	_, ok := m.Records[route]
	// Whoever is in a mailbox writes from it, whatever their role is.
	return ok && (a.policy == nil || slices.Contains(a.policy.Email, route) || a.isTalk(route) && a.resource(route) != nil)
}

// goesOut tells whether the caller can write an email about a record now.
func (a *Engine) goesOut(route string, id int) bool {
	if !a.reads(route, id) || !a.mayMail(route) {
		return false
	}
	if a.isTalk(route) {
		p := a.post()
		return p.inBox(a, p.full.state.find(route, id))
	}
	x := a.main().state.find(route, id)
	return !slices.ContainsFunc(a.config.Mail.Records[route].Not, func(view string) bool {
		return a.main().eligible(Action{Resource: route, Scope: view}, x)
	})
}

// mailPath is where the caller sees the record of an email. A customer can
// have a page of their own for each role.
func (a *Engine) mailPath(route string, id int) string {
	if path := a.recordPath(route, id); path != "" {
		return path
	}
	page := a.config.Prints[route].Page
	if page != "" && a.hasPage(page, "[id].html") && a.opens(page) {
		return fmt.Sprintf("/%s/%d", page, id)
	}
	return ""
}

// recipient is somebody an email about a record can go to.
type recipient struct{ name, address string }

func (r recipient) String() string {
	if r.name == "" {
		return r.address
	}
	return (&mail.Address{Name: r.name, Address: r.address}).String()
}

// recipients lists the addresses the caller may see: those of the customer or
// supplier first, then the people there.
func (a *Engine) recipients(route string, id int) []recipient {
	m := a.config.Mail
	x := a.state.find(route, id)
	r := a.resource(route)
	if x == nil || r == nil {
		return nil
	}
	var out []recipient
	add := func(name, address string) {
		if _, e := mail.ParseAddress(address); e == nil && !slices.ContainsFunc(out, func(y recipient) bool { return strings.EqualFold(y.address, address) }) {
			out = append(out, recipient{name, address})
		}
	}
	person := func(x Row, r *Resource) {
		// Titles leave out what is personal. An email does not have to.
		title := ""
		if f := r.fieldOrNil(cmpOr(a.config.Presentation[r.Route].Title, r.prefix()+"_name")); f != nil {
			title = strings.TrimSpace(argString(x, f.Key))
		}
		if strings.HasPrefix(title, "[") {
			title = ""
		}
		add(title, argString(x, r.field(m.People.Address).Key))
	}
	if m.People != nil && route == m.People.Resource && r.field(m.People.Address) != nil {
		person(x, r)
	}
	if b := a.mailing(); b.Incoming != nil && (a.policy == nil || slices.Contains(a.actor.Purposes, b.r.field(m.Emails.From).Privacy.Purpose)) {
		// An answer goes to whoever wrote last.
		for _, y := range slices.Backward(b.full.state.where(b.r.Route, b.about, joinRecord(route, id))) {
			if from, e := mail.ParseAddress(argString(y, b.from)); e == nil {
				add(from.Name, from.Address)
				break
			}
		}
	}
	if f := r.fieldOrNil(m.Records[route].Person); f != nil && m.People != nil {
		if of := a.resource(f.Ref); of != nil && of.field(m.People.Address) != nil {
			if y := a.state.find(f.Ref, num(x[f.Key])); y != nil {
				person(y, of)
			}
		}
	}
	party, who := route, id
	if name := m.Records[route].Party; name != "" {
		f := r.field(name)
		if f == nil {
			return out
		}
		party, who = f.Ref, num(x[f.Key])
	}
	of := a.resource(party)
	y := a.state.find(party, who)
	if of == nil || y == nil {
		return out
	}
	if f := of.fieldOrNil(m.Addresses[party]); f != nil {
		add(a.recordTitle(*of, y), argString(y, f.Key))
	}
	if m.People != nil && m.People.Parties[party] != "" {
		if of := a.resource(m.People.Resource); of != nil && of.field(m.People.Address) != nil {
			for _, x := range a.state.where(of.Route, of.field(m.People.Parties[party]).Key, float64(who)) {
				person(x, of)
			}
		}
	}
	return out
}

// mailValue writes a field the way a person would in a letter.
func (a *Engine) mailValue(r *Resource, x Row, name string) string {
	f := r.field(name)
	if f == nil || x[f.Key] == nil {
		return ""
	}
	v := x[f.Key]
	switch n, number := v.(float64); {
	case f.Ref != "":
		if to := a.resource(f.Ref); to != nil {
			if y := a.state.find(f.Ref, num(v)); y != nil {
				return a.recordTitle(*to, y)
			}
		}
		return ""
	case f.Type == "date":
		return a.fullDate(v)
	case number && (f.Unit != "" || f.CurrencyField != ""):
		return a.exact(a.in(*r, *f, x).Unit, n)
	}
	return plain(v)
}
func (a *Engine) companyName() string {
	m, full := a.config.Mail, a.writer()
	if m == nil || m.Company == "" {
		return ""
	}
	for i := range full.model {
		r := &full.model[i]
		if f := r.field(m.Company); f != nil {
			for _, x := range full.state.all(r.Route) {
				return argString(x, f.Key)
			}
		}
	}
	return ""
}

// mailText puts the words of a template in. A word without a value goes together
// with the space before it, so that "Hello {first name}," becomes "Hello,".
// A word nobody knows stays, and stops the email later.
func (a *Engine) mailText(text, route string, id int, first string) string {
	r, x := a.resource(route), a.state.find(route, id)
	words := a.config.Mail.Records[route].Words
	if link := "{" + answerWord + "}"; strings.Contains(text, link) && slices.Contains(a.mailOwn(route), answerWord) {
		if to := a.answerLink(route, id); to != "" && a.mayAnswer(route) {
			text = strings.ReplaceAll(text, link, to)
		} else {
			text = withoutParagraphs(text, link)
		}
	}
	var b strings.Builder
	at := 0
	for _, m := range mailWord.FindAllStringSubmatchIndex(text, -1) {
		word, value, known := text[m[2]:m[3]], "", true
		switch word {
		case "number":
			value = numberOf(r, id)
		case "title":
			value = a.recordTitle(*r, x)
		case "first name":
			value = first
		case "me":
			value = a.named(a.actor.User)
		case "company":
			value = a.companyName()
		case "today":
			value = a.fullDate(a.day(0))
		default:
			var name string
			if name, known = words[word]; known {
				value = a.mailValue(r, x, name)
			}
		}
		if !known {
			continue
		}
		before := text[at:m[0]]
		if value == "" {
			before = strings.TrimSuffix(before, " ")
		}
		b.WriteString(before)
		b.WriteString(value)
		at = m[1]
	}
	b.WriteString(text[at:])
	return b.String()
}

// withoutParagraphs leaves out what a text says about something that is not
// there, such as a page that cannot be reached.
func withoutParagraphs(text, word string) string {
	parts := strings.Split(text, "\n\n")
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return strings.Contains(p, word) }), "\n\n")
}

// mailWords lists the words templates can use, for the page that explains them.
func (a *Engine) mailWords() []Row {
	out := []Row{}
	if a.config.Mail == nil {
		return out
	}
	for _, route := range slices.Sorted(maps.Keys(a.config.Mail.Records)) {
		if r := a.resource(route); r != nil {
			out = append(out, Row{"route": route, "noun": strings.ToLower(r.noun()), "words": append(slices.Sorted(maps.Keys(a.config.Mail.Records[route].Words)), a.mailOwn(route)...)})
		}
	}
	return out
}

// compose is what the page to write an email needs. It is empty when the
// caller may not write one about this record.
func (a *Engine) compose(route string, id, template int) Row {
	return a.composeOver(route, id, template, "")
}

// composeOver does the same for a document about a chosen period.
func (a *Engine) composeOver(route string, id, template int, period string) Row {
	if !a.goesOut(route, id) {
		return nil
	}
	m := a.config.Mail
	period, e := a.printPeriod(route, period)
	if e != nil {
		period, _ = a.printPeriod(route, "")
	}
	r, x := a.resource(route), a.state.find(route, id)
	who := a.recipients(route, id)
	people := []Row{}
	first := ""
	for _, p := range who {
		people = append(people, Row{"name": p.name, "address": p.address, "value": p.String()})
	}
	out := Row{"about": joinRecord(route, id), "route": route, "id": id, "number": numberOf(r, id), "title": a.recordTitle(*r, x), "href": a.mailPath(route, id), "people": people, "to": "", "copy": "", "subject": "", "body": "", "template": 0, "templates": []Row{}, "document": nil, "period": "", "then": nil, "files": []Row{}, "from": a.sender(), "ready": a.leavesFrom(route, id), "hold": int(mailHold / time.Second)}
	if len(who) > 0 {
		out["to"] = who[0].String()
		if out["ready"] == false {
			out["ready"] = a.reaches(route, id, who[0].String())
		}
		// Only a person has a first name. A company is greeted without one.
		if m.People != nil && a.resource(m.People.Resource) != nil {
			for _, p := range a.state.all(m.People.Resource) {
				if f := a.resource(m.People.Resource).field(m.People.Address); f != nil && p[f.Key] == who[0].address {
					first, _, _ = strings.Cut(who[0].name, " ")
					break
				}
			}
		}
	}
	full, said := a.writer(), a.towards(route, id)
	fill := func(text string) string {
		if period != "" {
			text = strings.ReplaceAll(text, "{period}", said.periodName(period))
		}
		return said.mailText(text, route, id, first)
	}
	t := full.resource(m.Templates.Resource)
	of := t.field(m.Templates.For).Key
	var chosen Row
	list := []Row{}
	standard := m.Records[route].Subject != "" || m.Records[route].Body != ""
	// The standard text brings the document. Who can't open that document
	// writes a text of their own.
	if p, ok := a.config.Prints[route]; ok && !a.opens(p.page(route)) {
		standard = false
	}
	if standard {
		list = append(list, Row{"id": 0.0, "name": a.say("Standard")})
	}
	for _, x := range full.state.where(t.Route, of, route) {
		if x[of] != route {
			continue
		}
		if chosen == nil && template == 0 && !standard || num(x["id"]) == template {
			chosen = x
		}
		list = append(list, Row{"id": x["id"], "name": argString(x, t.field(m.Templates.Name).Key)})
	}
	if chosen != nil {
		out["template"] = chosen["id"]
		out["subject"] = fill(argString(chosen, t.field(m.Templates.Subject).Key))
		out["body"] = fill(argString(chosen, t.field(m.Templates.Body).Key))
	}
	if chosen == nil && standard {
		from := said.config.Mail.Records[route]
		for _, s := range from.Starts {
			if a.main().eligible(Action{Resource: route, Scope: s.View}, a.main().state.find(route, id)) {
				from.Subject, from.Body = s.Subject, s.Body
				break
			}
		}
		out["subject"] = fill(from.Subject)
		out["body"] = fill(from.Body)
	}
	out["templates"] = list
	if p, ok := a.config.Prints[route]; ok && a.opens(p.page(route)) {
		title, href := a.printTitle(r, id), "/print/"+joinRecord(route, id)+"?pdf=1&view=1"
		if out["period"] = period; period != "" {
			by := a
			if p.Outside {
				by = said
			}
			title, href = title+" "+by.periodName(period), href+"&period="+url.QueryEscape(period)
		}
		out["document"] = Row{"name": fileName(title + ".pdf"), "href": href}
	}
	// An email that nobody sends does not count as sent, so nothing follows it.
	if then := m.Records[route].Then; then != "" && out["ready"] == true && a.unavailable(then, x, a.policy == nil) == "" && a.permits(then, true, a.policy == nil) {
		out["then"] = Row{"name": then, "label": a.heading(a.config.Actions[then], then)}
	}
	if files := a.attachments(route, id); files != nil {
		out["files"] = files["items"]
	}
	if a.isTalk(route) {
		a.replies(out, id)
	}
	return out
}

// sender is the name and address emails come from.
func (a *Engine) sender() string {
	set := a.main().opt.Mailer
	if set == nil {
		return a.companyName()
	}
	from, e := mail.ParseAddress(set.From)
	if e != nil {
		return ""
	}
	if from.Name == "" {
		from.Name = a.companyName()
	}
	return (&recipient{name: from.Name, address: from.Address}).String()
}

// addresses reads what a person typed: addresses with or without names,
// separated by commas, semicolons or lines.
func addresses(text string) ([]*mail.Address, error) {
	text = strings.Trim(strings.NewReplacer(";", ",", "\r", "", "\n", ",").Replace(text), " ,")
	if text == "" {
		return nil, nil
	}
	list, e := mail.ParseAddressList(text)
	if e != nil {
		for part := range strings.SplitSeq(text, ",") {
			if _, e := mail.ParseAddress(part); e != nil {
				return nil, fmt.Errorf("%q is not an email address", strings.TrimSpace(part))
			}
		}
		return nil, fmt.Errorf("check the email addresses")
	}
	for _, x := range list {
		_, domain, _ := strings.Cut(x.Address, "@")
		if !strings.Contains(domain, ".") && domain != "localhost" || strings.ContainsFunc(x.Address, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return nil, fmt.Errorf("%q is not an email address", x.Address)
		}
	}
	return list, nil
}
func joinAddresses(list []*mail.Address) string {
	out := make([]string, len(list))
	for i, x := range list {
		out[i] = recipient{x.Name, x.Address}.String()
	}
	return strings.Join(out, ", ")
}

// email writes, takes back and repeats emails for the caller.
func (a *Engine) email(form url.Values, uploads ...receivedFile) (Row, error) {
	m := a.mailing()
	if m == nil || a.actor.User <= 0 {
		return nil, forbidden
	}
	do := form.Get("do")
	if do == "" || do == "send" {
		return a.sendMail(m, form, uploads...)
	}
	if do == "each" {
		return a.sendEach(form)
	}
	if list := strings.Split(form.Get("id"), ","); do == "cancel" && len(list) > 1 {
		return a.cancelEach(list)
	}
	id := parseID(form.Get("id"))
	x := m.full.state.find(m.r.Route, id)
	if x == nil {
		return nil, missing
	}
	route, record := splitRecord(x[m.about])
	if !a.readsMail(route, record) {
		return nil, missing
	}
	if !a.mayMail(route) || a.policy != nil && num(x[m.author]) != a.actor.User && do != "read" {
		return nil, forbidden
	}
	status := argString(x, m.status)
	did, now := "", a
	if m.Emails.Then != "" {
		did = argString(x, m.r.field(m.Emails.Then).Key)
	}
	rule := m.Records[route]
	next := ""
	switch {
	case do == "cancel" && did != "" && did == rule.Then && slices.Contains([]string{mailQueued, mailFailed}, status):
		next = rule.Back
	case do == "retry" && a.leavesFrom(route, record) && (status == mailKept || status == mailCanceled && did != "" && did == rule.Then):
		next = rule.Then
	}
	if y := a.state.find(route, record); next != "" && a.permits(next, true, a.policy == nil) && a.unavailable(next, y, a.policy == nil) == "" {
		var e error
		if now, e = a.withMail(next, route, record); e != nil {
			return nil, e
		}
		m = now.mailing()
	} else {
		next = ""
	}
	s := m.full.state.clone()
	y := s.edit(m.r.Route, id)
	switch {
	case do == "cancel" && slices.Contains([]string{mailQueued, mailFailed}, status):
		y[m.status] = mailCanceled
		delete(y, m.next)
		delete(y, m.detail)
	case do == "retry" && slices.Contains([]string{mailFailed, mailKept, mailCanceled}, status) && argString(x, m.to) != erasedMail:
		if signed, leaves, e := a.leavesBy(a.post().letterBox(route, record)); e != nil {
			return nil, e
		} else if signed != nil && !leaves {
			return nil, errors.New(mailOnlyRead)
		} else if !leaves {
			return nil, fmt.Errorf("no mail server is set up yet")
		}
		y[m.status], y[m.tries], y[m.next] = mailQueued, 0.0, a.now().Format(time.RFC3339Nano)
		if next != "" && m.Emails.Then != "" {
			y[m.r.field(m.Emails.Then).Key] = next
		}
		delete(y, m.detail)
	case do == "read" && status == mailReceived:
		y[m.status] = mailRead
		a.post().wish(&s, id, wishRead)
	case do == "cancel":
		return nil, fmt.Errorf("this email can no longer be taken back")
	default:
		return nil, conflict
	}
	y["version"] = float64(num(y["version"]) + 1)
	if e := now.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"id": id, "about": x[m.about], "status": y[m.status]}, nil
}

// withMail runs the action that belongs to an email, and gives the engine as it
// is afterwards.
func (a *Engine) withMail(name, route string, id int) (*Engine, error) {
	if _, e := a.act(name, Row{"id": float64(id), "version": a.state.find(route, id)["version"]}, a.policy == nil, nil); e != nil {
		return nil, e
	}
	if a.root != nil {
		return a.root.as(a.actor), nil
	}
	return a, nil
}

func (a *Engine) sendMail(m *mailing, form url.Values, uploads ...receivedFile) (Row, error) {
	about := argString(Row{"about": a.recordLink(form.Get("about"))}, "about")
	route, id := splitRecord(about)
	p, box := a.post(), 0
	if p != nil && form.Get("about") == "" && form.Get("box") != "" {
		// A new email from a mailbox starts a conversation.
		if route, box = p.talks.Route, parseID(form.Get("box")); !a.mayMail(route) || !a.member(&p.full.state, p.Resource, box, a.actor.User) {
			return nil, forbidden
		}
	} else if !a.reads(route, id) {
		return nil, missing
	} else if !a.goesOut(route, id) {
		return nil, forbidden
	}
	to, e := addresses(form.Get("to"))
	if e != nil {
		return nil, e
	}
	cc, e := addresses(form.Get("copy"))
	if e != nil {
		return nil, e
	}
	if len(to) == 0 || len(to)+len(cc) > maxRecipients {
		return nil, fmt.Errorf("write to 1 to %d addresses", maxRecipients)
	}
	subject := strings.Join(strings.Fields(form.Get("subject")), " ")
	body := strings.TrimSpace(strings.ReplaceAll(form.Get("body"), "\r\n", "\n"))
	var shape *letterText
	if text := form.Get("styled"); text != "" && m.styled != "" {
		// The plain text follows from the formatted one, so both say the same.
		if shape = readStyled(text).trimmed(); shape.shaped() {
			body = shape.plain()
		}
	}
	for _, x := range []struct{ field, label, text string }{{m.Emails.Subject, "a subject", subject}, {m.Emails.Body, "a text", body}, {m.Emails.To, "addresses", joinAddresses(to)}} {
		if limit := cmp.Or(m.r.field(x.field).Limit, 10000); x.text == "" || utf8.RuneCountInString(x.text) > limit {
			return nil, fmt.Errorf("the email needs %s of up to %d characters", x.label, limit)
		}
		if left := mailWord.FindString(x.text); left != "" {
			return nil, fmt.Errorf("replace %s before you send the email", left)
		}
	}
	k := a.filing()
	var files []string
	size := 0
	for _, text := range form["files"] {
		x := a.opened(parseID(text))
		if x == nil || x[k.about] != about {
			return nil, fmt.Errorf("a file was removed. Choose the files again")
		}
		size += num(x[k.size])
		files = append(files, strconv.Itoa(num(x["id"])))
	}
	// The document is made after the action, so a quotation is no longer a
	// draft. Whatever could stop the email comes before the action.
	for _, x := range uploads {
		size += len(x.raw)
	}
	document := form.Get("document") != "" && box == 0
	if document {
		if _, raw, e := a.printPDF(route, id, form.Get("period")); e != nil {
			return nil, e
		} else {
			size += len(raw)
		}
	}
	if size > maxMailBytes {
		return nil, fmt.Errorf("an email holds up to %d MB of files", maxMailBytes>>20)
	}
	now := a
	then := m.Records[route].Then
	if then == "" || box > 0 || form.Get("then") != then || a.main().opt.Mailer == nil && !a.reaches(route, id, joinAddresses(slices.Concat(to, cc))) {
		then = ""
	} else if now, e = a.withMail(then, route, id); e != nil {
		return nil, e
	}
	m, k = now.mailing(), now.filing()
	s := m.full.state.clone()
	at := a.now()
	if box > 0 {
		if id, e = p.opens(&s, box, subject, at); e != nil {
			return nil, e
		}
		about = joinRecord(route, id)
	}
	in := Row{m.Emails.About: about, m.Emails.Author: float64(a.actor.User), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.To: joinAddresses(to), m.Emails.Subject: subject, m.Emails.Body: body, m.Emails.Status: mailQueued, m.Emails.Tries: 0.0, m.Emails.Next: at.Add(mailHold).Format(time.RFC3339Nano)}
	if len(cc) > 0 {
		in[m.Emails.Copy] = joinAddresses(cc)
	}
	if then != "" && m.Emails.Then != "" {
		in[m.Emails.Then] = then
	}
	in[m.Emails.Body] = a.answersHidden(body, route, id)
	if !m.keepsStyled(in, shape) {
		return nil, refuse("This email has too much formatting. Make it shorter, or send a part as a file.")
	}
	if text, ok := in[m.Emails.Styled].(string); ok {
		in[m.Emails.Styled] = a.answersHidden(text, route, id)
	}
	x, e := m.full.applyDocument(&s, *m.r, 0, in, true, keptAction)
	if e != nil {
		return nil, e
	}
	mailID := num(x["id"])
	if m.Incoming != nil {
		// Whoever writes back has read what came before.
		for _, y := range slices.Clone(s.where(m.r.Route, m.about, about)) {
			if y[m.status] == mailReceived {
				z := s.edit(m.r.Route, num(y["id"]))
				z[m.status], z["version"] = mailRead, float64(num(z["version"])+1)
				p.wish(&s, num(y["id"]), wishRead)
			}
		}
	}
	if document {
		// The customer has exactly these pages, whatever happens to the record.
		name, raw, e := now.printPDF(route, id, form.Get("period"))
		if e != nil {
			return nil, e
		}
		file, e := k.add(now, &s, joinRecord(m.r.Route, mailID), name, raw)
		if e != nil {
			return nil, e
		}
		files = append([]string{strconv.Itoa(file)}, files...)
	}
	for _, x := range uploads {
		file, e := k.add(now, &s, joinRecord(m.r.Route, mailID), x.name, x.raw)
		if e != nil {
			return nil, e
		}
		files = append(files, strconv.Itoa(file))
	}
	if len(files) > 0 {
		s.edit(m.r.Route, mailID)[m.files] = strings.Join(files, ",")
	}
	if a.isTalk(route) {
		if e = p.said(&s, id, true, slices.Concat(to, cc), body, at); e != nil {
			return nil, e
		}
		x := s.edit(route, id)
		x[p.unread] = false
		if delete(x, p.until); form.Get("after") == talkDone {
			before := argString(x, p.state)
			x[p.state] = talkDone
			p.follows(&s, id, before, talkDone)
		} else if x[p.state] != talkOpen {
			before := argString(x, p.state)
			if x[p.state] = talkOpen; before == talkTrash {
				p.follows(&s, id, before, talkOpen)
			}
		}
	}
	if e = now.main().commit(s); e != nil {
		return nil, e
	}
	return Row{"id": mailID, "about": about, "status": mailQueued, "href": cmpOr(a.mailPath(route, id), a.home())}, nil
}

// mostLetters limits how many emails one step writes.
const mostLetters = 100

// letters prepares an email for each of several records of one kind, all from
// the same template. It says what stops an email, so that a person sees that
// before the others go out.
func (a *Engine) letters(route string, ids []int, template int) Row {
	return a.lettersOver(route, ids, template, "")
}

// lettersOver does the same for documents about a chosen period.
func (a *Engine) lettersOver(route string, ids []int, template int, period string) Row {
	if !a.mayMail(route) || a.resource(route) == nil || len(ids) == 0 {
		return nil
	}
	out := Row{"route": route, "template": template, "templates": []Row{}, "from": a.sender(), "ready": a.main().opt.Mailer != nil, "hold": int(mailHold / time.Second), "then": nil, "period": ""}
	items, count, more := []Row{}, 0, 0
	seen := map[int]bool{}
	for _, id := range ids {
		x := a.state.find(route, id)
		if x == nil || seen[id] {
			continue
		}
		if seen[id] = true; len(items) == mostLetters {
			more++
			continue
		}
		r := a.resource(route)
		item := Row{"id": id, "about": joinRecord(route, id), "number": numberOf(r, id), "title": a.recordTitle(*r, x), "href": a.mailPath(route, id), "to": "", "subject": "", "body": "", "document": nil, "problem": ""}
		if l := a.composeOver(route, id, template, period); l == nil {
			item["problem"] = a.say("It cannot go out at this step")
		} else {
			for _, k := range []string{"to", "subject", "body", "document"} {
				item[k] = l[k]
			}
			if len(l["templates"].([]Row)) > 0 {
				out["templates"], out["template"] = l["templates"], l["template"]
			}
			if l["period"] != "" {
				out["period"] = l["period"]
			}
			if l["then"] != nil {
				out["then"] = l["then"]
			}
			if l["to"] == "" {
				item["problem"] = a.say("There is no email address")
			} else if l["subject"] == "" || l["body"] == "" {
				item["problem"] = a.say("The template has no text")
			}
		}
		if item["problem"] == "" {
			count++
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil
	}
	out["items"], out["count"], out["more"] = items, count, more
	return out
}

// sendEach writes one email for each record. Each is saved on its own, so one
// that cannot go out does not stop the others.
func (a *Engine) sendEach(form url.Values) (Row, error) {
	route := form.Get("about")
	ids := []int{}
	for _, v := range form["rows"] {
		for part := range strings.SplitSeq(v, ",") {
			ids = append(ids, parseID(part))
		}
	}
	if len(ids) == 0 || len(ids) > mostLetters {
		return nil, fmt.Errorf("choose 1 to %d records", mostLetters)
	}
	if !a.mayMail(route) || a.resource(route) == nil {
		return nil, forbidden
	}
	period, e := a.printPeriod(route, form.Get("period"))
	if e != nil {
		return nil, e
	}
	done, failed, sent, left := []Row{}, []Row{}, []string{}, []string{}
	for _, id := range ids {
		b := a
		if a.root != nil {
			b = a.root.as(a.actor)
		}
		l := b.lettersOver(route, []int{id}, parseID(form.Get("template")), period)
		if l == nil || len(l["items"].([]Row)) == 0 {
			failed = append(failed, Row{"title": numberOf(a.resource(route), id), "reason": a.say("This record is not available.")})
			continue
		}
		item := l["items"].([]Row)[0]
		reason := argString(item, "problem")
		if reason == "" {
			in := url.Values{"about": {argString(item, "about")}, "to": {argString(item, "to")}, "subject": {argString(item, "subject")}, "body": {argString(item, "body")}, "period": {period}}
			if item["document"] != nil {
				in.Set("document", "1")
			}
			if then, ok := l["then"].(Row); ok {
				in.Set("then", argString(then, "name"))
			}
			x, e := b.sendMail(b.mailing(), in)
			if e == nil {
				sent = append(sent, fmt.Sprint(x["id"]))
			} else {
				reason = e.Error()
			}
		}
		title := argString(item, "number") + " " + argString(item, "title")
		if reason == "" {
			done = append(done, Row{"id": id, "title": title})
		} else {
			left = append(left, strconv.Itoa(id))
			failed = append(failed, Row{"id": id, "title": title, "reason": a.words().message(reason)})
		}
	}
	if len(done) == 0 {
		return nil, fmt.Errorf("no email was sent. %v: %v", failed[0]["title"], failed[0]["reason"])
	}
	next := url.Values{"about": {route}, "sent": {strings.Join(sent, ",")}, "rows": {strings.Join(left, ",")}}
	if period != "" {
		next.Set("period", period)
	}
	return Row{"label": a.say("Email"), "done": done, "failed": failed, "href": address("/email", next)}, nil
}

// cancelEach takes back the emails of a list that have not left yet.
func (a *Engine) cancelEach(list []string) (Row, error) {
	n := 0
	for _, id := range list {
		b := a
		if a.root != nil {
			b = a.root.as(a.actor)
		}
		m := b.mailing()
		if x := m.full.state.find(m.r.Route, parseID(id)); x == nil || x[m.status] != mailQueued {
			continue
		}
		if _, e := b.email(url.Values{"do": {"cancel"}, "id": {id}}); e == nil {
			n++
		}
	}
	if n == 0 {
		return nil, fmt.Errorf("these emails can no longer be taken back")
	}
	return Row{"count": n}, nil
}

// sentMails shows several emails of the caller after they were written.
func (a *Engine) sentMails(list string) Row {
	m := a.mailing()
	if m == nil || list == "" {
		return nil
	}
	items, waiting := []Row{}, []string{}
	for id := range strings.SplitSeq(list, ",") {
		x := m.full.state.find(m.r.Route, parseID(id))
		if x == nil || len(items) == mostLetters {
			continue
		}
		route, record := splitRecord(x[m.about])
		if !a.readsMail(route, record) || a.policy != nil && num(x[m.author]) != a.actor.User {
			continue
		}
		if x[m.status] == mailQueued {
			waiting = append(waiting, id)
		}
		items = append(items, Row{"id": x["id"], "to": argString(x, m.to), "subject": argString(x, m.subject), "status": x[m.status], "detail": a.words().message(argString(x, m.detail)), "number": numberOf(a.resource(route), record), "href": a.mailPath(route, record) + "#emails"})
	}
	return Row{"items": items, "waiting": strings.Join(waiting, ","), "count": len(waiting)}
}

// emails is what a page shows of the emails about one record, the latest first.
func (a *Engine) emails(route string, id int) Row {
	m := a.mailing()
	if m == nil || !a.readsMail(route, id) {
		return nil
	}
	leaves := a.leavesFrom(route, id)
	k := a.filing()
	about, items := joinRecord(route, id), []Row{}
	p := a.post()
	talk := a.isTalk(route) && p.copies() != nil && p.full.state.find(route, id)[p.state] != talkTrash
	for _, x := range m.full.state.where(m.r.Route, m.about, about) {
		status, author := argString(x, m.status), num(x[m.author])
		inside := status != mailReceived && status != mailRead
		mine := inside && a.mayMail(route) && (a.policy == nil || author == a.actor.User)
		files := []Row{}
		for text := range strings.SplitSeq(argString(x, m.files), ",") {
			if y := k.full.state.find(k.r.Route, parseID(text)); y != nil {
				row := a.fileRow(k, y)
				row["removed"] = y[k.removed] == true
				files = append(files, row)
			}
		}
		erased := argString(x, m.to) == erasedMail
		open := a.mayOpen(m, x)
		show := func(v string) string {
			if erased || open {
				return v
			}
			return m.discreet(v)
		}
		by := a.named(author)
		if author == 0 {
			by = cmpOr(a.companyName(), a.say("This application"))
		}
		if !inside {
			from := argString(x, m.from)
			if by = show(from); by == from && !erased {
				if y, e := mail.ParseAddress(from); e == nil {
					by = cmpOr(y.Name, y.Address)
				}
			}
			author = 0
		}
		// What people outside write is theirs. It needs the purpose, like their
		// address. Our own emails are open to whoever sees the record.
		body, closed := a.answersShown(argString(x, m.body)), !inside && !erased && !open
		if closed {
			body = ""
		}
		var shaped template.HTML
		if !closed && !erased {
			shaped = a.styledIn(m, x)
		}
		href := ""
		if open {
			href = fmt.Sprintf("/api/emails/%v", x["id"])
		}
		gone := false
		if talk {
			// Somebody deleted this one alone, in another program.
			y := p.copyOf(&p.full.state, num(x["id"]))
			gone = y != nil && goneFrom(p.copies().place(y))
		}
		items = append(items, Row{"id": x["id"], "gone": gone, "closed": closed, "from": show(argString(x, m.from)), "incoming": !inside, "fresh": status == mailReceived && a.mayMail(route), "to": show(argString(x, m.to)), "copy": show(argString(x, m.copy)), "toNames": namesOf(show(argString(x, m.to))), "copyNames": namesOf(show(argString(x, m.copy))), "subject": argString(x, m.subject), "rule": argString(x, m.rule), "body": body, "styled": shaped, "files": files, "status": status, "detail": a.words().message(argString(x, m.detail)), "at": argString(x, m.at), "author": author, "by": by, "href": href, "erased": erased, "cancel": mine && (status == mailQueued || status == mailFailed), "retry": mine && !erased && leaves && slices.Contains([]string{mailFailed, mailKept, mailCanceled}, status)})
	}
	slices.Reverse(items)
	return Row{"about": about, "count": len(items), "items": items, "may": a.goesOut(route, id), "ready": leaves || a.reaches(route, id, "")}
}

// namesOf leaves out the addresses of people whose names are known.
func namesOf(text string) string {
	list, e := addresses(text)
	if e != nil || len(list) == 0 {
		return text
	}
	names := make([]string, len(list))
	for i, x := range list {
		names[i] = cmp.Or(x.Name, x.Address)
	}
	return strings.Join(names, ", ")
}

// mayOpen tells whether the caller sees an email with its addresses. That
// takes the purpose of the addresses, or having written it.
func (a *Engine) mayOpen(m *mailing, x Row) bool {
	if route, id := splitRecord(x[m.about]); a.isTalk(route) {
		return a.readsMail(route, id)
	}
	status := argString(x, m.status)
	inside := status != mailReceived && status != mailRead
	return a.policy == nil || inside && num(x[m.author]) == a.actor.User || slices.Contains(a.actor.Purposes, m.r.field(m.Emails.To).Privacy.Purpose)
}

// discreet names the company of a person whose address the caller may not see.
// The general address of a company is no secret.
func (m *mailing) discreet(text string) string {
	list, _ := addresses(text)
	out := []string{}
	for _, x := range list {
		general := false
		for route, name := range m.Addresses {
			if m.full.resource(route).field(name).protected() {
				continue
			}
			general = general || len(m.full.state.where(route, m.full.resource(route).field(name).Key, x.Address)) > 0
		}
		if general {
			out = append(out, recipient{x.Name, x.Address}.String())
			continue
		}
		_, domain, _ := strings.Cut(x.Address, "@")
		out = append(out, "someone at "+domain)
	}
	return strings.Join(out, ", ")
}

// undelivered lists the emails of the caller that did not go out.
func (a *Engine) undelivered() []Row {
	m := a.mailing()
	if m == nil || a.actor.User <= 0 {
		return nil
	}
	var out []Row
	for _, x := range m.full.state.where(m.r.Route, m.status, mailFailed) {
		route, id := splitRecord(x[m.about])
		if num(x[m.author]) != a.actor.User || !a.reads(route, id) {
			continue
		}
		path := a.mailPath(route, id)
		if path != "" {
			path += "#emails"
		}
		out = append(out, Row{"key": joinRecord(m.r.Route, num(x["id"])), "resource": route, "id": id, "title": argString(x, m.subject), "number": numberOf(a.resource(route), id), "detail": a.words().message(argString(x, m.detail)), "value": "", "due": "", "href": path, "actions": []Row{}})
	}
	return out
}

const erasedMail = "[removed]"

// forget clears the emails about a record and those to the person or company
// it holds the address of.
func (m *mailing) forget(a *Engine, s *State, route string, id int) {
	about, address := joinRecord(route, id), ""
	name := m.Addresses[route]
	if m.People != nil && route == m.People.Resource {
		name = m.People.Address
	}
	if r := m.full.resource(route); name != "" {
		address = strings.ToLower(argString(m.full.state.find(route, id), r.field(name).Key))
	}
	sentTo := func(x Row) bool {
		if address == "" {
			return false
		}
		list, _ := addresses(argString(x, m.to) + "," + argString(x, m.copy) + "," + argString(x, m.from))
		return slices.ContainsFunc(list, func(y *mail.Address) bool { return strings.ToLower(y.Address) == address })
	}
	k := a.filing()
	if p := a.post(); p != nil {
		p.forget(s, about, address)
	}
	for _, x := range slices.Clone(s.all(m.r.Route)) {
		if x[m.about] != about && !sentTo(x) {
			continue
		}
		if p := a.post(); p != nil {
			// The email there is not ours to change any more.
			if z := p.copyOf(s, num(x["id"])); z != nil {
				s.remove(p.copies().r.Route, num(z["id"]))
			}
		}
		y := s.edit(m.r.Route, num(x["id"]))
		y[m.to], y[m.subject], y[m.body] = erasedMail, erasedMail, erasedMail
		delete(y, m.copy)
		delete(y, m.from)
		if m.styled != "" {
			delete(y, m.styled)
		}
		delete(y, m.detail)
		a.forgetInvitation(m, y)
		if status := argString(y, m.status); status == mailQueued || status == mailFailed {
			y[m.status] = mailCanceled
			delete(y, m.next)
		}
		y["version"] = float64(num(y["version"]) + 1)
		for _, f := range k.ofRecord(s, joinRecord(m.r.Route, num(x["id"]))) {
			k.take(s, num(f["id"]), erasedMail)
		}
	}
}

// letter is an email ready to leave. It holds no part of the state.
type letter struct {
	id       int
	from, to []string
	raw      []byte
	// digest tells that raw is not what leaves. The report is worked out first.
	digest bool
	// tries and until say which claim this is.
	tries int
	until string
	// signed is the sign-in it leaves by, of the mailbox box.
	signed *mailAccess
	box    int
}

// writeLetter builds the message of an email. A report goes along only on its
// way to who it is for, so nobody else can open it.
func (a *Engine) writeLetter(m *mailing, x Row, report ...*digest) (*letter, error) {
	k := a.filing()
	body, styled := argString(x, m.body), ""
	if m.styled != "" {
		styled = argString(x, m.styled)
	}
	route, id := splitRecord(x[m.about])
	body, styled = a.answersSent(body, route, id), a.answersSent(styled, route, id)
	stop := ""
	if m.leaves {
		// Only the email that leaves has the link, not a copy that a colleague opens.
		var e error
		if stop, e = a.mailingEnd(num(x["id"])); e != nil {
			return nil, e
		}
	}
	to, e := addresses(argString(x, m.to))
	if e != nil {
		return nil, e
	}
	cc, e := addresses(argString(x, m.copy))
	if e != nil {
		return nil, e
	}
	out := &letter{id: num(x["id"])}
	for _, y := range slices.Concat(to, cc) {
		out.to = append(out.to, y.Address)
	}
	var b bytes.Buffer
	header := func(name, value string) {
		if value != "" {
			// Long lists of addresses continue on the next line.
			fmt.Fprintf(&b, "%s: %s\r\n", name, strings.ReplaceAll(value, ", ", ",\r\n "))
		}
	}
	domain := "localhost"
	set := a.main().opt.Mailer
	box := a.post().letterBox(splitRecord(x[m.about]))
	signed, leaves, e := a.leavesBy(box)
	if e != nil {
		return nil, e
	}
	if signed != nil {
		out.box, out.signed = num(box["id"]), signed
	}
	outside := argString(x, m.from)
	if outside != "" {
		header("From", outside)
	} else if box != nil && (set != nil || leaves) {
		from := a.post().sender(box)
		out.from = []string{from.address}
		_, domain, _ = strings.Cut(from.address, "@")
		header("From", from.String())
	} else if set != nil {
		from, e := mail.ParseAddress(set.From)
		if e != nil {
			return nil, e
		}
		out.from = []string{from.Address}
		_, domain, _ = strings.Cut(from.Address, "@")
		from.Name = cmpOr(from.Name, a.companyName())
		fmt.Fprintf(&b, "From: %s\r\n", from.String())
		if set.ReplyTo != "" {
			header("Reply-To", set.ReplyTo)
		}
	} else {
		// Mail programs open such a file as a draft.
		header("X-Unsent", "1")
	}
	if stop != "" {
		// Mail programs show a button to stop with these.
		header("List-Unsubscribe", "<"+stop+">")
		header("List-Unsubscribe-Post", "List-Unsubscribe=One-Click")
		header("Precedence", "bulk")
		body += "\n\n" + a.say("Do you want no more of these emails?") + " " + stop
	}
	header("To", joinAddresses(to))
	header("Cc", joinAddresses(cc))
	// A line of an email holds up to 998 letters.
	fmt.Fprintf(&b, "Subject: %s\r\n", strings.ReplaceAll(mime.QEncoding.Encode("utf-8", argString(x, m.subject)), "?= =?", "?=\r\n =?"))
	at, e := time.Parse(time.RFC3339Nano, argString(x, m.at))
	if e != nil {
		at = time.Now().UTC()
	}
	fmt.Fprintf(&b, "Date: %s\r\n", at.Format(time.RFC1123Z))
	random := make([]byte, 12)
	rand.Read(random)
	// The same email has the same name on every try, so a mail server that got
	// it twice can show it once.
	if outside == "" {
		name := fmt.Sprintf("<%d.%d@%s>", at.UnixNano(), out.id, domain)
		fmt.Fprintf(&b, "Message-ID: %s\r\n", name)
		if signed != nil || set != nil && len(out.from) > 0 && slices.ContainsFunc(set.Boxes, func(b BoxServer) bool { return b.Both && strings.EqualFold(b.Address, out.from[0]) }) {
			// Some providers give it another name. This one tells that it is ours.
			fmt.Fprintf(&b, "%s: %s\r\n", ownNameHeader, name)
		}
		if x[m.author] == nil {
			// No program answers this one, so two of them never write in turns.
			header("Auto-Submitted", "auto-replied")
		} else if argString(x, m.rule) != "" || a.isDigest(m, x) {
			header("Auto-Submitted", "auto-generated")
		}
		if m.Incoming != nil {
			// The email joins the conversation in the mail program of the customer.
			before := ""
			for _, y := range m.full.state.where(m.r.Route, m.about, argString(x, m.about)) {
				if key := argString(y, m.key); strings.Contains(key, "@") && num(y["id"]) < out.id {
					before = key
				}
			}
			if before != "" {
				header("In-Reply-To", "<"+before+">")
				header("References", "<"+before+">")
			}
		}
	}
	header("MIME-Version", "1.0")
	plain := func() {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
		q := quotedprintable.NewWriter(&b)
		q.Write([]byte(strings.ReplaceAll(body, "\n", "\r\n") + "\r\n"))
		q.Close()
	}
	text := plain
	if styled != "" {
		text = func() {
			edge := "bk-text-" + hex.EncodeToString(random)
			fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n--%s\r\n", edge, edge)
			plain()
			fmt.Fprintf(&b, "\r\n--%s\r\n", edge)
			writeStyled(&b, readStyled(styled))
			fmt.Fprintf(&b, "\r\n--%s--\r\n", edge)
		}
	}
	if len(report) > 0 {
		report[0].write(&b, random)
		out.raw = b.Bytes()
		return out, nil
	}
	if a.withInvitation(&b, m, x, random, text) {
		out.raw = b.Bytes()
		return out, nil
	}
	names := strings.FieldsFunc(argString(x, m.files), func(r rune) bool { return r == ',' })
	if len(names) == 0 {
		text()
		out.raw = b.Bytes()
		return out, nil
	}
	edge := "bk-" + hex.EncodeToString(random)
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n--%s\r\n", edge, edge)
	text()
	for _, name := range names {
		f := k.full.state.find(k.r.Route, parseID(name))
		if f == nil || f[k.removed] == true {
			return nil, fmt.Errorf("a file of this email was removed")
		}
		raw, e := a.readBlob(argString(f, k.store), argString(f, k.key))
		if e != nil {
			return nil, e
		}
		title := argString(f, k.title)
		fmt.Fprintf(&b, "\r\n--%s\r\nContent-Type: %s\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: %s\r\n\r\n", edge, argString(f, k.kind), cmpOr(mime.FormatMediaType("attachment", map[string]string{"filename": title}), "attachment"))
		coded := base64.StdEncoding.EncodeToString(raw)
		for len(coded) > 76 {
			b.WriteString(coded[:76] + "\r\n")
			coded = coded[76:]
		}
		b.WriteString(coded)
	}
	fmt.Fprintf(&b, "\r\n--%s--\r\n", edge)
	out.raw = b.Bytes()
	return out, nil
}

// enclosed reads the files that a person adds to an email.
func enclosed(r *http.Request) ([]receivedFile, error) {
	if r.MultipartForm == nil {
		return nil, nil
	}
	var out []receivedFile
	size := 0
	for _, part := range r.MultipartForm.File["add"] {
		if part.Size == 0 && part.Filename == "" {
			continue
		}
		in, e := part.Open()
		if e != nil {
			return nil, e
		}
		raw, e := io.ReadAll(io.LimitReader(in, maxMailBytes+1))
		in.Close()
		if e != nil {
			return nil, e
		}
		if size += len(raw); size > maxMailBytes {
			return nil, fmt.Errorf("an email holds up to %d MB of files", maxMailBytes>>20)
		}
		out = append(out, receivedFile{part.Filename, raw})
	}
	return out, nil
}

func (a *Engine) mailHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if a.config.Mail == nil || !editor && a.policy == nil {
		return false
	}
	if text, ok := strings.CutPrefix(r.URL.Path, "/api/emails/"); ok && r.Method == "GET" {
		m := a.mailing()
		x := m.full.state.find(m.r.Route, parseID(text))
		if x == nil || !a.readsMail(splitRecord(x[m.about])) || argString(x, m.to) == erasedMail || !a.mayOpen(m, x) {
			http.NotFound(w, r)
			return true
		}
		l, e := a.writeLetter(m, x)
		if e != nil {
			http.Error(w, e.Error(), 410)
			return true
		}
		a.sendFile(w, r, fileName(argString(x, m.subject)+".eml"), "message/rfc822", l.raw)
		return true
	}
	if r.URL.Path == "/api/mailbox" && a.config.Mail.Boxes != nil {
		if r.Method != "POST" {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return true
		}
		if r.ParseForm() != nil {
			http.Error(w, "Invalid form", 400)
			return true
		}
		x, e := a.boxChange(r.PostForm)
		if e == nil && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
		return true
	}
	if r.URL.Path != "/api/emails" {
		return false
	}
	switch r.Method {
	case "GET":
		out := a.emails(splitRecord(a.recordLink(r.URL.Query().Get("about"))))
		if out == nil {
			result(w, nil, missing)
			return true
		}
		reply(w, out)
	case "POST":
		if e := r.ParseMultipartForm(maxMailBytes + formRoom); e != nil && !errors.Is(e, http.ErrNotMultipart) {
			http.Error(w, "Invalid form", 400)
			return true
		}
		uploads, e := enclosed(r)
		var x Row
		if e == nil {
			x, e = a.email(r.PostForm, uploads...)
		}
		if e == nil && r.Header.Get("Accept") != "application/json" {
			back := a.formReturn(r)
			if to := argString(x, "href"); to != "" {
				back = to + "#emails"
			}
			http.Redirect(w, r, back, 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// startMail sends what waits, one email after the other.
func (a *Engine) startMail() {
	if a.config.Mail == nil || a.opt.ReadAPI {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopMail, a.mailDone = cancel, make(chan struct{})
	go func() {
		defer close(a.mailDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var sent bool
				if e := steady(func() (e error) { sent, e = a.mailNext(ctx, a.now()); return }); !sent || e != nil {
					break
				}
			}
		}
	}()
}

// mailNext sends one email that is due, and tells whether there was one. An
// email is marked before it leaves. If the server stops in between, nobody
// knows whether it arrived, so it is never sent again without a person.
func (a *Engine) mailNext(ctx context.Context, now time.Time) (bool, error) {
	release, e := a.acquire(!a.distant())
	if e != nil {
		return false, e
	}
	due := a.dueMail(now) != nil
	release()
	if !due {
		return false, nil
	}
	l, e := a.claimMail(now)
	if e != nil || l == nil {
		return e == nil, e
	}
	var sent error
	if l.digest {
		sent = a.fillDigest(l)
	}
	if sent == nil {
		if l.signed != nil {
			sent = a.sendSigned(ctx, l.box, l.signed, l)
		} else {
			sent = a.opt.Mailer.outlet(l.from).send(ctx, l)
		}
	}
	return true, a.settleMail(l, sent, a.now())
}
func (a *Engine) dueMail(now time.Time) Row {
	m := a.mailing()
	if m == nil {
		return nil
	}
	for _, status := range []string{mailQueued, mailSending} {
		var later Row
		for _, x := range a.state.where(m.r.Route, m.status, status) {
			if at, e := time.Parse(time.RFC3339Nano, argString(x, m.next)); e == nil && now.Before(at) {
				continue
			}
			// What somebody wrote to one person goes before an email to many.
			if !a.isMailing(num(x["id"])) {
				return x
			} else if later == nil {
				later = x
			}
		}
		if later != nil {
			return later
		}
	}
	return nil
}
func (a *Engine) mailChange(id int, change func(m *mailing, y Row)) error {
	m := a.mailing()
	s := a.state.clone()
	y := s.edit(m.r.Route, id)
	if y == nil {
		return missing
	}
	change(m, y)
	y["version"] = float64(num(y["version"]) + 1)
	if y[m.status] == mailSent {
		if e := a.saves(a.post(), &s, y); e != nil {
			return e
		}
	}
	if route, talk := splitRecord(y[m.about]); a.isTalk(route) && y[m.status] == mailFailed && s.find(route, talk) != nil {
		// What could not leave comes back to whoever wrote it.
		p := a.post()
		p.fresh(&s, talk)
		x := s.edit(route, talk)
		x[p.ours], x["version"] = false, float64(num(x["version"])+1)
	}
	return a.commit(s)
}
func (a *Engine) claimMail(now time.Time) (*letter, error) {
	done, e := a.beginDecision()
	if e != nil {
		return nil, e
	}
	defer done()
	a.principal, a.origin = "worker", "mail"
	x := a.dueMail(now)
	if x == nil {
		return nil, nil
	}
	m, id := a.mailing(), num(x["id"])
	stop := func(status, detail string) (*letter, error) {
		return nil, a.mailChange(id, func(m *mailing, y Row) {
			y[m.status] = status
			delete(y, m.next)
			delete(y, m.detail)
			if detail != "" {
				y[m.detail] = detail
			}
		})
	}
	if x[m.status] == mailSending {
		return stop(mailFailed, "Sending was interrupted. The email may have arrived, so ask before you send it again.")
	}
	signed, leaves, e := a.leavesBy(a.post().letterBox(splitRecord(x[m.about])))
	if e != nil {
		return nil, e
	}
	if signed != nil && !leaves {
		return stop(mailKept, mailOnlyRead)
	}
	if !leaves {
		if route, about := splitRecord(x[m.about]); a.reaches(route, about, argString(x, m.to)+","+argString(x, m.copy)) {
			// They read it in the portal, so it did arrive.
			return stop(mailSent, "")
		}
		return stop(mailKept, "")
	}
	m.leaves = true
	l, e := a.writeLetter(m, x)
	if e == nil {
		l.digest = a.isDigest(m, x)
	}
	if omitted := (mailOmitted{}); errors.As(e, &omitted) {
		return stop(mailCanceled, sentence(e.Error()))
	} else if e != nil {
		return stop(mailFailed, e.Error())
	}
	l.tries, l.until = num(x[m.tries])+1, now.UTC().Add(10*time.Minute).Format(time.RFC3339Nano)
	return l, a.mailChange(id, func(m *mailing, y Row) {
		y[m.status], y[m.tries], y[m.next] = mailSending, float64(l.tries), l.until
	})
}

// mailFault says whether another try can help.
type mailFault struct {
	text  string
	again bool
}

func (f *mailFault) Error() string { return f.text }

// holdsMail tells whether an email is still being sent by this claim.
func (l *letter) holdsMail(m *mailing, y Row) bool {
	at, e := time.Parse(time.RFC3339Nano, argString(y, m.next))
	until, _ := time.Parse(time.RFC3339Nano, l.until)
	return y[m.status] == mailSending && num(y[m.tries]) == l.tries && e == nil && at.Sub(until).Abs() < time.Millisecond
}

// settleMail notes what became of an email. A server that stood still for long
// finds that others went on with it. Then only that it did leave still counts,
// so nobody sends it once more.
func (a *Engine) settleMail(l *letter, sent error, now time.Time) error {
	done, e := a.beginDecision()
	if e != nil {
		return e
	}
	defer done()
	a.principal, a.origin = "worker", "mail"
	m := a.mailing()
	y := a.state.find(m.r.Route, l.id)
	if y == nil {
		return missing
	}
	if !l.holdsMail(m, y) && (sent != nil || !slices.Contains([]string{mailFailed, mailQueued, mailCanceled}, argString(y, m.status))) {
		return nil
	}
	return a.mailChange(l.id, func(m *mailing, y Row) {
		delete(y, m.next)
		delete(y, m.detail)
		if sent == nil {
			y[m.status] = mailSent
			return
		}
		detail := []rune(sent.Error())
		y[m.detail] = string(detail[:min(len(detail), cmp.Or(m.r.field(m.Emails.Detail).Limit, 300))])
		if omitted := (mailOmitted{}); errors.As(sent, &omitted) {
			y[m.status] = mailCanceled
			return
		}
		fault := &mailFault{}
		if tries := num(y[m.tries]); errors.As(sent, &fault) && fault.again && tries < mailTries && argString(y, m.to) != erasedMail {
			// After 1, 4, 16, 64 and 256 minutes.
			y[m.status], y[m.next] = mailQueued, now.UTC().Add(time.Minute<<(2*(tries-1))).Format(time.RFC3339Nano)
			return
		}
		y[m.status] = mailFailed
	})
}

// send hands a letter to the mail server.
func (m *Mailer) send(ctx context.Context, l *letter) error {
	if m.Folder != "" {
		if e := os.MkdirAll(m.Folder, 0700); e != nil {
			return &mailFault{"The mail folder cannot be written.", true}
		}
		if e := writePrivate(filepath.Join(m.Folder, fmt.Sprintf("%d-%d-%s.eml", l.id, time.Now().UnixNano(), newNonce()[:6])), l.raw); e != nil {
			return &mailFault{"The mail folder cannot be written.", true}
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	host, _, _ := net.SplitHostPort(m.Server)
	secure, e := secureTo(host, m.Authority)
	if e != nil {
		return &mailFault{e.Error(), true}
	}
	var conn net.Conn
	switch {
	case m.Security == "tls":
		conn, e = (&tls.Dialer{Config: secure}).DialContext(ctx, "tcp", m.Server)
	case m.Security == "" || m.Security == "starttls" || m.Security == "none" && localHost(host):
		conn, e = (&net.Dialer{}).DialContext(ctx, "tcp", m.Server)
	default:
		return &mailFault{"The mail server offers no secure connection.", false}
	}
	if e != nil {
		if why := notSecure(host, e); why != nil {
			return &mailFault{why.Error(), true}
		}
		return &mailFault{"The mail server cannot be reached.", true}
	}
	defer conn.Close()
	if at, ok := ctx.Deadline(); ok {
		conn.SetDeadline(at)
	}
	// Nobody waits for a slow server when the work has to end. Once the letter
	// is on its way it does wait, because otherwise it could go out twice.
	leave := context.AfterFunc(ctx, func() { conn.Close() })
	defer leave()
	// Whatever the server answers before the letter is complete, nothing left.
	answer := func(what string, e error) error {
		reply := &textproto.Error{}
		if errors.As(e, &reply) {
			return &mailFault{fmt.Sprintf("The mail server %s: %d %s", what, reply.Code, strings.Join(strings.Fields(reply.Msg), " ")), reply.Code < 500}
		}
		return &mailFault{"The connection to the mail server broke off.", true}
	}
	c, e := smtp.NewClient(conn, host)
	if e != nil {
		return answer("did not answer", e)
	}
	defer c.Close()
	if e = c.Hello("localhost"); e != nil {
		return answer("did not answer", e)
	}
	if m.Security == "" || m.Security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &mailFault{"The mail server offers no secure connection.", false}
		}
		if e = c.StartTLS(secure); e != nil {
			if why := notSecure(host, e); why != nil {
				return &mailFault{why.Error(), true} // Somebody can renew it.
			}
			return &mailFault{"The connection to the mail server could not be secured.", true}
		}
	}
	if m.User != "" {
		if e = c.Auth(smtp.PlainAuth("", m.User, m.Password, host)); e != nil {
			// Its own words could repeat the password.
			if reply := (&textproto.Error{}); errors.As(e, &reply) {
				return &mailFault{fmt.Sprintf("The mail server refused the sign-in: %d", reply.Code), reply.Code < 500}
			}
			return answer("refused the sign-in", e)
		}
	}
	if e = c.Mail(l.from[0]); e != nil {
		return answer("refused the sender", e)
	}
	for _, to := range l.to {
		if e = c.Rcpt(to); e != nil {
			return answer("refused "+to, e)
		}
	}
	w, e := c.Data()
	if e != nil {
		return answer("refused the email", e)
	}
	if !leave() {
		return answer("refused the email", ctx.Err())
	}
	if _, e = w.Write(l.raw); e != nil {
		return answer("refused the email", e)
	}
	if e = w.Close(); e != nil {
		if reply := (&textproto.Error{}); errors.As(e, &reply) {
			return answer("refused the email", e)
		}
		return &mailFault{"The mail server did not confirm the email. It may have arrived, so ask before you send it again.", false}
	}
	c.Quit()
	return nil
}
