package binnenkern

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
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
	// Instead names fields that stand in for one that has to have a value.
	Instead   map[string][]string `json:"Instead,omitempty"`
	Questions OwnQuestions
}
type OwnQuestions struct {
	Resource, Label, Kind, Into, Choices, Optional string
	// Kinds gives each choice of Kind the kind of a PortalInput, or "choice".
	Kinds map[string]string
	// Fields says which field each choice of Into fills in.
	Fields map[string]string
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
	for name, list := range c.Instead {
		for _, x := range append([]string{name}, list...) {
			if f := to.field(x); f == nil || f.Type != "string" {
				return fmt.Errorf("%q cannot stand in for %q", x, name)
			}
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
	r, q := a.resource(c.Resource), a.resource(c.Questions.Resource)
	if x[r.field(c.Status).Key] != c.Open {
		return PortalForm{}, nil, false
	}
	text := func(r *Resource, x Row, name string) string {
		if name == "" {
			return ""
		}
		return strings.TrimSpace(argString(x, r.field(name).Key))
	}
	f := PortalForm{Title: text(r, x, c.Title), Text: text(r, x, c.Text), Button: cmp.Or(text(r, x, c.Button), "Send"), Done: text(r, x, c.Done), Opens: c.Opens}
	for _, y := range a.questionsOf(c, id) {
		label, into := text(q, y, c.Questions.Label), text(q, y, c.Questions.Into)
		in := PortalInput{Name: "q" + strconv.Itoa(num(y["id"])), Label: label, Kind: c.Questions.Kinds[text(q, y, c.Questions.Kind)], Optional: y[q.field(c.Questions.Optional).Key] == true}
		if slices.Contains(c.Questions.Emails, into) {
			in.Kind = "email"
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
		if field := a.resource(c.Opens).field(c.Questions.Fields[into]); field != nil && field.Limit > 0 {
			in.Limit = field.Limit
		}
		f.Inputs = append(f.Inputs, in)
	}
	return f, x, len(f.Inputs) > 0
}

func (a *Engine) questionsOf(c *PortalOwnForms, id int) []Row {
	list := a.lineRows(a.state, c.Questions.Resource, id)
	return list[:min(len(list), mostQuestions)]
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
		into := c.Questions.Fields[argString(y, q.field(c.Questions.Into).Key)]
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
			out[name] = cut(text, cmp.Or(to.field(name).Limit, 500))
		}
	}
	for name, list := range c.Instead {
		for _, other := range list {
			if out[name] == nil && out[other] != nil {
				out[name] = cut(fmt.Sprint(out[other]), cmp.Or(to.field(name).Limit, 500))
			}
		}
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
