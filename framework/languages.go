package binnenkern

import (
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Texts are written in English. A file such as languages/nl.json gives each of
// them in another language, with the English text as its key:
//
//	{"Open deals": "Open kansen", "{1} of {2} open": "{1} van {2} open"}
//
// A number between braces stands for what the page fills in, so a translation
// can put it elsewhere. A text without a translation stays in English.

//go:embed languages/*.json
var ownLanguages embed.FS

// phrases are the texts of one language.
type phrases struct {
	lang string
	// all are the texts as they were written.
	all   map[string]string
	exact map[string]string
	// shapes are the texts with something to fill in, by their first word.
	shapes map[string][]shape
	// outside are the texts for a customer, which can be more formal.
	outside *phrases
}
type shape struct {
	match func() *regexp.Regexp
	order []string
	to    string
	fixed int
}

var gap = regexp.MustCompile(`\{([1-9]|[a-z][a-z_]*)\}`)

func newPhrases(lang string, all map[string]string) (*phrases, error) {
	p := &phrases{lang: lang, all: all, exact: map[string]string{}, shapes: map[string][]shape{}}
	for _, from := range slices.Sorted(maps.Keys(all)) {
		to := all[from]
		if strings.TrimSpace(to) == "" {
			continue
		}
		if a, b := gapsOf(from), gapsOf(to); !slices.Equal(a, b) {
			return nil, fmt.Errorf("the translation of %q fills in %v instead of %v", from, b, a)
		}
		if p.side() == "rtl" && hasWords(to) {
			// What is filled in keeps its own order: 23-1100987 is not 1100987-23.
			to = gap.ReplaceAllString(to, "\u2068$0\u2069")
		}
		p.exact[from] = to
		if !gap.MatchString(from) {
			continue
		}
		s := shape{to: to, fixed: len(gap.ReplaceAllString(from, ""))}
		var expr strings.Builder
		at := 0
		for _, m := range gap.FindAllStringSubmatchIndex(from, -1) {
			expr.WriteString(regexp.QuoteMeta(from[at:m[0]]) + "(.+?)")
			s.order = append(s.order, from[m[0]:m[1]])
			at = m[1]
		}
		expr.WriteString(regexp.QuoteMeta(from[at:]))
		whole := `(?s)^` + expr.String() + `$`
		s.match = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(whole) })
		head := firstWord(from)
		p.shapes[head] = append(p.shapes[head], s)
	}
	// The text that says most by itself fits best.
	for _, list := range p.shapes {
		slices.SortStableFunc(list, func(x, y shape) int { return y.fixed - x.fixed })
	}
	return p, nil
}

// customers gives the texts as customers read them: "Your password (customer)"
// goes before "Your password".
func (p *phrases) customers() *phrases {
	if p == nil || p.outside == nil {
		return p
	}
	return p.outside
}

func gapsOf(s string) []string {
	out := gap.FindAllString(s, -1)
	slices.Sort(out)
	return slices.Compact(out)
}

// firstWord is empty for a text that starts with something to fill in.
func firstWord(s string) string {
	head, _, _ := strings.Cut(s, " ")
	if strings.Contains(head, "{") {
		return ""
	}
	return head
}

// text gives a whole text as it is in the files.
func (p *phrases) text(s string) (string, bool) {
	if p == nil {
		return s, false
	}
	to, ok := p.exact[s]
	if !ok {
		return s, false
	}
	return to, true
}

var sentenceEnd = regexp.MustCompile(`[.!?] `)

// ownSentences holds sentences that an administrator wrote for a refusal. They are
// no text with gaps: "of" can be a word of another language.
var ownSentences sync.Map

// said translates a message that was filled in already.
func (p *phrases) said(s string) string {
	if p == nil || s == "" {
		return s
	}
	if to, ok := p.exact[s]; ok {
		return to
	}
	if _, own := ownSentences.Load(s); own {
		return s
	}
	for _, head := range []string{firstWord(s), ""} {
		for _, one := range p.shapes[head] {
			m := one.match().FindStringSubmatch(s)
			if m == nil {
				continue
			}
			with := map[string]string{}
			for i, name := range one.order {
				with[name] = p.part(m[i+1])
			}
			return gap.ReplaceAllStringFunc(one.to, func(name string) string { return with[name] })
		}
	}
	// Several messages in a row, each a sentence of its own.
	parts := sentenceEnd.FindAllStringIndex(s, 8)
	for _, at := range parts {
		front, back := s[:at[0]+1], s[at[1]:]
		if one, rest := p.said(front), p.said(back); one != front || rest != back {
			return one + " " + rest
		}
	}
	return s
}

// readLanguages reads the files of the framework and then those of the app,
// which has the last word.
func readLanguages(dir string) (map[string]*phrases, error) {
	all := map[string]map[string]string{}
	add := func(name string, raw []byte) error {
		lang := strings.TrimSuffix(filepath.Base(name), ".json")
		var texts map[string]string
		if e := json.Unmarshal(raw, &texts); e != nil {
			return fmt.Errorf("read the language file %s: %w", filepath.Base(name), e)
		}
		if all[lang] == nil {
			all[lang] = map[string]string{}
		}
		maps.Copy(all[lang], texts)
		return nil
	}
	own, _ := ownLanguages.ReadDir("languages")
	for _, f := range own {
		// texts.json is the list of what can be translated.
		if f.Name() == "texts.json" {
			continue
		}
		raw, e := ownLanguages.ReadFile("languages/" + f.Name())
		if e == nil {
			e = add(f.Name(), raw)
		}
		if e != nil {
			return nil, e
		}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "languages", "*.json"))
	for _, f := range files {
		raw, e := os.ReadFile(f)
		if e == nil {
			e = add(f, raw)
		}
		if e != nil {
			return nil, e
		}
	}
	out := map[string]*phrases{}
	for lang, texts := range all {
		p, e := buildPhrases(lang, texts)
		if e != nil {
			return nil, fmt.Errorf("language %s: %w", lang, e)
		}
		out[lang] = p
	}
	return out, nil
}

// buildPhrases makes the texts for colleagues and those for customers.
func buildPhrases(lang string, texts map[string]string) (*phrases, error) {
	p, e := newPhrases(lang, texts)
	if e != nil {
		return nil, e
	}
	formal := maps.Clone(texts)
	for from, to := range texts {
		if s, ok := strings.CutSuffix(from, " (customer)"); ok && to != "" {
			formal[s] = to
		}
	}
	p.outside, e = newPhrases(lang, formal)
	return p, e
}

// spokenAttributes are the attributes that people read or hear.
var spokenAttributes = map[string]bool{"title": true, "label": true, "placeholder": true, "aria-label": true, "alt": true, "aria-description": true, "aria-roledescription": true, "data-said": true, "data-confirm": true, "data-empty": true, "data-label": true, "data-title": true, "data-hint": true, "data-fits": true, "data-would": true, "data-failed": true}

// wordKeys are the names under which a page hands a text to a component.
var wordKeys = map[string]bool{"title": true, "label": true, "head": true, "empty": true, "hint": true, "after": true, "none": true, "note": true, "text": true, "button": true, "question": true, "placeholder": true, "heading": true, "about": true}

// translateSource puts the texts of a template in another language. It looks at
// the text between tags, at spoken attributes and at texts for a component, and
// never at a value that the page compares or stores. each gives the translation
// of one text, or the text itself.
func translateSource(src string, each func(string) string) string {
	return translatePage(src, each, nil)
}

// translatePage also changes each action that writes into the text of a page,
// but none inside a tag.
func translatePage(src string, each, written func(string) string) string {
	var out, run strings.Builder
	var fills []string
	flush := func() {
		out.WriteString(translateRun(run.String(), fills, each))
		run.Reset()
		fills = nil
	}
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "{{"):
			end := actionEnd(src, i)
			action := translateAction(src[i:end], each)
			if parts := controls(action); parts || len(fills) == 9 {
				flush()
				out.WriteString(action)
			} else {
				if written != nil {
					action = written(action)
				}
				fills = append(fills, action)
				run.WriteString("\x00" + strconv.Itoa(len(fills)))
			}
			i = end
		case strings.HasPrefix(src[i:], "<!--"):
			flush()
			end := len(src)
			if n := strings.Index(src[i:], "-->"); n >= 0 {
				end = i + n + 3
			}
			out.WriteString(src[i:end])
			i = end
		case src[i] == '<' && i+1 < len(src) && (src[i+1] == '/' || src[i+1] == '!' || unicode.IsLetter(rune(src[i+1]))):
			flush()
			end := tagEnd(src, i)
			tag := src[i:end]
			out.WriteString(translateTag(tag, each))
			i = end
			for _, name := range []string{"script", "style", "code", "kbd"} {
				if strings.HasPrefix(tag, "<"+name) && len(tag) > len(name)+1 && !unicode.IsLetter(rune(tag[len(name)+1])) && !strings.HasSuffix(tag, "/>") {
					if n := strings.Index(src[i:], "</"+name); n >= 0 {
						out.WriteString(src[i : i+n])
						i += n
					}
				}
			}
		default:
			run.WriteByte(src[i])
			i++
		}
	}
	flush()
	return out.String()
}

var (
	writesPlain   = regexp.MustCompile(`^\{\{(-? *)(plain [^{}|]*?)( *-?)\}\}$`)
	writesNumbers = regexp.MustCompile(`^\{\{(-? *)(printf "(?:[^"%]|%%|%[0-9]*(?:\.[0-9])?[fd])*"[^{}|]*?)( *-?)\}\}$`)
	wholeDecimal  = regexp.MustCompile(`^-?[0-9]+\.[0-9]+$`)
	anyDecimal    = regexp.MustCompile(`([0-9])\.([0-9])`)
)

// numbersAsRead lets a page write 8,5 where the reader does so. A template
// goes on using plain and printf, also for the numbers in a form.
func numbersAsRead(action string) string {
	action = writesPlain.ReplaceAllString(action, "{{${1}readable (${2})${3}}}")
	return writesNumbers.ReplaceAllString(action, "{{${1}readable (${2}) true${3}}}")
}

// translateRun translates text with the actions inside it.
func translateRun(run string, fills []string, each func(string) string) string {
	restore := func(s string, mark func(int) string) string {
		for i, f := range fills {
			s = strings.ReplaceAll(s, mark(i+1), f)
		}
		return s
	}
	raw := func(n int) string { return "\x00" + strconv.Itoa(n) }
	named := func(n int) string { return "{" + strconv.Itoa(n) + "}" }
	key := run
	for i := range fills {
		key = strings.ReplaceAll(key, raw(i+1), named(i+1))
	}
	front := key[:len(key)-len(strings.TrimLeft(key, " \t\r\n"))]
	back := key[len(strings.TrimRight(key, " \t\r\n")):]
	key = strings.Join(strings.Fields(key), " ")
	if !hasWords(key) {
		return restore(run, raw)
	}
	to := each(key)
	if to == key {
		return restore(run, raw)
	}
	return front + restore(to, named) + back
}

// hasWords tells whether there is something to translate next to the gaps.
func hasWords(s string) bool {
	return strings.ContainsFunc(gap.ReplaceAllString(entity.ReplaceAllString(s, ""), ""), unicode.IsLetter)
}

var entity = regexp.MustCompile(`&[a-z]+;|&#[0-9]+;`)

func actionEnd(src string, i int) int {
	for j := i + 2; j < len(src); j++ {
		switch c := src[j]; c {
		case '"', '`':
			for j++; j < len(src) && src[j] != c; j++ {
				if src[j] == '\\' && c == '"' {
					j++
				}
			}
		case '/':
			if strings.HasPrefix(src[j:], "/*") {
				if n := strings.Index(src[j:], "*/"); n >= 0 {
					j += n + 1
				}
			}
		case '}':
			if strings.HasPrefix(src[j:], "}}") {
				return j + 2
			}
		}
	}
	return len(src)
}

func tagEnd(src string, i int) int {
	quote := byte(0)
	for j := i + 1; j < len(src); j++ {
		switch c := src[j]; {
		case strings.HasPrefix(src[j:], "{{"):
			j = actionEnd(src, j) - 1
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return j + 1
		}
	}
	return len(src)
}

var controlWord = regexp.MustCompile(`^\{\{-?\s*(if|else|end|range|with|define|block|template|break|continue|/\*|\$[A-Za-z_0-9]*(\s*,\s*\$[A-Za-z_0-9]+)?\s*:?=)`)

// controls tells whether an action writes nothing by itself.
func controls(action string) bool { return controlWord.MatchString(action) }

var attribute = regexp.MustCompile(`([\s}])([a-z][a-z-]*)="`)

func translateTag(tag string, each func(string) string) string {
	var out strings.Builder
	at := 0
	for at < len(tag) {
		m := attribute.FindStringSubmatchIndex(tag[at:])
		if m == nil {
			break
		}
		name, from := tag[at+m[4]:at+m[5]], at+m[1]
		end := from
		for end < len(tag) && tag[end] != '"' {
			if strings.HasPrefix(tag[end:], "{{") {
				end = actionEnd(tag, end)
			} else {
				end++
			}
		}
		out.WriteString(translateActions(tag[at:from], each))
		if value := tag[from:end]; spokenAttributes[name] {
			out.WriteString(translateValue(value, each))
		} else {
			out.WriteString(translateActions(value, each))
		}
		at = end
	}
	out.WriteString(translateActions(tag[at:], each))
	return out.String()
}

// translateValue is the text of an attribute, in which nothing is a tag.
func translateValue(value string, each func(string) string) string {
	return strings.ReplaceAll(translateSource(strings.ReplaceAll(value, "<", "\x01"), each), "\x01", "<")
}

// translateActions leaves the text around the actions alone.
func translateActions(s string, each func(string) string) string {
	var out strings.Builder
	for i := 0; i < len(s); {
		n := strings.Index(s[i:], "{{")
		if n < 0 {
			out.WriteString(s[i:])
			break
		}
		end := actionEnd(s, i+n)
		out.WriteString(s[i:i+n] + translateAction(s[i+n:end], each))
		i = end
	}
	return out.String()
}

var actionToken = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`|[()|]|[^\\s()|\"`]+|\\s+")

var silent = regexp.MustCompile(`^\{\{-? *((if|else|with|range|template)\b|\$\w+ *:?=)`)
var assigned = regexp.MustCompile(`^\{\{-? *\$\w+ *:?= *("[A-Z][^"]*") *-?\}\}$`)

// translateAction translates the texts an action hands on: after the name of a
// text in a dict, the text for something empty, and what tr and printf write.
func translateAction(action string, each func(string) string) string {
	if !strings.Contains(action, `"`) || strings.HasPrefix(action, "{{/*") {
		return action
	}
	type call struct {
		name  string
		words []string
		reads bool
	}
	// What an action writes itself is read. What it compares is not.
	writes := !silent.MatchString(action)
	pairs := strings.HasPrefix(action, "{{range $")
	if m := assigned.FindStringSubmatch(action); m != nil {
		// The page may compare it too. Where it shows, label gives it in the
		// language of the reader.
		if text, e := strconv.Unquote(m[1]); e == nil && hasWords(text) {
			each(text)
		}
		return action
	}
	stack := []*call{{}}
	var out strings.Builder
	for _, t := range actionToken.FindAllString(strings.TrimSuffix(strings.TrimPrefix(action, "{{"), "}}"), -1) {
		top := stack[len(stack)-1]
		switch {
		case strings.TrimSpace(t) == "":
		case t == "(":
			key := ""
			if top.name == "dict" && len(top.words)%2 == 1 {
				key, _ = strconv.Unquote(top.words[len(top.words)-1])
			}
			stack = append(stack, &call{reads: wordKeys[key]})
		case t == ")":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			stack[len(stack)-1].words = append(stack[len(stack)-1].words, t)
		case t == "|":
			*top = call{}
		case t[0] == '"':
			text, e := strconv.Unquote(t)
			reads := false
			switch top.name {
			case "dict":
				last := ""
				if len(top.words) > 0 {
					last, _ = strconv.Unquote(top.words[len(top.words)-1])
				}
				reads = len(top.words)%2 == 1 && (wordKeys[last] || pairs && text != "" && unicode.IsUpper(rune(text[0])))
				if last == "name" && len(top.words)%2 == 1 && text != "" && unicode.IsUpper(rune(text[0])) && hasWords(text) {
					each(text)
				}
			case "label":
				// It looks the word up itself, so it only has to be known.
				if e == nil && len(top.words) == 0 && hasWords(text) {
					each(label(text))
				}
			case "tr":
				// A key such as "do_leave" is no text, the English after it is.
				reads = len(top.words) == 0 && !strings.Contains(text, "_") || len(top.words) == 1
			case "coalesce":
				reads = len(top.words) > 0 && (strings.Contains(text, " ") || writes && len(stack) == 1)
			case "or":
				reads = (strings.Contains(text, " ") || writes && len(stack) == 1) && !strings.Contains(text, "_")
			case "iff":
				reads = len(top.words) > 0 && (top.reads || writes && len(stack) == 1 || strings.Contains(text, " ") && unicode.IsUpper(rune(text[0])))
			case "printf":
				reads = len(top.words) == 0 && strings.Contains(text, " ")
			}
			top.words = append(top.words, t)
			if e == nil && reads && hasWords(text) {
				key, verbs := gaps(text)
				if to := each(key); to != key {
					if top.name == "printf" {
						// A percent sign in the words is no verb.
						to = strings.ReplaceAll(strings.ReplaceAll(to, "%%", "%"), "%", "%%")
					}
					t = strconv.Quote(ungap(to, verbs))
				}
			}
		default:
			word := strings.Trim(t, "-")
			switch {
			case word == "" || word == "if" || word == "else" || word == "with" || word == "range" || word == ":=" || word == "=":
			case top.name == "" && !strings.HasPrefix(word, "$") && word != ",":
				top.name = word
			case top.name != "":
				top.words = append(top.words, word)
			}
		}
		out.WriteString(t)
	}
	return "{{" + out.String() + "}}"
}

var verb = regexp.MustCompile(`%(\[\d\])?[-+0-9.]*[a-z]`)

// gaps turns the verbs of a format into numbered gaps. ungap puts them back,
// with their number when the order changed.
func gaps(format string) (string, []string) {
	var verbs []string
	return verb.ReplaceAllStringFunc(format, func(v string) string {
		verbs = append(verbs, v)
		return "{" + strconv.Itoa(len(verbs)) + "}"
	}), verbs
}
func ungap(s string, verbs []string) string {
	return gap.ReplaceAllStringFunc(s, func(g string) string {
		n, _ := strconv.Atoi(g[1 : len(g)-1])
		if n > len(verbs) {
			return g
		}
		v := verbs[n-1]
		if strings.Contains(v, "[") || len(verbs) == 1 {
			return v
		}
		return "%[" + strconv.Itoa(n) + "]" + v[1:]
	})
}

// Languages say where a company, a person and a customer have their language.
// Each is a field with the name of a region, such as nl-NL.
type Languages struct {
	// Company is a field of the record about the company itself, and Person one
	// of the people who sign in.
	Company string `json:"Company,omitempty"`
	Person  string `json:"Person,omitempty"`
	// Parties are fields of customers and suppliers, by their list. What goes to
	// them is in their language.
	Parties map[string]string `json:"Parties,omitempty"`
	// Texts lets an administrator add languages and change texts.
	Texts *OwnTexts `json:"Texts,omitempty"`
}

func (a *Engine) checkLanguages() error {
	if _, e := readLanguages(a.opt.Dir); e != nil {
		return e
	}
	if e := a.checkOwnTexts(); e != nil {
		return e
	}
	c := a.config.Languages
	if c == nil {
		return nil
	}
	check := func(r *Resource, name string) error {
		if r == nil || r.field(name) == nil {
			return fmt.Errorf("the language %s is not a field of its list", name)
		}
		f := r.field(name)
		if f.Type != "string" || !f.Optional || len(f.Enum) == 0 {
			return fmt.Errorf("the language %s needs an optional choice of regions", name)
		}
		for _, one := range f.Enum {
			if a.config.Regions[one].Language == "" {
				return fmt.Errorf("the language %s offers %s, which is not a region", name, one)
			}
		}
		return nil
	}
	if c.Company != "" {
		i := slices.IndexFunc(a.model, func(r Resource) bool { return r.field(c.Company) != nil })
		if i < 0 || !slices.Contains(a.config.Singles, a.model[i].Route) {
			return fmt.Errorf("the language of the company has to be on a list with one record")
		}
		if e := check(&a.model[i], c.Company); e != nil {
			return e
		}
	}
	if c.Person != "" {
		if e := check(a.resource(a.config.IdentityResource), c.Person); e != nil {
			return e
		}
	}
	for _, route := range slices.Sorted(maps.Keys(c.Parties)) {
		if e := check(a.resource(route), c.Parties[route]); e != nil {
			return e
		}
	}
	return nil
}

// personLocale is what somebody chose for themselves.
func (a *Engine) personLocale(person int) string {
	c := a.config.Languages
	if c == nil || c.Person == "" || person <= 0 {
		return ""
	}
	full := a.main()
	r := full.resource(a.config.IdentityResource)
	if r == nil || r.field(c.Person) == nil {
		return ""
	}
	if own := argString(full.state.find(r.Route, person), r.field(c.Person).Key); a.config.Regions[own].Language != "" {
		return own
	}
	return ""
}

// companyLocale is the language of the company, from its own record.
func (a *Engine) companyLocale() string {
	c := a.config.Languages
	if c == nil || c.Company == "" {
		return ""
	}
	full := a.main()
	for _, route := range a.config.Singles {
		r := full.resource(route)
		if r == nil {
			continue
		}
		if f := r.field(c.Company); f != nil {
			for _, x := range full.state.all(r.Route) {
				if own := argString(x, f.Key); a.config.Regions[own].Language != "" {
					return own
				}
			}
		}
	}
	return ""
}

// partyLocale is the language for what goes to a customer or supplier. It
// follows the record itself, or the one that it links to.
func (a *Engine) partyLocale(route string, id int) string {
	c, full := a.config.Languages, a.writer()
	r := full.resource(route)
	if c == nil || r == nil {
		return ""
	}
	x := full.state.find(route, id)
	if x == nil {
		return ""
	}
	of := func(r *Resource, x Row) string {
		if name := c.Parties[r.Route]; name != "" {
			if own := argString(x, r.field(name).Key); full.config.Regions[own].Language != "" {
				return own
			}
		}
		return ""
	}
	if _, party := c.Parties[route]; party {
		return cmpOr(of(r, x), full.companyLocale())
	}
	for i := range r.Fields {
		f := &r.Fields[i]
		if c.Parties[f.Ref] == "" || x[f.Key] == nil {
			continue
		}
		if to := full.state.find(f.Ref, num(x[f.Key])); to != nil {
			return cmpOr(of(full.resource(f.Ref), to), full.companyLocale())
		}
	}
	return ""
}

// speaking is the same reader in another language, for what goes to somebody
// else. It sees what the reader sees.
func (a *Engine) speaking(locale string) *Engine {
	if locale == "" || a.config.Regions[locale].Language == "" || a.execution().Locale == locale {
		return a
	}
	who := a.actor
	who.Preferences.Locale = locale
	if a.root != nil {
		return a.root.as(who)
	}
	if who.Role == "" {
		who.Role = "admin"
	}
	return a.as(who)
}

// towards is the same reader in the language of the customer or supplier of a
// record, for what goes to them.
func (a *Engine) towards(route string, id int) *Engine {
	if a.config.Languages == nil {
		return a
	}
	return a.speaking(cmpOr(a.partyLocale(route, id), a.config.Defaults.Locale))
}

// ownNames are the names of languages in the language itself.
var ownNames = map[string]string{"ar": "العربية", "bg": "Български", "cs": "Čeština", "da": "Dansk", "de": "Deutsch", "el": "Ελληνικά", "en": "English", "es": "Español", "et": "Eesti", "fi": "Suomi", "fr": "Français", "he": "עברית", "hr": "Hrvatski", "hu": "Magyar", "it": "Italiano", "ja": "日本語", "ko": "한국어", "lt": "Lietuvių", "lv": "Latviešu", "nb": "Norsk", "nl": "Nederlands", "pl": "Polski", "pt": "Português", "ro": "Română", "sk": "Slovenčina", "sl": "Slovenščina", "sv": "Svenska", "tr": "Türkçe", "uk": "Українська", "zh": "中文"}

// localeLabel writes a region such as nl-NL the way a person chooses it.
func localeLabel(s string) string {
	if len(s) != 5 || s[2] != '-' || !localeName.MatchString(s) {
		return ""
	}
	name, country := ownNames[s[:2]], s[3:]
	switch {
	case name == "" || slices.Contains([]string{"cs-CZ", "da-DK", "el-GR", "et-EE", "he-IL", "ja-JP", "ko-KR", "nb-NO", "sl-SI", "sv-SE", "uk-UA"}, s) || strings.ToUpper(s[:2]) == country:
		return name
	case country == "GB":
		country = "UK"
	}
	return name + " (" + country + ")"
}

type spokenLanguage struct{ language, locale, name string }

// spokenHere lists the languages that the application has texts in.
func (a *Engine) spokenHere() []spokenLanguage {
	var out []spokenLanguage
	c := a.announced.Load()
	if c == nil {
		c = &a.config
	}
	for _, locale := range slices.Insert(slices.Sorted(maps.Keys(c.Regions)), 0, c.Defaults.Locale) {
		lang := c.Regions[locale].Language
		if lang == "" || lang != "en" && a.phrases(lang) == nil || slices.ContainsFunc(out, func(x spokenLanguage) bool { return x.language == lang }) {
			continue
		}
		out = append(out, spokenLanguage{lang, locale, cmpOr(ownNames[lang], lang)})
	}
	return out
}

// spokenModel is the definitions with their words in one language. Every
// reader of that language shares them.
type spokenModel struct {
	first  *Resource
	number int64
	texts  *phrases
	config Config
	model  []Resource
}

type spokenModels struct {
	mu    sync.Mutex
	known []spokenModel
}

// languageFiles keeps the texts of each app folder. Many engines share one.
var languageFiles struct {
	mu    sync.Mutex
	known map[string]*languageFolder
}

type languageFolder struct {
	files  map[string]*phrases
	stamp  string
	looked time.Time
}

// full sees everything, like main, and speaks the language of the reader.
func (a *Engine) full() *Engine {
	if a.root == nil || a.words() == nil {
		return a.main()
	}
	return a.main().speaking(a.execution().Locale)
}

// phrases are the texts of a language: those of the files, with what an
// administrator wrote in their place.
func (a *Engine) phrases(lang string) *phrases {
	if lang == "" {
		return nil
	}
	return a.reworded(lang, a.shippedPhrases(lang))
}
func (a *Engine) shippedPhrases(lang string) *phrases {
	if lang == "" || lang == "en" {
		return nil
	}
	c, dir := &languageFiles, a.opt.Dir
	c.mu.Lock()
	defer c.mu.Unlock()
	f := c.known[dir]
	if f != nil && (a.main().opt.FixedPages || time.Since(f.looked) < time.Second) {
		return f.files[lang]
	}
	stamp := ""
	paths, _ := filepath.Glob(filepath.Join(dir, "languages", "*.json"))
	for _, path := range paths {
		if info, e := os.Stat(path); e == nil {
			stamp += path + info.ModTime().String()
		}
	}
	if f == nil || f.stamp != stamp {
		files, e := readLanguages(dir)
		if e != nil {
			// A broken file is refused at the start. While somebody works on it,
			// the last good one stays.
			if f == nil {
				return nil
			}
			files = f.files
		}
		f = &languageFolder{files: files, stamp: stamp}
		if c.known == nil || len(c.known) > 200 {
			c.known = map[string]*languageFolder{}
		}
		c.known[dir] = f
	}
	f.looked = time.Now()
	return f.files[lang]
}

// words are the texts for the reader. They are nil in English.
func (a *Engine) words() *phrases { return a.phrases(a.execution().Language) }

// say gives one text in the language of the reader.
func (a *Engine) say(text string) string { return a.words().say(text) }
func (p *phrases) say(text string) string {
	to, _ := p.text(text)
	return to
}

// source puts a template of the framework in the language of the reader.
func (a *Engine) source(text string) string {
	p := a.words()
	if p == nil {
		return text
	}
	return translateSource(text, func(s string) string { to, _ := p.text(s); return to })
}

// word names a value such as Open or in_progress for the reader. A file can
// tell a state from an order to do something: "Open (state)".
func (a *Engine) word(value string) string { return a.words().word(value) }
func (p *phrases) word(value string) string {
	text := label(value)
	if p == nil {
		return text
	}
	if _, written := verbatim.Load(value); written {
		if to, ok := p.own(value); ok {
			return to
		}
	}
	if to, ok := p.exact[text+" (state)"]; ok {
		return to
	}
	to, _ := p.text(text)
	return to
}

// inLanguage puts the words of the settings in the language of the reader, and
// gives the lists with their fields in it. It gives nothing in English.
func (a *Engine) inLanguage() []Resource {
	p := a.words()
	if p == nil {
		return nil
	}
	top := a.main()
	key := spokenModel{number: a.version, texts: p}
	if len(top.model) > 0 {
		key.first = &top.model[0]
	}
	c := &top.spoken
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, k := range c.known {
		if k.first == key.first && k.number == key.number && k.texts == p {
			a.config = k.config
			return k.model
		}
	}
	key.config = translated(reflect.ValueOf(a.config), "", p).Interface().(Config)
	key.config.Layouts = p.ownSpokenLayouts(key.config.Layouts)
	key.model = slices.Clone(top.model)
	for i := range key.model {
		r := &key.model[i]
		r.many = a.word(r.Route)
		r.Fields = slices.Clone(r.Fields)
		for j := range r.Fields {
			r.Fields[j] = a.localized(r.Fields[j])
		}
		if r.Own != nil {
			p.ownSpokenList(r)
		}
	}
	if len(c.known) >= 12 {
		c.known = c.known[1:]
	}
	c.known = append(c.known, key)
	a.config = key.config
	return key.model
}

// readWords are the settings that people read. Everything else in the settings
// is a name or a value that rules compare.
var readWords = map[string]bool{"Label": true, "Title": true, "Answer": true, "ScopedAnswer": true, "Description": true, "Refusal": true, "Explanation": true, "Note": true, "Text": true, "Done": true, "Button": true, "None": true, "One": true, "Remedy": true, "Hint": true, "Empty": true, "Subject": true, "Body": true, "Question": true, "First": true, "Open": true, "Intro": true, "Message": true, "Again": true}

// settingName is a setting such as msg_text that names something in the app.
var settingName = regexp.MustCompile(`^[a-z][A-Za-z0-9_.]*$`)

// readMaps hold words by the name of something, such as the fields of a page.
var readMaps = map[string]bool{"Names": true, "ComponentLabels": true, "FeedbackWorkflows": true, "Refusals": true}

// keptParts are settings with such names that are not words, or that belong to
// whoever wrote them.
var keptParts = map[string]bool{"Evaluations": true, "Checks": true, "Translations": true, "Policies": true, "Workflows": true, "Listed": true, "Layouts": true, "Designs": true, "Shelved": true, "Imports": true, "Addons": true}

func translated(v reflect.Value, name string, p *phrases) reflect.Value {
	switch v.Kind() {
	case reflect.String:
		if readWords[name] && v.Type() == reflect.TypeFor[string]() && !settingName.MatchString(v.String()) {
			if to, ok := p.text(v.String()); ok {
				return reflect.ValueOf(to)
			}
		}
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() || keptParts[f.Name] {
				continue
			}
			if v.Type() == reflect.TypeFor[Action]() && f.Name == "Label" {
				// "Return (action)" is what a button does, "Return" what came back.
				if to, ok := p.exact[v.Field(i).String()+" (action)"]; ok {
					out.Field(i).SetString(to)
					continue
				}
			}
			out.Field(i).Set(translated(v.Field(i), readAs(v.Type(), f.Name), p))
		}
		return out
	case reflect.Pointer:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return v
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(translated(v.Elem(), name, p))
		return out
	case reflect.Slice:
		if v.IsNil() || v.Type().Elem().Kind() == reflect.String {
			return v
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(translated(v.Index(i), "", p))
		}
		return out
	case reflect.Map:
		if v.IsNil() || v.Type().Elem().Kind() == reflect.Interface {
			return v
		}
		inside := ""
		if readMaps[name] {
			inside = "Label"
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		for it := v.MapRange(); it.Next(); {
			out.SetMapIndex(it.Key(), translated(it.Value(), inside, p))
		}
		return out
	}
	return v
}

// readAs marks the names of the reports and boards that come with the
// application. Those that people make keep the words of their maker.
func readAs(t reflect.Type, name string) string {
	if (t == reflect.TypeFor[ReadyReport]() || t == reflect.TypeFor[ReadyBoard]() || t == reflect.TypeFor[BoardTile]()) && (name == "Name" || name == "About") {
		return "Label"
	}
	return name
}

// eachWord lists the words in the settings, for the check on translations.
func eachWord(c Config, found func(string)) {
	var walk func(v reflect.Value, name string)
	walk = func(v reflect.Value, name string) {
		switch v.Kind() {
		case reflect.String:
			if readWords[name] && hasWords(v.String()) && !settingName.MatchString(v.String()) {
				found(v.String())
			}
		case reflect.Struct:
			for i := range v.NumField() {
				if f := v.Type().Field(i); f.IsExported() && !keptParts[f.Name] {
					walk(v.Field(i), readAs(v.Type(), f.Name))
				}
			}
		case reflect.Pointer:
			if !v.IsNil() {
				walk(v.Elem(), name)
			}
		case reflect.Slice:
			if v.Type().Elem().Kind() != reflect.String {
				for i := range v.Len() {
					walk(v.Index(i), "")
				}
			}
		case reflect.Map:
			if v.Type().Elem().Kind() == reflect.Interface {
				return
			}
			inside := ""
			if readMaps[name] {
				inside = "Label"
			}
			for it := v.MapRange(); it.Next(); {
				walk(it.Value(), inside)
			}
		}
	}
	walk(reflect.ValueOf(c), "")
}

// ownPage is a page of the framework itself. It is parsed once per language.
type ownPage struct {
	name, text string
	funcs      template.FuncMap
	mu         sync.Mutex
	known      map[*phrases]*template.Template
}

func (o *ownPage) in(p *phrases) *template.Template {
	o.mu.Lock()
	defer o.mu.Unlock()
	if t := o.known[p]; t != nil {
		return t
	}
	text := strings.ReplaceAll(o.text, "</main></body>", `{{template "tongues" .}}</main></body>`) + tonguesHTML
	if p != nil {
		text = p.pointed(translateSource(text, func(s string) string { to, _ := p.text(s); return to }))
		text = strings.ReplaceAll(text, `<html lang="en"`, `<html lang="`+p.lang+`" dir="`+p.side()+`"`)
	}
	t := template.Must(template.New(o.name).Funcs(template.FuncMap{"word": p.word}).Funcs(o.funcs).Parse(text))
	if o.known == nil || len(o.known) > 20 {
		o.known = map[*phrases]*template.Template{}
	}
	o.known[p] = t
	return t
}

// headings are the parts of the data for such a page that people read, and
// that the framework wrote.
var headings = []string{"Title", "Text", "Wrong", "Done", "Note", "Problem", "Error", "Empty", "Button", "Heading", "Says"}

// asWritten is a heading that somebody wrote, so it stays in their words.
type asWritten string

func (o *ownPage) execute(w io.Writer, name string, data Row, p *phrases) error {
	if p != nil {
		data = maps.Clone(data)
		for _, key := range headings {
			if text, ok := data[key].(string); ok {
				data[key] = p.said(text)
			}
		}
	}
	return o.in(p).ExecuteTemplate(w, name, data)
}

// tongues are the languages at the foot of a page for somebody without
// settings of their own.
func tongues(w http.ResponseWriter) []Row {
	s := spokenBy(w)
	if s == nil || len(s.others) < 2 {
		return nil
	}
	out := []Row{}
	for _, x := range s.others {
		out = append(out, Row{"Locale": x.locale, "Language": x.language, "Name": x.name, "On": x.language == s.texts.code()})
	}
	return out
}

const tonguesHTML = `{{define "tongues"}}{{with .Tongues}}<nav class="ac-tongues" aria-label="Language">{{range .}}<a href="?language={{.Locale}}" lang="{{.Language}}" hreflang="{{.Language}}"{{if .On}} aria-current="true"{{end}}>{{.Name}}</a>{{end}}</nav>{{end}}{{end}}`

// guest is the language for somebody who has not signed in: the first one that
// the browser asks for and the app has.
func (a *Engine) guest(r *http.Request) *phrases {
	return a.phrases(a.guestRegion(r).Language)
}

const languageCookie = "bk_language"

// asks is the language that a browser asks for. A choice that somebody made on
// a page comes first and starts with an equals sign.
func asks(r *http.Request) string {
	if c, e := r.Cookie(languageCookie); e == nil && localeName.MatchString(c.Value) {
		return "=" + c.Value
	}
	return r.Header.Get("Accept-Language")
}

var localeName = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)

// picksLanguage keeps the choice of somebody who follows a link such as
// ?language=nl-NL, and goes back to the page without it. On a print the same
// word asks for that paper only.
func (a *Engine) picksLanguage(w http.ResponseWriter, r *http.Request) bool {
	q := r.URL.Query()
	if r.Method != "GET" || !q.Has("language") || strings.HasPrefix(r.URL.Path, "//") || strings.Contains(r.URL.Path, "/print/") || strings.Contains(r.URL.Path, "/api/") {
		return false
	}
	c := a.announced.Load()
	if c == nil {
		c = &a.config
	}
	if own := q.Get("language"); c.Regions[own].Language != "" {
		keepLanguage(w, r, own)
	}
	q.Del("language")
	http.Redirect(w, r, (&url.URL{Path: r.URL.Path, RawQuery: q.Encode()}).String(), http.StatusSeeOther)
	return true
}
func keepLanguage(w http.ResponseWriter, r *http.Request, locale string) {
	c := &http.Cookie{Name: languageCookie, Value: locale, Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil}
	if locale == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// languageHTTP keeps the language that somebody chooses in the application. It
// goes with the person, also to their emails. Without a field for it, or
// without a person, it stays in the browser.
func (a *Engine) languageHTTP(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/api/language" {
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return true
	}
	own, full := r.PostForm.Get("language"), a.main()
	if own != "" && a.config.Regions[own].Language == "" {
		result(w, nil, refuse("Choose one of the languages."))
		return true
	}
	c, kept := a.config.Languages, false
	if c != nil && c.Person != "" && a.actor.User > 0 {
		people := full.resource(a.config.IdentityResource)
		key := people.field(c.Person).Key
		if x := full.state.find(people.Route, a.actor.User); x != nil {
			if kept = true; argString(x, key) != own {
				s := full.state.clone()
				y := s.edit(people.Route, a.actor.User)
				if y[key] = own; own == "" {
					delete(y, key)
				}
				y["version"] = float64(num(y["version"]) + 1)
				if e := full.commit(s); e != nil {
					result(w, nil, e)
					return true
				}
			}
		}
	}
	if kept {
		keepLanguage(w, r, "")
	} else {
		keepLanguage(w, r, own)
	}
	if r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), http.StatusSeeOther)
		return true
	}
	result(w, Row{"language": own}, nil)
	return true
}

// languagesHere are the choices for a menu, with the one that the person has.
func (v *view) languagesHere() []Row {
	out, all := []Row{}, v.a.spokenHere()
	if len(all) < 2 {
		return out
	}
	now := v.a.execution().Language
	for _, x := range all {
		out = append(out, Row{"Locale": x.locale, "Language": x.language, "Name": x.name, "On": x.language == now})
	}
	return out
}
func (a *Engine) guestRegion(r *http.Request) Region {
	c := a.announced.Load()
	if c == nil {
		c = &a.config
	}
	b := &Engine{config: Config{Regions: c.Regions, Defaults: c.Defaults}}
	reg := c.Regions[b.preferences(Identity{}, asks(r)).Locale]
	if reg.Language == "" {
		reg = Region{Language: "en", Direction: "ltr"}
	}
	return reg
}

// spokenWriter puts messages and scripts in the language of the reader while
// they go out. Pages are in it already.
type spokenWriter struct {
	http.ResponseWriter
	texts  *phrases
	others []spokenLanguage
	status int
}

func (w *spokenWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *spokenWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *spokenWriter) Write(b []byte) (int, error) {
	kind := w.Header().Get("Content-Type")
	var out []byte
	switch {
	case w.texts == nil:
	case w.status >= 400 && strings.HasPrefix(kind, "text/plain"):
		text := string(b)
		body := strings.TrimRight(text, "\n")
		out = []byte(w.texts.message(body) + text[len(body):])
	case strings.Contains(kind, "javascript"):
		out = []byte(translateScript(string(b), w.texts))
	}
	if out == nil {
		return w.ResponseWriter.Write(b)
	}
	w.Header().Del("Content-Length")
	if _, e := w.ResponseWriter.Write(out); e != nil {
		return 0, e
	}
	return len(b), nil
}

// message translates an error. One can wrap another after a colon, or name
// the thing that it is about before one.
func (p *phrases) message(s string) string {
	if p == nil {
		return s
	}
	if _, own := ownSentences.Load(s); own {
		return p.said(s)
	}
	// "ORD-4: " goes before a sentence that an administrator wrote.
	if front, back, ok := strings.Cut(s, ": "); ok {
		if _, own := ownSentences.Load(back); own {
			return front + ": " + p.said(back)
		}
	}
	if to := p.said(s); to != s {
		return to
	}
	for i := range len(s) {
		if !strings.HasPrefix(s[i:], ": ") {
			continue
		}
		front, back := p.said(s[:i]), p.message(s[i+2:])
		if front != s[:i] || back != s[i+2:] {
			return front + ": " + back
		}
	}
	return s
}

// A script writes say("{1} of {2} left", a, b) for what people read. The texts
// change while the script is sent, so it needs no list of its own.
//
// A page can run from right to left. mirrored tells whether an element does, or
// the page, and keyAlong names a sideways arrow as if it did not: ArrowRight goes
// on, and ArrowLeft goes back. sideOf is the direction of a text itself.
const sayJS = `globalThis.say??=(text,...with_)=>text.replace(/\{([1-9])\}/g,(m,n)=>with_[n-1]??m);
globalThis.mirrored??=el=>el?getComputedStyle(el).direction==='rtl':document.documentElement?.dir==='rtl';
globalThis.keyAlong??=(e,el)=>mirrored(el)&&{ArrowLeft:'ArrowRight',ArrowRight:'ArrowLeft'}[e.key]||e.key;
globalThis.sideOf??=text=>{const m=/\p{L}/u.exec(text||'');return m?/[\u0590-\u08ff\ufb1d-\ufdff\ufe70-\ufefc]/.test(m[0])?'rtl':'ltr':''};
`

var scriptText = regexp.MustCompile(`\bsay\((?:"((?:[^"\\\n]|\\.)*)"|'((?:[^'\\\n]|\\.)*)')`)

func translateScript(src string, p *phrases) string {
	return scriptText.ReplaceAllStringFunc(src, func(call string) string {
		text, ok := scriptWords(call)
		if !ok {
			return call
		}
		to, known := p.text(text)
		if !known {
			return call
		}
		raw, _ := json.Marshal(to)
		return "say(" + string(raw)
	})
}

// scriptWords reads the text of a call to say.
func scriptWords(call string) (string, bool) {
	m := scriptText.FindStringSubmatch(call)
	if m == nil {
		return "", false
	}
	raw := m[1]
	if strings.HasPrefix(call, "say('") {
		raw = strings.ReplaceAll(strings.ReplaceAll(m[2], `\'`, "'"), `"`, `\"`)
	}
	var text string
	if json.Unmarshal([]byte(`"`+raw+`"`), &text) != nil {
		return "", false
	}
	return text, true
}

// speakTo sets the language of the answers to a request, once it is known who
// asks.
func speakTo(w http.ResponseWriter, p *phrases) {
	if s := spokenBy(w); s != nil {
		s.texts = p
	}
}
func spokenBy(w http.ResponseWriter) *spokenWriter {
	for w != nil {
		switch x := w.(type) {
		case *spokenWriter:
			return x
		case *meterWriter:
			w = x.ResponseWriter
		case *mountedWriter:
			w = x.ResponseWriter
		case *deadEnd:
			w = x.ResponseWriter
		case *keptAnswer:
			w = x.ResponseWriter
		default:
			return nil
		}
	}
	return nil
}
func textsOf(w http.ResponseWriter) *phrases {
	if s := spokenBy(w); s != nil {
		return s.texts
	}
	return nil
}

// partyChoice is the language that somebody chose for a customer.
func (a *Engine) partyChoice(p *Portal, party int) string {
	r := a.resource(p.People)
	c := a.config.Languages
	if r == nil || c == nil {
		return ""
	}
	to := a.resource(r.field(p.Party).Ref)
	if to == nil || c.Parties[to.Route] == "" {
		return ""
	}
	x := a.state.find(to.Route, party)
	if x == nil {
		return ""
	}
	return argString(x, to.field(c.Parties[to.Route]).Key)
}

// sayWith gives a text with something put in, in the language of the reader.
func (a *Engine) sayWith(text string, with ...string) string { return a.words().with(text, with...) }
func (p *phrases) with(text string, with ...string) string {
	return gap.ReplaceAllStringFunc(p.say(text), func(g string) string {
		if n := int(g[1] - '1'); n < len(with) {
			return with[n]
		}
		return g
	})
}

var dayWord = regexp.MustCompile(`\p{L}+`)

// when writes a date with words in it, such as Monday 2 January 2006. Other
// languages than English have the day before the month.
func (a *Engine) when(t time.Time, layout string) string { return a.words().when(t, layout) }
func (p *phrases) when(t time.Time, layout string) string {
	if p.english() {
		return t.Format(layout)
	}
	layout = strings.NewReplacer("January 2, 2006", "2 January 2006", "January 2006", "January 2006", "Jan 2006", "Jan 2006", "Monday, January 2", "Monday 2 January", "Jan 2, 2006", "2 Jan 2006", "January 2", "2 January", "Jan 2", "2 Jan").Replace(layout)
	return dayWord.ReplaceAllStringFunc(t.Format(layout), func(word string) string {
		// May is a month in full and in short.
		if word == "May" && !strings.Contains(layout, "January") {
			word = "May (short)"
		}
		if to, ok := p.exact[word]; ok {
			return to
		}
		return strings.TrimSuffix(word, " (short)")
	})
}

var englishDay = regexp.MustCompile(`^[A-Z][a-z]{2} [0-9]{1,2}, [0-9]{4}$`)

// part is what a message was filled in with: a word of the app, a day, or
// something that somebody wrote.
func (p *phrases) part(s string) string {
	if p == nil {
		return s
	}
	if to, ok := p.exact[s]; ok {
		return to
	}
	// The name of a list or field stands in small letters inside a refusal.
	if first, n := utf8.DecodeRuneInString(s); unicode.IsLower(first) {
		if to, ok := p.exact[string(unicode.ToUpper(first))+s[n:]]; ok {
			if strings.HasPrefix(p.lang, "de") {
				return to
			}
			first, n = utf8.DecodeRuneInString(to)
			return string(unicode.ToLower(first)) + to[n:]
		}
	}
	if englishDay.MatchString(s) {
		if d, e := time.Parse("Jan 2, 2006", s); e == nil {
			return p.when(d, "Jan 2, 2006")
		}
	}
	if from, until, ok := strings.Cut(s, " to "); ok && englishDay.MatchString(from) && englishDay.MatchString(until) {
		return p.with("{1} to {2}", p.part(from), p.part(until))
	}
	return s
}
func (a *Engine) readableDay(day string) string {
	if d, e := time.Parse(time.DateOnly, day); e == nil {
		return a.when(d, "Jan 2, 2006")
	}
	return day
}

// calendarWords are the names that dates are written with.
func calendarWords(found func(string)) {
	for m := time.January; m <= time.December; m++ {
		found(m.String())
		if m == time.May {
			found("May (short)")
		} else {
			found(m.String()[:3])
		}
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		found(d.String())
		found(d.String()[:3])
	}
}

func firstTwo(s string) string {
	r := []rune(s)
	return string(r[:min(2, len(r))])
}

// counted says a number of things: "1 time" and "3 times" are two texts.
func (p *phrases) counted(n int, noun string) string {
	if n == 1 {
		return p.say("1 " + noun)
	}
	return p.with("{1} "+noun+"s", strconv.Itoa(n))
}

// code is the language of a page.
func (p *phrases) code() string {
	if p == nil {
		return "en"
	}
	return p.lang
}

func (p *phrases) side() string {
	if p != nil && slices.Contains([]string{"ar", "fa", "he", "ur"}, p.lang) {
		return "rtl"
	}
	return "ltr"
}

// An arrow at the start or the end of a text points to where a link goes.
var alongText = regexp.MustCompile(`>\s*[←→]|[←→]\s*<`)

// pointed turns the arrows of a page around for a language that runs from right
// to left. A translation writes its own arrow, and so says the same as English:
// "← Previous" is still the way back.
func (p *phrases) pointed(page string) string {
	if p.side() == "ltr" {
		return page
	}
	return alongText.ReplaceAllStringFunc(page, turned.Replace)
}

var turned = strings.NewReplacer("←", "→", "→", "←")

// partyWords are the texts for somebody outside, in the language of their company.
func (a *Engine) partyWords(route string, id int) *phrases {
	return a.phrases(a.config.Regions[cmpOr(a.partyLocale(route, id), a.config.Defaults.Locale)].Language)
}

// spokenScript gives a script of the application in the language of the reader,
// with say itself, because it runs before the scripts of the framework. One
// that says nothing goes out as the file that it is.
func (a *Engine) spokenScript(w http.ResponseWriter, r *http.Request, id Identity, name string) bool {
	p := a.phrases(a.config.Regions[a.preferences(id, asks(r)).Locale].Language)
	if r.Method != "GET" {
		return false
	}
	dir, e := os.OpenRoot(filepath.Join(a.opt.Dir, "public"))
	if e != nil {
		return false
	}
	defer dir.Close()
	raw, e := dir.ReadFile(name)
	if e != nil || !scriptText.Match(raw) {
		return false
	}
	out := sayJS + translateScript(string(raw), p)
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(out)))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	speakTo(w, nil)
	io.WriteString(w, out)
	return true
}
