package binnenkern

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

// OwnTexts lets an administrator translate the application while it runs: add
// a language, fill in what is missing and correct what is there. The files of
// the application stay as they are. What an administrator writes goes before
// them, and a new version of the application leaves it alone.
type OwnTexts struct {
	// Resource keeps one text in one language: the English, and the words that
	// go in its place.
	Resource, Language, Text, Words string
	// Added keeps the languages that did not come with the application, by the
	// name of their region, and whether people can choose them.
	Added, Locale, On string
}

const (
	mostText       = 4000
	mostTextFile   = 8 << 20
	mostTextLines  = 40000
	mostFaults     = 20
	textsOnPage    = 50
	ownWord        = " (own)"
	englishHeading = "English"
	wordsHeading   = "Translation"
)

func (c *OwnTexts) resources() []string {
	if c == nil {
		return nil
	}
	return []string{c.Resource, c.Added}
}

func (a *Engine) checkOwnTexts() error {
	c := a.config.Languages
	if c == nil || c.Texts == nil {
		return nil
	}
	t := c.Texts
	if e := a.checkKept("translations", t.Resource, []wantedField{{t.Language, "string", "", false, false, ""}, {t.Text, "string", "", false, false, ""}, {t.Words, "string", "", false, true, ""}}); e != nil {
		return e
	}
	return a.checkKept("languages", t.Added, []wantedField{{t.Locale, "string", "", false, false, ""}, {t.On, "boolean", "", false, false, ""}})
}

// textBook is what an administrator wrote, ready to use.
type textBook struct {
	own atomic.Pointer[writtenTexts]
	mu  sync.Mutex
	// made are the texts of the files with those of the administrator in them.
	made map[string]madeWords
	// places are all texts of the application, and where each one shows.
	places  map[string]string
	version int64
	looked  time.Time
}
type writtenTexts struct {
	texts map[string]*wordSet
	// added are the languages from here, with the record of each.
	added map[string]addedLanguage
}
type wordSet struct{ words, ids map[string]ownText }
type ownText struct {
	id   int
	text string
}
type addedLanguage struct {
	id     int
	locale string
	on     bool
}
type madeWords struct {
	base *phrases
	from *wordSet
	made *phrases
}

func (a *Engine) ownTexts() *OwnTexts {
	if a.config.Languages == nil {
		return nil
	}
	return a.config.Languages.Texts
}

// gatherWords reads the translations of an administrator. The caller holds the
// engine. Languages without a change stay as they are, so that nothing that was
// made from them has to be made again.
func (a *Engine) gatherWords(touched map[string]map[int]bool, whole bool) {
	c := a.ownTexts()
	if c == nil || a.follower() {
		a.texts.own.Store(nil)
		return
	}
	was := a.texts.own.Load()
	if was != nil && !whole && len(touched[c.Resource]) == 0 && len(touched[c.Added]) == 0 {
		return
	}
	next := &writtenTexts{texts: map[string]*wordSet{}, added: map[string]addedLanguage{}}
	if r := a.resource(c.Added); r != nil {
		for _, x := range a.state.all(c.Added) {
			locale := argString(x, r.field(c.Locale).Key)
			if lang := a.config.Regions[locale].Language; lang != "" {
				next.added[lang] = addedLanguage{num(x["id"]), locale, x[r.field(c.On).Key] == true}
			}
		}
	}
	r := a.resource(c.Resource)
	language, text, words := r.field(c.Language).Key, r.field(c.Text).Key, r.field(c.Words).Key
	put := func(x Row) {
		lang := argString(x, language)
		if next.texts[lang] == nil {
			next.texts[lang] = &wordSet{ids: map[string]ownText{}}
		}
		one := ownText{num(x["id"]), argString(x, words)}
		next.texts[lang].ids[argString(x, text)] = one
	}
	if was != nil && !whole {
		maps.Copy(next.texts, was.texts)
		copied := map[string]bool{}
		for id := range touched[c.Resource] {
			x := a.state.find(c.Resource, id)
			if x == nil {
				continue
			}
			if lang := argString(x, language); !copied[lang] {
				copied[lang] = true
				if old := next.texts[lang]; old != nil {
					next.texts[lang] = &wordSet{ids: maps.Clone(old.ids)}
				}
			}
			put(x)
		}
	} else {
		for _, x := range a.state.all(c.Resource) {
			put(x)
		}
		// The same words again keep their place.
		if was != nil {
			for lang, set := range next.texts {
				if old := was.texts[lang]; old != nil && maps.Equal(old.ids, set.ids) {
					next.texts[lang] = old
				}
			}
		}
	}
	for _, set := range next.texts {
		if set.words != nil {
			continue
		}
		set.words = map[string]ownText{}
		for from, one := range set.ids {
			if one.text != "" {
				set.words[from] = one
			}
		}
	}
	a.texts.own.Store(next)
}

// adminTexts are the translations of an administrator. Every company has those of
// the first.
func (a *Engine) adminTexts() *writtenTexts {
	a = a.main()
	if a.follower() {
		a = a.opt.group.main
	}
	return a.texts.own.Load()
}

// reworded puts the words of an administrator over those of the files.
func (a *Engine) reworded(lang string, base *phrases) *phrases {
	own := a.adminTexts()
	if own == nil {
		return base
	}
	if base == nil && lang != "en" && !own.added[lang].on {
		return nil
	}
	set := own.texts[lang]
	if set == nil {
		set = &wordSet{}
	}
	if len(set.words) == 0 && (base != nil || lang == "en") {
		return base
	}
	c := &a.main().texts
	c.mu.Lock()
	defer c.mu.Unlock()
	if m, ok := c.made[lang]; ok && m.base == base && (m.from == set || len(m.from.words)+len(set.words) == 0) {
		return m.made
	}
	all := map[string]string{}
	if base != nil {
		all = maps.Clone(base.all)
	}
	for from, one := range set.words {
		all[from] = one.text
	}
	made, e := buildPhrases(lang, all)
	if e != nil {
		// Each text was checked when it was saved.
		log.Printf("The translations in %s are not used: %v", lang, e)
		return base
	}
	if c.made == nil {
		c.made = map[string]madeWords{}
	}
	c.made[lang] = madeWords{base, set, made}
	return made
}

// own gives the words for something that an administrator made: a field, a
// choice, a list or a heading. A text of the application that happens to be the
// same has nothing to do with it.
func (p *phrases) own(s string) (string, bool) {
	if p == nil || s == "" {
		return s, false
	}
	to, ok := p.exact[s+ownWord]
	if !ok {
		return s, false
	}
	return to, true
}

// english tells whether the texts are the English ones, perhaps with other
// words for some of them.
func (p *phrases) english() bool { return p == nil || p.lang == "en" }

// ownSpoken gives a field that an administrator made in the language of the
// reader.
func (p *phrases) ownSpoken(f Field) Field {
	same := f.Description == f.Label
	if to, ok := p.own(f.Label); ok {
		f.Label = to
	} else {
		f.Label, _ = p.text(f.Label)
	}
	if to, ok := p.own(f.Description); ok {
		f.Description = to
	} else if same {
		f.Description = f.Label
	} else {
		f.Description, _ = p.text(f.Description)
	}
	if to, ok := p.own(f.Own.Group); ok {
		own := *f.Own
		own.Group = to
		f.Own = &own
	}
	return f
}

// ownSpokenList does so for a list.
func (p *phrases) ownSpokenList(r *Resource) {
	own := *r.Own
	own.Name, _ = p.own(own.Name)
	own.One, _ = p.own(own.One)
	own.About, _ = p.own(own.About)
	r.Own = &own
	if f := r.byKey("id"); f != nil {
		f.Label = own.One + " ID"
	}
}

// ownSpokenLayouts does so for the headings of forms.
func (p *phrases) ownSpokenLayouts(all map[string]Layout) map[string]Layout {
	if len(all) == 0 {
		return all
	}
	out := map[string]Layout{}
	for route, l := range all {
		l.Parts = slices.Clone(l.Parts)
		for i := range l.Parts {
			l.Parts[i].Name, _ = p.own(l.Parts[i].Name)
		}
		out[route] = l
	}
	return out
}

// asMade is the engine for a page on which an administrator changes fields,
// lists and forms. Those have the words there in which they were made, so that
// saving them does not put a translation in their place.
func (a *Engine) asMade() *Engine {
	top := a.main()
	if a == top || a.words() == nil {
		return a
	}
	a.config.Layouts = top.config.Layouts
	a.model = slices.Clone(a.model)
	for i := range a.model {
		r := &a.model[i]
		from := top.resource(r.Route)
		if r.Own != nil {
			r.Own = from.Own
		}
		r.Fields = slices.Clone(r.Fields)
		for j := range r.Fields {
			if f := &r.Fields[j]; f.Own != nil {
				if g := from.field(f.Name); g != nil {
					*f = *g
				}
			}
		}
	}
	return a
}

// spokenChoice tells whether somebody can choose a language now. Others wait
// until an administrator adds them.
func (a *Engine) spokenChoice(f Field, value string) bool {
	c := a.config.Languages
	if c == nil || f.Name != c.Company && f.Name != c.Person && !slices.Contains(slices.Collect(maps.Values(c.Parties)), f.Name) {
		return true
	}
	return a.speaks(a.config.Regions[value].Language)
}

// speaks tells whether the application has texts in a language. Without a list
// of them every region counts.
func (a *Engine) speaks(lang string) bool {
	c := a.config.Languages
	return c == nil || c.Texts == nil || lang == "" || lang == "en" || a.phrases(lang) != nil
}

// ownNamesHere lists the words of the fields, lists and forms that an
// administrator made, and where each one shows.
func (a *Engine) ownNamesHere() map[string]string {
	a = a.main()
	out := map[string]string{}
	put := func(text, where string) {
		if text = strings.TrimSpace(text); text != "" && hasWords(text) && !gap.MatchString(text) && out[text] == "" {
			out[text] = where
		}
	}
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived == "" {
			put(r.Own.Name, r.Own.Name)
			put(r.Own.One, r.Own.Name)
			put(r.Own.About, r.Own.Name)
		}
		if r.Own != nil && r.Own.Archived != "" {
			continue
		}
		for _, f := range r.Fields {
			if f.Own == nil {
				continue
			}
			put(f.Label, r.Route)
			put(f.Description, r.Route)
			put(f.Own.Group, r.Route)
			for _, v := range f.Enum {
				if _, written := verbatim.Load(v); written {
					put(v, r.Route)
				}
			}
		}
	}
	for _, route := range sortedKeys(a.config.Layouts) {
		for _, part := range a.config.Layouts[route].Parts {
			put(part.Name, route)
		}
	}
	for _, route := range sortedKeys(a.config.Designs) {
		d := a.config.Designs[route]
		// A field in a text, such as {inv_due}, stays in its translation.
		put := func(text, where string) {
			if text != "" && hasWords(text) && out[text] == "" {
				out[text] = where
			}
		}
		put(d.Title, route)
		put(d.Foot, route)
		for _, name := range sortedKeys(d.Names) {
			put(d.Names[name], route)
		}
		for _, name := range sortedKeys(d.Texts) {
			put(d.Texts[name], route)
		}
	}
	return out
}

// placesHere are all texts of the application and where each one shows.
func (a *Engine) placesHere() map[string]string {
	top := a.main()
	c := &top.texts
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.places != nil && c.version == top.version && (top.opt.FixedPages || time.Since(c.looked) < time.Minute) {
		return c.places
	}
	places := map[string]string{}
	top.eachText(func(text, where string) {
		if was, ok := places[text]; !ok || was == "" {
			places[text] = where
		}
	})
	var common []string
	raw, _ := ownLanguages.ReadFile("languages/texts.json")
	json.Unmarshal(raw, &common)
	for _, text := range common {
		if _, ok := places[text]; !ok {
			places[text] = ""
		}
	}
	c.places, c.version, c.looked = places, top.version, time.Now()
	return places
}

// textRow is one text on the page of a language.
type textRow struct {
	// Key is how the text is kept: with the word that tells its use.
	Key, Text, Use, Where string
	// Came is the translation in the files, and Own the one from here.
	Came, Own string
	Mine      bool
}

func (x textRow) now() string { return cmp.Or(x.Own, x.Came) }

// uses are the endings that tell where a translation is for.
var uses = [][2]string{{" (state)", "As a status"}, {" (action)", "On a button"}, {" (customer)", "For customers"}, {ownWord, ""}}

// textRows gives every text with its translation in one language.
func (a *Engine) textRows(lang string) []textRow {
	places, base := a.placesHere(), a.shippedPhrases(lang)
	var own *wordSet
	if all := a.adminTexts(); all != nil {
		own = all.texts[lang]
	}
	if own == nil {
		own = &wordSet{}
	}
	var out []textRow
	add := func(key, text, use, where string, mine bool) {
		x := textRow{Key: key, Text: text, Use: use, Where: where, Mine: mine, Own: own.words[key].text}
		if base != nil {
			x.Came = base.all[key]
		}
		out = append(out, x)
	}
	for text, where := range places {
		add(text, text, "", where, false)
	}
	// Another language tells which texts can need two translations.
	seen := map[string]bool{}
	variant := func(key string) {
		for _, use := range uses[:3] {
			if text, ok := strings.CutSuffix(key, use[0]); ok && !seen[key] {
				if where, known := places[text]; known {
					seen[key] = true
					add(key, text, use[1], where, false)
				}
			}
		}
	}
	for _, p := range a.shippedLanguages() {
		for key := range p.all {
			variant(key)
		}
	}
	for text, where := range a.ownNamesHere() {
		add(text+ownWord, text, "", where, true)
	}
	slices.SortFunc(out, func(x, y textRow) int {
		return cmp.Or(strings.Compare(strings.ToLower(x.Text), strings.ToLower(y.Text)), strings.Compare(x.Key, y.Key))
	})
	return out
}

// shows tells whether a text belongs to a part of the page.
func (x textRow) shows(part string) bool {
	switch part {
	case "missing":
		return x.now() == "" && x.Use == "" && !x.Mine
	case "changed":
		return x.Own != ""
	case "own":
		return x.Mine
	}
	return true
}

var textParts = []string{"all", "missing", "changed", "own"}

// languageRows are the languages on the page, with how far each one is.
func (a *Engine) languageRows() []Row {
	top := a.main()
	own := a.adminTexts()
	if own == nil {
		return nil
	}
	shipped := a.shippedLanguages()
	out := []Row{}
	add := func(lang, locale string, came, on bool) {
		total, missing, changed := 0, 0, 0
		if lang == "en" {
			changed = len(own.texts[lang].orEmpty())
		} else {
			for _, x := range a.textRows(lang) {
				if x.Use == "" && !x.Mine {
					if total++; x.now() == "" {
						missing++
					}
				}
				if x.Own != "" {
					changed++
				}
			}
		}
		done := 100
		if total > 0 {
			// Nearly done is not done.
			done = (total - missing) * 100 / total
		}
		out = append(out, Row{"language": lang, "locale": locale, "name": cmp.Or(ownNames[lang], lang), "came": came, "on": on, "total": total, "missing": missing, "changed": changed, "done": done})
	}
	add("en", top.config.Defaults.Locale, true, true)
	for _, lang := range slices.Sorted(maps.Keys(shipped)) {
		if lang != "en" {
			add(lang, top.localeOf(lang), true, true)
		}
	}
	for _, lang := range slices.Sorted(maps.Keys(own.added)) {
		if shipped[lang] == nil {
			add(lang, own.added[lang].locale, false, own.added[lang].on)
		}
	}
	return out
}
func (s *wordSet) orEmpty() map[string]ownText {
	if s == nil {
		return nil
	}
	return s.words
}

// localeOf is the first region with a language.
func (a *Engine) localeOf(lang string) string {
	for _, locale := range slices.Sorted(maps.Keys(a.config.Regions)) {
		if a.config.Regions[locale].Language == lang {
			return locale
		}
	}
	return ""
}

// languageTexts describes everything that the page with languages shows. The
// address says which language, which part and which words.
func (v *view) languageTexts() Row {
	a := v.a
	if a.policy != nil || a.main().ownTexts() == nil {
		return nil
	}
	if a.follower() || a.main().follower() {
		return Row{"first": *a.main().first.name.Load()}
	}
	out := Row{"first": "", "languages": a.languageRows()}
	known := map[string]bool{}
	for _, x := range out["languages"].([]Row) {
		known[x["language"].(string)] = true
	}
	more := []Row{}
	for _, locale := range slices.Sorted(maps.Keys(a.config.Regions)) {
		if lang := a.config.Regions[locale].Language; !known[lang] {
			known[lang] = true
			more = append(more, Row{"locale": locale, "name": cmp.Or(ownNames[lang], lang)})
		}
	}
	slices.SortFunc(more, func(x, y Row) int { return strings.Compare(x["name"].(string), y["name"].(string)) })
	out["more"] = more
	lang := v.args.Get("in")
	i := slices.IndexFunc(out["languages"].([]Row), func(x Row) bool { return x["language"] == lang })
	if i < 0 {
		return out
	}
	part, q := v.args.Get("show"), strings.TrimSpace(v.args.Get("q"))
	if !slices.Contains(textParts, part) || lang == "en" && part == "missing" {
		part = "all"
	}
	out["open"], out["show"], out["q"] = out["languages"].([]Row)[i], part, q
	counts := Row{}
	var rows []textRow
	for _, x := range a.textRows(lang) {
		for _, p := range textParts {
			if x.shows(p) {
				n, _ := counts[p].(int)
				counts[p] = n + 1
			}
		}
		if x.shows(part) && x.has(q) {
			rows = append(rows, x)
		}
	}
	out["counts"], out["found"] = counts, len(rows)
	pages := max(1, (len(rows)+textsOnPage-1)/textsOnPage)
	at, _ := strconv.Atoi(v.args.Get("page"))
	at = min(max(at, 1), pages)
	list := []Row{}
	for _, x := range rows[min(len(rows), (at-1)*textsOnPage):min(len(rows), at*textsOnPage)] {
		where := ""
		switch {
		case a.resource(x.Where) != nil:
			where = a.labelOf(x.Where)
		case x.Where != "":
			where = a.say(x.Where)
		}
		list = append(list, Row{"key": x.Key, "text": x.Text, "use": a.say(x.Use), "where": where, "came": x.Came, "own": x.Own, "now": x.now(), "long": len(x.Text) > 90 || len(x.now()) > 90, "gaps": len(gapsOf(x.Text)) > 0})
	}
	link := func(n int) string {
		q := url.Values{}
		for _, key := range []string{"in", "show", "q"} {
			if s := v.args.Get(key); s != "" {
				q.Set(key, s)
			}
		}
		if n > 1 {
			q.Set("page", strconv.Itoa(n))
		}
		return "?" + q.Encode()
	}
	out["rows"], out["page"], out["pages"], out["here"] = list, at, pages, link(at)
	if at > 1 {
		out["back"] = link(at - 1)
	}
	if at < pages {
		out["next"] = link(at + 1)
	}
	return out
}

// has tells whether somebody who searches finds the text.
func (x textRow) has(q string) bool {
	if q == "" {
		return true
	}
	q = strings.ToLower(q)
	return strings.Contains(strings.ToLower(x.Text), q) || strings.Contains(strings.ToLower(x.now()), q)
}

// tidyWords checks a translation. It goes into pages and scripts, so it holds
// nothing that a page would read as more than words.
func tidyWords(from, to string) (string, error) {
	to = strings.TrimSpace(strings.ReplaceAll(to, "\r\n", "\n"))
	if utf8.RuneCountInString(to) > mostText {
		return "", refuse("A translation has %d characters at most.", mostText)
	}
	if !utf8.ValidString(to) || strings.ContainsFunc(to, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
		return "", refuse("A translation is plain text.")
	}
	if strings.ContainsAny(to, "<>") && !strings.ContainsAny(from, "<>") || strings.Contains(to, "{{") || strings.Contains(to, "}}") {
		return "", refuse("Leave out angle brackets and double braces.")
	}
	// A straight quotation mark ends a text in a page. The curved ones do not.
	for open := true; strings.Contains(to, `"`); open = !open {
		mark := "”"
		if open {
			mark = "“"
		}
		to = strings.Replace(to, `"`, mark, 1)
	}
	if to != "" && !slices.Equal(gapsOf(from), gapsOf(to)) {
		return "", refuse("Keep %s in the translation. The app fills something in there.", strings.Join(gapsOf(from), ", "))
	}
	return to, nil
}

// changeTexts is what the page with languages asks for.
func (a *Engine) changeTexts(in Row) (Row, error) {
	top := a.main()
	c := top.ownTexts()
	if a.policy != nil {
		return nil, forbidden
	}
	if top.follower() {
		return nil, refuse("Every company has the same texts. Change them in %s.", *top.first.name.Load())
	}
	own := top.texts.own.Load()
	full := a.writer()
	added := *full.resource(c.Added)
	lang := argString(in, "language")
	switch argString(in, "op") {
	case "add":
		locale := argString(in, "locale")
		lang = top.config.Regions[locale].Language
		if lang == "" {
			return nil, refuse("Choose one of the languages.")
		}
		if lang == "en" || a.shippedPhrases(lang) != nil || own.added[lang].id > 0 {
			return nil, refuse("%s is there already.", cmp.Or(ownNames[lang], lang))
		}
		s := full.state.clone()
		if _, e := full.applyDocument(&s, added, 0, Row{c.Locale: locale, c.On: false}, false, keptAction); e != nil {
			return nil, e
		}
		return Row{"language": lang}, top.commit(s)
	case "on", "off":
		x := own.added[lang]
		if x.id == 0 {
			return nil, missing
		}
		s := full.state.clone()
		if _, e := full.applyDocument(&s, added, x.id, Row{added.prefix() + "_version": full.state.find(c.Added, x.id)["version"], c.On: argString(in, "op") == "on"}, false, keptAction); e != nil {
			return nil, e
		}
		return Row{"language": lang, "on": argString(in, "op") == "on"}, top.commit(s)
	case "save":
		text, words := argString(in, "text"), argString(in, "words")
		if !a.writesIn(lang) {
			return nil, missing
		}
		n, faults, e := a.keepTexts(lang, []givenText{{0, text, words}})
		if e == nil && len(faults) > 0 {
			e = faults[0].wrong
		}
		if e != nil {
			return nil, e
		}
		return Row{"language": lang, "saved": n}, nil
	}
	return nil, fmt.Errorf("expected add, on, off or save")
}

// writesIn tells whether the page has a language.
func (a *Engine) writesIn(lang string) bool {
	own := a.adminTexts()
	return lang == "en" || own != nil && own.added[lang].id > 0 || a.shippedPhrases(lang) != nil
}

type givenText struct {
	line     int
	text, to string
}
type textFault struct {
	givenText
	wrong error
}

// unknownText is a line for a text that the application does not have.
var unknownText = errors.New("the app does not have this text")

// keepTexts saves translations. Empty words bring back those that came with the
// application. What is wrong stays out, and the rest goes in.
func (a *Engine) keepTexts(lang string, list []givenText) (saved int, faults []textFault, e error) {
	top, full := a.main(), a.writer()
	c := top.ownTexts()
	r := *full.resource(c.Resource)
	version, words := r.prefix()+"_version", r.field(c.Words).Key
	known := map[string]textRow{}
	for _, x := range a.textRows(lang) {
		known[x.Key] = x
	}
	ids := map[string]ownText{}
	if set := top.texts.own.Load().texts[lang]; set != nil {
		ids = maps.Clone(set.ids)
	}
	s := full.state.clone()
	for _, x := range list {
		row, ok := known[x.text]
		if !ok {
			// Somebody can add the use of a text: "Return (action)".
			if plain := withoutUse(x.text); plain != x.text && !strings.HasSuffix(x.text, ownWord) {
				if row, ok = known[plain]; ok {
					row.Key, row.Came, row.Own = x.text, "", ""
				}
			}
		}
		if !ok {
			faults = append(faults, textFault{x, unknownText})
			continue
		}
		to, wrong := tidyWords(row.Text, x.to)
		if wrong != nil {
			faults = append(faults, textFault{x, wrong})
			continue
		}
		if to == row.Came || lang == "en" && to == row.Text {
			to = ""
		}
		was := ids[row.Key]
		if was.text == to {
			continue
		}
		in := Row{c.Words: to}
		if was.id > 0 {
			in[version] = s.find(c.Resource, was.id)["version"]
		} else {
			in[c.Language], in[c.Text] = lang, row.Key
		}
		y, e := full.applyDocument(&s, r, was.id, in, false, keptAction)
		if e != nil {
			return 0, nil, e
		}
		ids[row.Key] = ownText{num(y["id"]), argString(y, words)}
		saved++
	}
	if saved > 0 {
		e = top.commit(s)
	}
	return saved, faults, e
}

// readTexts reads a file with translations: the one that this page gives, as a
// spreadsheet or as JSON.
func readTexts(raw []byte) ([]givenText, error) {
	text := strings.TrimPrefix(string(raw), "\ufeff")
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, refuse("This is not a text file. Save it as CSV with UTF-8 first.")
	}
	var out []givenText
	if strings.HasPrefix(strings.TrimSpace(text), "{") {
		var all map[string]string
		if json.Unmarshal([]byte(text), &all) != nil {
			return nil, refuse("This is no list of texts.")
		}
		for _, from := range slices.Sorted(maps.Keys(all)) {
			out = append(out, givenText{0, from, all[from]})
		}
	} else {
		for _, comma := range []rune{',', ';', '\t'} {
			in := csv.NewReader(strings.NewReader(text))
			in.Comma, in.LazyQuotes, in.FieldsPerRecord = comma, true, -1
			head, e := in.Read()
			if e != nil {
				continue
			}
			column := func(name string) int {
				return slices.IndexFunc(head, func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), name) })
			}
			from, to := column(englishHeading), column(wordsHeading)
			if from < 0 || to < 0 {
				continue
			}
			for {
				row, e := in.Read()
				if e == io.EOF {
					break
				}
				if e != nil {
					return nil, refuse("This file cannot be read. Save it as CSV once more.")
				}
				at, _ := in.FieldPos(0)
				if from < len(row) && to < len(row) {
					out = append(out, givenText{at, unsheet(row[from]), unsheet(row[to])})
				}
			}
			break
		}
		if out == nil {
			return nil, refuse("The first line needs the columns English and Translation.")
		}
	}
	// An empty cell is a text that nobody translated yet.
	out = slices.DeleteFunc(out, func(x givenText) bool { return strings.TrimSpace(x.to) == "" || x.text == "" })
	if len(out) > mostTextLines {
		return nil, refuse("A file has %d texts at most.", mostTextLines)
	}
	return out, nil
}

// unsheet takes away the mark that keeps a spreadsheet from working out a text.
func unsheet(s string) string {
	if one, ok := strings.CutPrefix(s, "'"); ok && signed.MatchString(one) {
		return one
	}
	return s
}

// importTexts takes a file with translations in.
func (a *Engine) importTexts(lang string, raw []byte) (Row, error) {
	if a.policy != nil {
		return nil, forbidden
	}
	if a.main().follower() {
		return nil, refuse("Every company has the same texts. Change them in %s.", *a.main().first.name.Load())
	}
	if !a.writesIn(lang) {
		return nil, missing
	}
	list, e := readTexts(raw)
	if e != nil {
		return nil, e
	}
	saved, faults, e := a.keepTexts(lang, list)
	if e != nil {
		return nil, e
	}
	gone, wrong := 0, []Row{}
	for _, x := range faults {
		if x.wrong == unknownText {
			gone++
		} else if len(wrong) < mostFaults {
			wrong = append(wrong, Row{"line": x.line, "text": x.text, "reason": a.words().message(x.wrong.Error())})
		}
	}
	return Row{"language": lang, "read": len(list), "saved": saved, "same": len(list) - saved - len(faults), "gone": gone, "refused": len(faults) - gone, "wrong": wrong}, nil
}

// textsHTTP serves the languages: GET lists them, POST changes one, and a file
// goes out and comes in at /api/translations/file.
func (a *Engine) textsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if a.main().ownTexts() == nil {
		return false
	}
	switch r.URL.Path {
	case "/api/translations":
		a.answerOwn(w, r, editor, func() any { return a.newView(r).languageTexts() }, a.changeTexts)
	case "/api/translations/file":
		if !editor || a.policy != nil {
			result(w, nil, forbidden)
			return true
		}
		if r.Method == "POST" {
			if e := r.ParseMultipartForm(1 << 20); e != nil {
				result(w, nil, refuse("Choose a file of 8 MB at most."))
				return true
			}
			defer r.MultipartForm.RemoveAll()
			file, _, e := r.FormFile("file")
			if e != nil {
				result(w, nil, refuse("Choose a file."))
				return true
			}
			defer file.Close()
			raw, e := io.ReadAll(io.LimitReader(file, mostTextFile))
			var out Row
			if e == nil {
				out, e = a.importTexts(r.FormValue("language"), raw)
			}
			result(w, out, e)
			return true
		}
		if r.Method != "GET" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return true
		}
		a.exportTexts(w, r.URL.Query())
	default:
		return false
	}
	return true
}

func (a *Engine) exportTexts(w http.ResponseWriter, q url.Values) {
	lang, part := q.Get("language"), q.Get("show")
	if a.main().follower() || !a.writesIn(lang) {
		result(w, nil, missing)
		return
	}
	rows := slices.DeleteFunc(a.textRows(lang), func(x textRow) bool { return !x.shows(part) })
	w.Header().Set("Cache-Control", "no-store")
	name := "texts-" + lang
	if q.Get("format") == "json" {
		// The same as a file in the languages folder of an application, so that
		// corrections can go into its next version.
		all := map[string]string{}
		for _, x := range rows {
			if to := x.now(); to != "" || part == "missing" {
				all[x.Key] = to
			}
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.json"`, name))
		w.Write(languageFile(all))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, name))
	fmt.Fprint(w, "\ufeff")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	out.Write([]string{englishHeading, wordsHeading, "Where"})
	for _, x := range rows {
		where := x.Where
		if a.resource(where) != nil {
			where = a.labelOf(where)
		}
		out.Write([]string{sheetText(x.Key), sheetText(x.now()), sheetText(where)})
	}
	out.Flush()
}

// shippedLanguages are the languages in the files, without what was changed here.
func (a *Engine) shippedLanguages() map[string]*phrases {
	a.shippedPhrases("nl")
	c := &languageFiles
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.known[a.opt.Dir]; f != nil {
		return f.files
	}
	return nil
}

// placeOf names the page or component that a file belongs to.
func placeOf(dir, path string) string {
	rel, _ := filepath.Rel(dir, path)
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) > 1 && parts[0] == "pages" {
		return strings.TrimSuffix(parts[1], ".html")
	}
	return ""
}
