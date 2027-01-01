package binnenkern

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// OwnLists lets an administrator add whole lists while the application runs,
// such as the vehicles or the contracts of a business. Such a list is a
// resource like any other. The API, search, filters, groups, import, export,
// files, discussions and the history know it.
//
// The application draws all of them with pages/_list/index.html and
// pages/_list/[id].html, where :list stands for the name of the resource.
type OwnLists struct {
	// Places are the headings of the menu that a list can stand under.
	Places []string `json:"Places,omitempty"`
	// Icons are the pictures that the application has for one.
	Icons []string `json:"Icons,omitempty"`
}

// OwnList is what an administrator chose for a list of their own.
type OwnList struct {
	// Name is for the list and One for a record in it, such as Vehicles and
	// Vehicle.
	Name string `json:"name"`
	One  string `json:"one"`
	// Code starts the number of a record, such as VEH-12.
	Code  string `json:"code"`
	About string `json:"about,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Place string `json:"place,omitempty"`
	// Roles says what each role may do: read, write, or work with its own
	// records alone. A role that is missing here does not know the list.
	Roles map[string]string `json:"roles,omitempty"`
	// Opens is board or calendar when the list does not open as a table. Lanes
	// is the field that divides a board, and Day and Until are the first and the
	// last day of a record in a calendar.
	Opens string `json:"opens,omitempty"`
	Lanes string `json:"lanes,omitempty"`
	Day   string `json:"day,omitempty"`
	Until string `json:"until,omitempty"`
	// Shared lists are the same in every company.
	Shared bool   `json:"shared,omitempty"`
	Since  string `json:"since"`
	By     int    `json:"by,omitempty"`
	// Archived is the day the list was put away with all its records.
	Archived string `json:"archived,omitempty"`
	// Addon says which add-on made it, and what it is called there, such as
	// vehicles/garages.
	Addon string `json:"addon,omitempty"`
}

const (
	mostOwnLists = 100
	// listPages is where the application keeps the pages for all of them. No
	// address leads there.
	listPages = "_list"
)

// custom is everything that an administrator made. It stays with the data, so
// a new version of the application leaves it alone.
type custom struct {
	Fields  map[string][]Field `json:"fields,omitempty"`
	Lists   []Resource         `json:"lists,omitempty"`
	Layouts map[string]Layout  `json:"layouts,omitempty"`
	Designs map[string]Design  `json:"designs,omitempty"`
	Addons  map[string]Addon   `json:"addons,omitempty"`
}

func (c custom) empty() bool {
	return len(c.Fields)+len(c.Lists)+len(c.Layouts)+len(c.Designs)+len(c.Addons) == 0
}

// same compares what two companies that keep files have.
func (c custom) same(d custom) bool {
	return c.empty() && d.empty() || bytes.Equal(encode(c), encode(d))
}

// custom and keepCustom read and write what a store in a file holds. With
// PostgreSQL it is part of the stored definitions.
func (s *State) custom() custom { return custom{s.Own, s.OwnLists, s.Layouts, s.Designs, s.Addons} }
func (s *State) keepCustom(c custom) {
	s.Own, s.OwnLists, s.Layouts, s.Designs, s.Addons = c.Fields, c.Lists, c.Layouts, c.Designs, c.Addons
}

// The names of an own list are ones that the application cannot use, so a later
// version never brings the same.
var (
	ownRoute  = regexp.MustCompile(`^x_[a-z0-9_]+$`)
	ownPrefix = regexp.MustCompile(`^x[0-9][a-z0-9]$`)
	ownCode   = regexp.MustCompile(`^[A-Z]{3}$`)
)

func isOwnList(route string) bool { return ownRoute.MatchString(route) }

// code starts the number of a record, such as INV.
func (r Resource) code() string {
	if r.Own != nil {
		return r.Own.Code
	}
	return strings.ToUpper(r.prefix())
}

// answersTo tells whether a number that starts like this can be a record of r.
func (r Resource) answersTo(code string) bool {
	return strings.EqualFold(r.prefix(), code) || r.Own != nil && strings.EqualFold(r.Own.Code, code)
}

// plural names the records of a list.
func (r Resource) plural() string {
	if r.Own != nil {
		return r.Own.Name
	}
	if r.many != "" {
		return r.many
	}
	return label(r.Route)
}

// labelOf gives the name of a list, and reads any other word like label.
// said writes a value on a page. A field that a role cannot see is empty.
func (a *Engine) said(value any) string {
	if value == nil {
		return ""
	}
	return a.labelOf(fmt.Sprint(value))
}
func (a *Engine) labelOf(word string) string {
	if isOwnList(word) {
		if r := a.main().resource(word); r != nil {
			name, _ := a.words().own(r.plural())
			return name
		}
	}
	return a.word(word)
}

// inside writes a name in the middle of a sentence. NDAs stay NDAs.
func inside(name string) string {
	first, size := utf8.DecodeRuneInString(name)
	if next, _ := utf8.DecodeRuneInString(name[size:]); unicode.IsUpper(next) {
		return name
	}
	return string(unicode.ToLower(first)) + name[size:]
}

// midSentence writes the name of a list in a sentence, in the language of the reader.
func (a *Engine) midSentence(name string) string { return inside(a.word(name)) }

// base gives the fields that every own list starts with.
func (o *OwnList) base(prefix string, people *Resource) []Field {
	yes := any(true)
	out := []Field{
		{Name: prefix + "_id", Key: "id", Label: o.One + " ID", Type: "integer", Description: "Stable record identifier."},
		{Name: prefix + "_version", Key: "version", Label: "Record version", Type: "integer", Description: "Send this revision when editing. A stale revision returns HTTP 409."},
		{Name: prefix + "_name", Key: "name", Label: "Name", Type: "string", Description: "What people call it.", Limit: 160},
		{Name: prefix + "_active", Key: "active", Label: "In use", Type: "boolean", Description: "Records that are not in use stay, and nobody can choose them any more.", Default: yes},
	}
	if people != nil {
		out = append(out, Field{Name: prefix + "_" + people.prefix() + "_fk", Key: "owner", Ref: people.Route, Label: "Owner", Type: "integer", Description: "Who looks after it.", Default: "$me"})
	}
	return out
}

// owner names the field with the person that a record of an own list belongs to.
func (r Resource) owner() string {
	if f := r.byKey("owner"); f != nil && r.Own != nil {
		return f.Name
	}
	return ""
}

// lists are the own lists in the order of the menu, without their added fields.
func (s Snapshot) lists() []Resource {
	var out []Resource
	for _, r := range s.Model {
		if r.Own != nil {
			r.Fields = slices.DeleteFunc(slices.Clone(r.Fields), func(f Field) bool { return f.Own != nil })
			out = append(out, r)
		}
	}
	return out
}

func leaving(list []string, gone func(string) bool) []string {
	return slices.DeleteFunc(slices.Clone(list), gone)
}

// setKey changes one entry of a map that others may be reading.
func setKey[V any](m *map[string]V, key string, v V) {
	next := maps.Clone(*m)
	if next == nil {
		next = map[string]V{}
	}
	next[key] = v
	*m = next
}
func dropOwn[V any](m *map[string]V) {
	if !slices.ContainsFunc(slices.Collect(maps.Keys(*m)), isOwnList) {
		return
	}
	next := maps.Clone(*m)
	maps.DeleteFunc(next, func(key string, _ V) bool { return isOwnList(key) })
	*m = next
}

// withoutLists takes the own lists out of the definitions, with everything that
// withLists says about them.
func (s *Snapshot) withoutLists() {
	s.Model = slices.DeleteFunc(slices.Clone(s.Model), func(r Resource) bool { return r.Own != nil })
	c := &s.Config
	c.Listed = nil
	dropOwn(&c.Presentation)
	dropOwn(&c.Views)
	dropOwn(&c.Imports)
	dropOwn(&c.DefaultSort)
	if d := c.Discussions; d != nil {
		held := *d
		dropOwn(&held.Owners)
		c.Discussions = &held
	}
	if d := c.Companies; d != nil {
		held := *d
		held.Shared = leaving(d.Shared, isOwnList)
		c.Companies = &held
	}
	if len(c.Policies) == 0 {
		return
	}
	policies := maps.Clone(c.Policies)
	for role, p := range policies {
		for _, list := range []*[]string{&p.Shared, &p.Pages, &p.Create, &p.Edit, &p.Merge, &p.Notes} {
			if slices.ContainsFunc(*list, isOwnList) {
				*list = leaving(*list, isOwnList)
			}
		}
		dropOwn(&p.Owner)
		dropOwn(&p.Hidden)
		policies[role] = p
	}
	c.Policies = policies
}

// withLists adds own lists to definitions that have none.
func (s *Snapshot) withLists(lists []Resource) {
	c := &s.Config
	for _, r := range lists {
		r.Fields = slices.Clone(r.Fields)
		s.Model = append(s.Model, r)
		p, o := r.prefix(), r.Own
		setKey(&c.Listed, r.Route, *o)
		show := Presentation{Title: p + "_name", Views: []string{"active", "archived"}, List: []string{p + "_name"}, Columns: []string{p + "_name", p + "_active"}, Quick: []string{p + "_name"}, Later: []string{p + "_active"}, Inline: []string{p + "_name", p + "_active"}}
		in := Import{Label: "Import " + inside(o.Name), Fields: []string{p + "_name", p + "_active"}}
		if owner := r.owner(); owner != "" {
			show.List, show.Columns, show.Inline, in.Fields = append(show.List, owner), append(show.Columns, owner), append(show.Inline, owner), append(in.Fields, owner)
			if c.Discussions != nil {
				setKey(&c.Discussions.Owners, r.Route, owner)
			}
		}
		if o.Archived != "" {
			show.Quick, show.Inline = nil, nil
		} else {
			setKey(&c.Imports, r.Route, in)
		}
		setKey(&c.Presentation, r.Route, show)
		setKey(&c.DefaultSort, r.Route, map[string]string{"": p + "_name"})
		setKey(&c.Views, r.Route, map[string][]Condition{
			"active":   {{Field: p + "_active", Op: "eq", Values: []string{"true"}}},
			"archived": {{Field: p + "_active", Op: "eq", Values: []string{"false"}}},
		})
		if o.Shared && c.Companies != nil {
			c.Companies.Shared = append(slices.Clone(c.Companies.Shared), r.Route)
		}
		if o.Archived != "" {
			continue
		}
		for role, may := range o.Roles {
			q, known := c.Policies[role]
			if !known {
				continue
			}
			add := func(list *[]string) { *list = append(slices.Clone(*list), r.Route) }
			if len(q.Pages) > 0 {
				add(&q.Pages)
			}
			if may == "own" {
				setKey(&q.Owner, r.Route, r.owner())
			} else {
				add(&q.Shared)
			}
			if may != "read" {
				add(&q.Create)
				add(&q.Edit)
				add(&q.Notes)
			}
			setKey(&c.Policies, role, q)
		}
	}
}

// bare are the definitions of the application alone. Whether an empty list was
// ever written down makes no difference.
func (s Snapshot) bare() Snapshot {
	s = s.withOwn(custom{})
	c := &s.Config
	for role, p := range c.Policies {
		for _, list := range []*[]string{&p.Shared, &p.Pages, &p.Create, &p.Edit, &p.Merge, &p.Notes} {
			if len(*list) == 0 {
				*list = nil
			}
		}
		if len(p.Owner) == 0 {
			p.Owner = nil
		}
		// withOwn made this map, so nobody else reads it.
		c.Policies[role] = p
	}
	if len(c.Views) == 0 {
		c.Views = nil
	}
	if len(c.DefaultSort) == 0 {
		c.DefaultSort = nil
	}
	if d := c.Discussions; d != nil && len(d.Owners) == 0 {
		d.Owners = nil
	}
	return s
}

// checkOwnLists keeps the names of the application and those of an
// administrator apart.
func (a *Engine) checkOwnLists() error {
	may := a.config.OwnFields != nil && a.config.OwnFields.Lists != nil
	codes := map[string]bool{}
	for route := range a.config.Listed {
		if r := a.resource(route); r == nil || r.Own == nil {
			return fmt.Errorf("only an administrator can add the list %s", route)
		}
	}
	for _, r := range a.model {
		if r.Own == nil {
			if isOwnList(r.Route) || ownPrefix.MatchString(r.prefix()) {
				return fmt.Errorf("%s has a name that is kept for the lists of an administrator", r.Route)
			}
			continue
		}
		o := r.Own
		if !may || !isOwnList(r.Route) || !ownPrefix.MatchString(r.prefix()) || o.Name == "" || o.One == "" || !ownCode.MatchString(o.Code) || codes[o.Code] {
			return fmt.Errorf("invalid list %s", r.Route)
		}
		codes[o.Code] = true
		for role, level := range o.Roles {
			if !slices.Contains([]string{"read", "write", "own"}, level) || level == "own" && r.owner() == "" {
				return fmt.Errorf("invalid right %q of %s to %s", level, role, r.Route)
			}
		}
	}
	return nil
}

// shelved lists the own lists that are put away.
func (a *Engine) shelved() []string {
	var out []string
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived != "" {
			out = append(out, r.Route)
		}
	}
	return out
}

// takesOwn tells whether an administrator can add fields to a list.
func (a *Engine) takesOwn(route string) bool {
	c := a.config.OwnFields
	r := a.resource(route)
	return c != nil && r != nil && (slices.Contains(c.Resources, route) || r.Own != nil && r.Own.Archived == "")
}

// pageFolder is where the pages of a list are. All own lists have the same.
func pageFolder(name string) string {
	if isOwnList(name) {
		return listPages
	}
	return name
}

// changeLists is what the page with own lists asks for.
func (a *Engine) changeLists(in Row) (Row, error) {
	a = a.main()
	c := a.config.OwnFields
	if c == nil || c.Lists == nil {
		return nil, missing
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same lists. Change them in %s", *a.first.name.Load())
	}
	own := a.snapshotModel().own()
	op, route, message := argString(in, "op"), argString(in, "list"), ""
	at := slices.IndexFunc(own.Lists, func(r Resource) bool { return r.Route == route })
	if at < 0 && op != "add" && op != "order" {
		return nil, missing
	}
	switch op {
	case "add":
		if len(own.Lists) >= mostOwnLists {
			return nil, fmt.Errorf("there is room for %d lists of your own, with the archived ones", mostOwnLists)
		}
		o := &OwnList{Since: a.now().UTC().Format(time.RFC3339), By: a.actor.User}
		if e := a.describeList(o, "", in, true); e != nil {
			return nil, e
		}
		people := a.resource(a.config.IdentityResource)
		prefix := a.freePrefix()
		if prefix == "" {
			return nil, fmt.Errorf("there is no room for another list")
		}
		route = a.freeRoute(o.Name)
		own.Lists = append(own.Lists, Resource{Route: route, Alias: route, Table: route + "_" + prefix, Fields: o.base(prefix, people), Own: o})
		message = "Add the list " + o.Name
	case "change":
		r := own.Lists[at]
		if r.Own.Archived != "" {
			return nil, fmt.Errorf("take %s back into use first", r.Own.Name)
		}
		o := *r.Own
		if e := a.describeList(&o, route, in, false); e != nil {
			return nil, e
		}
		r.Own, r.Fields = &o, slices.Clone(r.Fields)
		r.field(r.prefix() + "_id").Label = o.One + " ID"
		own.Lists[at] = r
		message = "Change the list " + o.Name
	case "archive", "restore":
		r := own.Lists[at]
		o := *r.Own
		if (op == "archive") == (o.Archived != "") {
			return a.listRow(*a.resource(route)), nil
		}
		if op == "archive" {
			if by := own.linking(a, route, nil); by != "" {
				return nil, fmt.Errorf("%s links to this list. Archive that field first", by)
			}
			o.Archived, message = a.day(0), "Archive the list "+o.Name
		} else {
			o.Archived, message = "", "Take the list "+o.Name+" back into use"
			if e := a.freeName(o.Name, route); e != nil {
				return nil, e
			}
		}
		r.Own = &o
		own.Lists[at] = r
	case "delete":
		r := own.Lists[at]
		switch {
		case r.Own.Archived == "":
			return nil, fmt.Errorf("archive %s before you delete it", r.Own.Name)
		case a.state.last(route) > 0 || a.state.Sequences[route] > 0:
			return nil, fmt.Errorf("%s has or had records, so it stays in the archive", r.Own.Name)
		case len(a.state.Companies) > 0:
			return nil, fmt.Errorf("another company can have records in %s, so it stays in the archive", r.Own.Name)
		}
		for from, list := range own.Fields {
			for _, f := range list {
				if f.Ref == route && from != route {
					return nil, fmt.Errorf("delete the field %s of %s first, which links to this list", f.Label, inside(a.labelOf(from)))
				}
			}
		}
		own.Lists = slices.Delete(own.Lists, at, at+1)
		delete(own.Fields, route)
		delete(own.Layouts, route)
		message = "Delete the list " + r.Own.Name
	case "order":
		names := wordsIn(in["lists"])
		place := func(r Resource) int {
			if i := slices.Index(names, r.Route); i >= 0 {
				return i
			}
			return len(names)
		}
		slices.SortStableFunc(own.Lists, func(x, y Resource) int { return place(x) - place(y) })
		message = "Order the lists"
	default:
		return nil, fmt.Errorf("expected add, change, order, archive, restore or delete")
	}
	if e := a.redefine(own, message); e != nil {
		return nil, e
	}
	if r := a.resource(route); r != nil {
		return a.listRow(*r), nil
	}
	return Row{"list": route}, nil
}

// linking names a field in use that points at a list from somewhere else, but
// not from a list that goes away together with it.
func (c custom) linking(a *Engine, route string, together map[string]bool) string {
	for from, list := range c.Fields {
		if r := a.resource(from); from == route || together[from] || r == nil || r.Own != nil && r.Own.Archived != "" {
			continue
		}
		for _, f := range list {
			if f.Ref == route && f.Own.Archived == "" {
				return f.Label + " of " + inside(a.labelOf(from))
			}
		}
	}
	return ""
}

// describeList reads what somebody filled in about a list. What the input does
// not name stays as it is.
func (a *Engine) describeList(o *OwnList, route string, in Row, fresh bool) error {
	for _, x := range []struct {
		key   string
		limit int
		to    *string
	}{{"name", 40, &o.Name}, {"one", 40, &o.One}, {"about", 200, &o.About}, {"icon", 40, &o.Icon}, {"place", 60, &o.Place}, {"code", 3, &o.Code}} {
		v, given := in[x.key]
		if !given {
			continue
		}
		text, ok := v.(string)
		text = strings.Join(strings.Fields(text), " ")
		if !ok && v != nil || utf8.RuneCountInString(text) > x.limit || strings.ContainsFunc(text, unicode.IsControl) {
			return fmt.Errorf("the %s can have %d characters at most", x.key, x.limit)
		}
		*x.to = text
	}
	letter := func(text string) bool { return strings.ContainsFunc(text, unicode.IsLetter) }
	if !letter(o.Name) {
		return fmt.Errorf("give the list a name, such as Vehicles")
	}
	if o.One == "" {
		o.One = singular(o.Name)
	}
	if !letter(o.One) {
		return fmt.Errorf("say what one record is called, such as Vehicle")
	}
	if e := a.freeName(o.Name, route); e != nil {
		return e
	}
	if e := a.describeViews(o, route, in); e != nil {
		return e
	}
	c := a.config.OwnFields.Lists
	if o.Icon != "" && !slices.Contains(c.Icons, o.Icon) {
		return fmt.Errorf("there is no picture %s", o.Icon)
	}
	if o.Place != "" && !slices.Contains(c.Places, o.Place) {
		return fmt.Errorf("there is no heading %s in the menu", o.Place)
	}
	used := func(code string) bool {
		return slices.ContainsFunc(a.model, func(r Resource) bool { return r.Route != route && r.answersTo(code) })
	}
	if o.Code = strings.ToUpper(o.Code); o.Code == "" {
		o.Code = freeCode(o.One, used)
	}
	if !ownCode.MatchString(o.Code) {
		return fmt.Errorf("numbers start with three letters, such as VEH")
	}
	if used(o.Code) {
		return fmt.Errorf("numbers that start with %s belong to other records already", o.Code)
	}
	if v, given := in["roles"]; given {
		o.Roles = nil
		levels, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("say for each role whether it can read, write or own")
		}
		for role, level := range levels {
			text := fmt.Sprint(level)
			if _, known := a.config.Policies[role]; !known {
				return fmt.Errorf("there is no role %s", role)
			}
			switch {
			case text == "" || text == "none":
				continue
			case text == "own" && a.config.IdentityResource == "" || !slices.Contains([]string{"read", "write", "own"}, text):
				return fmt.Errorf("a role can read, write or own, and not %s", text)
			}
			if o.Roles == nil {
				o.Roles = map[string]string{}
			}
			o.Roles[role] = text
		}
	}
	if v, given := in["shared"]; given && fresh && a.config.Companies != nil {
		o.Shared = v == true || v == "true" || v == "on"
	}
	return nil
}

func (a *Engine) freeName(name, route string) error {
	for _, r := range a.model {
		if r.Route != route && strings.EqualFold(r.plural(), name) && (r.Own == nil || r.Own.Archived == "") {
			return fmt.Errorf("there is a list called %s already", r.plural())
		}
	}
	return nil
}

// singular guesses what one of them is called. People can write it down.
func singular(name string) string {
	switch lower := strings.ToLower(name); {
	case strings.HasSuffix(lower, "ies") && len(name) > 4:
		return name[:len(name)-3] + "y"
	case strings.HasSuffix(lower, "sses"), strings.HasSuffix(lower, "xes"), strings.HasSuffix(lower, "ches"), strings.HasSuffix(lower, "shes"):
		return name[:len(name)-2]
	case strings.HasSuffix(lower, "s") && !strings.HasSuffix(lower, "ss") && len(name) > 3:
		return name[:len(name)-1]
	}
	return name
}

// freeCode finds three letters of a name that no other number starts with.
func freeCode(name string, used func(string) bool) string {
	var letters []byte
	for _, c := range []byte(strings.ToUpper(plainName(name, 40))) {
		if c >= 'A' && c <= 'Z' {
			letters = append(letters, c)
		}
	}
	for len(letters) < 3 {
		letters = append(letters, 'X')
	}
	for i := 1; i < len(letters); i++ {
		for j := i + 1; j < len(letters); j++ {
			if code := string([]byte{letters[0], letters[i], letters[j]}); !used(code) {
				return code
			}
		}
	}
	for x := 'A'; x <= 'Z'; x++ {
		for y := 'A'; y <= 'Z'; y++ {
			if code := string([]rune{rune(letters[0]), x, y}); !used(code) {
				return code
			}
		}
	}
	return ""
}

func (a *Engine) freePrefix() string {
	const more = "abcdefghijklmnopqrstuvwxyz0123456789"
	for n := '0'; n <= '9'; n++ {
		for _, c := range more {
			prefix := "x" + string(n) + string(c)
			if !slices.ContainsFunc(a.model, func(r Resource) bool { return r.prefix() == prefix }) {
				return prefix
			}
		}
	}
	return ""
}

func (a *Engine) freeRoute(name string) string {
	base := ownMark + cmp.Or(plainName(name, 28), "list")
	for n, route := 2, base; ; n++ {
		if a.resource(route) == nil {
			return route
		}
		route = fmt.Sprintf("%s_%d", base, n)
	}
}

// listRow describes a list to the page that manages it.
func (a *Engine) listRow(r Resource) Row {
	o := r.Own
	fields := 0
	for _, f := range r.Fields {
		if f.Own != nil {
			fields++
		}
	}
	roles := Row{}
	for role, level := range o.Roles {
		roles[role] = level
	}
	lanes, days := []Row{}, []Row{}
	for _, f := range a.laneFields(&r) {
		lanes = append(lanes, Row{"name": f.Name, "label": f.Label})
	}
	for _, f := range a.dayFields(&r) {
		days = append(days, Row{"name": f.Name, "label": f.Label})
	}
	return Row{"list": r.Route, "opens": o.Opens, "lanes": o.Lanes, "day": o.Day, "until": o.Until, "laneFields": lanes, "dayFields": days, "name": o.Name, "one": o.One, "code": o.Code, "about": o.About, "icon": o.Icon, "place": o.Place, "roles": roles, "shared": o.Shared,
		"archived": o.Archived, "since": o.Since, "by": a.userName(o.By), "addon": a.addonOf(o.Addon), "fields": fields, "records": a.state.size(r.Route), "empty": a.state.last(r.Route) == 0 && a.state.Sequences[r.Route] == 0}
}

// ownLists describes everything the page with own lists shows.
func (a *Engine) ownLists() Row {
	if a.policy != nil || a.main().config.OwnFields == nil || a.main().config.OwnFields.Lists == nil {
		return nil
	}
	a = a.full().asMade()
	c := a.config.OwnFields.Lists
	lists, away, roles, first := []Row{}, []Row{}, slices.Sorted(maps.Keys(a.config.Policies)), ""
	for _, r := range a.model {
		if r.Own != nil && r.Own.Archived == "" {
			lists = append(lists, a.listRow(r))
		} else if r.Own != nil {
			away = append(away, a.listRow(r))
		}
	}
	for i := 1; i < len(lists); i++ {
		names := []string{}
		for _, x := range lists {
			names = append(names, x["list"].(string))
		}
		names[i-1], names[i] = names[i], names[i-1]
		lists[i]["up"] = strings.Join(names, ",")
	}
	if a.follower() {
		first = *a.first.name.Load()
	}
	return Row{"lists": lists, "archived": away, "roles": append([]string{}, roles...), "places": append([]string{}, c.Places...), "icons": append([]string{}, c.Icons...), "companies": a.config.Companies != nil, "people": a.config.IdentityResource != "", "first": first, "room": mostOwnLists - len(lists) - len(away)}
}

// menuLists are the own lists that the viewer can open. With a heading, only
// those under it. An empty heading has the lists without one.
func (v *view) menuLists(place ...string) []Row {
	var out []Row
	places := []string{}
	if c := v.a.config.OwnFields; c != nil && c.Lists != nil {
		places = c.Lists.Places
	}
	for _, r := range v.a.model {
		if r.Own == nil || !v.a.opens(r.Route) {
			continue
		}
		at := r.Own.Place
		if !slices.Contains(places, at) {
			at = ""
		}
		if len(place) == 0 || place[0] == at {
			out = append(out, Row{"route": r.Route, "href": "/" + r.Route, "name": r.Own.Name, "one": r.Own.One, "icon": r.Own.Icon, "about": r.Own.About, "place": at})
		}
	}
	return out
}

// mostLinked is how many records from the other side a page shows.
const mostLinked = 20

// linkedHere finds the records that point at this one with an added link, such
// as the vehicles of an employee.
func (v *view) linkedHere(route string, id any) []Row {
	var out []Row
	n := idIn(id)
	for _, r := range v.a.model {
		first := len(out)
		if r.Own != nil && r.Own.Archived != "" || v.a.recordPath(r.Route, 1) == "" {
			continue
		}
		for _, f := range r.Fields {
			if f.Own == nil || f.Ref != route || n < 1 {
				continue
			}
			rows, total := v.pointing(r, f, n)
			list := []Row{}
			for _, x := range rows {
				list = append(list, Row{"id": x["id"], "number": numberOf(&r, num(x["id"])), "title": v.a.readTitle(r, x), "href": v.a.recordPath(r.Route, num(x["id"])), "row": v.a.context(r, x, 0)})
			}
			out = append(out, Row{"route": r.Route, "name": r.plural(), "noun": r.noun(), "field": f.Name, "label": f.Label, "rows": list, "total": total,
				"all": "/" + r.Route + "?" + f.Name + "=" + fmt.Sprint(n), "add": v.a.mayWrite(r.Route, false, v.a.policy == nil) && v.a.opens("create") && (v.a.policy == nil || f.Own.changes(v.a.actor.Role))})
		}
		// Two links from the same list need their own names to tell them apart.
		if len(out) > first+1 {
			for _, x := range out[first:] {
				x["name"] = fmt.Sprintf("%s, %s", x["name"], inside(x["label"].(string)))
			}
		}
	}
	return out
}

// pointing gives the newest records with this link, and how many there are.
func (v *view) pointing(r Resource, f Field, id int) ([]Row, int) {
	if l := v.lazily(r.Route); l != nil {
		l = l.filter(f.Name, "eq", float64(id))
		return l.newest(mostLinked), l.count()
	}
	rows := v.a.state.where(r.Route, f.Key, float64(id))
	return v.a.lastOf(r, f, float64(id), mostLinked), len(rows)
}

// ownListsHTTP lists the own lists and changes them. The versions of all that an
// administrator made are there as well.
func (a *Engine) ownListsHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	c := a.main().config.OwnFields
	if c == nil {
		return false
	}
	var read func() any
	var change func(Row) (Row, error)
	switch r.URL.Path {
	case "/api/own-lists":
		if c.Lists == nil {
			return false
		}
		read, change = func() any { return a.ownLists() }, a.changeLists
	case "/api/layouts":
		read, change = func() any { return a.layoutRow(r.URL.Query().Get("resource"), "") }, a.changeLayout
	case "/api/print-designs":
		read, change = func() any {
			row, e := a.newView(r).designRow(r.URL.Query().Get("resource"))
			if e != nil {
				return Row{"error": e.Error()}
			}
			return row
		}, a.changeDesign
	case "/api/own-versions":
		read, change = func() any { return a.ownVersions() }, a.restoreOwn
	default:
		return false
	}
	a.answerOwn(w, r, editor, read, change)
	return true
}

func (a *Engine) answerOwn(w http.ResponseWriter, r *http.Request, editor bool, read func() any, change func(Row) (Row, error)) {
	a.answerForms(w, r, editor, 64*1024, read, change)
}

// answerForms takes a form of at most so many bytes.
func (a *Engine) answerForms(w http.ResponseWriter, r *http.Request, editor bool, most int64, read func() any, change func(Row) (Row, error)) {
	switch {
	case !editor || a.policy != nil:
		result(w, nil, forbidden)
	case r.Method == "GET":
		reply(w, read())
	case r.Method != "POST":
		w.WriteHeader(http.StatusMethodNotAllowed)
	default:
		var in Row
		var e error
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			in, e = parse(r)
		} else if form, ok := formUpTo(w, r, most); ok {
			in = ownForm(form)
		} else {
			return
		}
		var out Row
		if e == nil {
			out, e = change(in)
		}
		if e == nil && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, a.formReturn(r), http.StatusSeeOther)
			return
		}
		result(w, out, e)
	}
}
