package binnenkern

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// AddonFile is a set of lists and fields that somebody made, such as vehicles
// with their insurance and their garage. It is one JSON file and holds no code:
// it can do what an administrator can do on the pages for lists and fields, and
// passes the same checks.
//
// Files in the addons folder of the application are in its catalogue. An
// administrator can put others there while it runs.
type AddonFile struct {
	// Addon is the name that stays the same in every version.
	Addon   string `json:"addon"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Author  string `json:"author,omitempty"`
	About   string `json:"about,omitempty"`
	// Lists and Fields say what the API for lists and fields takes. A key names
	// each of them within the file. On says what a field is for, and To what it
	// links to: a list of the file, or records of the application.
	Lists  []Row `json:"lists,omitempty"`
	Fields []Row `json:"fields,omitempty"`
	// From is there when this came from a list of others, see Market. A file
	// cannot say it about itself.
	From *AddonOrigin `json:"from,omitempty"`
}

// Addon is what a workspace knows about one.
type Addon struct {
	// Used is the version in use, or the last one when it was taken away.
	Used    *AddonFile `json:"used,omitempty"`
	Since   string     `json:"since,omitempty"`
	By      int        `json:"by,omitempty"`
	Removed string     `json:"removed,omitempty"`
	// Offer is a file that an administrator put in the catalogue.
	Offer *AddonFile `json:"offer,omitempty"`
}

func (x Addon) active() bool { return x.Used != nil && x.Removed == "" }

const (
	mostAddons     = 100
	mostAddonBytes = 128 * 1024
	// addonFolder is where the application keeps its catalogue.
	addonFolder  = "addons"
	longestTrial = 10 * time.Second
)

var (
	addonName      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	addonListKeys  = []string{"key", "name", "one", "about", "icon", "place", "code", "roles", "shared", "opens", "lanes", "day", "until"}
	addonFieldKeys = []string{"key", "on", "label", "kind", "description", "group", "required", "unique", "late", "listed", "printed", "limited", "seen",
		"guarded", "changed", "personal", "to", "result", "choices", "formula", "lowest", "highest", "needed", "when", "any", "depends", "allows"}
	// These need the fields of the list, so they come last.
	addonViewKeys = []string{"opens", "lanes", "day", "until"}
	// Who may do what, and the letters of a number, are up to the administrator
	// from the first day on. A new version leaves them alone.
	addonOnceKeys = []string{"key", "code", "shared", "roles"}
	// Another kind of value is another field.
	addonFixedKeys = []string{"on", "kind", "to", "result", "personal"}
)

// addonValue takes one kind of value for each word. So a file has no yes that
// reads as a no, and nothing that is too deep to be saved.
func addonValue(word string, v any) bool {
	texts := func(v any) bool {
		list, ok := v.([]any)
		return ok && !slices.ContainsFunc(list, func(v any) bool { _, ok := v.(string); return !ok })
	}
	switch word {
	case "shared", "required", "unique", "late", "listed", "printed", "limited", "guarded", "personal", "any":
		_, ok := v.(bool)
		return ok
	case "lowest", "highest":
		switch v.(type) {
		case float64, json.Number:
			return true
		}
		return false
	case "seen", "changed":
		return texts(v)
	case "roles", "allows":
		in, ok := v.(map[string]any)
		for _, one := range in {
			_, text := one.(string)
			ok = ok && (word == "roles" && text || word == "allows" && texts(one))
		}
		return ok
	case "when":
		var tests []automationTest
		list, ok := v.([]any)
		return ok && len(list) <= 20 && strictJSON(encode(v), &tests) == nil
	case "choices":
		// These have a check of their own.
		return true
	}
	_, ok := v.(string)
	return ok
}

// readAddon reads a file and refuses one that is not complete.
func readAddon(data []byte) (*AddonFile, error) {
	if len(data) > mostAddonBytes {
		return nil, fmt.Errorf("an add-on can have %d kB at most", mostAddonBytes/1024)
	}
	var x AddonFile
	if e := strictJSON(data, &x); e != nil || x.From != nil {
		return nil, fmt.Errorf("this is not the file of an add-on")
	}
	if !addonName.MatchString(x.Addon) {
		return nil, fmt.Errorf("the file has no name for the add-on in small letters, such as vehicles")
	}
	for _, t := range []struct {
		what, text string
		limit      int
	}{{"name", x.Name, 60}, {"author", x.Author, 80}, {"about", x.About, 400}} {
		if utf8.RuneCountInString(t.text) > t.limit || strings.ContainsFunc(t.text, unicode.IsControl) {
			return nil, fmt.Errorf("the %s can have %d characters at most, on one line", t.what, t.limit)
		}
	}
	if !strings.ContainsFunc(x.Name, unicode.IsLetter) {
		return nil, fmt.Errorf("the add-on has no name")
	}
	if x.Version < 1 || x.Version > 1000000 {
		return nil, fmt.Errorf("the version of an add-on is a number, such as 1")
	}
	if len(x.Lists)+len(x.Fields) == 0 {
		return nil, fmt.Errorf("this add-on has no lists and no fields")
	}
	if len(x.Lists) > 30 || len(x.Fields) > 500 {
		return nil, fmt.Errorf("an add-on has room for %d lists and %d fields", 30, 500)
	}
	seen := map[string]bool{}
	check := func(in Row, keys []string, on, name string) error {
		key := argString(in, "key")
		if !addonName.MatchString(key) {
			return fmt.Errorf("%s has no key in small letters", cmp.Or(argString(in, name), "a part of the add-on"))
		}
		if seen[on+"/"+key] {
			return fmt.Errorf("the add-on has %s twice", key)
		}
		seen[on+"/"+key] = true
		// Nothing for a word is the same as leaving it out.
		maps.DeleteFunc(in, func(_ string, v any) bool { return v == nil })
		for word := range in {
			if !slices.Contains(keys, word) {
				return fmt.Errorf("%s says %s, which this version does not know", key, word)
			}
			if !addonValue(word, in[word]) {
				return fmt.Errorf("what %s says for %s is not complete", key, word)
			}
		}
		return nil
	}
	for _, in := range x.Lists {
		if e := check(in, addonListKeys, "", "name"); e != nil {
			return nil, e
		}
	}
	for _, in := range x.Fields {
		on := argString(in, "on")
		if on == "" {
			return nil, fmt.Errorf("%s does not say which records it is for", cmp.Or(argString(in, "label"), "a field"))
		}
		if e := check(in, addonFieldKeys, on, "label"); e != nil {
			return nil, e
		}
		if v, given := in["choices"]; given {
			list, ok := v.([]any)
			if text, line := v.(string); line {
				for one := range strings.SplitSeq(text, "\n") {
					list = append(list, one)
				}
				ok = true
			}
			names := []any{}
			for _, one := range list {
				if row, named := one.(map[string]any); named {
					one = row["name"]
				}
				text, word := one.(string)
				if ok = ok && word; strings.TrimSpace(text) != "" {
					names = append(names, strings.Join(strings.Fields(text), " "))
				}
			}
			if !ok {
				return nil, fmt.Errorf("the choices of %s are not a list of texts", argString(in, "key"))
			}
			in["choices"] = names
		}
		if in["kind"] == "formula" && argString(in, "formula") == "" {
			return nil, fmt.Errorf("%s has no calculation", argString(in, "key"))
		}
	}
	return &x, nil
}

// sum tells one file from another with the same number.
func (x *AddonFile) sum() string { return fmt.Sprintf("%x", sha256.Sum256(encode(x))) }

func (x *AddonFile) list(key string) Row {
	if x != nil {
		for _, in := range x.Lists {
			if in["key"] == key {
				return in
			}
		}
	}
	return nil
}
func (x *AddonFile) field(on, key string) Row {
	if x != nil {
		for _, in := range x.Fields {
			if in["key"] == key && in["on"] == on {
				return in
			}
		}
	}
	return nil
}

// addonFiles reads the catalogue of the application. A file that cannot be read
// gives its reason in place of an add-on.
func (a *Engine) addonFiles() (map[string]*AddonFile, map[string]error) {
	out, wrong := map[string]*AddonFile{}, map[string]error{}
	list, _ := filepath.Glob(filepath.Join(a.opt.Dir, addonFolder, "*.json"))
	for _, file := range list {
		name := filepath.Base(file)
		f, e := os.Open(file)
		if e != nil {
			wrong[name] = fmt.Errorf("this file cannot be read")
			continue
		}
		data, e := io.ReadAll(io.LimitReader(f, mostAddonBytes+1))
		f.Close()
		if e != nil {
			wrong[name] = fmt.Errorf("this file cannot be read")
			continue
		}
		x, e := readAddon(data)
		if e == nil && out[x.Addon] != nil {
			e = fmt.Errorf("another file has this add-on already")
		}
		if e != nil {
			wrong[name] = e
			continue
		}
		out[x.Addon] = x
	}
	return out, wrong
}

// addonOf is the name of the add-on that made a list or a field.
func (a *Engine) addonOf(mark string) string {
	key, _, found := strings.Cut(mark, "/")
	if x := a.config.Addons[key]; found && x.Used != nil {
		return x.Used.Name
	}
	return ""
}

// offered is the newest version of an add-on that can be used here.
func (x Addon) offered(file *AddonFile) *AddonFile {
	best := x.Used
	if file != nil && (best == nil || file.Version > best.Version) {
		best = file
	}
	if x.Offer != nil && (best == nil || x.Offer.Version > best.Version) {
		best = x.Offer
	}
	return best
}

// addonStep is one thing that adding, renewing or taking away does.
type addonStep struct {
	Do    string `json:"do"`
	What  string `json:"what"`
	Name  string `json:"name"`
	Where string `json:"where,omitempty"`
	Kind  string `json:"kind,omitempty"`
	// Roles are those that a new list or a limited field is for.
	Roles map[string]string `json:"roles,omitempty"`
	// Settings are what else a new part gets, and what changes of an older one.
	Settings []addonSetting `json:"settings,omitempty"`
	// route and field are its names in the definitions.
	route, field string
}

// addonSetting is one setting by its word in the file, and what it becomes.
// Yes and no are true and false, and empty is what it is without it.
type addonSetting struct {
	Name string `json:"name"`
	Now  string `json:"now"`
}

// addonListWords and addonFieldWords are the settings that a step names, in
// this order.
var (
	addonListWords  = []string{"name", "one", "about", "icon", "place", "code", "shared", "opens", "lanes", "day", "until"}
	addonFieldWords = []string{"label", "description", "group", "to", "result", "choices", "formula", "required", "when", "any", "unique", "late", "listed", "printed",
		"limited", "seen", "guarded", "changed", "personal", "lowest", "highest", "depends", "allows"}
)

// addonPart is a list or a field as the definitions have it.
type addonPart struct {
	route, field, label, kind string
	archived                  bool
	has                       Row
	roles                     map[string]string
}

// addonParts has every list and field of this workspace by its name.
func (b *Engine) addonParts() (map[string]addonPart, []string) {
	out, order := map[string]addonPart{}, []string{}
	put := func(p addonPart) {
		order = append(order, p.route+"/"+p.field)
		out[p.route+"/"+p.field] = p
	}
	own := b.snapshotModel().own()
	for _, r := range own.Lists {
		o := r.Own
		put(addonPart{r.Route, "", o.Name, "", o.Archived != "", Row{"name": o.Name, "one": o.One, "about": o.About, "icon": o.Icon, "place": o.Place, "code": o.Code,
			"shared": o.Shared, "opens": o.Opens, "lanes": o.Lanes, "day": o.Day, "until": o.Until}, o.Roles})
	}
	for _, route := range sortedKeys(own.Fields) {
		for _, f := range own.Fields[route] {
			o := f.Own
			in := Row{"label": f.Label, "description": f.Description, "group": o.Group, "to": f.Ref, "result": "", "formula": f.Formula,
				"choices":  leaving(f.Enum, func(v string) bool { return slices.Contains(o.Closed, v) }),
				"required": o.Required && len(o.When) == 0, "when": o.When, "any": o.Any, "unique": f.Unique, "late": o.Late, "listed": o.Listed, "printed": o.Printed,
				"limited": o.Limited, "seen": o.Seen, "guarded": o.Guarded, "changed": o.Changed, "personal": o.Personal,
				"lowest": o.Lowest, "highest": o.Highest, "depends": o.Depends, "allows": o.Allows}
			if f.Description == f.Label {
				in["description"] = ""
			}
			if f.Formula != "" && !f.money() {
				in["result"] = "number"
			}
			p := addonPart{route, f.Name, f.Label, o.Kind, o.Archived != "", in, nil}
			if o.Limited {
				p.roles = map[string]string{}
				for _, role := range o.Seen {
					p.roles[role] = "read"
				}
			}
			put(p)
		}
	}
	return out, order
}

// partInWords writes a setting for a person. Yes and no are true and false.
func (b *Engine) partInWords(p addonPart, word string) string {
	r := b.resource(p.route)
	called := func(name string) string {
		if r != nil {
			if f := r.field(name); f != nil {
				return f.Label
			}
		}
		return name
	}
	switch v := p.has[word].(type) {
	case bool:
		return fmt.Sprint(v)
	case *float64:
		if v == nil {
			return ""
		}
		return plain(*v)
	case []string:
		names := slices.Clone(v)
		if word == "seen" || word == "changed" {
			for i, role := range names {
				names[i] = b.roleLabel(role)
			}
		}
		return strings.Join(names, ", ")
	case []automationTest:
		said := []string{}
		for _, x := range v {
			said = append(said, strings.TrimSpace(called(x.Field)+" "+b.say(compareWords[x.Op])+" "+strings.Join(x.Values, ", ")))
		}
		return strings.Join(said, "; ")
	case map[string][]string:
		said := []string{}
		for _, one := range sortedKeys(v) {
			said = append(said, one+": "+strings.Join(v[one], ", "))
		}
		return strings.Join(said, "; ")
	case string:
		switch {
		case v == "":
		case word == "depends" || word == "lanes" || word == "day" || word == "until":
			return called(v)
		case word == "to":
			if to := b.resource(v); to != nil {
				return to.plural()
			}
		case word == "formula" && r != nil:
			return b.formulaText(r, v)
		}
		return v
	}
	return ""
}

// told gives every new and changed part the settings that it really has after
// this trial. They come from the definitions and not from the file, so a step
// says what happens, whatever the maker wrote. What changed without a step of
// its own gets one.
func (t *addonTrial) told() {
	was, _ := t.was.addonParts()
	now, order := t.b.addonParts()
	fill := func(s *addonStep, id string) bool {
		p, before := now[id], was[id]
		// What comes back can be long ago, so that says everything too.
		whole := s.Do != "change"
		words := addonFieldWords
		if p.field == "" {
			words = addonListWords
		}
		s.Settings, s.Roles = nil, nil
		for _, word := range words {
			text := t.b.partInWords(p, word)
			if whole {
				if text == "" || text == "false" || word == "name" || word == "label" {
					continue
				}
			} else if bytesEqual(p.has[word], before.has[word]) {
				continue
			}
			s.Settings = append(s.Settings, addonSetting{word, text})
		}
		if whole || !bytesEqual(p.roles, before.roles) {
			s.Roles = p.roles
		}
		return whole || len(s.Settings) > 0 || len(s.Roles) > 0
	}
	var steps []addonStep
	done := map[string]bool{}
	for _, s := range t.steps {
		if s.Do == "restore" {
			fill(&s, s.route+"/"+s.field)
		} else if s.Do == "add" || s.Do == "change" {
			id := s.route + "/" + s.field
			if done[id] || !fill(&s, id) {
				continue
			}
			done[id] = true
		}
		steps = append(steps, s)
	}
	for _, id := range order {
		p := now[id]
		if _, there := was[id]; done[id] || !there || p.archived {
			continue
		}
		s := addonStep{Do: "change", What: "list", Name: p.label, route: p.route, field: p.field}
		if p.field != "" {
			s.What, s.Where = "field", t.b.labelOf(p.route)
		}
		if fill(&s, id) {
			steps = append(steps, s)
		}
	}
	t.steps = steps
}

// addonTrial makes the changes on a copy that nobody else sees.
type addonTrial struct {
	b     *Engine
	file  *AddonFile
	base  *AddonFile
	again bool
	steps []addonStep
	fresh map[string]bool
	// was has the definitions from before, with all parts in use.
	was *Engine
	// kept are the fields that stay away, and aside the names that parts on
	// their way out gave up.
	kept  map[string]bool
	aside map[string]string
	// back are the lists that came out of the archive.
	back map[string]bool
	// until is when a file that takes too long is given up, because others wait.
	until time.Time
}

func (a *Engine) tryAddon(file *AddonFile, x Addon) *addonTrial {
	b := a.addonCopy()
	t := &addonTrial{b: b, file: file, base: x.Used, again: x.Used != nil && x.Removed != "", fresh: map[string]bool{}, kept: map[string]bool{}, aside: map[string]string{}, back: map[string]bool{}, until: time.Now().Add(longestTrial)}
	t.was = b.addonCopy()
	if t.again {
		own := t.was.snapshotModel().own()
		for i, r := range own.Lists {
			if strings.HasPrefix(r.Own.Addon, t.mark("")) {
				o := *r.Own
				o.Archived = ""
				own.Lists[i].Own = &o
			}
		}
		for route, list := range own.Fields {
			list = slices.Clone(list)
			for i, f := range list {
				if strings.HasPrefix(f.Own.Addon, t.mark("")) {
					o := *f.Own
					o.Archived = ""
					list[i].Own = &o
				}
			}
			own.Fields[route] = list
		}
		t.was.redefine(own, "")
	}
	return t
}
func (t *addonTrial) say(s addonStep) {
	if s.Do != "yours" && s.Do != "norole" || !slices.ContainsFunc(t.steps, func(x addonStep) bool {
		return x.Do == s.Do && x.What == s.What && x.Name == s.Name && x.Where == s.Where && x.Kind == s.Kind
	}) {
		t.steps = append(t.steps, s)
	}
}
func (t *addonTrial) mark(key string) string {
	return t.file.Addon + "/" + key
}

// listOf finds a list that this add-on made, also when it has another name now.
func (t *addonTrial) listOf(key string) *Resource {
	for i := range t.b.model {
		if r := &t.b.model[i]; r.Own != nil && r.Own.Addon == t.mark(key) {
			return r
		}
	}
	return nil
}

// route is where a word of the file leads: to a list of the file or to records
// of the application.
func (t *addonTrial) route(word string) string {
	if r := t.listOf(word); r != nil {
		return r.Route
	}
	return word
}
func (t *addonTrial) fieldOf(route, key string) *Field {
	for _, f := range t.b.snapshotModel().own().Fields[route] {
		if f.Own.Addon == t.mark(key) {
			return &f
		}
	}
	return nil
}

// name turns the key of a field into its name here. Other words are fields of
// the application.
func (t *addonTrial) name(route, word string) string {
	if f := t.fieldOf(route, word); f != nil {
		return f.Name
	}
	return word
}

var (
	// errPutAway is of a part that needs another one which an administrator put
	// away. The rest goes on without it.
	errPutAway = errors.New("it needs something that is in the archive")
	// errNotYet is of a part that has to wait for another one.
	errNotYet = errors.New("it needs something that this add-on does not bring")
)

// needs gives the name of a field that another one uses. The field can be part
// of the file and not be here yet, or not any more.
func (t *addonTrial) needs(route string, x Row) (string, error) {
	key, on := argString(x, "key"), argString(x, "on")
	f := t.fieldOf(route, key)
	if f != nil && f.Own.Archived == "" {
		return f.Name, nil
	}
	if t.kept[on+"/"+key] || !t.again && t.base.field(on, key) != nil {
		return "", errPutAway
	}
	return "", errNotYet
}

// known leaves out roles that this application does not have.
func (t *addonTrial) known(role string) bool {
	_, ok := t.b.config.Policies[role]
	return ok
}

// addonGroups are settings that say something together.
var addonGroups = [][]string{{"required", "needed", "when", "any"}, {"depends", "allows"}, {"lowest", "highest"}}

// groupOf has all settings that go along with one.
func groupOf(key string) []string {
	for _, g := range addonGroups {
		if slices.Contains(g, key) {
			return g
		}
	}
	return []string{key}
}

// changedKeys are the settings that differ from the version before. What the
// maker left alone stays as an administrator has it now.
func changedKeys(now, was Row, but ...[]string) [][]string {
	skip := slices.Concat(but...)
	keys := map[string]bool{}
	for key := range now {
		keys[key] = true
	}
	for key := range was {
		keys[key] = true
	}
	var out [][]string
	done := map[string]bool{}
	for _, key := range sortedKeys(keys) {
		if done[key] || slices.Contains(skip, key) || bytesEqual(now[key], was[key]) {
			continue
		}
		g := groupOf(key)
		for _, k := range g {
			done[k] = true
		}
		out = append(out, g)
	}
	return out
}

// picked takes some settings. One that is not there gets its usual value.
func picked(x Row, keys []string) Row {
	out := Row{}
	for _, key := range keys {
		out[key] = x[key]
	}
	return out
}

// addonCopy has the definitions of this moment.
func (a *Engine) addonCopy() *Engine {
	return &Engine{config: a.config, model: a.model, opt: a.opt, state: a.state, db: a.db, actor: a.actor, version: a.version, tries: true}
}

// asMade tells whether a part still has the settings that the version before
// gave it. Filling those in again, as it was before this trial, then changes
// nothing.
func (t *addonTrial) asMade(route, name string, in Row) bool {
	b := t.was.addonCopy()
	look := func() any {
		if name == "" {
			return b.resource(route).Own
		}
		for _, f := range b.snapshotModel().own().Fields[route] {
			if f.Name == name {
				return f
			}
		}
		return nil
	}
	was := encode(look())
	var e error
	if in["op"] = "change"; name == "" {
		in["list"] = route
		_, e = b.changeLists(in)
	} else {
		in["field"] = name
		_, e = b.changeOwn(in)
	}
	return e == nil && bytes.Equal(was, encode(look()))
}

func (t *addonTrial) lists() error {
	var list []func() error
	for _, l := range t.file.Lists {
		list = append(list, func() error { return t.list(l) })
	}
	return t.inTurn(list)
}

func (t *addonTrial) list(l Row) error {
	c := t.b.config.OwnFields.Lists
	key, was := argString(l, "key"), t.base.list(argString(l, "key"))
	name := argString(l, "name")
	r := t.listOf(key)
	if r == nil && was != nil && !t.again || r != nil && r.Own.Archived != "" && was != nil && !t.again {
		// An administrator put it away, and that stays so.
		t.say(addonStep{Do: "keep", What: "list", Name: name})
		return nil
	}
	drop := func(in Row) {
		if icon := argString(in, "icon"); !slices.Contains(c.Icons, icon) {
			delete(in, "icon")
		}
		if place := argString(in, "place"); !slices.Contains(c.Places, place) {
			delete(in, "place")
		}
	}
	if r == nil {
		in := maps.Clone(l)
		for _, word := range append([]string{"key"}, addonViewKeys...) {
			delete(in, word)
		}
		drop(in)
		if code := strings.ToUpper(argString(in, "code")); slices.ContainsFunc(t.b.model, func(r Resource) bool { return r.answersTo(code) }) {
			delete(in, "code")
		}
		if given, ok := in["roles"].(map[string]any); ok {
			kept := map[string]any{}
			for role, level := range given {
				if t.known(role) {
					kept[role] = level
				} else {
					t.say(addonStep{Do: "norole", What: "list", Name: name, Kind: role})
				}
			}
			in["roles"] = kept
		}
		in["op"] = "add"
		out, e := t.b.changeLists(in)
		if e != nil {
			return fmt.Errorf("%s: %w", cmp.Or(name, key), e)
		}
		route := argString(out, "list")
		if e = t.markList(route, key); e != nil {
			return e
		}
		t.fresh[route] = true
		t.say(addonStep{Do: "add", What: "list", Name: t.b.resource(route).Own.Name, route: route})
		return nil
	}
	if r.Own.Archived != "" {
		if _, e := t.b.changeLists(Row{"op": "restore", "list": r.Route}); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		t.back[r.Route] = true
		t.say(addonStep{Do: "restore", What: "list", Name: r.Own.Name, route: r.Route})
	}
	// A picture or heading that is not here counts as none.
	here := func(x Row, keys []string) Row {
		in := picked(x, keys)
		for key, have := range map[string][]string{"icon": c.Icons, "place": c.Places} {
			if text := argString(in, key); text != "" && !slices.Contains(have, text) {
				in[key] = ""
			}
		}
		return in
	}
	in, kept := Row{}, false
	for _, keys := range changedKeys(l, was, addonOnceKeys, addonViewKeys) {
		if was != nil && !t.asMade(r.Route, "", here(was, keys)) {
			kept = true
			continue
		}
		maps.Copy(in, here(l, keys))
	}
	if was == nil && in["name"] != nil && in["name"] != r.Own.Name {
		// It was gone for a while, and people know it by this name.
		delete(in, "name")
		delete(in, "one")
		kept = true
	}
	if o := r.Own; in["name"] != nil && argString(l, "one") == "" && o.One == singular(o.Name) {
		in["one"] = ""
	}
	if kept {
		t.say(addonStep{Do: "yours", What: "list", Name: r.Own.Name})
	}
	if len(in) == 0 {
		return nil
	}
	in["op"], in["list"] = "change", r.Route
	if _, e := t.b.changeLists(in); e != nil {
		return fmt.Errorf("%s: %w", name, e)
	}
	t.say(addonStep{Do: "change", What: "list", Name: t.b.resource(r.Route).Own.Name, route: r.Route})
	return nil
}

func (t *addonTrial) markList(route, key string) error {
	own := t.b.snapshotModel().own()
	for i := range own.Lists {
		if own.Lists[i].Route == route {
			o := *own.Lists[i].Own
			o.Addon = t.mark(key)
			own.Lists[i].Own = &o
		}
	}
	return t.b.redefine(own, "")
}

// setAside takes the name of a part that goes, so that something else can have
// it. The part gets it back in the archive.
func (t *addonTrial) setAside(lists, fields []Row) error {
	own := t.b.snapshotModel().own()
	for i, r := range own.Lists {
		if _, key, _ := strings.Cut(r.Own.Addon, "/"); r.Own.Archived == "" && r.Own.Addon == t.mark(key) && slices.ContainsFunc(lists, func(x Row) bool { return x["key"] == key }) {
			o := *r.Own
			t.aside[r.Route] = o.Name
			o.Name += asideMark
			own.Lists[i].Own = &o
		}
	}
	for _, x := range fields {
		route := t.route(argString(x, "on"))
		list := slices.Clone(own.Fields[route])
		for i, f := range list {
			if f.Own.Archived == "" && f.Own.Addon == t.mark(argString(x, "key")) {
				t.aside[f.Name] = f.Label
				list[i].Label += asideMark
			}
		}
		own.Fields[route] = list
	}
	return t.b.redefine(own, "")
}

// asideMark ends the name of a part that gave it up for a moment.
const asideMark = "\x00"

func (t *addonTrial) markField(route, name, key string) error {
	own := t.b.snapshotModel().own()
	list := slices.Clone(own.Fields[route])
	for i := range list {
		if list[i].Name == name {
			o := *list[i].Own
			o.Addon = t.mark(key)
			list[i].Own = &o
		}
	}
	own.Fields[route] = list
	return t.b.redefine(own, "")
}

// here writes the settings of a field with the names that count here. With
// strict, all that it needs has to be there.
func (t *addonTrial) here(file *AddonFile, route string, self *Field, in Row, strict bool) error {
	delete(in, "key")
	delete(in, "on")
	// find looks for a field of the file, by its key and then by its label.
	find := func(word string, label bool) Row {
		for _, by := range []string{"key", "label"} {
			for _, f := range file.Fields {
				if (by == "key" || label) && strings.EqualFold(argString(f, by), word) && t.route(argString(f, "on")) == route {
					return f
				}
			}
		}
		return nil
	}
	var wrong error
	name := func(word string, label bool) string {
		x := find(word, label)
		if x == nil {
			return word
		}
		if !strict {
			return t.name(route, argString(x, "key"))
		}
		name, e := t.needs(route, x)
		wrong = cmp.Or(wrong, e)
		return name
	}
	// An administrator can have given a choice another name, or taken it out.
	choice := func(f *Field, word string) (string, bool) {
		if f == nil || f.Own == nil || f.Own.Kind != "choice" {
			return word, true
		}
		word = renamedChoice(f, word)
		_, key, _ := strings.Cut(f.Own.Addon, "/")
		had := false
		for _, x := range t.base.fieldsCalled(key) {
			had = had || t.route(argString(x, "on")) == route && slices.ContainsFunc(choicesIn(x["choices"]), func(v string) bool { return renamedChoice(f, v) == word })
		}
		return word, !strict || !had || slices.Contains(f.Enum, word) && !slices.Contains(f.Own.Closed, word)
	}
	named := func(name string) *Field {
		for _, f := range t.b.snapshotModel().own().Fields[route] {
			if f.Name == name {
				return &f
			}
		}
		return nil
	}
	if to := argString(in, "to"); to != "" {
		if in["to"] = t.route(to); strict && file.list(to) != nil {
			if r := t.listOf(to); r == nil || r.Own.Archived != "" {
				return errPutAway
			}
		}
	}
	if by := argString(in, "depends"); by != "" {
		by = name(by, false)
		in["depends"] = by
		if allows, ok := in["allows"].(map[string]any); ok {
			next := map[string]any{}
			for word, v := range allows {
				word, there := choice(named(by), word)
				if !there {
					continue
				}
				if list, ok := v.([]any); ok {
					values := []any{}
					for _, one := range list {
						if text, there := choice(self, plain(one)); there {
							values = append(values, text)
						}
					}
					v = values
				}
				next[word] = v
			}
			in["allows"] = next
		}
	}
	if v := in["when"]; v != nil {
		var tests []automationTest
		if strictJSON(encode(v), &tests) != nil {
			return fmt.Errorf("the conditions are not complete")
		}
		for i := range tests {
			tests[i].Field = name(tests[i].Field, false)
			var values []string
			for _, word := range tests[i].Values {
				if text, there := choice(named(tests[i].Field), word); there {
					values = append(values, text)
				}
			}
			if len(values) == 0 && len(tests[i].Values) > 0 {
				wrong = cmp.Or(wrong, errPutAway)
			}
			tests[i].Values = values
		}
		var list []any
		json.Unmarshal(encode(tests), &list)
		in["when"] = list
	}
	if text := argString(in, "formula"); text != "" {
		in["formula"] = formulaLabel.ReplaceAllStringFunc(text, func(m string) string {
			word := strings.TrimSpace(m[1 : len(m)-1])
			if find(word, true) == nil {
				return m
			}
			return "[" + name(word, true) + "]"
		})
	}
	for _, key := range []string{"seen", "changed"} {
		if v, given := in[key]; given {
			in[key] = leaving(wordsIn(v), func(role string) bool { return !t.known(role) })
		}
	}
	return wrong
}

// fieldsCalled are the fields with one key, on whatever they stand.
func (x *AddonFile) fieldsCalled(key string) []Row {
	if x == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(x.Fields), func(f Row) bool { return f["key"] != key })
}
func choicesIn(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, one := range list {
		out = append(out, plain(one))
	}
	return out
}

// renamedChoice is what a choice is called by now.
func renamedChoice(f *Field, word string) string {
	for _, x := range f.Own.Renames {
		if x.From == word {
			word = x.To
		}
	}
	return word
}

// choices are those of a new version, with what people here added, took out or
// gave another name.
func (t *addonTrial) choices(f *Field, now, was Row) []any {
	read := func(in Row) []string {
		list, _ := in["choices"].([]any)
		out := []string{}
		for _, one := range list {
			out = append(out, renamedChoice(f, plain(one)))
		}
		return out
	}
	open := leaving(f.Enum, func(v string) bool { return slices.Contains(f.Own.Closed, v) })
	next, before := read(now), read(was)
	out := []any{}
	for _, v := range next {
		if slices.Contains(open, v) || !slices.Contains(before, v) {
			out = append(out, v)
		}
	}
	for _, v := range open {
		if !slices.Contains(next, v) && !slices.Contains(before, v) {
			out = append(out, v)
		}
	}
	return out
}

func (t *addonTrial) field(x Row) error {
	key, on, label := argString(x, "key"), argString(x, "on"), argString(x, "label")
	was := t.base.field(on, key)
	r := t.b.resource(t.route(on))
	if r == nil && t.file.list(on) != nil {
		// Its list is not there any more, because an administrator deleted it.
		return nil
	}
	if r == nil {
		return fmt.Errorf("this add-on is for %s, which this application does not have", on)
	}
	route := r.Route
	if r.Own != nil && r.Own.Archived != "" {
		return nil
	}
	f := t.fieldOf(route, key)
	if f == nil && was != nil && !t.again || f != nil && f.Own.Archived != "" && was != nil && !t.again {
		t.kept[on+"/"+key] = true
		t.say(addonStep{Do: "keep", What: "field", Name: label, Where: r.plural()})
		return nil
	}
	if f == nil {
		in := maps.Clone(x)
		if e := t.here(t.file, route, nil, in, true); errors.Is(e, errPutAway) {
			t.kept[on+"/"+key] = true
			t.say(addonStep{Do: "keep", What: "field", Name: label, Where: r.plural()})
			return nil
		} else if e != nil {
			return e
		}
		in["op"], in["resource"] = "add", route
		out, e := t.b.changeOwn(in)
		if e != nil {
			return e
		}
		if e = t.markField(route, argString(out, "field"), key); e != nil {
			return e
		}
		step := addonStep{Do: "add", What: "field", Name: label, Where: r.plural(), Kind: kindOf(argString(x, "kind")).label, route: route, field: argString(out, "field")}
		t.say(step)
		t.strangers(x, r)
		return nil
	}
	another := f.Own.Kind != argString(x, "kind") || f.Ref != t.route(argString(x, "to")) || x["personal"] == true && !f.Own.Personal ||
		f.Own.Kind == "formula" && f.money() && x["result"] == "number"
	for _, word := range addonFixedKeys {
		another = another || was != nil && !bytesEqual(x[word], was[word])
	}
	if another {
		return fmt.Errorf("this version makes another kind of field of it, and that needs another key")
	}
	if f.Own.Archived != "" {
		if _, e := t.b.changeOwn(Row{"op": "restore", "field": f.Name}); e != nil {
			return e
		}
		t.say(addonStep{Do: "restore", What: "field", Name: f.Label, Where: r.plural(), route: route, field: f.Name})
	}
	in, kept := Row{}, false
	for _, keys := range changedKeys(x, was, addonOnceKeys, addonFixedKeys, []string{"choices", "limited", "seen", "guarded", "changed"}) {
		if was != nil {
			made := picked(was, keys)
			if keys[0] == "description" && argString(was, "description") == "" && f.Description == was["label"] {
				// Without words of its own it has the name from before.
				made["description"] = was["label"]
			}
			if e := t.here(t.base, route, f, made, false); e != nil || !t.asMade(route, f.Name, made) {
				kept = true
				continue
			}
		}
		next := picked(x, keys)
		if e := t.here(t.file, route, f, next, true); errors.Is(e, errPutAway) {
			kept = true
			continue
		} else if e != nil {
			return e
		}
		maps.Copy(in, next)
	}
	if was == nil && in["label"] != nil && in["label"] != f.Label {
		// It was gone for a while, and people know it by this name.
		delete(in, "label")
		kept = true
	}
	if in["label"] != nil && argString(x, "description") == "" && f.Description == f.Label {
		in["description"] = ""
	}
	if !bytesEqual(x["choices"], was["choices"]) {
		in["choices"] = t.choices(f, x, was)
	}
	// A new version can keep a field from people, and never opens one up. Who
	// may see or change it is up to the administrator after that.
	for key, who := range map[string]string{"limited": "seen", "guarded": "changed"} {
		if x[key] == true && was[key] != true && !(key == "limited" && f.Own.Limited || key == "guarded" && f.Own.Guarded) {
			in[key], in[who] = true, leaving(wordsIn(x[who]), func(role string) bool { return !t.known(role) })
			t.strangers(Row{"label": f.Label, who: x[who]}, r)
		}
	}
	if kept {
		t.say(addonStep{Do: "yours", What: "field", Name: f.Label, Where: r.plural()})
	}
	if len(in) == 0 {
		return nil
	}
	in["op"], in["field"] = "change", f.Name
	if _, e := t.b.changeOwn(in); e != nil {
		return e
	}
	t.say(addonStep{Do: "change", What: "field", Name: f.Label, Where: r.plural(), route: route, field: f.Name})
	return nil
}

// strangers tells of roles for a field that this application does not have.
func (t *addonTrial) strangers(x Row, r *Resource) {
	for _, key := range []string{"seen", "changed"} {
		for _, role := range wordsIn(x[key]) {
			if !t.known(role) {
				t.say(addonStep{Do: "norole", What: "field", Name: argString(x, "label"), Where: r.plural(), Kind: role})
			}
		}
	}
}

// inTurn does what can be done, and tries the rest again as long as that helps.
// A calculation can come before the numbers that it needs.
func (t *addonTrial) inTurn(list []func() error) error {
	for len(list) > 0 {
		var left []func() error
		var first error
		for _, do := range list {
			if time.Now().After(t.until) {
				return fmt.Errorf("this takes too long, because the add-on is too large or too tangled")
			}
			config, model, said := t.b.config, t.b.model, len(t.steps)
			if e := do(); e != nil {
				// Half of it does not count.
				t.b.config, t.b.model, t.steps = config, model, t.steps[:said]
				if first == nil || errors.Is(first, errNotYet) {
					first = e
				}
				left = append(left, do)
			}
		}
		if len(left) == len(list) {
			return first
		}
		list = left
	}
	return nil
}

func (t *addonTrial) fields(gone []Row) error {
	// What another field needs comes first, and goes last.
	back := inNeed(gone)
	slices.Reverse(back)
	list := t.archiving(back, nil)
	for _, x := range inNeed(t.file.Fields) {
		list = append(list, func() error {
			if e := t.field(x); e != nil {
				return fmt.Errorf("%s: %w", cmp.Or(argString(x, "label"), argString(x, "key")), e)
			}
			return nil
		})
	}
	if e := t.inTurn(list); e != nil {
		return e
	}
	for _, l := range t.file.Lists {
		r := t.listOf(argString(l, "key"))
		if r == nil || r.Own.Archived != "" {
			continue
		}
		route := r.Route
		if t.fresh[route] {
			names := []string{}
			for _, x := range t.file.Fields {
				if t.route(argString(x, "on")) == route {
					names = append(names, t.name(route, argString(x, "key")))
				}
			}
			if _, e := t.b.changeOwn(Row{"op": "order", "resource": route, "fields": names}); e != nil {
				return e
			}
		}
		in := Row{}
		was := t.base.list(argString(l, "key"))
		if t.fresh[route] {
			was = nil
		}
		now := map[string]string{"opens": r.Own.Opens, "lanes": r.Own.Lanes, "day": r.Own.Day, "until": r.Own.Until}
		here := func(x Row, word string) string {
			text := argString(x, word)
			if word == "opens" && text == "list" {
				return ""
			} else if word == "opens" || text == "" {
				return text
			}
			return t.name(route, text)
		}
		for _, word := range addonViewKeys {
			if argString(l, word) == argString(was, word) {
				continue
			}
			if was != nil && now[word] != here(was, word) {
				t.say(addonStep{Do: "yours", What: "list", Name: r.Own.Name})
				continue
			}
			in[word] = here(l, word)
		}
		if len(in) > 0 {
			in["op"], in["list"] = "change", route
			if _, e := t.b.changeLists(in); e != nil {
				return fmt.Errorf("%s: %w", argString(l, "name"), e)
			}
			if !t.fresh[route] {
				t.say(addonStep{Do: "change", What: "list", Name: r.Own.Name, route: route})
			}
		}
	}
	return nil
}

// archiving has a step for each field that goes into the archive. What stands on
// a list goes and comes back with that list.
func (t *addonTrial) archiving(fields []Row, together map[string]bool) []func() error {
	var out []func() error
	for _, x := range fields {
		out = append(out, func() error {
			route := t.route(argString(x, "on"))
			f, r := t.fieldOf(route, argString(x, "key")), t.b.resource(route)
			if f == nil || f.Own.Archived != "" || together[route] || r == nil {
				return nil
			}
			// A list in the archive keeps its fields, except for one that this
			// version does not have any more.
			if t.aside[f.Name] == "" && r.Own != nil && r.Own.Archived != "" {
				return nil
			}
			_, e := t.b.changeOwn(Row{"op": "archive", "field": f.Name})
			// In a list that is in the archive, something from before can need it.
			// Then it stays there with that.
			stays := e != nil && r.Own != nil && r.Own.Archived != ""
			if e != nil && !stays {
				return e
			}
			if label, aside := t.aside[f.Name]; aside {
				own := t.b.snapshotModel().own()
				list := slices.Clone(own.Fields[route])
				list[slices.IndexFunc(list, func(x Field) bool { return x.Name == f.Name })].Label = label
				own.Fields[route], f.Label = list, label
				if e := t.b.redefine(own, ""); e != nil {
					return e
				}
			}
			if stays {
				return nil
			}
			t.say(addonStep{Do: "away", What: "field", Name: f.Label, Where: t.b.labelOf(route)})
			return nil
		})
	}
	return out
}

// away archives parts of the add-on together. Their records and values stay.
func (t *addonTrial) away(lists, fields []Row) error {
	together := map[string]bool{}
	for _, l := range lists {
		if r := t.listOf(argString(l, "key")); r != nil && r.Own.Archived == "" {
			together[r.Route] = true
		}
	}
	return t.inTurn(append(t.archiving(fields, together), func() error {
		own := t.b.snapshotModel().own()
		for i, r := range own.Lists {
			if !together[r.Route] {
				continue
			}
			if by := own.linking(t.b, r.Route, together); by != "" {
				return fmt.Errorf("%s: %s links to this list. Archive that field first", r.Own.Name, by)
			}
			o := *r.Own
			o.Archived = t.b.day(0)
			o.Name = cmp.Or(t.aside[r.Route], o.Name)
			own.Lists[i].Own = &o
			t.say(addonStep{Do: "away", What: "list", Name: o.Name})
		}
		return t.b.redefine(own, "")
	}))
}

// takeAway archives all that the add-on made, in one step. So parts that need
// each other are no reason to stay, and a large one goes as fast as a small one.
func (t *addonTrial) takeAway() error {
	own := t.b.snapshotModel().own()
	day := t.b.day(0)
	together := map[string]bool{}
	for _, l := range t.file.Lists {
		if r := t.listOf(argString(l, "key")); r != nil && r.Own.Archived == "" {
			together[r.Route] = true
		}
	}
	for _, route := range sortedKeys(own.Fields) {
		r := t.b.resource(route)
		if together[route] || r == nil || r.Own != nil && r.Own.Archived != "" {
			continue
		}
		list := slices.Clone(own.Fields[route])
		var goes []int
		var stays []Field
		for i, f := range list {
			if _, key, _ := strings.Cut(f.Own.Addon, "/"); f.Own.Addon == t.mark(key) && f.Own.Archived == "" && len(t.file.fieldsCalled(key)) > 0 {
				goes = append(goes, i)
			} else {
				stays = append(stays, f)
			}
		}
		for _, i := range goes {
			f := list[i]
			var uses []string
			for _, x := range stays {
				if x.Own.Archived == "" && slices.Contains(tokenPattern.FindAllString(x.Formula, -1), f.Name) {
					uses = append(uses, x.Label)
				}
			}
			if len(uses) > 0 {
				return fmt.Errorf("%s is part of the calculation of %s. Change that one first", f.Label, strings.Join(uses, " and "))
			}
			if uses = ruledBy(stays, f.Name); len(uses) > 0 {
				return fmt.Errorf("%s decides about %s. Change the rules of that one first", f.Label, strings.Join(uses, " and "))
			}
			o := *f.Own
			o.Archived = day
			list[i].Own = &o
			t.say(addonStep{Do: "away", What: "field", Name: f.Label, Where: t.b.labelOf(route)})
		}
		own.Fields[route] = list
	}
	for i, r := range own.Lists {
		if !together[r.Route] {
			continue
		}
		if by := own.linking(t.b, r.Route, together); by != "" {
			return fmt.Errorf("%s: %s links to this list. Archive that field first", r.Own.Name, by)
		}
		o := *r.Own
		o.Archived = day
		own.Lists[i].Own = &o
		t.say(addonStep{Do: "away", What: "list", Name: o.Name})
	}
	return t.b.redefine(own, "")
}

// inNeed puts a field after those that it needs, and leaves the order alone
// where that does not matter.
func inNeed(fields []Row) []Row {
	byKey, byLabel := map[string]int{}, map[string]int{}
	for i, x := range fields {
		on := argString(x, "on") + "/"
		byKey[on+strings.ToLower(argString(x, "key"))] = i
		byLabel[on+strings.ToLower(argString(x, "label"))] = i
	}
	var out []Row
	done := make([]bool, len(fields))
	var put func(int)
	put = func(i int) {
		if done[i] {
			return
		}
		done[i] = true
		x := fields[i]
		words := []string{argString(x, "depends")}
		for _, m := range formulaLabel.FindAllStringSubmatch(argString(x, "formula"), -1) {
			words = append(words, strings.TrimSpace(m[1]))
		}
		var tests []automationTest
		strictJSON(encode(x["when"]), &tests)
		for _, test := range tests {
			words = append(words, test.Field)
		}
		for _, word := range words {
			word = argString(x, "on") + "/" + strings.ToLower(word)
			if j, there := byKey[word]; there {
				put(j)
			} else if j, there := byLabel[word]; there {
				put(j)
			}
		}
		out = append(out, x)
	}
	for i := range fields {
		put(i)
	}
	return out
}

// add brings in the version of the file, whatever was there before.
func (t *addonTrial) add() error {
	if e := t.bring(); e != nil && strings.Contains(e.Error(), asideMark) {
		return errors.New(strings.ReplaceAll(e.Error(), asideMark, ""))
	} else if e != nil {
		return e
	}
	return nil
}

func (t *addonTrial) bring() error {
	if len(t.file.Lists) > 0 && t.b.config.OwnFields.Lists == nil {
		return fmt.Errorf("this application has no room for lists of your own")
	}
	var lists, fields []Row
	if t.base != nil {
		lists = slices.DeleteFunc(slices.Clone(t.base.Lists), func(x Row) bool { return t.file.list(argString(x, "key")) != nil })
		fields = slices.DeleteFunc(slices.Clone(t.base.Fields), func(x Row) bool {
			on := argString(x, "on")
			// What stands on a list goes with that list.
			return t.file.field(on, argString(x, "key")) != nil || t.base.list(on) != nil && t.file.list(on) == nil
		})
		// What goes makes room for something with the same name, and can be in
		// use until the rest has changed.
		if e := t.setAside(lists, fields); e != nil {
			return e
		}
	}
	if e := t.lists(); e != nil {
		return e
	}
	// A list that comes back has its fields from before.
	for route, list := range t.b.snapshotModel().own().Fields {
		r := t.b.resource(route)
		if r == nil || r.Own == nil || !t.back[route] {
			continue
		}
		_, on, _ := strings.Cut(r.Own.Addon, "/")
		for _, f := range list {
			if _, key, _ := strings.Cut(f.Own.Addon, "/"); f.Own.Addon == t.mark(key) && t.file.list(on) != nil && t.file.field(on, key) == nil && t.base.field(on, key) == nil {
				fields = append(fields, Row{"on": on, "key": key})
			}
		}
	}
	if e := t.fields(fields); e != nil {
		return e
	}
	if e := t.away(lists, fields); e != nil {
		return e
	}
	// No name keeps the mark of this trial.
	for _, r := range t.b.snapshotModel().own().Lists {
		if strings.Contains(r.Own.Name, asideMark) {
			return fmt.Errorf("this version cannot take the place of the one in use")
		}
	}
	for _, list := range t.b.snapshotModel().own().Fields {
		if slices.ContainsFunc(list, func(f Field) bool { return strings.Contains(f.Label, asideMark) }) {
			return fmt.Errorf("this version cannot take the place of the one in use")
		}
	}
	t.told()
	slices.SortStableFunc(t.steps, func(x, y addonStep) int {
		last := func(s addonStep) int { return slices.Index([]string{"away", "yours", "keep", "norole"}, s.Do) }
		return last(x) - last(y)
	})
	return nil
}

// changeAddons puts a file in the catalogue, and adds, renews or takes away an
// add-on. That is one version of the definitions, so all of it works or
// nothing changes.
func (a *Engine) changeAddons(in Row, got brought) (Row, error) {
	a = a.main()
	if a.config.OwnFields == nil {
		return nil, missing
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same add-ons. Change them in %s", *a.first.name.Load())
	}
	own := a.snapshotModel().own()
	own.Addons = maps.Clone(own.Addons)
	if own.Addons == nil {
		own.Addons = map[string]Addon{}
	}
	op, key := argString(in, "op"), argString(in, "addon")
	if op == "offer" || op == "bring" {
		var data []byte
		if text, ok := in["file"].(string); ok {
			data = []byte(strings.TrimPrefix(text, "\ufeff"))
		} else {
			data = encode(in["file"])
		}
		var file *AddonFile
		var e error
		if op == "offer" {
			file, e = readAddon(data)
		} else if file, e = got.file, got.wrong; e != nil || file == nil {
			e = cmp.Or(e, error(missing))
		} else {
			files, _ := a.addonFiles()
			e = a.takes(own.Addons, files, file.Addon, file.From.Key)
		}
		if e != nil {
			return nil, e
		}
		x, there := own.Addons[file.Addon]
		if op == "bring" && x.Offer != nil && file.Version < x.Offer.Version {
			return nil, fmt.Errorf("version %d of %s is here already", x.Offer.Version, x.Offer.Name)
		}
		if !there && len(own.Addons) >= mostAddons {
			return nil, fmt.Errorf("there is room for %d add-ons", mostAddons)
		}
		if x.Used != nil && file.Version <= x.Used.Version {
			return nil, fmt.Errorf("version %d of %s is here already", x.Used.Version, x.Used.Name)
		}
		if x.Offer != nil && file.Version == x.Offer.Version && !bytesEqual(file, x.Offer) {
			return nil, fmt.Errorf("version %d of %s is here already", x.Offer.Version, x.Offer.Name)
		}
		x.Offer = file
		own.Addons[file.Addon] = x
		if e = a.redefine(own, "Put "+file.Name+" in the catalogue of add-ons"); e != nil {
			return nil, e
		}
		return Row{"addon": file.Addon, "version": file.Version}, nil
	}
	files, _ := a.addonFiles()
	x := own.Addons[key]
	file := x.offered(files[key])
	if file == nil {
		return nil, missing
	}
	message := ""
	switch op {
	case "forget":
		if x.Offer == nil {
			return nil, missing
		}
		message = fmt.Sprintf("Take %s out of the catalogue of add-ons", x.Offer.Name)
		if x.Offer = nil; x.Used == nil {
			delete(own.Addons, key)
		} else {
			own.Addons[key] = x
		}
	case "install":
		if v, given := in["version"]; given && plain(v) != fmt.Sprint(file.Version) {
			return nil, fmt.Errorf("the catalogue has another version of %s by now. Look at it again", file.Name)
		}
		if sum := argString(in, "sum"); sum != "" && sum != file.sum() {
			// Another file can have the same number.
			return nil, fmt.Errorf("the catalogue has another version of %s by now. Look at it again", file.Name)
		}
		if x.active() && file.Version == x.Used.Version {
			return Row{"addon": key, "version": file.Version, "steps": []addonStep{}}, nil
		}
		t := a.tryAddon(file, x)
		if e := t.add(); e != nil {
			return nil, e
		}
		message = "Add the add-on " + file.Name
		if x.active() {
			message = fmt.Sprintf("Renew the add-on %s to version %d", file.Name, file.Version)
		}
		if x.Offer != nil && x.Offer.Version <= file.Version {
			x.Offer = nil
		}
		x.Used, x.Since, x.By, x.Removed = file, a.ownNow(), a.actor.User, ""
		addons := own.Addons
		own = t.b.snapshotModel().own()
		addons[key], own.Addons = x, addons
		if e := a.redefine(own, message); e != nil {
			return nil, e
		}
		return Row{"addon": key, "version": file.Version, "steps": t.steps}, nil
	case "remove":
		if !x.active() {
			return nil, missing
		}
		t := a.tryAddon(x.Used, x)
		if e := t.takeAway(); e != nil {
			return nil, e
		}
		message = "Take away the add-on " + x.Used.Name
		x.Removed = a.day(0)
		addons := own.Addons
		own = t.b.snapshotModel().own()
		addons[key], own.Addons = x, addons
	default:
		return nil, fmt.Errorf("expected offer, look, bring, forget, install or remove")
	}
	if e := a.redefine(own, message); e != nil {
		return nil, e
	}
	return Row{"addon": key}, nil
}

// addons describes the catalogue, and all that the open one would do.
func (a *Engine) addons(open ...string) Row {
	if a.policy != nil || a.main().config.OwnFields == nil {
		return nil
	}
	top := a.main()
	a = a.full().asMade()
	files, wrong := top.addonFiles()
	have := top.config.Addons
	names := map[string]bool{}
	for key := range files {
		names[key] = true
	}
	for key := range have {
		names[key] = true
	}
	list, first := []Row{}, ""
	if top.follower() {
		first = *top.first.name.Load()
	}
	var shown Row
	for _, key := range sortedKeys(names) {
		x := have[key]
		file := x.offered(files[key])
		if file == nil {
			continue
		}
		row := Row{"addon": key, "name": file.Name, "about": file.About, "author": file.Author, "version": file.Version, "lists": len(file.Lists), "fields": len(file.Fields),
			"active": x.active(), "newer": x.active() && file.Version > x.Used.Version, "removed": x.Removed, "since": x.Since, "by": a.userName(x.By), "own": x.Offer != nil && x.Offer.From == nil, "waits": x.Offer != nil, "from": nil, "sum": file.sum(), "used": 0, "opens": []Row{}}
		if x.Used != nil {
			row["used"] = x.Used.Version
		}
		if file.From != nil {
			// Only the operator can say that a name is right.
			row["from"] = Row{"list": file.From.List, "mark": MarketKeyMark(file.From.Key), "maker": top.opt.Market.maker(file.From.Key)}
		}
		if x.active() {
			opens := []Row{}
			for _, r := range top.model {
				if r.Own != nil && r.Own.Archived == "" && strings.HasPrefix(r.Own.Addon, key+"/") {
					opens = append(opens, Row{"list": r.Route, "name": r.Own.Name})
				}
			}
			row["opens"] = opens
		}
		list = append(list, row)
		if len(open) == 0 || open[0] != key {
			continue
		}
		shown = maps.Clone(row)
		for _, name := range []string{"adds", "addsNo", "removes", "removesNo"} {
			shown[name] = nil
		}
		for _, name := range []string{"addsOK", "removesOK"} {
			shown[name] = false
		}
		if first != "" {
			continue
		}
		tell := func(name string, do func(*addonTrial) error, file *AddonFile) {
			t := top.tryAddon(file, x)
			e := do(t)
			if e == nil {
				// The same checks as the real change, also on the records.
				s := top.snapshotModel().withOwn(t.b.snapshotModel().own())
				if e = top.distinct(s); e == nil {
					_, e = top.withSnapshot(s)
				}
			}
			shown[name+"OK"] = e == nil
			if e != nil {
				shown[name+"No"] = a.say(e.Error())
				return
			}
			shown[name] = append([]addonStep{}, t.steps...)
		}
		if !x.active() || file.Version > x.Used.Version {
			tell("adds", (*addonTrial).add, file)
		}
		if x.active() {
			tell("removes", (*addonTrial).takeAway, x.Used)
		}
	}
	broken := []Row{}
	for _, name := range sortedKeys(wrong) {
		broken = append(broken, Row{"file": name, "why": a.say(wrong[name].Error())})
	}
	lists, others := []Row{}, []Row{}
	for _, r := range top.model {
		n := 0
		for _, f := range r.Fields {
			if f.Own != nil {
				n++
			}
		}
		if r.Own != nil && r.Own.Archived == "" {
			lists = append(lists, Row{"route": r.Route, "name": r.Own.Name, "fields": n})
		} else if r.Own == nil && n > 0 {
			others = append(others, Row{"route": r.Route, "name": a.labelOf(r.Route), "fields": n})
		}
	}
	return Row{"addons": list, "open": shown, "broken": broken, "first": first, "ownLists": lists, "ownFields": others}
}

// makeAddon writes own lists and fields as a file for others. It has what an
// administrator made and no records.
func (a *Engine) makeAddon(name, author, about string, version int, routes []string) (*AddonFile, error) {
	a = a.main()
	if a.config.OwnFields == nil {
		return nil, missing
	}
	name = strings.Join(strings.Fields(name), " ")
	x := &AddonFile{Addon: plainName(name, 40), Name: name, Version: max(version, 1), Author: strings.TrimSpace(author), About: strings.Join(strings.Fields(about), " ")}
	if !addonName.MatchString(x.Addon) {
		return nil, fmt.Errorf("give the add-on a name that starts with a letter, such as Vehicles")
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("choose at least one list, or records with fields of your own")
	}
	free := func(text string, taken map[string]bool) string {
		base := cmp.Or(plainName(text, 30), "part")
		if base[0] < 'a' {
			base = "f_" + base
		}
		key := base
		for n := 2; taken[key]; n++ {
			key = fmt.Sprintf("%s_%d", base, n)
		}
		taken[key] = true
		return key
	}
	listKeys, taken := map[string]string{}, map[string]bool{}
	for _, r := range a.model {
		// The word of a list is never one of records of the application.
		taken[r.Route] = r.Own == nil
	}
	for _, route := range routes {
		r := a.resource(route)
		if !a.takesOwn(route) {
			return nil, fmt.Errorf("choose at least one list, or records with fields of your own")
		}
		if r.Own != nil && listKeys[route] == "" {
			listKeys[route] = free(r.Own.Name, taken)
		}
	}
	set := func(in Row, key string, v any) {
		switch v {
		case "", false, nil:
		default:
			in[key] = v
		}
	}
	for _, r := range a.model {
		if !slices.Contains(routes, r.Route) {
			continue
		}
		on := cmp.Or(listKeys[r.Route], r.Route)
		var fields []Field
		keys, used := map[string]string{}, map[string]bool{}
		for _, f := range r.Fields {
			if f.Own != nil {
				fields = append(fields, f)
				keys[f.Name] = free(f.Label, used)
			}
		}
		// Fields of the application keep their name.
		word := func(name string) string { return cmp.Or(keys[name], name) }
		if o := r.Own; o != nil {
			in := Row{"key": on, "name": o.Name, "one": o.One, "code": o.Code}
			for key, v := range map[string]string{"about": o.About, "icon": o.Icon, "place": o.Place, "opens": o.Opens} {
				set(in, key, v)
			}
			for key, v := range map[string]string{"lanes": o.Lanes, "day": o.Day, "until": o.Until} {
				set(in, key, word(v))
			}
			set(in, "shared", o.Shared)
			if len(o.Roles) > 0 {
				in["roles"] = o.Roles
			}
			x.Lists = append(x.Lists, in)
		}
		for _, f := range fields {
			o := f.Own
			in := Row{"key": keys[f.Name], "on": on, "label": f.Label, "kind": o.Kind}
			if f.Description != f.Label {
				set(in, "description", f.Description)
			}
			set(in, "group", o.Group)
			for key, v := range map[string]bool{"required": o.Required, "unique": f.Unique, "late": o.Late, "listed": o.Listed, "printed": o.Printed, "limited": o.Limited, "guarded": o.Guarded, "personal": o.Personal, "any": o.Any} {
				set(in, key, v)
			}
			if f.Ref != "" {
				to := a.resource(f.Ref)
				if in["to"] = cmp.Or(listKeys[f.Ref], f.Ref); to != nil && to.Own != nil && listKeys[f.Ref] == "" {
					return nil, fmt.Errorf("%s links to %s. Choose that list as well", f.Label, to.Own.Name)
				}
			}
			if o.Kind == "choice" {
				in["choices"] = leaving(f.Enum, func(v string) bool { return slices.Contains(o.Closed, v) })
			}
			if f.Formula != "" {
				in["formula"] = tokenPattern.ReplaceAllStringFunc(f.Formula, func(name string) string {
					if r.field(name) == nil {
						return name
					}
					return "[" + word(name) + "]"
				})
				if !f.money() {
					in["result"] = "number"
				}
			}
			for key, v := range map[string]*float64{"lowest": o.Lowest, "highest": o.Highest} {
				if v != nil {
					in[key] = *v
				}
			}
			if len(o.Seen) > 0 {
				in["seen"] = o.Seen
			}
			if len(o.Changed) > 0 {
				in["changed"] = o.Changed
			}
			if len(o.When) > 0 {
				tests := slices.Clone(o.When)
				for i := range tests {
					tests[i].Field = word(tests[i].Field)
				}
				in["when"] = tests
			}
			if o.Depends != "" {
				in["depends"] = word(o.Depends)
				if len(o.Allows) > 0 {
					in["allows"] = o.Allows
				}
			}
			x.Fields = append(x.Fields, in)
		}
	}
	// What this writes, another workspace can read.
	return readAddon(encode(x))
}

// addonsHTTP lists the catalogue, changes it and writes a file for others.
func (a *Engine) addonsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	if r.URL.Path != "/api/add-ons" || a.main().config.OwnFields == nil {
		return false
	}
	q := r.URL.Query()
	if r.Method == "GET" && q.Has("make") && editor && a.policy == nil {
		x, e := a.makeAddon(q.Get("name"), q.Get("author"), q.Get("about"), idIn(q.Get("version")), q["make"])
		if e != nil {
			result(w, nil, e)
			return true
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="`+x.Addon+`.json"`)
		w.Header().Set("Cache-Control", "no-store")
		out := json.NewEncoder(w)
		out.SetIndent("", "  ")
		out.SetEscapeHTML(false)
		out.Encode(x)
		return true
	}
	a.answerForms(w, r, editor, 4*mostAddonBytes, func() any {
		if q.Has("others") {
			return a.fromOthers(q.Get("others"))
		}
		return a.addons(q.Get("addon"))
	}, func(in Row) (Row, error) {
		got, _ := r.Context().Value(broughtMark{}).(brought)
		return a.changeAddons(in, got)
	})
	return true
}
