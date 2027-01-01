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

// PortalOwnForms are public forms that people make while the application runs,
// such as one for each campaign. A form is a record and its questions are the
// lines of it. All of them open the same kind of record.
type PortalOwnForms struct {
	Resource, Title, Button string
	// Status says with Open that visitors can fill it in.
	Status, Open string
	Text         string `json:"Text,omitempty"`
	Done         string `json:"Done,omitempty"`
	Opens        string
	// Values are the same for every new record. Copy takes over fields of the
	// form, such as its campaign, and Link names the form itself.
	Values Row               `json:"Values,omitempty"`
	Copy   map[string]string `json:"Copy,omitempty"`
	Link   string            `json:"Link,omitempty"`
	// Rest is the text field for answers that have no field of their own.
	Rest string
	// Titled are fields that have to have a value. They get the title of the form
	// when nobody asked for them. An answer never goes there by itself, because it
	// could be personal and these may not be.
	Titled    []string `json:"Titled,omitempty"`
	Questions OwnQuestions
}
type OwnQuestions struct {
	Resource, Label, Kind, Into, Choices, Optional string
	// Kinds gives each choice of Kind the kind of a PortalInput, or "choice".
	Kinds map[string]string
	// Fields says which field each choice of Into fills in.
	Fields map[string]string
	// Homes says where the answers to a kind of question go when they would end
	// up in Rest. That text loses what looks like an address when it is saved.
	Homes map[string]string `json:"Homes,omitempty"`
	// Emails lists the choices of Into that hold an email address.
	Emails []string `json:"Emails,omitempty"`
}

const (
	ownFormWord    = "own-"
	mostQuestions  = 40
	mostFormChoice = 40
)

func (a *Engine) checkOwnForms(c *PortalOwnForms) error {
	r, to, q := a.resource(c.Resource), a.resource(c.Opens), a.resource(c.Questions.Resource)
	if r == nil || to == nil || q == nil || a.config.Lines[q.Route].Parent != r.Route || slices.Contains(a.internal(), c.Opens) {
		return fmt.Errorf("forms that people make need a list, their questions as lines, and what they open")
	}
	for _, x := range []struct {
		r        *Resource
		name     string
		kind     string
		optional bool
	}{{r, c.Title, "string", false}, {r, c.Button, "string", false}, {r, c.Status, "string", false}, {r, c.Text, "string", true}, {r, c.Done, "string", true}, {to, c.Rest, "string", false}, {to, c.Link, "integer", true},
		{q, c.Questions.Label, "string", false}, {q, c.Questions.Kind, "string", false}, {q, c.Questions.Into, "string", false}, {q, c.Questions.Choices, "string", false}, {q, c.Questions.Optional, "boolean", false}} {
		if x.name == "" && x.optional {
			continue
		}
		if f := x.r.field(x.name); f == nil || f.Type != x.kind || f.Private {
			return fmt.Errorf("forms that people make cannot use %q", x.name)
		}
	}
	if !slices.Contains(r.field(c.Status).Enum, c.Open) {
		return fmt.Errorf("a form needs a status in which it is open")
	}
	if c.Link != "" && to.field(c.Link).Ref != r.Route {
		return fmt.Errorf("%q is no link to the form", c.Link)
	}
	for name, from := range c.Copy {
		f, g := to.field(name), r.field(from)
		if f == nil || g == nil || f.Type != g.Type || f.Ref != g.Ref {
			return fmt.Errorf("a form cannot copy %q to %q", from, name)
		}
	}
	for name := range c.Values {
		if to.field(name) == nil {
			return fmt.Errorf("a form cannot fill in %q", name)
		}
	}
	for _, k := range q.field(c.Questions.Kind).Enum {
		if kind := c.Questions.Kinds[k]; !slices.Contains([]string{"text", "long", "email", "phone", "date", "choice"}, kind) {
			return fmt.Errorf("a question of the kind %q asks for nothing", k)
		}
	}
	for into, name := range c.Questions.Fields {
		if f := to.field(name); f == nil || f.Type != "string" || f.Private || f.Ref != "" || !slices.Contains(q.field(c.Questions.Into).Enum, into) {
			return fmt.Errorf("a question cannot fill in %q", name)
		}
	}
	for _, name := range c.Titled {
		if f := to.field(name); f == nil || f.Type != "string" || f.Ref != "" {
			return fmt.Errorf("the title of a form cannot be %q", name)
		}
	}
	for kind, into := range c.Questions.Homes {
		if !slices.Contains(q.field(c.Questions.Kind).Enum, kind) || c.Questions.Fields[into] == "" {
			return fmt.Errorf("answers of the kind %q cannot go to %q", kind, into)
		}
	}
	return nil
}

// ownForm finds a form that is switched on, by the last part of its address.
// The caller holds the lock.
func (a *Engine) ownForm(name string) (PortalForm, Row, bool) {
	p := a.config.Portal
	number, ok := strings.CutPrefix(name, ownFormWord)
	if p == nil || p.Own == nil || !ok {
		return PortalForm{}, nil, false
	}
	c, id := p.Own, parseID(number)
	x := a.state.find(c.Resource, id)
	if x == nil || strconv.Itoa(id) != number {
		return PortalForm{}, nil, false
	}
	if x[a.resource(c.Resource).field(c.Status).Key] != c.Open {
		return PortalForm{}, nil, false
	}
	f, e := a.builtForm(c, x)
	return f, x, e == nil
}

// into is the choice that says where an answer goes, and the field.
func (c *PortalOwnForms) into(q *Resource, y Row) (choice, field string) {
	choice = argString(y, q.field(c.Questions.Into).Key)
	if home := c.Questions.Homes[argString(y, q.field(c.Questions.Kind).Key)]; home != "" && c.Questions.Fields[choice] == "" {
		choice = home
	}
	return choice, c.Questions.Fields[choice]
}

// builtForm makes the page of a form, or tells what is wrong with its questions.
func (a *Engine) builtForm(c *PortalOwnForms, x Row) (PortalForm, error) {
	r, q, to := a.resource(c.Resource), a.resource(c.Questions.Resource), a.resource(c.Opens)
	text := func(r *Resource, x Row, name string) string {
		if name == "" {
			return ""
		}
		return strings.TrimSpace(argString(x, r.field(name).Key))
	}
	f := PortalForm{Title: text(r, x, c.Title), Text: text(r, x, c.Text), Button: cmp.Or(text(r, x, c.Button), "Send"), Done: text(r, x, c.Done), Opens: c.Opens}
	addresses := map[string]bool{}
	// Everything that goes into one field shares its room, so that no answer is lost.
	fixed, free := map[string]int{}, map[string][]int{}
	for i, y := range a.lineRows(a.state, c.Questions.Resource, num(x["id"])) {
		if i == mostQuestions {
			return f, fmt.Errorf("a form has up to %d questions", mostQuestions)
		}
		label := text(q, y, c.Questions.Label)
		choice, field := c.into(q, y)
		in := PortalInput{Name: "q" + strconv.Itoa(num(y["id"])), Label: label, Kind: c.Questions.Kinds[text(q, y, c.Questions.Kind)], Optional: y[q.field(c.Questions.Optional).Key] == true}
		if slices.Contains(c.Questions.Emails, choice) {
			if addresses[choice] {
				return f, fmt.Errorf("only one question can go to %s", choice)
			}
			addresses[choice], in.Kind = true, "email"
		}
		if in.Kind == "choice" {
			// Without answers to choose from, visitors write their own.
			if in.Choices = splitChoices(text(q, y, c.Questions.Choices)); len(in.Choices) == 0 {
				in.Kind = ""
			}
		}
		if in.Kind == "text" {
			in.Kind = ""
		}
		most := 2
		if field == "" {
			field = c.Rest
			most = utf8.RuneCountInString(label) + 3
		}
		fixed[field] += most
		if len(in.Choices) > 0 {
			longest := 0
			for _, w := range in.Choices {
				longest = max(longest, utf8.RuneCountInString(w))
			}
			fixed[field] += longest
			in.Limit = longest
		} else if in.Kind == "date" {
			fixed[field] += len(time.DateOnly)
		} else {
			free[field] = append(free[field], len(f.Inputs))
		}
		f.Inputs = append(f.Inputs, in)
	}
	for field, taken := range fixed {
		room, n := cmp.Or(to.field(field).Limit, 500)-taken, len(free[field])
		// Nothing stands between the last answer and the end.
		end := 2
		if field == c.Rest {
			end = 1
		}
		if n > 0 && room < n*20 || room < -end {
			return f, fmt.Errorf("too much goes to %s. Ask less, or choose another field for some questions", to.field(field).Label)
		}
		for _, i := range free[field] {
			f.Inputs[i].Limit = min(f.Inputs[i].most(), room/n)
		}
	}
	if len(f.Inputs) == 0 {
		return f, fmt.Errorf("the form has no questions")
	}
	return f, nil
}

// splitChoices reads the answers somebody can choose from, with commas or
// lines between them.
func splitChoices(text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		if w = strings.Join(strings.Fields(w), " "); w != "" && !slices.Contains(out, w) && len(out) < mostFormChoice {
			out = append(out, w)
		}
	}
	return out
}

// ownFormValues is the record that the answers make.
func (a *Engine) ownFormValues(form Row, inputs []PortalInput, said Row) Row {
	c := a.config.Portal.Own
	to, r, q := a.resource(c.Opens), a.resource(c.Resource), a.resource(c.Questions.Resource)
	out := Row{}
	for name, v := range c.Values {
		out[name] = v
	}
	for name, from := range c.Copy {
		if v := form[r.field(from).Key]; v != nil {
			// What a form was made for may be called off by now. A visitor
			// cannot help that.
			if f := to.field(name); f.Ref != "" && f.Fits != "" && !a.eligible(Action{Resource: f.Ref, Scope: f.Fits}, a.state.find(f.Ref, num(v))) {
				continue
			}
			out[name] = v
		}
	}
	if c.Link != "" {
		out[c.Link] = form["id"]
	}
	texts := map[string][]string{}
	var rest []string
	for _, in := range inputs {
		answer := argString(said, in.Name)
		if answer == "" {
			continue
		}
		y := a.state.find(q.Route, parseID(in.Name[1:]))
		_, into := c.into(q, y)
		if into == "" {
			rest = append(rest, in.Label+": "+answer)
		} else {
			texts[into] = append(texts[into], answer)
		}
	}
	texts[c.Rest] = append(texts[c.Rest], rest...)
	for name, list := range texts {
		between := ", "
		if name == c.Rest {
			between = "\n"
		}
		if text := strings.Join(list, between); text != "" {
			// What looks like an address in a text gets longer when it is removed.
			limit := cmp.Or(to.field(name).Limit, 500)
			if name == c.Rest && utf8.RuneCountInString(screen(text)) > limit {
				text = screen(text)
			}
			out[name] = cut(text, limit)
		}
	}
	for _, name := range c.Titled {
		if out[name] == nil {
			out[name] = argString(form, r.field(c.Title).Key)
		}
	}
	return out
}

// formsNow is what a form can be called: those of the application, and one that
// somebody made.
func (a *Engine) formsNow(path string) (map[string]PortalForm, error) {
	c := a.config.Portal
	name, _, _ := strings.Cut(path, "/")
	if c.Own == nil || !strings.HasPrefix(name, ownFormWord) {
		return c.Forms, nil
	}
	release, e := a.acquire(true)
	if e != nil {
		return nil, e
	}
	defer release()
	f, _, ok := a.ownForm(name)
	if !ok {
		return nil, nil
	}
	return map[string]PortalForm{name: f}, nil
}

// formFault tells what keeps a form from working, such as two questions that go
// to one address.
func (v *view) formFault(id any) string {
	p, a := v.a.config.Portal, v.a.writer()
	if p == nil || p.Own == nil {
		return ""
	}
	x := a.state.find(p.Own.Resource, idIn(id))
	if x == nil || !v.a.reads(p.Own.Resource, idIn(id)) {
		return ""
	}
	if _, e := a.builtForm(p.Own, x); e != nil {
		return v.reason(v.a.inWords(e.Error()))
	}
	return ""
}
