package binnenkern

import (
	"fmt"
	"html/template"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A suggestion is a comment on a paragraph with other words for it. The text
// itself stays as it is until somebody who may write takes the words over. What
// was written in the paragraph meanwhile then stays as well.

// suggested is the text of a suggestion that came without a reason.
const suggested = "Suggested other words"

// suggestWords checks other words for a paragraph and gives what the message keeps.
func (a *Engine) suggestWords(t *talk, s *State, about, passage, was, words string) (Row, error) {
	d := a.scribe()
	if t.Messages.Proposal == "" || d == nil {
		return nil, missing
	}
	x := d.paragraph(s, about, passage)
	if x == nil {
		return nil, refused{missing, "This paragraph is not in the text any more"}
	}
	kind, now := argString(x, d.kind), argString(x, d.text)
	if slices.Contains([]string{"line", "file", "table"}, kind) {
		return nil, fmt.Errorf("suggest words for a paragraph, not for a table or a file")
	}
	words = strings.TrimSpace(cleaned(words))
	if words == "" {
		return nil, fmt.Errorf("write what the paragraph should say")
	}
	// Somebody may have gone on writing since the page was opened.
	words = mergedAs(kind, cleaned(was), now, words)
	if words == now {
		return nil, fmt.Errorf("change some words first")
	}
	limit := tightest(t.messages.field(t.Messages.Proposal), t.messages.field(t.Messages.Before))
	if utf8.RuneCountInString(words) > limit || utf8.RuneCountInString(now) > limit {
		return nil, fmt.Errorf("a suggestion has up to %d characters", limit)
	}
	return Row{t.Messages.Proposal: words, t.Messages.Before: orNil(now)}, nil
}

func tightest(fields ...*Field) int {
	limit := mostBlockText
	for _, f := range fields {
		if f.Limit > 0 {
			limit = min(limit, f.Limit)
		}
	}
	return limit
}

// paragraph finds one paragraph of a text.
func (d *scribe) paragraph(s *State, about, key string) Row {
	for _, x := range d.of(s, about) {
		if x[d.key] == key {
			return x
		}
	}
	return nil
}

// proposes tells whether a message suggests other words.
func (t *talk) proposes(x Row) bool {
	return t.Messages.Proposal != "" && x[t.messages.field(t.Messages.Proposal).Key] != nil
}

// takeWords puts the words of a suggestion in the text.
func (a *Engine) takeWords(t *talk, s *State, about string, message Row) error {
	route, id := splitRecord(about)
	if !t.proposes(message) || message[t.messages.field(t.Messages.Settled).Key] != nil {
		return missing
	}
	if !a.writes(route, id) {
		return forbidden
	}
	d, k := a.scribe(), func(name string) string { return argString(message, t.messages.field(name).Key) }
	x := d.paragraph(s, about, k(t.Messages.Passage))
	if x == nil {
		return refused{missing, "This paragraph is not in the text any more"}
	}
	if slices.Contains([]string{"line", "file", "table"}, argString(x, d.kind)) {
		return fmt.Errorf("suggest words for a paragraph, not for a table or a file")
	}
	words := k(t.Messages.Proposal)
	_, e := a.rewrite(d, s, about, writeRequest{Steps: []writeStep{{Key: k(t.Messages.Passage), Was: k(t.Messages.Before), Text: &words}}})
	return e
}

// messageText is the text of a message, for the reader.
func (a *Engine) messageText(t *talk, x Row) string {
	text := a.textValue(argString(x, t.text))
	if text == suggested && t.proposes(x) {
		return a.word(suggested)
	}
	return text
}

// showWords adds to a comment what it suggests, for a page.
func (a *Engine) showWords(t *talk, d *scribe, about string, message, item Row) {
	item["proposal"], item["taken"], item["fits"] = template.HTML(""), "", false
	if !t.proposes(message) || message[t.removed] == true {
		return
	}
	k := func(name string) string { return argString(message, t.messages.field(name).Key) }
	x := d.paragraph(&d.full.state, about, k(t.Messages.Passage))
	was, words := k(t.Messages.Before), k(t.Messages.Proposal)
	item["taken"] = k(t.Messages.Taken)
	item["fits"] = x != nil && !slices.Contains([]string{"line", "file", "table"}, argString(x, d.kind))
	if item["fits"] == true && k(t.Messages.Settled) == "" {
		// While it is open, show what the paragraph becomes with what others wrote.
		now := argString(x, d.text)
		was, words = now, mergedAs(argString(x, d.kind), was, now, words)
	}
	item["proposal"] = changedWords(a.textValue(was), a.textValue(words))
	if argString(message, t.text) == suggested {
		item["text"], item["html"] = "", template.HTML("")
	}
}

// Words between braces in a template are filled in when a text starts from it.
var blanks = regexp.MustCompile(`\{([\pL][\pL _-]{0,39})\}`)

func (a *Engine) checkFill(route string, on WrittenFields) error {
	if len(on.Fill) == 0 {
		return nil
	}
	if on.Copy == "" {
		return fmt.Errorf("the text of %s has words to fill in, which needs Copy", route)
	}
	for word, paths := range on.Fill {
		if !blanks.MatchString("{" + word + "}") {
			return fmt.Errorf("invalid word %q to fill in for %s", word, route)
		}
		for _, path := range paths {
			if path == "@today" || path == "@me" || path == "@about" && a.config.Tied[route] != "" {
				continue
			}
			list, rest, linked := strings.Cut(path, ".")
			r := a.resource(list)
			if r == nil || a.config.Tied[route] == "" {
				return fmt.Errorf("cannot fill in %s for %s from %s", word, route, path)
			}
			if linked {
				if f, _ := a.trace(r, rest); f == nil || f.Private {
					return fmt.Errorf("cannot fill in %s for %s from %s", word, route, path)
				}
			}
		}
	}
	return nil
}

// filler gives the text of a template with its words filled in. A word without
// a value stays, so that somebody sees what is still to be written.
func (a *Engine) filler(r Resource, x Row) func(string) string {
	fill := a.config.Writing.On[r.Route].Fill
	if len(fill) == 0 {
		return func(text string) string { return text }
	}
	// A template can use the words of any language of the app.
	words := map[string]string{}
	for _, word := range sortedKeys(fill) {
		words[strings.ToLower(word)] = word
		for _, lang := range a.spokenHere() {
			words[strings.ToLower(a.phrases(lang.language).word(word))] = word
		}
	}
	about := ""
	if f := a.tiedTo(r.Route); f != nil {
		about = argString(x, f.Key)
	}
	known := map[string]string{}
	return func(text string) string {
		return blanks.ReplaceAllStringFunc(text, func(m string) string {
			word, ok := words[strings.ToLower(m[1:len(m)-1])]
			if !ok {
				return m
			}
			value, done := known[word]
			for _, path := range fill[word] {
				if done || value != "" {
					break
				}
				value = a.blankValue(path, about)
			}
			known[word] = value
			if value == "" {
				return m
			}
			return value
		})
	}
}

// blankValue reads one value as far as the caller may see it.
func (a *Engine) blankValue(path, about string) string {
	switch path {
	case "@today":
		return a.fullDate(a.day(0))
	case "@me":
		return a.named(a.actor.User)
	}
	route, id := splitRecord(about)
	list, rest, linked := strings.Cut(path, ".")
	if path != "@about" && list != route || route == "" || !a.reads(route, id) {
		return ""
	}
	r, x := a.resource(route), a.state.find(route, id)
	for path != "@about" && linked && r != nil && x != nil {
		var own string
		own, rest, linked = strings.Cut(rest, ".")
		f := r.fieldOrNil(own)
		if f == nil || f.protected() || f.Private || f.historyExcluded() || x[f.Key] == nil || x[f.Key] == "[masked]" {
			return ""
		}
		if f.Ref == "" {
			if f.Type == "date" {
				return a.fullDate(x[f.Key])
			}
			return oneLine(a.fieldText(*f, plain(x[f.Key])))
		}
		if id = num(x[f.Key]); !a.reads(f.Ref, id) {
			return ""
		}
		r, x = a.resource(f.Ref), a.state.find(f.Ref, id)
	}
	if r == nil || x == nil {
		return ""
	}
	// What is kept leaves out the names of people, like other titles that are.
	return oneLine(a.titleFor(*r, x, false))
}
func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

// fills lists the words that a template of a list can use, for the reader.
func (a *Engine) fills(route string) []string {
	out := []string{}
	if a.config.Writing != nil {
		for _, word := range sortedKeys(a.config.Writing.On[route].Fill) {
			out = append(out, "{"+strings.ToLower(a.word(word))+"}")
		}
	}
	return out
}
