package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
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
func (f Field) historyExcluded() bool {
	return f.protected() || f.Privacy != nil && f.Privacy.Class == "text"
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
		if editor {
			continue
		}
		if f.Private {
			delete(y, k)
		} else if f.personal() && y[k] != nil && !slices.Contains(a.actor.Purposes, f.Privacy.Purpose) {
			y[k] = "[masked]"
		}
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

// Build one literal matcher for each sanitization pass, including old values
// during replacement. Keep the input as data, never as a regular expression.
func (a *Engine) scrubber(extra *State) func(string) string {
	if a.root != nil {
		return a.root.scrubber(extra)
	}
	states := []*State{&a.state}
	if extra != nil {
		states = append(states, extra)
	}
	known := map[string]bool{}
	for _, r := range a.model {
		for _, f := range r.Fields {
			if !f.Private && !(f.personal() && f.Key == "name") {
				continue
			}
			for _, s := range states {
				for _, x := range s.Rows[r.Route] {
					if v := argString(x, f.Key); len(v) >= 4 {
						known[strings.ToLower(v)] = true
					}
				}
			}
		}
	}
	names := slices.Sorted(maps.Keys(known))
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })
	var patterns []*regexp.Regexp
	for len(names) > 0 {
		n := min(128, len(names))
		parts := make([]string, n)
		for i, v := range names[:n] {
			parts[i] = regexp.QuoteMeta(v)
		}
		re, e := regexp.Compile("(?i)" + strings.Join(parts, "|"))
		if e != nil {
			return func(string) string { return "[redacted]" }
		}
		patterns = append(patterns, re)
		names = names[n:]
	}
	return func(v string) string {
		if v == "" {
			return ""
		}
		v = screen(v)
		for _, re := range patterns {
			v = re.ReplaceAllString(v, "[redacted]")
		}
		return v
	}
}
func (a *Engine) scrub(v string) string { return a.scrubber(nil)(v) }
func (a *Engine) clean(s *State) {
	scrub := a.scrubber(s)
	if a.opt.StrictText {
		scrub = a.textValue
	}
	for _, x := range s.Events {
		if v, ok := x["text"].(string); ok {
			x["text"] = scrub(v)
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
	for _, r := range a.model {
		for _, f := range r.Fields {
			if f.Privacy != nil && f.Privacy.Class == "text" {
				for _, x := range s.Rows[r.Route] {
					if v, ok := x[f.Key].(string); ok {
						x[f.Key] = a.fieldText(f, scrub(v))
					}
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
			if f.protected() || history && f.Privacy != nil && f.Privacy.Class == "text" {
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
