package binnenkern

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Writing gives the records of a list a text that several people write in at
// the same time, such as a document or an article. The text is a row of
// paragraphs, each an ordinary record of its own, so one word more saves one
// small record. Only this file reads and writes them for a role.
//
// The right to read or change a text is the right to do so with its record.
type Writing struct {
	// On names the lists with a text.
	On       map[string]WrittenFields
	Blocks   BlockFields
	Editions *EditionFields `json:"Editions,omitempty"`
}

// WrittenFields keep on the record who changed the text and when, and how it
// starts. Live is the edition that readers get while the text itself goes on.
type WrittenFields struct {
	At      string `json:"At,omitempty"`
	By      string `json:"By,omitempty"`
	Excerpt string `json:"Excerpt,omitempty"`
	Live    string `json:"Live,omitempty"`
	// Copy links a new record to the one whose text it starts with, such as a
	// template.
	Copy string `json:"Copy,omitempty"`
	// Fill gives words between braces in a template a value when a text starts
	// from it. Each word has paths, and the first with a value counts.
	Fill map[string][]string `json:"Fill,omitempty"`
}

// BlockFields describe a paragraph. Key is given by the page that made it, so a
// paragraph that is sent twice is still one. Kind chooses how it looks.
type BlockFields struct {
	Resource, About, Key, Kind, Text, Depth, Checked, Place, Author, At string
}

// EditionFields keep the text as it was: before somebody went on with it, or
// when somebody gave it a name.
type EditionFields struct {
	Resource, About, Name, Author, At, Text string
}

//go:embed merge.js
var mergeJS string

//go:embed texts.js
var textsJS string

//go:embed tables.js
var tablesJS string

const (
	mostBlocks     = 5000
	mostWriteSteps = 1000
	mostBlockText  = 10000
	mostDepth      = 5
	pauseOfText    = 10 * time.Minute // an edition is kept when somebody goes on after this
	overlap        = time.Minute      // servers do not have exactly the same time
	roomBetween    = 1e-6
)

// The kinds of paragraphs that the editor knows. An application lists the ones
// it wants in the choices of Kind. The first is the usual one.
var blockKinds = []string{"text", "h1", "h2", "h3", "bullet", "number", "check", "quote", "code", "line", "file", "table"}

func (w *Writing) resources() []string {
	if w == nil {
		return nil
	}
	out := []string{w.Blocks.Resource}
	if w.Editions != nil {
		out = append(out, w.Editions.Resource)
	}
	return out
}

func (a *Engine) checkWriting() error {
	w := a.config.Writing
	if w == nil {
		return nil
	}
	people, b := a.config.IdentityResource, w.Blocks
	if people == "" || len(w.On) == 0 {
		return fmt.Errorf("writing needs people and a list with texts")
	}
	if e := a.checkKept("texts", b.Resource, []wantedField{{b.About, "string", "", true, false, ""}, {b.Key, "string", "", false, false, ""}, {b.Kind, "string", "", false, false, ""}, {b.Text, "string", "", false, true, "text"},
		{b.Depth, "integer", "", false, false, ""}, {b.Checked, "boolean", "", false, false, ""}, {b.Place, "number", "", false, false, ""}, {b.Author, "integer", people, false, false, ""}, {b.At, "string", "", false, false, ""}}); e != nil {
		return e
	}
	kinds := a.resource(b.Resource).field(b.Kind).Enum
	if len(kinds) == 0 || kinds[0] != blockKinds[0] || slices.ContainsFunc(kinds, func(k string) bool { return !slices.Contains(blockKinds, k) }) {
		return fmt.Errorf("%s needs kinds of paragraphs, first text and then others of %s", b.Kind, strings.Join(blockKinds[1:], ", "))
	}
	if x := w.Editions; x != nil {
		if e := a.checkKept("texts", x.Resource, []wantedField{{x.About, "string", "", true, false, ""}, {x.Name, "string", "", false, true, ""}, {x.Author, "integer", people, false, false, ""}, {x.At, "string", "", false, false, ""}, {x.Text, "string", "", false, false, "text"}}); e != nil {
			return e
		}
	}
	for route, on := range w.On {
		y := a.resource(route)
		if y == nil || a.isLine(route) || slices.Contains(w.resources(), route) {
			return fmt.Errorf("invalid list %q for writing", route)
		}
		for name, x := range map[string][2]string{on.At: {"string"}, on.By: {"integer", people}, on.Excerpt: {"string"}, on.Live: {"integer"}, on.Copy: {"integer", route}} {
			if name == "" {
				continue
			}
			if f := y.field(name); f == nil || f.Type != x[0] || f.Ref != x[1] || !f.Optional {
				return fmt.Errorf("invalid field %q for writing", name)
			}
		}
		if e := a.checkFill(route, on); e != nil {
			return e
		}
		if on.Live != "" && w.Editions == nil {
			return fmt.Errorf("%s has a live edition, which needs Editions", route)
		}
	}
	return nil
}

// scribe gives the parts of the configuration their keys in stored records.
type scribe struct {
	*Writing
	full                                                         *Engine
	blocks, editions                                             *Resource
	about, key, kind, text, depth, checked, place, author, wrote string
}

func (a *Engine) scribe() *scribe {
	w := a.config.Writing
	if w == nil {
		return nil
	}
	full := a.writer()
	d := &scribe{Writing: w, full: full, blocks: full.resource(w.Blocks.Resource)}
	k := func(name string) string { return d.blocks.field(name).Key }
	b := w.Blocks
	d.about, d.key, d.kind, d.text, d.depth = k(b.About), k(b.Key), k(b.Kind), k(b.Text), k(b.Depth)
	d.checked, d.place, d.author, d.wrote = k(b.Checked), k(b.Place), k(b.Author), k(b.At)
	if w.Editions != nil {
		d.editions = full.resource(w.Editions.Resource)
	}
	return d
}

// of lists the paragraphs of a record in their order.
func (d *scribe) of(s *State, about string) []Row {
	out := slices.Clone(s.where(d.blocks.Route, d.about, about))
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(cmp.Compare(toFloat(x[d.place]), toFloat(y[d.place])), cmp.Compare(num(x["id"]), num(y["id"])))
	})
	return out
}

func toFloat(v any) float64 { n, _ := v.(float64); return n }

// hasText tells whether a record has a text the caller can read.
func (a *Engine) hasText(route string, id int) bool {
	if a.config.Writing == nil {
		return false
	}
	_, ok := a.config.Writing.On[route]
	return ok && a.reads(route, id) && !a.shut(route, id, a.actor.User)
}

// drafts tells whether readers of a list get a published text. What is said
// about the draft is then for those who write it.
func (a *Engine) drafts(route string) bool {
	return a.config.Writing != nil && a.config.Writing.On[route].Live != ""
}

// writes tells whether the caller may change the text of a record.
func (a *Engine) writes(route string, id int) bool {
	return a.actor.User > 0 && a.hasText(route, id) && (&view{a: a}).editable(route, id)
}

var blockKey = regexp.MustCompile(`^[a-z0-9]{6,20}$`)

// writeStep is one change to a text. Was is the paragraph as the page knew it. What
// others wrote since then stays next to what the caller wrote.
type writeStep struct {
	Key     string  `json:"key"`
	Do      string  `json:"do"`
	Was     string  `json:"was"`
	Text    *string `json:"text"`
	Kind    *string `json:"kind"`
	Depth   *int    `json:"depth"`
	Checked *bool   `json:"checked"`
	After   *string `json:"after"`
}
type writeRequest struct {
	About string      `json:"about"`
	Since string      `json:"since"`
	Do    string      `json:"do"`
	Name  string      `json:"name"`
	ID    int         `json:"id"`
	Key   string      `json:"key"`
	Steps []writeStep `json:"steps"`
}

// put saves some paragraphs of the caller.
func (d *scribe) put(a *Engine, s *State, about string, steps []writeStep) error {
	if len(steps) > mostWriteSteps {
		return fmt.Errorf("send up to %d changes at once", mostWriteSteps)
	}
	b, now := d.Blocks, a.now().Format(time.RFC3339Nano)
	list := d.of(s, about)
	at := func(key string) int {
		return slices.IndexFunc(list, func(x Row) bool { return x[d.key] == key })
	}
	limit := cmp.Or(d.blocks.field(b.Text).Limit, mostBlockText)
	kinds := d.blocks.field(b.Kind).Enum
	save := func(id int, in Row) (Row, error) {
		in[b.Author], in[b.At] = float64(a.actor.User), now
		if id > 0 {
			in[d.blocks.prefix()+"_version"] = s.find(d.blocks.Route, id)["version"]
		}
		return d.full.applyDocument(s, *d.blocks, id, in, true, keptAction)
	}
	// between finds a place after a paragraph. When the numbers are used up, all
	// paragraphs get new ones.
	between := func(i int) (float64, error) {
		for {
			before, after := 0.0, 0.0
			if i >= 0 {
				before = toFloat(list[i][d.place])
			}
			if i+1 >= len(list) {
				return math.Floor(before) + 1, nil
			}
			if after = toFloat(list[i+1][d.place]); after-before > roomBetween {
				return before + (after-before)/2, nil
			}
			for j, x := range list {
				y, e := d.full.applyDocument(s, *d.blocks, num(x["id"]), Row{b.Place: float64(j + 1), d.blocks.prefix() + "_version": x["version"]}, true, keptAction)
				if e != nil {
					return 0, e
				}
				list[j] = y
			}
		}
	}
	for _, x := range steps {
		if !blockKey.MatchString(x.Key) {
			return fmt.Errorf("invalid paragraph")
		}
		if x.Text != nil && utf8.RuneCountInString(*x.Text) > limit {
			return fmt.Errorf("a paragraph has up to %d characters", limit)
		}
		if x.Kind != nil && !slices.Contains(kinds, *x.Kind) {
			return fmt.Errorf("unknown kind of paragraph")
		}
		i := at(x.Key)
		if x.Do == "remove" {
			// Somebody else may have gone on writing in it. Then it stays.
			if i < 0 || argString(list[i], d.text) != x.Was {
				continue
			}
			s.remove(d.blocks.Route, num(list[i]["id"]))
			list = slices.Delete(list, i, i+1)
			continue
		}
		if x.Do != "" && x.Do != "put" {
			return fmt.Errorf("choose put or remove")
		}
		in, id := Row{}, 0
		var old Row
		if i >= 0 {
			old, id = list[i], num(list[i]["id"])
		} else {
			if len(list) >= mostBlocks {
				return fmt.Errorf("a text has up to %d paragraphs", mostBlocks)
			}
			if x.Was != "" && (x.Text == nil || *x.Text == x.Was) {
				continue // somebody took it away, and nothing was added
			}
			in = Row{b.About: about, b.Key: x.Key, b.Kind: kinds[0], b.Text: nil, b.Depth: 0.0, b.Checked: false}
		}
		kind := argString(old, d.kind)
		if x.Kind != nil {
			kind = *x.Kind
		}
		if old != nil && old[d.kind] == "table" && kind != "table" && x.Was != argString(old, d.text) {
			continue // somebody still works in the table that would be gone
		}
		if kind == "table" && x.Text == nil && (old == nil || old[d.kind] != "table") {
			return fmt.Errorf("a table needs a row. Send it as Markdown, with | between the cells")
		}
		if x.Text != nil {
			text := cleaned(*x.Text)
			if kind == "table" {
				var e error
				if text, x.Was, e = tabled(text, x.Was, argString(old, d.text)); e != nil {
					return e
				}
			}
			if old != nil && (old[d.kind] != "table" || kind == "table") {
				text = mergedAs(kind, x.Was, argString(old, d.text), text)
				if runes := []rune(text); len(runes) > limit {
					return fmt.Errorf("a paragraph has up to %d characters", limit)
				}
			}
			if kind == "table" {
				if e := readGrid(text).fits(limit); e != nil {
					return e
				}
			}
			if old == nil || text != argString(old, d.text) {
				in[b.Text] = orNil(text)
			}
		}
		if x.Kind != nil && (old == nil || old[d.kind] != *x.Kind) {
			in[b.Kind] = *x.Kind
		}
		if x.Depth != nil && (old == nil || num(old[d.depth]) != *x.Depth) {
			in[b.Depth] = float64(min(max(*x.Depth, 0), mostDepth))
		}
		if x.Checked != nil && (old == nil || old[d.checked] != *x.Checked) {
			in[b.Checked] = *x.Checked
		}
		if old == nil || x.After != nil {
			// It stands after the one it names, or at the end when that is gone.
			after := len(list) - 1
			if x.After != nil {
				if after = at(*x.After); after < 0 && *x.After != "" {
					after = len(list) - 1
				}
			}
			if old != nil {
				if after == i || after == i-1 {
					after = -2
				} else {
					list = slices.Delete(list, i, i+1)
					if after > i {
						after--
					}
				}
			}
			if after > -2 {
				place, e := between(after)
				if e != nil {
					return e
				}
				in[b.Place], i = place, after+1
				list = slices.Insert(list, i, Row(nil))
			}
		}
		if len(in) == 0 {
			continue
		}
		y, e := save(id, in)
		if e != nil {
			return e
		}
		list[i] = y
	}
	return nil
}

// cleaned leaves out what a text cannot hold.
func cleaned(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || r == 0xfeff || r == 0x200b {
			return -1
		}
		return r
	}, strings.ToValidUTF8(strings.ReplaceAll(text, "\r\n", "\n"), ""))
}

// leaf is a paragraph in an edition.
type leaf struct {
	Key     string `json:"k"`
	Kind    string `json:"t"`
	Text    string `json:"x"`
	Depth   int    `json:"d,omitempty"`
	Checked bool   `json:"c,omitempty"`
}

// inLeaves changes the text of each paragraph in an edition and nothing else, so
// that a key is never taken for a telephone number and the list stays whole.
func inLeaves(v string, change func(string) string) string {
	var list []leaf
	if json.Unmarshal([]byte(v), &list) != nil {
		return change(v)
	}
	changed := false
	for i, x := range list {
		list[i].Text = change(x.Text)
		changed = changed || list[i].Text != x.Text
	}
	if !changed {
		return v
	}
	return string(encode(list))
}

func (d *scribe) leaves(rows []Row) []leaf {
	out := make([]leaf, 0, len(rows))
	for _, x := range rows {
		out = append(out, leaf{argString(x, d.key), argString(x, d.kind), argString(x, d.text), num(x[d.depth]), x[d.checked] == true})
	}
	return out
}

// keepEdition saves the text as it is now, unless the last edition is the same
// and has a name already or needs none.
func (d *scribe) keepEdition(a *Engine, s *State, about, name string) (int, error) {
	x := d.Editions
	if x == nil {
		return 0, nil
	}
	rows := d.of(s, about)
	if len(rows) == 0 && name == "" {
		return 0, nil
	}
	text := string(encode(d.leaves(rows)))
	k := func(name string) string { return d.editions.field(name).Key }
	if old := s.where(d.editions.Route, k(x.About), about); len(old) > 0 {
		last := old[len(old)-1]
		if last[k(x.Text)] == text && (name == "" || last[k(x.Name)] == name) {
			return num(last["id"]), nil
		}
	}
	// It is the work of whoever wrote last, at the time they stopped.
	author, at := float64(a.actor.User), a.now().Format(time.RFC3339Nano)
	if name == "" {
		for i, y := range rows {
			if when := argString(y, d.wrote); i == 0 || when > at {
				author, at = float64(num(y[d.author])), when
			}
		}
	}
	in := Row{x.About: about, x.Author: author, x.At: at, x.Text: text}
	if name != "" {
		in[x.Name] = name
	}
	y, e := d.full.applyDocument(s, *d.editions, 0, in, true, keptAction)
	if e != nil {
		return 0, e
	}
	return num(y["id"]), nil
}

// edition reads an older text of a record.
func (d *scribe) edition(s *State, about string, id int) (Row, []leaf) {
	if d.Editions == nil {
		return nil, nil
	}
	x := s.find(d.editions.Route, id)
	if x == nil || argString(x, d.editions.field(d.Editions.About).Key) != about {
		return nil, nil
	}
	var out []leaf
	json.Unmarshal([]byte(argString(x, d.editions.field(d.Editions.Text).Key)), &out)
	d.rekey(s, about, out)
	return x, out
}

// rekey repairs editions from before inLeaves, in which a key could be taken out
// like a telephone number. The paragraph that says the same now has it.
func (d *scribe) rekey(s *State, about string, list []leaf) {
	used, lost := map[string]bool{}, false
	for _, x := range list {
		used[x.Key] = true
		lost = lost || !blockKey.MatchString(x.Key)
	}
	if !lost {
		return
	}
	now := d.leaves(d.of(s, about))
	for i, x := range list {
		if blockKey.MatchString(x.Key) {
			continue
		}
		list[i].Key = ""
		for _, y := range now {
			if !used[y.Key] && y.Kind == x.Kind && y.Text == x.Text {
				list[i].Key = y.Key
				break
			}
		}
		for n := i; list[i].Key == ""; n++ {
			if key := fmt.Sprintf("lost%04d", n); !used[key] {
				list[i].Key = key
			}
		}
		used[list[i].Key] = true
	}
}

// writeText changes a text for the caller, keeps an edition of it, takes an older
// one back, or gives readers the text as it is now.
func (a *Engine) writeText(in writeRequest) (Row, error) {
	d := a.scribe()
	about := argString(Row{"about": a.recordLink(in.About)}, "about")
	route, id := splitRecord(about)
	if d == nil || !a.hasText(route, id) {
		return nil, missing
	}
	if !a.writes(route, id) {
		return nil, forbidden
	}
	s := d.full.state.clone()
	changed, e := a.rewrite(d, &s, about, in)
	if e != nil {
		return nil, e
	}
	if !changed {
		return a.paragraphs(route, id, in.Since), nil
	}
	if e = a.main().commit(s); e != nil {
		return nil, e
	}
	if a.root != nil {
		// Answer with what is saved now.
		a.state = a.root.as(a.actor).state
	}
	return a.paragraphs(route, id, in.Since), nil
}

// rewrite does the same in a transaction, for somebody who may write, and tells
// whether there is something to save.
func (a *Engine) rewrite(d *scribe, s *State, about string, in writeRequest) (bool, error) {
	route, id := splitRecord(about)
	on := d.On[route]
	main := d.full.resource(route)
	x := s.find(route, id)
	stamp := Row{}
	before := d.of(s, about)
	last := ""
	for _, y := range before {
		last = max(last, argString(y, d.wrote))
	}
	now := a.now()
	paused := false
	if at, e := time.Parse(time.RFC3339Nano, last); e == nil {
		paused = now.Sub(at) > pauseOfText
	}
	var e error
	switch in.Do {
	case "":
		if paused {
			if _, e = d.keepEdition(a, s, about, ""); e != nil {
				return false, e
			}
		}
		e = d.put(a, s, about, in.Steps)
	case "keep":
		name := strings.TrimSpace(in.Name)
		if d.Editions == nil || name == "" || utf8.RuneCountInString(name) > 100 {
			return false, fmt.Errorf("give the edition a name of up to 100 characters")
		}
		_, e = d.keepEdition(a, s, about, name)
	case "back":
		_, leaves := d.edition(s, about, in.ID)
		if leaves == nil {
			return false, missing
		}
		if _, e = d.keepEdition(a, s, about, ""); e == nil {
			steps := d.toward(before, leaves)
			if in.Key != "" {
				if steps = d.towardOne(before, leaves, in.Key); steps == nil {
					return false, missing
				}
			}
			e = d.put(a, s, about, steps)
		}
	case "publish", "withdraw":
		if on.Live == "" {
			return false, missing
		}
		if in.Do == "withdraw" {
			stamp[on.Live] = nil
			if on.Excerpt != "" {
				stamp[on.Excerpt] = orNil(a.startOf(d, before))
			}
			break
		}
		if len(before) == 0 {
			return false, fmt.Errorf("write something first")
		}
		var n int
		if n, e = d.keepEdition(a, s, about, "Published "+now.Format("2006-01-02")); e == nil {
			stamp[on.Live] = float64(n)
			if on.Excerpt != "" {
				stamp[on.Excerpt] = orNil(a.startOf(d, before))
			}
		}
	default:
		return false, fmt.Errorf("choose keep, back, publish or withdraw")
	}
	if e != nil {
		return false, e
	}
	// The record says who wrote last, but not again for every word.
	after := d.of(s, about)
	wrote := !slices.EqualFunc(before, after, func(x, y Row) bool { return x["id"] == y["id"] && x["version"] == y["version"] })
	if wrote {
		by, at := 0, time.Time{}
		if on.By != "" {
			by = num(x[main.field(on.By).Key])
		}
		if on.At != "" {
			at, _ = time.Parse(time.RFC3339Nano, argString(x, main.field(on.At).Key))
		}
		// While readers have an edition, the first words stay the ones of that one.
		first, start := on.Excerpt, a.startOf(d, after)
		if on.Live != "" && x[main.field(on.Live).Key] != nil {
			first = ""
		}
		if by != a.actor.User || now.Sub(at) > pauseOfText || first != "" && argString(x, main.field(first).Key) == "" && start != "" {
			for name, v := range map[string]any{on.By: float64(a.actor.User), on.At: now.Format(time.RFC3339Nano), first: orNil(start)} {
				if name != "" {
					stamp[name] = v
				}
			}
		}
		if e = a.callIn(s, d, about, before, after); e != nil {
			return false, e
		}
	}
	if len(stamp) > 0 {
		stamp[main.prefix()+"_version"] = s.find(route, id)["version"]
		if _, e = d.full.applyDocument(s, *main, id, stamp, true, keptAction); e != nil {
			return false, e
		}
	}
	return wrote || len(stamp) > 0 || in.Do != "", nil
}

// toward gives the steps from a text to an older one.
func (d *scribe) toward(now []Row, then []leaf) []writeStep {
	var out []writeStep
	kept := map[string]bool{}
	for _, x := range then {
		kept[x.Key] = true
	}
	was := map[string]string{}
	for _, x := range now {
		key := argString(x, d.key)
		was[key] = argString(x, d.text)
		if !kept[key] {
			out = append(out, writeStep{Key: key, Do: "remove", Was: was[key]})
		}
	}
	after := ""
	for _, x := range then {
		out = append(out, writeStep{Key: x.Key, Was: was[x.Key], Text: &x.Text, Kind: &x.Kind, Depth: &x.Depth, Checked: &x.Checked, After: &after})
		after = x.Key
	}
	// Each step needs its own copy of the paragraph before it.
	before := ""
	for i := range out {
		if out[i].Do == "" {
			at := before
			out[i].After, before = &at, out[i].Key
		}
	}
	return out
}

// towardOne brings one paragraph back as it was in an older text. One that is
// gone stands after the last one before it that is still there.
func (d *scribe) towardOne(now []Row, then []leaf, key string) []writeStep {
	was := map[string]Row{}
	for _, x := range now {
		was[argString(x, d.key)] = x
	}
	after := ""
	for _, x := range then {
		if x.Key != key {
			if was[x.Key] != nil {
				after = x.Key
			}
			continue
		}
		step := writeStep{Key: key, Text: &x.Text, Kind: &x.Kind, Depth: &x.Depth, Checked: &x.Checked}
		if y := was[key]; y != nil {
			step.Was = argString(y, d.text)
		} else {
			step.After = &after
		}
		return []writeStep{step}
	}
	return nil
}

func orNil(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// ofText lists the fields that a text keeps on its record.
func (a *Engine) ofText(route string) []string {
	return append(a.ofCanvas(route), a.ofWriting(route)...)
}
func (a *Engine) ofWriting(route string) []string {
	if a.config.Writing == nil {
		return nil
	}
	on, ok := a.config.Writing.On[route]
	if !ok {
		return nil
	}
	return slices.DeleteFunc([]string{on.At, on.By, on.Excerpt, on.Live}, func(name string) bool { return name == "" })
}

// textActivity says in the history what somebody did with a text. The words
// stay out of it, because not every reader of the record may read them.
func (a *Engine) textActivity(r Resource, before, x Row) string {
	if a.ofWriting(r.Route) == nil || slices.ContainsFunc(a.ofCanvas(r.Route), func(name string) bool { return before[r.field(name).Key] != x[r.field(name).Key] }) {
		return "Drew on the canvas"
	}
	on := a.config.Writing.On[r.Route]
	if f := r.field(on.Live); f != nil && before[f.Key] != x[f.Key] {
		if x[f.Key] == nil {
			return "Took the text back"
		}
		return "Published the text"
	}
	return "Wrote in the text"
}

// startOf is the first text of a record on one line.
func (a *Engine) startOf(d *scribe, rows []Row) string {
	var parts []string
	size := 0
	for _, x := range rows {
		if kind := argString(x, d.kind); kind == "line" || kind == "file" || kind == "h1" && size == 0 {
			continue
		}
		text := plainText(spoken(argString(x, d.kind), argString(x, d.text)))
		if parts, size = append(parts, text), size+len(text); size > 400 {
			break
		}
	}
	return excerpt(strings.Join(parts, " "), 180)
}

// callIn tells the people whom a text names now and did not name before. It
// writes a message about the record, so they hear of it as of any other.
func (a *Engine) callIn(s *State, d *scribe, about string, before, after []Row) error {
	t := a.talk()
	if t == nil {
		return nil
	}
	people := a.people()
	named := func(rows []Row) map[string]Row {
		out := map[string]Row{}
		for _, x := range rows {
			text := argString(x, d.text)
			if !strings.Contains(text, "@") {
				continue
			}
			for _, p := range a.pieces(text, people) {
				if p.kind == "person" && out[p.target] == nil {
					out[p.target] = Row{"text": p.text, "in": x}
				}
			}
		}
		return out
	}
	old, now := named(before), named(after)
	route, id := splitRecord(about)
	for _, target := range sortedKeys(now) {
		_, user := splitRecord(target)
		if old[target] != nil || user == a.actor.User || !a.canRead(user, route, id) {
			continue
		}
		said := "In the text: " + excerpt(plainText(spoken(argString(now[target]["in"].(Row), d.kind), argString(now[target]["in"].(Row), d.text))), 300)
		if !strings.Contains(said, now[target]["text"].(string)) {
			said = now[target]["text"].(string) + " is named in the text."
		}
		if _, e := t.post(a, s, about, said, 0); e != nil {
			return e
		}
	}
	return nil
}

// textLists are the lists with a text that the caller may read.
func (a *Engine) textLists() (out []string) {
	if a.config.Writing != nil {
		for _, route := range sortedKeys(a.config.Writing.On) {
			if a.resource(route) != nil {
				out = append(out, route)
			}
		}
	}
	return
}

func (a *Engine) textAbout(about any) (string, int, string) {
	route, id := splitRecord(a.recordLink(about))
	return route, id, ""
}

// paragraphs gives the text of a record: all of it, or what changed after a
// moment. The order is always complete, so a page sees what is gone.
func (a *Engine) paragraphs(route string, id int, since string) Row {
	if !a.hasText(route, id) {
		return nil
	}
	d, about := a.scribe(), joinRecord(route, id)
	may := a.writes(route, id)
	if d.On[route].Live != "" && !may {
		// Whoever only reads gets what was published.
		return a.published(d, route, id)
	}
	rows := d.of(&d.full.state, about)
	from := ""
	if at, e := time.Parse(time.RFC3339Nano, since); e == nil {
		from = at.Add(-overlap).UTC().Format(time.RFC3339Nano)
	}
	people := a.people()
	out, order, last := []Row{}, make([]string, 0, len(rows)), ""
	for _, x := range rows {
		at := argString(x, d.wrote)
		order, last = append(order, argString(x, d.key)), max(last, at)
		if from == "" || at >= from {
			out = append(out, a.paragraph(d.leaf(x), people, about))
		}
	}
	return Row{"about": about, "at": last, "may": may, "order": order, "items": out, "rev": d.full.state.Revision, "kinds": d.blocks.field(d.Blocks.Kind).Enum}
}
func (d *scribe) leaf(x Row) leaf { return d.leaves([]Row{x})[0] }

func (a *Engine) paragraph(x leaf, people []person, about string) Row {
	text := a.textValue(x.Text)
	if g := readGrid(x.Text); x.Kind == "table" && g != nil {
		text = g.each(a.textValue).String()
	}
	out := Row{"key": x.Key, "kind": x.Kind, "text": text, "depth": x.Depth, "checked": x.Checked, "html": template.HTML(""), "card": template.HTML(""), "missing": false}
	switch x.Kind {
	case "line":
		out["html"] = template.HTML("<hr>")
	case "code":
		out["html"] = template.HTML(template.HTMLEscapeString(text))
	case "file":
		out["html"], out["missing"] = template.HTML("<p>This file was removed.</p>"), true
		if k := a.filing(); k != nil {
			if y := a.opened(parseID(text)); y != nil && y[k.about] == about {
				out["html"], out["missing"] = fileHTML(a.fileRow(k, y)), false
			}
		}
	case "table":
		out["html"] = a.tableHTML(text, people)
	default:
		out["html"] = a.textHTML(text, people)
		if m := strings.TrimSpace(text); recordNumber.MatchString(strings.ToLower(m)) {
			out["card"] = a.cardIn(m)
		}
	}
	return out
}

// The marks in a text: **bold**, _italic_, ~~struck~~, `code` and [words](link).
var textMarks = regexp.MustCompile("(?s)`([^`\n]+)`|\\*\\*(.+?)\\*\\*|~~(.+?)~~|\\b_([^_\n]+)_\\b|\\[([^\\]\n]+)\\]\\((https?://[^\\s()<>\"]+)\\)")

// textHTML shows a text with its marks, people and records. Everything else
// stays what was typed.
func (a *Engine) textHTML(text string, people []person) template.HTML {
	return markedHTML(text, func(text string) template.HTML { return a.messageHTML(text, people) })
}
func markedHTML(text string, words func(string) template.HTML) template.HTML {
	var b strings.Builder
	for text != "" {
		m := textMarks.FindStringSubmatchIndex(text)
		if m == nil {
			break
		}
		b.WriteString(string(words(text[:m[0]])))
		part := func(i int) string { return text[m[2*i]:m[2*i+1]] }
		switch {
		case m[2] >= 0:
			b.WriteString("<code>" + template.HTMLEscapeString(part(1)) + "</code>")
		case m[4] >= 0:
			b.WriteString("<strong>" + string(markedHTML(part(2), words)) + "</strong>")
		case m[6] >= 0:
			b.WriteString("<s>" + string(markedHTML(part(3), words)) + "</s>")
		case m[8] >= 0:
			b.WriteString("<em>" + string(markedHTML(part(4), words)) + "</em>")
		default:
			link := part(6)
			if u, e := url.Parse(link); e != nil || u.Host == "" {
				b.WriteString(template.HTMLEscapeString(text[m[0]:m[1]]))
			} else {
				fmt.Fprintf(&b, `<a href="%s" target="_blank" rel="noopener noreferrer nofollow" data-link>%s</a>`, template.HTMLEscapeString(link), template.HTMLEscapeString(part(5)))
			}
		}
		text = text[m[1]:]
	}
	b.WriteString(string(words(text)))
	return template.HTML(b.String())
}

// plainText leaves out the marks.
func plainText(text string) string {
	for i := 0; i < 4; i++ {
		next := textMarks.ReplaceAllString(text, "$1$2$3$4$5")
		if next == text {
			break
		}
		text = next
	}
	return text
}

// writtenText is what a page shows of a text: the paragraphs as they are, those
// of an edition, or those that readers get.
func (a *Engine) writtenText(route string, id int, which any) Row {
	x := a.paragraphs(route, id, "")
	if x == nil {
		return nil
	}
	d, about, n := a.scribe(), joinRecord(route, id), idIn(which)
	if on := d.On[route]; which == "live" {
		if on.Live == "" {
			return nil
		}
		n = num(d.full.state.find(route, id)[d.full.resource(route).field(on.Live).Key])
		if n == 0 {
			return nil
		}
	}
	x["edition"] = nil
	if n == 0 {
		return x
	}
	// Whoever only gets what is published does not read older drafts either.
	if which != "live" && d.On[route].Live != "" && !a.writes(route, id) {
		return nil
	}
	row, leaves := d.edition(&d.full.state, about, n)
	if row == nil {
		return nil
	}
	people, items := a.people(), []Row{}
	for _, y := range leaves {
		items = append(items, a.paragraph(y, people, about))
	}
	x["items"], x["may"], x["edition"] = items, false, a.editionRow(d, row)
	return x
}
func (a *Engine) editionRow(d *scribe, x Row) Row {
	k := func(name string) string { return d.editions.field(name).Key }
	return Row{"id": num(x["id"]), "title": argString(x, k(d.Editions.Name)), "at": argString(x, k(d.Editions.At)), "person": num(x[k(d.Editions.Author)]), "name": a.named(num(x[k(d.Editions.Author)]))}
}

// editions lists the older texts of a record, the latest first.
func (a *Engine) editionsOf(route string, id int) []Row {
	out := []Row{}
	d := a.scribe()
	if d == nil || d.Editions == nil || !a.hasText(route, id) || d.On[route].Live != "" && !a.writes(route, id) {
		return out
	}
	rows := d.full.state.where(d.editions.Route, d.editions.field(d.Editions.About).Key, joinRecord(route, id))
	for i := len(rows) - 1; i >= 0 && len(out) < 200; i-- {
		out = append(out, a.editionRow(d, rows[i]))
	}
	return out
}

func (a *Engine) writingHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/texts" || a.config.Writing == nil || !editor && a.policy == nil {
		return false
	}
	switch r.Method {
	case "GET":
		route, id := splitRecord(a.recordLink(r.URL.Query().Get("about")))
		x := a.paragraphs(route, id, r.URL.Query().Get("since"))
		if x == nil {
			result(w, nil, missing)
			return true
		}
		if r.URL.Query().Get("as") == "markdown" {
			title := a.recordTitle(*a.resource(route), a.state.find(route, id))
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			w.Header().Set("Content-Disposition", disposition("attachment", cmp.Or(plainName(title, 80), "Text")+".md"))
			w.Header().Set("X-Content-Type-Options", "nosniff")
			fmt.Fprint(w, a.markdownOf(title, x))
			return true
		}
		reply(w, x)
	case "POST":
		var in writeRequest
		form := !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json")
		if form {
			if r.ParseForm() != nil {
				http.Error(w, "Invalid form", 400)
				return true
			}
			in = writeRequest{About: r.PostForm.Get("about"), Do: r.PostForm.Get("do"), Name: r.PostForm.Get("name"), Key: r.PostForm.Get("key"), ID: parseID(r.PostForm.Get("id"))}
		} else if e := json.NewDecoder(r.Body).Decode(&in); e != nil {
			http.Error(w, "expected one JSON object", 400)
			return true
		}
		x, e := a.writeText(in)
		if e == nil && form && r.Header.Get("Accept") != "application/json" {
			http.Redirect(w, r, a.formReturn(r), 303)
			return true
		}
		result(w, x, e)
	default:
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
	}
	return true
}

// copies gives a new record the text of the one it names, such as a template.
func (a *Engine) copies(s *State, r Resource, x Row) error {
	w := a.config.Writing
	if w == nil || w.On[r.Route].Copy == "" {
		return nil
	}
	from := num(x[r.field(w.On[r.Route].Copy).Key])
	if from == 0 {
		return nil
	}
	// The caller gets no more than what they may read themselves, although the
	// record is written in full.
	caller := cmp.Or(a.asker, a)
	d, about := a.scribe(), joinRecord(r.Route, from)
	text := d.leaves(d.of(s, about))
	// What this same change made is the caller's own.
	if y := a.state.find(r.Route, from); y != nil {
		if !caller.hasText(r.Route, from) {
			return missing
		}
		if live := w.On[r.Route].Live; live != "" && !caller.writes(r.Route, from) {
			_, text = d.edition(s, about, num(y[r.field(live).Key]))
		}
	}
	fill := caller.filler(r, x)
	if title := a.headline(r.Route); title != nil && len(w.On[r.Route].Fill) > 0 {
		if was := argString(x, title.Key); was != "" {
			if now := cut(fill(was), cmp.Or(title.Limit, 160)); now != was {
				x = s.edit(r.Route, num(x["id"]))
				x[title.Key] = now
			}
		}
	}
	b, now := d.Blocks, a.now().Format(time.RFC3339Nano)
	place := 0.0
	for _, y := range text {
		// Files belong to the record they were added to.
		if y.Kind == "file" {
			continue
		}
		place++
		in := Row{b.About: joinRecord(r.Route, num(x["id"])), b.Key: y.Key, b.Kind: y.Kind, b.Text: orNil(cut(fill(y.Text), cmp.Or(d.blocks.field(b.Text).Limit, mostBlockText))), b.Depth: float64(y.Depth), b.Checked: false, b.Place: place, b.Author: float64(a.actor.User), b.At: now}
		if _, e := d.full.applyOperation(s, *d.blocks, 0, in, false, keptAction); e != nil {
			return e
		}
	}
	return nil
}

// published is the edition that readers get, in the form of a text.
func (a *Engine) published(d *scribe, route string, id int) Row {
	about := joinRecord(route, id)
	out := Row{"about": about, "at": "", "may": false, "order": []string{}, "items": []Row{}, "rev": d.full.state.Revision, "kinds": d.blocks.field(d.Blocks.Kind).Enum, "edition": nil}
	row, leaves := d.edition(&d.full.state, about, num(d.full.state.find(route, id)[d.full.resource(route).field(d.On[route].Live).Key]))
	if row == nil {
		return out
	}
	people, items, order := a.people(), []Row{}, []string{}
	for _, y := range leaves {
		items, order = append(items, a.paragraph(y, people, about)), append(order, y.Key)
	}
	out["items"], out["order"], out["edition"] = items, order, a.editionRow(d, row)
	return out
}

// textWords is the published or the current text of a record without marks, for
// putting it somewhere else, such as in an answer to a customer.
func (a *Engine) textWords(route string, id int, which any) string {
	var b strings.Builder
	x := a.writtenText(route, id, which)
	if x == nil {
		return ""
	}
	n := map[int]int{}
	for _, y := range x["items"].([]Row) {
		kind := argString(y, "kind")
		text, depth, sign := plainText(spoken(kind, argString(y, "text"))), y["depth"].(int), ""
		if kind != "number" {
			delete(n, depth)
		}
		switch kind {
		case "line", "file":
			continue
		case "bullet", "check":
			sign = "- "
		case "number":
			n[depth]++
			sign = fmt.Sprintf("%d. ", n[depth])
		}
		if sign == "" && b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.Repeat("  ", depth) + sign + text + "\n")
	}
	return strings.TrimSpace(b.String())
}

const mostTextHits = 1000

// inTexts finds the records whose text has the words of a search, each once with
// the first paragraph that has them. What was changed last comes first.
func (a *Engine) inTexts(query string, limit int) []Row {
	out := []Row{}
	d := a.scribe()
	q := strings.ToLower(strings.TrimSpace(query))
	if len([]rune(q)) < 2 || len(q) > 80 || strings.ContainsRune(q, 0) {
		return out
	}
	if d == nil {
		return a.onCanvas(q, limit)
	}
	type hit struct{ key, text, at string }
	found := map[string]hit{}
	add := func(about, key, text, at string) {
		if !strings.Contains(strings.ToLower(plainText(text)), q) {
			return
		}
		if old, ok := found[about]; !ok || at > old.at {
			found[about] = hit{text: text, at: at, key: key}
		}
	}
	for _, x := range holding(d.blocks, d.full, d.Blocks.Text, d.kind, q) {
		about := argString(x, d.about)
		route, id := splitRecord(about)
		if on, ok := d.On[route]; ok && a.hasText(route, id) && (on.Live == "" || a.writes(route, id)) {
			add(about, argString(x, d.key), spoken(argString(x, d.kind), argString(x, d.text)), argString(x, d.wrote))
		}
	}
	for _, route := range sortedKeys(d.On) {
		on := d.On[route]
		if on.Live == "" || a.resource(route) == nil {
			continue
		}
		live := d.full.resource(route).field(on.Live).Key
		for _, x := range d.full.state.all(route) {
			id := num(x["id"])
			if x[live] == nil || !a.hasText(route, id) || a.writes(route, id) {
				continue
			}
			row, leaves := d.edition(&d.full.state, joinRecord(route, id), num(x[live]))
			for _, y := range leaves {
				if y.Kind != "file" {
					add(joinRecord(route, id), y.Key, spoken(y.Kind, y.Text), argString(row, d.editions.field(d.Editions.At).Key))
				}
			}
		}
	}
	abouts := sortedKeys(found)
	slices.SortStableFunc(abouts, func(x, y string) int { return cmp.Compare(found[y].at, found[x].at) })
	for _, about := range abouts[:min(len(abouts), limit)] {
		route, id := splitRecord(about)
		r, h := a.resource(route), found[about]
		row := a.found(*r, a.state.find(route, id))
		row["text"], row["at"] = around(plainText(h.text), q, 140), h.at
		if href := argString(row, "href"); href != "" {
			row["href"] = href + "#p-" + h.key
		}
		out = append(out, row)
	}
	return append(out, a.onCanvas(q, limit-len(out))...)
}

// around cuts a text to the words near what somebody looked for.
func around(text, q string, size int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= size {
		return text
	}
	at := strings.Index(strings.ToLower(text), q)
	if at < 0 {
		return excerpt(text, size)
	}
	from := max(0, utf8.RuneCountInString(text[:min(at, len(text))])-size/3)
	for from > 0 && from < len(runes) && runes[from-1] != ' ' {
		from--
	}
	cut := excerpt(string(runes[from:]), size)
	if from > 0 {
		cut = "… " + cut
	}
	return cut
}

// holding lists the paragraphs or pieces of a canvas with a text, the newest
// first when there are many.
func holding(r *Resource, full *Engine, field, kind, q string) []Row {
	if h := full.state.distant(r.Route); h != nil {
		if h.a.unicode {
			var args []any
			bind := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
			return h.read(partOf(lowered("t."+quoted(field)), q, bind)+" ORDER BY "+h.id()+" DESC LIMIT "+strconv.Itoa(mostTextHits), args...)
		}
	}
	var out []Row
	key := r.field(field).Key
	for _, x := range full.state.all(r.Route) {
		if argString(x, kind) != "file" && strings.Contains(strings.ToLower(argString(x, key)), q) {
			out = append(out, x)
		}
	}
	return out
}

// textSide is the direction of one paragraph: that of its first letter. An empty
// one follows the page, and so does what holds no words of its own.
func textSide(kind, text string) string {
	switch kind {
	case "code":
		return "ltr"
	case "text", "h1", "h2", "h3", "bullet", "number", "check", "quote":
		return sideOf(plainText(text))
	}
	return ""
}

// sideOf is the direction of a text by its first letter, or nothing without one.
func sideOf(text string) string {
	for _, r := range text {
		if unicode.IsLetter(r) {
			if r >= 0x590 && r <= 0x8ff || r >= 0xfb1d && r <= 0xfdff || r >= 0xfe70 && r <= 0xfefc {
				return "rtl"
			}
			return "ltr"
		}
	}
	return ""
}

func quoted(name string) string { return q(name) }

func fileHTML(x Row) template.HTML {
	e := template.HTMLEscapeString
	name, href := e(argString(x, "name")), e(argString(x, "href"))
	if x["shown"] == "image" {
		return template.HTML(`<a class="bk-picture" data-look="` + name + `" href="` + href + `?view=1"><img loading="lazy" src="` + href + `?view=1" alt="` + name + `"></a>`)
	}
	return template.HTML(`<a class="bk-file" href="` + href + `" download><strong>` + name + `</strong><small>` + e(argString(x, "weight")) + `</small></a>`)
}

// textHTMLOf draws a whole text for a page. texts.js builds the same when somebody
// writes in it, so a page looks the same before and after.
//
// A comparison can have a button at each paragraph that changed, to bring it
// back as it was. It gets the id of the form that does so, and its label.
func textHTMLOf(x Row, bring ...string) template.HTML {
	if x == nil {
		return ""
	}
	var b strings.Builder
	counts := map[int]int{}
	for _, y := range x["items"].([]Row) {
		kind, depth := y["kind"].(string), y["depth"].(int)
		for k := range counts {
			if k > depth || k == depth && kind != "number" {
				delete(counts, k)
			}
		}
		fmt.Fprintf(&b, `<div class="bk-block" id="p-%s" data-key="%[1]s" data-kind="%s"`, y["key"], kind)
		if depth > 0 {
			fmt.Fprintf(&b, ` data-depth="%d"`, depth)
		}
		if change := argString(y, "change"); change != "" {
			fmt.Fprintf(&b, ` data-change="%s"`, change)
		}
		switch kind {
		case "number":
			counts[depth]++
			fmt.Fprintf(&b, ` data-number="%d."`, counts[depth])
		case "h1", "h2", "h3":
			fmt.Fprintf(&b, ` role="heading" aria-level="%c"`, kind[1]+1)
		case "check":
			if y["checked"] == true {
				b.WriteString(` data-checked`)
			}
		}
		if side := textSide(kind, argString(y, "text")); side != "" {
			fmt.Fprintf(&b, ` dir="%s"`, side)
		}
		b.WriteString(">")
		if kind == "check" {
			b.WriteString(`<input type="checkbox" disabled aria-label="Done"`)
			if y["checked"] == true {
				b.WriteString(" checked")
			}
			b.WriteString(">")
		}
		fmt.Fprintf(&b, `<div class="bk-body">%s</div>%s`, y["html"], y["card"])
		if len(bring) == 2 && y["bring"] == true {
			fmt.Fprintf(&b, `<button class="bk-bring" form="%s" name="key" value="%s">%s</button>`, template.HTMLEscapeString(bring[0]), y["key"], template.HTMLEscapeString(bring[1]))
		}
		b.WriteString("</div>")
	}
	return template.HTML(b.String())
}

// comments lists what was said about passages of a text, in the order of the
// text, each with its answers. What was about a paragraph that is gone comes last.
func (a *Engine) comments(route string, id int) []Row {
	out := []Row{}
	t, d := a.talk(), a.scribe()
	if t == nil || t.Messages.Passage == "" || !a.talks(route, id) || !a.hasText(route, id) && !a.hasCanvas(route, id) {
		return out
	}
	about := joinRecord(route, id)
	passage := t.messages.field(t.Messages.Passage).Key
	place := map[string]int{}
	if a.hasText(route, id) {
		for i, x := range d.of(&d.full.state, about) {
			place[argString(x, d.key)] = i + 1
		}
	} else {
		place = a.placesOf(about)
	}
	for _, x := range t.newest(about, 0, 500, false) {
		if x[passage] == nil {
			continue
		}
		thread := a.answersTo(num(x["id"]))
		if thread["root"].(Row)["removed"] == true && thread["count"] == 0 {
			continue
		}
		if t.Messages.Proposal != "" && a.hasText(route, id) {
			a.showWords(t, d, about, x, thread["root"].(Row))
		}
		thread["writes"] = a.writes(route, id)
		thread["place"] = place[argString(x, passage)]
		out = append(out, thread)
	}
	slices.SortStableFunc(out, func(x, y Row) int {
		return cmp.Or(x["place"].(int), mostBlocks+1) - cmp.Or(y["place"].(int), mostBlocks+1)
	})
	return out
}

// cardIn is the record that stands alone in a paragraph, for those who can
// open it.
func (a *Engine) cardIn(text string) template.HTML {
	for _, p := range a.pieces(text, nil) {
		if route, id := splitRecord(p.target); p.kind == "record" && p.text == text && !a.isRoom(route) {
			r := a.resource(route)
			if path := a.recordPath(route, id); path != "" {
				e := template.HTMLEscapeString
				return template.HTML(`<a class="bk-card" data-open href="` + e(path) + `"><strong>` + e(a.readTitle(*r, a.state.find(route, id))) + `</strong><small>` + e(numberOf(r, id)+" · "+r.noun()) + `</small></a>`)
			}
		}
	}
	return ""
}

// compared shows what changed between an older text and the one of today, by
// paragraph and by word.
func (a *Engine) compared(route string, id int, which, with any) []Row {
	x := a.writtenText(route, id, which)
	if x == nil || x["edition"] == nil || a.drafts(route) && !a.writes(route, id) {
		return nil
	}
	d, about, people := a.scribe(), joinRecord(route, id), a.people()
	now, later := d.leaves(d.of(&d.full.state, about)), idIn(with)
	if later > 0 {
		row, leaves := d.edition(&d.full.state, about, later)
		if row == nil {
			return nil
		}
		now = leaves
	}
	bring := later == 0 && a.writes(route, id)
	then := map[string]leaf{}
	_, old := d.edition(&d.full.state, about, idIn(x["edition"].(Row)["id"]))
	for _, y := range old {
		then[y.Key] = y
	}
	still := map[string]bool{}
	for _, y := range now {
		still[y.Key] = true
	}
	out := []Row{}
	// What is gone stands where it stood, after the paragraph before it.
	gone := func(after string) {
		at := 0
		if after != "" {
			at = slices.IndexFunc(old, func(y leaf) bool { return y.Key == after }) + 1
			if at == 0 {
				return
			}
		}
		for ; at < len(old) && !still[old[at].Key]; at++ {
			row := a.paragraph(old[at], people, about)
			row["change"], row["bring"] = "gone", bring
			out = append(out, row)
		}
	}
	gone("")
	for _, y := range now {
		row := a.paragraph(y, people, about)
		row["change"] = ""
		if was, ok := then[y.Key]; !ok {
			row["change"] = "new"
		} else if was.Text != y.Text && y.Kind != "file" {
			row["change"], row["html"] = "changed", changedWords(spoken(was.Kind, was.Text), spoken(y.Kind, y.Text))
			if was.Kind == "table" && y.Kind == "table" {
				row["html"] = differsTable(was.Text, y.Text)
			}
		} else if was.Kind != y.Kind || was.Checked != y.Checked {
			row["change"] = "changed"
		}
		row["bring"] = bring && row["change"] == "changed"
		out = append(out, row)
		gone(y.Key)
	}
	return out
}

var wholeLinks = regexp.MustCompile(`\[[^\[\]]*\]\([^()\s]*\)`)

// changedWords shows what differs without the marks, unless a link moved or
// leads somewhere else, or only the marks changed. Those would stay unseen.
func changedWords(old, now string) template.HTML {
	was, is := plainText(old), plainText(now)
	if was == is || now != "" && !slices.Equal(wholeLinks.FindAllString(old, -1), wholeLinks.FindAllString(now, -1)) {
		was, is = old, now
	}
	return differs(was, is)
}

// differs marks the words that went and came.
func differs(old, now string) template.HTML {
	a, n := wordParts.FindAllString(old, -1), wordParts.FindAllString(now, -1)
	var b strings.Builder
	words := func(tag string, list []string) {
		if text := template.HTMLEscapeString(strings.Join(list, "")); tag == "" {
			b.WriteString(text)
		} else if text != "" {
			b.WriteString("<" + tag + ">" + text + "</" + tag + ">")
		}
	}
	at := 0
	for _, h := range hunks(a, n) {
		words("", a[at:h.from])
		words("del", a[h.from:h.to])
		words("ins", h.words)
		at = h.to
	}
	words("", a[at:])
	return template.HTML(b.String())
}
