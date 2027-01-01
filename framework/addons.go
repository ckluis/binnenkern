package binnenkern

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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
	mostAddonBytes = 256 * 1024
	// addonFolder is where the application keeps its catalogue.
	addonFolder = "addons"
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

// readAddon reads a file and refuses one that is not complete.
func readAddon(data []byte) (*AddonFile, error) {
	if len(data) > mostAddonBytes {
		return nil, fmt.Errorf("an add-on can have %d kB at most", mostAddonBytes/1024)
	}
	var x AddonFile
	if e := strictJSON(data, &x); e != nil {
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
		for word := range in {
			if !slices.Contains(keys, word) {
				return fmt.Errorf("%s says %s, which this version does not know", key, word)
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
		if in["kind"] == "formula" && argString(in, "formula") == "" {
			return nil, fmt.Errorf("%s has no calculation", argString(in, "key"))
		}
	}
	return &x, nil
}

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
}

// addonTrial makes the changes on a copy that nobody else sees.
type addonTrial struct {
	b     *Engine
	file  *AddonFile
	base  *AddonFile
	again bool
	steps []addonStep
	fresh map[string]bool
}

func (a *Engine) tryAddon(file *AddonFile, x Addon) *addonTrial {
	b := &Engine{config: a.config, model: a.model, opt: a.opt, state: a.state, db: a.db, actor: a.actor, version: a.version, tries: true}
	return &addonTrial{b: b, file: file, base: x.Used, again: x.Used != nil && x.Removed != "", fresh: map[string]bool{}}
}
func (t *addonTrial) say(s addonStep) { t.steps = append(t.steps, s) }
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

// known leaves out roles that this application does not have.
func (t *addonTrial) known(role string) bool {
	_, ok := t.b.config.Policies[role]
	return ok
}

// changedKeys are the settings that differ from the version before. What the
// maker left alone stays as an administrator has it now.
func changedKeys(now, was Row, but ...[]string) Row {
	out := Row{}
	skip := slices.Concat(but...)
	for key, v := range now {
		if !slices.Contains(skip, key) && !bytesEqual(v, was[key]) {
			out[key] = v
		}
	}
	for key := range was {
		if _, still := now[key]; !still && !slices.Contains(skip, key) {
			if out[key] = nil; key == "needed" {
				out[key] = ""
			}
		}
	}
	return out
}

func (t *addonTrial) lists() error {
	c := t.b.config.OwnFields.Lists
	for _, l := range t.file.Lists {
		key, was := argString(l, "key"), t.base.list(argString(l, "key"))
		name := argString(l, "name")
		r := t.listOf(key)
		if r == nil && was != nil && !t.again || r != nil && r.Own.Archived != "" && was != nil && !t.again {
			// An administrator put it away, and that stays so.
			t.say(addonStep{Do: "keep", What: "list", Name: name})
			continue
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
			roles := map[string]string{}
			if given, ok := in["roles"].(map[string]any); ok {
				kept := map[string]any{}
				for role, level := range given {
					if t.known(role) {
						kept[role] = level
						if text := plain(level); text != "" && text != "none" {
							roles[role] = text
						}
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
			t.say(addonStep{Do: "add", What: "list", Name: t.b.resource(route).Own.Name, Roles: roles})
			continue
		}
		if r.Own.Archived != "" {
			if _, e := t.b.changeLists(Row{"op": "restore", "list": r.Route}); e != nil {
				return fmt.Errorf("%s: %w", name, e)
			}
			t.say(addonStep{Do: "restore", What: "list", Name: r.Own.Name})
		}
		in := changedKeys(l, was, addonOnceKeys, addonViewKeys)
		drop(in)
		if len(in) == 0 {
			continue
		}
		in["op"], in["list"] = "change", r.Route
		if _, e := t.b.changeLists(in); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		t.say(addonStep{Do: "change", What: "list", Name: t.b.resource(r.Route).Own.Name})
	}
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

// here writes the settings of a field with the names that count here.
func (t *addonTrial) here(route string, in Row) error {
	delete(in, "key")
	delete(in, "on")
	if to := argString(in, "to"); to != "" {
		in["to"] = t.route(to)
	}
	if by := argString(in, "depends"); by != "" {
		in["depends"] = t.name(route, by)
	}
	if v := in["when"]; v != nil {
		var tests []automationTest
		if strictJSON(encode(v), &tests) != nil {
			return fmt.Errorf("the conditions are not complete")
		}
		for i := range tests {
			tests[i].Field = t.name(route, tests[i].Field)
		}
		var list []any
		json.Unmarshal(encode(tests), &list)
		in["when"] = list
	}
	if text := argString(in, "formula"); text != "" {
		// A calculation names fields by their label or by their key.
		in["formula"] = formulaLabel.ReplaceAllStringFunc(text, func(m string) string {
			word := strings.TrimSpace(m[1 : len(m)-1])
			for _, f := range t.file.Fields {
				if t.route(argString(f, "on")) == route && (f["key"] == word || strings.EqualFold(argString(f, "label"), word)) {
					return "[" + t.name(route, argString(f, "key")) + "]"
				}
			}
			return m
		})
	}
	for _, key := range []string{"seen", "changed"} {
		if v, given := in[key]; given {
			in[key] = leaving(wordsIn(v), func(role string) bool { return !t.known(role) })
		}
	}
	return nil
}

// choices are those of a new version, with what people here added, took out or
// gave another name.
func (t *addonTrial) choices(f *Field, now, was Row) []any {
	renamed := func(word string) string {
		for _, x := range f.Own.Renames {
			if x.From == word {
				word = x.To
			}
		}
		return word
	}
	read := func(in Row) []string {
		list, _ := in["choices"].([]any)
		out := []string{}
		for _, one := range list {
			out = append(out, renamed(strings.Join(strings.Fields(plain(one)), " ")))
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
		t.say(addonStep{Do: "keep", What: "field", Name: label, Where: r.plural()})
		return nil
	}
	if f == nil {
		in := maps.Clone(x)
		if e := t.here(route, in); e != nil {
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
		step := addonStep{Do: "add", What: "field", Name: label, Where: r.plural(), Kind: kindOf(argString(x, "kind")).label}
		if own := t.fieldOf(route, key).Own; own.Limited {
			step.Roles = map[string]string{}
			for _, role := range own.Seen {
				step.Roles[role] = "read"
			}
		}
		t.say(step)
		return nil
	}
	for _, word := range addonFixedKeys {
		if was != nil && !bytesEqual(x[word], was[word]) {
			return fmt.Errorf("this version makes another kind of field of it, and that needs another key")
		}
	}
	in := changedKeys(x, was, addonOnceKeys, addonFixedKeys, []string{"choices", "seen", "changed"})
	if !bytesEqual(x["choices"], was["choices"]) {
		in["choices"] = t.choices(f, x, was)
	}
	// Who sees it only counts when that is new.
	if in["limited"] == true && !f.Own.Limited {
		in["seen"] = x["seen"]
	}
	if in["guarded"] == true && !f.Own.Guarded {
		in["changed"] = x["changed"]
	}
	if f.Own.Archived != "" {
		if _, e := t.b.changeOwn(Row{"op": "restore", "field": f.Name}); e != nil {
			return e
		}
		t.say(addonStep{Do: "restore", What: "field", Name: f.Label, Where: r.plural()})
	}
	if len(in) == 0 {
		return nil
	}
	if e := t.here(route, in); e != nil {
		return e
	}
	in["op"], in["field"] = "change", f.Name
	if _, e := t.b.changeOwn(in); e != nil {
		return e
	}
	t.say(addonStep{Do: "change", What: "field", Name: f.Label, Where: r.plural()})
	return nil
}

// inTurn does what can be done, and tries the rest again as long as that helps.
// A calculation can come before the numbers that it needs.
func inTurn[T any](list []T, do func(T) error) error {
	for len(list) > 0 {
		var left []T
		var first error
		for _, x := range list {
			if e := do(x); e != nil {
				first = cmp.Or(first, e)
				left = append(left, x)
			}
		}
		if len(left) == len(list) {
			return first
		}
		list = left
	}
	return nil
}

func (t *addonTrial) fields() error {
	e := inTurn(t.file.Fields, func(x Row) error {
		if e := t.field(x); e != nil {
			return fmt.Errorf("%s: %w", cmp.Or(argString(x, "label"), argString(x, "key")), e)
		}
		return nil
	})
	if e != nil {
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
		for _, word := range addonViewKeys {
			if text := argString(l, word); text != argString(was, word) {
				if in[word] = text; word != "opens" && text != "" {
					in[word] = t.name(route, text)
				}
			}
		}
		if len(in) > 0 {
			in["op"], in["list"] = "change", route
			if _, e := t.b.changeLists(in); e != nil {
				return fmt.Errorf("%s: %w", argString(l, "name"), e)
			}
		}
	}
	return nil
}

// away archives parts of the add-on together. Their records and values stay.
func (t *addonTrial) away(lists, fields []Row) error {
	together := map[string]bool{}
	for _, l := range lists {
		if r := t.listOf(argString(l, "key")); r != nil && r.Own.Archived == "" {
			together[r.Route] = true
		}
	}
	e := inTurn(fields, func(x Row) error {
		route := t.route(argString(x, "on"))
		f := t.fieldOf(route, argString(x, "key"))
		// What stands on a list goes and comes back with that list.
		if f == nil || f.Own.Archived != "" || together[route] {
			return nil
		}
		if _, e := t.b.changeOwn(Row{"op": "archive", "field": f.Name}); e != nil {
			return e
		}
		t.say(addonStep{Do: "away", What: "field", Name: f.Label, Where: t.b.labelOf(route)})
		return nil
	})
	if e != nil || len(together) == 0 {
		return e
	}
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
		own.Lists[i].Own = &o
		t.say(addonStep{Do: "away", What: "list", Name: o.Name})
	}
	return t.b.redefine(own, "")
}

// add brings in the version of the file, whatever was there before.
func (t *addonTrial) add() error {
	if len(t.file.Lists) > 0 && t.b.config.OwnFields.Lists == nil {
		return fmt.Errorf("this application has no room for lists of your own")
	}
	if e := t.lists(); e != nil {
		return e
	}
	if e := t.fields(); e != nil {
		return e
	}
	if t.base == nil {
		return nil
	}
	gone := func(list []Row, now func(Row) Row) []Row {
		return slices.DeleteFunc(slices.Clone(list), func(x Row) bool { return now(x) != nil })
	}
	return t.away(gone(t.base.Lists, func(x Row) Row { return t.file.list(argString(x, "key")) }),
		gone(t.base.Fields, func(x Row) Row { return t.file.field(argString(x, "on"), argString(x, "key")) }))
}

// changeAddons puts a file in the catalogue, and adds, renews or takes away an
// add-on. That is one version of the definitions, so all of it works or
// nothing changes.
func (a *Engine) changeAddons(in Row) (Row, error) {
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
	if op == "offer" {
		var data []byte
		if text, ok := in["file"].(string); ok {
			data = []byte(strings.TrimPrefix(text, "\ufeff"))
		} else {
			data = encode(in["file"])
		}
		file, e := readAddon(data)
		if e != nil {
			return nil, e
		}
		x, there := own.Addons[file.Addon]
		if !there && len(own.Addons) >= mostAddons {
			return nil, fmt.Errorf("there is room for %d add-ons", mostAddons)
		}
		if x.Used != nil && file.Version <= x.Used.Version {
			return nil, fmt.Errorf("version %d of %s is here already", x.Used.Version, x.Used.Name)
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
		if e := t.away(x.Used.Lists, x.Used.Fields); e != nil {
			return nil, e
		}
		message = "Take away the add-on " + x.Used.Name
		x.Removed = a.day(0)
		addons := own.Addons
		own = t.b.snapshotModel().own()
		addons[key], own.Addons = x, addons
	default:
		return nil, fmt.Errorf("expected offer, forget, install or remove")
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
			"active": x.active(), "newer": x.active() && file.Version > x.Used.Version, "removed": x.Removed, "since": x.Since, "by": a.userName(x.By), "own": x.Offer != nil, "used": 0, "opens": []Row{}}
		if x.Used != nil {
			row["used"] = x.Used.Version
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
		if first != "" {
			continue
		}
		tell := func(name string, do func(*addonTrial) error, file *AddonFile) {
			t := top.tryAddon(file, x)
			if e := do(t); e != nil {
				shown[name+"No"] = a.say(e.Error())
				return
			}
			shown[name] = append([]addonStep{}, t.steps...)
		}
		if !x.active() || file.Version > x.Used.Version {
			tell("adds", (*addonTrial).add, file)
		}
		if x.active() {
			tell("removes", func(t *addonTrial) error { return t.away(x.Used.Lists, x.Used.Fields) }, x.Used)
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
				in["allows"] = o.Allows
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
	a.answerForms(w, r, editor, 4*mostAddonBytes, func() any { return a.addons(q.Get("addon")) }, a.changeAddons)
	return true
}
