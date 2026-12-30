package binnenkern

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// An automation writes an email like a person does: it is a record on the
// document, saved with the rest of the run, and the worker for mail sends it.

const (
	// An automation that goes wrong must not fill the mailbox of a customer.
	mostLettersADay = 500
	mostLettersEach = 3
)

var errNobody = fmt.Errorf("whoever made this automation is not here any more. Save it again to put your name to it")

// amid reads the workspace the way a run has changed it so far.
func (a *Engine) amid(s *State) *Engine {
	return &Engine{actor: a.actor, config: a.main().config, model: a.main().model, state: *s, opt: a.opt}
}

// writesLetters tells whether rules can send an email about these records.
func (a *Engine) writesLetters(r *Resource) bool {
	m := a.config.Mail
	if m == nil || r == nil || m.Emails.Rule == "" || a.isTalk(r.Route) {
		return false
	}
	_, ok := m.Records[r.Route]
	return ok
}

// sayable tells whether a word in braces stands for something of a record.
func (a *Engine) sayable(r *Resource, m string) bool {
	word := strings.Trim(m, "{}")
	if slices.Contains(ownWords, word) {
		return r != nil || word == "today" || word == "me" || word == "company"
	}
	if r == nil {
		return false
	}
	if a.config.Mail != nil && a.config.Mail.Records[r.Route].Words[word] != "" {
		return true
	}
	return testable(r.spoken(m))
}

// saying puts the values of a record in a text, the way people write them.
// What has no value goes together with the space before it.
func (a *Engine) saying(r *Resource, row Row, person int, first, text string) string {
	var b strings.Builder
	at := 0
	for _, m := range inBraces.FindAllStringIndex(text, -1) {
		word, value := text[m[0]:m[1]], ""
		if !a.sayable(r, word) {
			continue
		}
		switch name := strings.Trim(word, "{}"); name {
		case "number":
			value = numberOf(r, num(row["id"]))
		case "title":
			value = a.recordTitle(*r, row)
		case "first name":
			value = first
		case "me":
			value = a.named(person)
		case "company":
			value = a.companyName()
		case "today":
			value = a.fullDate(a.day(0))
		default:
			if a.config.Mail != nil {
				name = cmpOr(a.config.Mail.Records[r.Route].Words[name], name)
			}
			value = a.mailValue(r, row, r.spoken(name).Name)
		}
		before := text[at:m[0]]
		if value == "" {
			before = strings.TrimSuffix(before, " ")
		}
		b.WriteString(before + value)
		at = m[1]
	}
	return b.String() + text[at:]
}

func (a *Engine) proveLetter(r *Resource, step automationStep) error {
	if !a.writesLetters(r) {
		return fmt.Errorf("there are no emails about %s", inside(r.plural()))
	}
	if to, e := addresses(step.To); e != nil {
		return e
	} else if len(to) > maxRecipients {
		return fmt.Errorf("write to 1 to %d addresses", maxRecipients)
	}
	m := a.mailing()
	for _, x := range []struct {
		field *Field
		what  string
		text  string
	}{{m.r.field(m.Emails.Subject), "a subject", step.Subject}, {m.r.field(m.Emails.Body), "a text", step.Text}} {
		if limit := cmp.Or(x.field.Limit, 10000); strings.TrimSpace(x.text) == "" || utf8.RuneCountInString(x.text) > limit {
			return fmt.Errorf("the email needs %s of up to %d characters", x.what, limit)
		}
		for _, m := range inBraces.FindAllString(x.text, -1) {
			if !a.sayable(r, m) {
				return fmt.Errorf("the email names %s, which is not on the record", m)
			}
		}
	}
	if _, ok := a.config.Prints[r.Route]; step.Document && !ok {
		return fmt.Errorf("%s has no document", inside(r.noun()))
	}
	return nil
}

// writeFor puts the email of a step in the queue.
func (a *Engine) writeFor(s *State, c *automating, r *Resource, row, rule Row, step automationStep) (string, error) {
	m, id, person := a.mailing(), num(row["id"]), num(rule[c.person])
	// The email shows what the steps before it changed.
	now := a.amid(s)
	if a.state.find(a.config.IdentityResource, person) == nil {
		return "", errNobody
	}
	for _, view := range m.Records[r.Route].Not {
		if now.eligible(Action{Resource: r.Route, Scope: view}, row) {
			return "", fmt.Errorf("%s cannot go out by email in this state. Let the automation wait for a change of the record that makes it ready", numberOf(r, id))
		}
	}
	to, first := step.To, ""
	if to == "" {
		if to, first = now.nearest(r.Route, id); to == "" {
			return "", fmt.Errorf("%s has nobody with an email address", numberOf(r, id))
		}
	}
	list, e := addresses(to)
	if e != nil {
		return "", e
	}
	about, name, at := joinRecord(r.Route, id), argString(rule, c.name), a.now()
	today, each := 0, 0
	for _, x := range s.where(m.r.Route, m.rule, name) {
		if then, e := time.Parse(time.RFC3339Nano, argString(x, m.at)); e == nil && at.Sub(then) < 24*time.Hour {
			if today++; x[m.about] == about {
				each++
			}
		}
	}
	if each >= mostLettersEach {
		return "", fmt.Errorf("this automation wrote %d emails about %s in a day, so it stopped", each, numberOf(r, id))
	}
	if today >= mostLettersADay {
		return "", fmt.Errorf("this automation wrote %d emails in a day, so it stopped", today)
	}
	cut := func(field, text string) string {
		letters := []rune(strings.TrimSpace(text))
		return string(letters[:min(len(letters), cmp.Or(m.r.field(field).Limit, 10000))])
	}
	said := now.towards(r.Route, id)
	spoken := said.resource(r.Route)
	subject := cut(m.Emails.Subject, strings.Join(strings.Fields(said.saying(spoken, row, person, first, step.Subject)), " "))
	body := cut(m.Emails.Body, said.saying(spoken, row, person, first, step.Text))
	if subject == "" || body == "" {
		return "", fmt.Errorf("the email is empty for %s", numberOf(r, id))
	}
	in := Row{m.Emails.About: about, m.Emails.Author: float64(person), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.To: joinAddresses(list), m.Emails.Subject: subject, m.Emails.Body: body, m.Emails.Status: mailQueued, m.Emails.Tries: 0.0, m.Emails.Next: at.Add(mailHold).Format(time.RFC3339Nano), m.Emails.Rule: name}
	x, e := m.full.applyDocument(s, *m.r, 0, in, true, keptAction)
	if e != nil {
		return "", e
	}
	line := "Wrote an email to " + namesOf(joinAddresses(list)) + ": " + subject
	if num(rule["id"]) > 0 {
		// What a run says stays, also after somebody has to be forgotten. The email
		// itself says who got it.
		line = "Wrote an email: " + strings.Join(strings.Fields(inBraces.ReplaceAllStringFunc(step.Subject, func(m string) string {
			if m == "{number}" {
				return numberOf(r, id)
			}
			return "…"
		})), " ")
	}
	if !step.Document {
		return line, nil
	}
	// A trial has no run, so it leaves no file behind.
	title, raw, e := now.printPDF(r.Route, id, "")
	if e != nil {
		return "", e
	}
	if len(raw) > maxMailBytes {
		return "", fmt.Errorf("an email holds up to %d MB of files", maxMailBytes>>20)
	}
	if num(rule["id"]) > 0 {
		file, e := a.filing().add(a, s, joinRecord(m.r.Route, num(x["id"])), title, raw)
		if e != nil {
			return "", e
		}
		s.edit(m.r.Route, num(x["id"]))[m.files] = strconv.Itoa(file)
	}
	return line + " with " + title, nil
}

// nearest is the address that an email about a record goes to by itself, and
// the first name when it belongs to a person.
func (a *Engine) nearest(route string, id int) (to, first string) {
	who := a.recipients(route, id)
	if len(who) == 0 {
		return "", ""
	}
	if p := a.config.Mail.People; p != nil {
		of := a.resource(p.Resource)
		if f := of.fieldOrNil(p.Address); f != nil && len(a.state.where(of.Route, f.Key, who[0].address)) > 0 {
			first, _, _ = strings.Cut(who[0].name, " ")
		}
	}
	return who[0].String(), first
}

// emailMade sends the standard email about a record that an action made. A
// template that the company wrote for these records goes before it.
func (a *Engine) emailMade(s *State, route string, id int) error {
	m, now := a.main().mailing(), a.amid(s)
	r := a.main().resource(route)
	to, first := now.nearest(route, id)
	if to == "" {
		// A schedule passes over whoever cannot be reached.
		return refused{nothingLeft, "There is nobody with an email address to write to."}
	}
	said := now.towards(route, id)
	from := said.config.Mail.Records[route]
	subject, body := from.Subject, from.Body
	t := a.main().resource(m.Templates.Resource)
	for _, x := range s.where(t.Route, t.field(m.Templates.For).Key, route) {
		subject, body = argString(x, t.field(m.Templates.Subject).Key), argString(x, t.field(m.Templates.Body).Key)
		break
	}
	if link := "{" + answerWord + "}"; strings.Contains(body, link) {
		if a.main().opt.Address == "" || a.main().lobby == nil {
			return refuse("This server does not know its own address yet, so a link in an email would lead nowhere.")
		}
		// The secret itself is not kept. It comes in when the email goes out.
		body = strings.ReplaceAll(body, link, answerKept)
	}
	at := a.main().now()
	cut := func(field, text string) string {
		letters := []rune(strings.TrimSpace(text))
		return string(letters[:min(len(letters), cmp.Or(m.r.field(field).Limit, 10000))])
	}
	in := Row{m.Emails.About: joinRecord(route, id), m.Emails.At: at.Format(time.RFC3339Nano), m.Emails.To: to, m.Emails.Status: mailQueued, m.Emails.Tries: 0.0, m.Emails.Next: at.Add(mailHold).Format(time.RFC3339Nano)}
	in[m.Emails.Subject] = cut(m.Emails.Subject, strings.Join(strings.Fields(said.mailText(subject, route, id, first)), " "))
	in[m.Emails.Body] = cut(m.Emails.Body, said.mailText(body, route, id, first))
	for _, k := range []string{m.Emails.Subject, m.Emails.Body} {
		if left := mailWord.FindString(in[k].(string)); left != "" || in[k] == "" {
			return refuse("The email about %s is empty or has a word nobody knows: %s", numberOf(r, id), left)
		}
	}
	if a.actor.User > 0 {
		in[m.Emails.Author] = float64(a.actor.User)
	}
	_, e := m.full.applyDocument(s, *m.r, 0, in, true, keptAction)
	return e
}

func (a *Engine) checkActionEmails() error {
	for _, name := range sortedKeys(a.config.Actions) {
		d := a.config.Actions[name]
		if !d.Email {
			continue
		}
		if m := a.config.Mail; m == nil || d.Creates == nil || m.Records[d.Creates.Create].Subject == "" || m.Records[d.Creates.Create].Body == "" {
			return fmt.Errorf("action %s needs the standard email about what it creates", name)
		}
	}
	return nil
}
