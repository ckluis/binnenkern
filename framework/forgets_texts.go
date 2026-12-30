package binnenkern

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What a record says about a person is also written down elsewhere: in the
// documents and on the canvases that belong to it, and by name in others. The
// first lose everything. In the others, the name makes place for a mark.

// alias is a name or an address of a person that is forgotten.
type alias struct {
	pattern *regexp.Regexp
	// rare is the longest word of it, by which PostgreSQL finds the texts.
	rare string
}

// aliases lists how texts call the person of a record. A name of one word says
// too little to look for, and a name that somebody else has as well stays.
func (a *Engine) aliases(s *State, route string, ids []int, g *Forgets) (out []alias) {
	r := a.resource(route)
	for _, f := range a.physical(*r).Fields {
		if f.Type != "string" || len(f.Enum) > 0 || !slices.Contains(g.Fields, f.Name) && !f.protected() {
			continue
		}
		for _, id := range ids {
			value := strings.TrimSpace(argString(s.find(route, id), f.Key))
			words := strings.Fields(value)
			address := len(words) == 1 && strings.Count(value, "@") == 1 && len(value) > 5
			digits := strings.IndexFunc(value, unicode.IsLetter) < 0 && len(strings.Map(func(r rune) rune {
				if unicode.IsDigit(r) {
					return r
				}
				return -1
			}, value)) >= 7
			if !address && !digits && (f.Key != "name" || len(words) < 2) || a.otherwise(s, route, f.Key, value, ids, g) {
				continue
			}
			quoted, rare := []string{}, ""
			for _, word := range words {
				if quoted = append(quoted, regexp.QuoteMeta(word)); len(word) > len(rare) {
					rare = word
				}
			}
			out = append(out, alias{regexp.MustCompile(`(?i)` + strings.Join(quoted, `[\s\x{a0}\x{2028}|]+`)), rare})
		}
	}
	return out
}

// otherwise tells whether somebody else, who is not forgotten, has the same
// name or address.
func (a *Engine) otherwise(s *State, route, key, value string, ids []int, g *Forgets) bool {
	if slices.ContainsFunc(s.where(route, key, value), func(x Row) bool { return !slices.Contains(ids, num(x["id"])) }) {
		return true
	}
	if key != "name" {
		return false
	}
	return slices.ContainsFunc(append([]string{a.config.IdentityResource}, g.Unless...), func(other string) bool {
		return other != "" && len(s.where(other, key, value)) > 0
	})
}

// nameless takes the names out of a text. A longer word that has one in it is
// another word.
func nameless(text string, names []alias) string {
	if g := readGrid(text); g != nil {
		for _, row := range g.rows {
			for i, cell := range strings.Split(nameless(strings.Join(g.line(row), "\t"), names), "\t") {
				g.cells[[2]string{row, g.cols[i]}] = cell
			}
		}
		return g.String()
	}
	for _, name := range names {
		var b strings.Builder
		at := 0
		for _, m := range name.pattern.FindAllStringIndex(text, -1) {
			before, _ := utf8.DecodeLastRuneInString(text[:m[0]])
			after, _ := utf8.DecodeRuneInString(text[m[1]:])
			if wordy(before) || wordy(after) {
				continue
			}
			// A name over two cells of a table leaves both cells.
			b.WriteString(text[at:m[0]] + removedText + strings.Repeat("\t", strings.Count(text[m[0]:m[1]], "\t")))
			at = m[1]
		}
		text = b.String() + text[at:]
	}
	return text
}
func wordy(r rune) bool { return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

// papers are the lists with a text or a canvas, each with the fields that
// repeat what is in it.
func (a *Engine) papers() map[string][]string {
	out := map[string][]string{}
	if w := a.config.Writing; w != nil {
		for route, on := range w.On {
			out[route] = nil
			if on.Excerpt != "" {
				out[route] = []string{on.Excerpt}
			}
		}
	}
	if c := a.config.Canvas; c != nil {
		for route := range c.On {
			out[route] = slices.Clone(out[route])
		}
	}
	for route := range out {
		for _, f := range a.resource(route).Fields {
			if f.Key == "name" && f.Type == "string" && f.Formula == "" {
				out[route] = append(out[route], f.Name)
			}
		}
	}
	return out
}

// erasePapers empties the documents and canvases that belong to a record.
func (a *Engine) erasePapers(s *State, about string) (out []erased) {
	papers := a.papers()
	for _, route := range slices.Sorted(maps.Keys(papers)) {
		tied := a.tiedTo(route)
		if tied == nil {
			continue
		}
		for _, x := range slices.Clone(s.where(route, tied.Key, about)) {
			id := num(x["id"])
			own := joinRecord(route, id)
			drop := func(r *Resource, key string, texts ...string) {
				for _, y := range slices.Clone(s.where(r.Route, key, own)) {
					out = append(out, erased{resource: r.Route, id: num(y["id"]), fields: texts})
					a.hush(s, r.Route, num(y["id"]))
					s.remove(r.Route, num(y["id"]))
				}
			}
			if d := a.scribe(); d != nil {
				drop(d.blocks, d.about, d.Blocks.Text)
				if d.editions != nil {
					if live := a.resource(route).field(d.On[route].Live); live != nil {
						delete(s.edit(route, id), live.Key)
					}
					drop(d.editions, d.editions.field(d.Editions.About).Key, d.Editions.Text, d.Editions.Name)
				}
			}
			if d := a.easel(); d != nil {
				drop(d.r, d.about, d.Pieces.Text)
			}
			out = append(out, a.eraseOne(s, route, id, papers[route]))
		}
	}
	return out
}

// eraseAsked removes what people asked an assistant about a record.
func (a *Engine) eraseAsked(s *State, about string) (out []erased) {
	d := a.clerk()
	if d == nil || d.about == "" {
		return nil
	}
	drop := func(r *Resource, id int, texts ...string) {
		out = append(out, erased{resource: r.Route, id: id, fields: texts})
		a.hush(s, r.Route, id)
		s.remove(r.Route, id)
	}
	for _, x := range slices.Clone(s.where(d.chats.Route, d.about, about)) {
		id := num(x["id"])
		a.main().thinking.end(id)
		for _, y := range d.of(s, id) {
			drop(d.turns, num(y["id"]), d.Turns.Text, d.Turns.Data)
		}
		drop(d.chats, id, d.Chats.Title)
	}
	return out
}

// namelessIn takes the names out of every text in a value.
func namelessIn(x any, names []alias) (any, bool) {
	changed := false
	switch y := x.(type) {
	case string:
		text := nameless(y, names)
		return text, text != y
	case []any:
		for i := range y {
			one, other := namelessIn(y[i], names)
			y[i], changed = one, changed || other
		}
	case map[string]any:
		for k := range y {
			one, other := namelessIn(y[k], names)
			y[k], changed = one, changed || other
		}
	}
	return x, changed
}

// eraseNames takes the names out of all documents, canvases, messages and
// conversations with an assistant, and out of the history.
func (a *Engine) eraseNames(s *State, names []alias) (out []erased) {
	if len(names) == 0 {
		return nil
	}
	rare := &vocabulary{}
	for _, name := range names {
		rare.add(name.rare, 1)
	}
	now := a.now().Format(time.RFC3339Nano)
	// clean changes the fields of the records that have a name in them.
	clean := func(r *Resource, wrote string, change func(string) string, fields ...string) {
		done := map[int][]string{}
		for _, name := range fields {
			f := a.physical(*r).field(name)
			if f == nil {
				continue
			}
			for _, x := range slices.Clone(a.holding(s, r.Route, *f, rare, len(rare.count) == len(names))) {
				id := num(x["id"])
				was := argString(s.find(r.Route, id), f.Key)
				if text := change(was); text != was {
					y := s.edit(r.Route, id)
					if y[f.Key] = text; done[id] == nil {
						y["version"] = float64(num(y["version"]) + 1)
					}
					if wrote != "" {
						// Whoever has the page open gets it again.
						y[wrote] = now
					}
					done[id] = append(done[id], name)
				}
			}
		}
		for _, id := range slices.Sorted(maps.Keys(done)) {
			out = append(out, erased{resource: r.Route, id: id, fields: done[id]})
		}
	}
	plain := func(text string) string { return nameless(text, names) }
	papers := a.papers()
	for _, route := range slices.Sorted(maps.Keys(papers)) {
		clean(a.resource(route), "", plain, papers[route]...)
	}
	if d := a.scribe(); d != nil {
		clean(d.blocks, d.wrote, plain, d.Blocks.Text)
		if d.editions != nil {
			clean(d.editions, "", plain, d.Editions.Name)
			clean(d.editions, "", func(text string) string {
				var list []leaf
				if json.Unmarshal([]byte(text), &list) != nil {
					return plain(text)
				}
				changed := false
				for i := range list {
					was := list[i].Text
					list[i].Text = plain(was)
					changed = changed || list[i].Text != was
				}
				if !changed {
					return text
				}
				return string(encode(list))
			}, d.Editions.Text)
		}
	}
	if d := a.easel(); d != nil {
		clean(d.r, d.drew, plain, d.Pieces.Text)
	}
	if t := a.talk(); t != nil {
		clean(t.messages, "", plain, t.Messages.Text, t.Messages.Quote, t.Messages.Proposal, t.Messages.Before)
	}
	if d := a.clerk(); d != nil {
		clean(d.chats, "", plain, d.Chats.Title)
		clean(d.turns, "", plain, d.Turns.Text)
		clean(d.turns, "", func(text string) string {
			var data any
			if json.Unmarshal([]byte(text), &data) != nil {
				return plain(text)
			}
			data, changed := namelessIn(data, names)
			if !changed {
				return text
			}
			return string(encode(data))
		}, d.Turns.Data)
	}
	if k := a.filing(); k != nil {
		clean(k.r, "", plain, k.Title)
	}
	out = append(out, a.eraseArranged(s, names)...)
	return append(out, a.hushNames(s, names, papers)...)
}

// arrangedTexts are the fields of what people arranged and kept that can name
// somebody.
func (a *Engine) arrangedTexts() map[string][]string {
	out := map[string][]string{}
	if c := a.config.OwnPages; c != nil {
		out[c.Resource] = []string{c.Body}
	}
	if c := a.config.OwnReports; c != nil {
		out[c.Resource] = []string{c.Name, c.Query}
		if b := c.Boards; b != nil {
			out[b.Resource] = []string{b.Name, b.Tiles}
		}
	}
	if c := a.config.SavedViews; c != nil {
		out[c.Resource] = []string{c.Name, c.Query}
	}
	return out
}

// spelledOut finds words that can have a name in the signs of an address.
var spelledOut = regexp.MustCompile(`[^\s()<>"\[\]]*[+%][^\s()<>"\[\]]*`)

// looseUnescape reads the signs of an address, and leaves what is no such sign.
func looseUnescape(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '+' {
			b.WriteByte(' ')
			continue
		}
		if text[i] == '%' && i+2 < len(text) {
			if n, e := strconv.ParseUint(text[i+1:i+3], 16, 8); e == nil {
				b.WriteByte(byte(n))
				i += 2
				continue
			}
		}
		b.WriteByte(text[i])
	}
	return b.String()
}

// eraseArranged takes the names out of what people arranged and kept: the cards
// on their pages, their dashboards, their reports and their saved lists.
func (a *Engine) eraseArranged(s *State, names []alias) (out []erased) {
	main := a.main()
	inQuery := func(text string) string {
		q, e := url.ParseQuery(text)
		if e != nil {
			return nameless(text, names)
		}
		changed := false
		for _, values := range q {
			for i, was := range values {
				values[i] = nameless(was, names)
				changed = changed || values[i] != was
			}
		}
		if !changed {
			return text
		}
		return strings.TrimPrefix(address("", q), "?")
	}
	// A text can have an address in it with the name in other signs.
	inText := func(text string) string {
		return spelledOut.ReplaceAllStringFunc(nameless(text, names), func(word string) string {
			if page, query, ok := strings.Cut(word, "?"); ok {
				word = page + "?" + inQuery(query)
			}
			plain := looseUnescape(word)
			if now := nameless(plain, names); now != plain {
				return strings.ReplaceAll(now, " ", "+")
			}
			return word
		})
	}
	card := func(c *PageCard) {
		if c != nil {
			c.Name, c.Text, c.Query = inText(c.Name), inText(c.Text), inQuery(c.Query)
		}
	}
	// These lists are short, and a name can be written in signs of an address.
	// So every record is read.
	clean := func(route string, change map[string]func(string) string) {
		r := main.resource(route)
		for _, x := range slices.Clone(s.all(route)) {
			id, done := num(x["id"]), []string{}
			for _, name := range sortedKeys(change) {
				key := r.field(name).Key
				was := argString(x, key)
				text := change[name](was)
				if was == "" || text == was {
					continue
				}
				y := s.edit(route, id)
				if y[key] = text; len(done) == 0 {
					y["version"] = float64(num(y["version"]) + 1)
				}
				done = append(done, name)
			}
			if len(done) > 0 {
				out = append(out, erased{resource: route, id: id, fields: done})
			}
		}
	}
	plain := func(text string) string { return nameless(text, names) }
	if c := main.config.OwnPages; c != nil {
		clean(c.Resource, map[string]func(string) string{c.Body: func(text string) string {
			var p Placed
			if json.Unmarshal([]byte(text), &p) != nil {
				return plain(text)
			}
			was := string(encode(p))
			for _, list := range p.Columns {
				for _, x := range list {
					card(x.Card)
				}
			}
			if now := string(encode(p)); now != was {
				return now
			}
			return text
		}})
	}
	if c := main.config.OwnReports; c != nil {
		clean(c.Resource, map[string]func(string) string{c.Name: plain, c.Query: inQuery})
		if b := c.Boards; b != nil {
			clean(b.Resource, map[string]func(string) string{b.Name: plain, b.Tiles: func(text string) string {
				var tiles []BoardTile
				if json.Unmarshal([]byte(text), &tiles) != nil {
					return plain(text)
				}
				was := string(encode(tiles))
				for i := range tiles {
					t := &tiles[i]
					card(t.Card)
					t.Name, t.Query = plain(t.Name), inQuery(t.Query)
				}
				if now := string(encode(tiles)); now != was {
					return now
				}
				return text
			}})
		}
	}
	if c := main.config.SavedViews; c != nil {
		clean(c.Resource, map[string]func(string) string{c.Name: plain, c.Query: inQuery})
	}
	return out
}

// hushNames clears the entries of the history that have a name in them. The
// record of such an entry can have had the name in an older title.
func (a *Engine) hushNames(s *State, names []alias, papers map[string][]string) (out []erased) {
	seen := map[subject]bool{}
	main, cards := a.main(), map[string]bool{}
	arranged := main.arrangedTexts()
	for route := range arranged {
		cards[main.resource(route).Alias] = true
	}
	// What people arranged can have a name inside an address or in the middle of a
	// long text, of which the history has only the start. Nobody needs the older
	// versions of it, so all of them go and nothing has to be recognized.
	old := func(x Row) bool {
		text := argString(x, "text")
		return cards[argString(x, "kind")] && (x["changes"] != nil || x["merge"] != nil || text != removedText && text != expiredText)
	}
	has := func(x Row) bool {
		text := argString(x, "text")
		if x["changes"] != nil {
			raw, _ := json.Marshal(x["changes"])
			text += "\n" + string(raw)
		}
		if x["merge"] != nil {
			// A record that could come back keeps nothing of somebody either.
			text += "\n" + string(encode(x["merge"]))
		}
		if nameless(text, names) == text {
			return false
		}
		seen[subject{argString(x, "kind"), num(x["id"])}] = true
		return true
	}
	for i, x := range s.Events {
		if old(x) || has(x) {
			s.retext(i, removedText)
		}
	}
	for _, name := range names {
		like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(name.rare) + "%"
		for _, x := range a.main().pastEvents(s, "(body->>'text' ILIKE $1 OR body->>'changes' ILIKE $1 OR body->>'merge' ILIKE $1)", like) {
			if has(x.body) {
				s.retell(x, removedText)
			}
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(cards)) {
		for _, x := range main.pastEvents(s, "body->>'kind'=$1 AND (body->'changes' IS NOT NULL OR body->'merge' IS NOT NULL OR body->>'text' NOT IN ($2,$3))", kind, removedText, expiredText) {
			if old(x.body) {
				s.retell(x, removedText)
			}
		}
	}
	for _, route := range slices.Sorted(maps.Keys(arranged)) {
		out = append(out, erased{resource: route, id: 0, fields: arranged[route]})
	}
	for i := range main.model {
		r := &main.model[i]
		var ids []int
		for at := range seen {
			if at.alias == r.Alias {
				ids = append(ids, at.id)
			}
		}
		slices.Sort(ids)
		for _, id := range ids {
			out = append(out, erased{resource: r.Route, id: id, fields: append([]string{}, papers[r.Route]...)})
		}
	}
	return out
}

// checkUnless looks at the lists whose people keep their name.
func (a *Engine) checkUnless(name string, g *Forgets) error {
	for _, route := range g.Unless {
		r := a.resource(route)
		if r == nil || !slices.ContainsFunc(r.Fields, func(f Field) bool { return f.Key == "name" && f.Type == "string" }) {
			return fmt.Errorf("the action %s needs a list of people with a name instead of %q", name, route)
		}
	}
	return nil
}
