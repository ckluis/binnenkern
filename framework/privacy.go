package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type DataPolicy struct {
	Handling string `json:"handling,omitempty"`
	Class    string `json:"class"`
	Subject  string `json:"subject"`
	Purpose  string `json:"purpose"`
}

func (f Field) personal() bool { return f.Private || f.Privacy != nil && f.Privacy.Class == "personal" }
func (f Field) protected() bool {
	return f.personal() || f.Privacy != nil && f.Privacy.Class == "restricted"
}

// withheld fields never go to a model or another program. A field that a company
// made for personal data itself is one of them.
func (f Field) withheld() bool { return f.protected() || f.Own != nil && f.Own.Personal }

// discreet keeps a refusal from a model when it is about a field that a company
// made for personal data: it can have the value in it, or confirm a guess.
func (a *Engine) discreet(refusal string) string {
	low := strings.ToLower(refusal)
	if strings.Contains(low, "is private and is not shown to you") {
		return refusal
	}
	for _, r := range a.main().model {
		for _, f := range r.Fields {
			if f.Own != nil && f.Own.Personal && strings.Contains(low, strings.ToLower(f.Label)) {
				return "this was refused for a reason that is about a private field. The person can see why when they try it on the page"
			}
		}
	}
	return refusal
}
func (f Field) historyExcluded() bool {
	return f.protected() || f.Privacy != nil && f.Privacy.Class == "text" || f.Own != nil && f.Own.Personal
}
func (f Field) validatePolicy() error {
	p := f.Privacy
	if p != nil && (p.Handling != "" && (p.Class != "text" || p.Handling != "withhold") || !slices.Contains([]string{"personal", "restricted", "text", "internal"}, p.Class) || !ident.MatchString(p.Subject) || !ident.MatchString(p.Purpose) || f.Type != "string" || f.Private && p.Class != "restricted" || p.Class == "restricted" && !f.Private) {
		return fmt.Errorf("invalid privacy policy for %s", f.Name)
	}
	return nil
}
func (a *Engine) projection(r Resource, x Row, editor, short bool) Row {
	y := maps.Clone(x)
	sealed := a.sealedMail(r, x, short)
	if sealed && r.Route != a.config.Mail.Boxes.Conversations.Resource && r.Route != a.config.Mail.Boxes.Others.Resource {
		for _, f := range r.Fields {
			if a.isCopies(f) {
				delete(y, f.Name)
				delete(y, f.Key)
			}
		}
		return y
	}
	for _, f := range r.Fields {
		k := f.Name
		if short {
			k = f.Key
		}
		if f.Privacy != nil && f.Privacy.Class == "text" {
			if v, ok := y[k].(string); ok {
				y[k] = a.fieldText(f, v)
			}
		}
		if sealed && f.personal() && y[k] != nil {
			y[k] = "[masked]"
			continue
		}
		if editor {
			continue
		}
		if f.Private {
			delete(y, k)
		} else if f.personal() && y[k] != nil && !slices.Contains(a.actor.Purposes, f.Privacy.Purpose) {
			y[k] = "[masked]"
		}
	}
	id := num(x["id"])
	if !short {
		id = num(x[r.prefix()+"_id"])
	}
	for _, name := range a.keptBack(r.Route, id) {
		if short {
			name = r.field(name).Key
		}
		delete(y, name)
	}
	return y
}

var sensitivePattern = regexp.MustCompile("(?i)([a-z0-9._%+\\-]+@[a-z0-9.\\-]+\\.[a-z]{2,}|(?:\\+?1[ .-]?)?\\(?[0-9]{3}\\)?[. -]?[0-9]{3}[. -]?[0-9]{4}\\b|bearer[ \\t]+[^ \\t\\r\\n]+|sk-[a-z0-9_-]{8,}|(?:password|api[_-]?key|token)\\s*[:=]\\s*[^\\s]+)")

// Cover international phone prefixes, identity numbers, financial identifiers,
// bearer tokens, private-key blocks, IP addresses and common credential formats.
var extraSensitive = regexp.MustCompile(`(?i)(?:\+[1-9](?:[ .()\-]*[0-9]){7,14}\b|\b[0-9]{3}-[0-9]{2}-[0-9]{4}\b|\b(?:[0-9][ -]?){12,18}[0-9]\b|\b[A-Z]{2}[0-9]{2}(?: ?[A-Z0-9]){11,30}\b|\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|\beyJ[\w-]+\.[\w-]+\.[\w-]+|\b(?:gh[pousr]_|github_pat_|xox[baprs]-|AKIA)[\w-]{10,}|(?s:-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$))|(?:secret|access_token|password|api[_-]?key)["']?\s*[:=]\s*["']?[^,\s"']+)`)

func screen(v string) string {
	v = strings.Map(func(r rune) rune {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff', '\u2060':
			return -1
		}
		if r >= '０' && r <= '９' {
			return '0' + r - '０'
		}
		return r
	}, v)
	return sensitivePattern.ReplaceAllString(extraSensitive.ReplaceAllString(v, "[redacted]"), "[redacted]")
}
func (a *Engine) fieldText(f Field, v string) string {
	if f.Privacy != nil && f.Privacy.Handling == "withhold" && v != "" {
		return "[withheld]"
	}
	return a.textValue(v)
}
func (a *Engine) textValue(v string) string {
	if a.opt.StrictText && v != "" && v != "[expired]" && v != "[removed]" {
		return "[withheld]"
	}
	return screen(v)
}

// scrubber removes sensitive formats and the private values of any record
// from a text. A transaction passes its own state, so that the values it
// replaces and the values it adds are both removed.
func (a *Engine) scrubber(extra *State) func(string) string {
	names := a.redacter(extra)
	return func(v string) string {
		if v == "" {
			return ""
		}
		return names(screen(v))
	}
}

// emailPattern finds an email address in a text.
var emailPattern = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)

// redacter removes only the private values of any record.
func (a *Engine) redacter(extra *State) func(string) string {
	if a.root != nil {
		return a.root.redacter(extra)
	}
	known, added := a.known(), (*vocabulary)(nil)
	if extra != nil {
		added = a.introduced(extra, known)
	}
	return func(v string) string {
		if v == "" {
			return ""
		}
		return added.redact(known.redact(v))
	}
}
func (a *Engine) scrub(v string) string { return a.scrubber(nil)(v) }

// clean runs before every commit. Text that is already stored was cleaned
// when it was written, so it only needs another pass for new private values.
func (a *Engine) clean(s *State) {
	known := a.known()
	added := a.introduced(s, known)
	partial := s.touched != nil && s.index != nil
	scrub := func(v string) string {
		if v == "" {
			return ""
		}
		return added.redact(known.redact(screen(v)))
	}
	if a.opt.StrictText {
		scrub = a.textValue
	}
	stored := 0
	if partial {
		stored = min(len(a.state.Events), len(s.Events))
	}
	recheck := partial && !a.opt.StrictText && len(added.count) > 0
	first := stored
	if recheck {
		first = 0
	}
	for i := first; i < len(s.Events); i++ {
		x := s.Events[i]
		v, ok := x["text"].(string)
		if !ok {
			continue
		}
		clean := scrub
		if i < stored {
			clean = added.redact
		}
		if text := clean(v); text != v {
			s.retext(i, text)
		}
		if list := a.cleanChanges(x, clean); list != nil {
			s.rechange(i, list)
		}
	}
	if recheck && s.past > 0 {
		condition, args := "true", []any{}
		bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
		if texts, ok := a.holds("(body->>'text')", added, bind); ok {
			values, _ := a.holds("(body->>'changes')", added, bind)
			condition = "(" + texts + " OR " + values + ")"
		}
		for _, x := range a.pastEvents(s, condition, args...) {
			v, list := argString(x.body, "text"), a.cleanChanges(x.body, added.redact)
			if clean := added.redact(v); clean != v || list != nil {
				s.retell(x, clean)
				if list != nil {
					s.recast[x.at]["changes"] = list
				}
			}
		}
	}
	for i, x := range s.Checks {
		x.Question = scrub(x.Question)
		s.Checks[i] = x
	}
	for i := range s.Feedback {
		p := &s.Feedback[i]
		p.Message = scrub(p.Message)
		p.Resolution = scrub(p.Resolution)
		if a.opt.StrictText || scrub(p.Alias) != p.Alias {
			p.Alias = ""
		}
	}
	asked, d := a.askedIn(s), a.clerk()
	for i := range a.model {
		r := &a.model[i]
		for j := range r.Fields {
			f := &r.Fields[j]
			if f.Privacy == nil || f.Privacy.Class != "text" {
				continue
			}
			// again is for text that was cleaned when it was written.
			settle := func(x Row, again bool) {
				v, ok := x[f.Key].(string)
				if !ok {
					return
				}
				clean := func(v string) string { return a.fieldText(*f, scrub(v)) }
				if again {
					clean = added.redact
				}
				turn := func(v string, clean func(string) string) string {
					if d != nil && r.Route == d.turns.Route && f.Key == d.data {
						return inText(v, clean)
					}
					if w := a.config.Writing; w != nil && w.Editions != nil && r.Route == w.Editions.Resource && f.Name == w.Editions.Text {
						return inLeaves(v, clean)
					}
					return clean(v)
				}
				if again && !strings.Contains(v, `\`) && clean(v) == v {
					return
				}
				if said := asked(r.Route, x); said != "" {
					// What it says about others goes, as everywhere.
					stays := func(text string, from, to int) bool {
						name := text[from:to]
						return known.shut[name] == 0 && added.shut[name] == 0 && typedIn(said, text, from, to)
					}
					clean = func(v string) string {
						if again {
							return added.redactBut(v, stays)
						}
						return a.fieldText(*f, added.redactBut(known.redactBut(screen(v), stays), stays))
					}
				}
				text := turn(v, clean)
				if text == v {
					return
				}
				if d != nil && (r.Route == d.turns.Route || r.Route == d.chats.Route) {
					// The mark can be longer than the name.
					text = cut(text, f.Limit)
				}
				s.edit(r.Route, num(x["id"]))[f.Key] = text
			}
			if partial {
				for id := range s.touched[r.Route] {
					settle(s.find(r.Route, id), false)
				}
			}
			if !partial || recheck {
				for _, x := range slices.Clone(a.holding(s, r.Route, *f, added, recheck)) {
					settle(x, recheck)
				}
			}
		}
	}
}

// Rebuild an independent JSON tree before handing a result to an agent or integration.
func (a *Engine) outbound(raw []byte, history bool) []byte {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return []byte("null")
	}
	blocked := map[string]bool{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.withheld() || history && f.Privacy != nil && f.Privacy.Class == "text" {
				blocked[f.Name] = true
			}
		}
	}
	scrub := a.scrubber(nil)
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, z := range x {
				if history && a.opt.StrictText && k == "text" {
					x[k] = "[withheld]"
					continue
				}
				if blocked[k] {
					delete(x, k)
				} else {
					x[k] = walk(z)
				}
			}
		case []any:
			for i, z := range x {
				x[i] = walk(z)
			}
		case string:
			return scrub(x)
		}
		return v
	}
	before := string(encode(v))
	out := encode(walk(v))
	if string(out) == before {
		return raw
	}
	return out
}
func historyRow(r Resource, x Row) Row {
	out := r.project(x, true)
	for _, f := range r.Fields {
		if f.historyExcluded() {
			delete(out, f.Name)
		}
	}
	return out
}
