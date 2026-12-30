package binnenkern

import (
	"bytes"
	"cmp"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

//go:embed ownpages.js
var ownpagesJS string

// OwnPages lets people arrange a page: put its parts in another order or
// column, leave parts out and add cards of their own. An administrator arranges
// it for a role, or for everybody. The own arrangement of a person comes first,
// then that of the role, then that of everybody, then the page as it is.
//
// A page takes part when it has an element marked data-parts. In it, an element
// marked data-column holds parts, and an element marked data-part starts one.
// What comes before the first part of a column always stays there, such as a
// warning. The server moves what the page already shows its reader. So no
// arrangement shows something that the page would not show.
//
// An arrangement is a record: the page, the person or the role, and the text.
type OwnPages struct {
	Resource, Page, Owner, Role, Body string
}

// Placed is how somebody arranged a page.
type Placed struct {
	Columns map[string][]PlacedPart `json:"columns,omitempty"`
	// First is the dashboard that opens first.
	First string `json:"first,omitempty"`
}

// PlacedPart is a part of the page itself, or a card that somebody added.
type PlacedPart struct {
	Part string    `json:"part"`
	Off  bool      `json:"off,omitempty"`
	Card *PageCard `json:"card,omitempty"`
}

// PageCard is something that people add to a page or a dashboard. Whoever sees
// it gets what their own role may see, and no card at all when that is nothing.
type PageCard struct {
	// Kind is fields, list, record, report or text.
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
	// Fields are those of the record that the page is about.
	Fields []string `json:"fields,omitempty"`
	// On is the list and Query its address. Link is the field that points at
	// the record of the page, for the card of a record.
	On    string `json:"on,omitempty"`
	Query string `json:"query,omitempty"`
	Link  string `json:"link,omitempty"`
	// Of is the record that the card is about, whatever page it is on.
	Of     int    `json:"of,omitempty"`
	Report string `json:"report,omitempty"`
	Text   string `json:"text,omitempty"`
}

const (
	mostPlaced    = 80
	mostPageCards = 24
	mostOnCard    = 6
	mostCardText  = 2000
	// The text of a whole arrangement.
	mostPlacedText = 60000
	everyRole      = "*"
	// The components of the application that draw an arrangement.
	pageCardPart, pagePart, pageBar = "own-page-card", "own-page-part", "own-page-bar"
)

var (
	errCard   = fmt.Errorf("this card cannot be shown")
	errPlaced = fmt.Errorf("there is too much on the cards of this page")
)

func (a *Engine) checkOwnPages() error {
	c := a.config.OwnPages
	if c == nil {
		return nil
	}
	r := a.resource(c.Resource)
	if r == nil || a.config.IdentityResource == "" {
		return fmt.Errorf("own pages need a resource and people")
	}
	for name, kind := range map[string]string{c.Page: "string", c.Owner: "integer", c.Role: "string", c.Body: "string"} {
		if f := r.field(name); f == nil || f.Type != kind || f.protected() || name == c.Owner && f.Ref != a.config.IdentityResource || name != c.Page && !f.Optional {
			return fmt.Errorf("invalid field %q for own pages", name)
		}
	}
	for role, p := range a.config.Policies {
		if p.sees(c.Resource) {
			return fmt.Errorf("role %s sees arrangements on the pages only", role)
		}
	}
	return nil
}

// roleHere is the role of the caller in an arrangement.
func (a *Engine) roleHere() string {
	if a.policy == nil {
		return "admin"
	}
	return a.actor.Role
}

// placedBy finds the record with an arrangement of a page. The oldest counts if
// two servers made one at the same moment.
func (a *Engine) placedBy(page, by string, value any) Row {
	c, full := a.config.OwnPages, a.writer()
	r := full.resource(c.Resource)
	var found Row
	for _, x := range full.state.where(c.Resource, r.field(by).Key, value) {
		if x[r.field(c.Page).Key] == page && (found == nil || num(x["id"]) < num(found["id"])) {
			found = x
		}
	}
	return found
}
func (a *Engine) readPlaced(x Row) *Placed {
	if x == nil {
		return nil
	}
	c := a.config.OwnPages
	text := argString(x, a.writer().resource(c.Resource).field(c.Body).Key)
	var p Placed
	if text == "" || json.Unmarshal([]byte(text), &p) != nil {
		return nil
	}
	return &p
}

// pageOrder is the arrangement of the page that is being drawn.
type pageOrder struct {
	page string
	// kept is what counts, or nil for the page as it is.
	kept *Placed
	// Arranging tells that the reader changes it now, and For for whom: nobody
	// else, a role, or everybody.
	arranging bool
	role      string
	// own tells that kept belongs to exactly those it is changed for.
	own     bool
	version int
	id      int
}

// placement finds the arrangement for the caller. An administrator who arranges
// for a role starts with what that role has.
func (a *Engine) placement(page, arrange string) pageOrder {
	c, p := a.config.OwnPages, pageOrder{page: page}
	if c == nil {
		return p
	}
	if arrange != "" && a.actor.User > 0 {
		p.arranging = true
		if arrange != "yes" && a.policy == nil {
			if _, known := a.config.Policies[arrange]; known || arrange == "admin" || arrange == everyRole {
				p.role = arrange
			}
		}
	}
	role := cmp.Or(p.role, a.roleHere())
	if p.role == "" && a.actor.User > 0 {
		x := a.placedBy(page, c.Owner, float64(a.actor.User))
		if x != nil {
			p.id, p.version = num(x["id"]), num(x["version"])
		}
		if p.kept = a.readPlaced(x); p.kept != nil {
			p.own = true
			return p
		}
	}
	for _, role := range slices.Compact([]string{role, everyRole}) {
		x := a.placedBy(page, c.Role, role)
		if x != nil && role == p.role {
			p.id, p.version = num(x["id"]), num(x["version"])
		}
		if p.kept = a.readPlaced(x); p.kept != nil {
			p.own = role == p.role
			return p
		}
	}
	return p
}

// takesParts tells whether a page that is about to be drawn can be arranged.
func (t *templates) takesParts() bool { return t.parts && t.a.config.OwnPages != nil }

// arrangeHere is the address where the reader arranges this page, or nothing
// when it has no parts.
func (v *view) arrangeHere() string {
	if !v.arranges {
		return ""
	}
	return v.arrangeAt("yes")
}

// arrangeAt keeps what the address has, such as the tab with the parts.
func (v *view) arrangeAt(who string) string {
	q := url.Values{}
	for key, values := range v.args {
		if key != "arrange" && key != "page" {
			q[key] = values
		}
	}
	if who != "" {
		q.Set("arrange", who)
	}
	return address(v.path, q)
}

// hasParts tells whether a page that was drawn has something to arrange.
func hasParts(page []byte) bool {
	return bytes.Contains(page, []byte(" data-parts")) && bytes.Contains(page, []byte(" data-part="))
}

// lastLink is where the last link of a text starts.
func lastLink(page []byte) int {
	for at := len(page); ; {
		if at = bytes.LastIndex(page[:at], []byte("<a")); at < 0 || at+2 >= len(page) || bytes.IndexByte([]byte(" \n\t\r"), page[at+2]) >= 0 {
			return at
		}
	}
}

// withoutArrange takes out the link to arrange a page that turned out to have
// no parts, because the page draws them for other records or on another tab.
func (v *view) withoutArrange(page []byte) []byte {
	// This is how a template writes an address.
	link := []byte(`href="` + strings.ReplaceAll(template.HTMLEscapeString(v.arrangeAt("yes")), "+", "&#43;") + `"`)
	for {
		at := bytes.Index(page, link)
		if at < 0 {
			return page
		}
		from, to := lastLink(page[:at]), bytes.Index(page[at:], []byte("</a>"))
		if from < 0 || to < 0 {
			return page
		}
		page = slices.Concat(page[:from], page[at+to+len("</a>"):])
	}
}

// pageName is how an arrangement names a page. All records of a list share one.
func pageName(path string, id int) string {
	if id > 0 {
		return path + "/:id"
	}
	return path
}

// cutPart is a part of a page as the page itself has it.
type cutPart struct {
	name, title string
	text        []byte
}
type cutColumn struct {
	name       string
	start, end int
	head       []byte
	parts      []cutPart
}

// The elements that have no end tag.
var childless = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}

// node is an element of a page: where it stands, and what is in it.
type node struct {
	tag, column, part, title string
	parts                    bool
	// The element runs from start to end, and what is in it from open to shut.
	start, open, shut, end int
	in                     []*node
}

// cutColumns finds the part of a page that can be arranged. It reads the page as
// the browser gets it, and every part keeps its text to the letter. A page it
// cannot make sense of stays as it is.
func cutColumns(page []byte) ([]cutColumn, int) {
	root := &node{end: len(page), shut: len(page)}
	open, at := []*node{root}, 0
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			break
		}
		from := at
		at += len(z.Raw())
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, more := z.TagName()
			n := &node{tag: string(name), start: from, open: at, shut: at, end: at}
			for more {
				var key, value []byte
				key, value, more = z.TagAttr()
				switch string(key) {
				case "data-parts":
					n.parts = true
				case "data-column":
					n.column = string(value)
				case "data-part":
					n.part = string(value)
				case "data-part-title":
					n.title = string(value)
				case "aria-label":
					n.title = cmp.Or(n.title, string(value))
				}
			}
			top := open[len(open)-1]
			top.in = append(top.in, n)
			if kind == html.StartTagToken && !childless[n.tag] {
				open = append(open, n)
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			for i := len(open) - 1; i > 0; i-- {
				if open[i].tag == string(name) {
					// Whatever is still open in it ends here as well.
					for _, n := range open[i:] {
						n.shut, n.end = from, from
					}
					open[i].end = at
					open = open[:i]
					break
				}
			}
		}
	}
	if len(open) > 1 {
		return nil, 0
	}
	box := elementIn(root, func(n *node) bool { return n.parts })
	if box == nil {
		return nil, 0
	}
	var out []cutColumn
	named := map[string]bool{}
	var look func(n *node)
	look = func(n *node) {
		for _, x := range n.in {
			if x.column == "" {
				look(x)
			} else if !named[x.column] {
				named[x.column] = true
				out = append(out, x.cut(page))
			}
		}
	}
	look(box)
	// A part in two columns would be moved twice.
	seen := map[string]bool{}
	for _, c := range out {
		for _, p := range c.parts {
			if seen[p.name] {
				return nil, 0
			}
			seen[p.name] = true
		}
	}
	return out, box.start
}
func elementIn(n *node, fits func(*node) bool) *node {
	if fits(n) {
		return n
	}
	for _, x := range n.in {
		if found := elementIn(x, fits); found != nil {
			return found
		}
	}
	return nil
}

// cut takes a column apart. Everything after the start of a part belongs to it
// until the next one starts. The element of a component, such as record-side,
// can hold several parts. Each of them then keeps that element around it.
func (n *node) cut(page []byte) cutColumn {
	c := cutColumn{name: n.column, start: n.open, end: n.shut}
	now := -1
	add := func(text []byte, around []*node) {
		if len(text) == 0 {
			return
		}
		to := &c.head
		if now >= 0 {
			to = &c.parts[now].text
		}
		if len(around) > 0 && len(bytes.TrimSpace(text)) == 0 {
			return
		}
		for _, x := range around {
			*to = append(*to, page[x.start:x.open]...)
		}
		*to = append(*to, text...)
		for _, x := range slices.Backward(around) {
			*to = append(*to, page[x.shut:x.end]...)
		}
	}
	var walk func(n *node, around []*node)
	walk = func(n *node, around []*node) {
		at := n.open
		for _, x := range n.in {
			if x.part == "" && strings.Contains(x.tag, "-") && elementIn(x, func(y *node) bool { return y.part != "" }) != nil {
				add(page[at:x.start], around)
				walk(x, append(slices.Clip(around), x))
				at = x.end
				continue
			}
			if x.part == "" {
				continue
			}
			add(page[at:x.start], around)
			at = x.start
			if now = slices.IndexFunc(c.parts, func(p cutPart) bool { return p.name == x.part }); now < 0 {
				now = len(c.parts)
				c.parts = append(c.parts, cutPart{name: x.part, title: cmp.Or(x.title, x.heading(page), x.part)})
			}
		}
		add(page[at:n.shut], around)
	}
	walk(n, nil)
	return c
}

// heading is the text of the first heading, without the numbers and links in it.
func (n *node) heading(page []byte) string {
	h := elementIn(n, func(x *node) bool { return len(x.tag) == 2 && x.tag[0] == 'h' && x.tag[1] >= '1' && x.tag[1] <= '6' })
	if h == nil {
		return ""
	}
	text, at := "", h.open
	for _, x := range h.in {
		text += string(page[at:x.start]) + " "
		at = x.end
	}
	return strings.Join(strings.Fields(html.UnescapeString(text+string(page[at:h.shut]))), " ")
}

// arrangedPage puts the parts of a page where they belong, and draws the cards.
func (v *view) arrangedPage(page []byte, known *templates, p pageOrder, ctx Row) ([]byte, error) {
	if p.kept == nil && !p.arranging {
		return page, nil
	}
	columns, start := cutColumns(page)
	if len(columns) == 0 {
		return page, nil
	}
	kept := p.kept
	if kept == nil {
		kept = &Placed{}
	}
	draw := func(name string, x Row) ([]byte, error) {
		var out bytes.Buffer
		t := known.set.Lookup(name)
		if t == nil {
			return nil, fmt.Errorf("the application has no component %s", name)
		}
		e := t.Execute(&out, x)
		return out.Bytes(), e
	}
	var out bytes.Buffer
	out.Write(page[:start])
	if p.arranging {
		bar, e := draw(pageBar, v.arrangeRow(p, ctx))
		if e != nil {
			return nil, e
		}
		out.Write(bar)
	}
	// The style of the application can tell an arranged page by this.
	mark := start + bytes.Index(page[start:], []byte(" data-parts"))
	out.Write(page[start:mark])
	out.WriteString(" data-arranged")
	at := mark
	for i, list := range orderedParts(columns, kept) {
		c := columns[i]
		out.Write(page[at:c.start])
		out.Write(c.head)
		at = c.end
		for _, x := range list {
			text, title, own := x.text, x.title, x.card != nil
			on, also := "", ""
			if own {
				if x.off && !p.arranging {
					continue
				}
				row := v.cardRow(*x.card, x.name, ctx)
				if row == nil && p.arranging {
					row = v.emptyCard(x.name)
				}
				if row == nil {
					continue
				}
				var e error
				if text, e = draw(pageCardPart, row); e != nil {
					return nil, e
				}
				title = v.cardTitle(row)
				on, also = v.cardList(row)
			}
			if !p.arranging {
				if !x.off {
					out.Write(text)
				}
				continue
			}
			part, e := draw(pagePart, Row{"part": x.name, "title": title, "off": x.off, "card": "", "note": noteOf(x.card), "on": on, "also": also, "added": own, "inner": template.HTML(text)})
			if e != nil {
				return nil, e
			}
			out.Write(part)
		}
	}
	out.Write(page[at:])
	return out.Bytes(), nil
}

// noteOf is the text of a card with a text, which can be changed on the page.
func noteOf(c *PageCard) string {
	if c == nil || c.Kind != "text" {
		return ""
	}
	return string(encode(Row{"name": c.Name, "text": c.Text}))
}

type orderedPart struct {
	cutPart
	off  bool
	card *PageCard
}

// orderedParts gives the parts of every column in their order. A part that the
// arrangement does not name, such as one from a later version, follows the part
// that the page has before it.
func orderedParts(columns []cutColumn, kept *Placed) [][]orderedPart {
	here := map[string]cutPart{}
	for _, c := range columns {
		for _, p := range c.parts {
			here[p.name] = p
		}
	}
	out, taken := make([][]orderedPart, len(columns)), map[string]bool{}
	for i, c := range columns {
		for _, x := range kept.Columns[c.name] {
			p, there := here[x.Part]
			if taken[x.Part] || !there && x.Card == nil || there && x.Card != nil {
				continue
			}
			p.name, taken[x.Part] = x.Part, true
			out[i] = append(out[i], orderedPart{p, x.Off, x.Card})
		}
	}
	for i, c := range columns {
		after := 0
		for _, p := range c.parts {
			if at := slices.IndexFunc(out[i], func(x orderedPart) bool { return x.name == p.name }); at >= 0 {
				after = at + 1
				continue
			}
			if !taken[p.name] {
				taken[p.name] = true
				out[i] = slices.Insert(out[i], after, orderedPart{cutPart: p})
				after++
			}
		}
	}
	return out
}

// keepUnseen adds what the page did not show to an arrangement that is about to
// replace the old one: a part that only some records have, and a card that this
// reader cannot see. What was taken off is in gone.
//
// The page has no room for more than its limits. What nobody sees goes first
// then, or nothing could be saved any more.
func keepUnseen(old, next *Placed, gone []string) {
	if old == nil {
		return
	}
	named, cards := map[string]bool{}, 0
	for _, list := range next.Columns {
		for _, x := range list {
			named[x.Part] = true
			if strings.HasPrefix(x.Part, cardMark) {
				cards++
			}
		}
	}
	for _, name := range sortedKeys(old.Columns) {
		after := 0
		for _, x := range old.Columns[name] {
			if at := slices.IndexFunc(next.Columns[name], func(y PlacedPart) bool { return y.Part == x.Part }); at >= 0 {
				after = at + 1
				continue
			}
			if named[x.Part] || slices.Contains(gone, x.Part) || len(named) >= mostPlaced {
				continue
			}
			if x.Card != nil {
				if cards++; cards > mostPageCards {
					continue
				}
			}
			named[x.Part] = true
			next.Columns[name] = slices.Insert(next.Columns[name], after, x)
			after++
		}
	}
}

// cardTitle names a card for whoever arranges the page.
func (v *view) cardTitle(row Row) string {
	return cmp.Or(row["name"].(string), row["label"].(string), v.a.say("Text"))
}

// cardList tells on which list a card without a name of its own is.
func (v *view) cardList(row Row) (on, also string) {
	if row["kind"] == "list" && row["name"] == "" {
		return row["on"].(string), row["also"].(string)
	}
	return "", ""
}

// emptyCard stands for a card without anything to show, so that whoever arranges
// the page can take it off. It does not say what the card is about, because that
// can be something their role does not see.
func (v *view) emptyCard(id string) Row {
	row := v.cardRow(PageCard{Kind: "text"}, id, Row{})
	row["kind"], row["name"] = "empty", v.a.say("A card with nothing to show here")
	return row
}

// cardRow is what the component that draws a card gets, or nothing when the
// reader may see none of it.
func (v *view) cardRow(c PageCard, id string, ctx Row) Row {
	a := v.a
	route, _ := ctx["route"].(string)
	of := num(ctx["id"])
	out := Row{"id": id, "kind": c.Kind, "name": c.Name, "label": "", "also": "", "route": route, "of": of, "fields": []string{}, "edits": "", "row": Row{}, "on": c.On, "rows": []Row{}, "total": 0, "href": "", "add": "", "cells": []string{}, "answer": (*reportAnswer)(nil), "html": template.HTML(""), "text": ""}
	switch c.Kind {
	case "text":
		out["html"], out["text"] = a.textHTML(c.Text, nil), c.Text
	case "fields":
		r := a.resource(route)
		if r == nil || of < 1 {
			return nil
		}
		edits := v.edits(route, of)
		may, names := strings.Fields(edits), []string{}
		for _, name := range c.Fields {
			f := r.field(name)
			if f == nil || !cardField(f) || f.Ref != "" && a.resource(f.Ref) == nil || (ctx[name] == nil || plain(ctx[name]) == "") && !slices.Contains(may, name) {
				continue
			}
			names = append(names, name)
		}
		if len(names) == 0 {
			return nil
		}
		out["name"] = cmp.Or(c.Name, a.say("Details"))
		out["fields"], out["edits"], out["row"] = names, edits, ctx
	case "list":
		if v.listCard(c, of, out) != nil {
			return nil
		}
	case "record":
		r := a.resource(c.On)
		c.Of = a.nowAt(c.On, c.Of)
		if r == nil || !a.canOpen(c.On, c.Of) {
			return nil
		}
		x := a.context(*r, a.state.find(c.On, c.Of), 0)
		names := []string{}
		for _, name := range c.Fields {
			if f := r.fieldOrNil(name); f != nil && cardField(f) && (f.Ref == "" || a.resource(f.Ref) != nil) && x[name] != nil && plain(x[name]) != "" {
				names = append(names, name)
			}
		}
		out["route"], out["of"], out["fields"], out["row"] = c.On, c.Of, names, x
		out["label"], out["href"] = a.readTitle(*r, a.state.find(c.On, c.Of)), a.recordPath(c.On, c.Of)
		out["number"], out["total"] = numberOf(r, c.Of), 0
	case "report":
		if a.config.OwnReports == nil {
			return nil
		}
		k, ok := a.onBoard(c.Report)
		q, e := url.ParseQuery(k.Query)
		if !ok || e != nil {
			return nil
		}
		if c.Link != "" {
			if of < 1 || !a.pointsAt(q.Get("on"), c.Link, route) {
				return nil
			}
			q.Add("where", fmt.Sprintf("%s:eq:%d", c.Link, of))
		}
		p, e := a.readReport(q, nil)
		if e != nil {
			return nil
		}
		x, e := p.work()
		if e != nil {
			return nil
		}
		if c.Link == "" {
			q.Set("report", c.Report)
		}
		out["answer"], out["name"] = x, cmp.Or(c.Name, k.Name)
		if a.opens(a.config.OwnReports.Page) {
			out["href"] = address("/"+a.config.OwnReports.Page, q)
		}
	default:
		return nil
	}
	return out
}

// cardField tells whether a card can show a field of the record.
func cardField(f *Field) bool { return f.Key != "id" && f.Key != "version" && !f.Private }

// pointsAt tells whether a list that the caller sees has a link to another.
func (a *Engine) pointsAt(on, link, route string) bool {
	r := a.resource(on)
	if r == nil || route == "" {
		return false
	}
	f := r.listedField(link)
	return f != nil && f.Ref == route && f.Many == ""
}

// listCard fills the card of a list with its first records.
func (v *view) listCard(c PageCard, of int, out Row) error {
	a := v.a
	r := a.resource(c.On)
	q, e := url.ParseQuery(c.Query)
	if r == nil || e != nil || a.recordPath(c.On, 1) == "" || !a.knows(r, q) {
		return errCard
	}
	if c.Link != "" {
		if of < 1 || !a.pointsAt(c.On, c.Link, out["route"].(string)) {
			return errCard
		}
		q.Add("where", fmt.Sprintf("%s:eq:%d", c.Link, of))
	}
	if scope := q.Get("scope"); scope != "" && a.config.Views[c.On][scope] == nil {
		return errCard
	}
	sub := &view{a: a, path: "/" + c.On, args: q, cache: map[string][]Row{}, chosenZone: v.chosenZone, base: v.base}
	rows, e := sub.chosen(r)
	if e != nil {
		return e
	}
	total := 0
	if l, ok := rows.(*list); ok && !l.read {
		total = l.count()
	} else {
		total = len(rowsOf(rows))
	}
	some, _, _ := sub.windowed(rows, mostOnCard)
	shown := []Row{}
	for _, x := range some {
		id := num(x[r.prefix()+"_id"])
		raw := a.state.find(c.On, id)
		if raw == nil {
			continue
		}
		shown = append(shown, Row{"number": numberOf(r, id), "title": a.readTitle(*r, raw), "href": a.recordPath(c.On, id), "row": x})
	}
	p, cells := a.config.Presentation[c.On], []string{}
	for _, name := range []string{p.State, p.Due, p.Value} {
		if name != "" && r.listedField(name) != nil && !slices.Contains(cells, name) {
			cells = append(cells, name)
		}
	}
	// The application can have a better name for its list, so it gets the parts.
	also := a.linkWord(r, c.Link, out["route"].(string))
	if scope := q.Get("scope"); scope != "" {
		also = a.word(strings.ReplaceAll(scope, "_", " "))
	}
	out["rows"], out["total"], out["cells"], out["also"], out["label"] = shown, total, cells, also, besides(r.plural(), also)
	if a.opens(c.On) {
		out["href"] = address("/"+c.On, q)
	}
	if c.Link != "" && a.mayWrite(c.On, false, a.policy == nil) && a.opens("create") {
		out["add"] = "/create?" + url.Values{"resource": {c.On}, c.Link: {fmt.Sprint(of)}}.Encode()
	}
	return nil
}

// What the address of a list can have on a card, besides its fields. The rest,
// such as the page and the columns, says how the list itself shows.
var cardWords = []string{"q", "scope", "where", "sort", "group", "dateField", "period", "fromToday"}

// knows tells whether the caller sees every field that the address of a list
// names. A list page leaves out what it does not know. On a card that would show
// other records than the card is about, and give the hidden field away.
func (a *Engine) knows(r *Resource, q url.Values) bool {
	for key := range q {
		if !slices.Contains(cardWords, key) && r.field(key) == nil {
			return false
		}
	}
	if a.hides(r, q) {
		return false
	}
	if a.typedHidden(r, q) {
		return false
	}
	// The rule of a view can use a field that the caller does not see. The list
	// would then have other records than its name says.
	return a.tells(r.Route, q.Get("scope"))
}

// typedHidden tells whether somebody typed a value to narrow a list by a field
// that the caller reads as masked.
func (a *Engine) typedHidden(r *Resource, q url.Values) bool {
	if a.policy == nil {
		return false
	}
	list, e := (&view{a: a, path: "/" + r.Route, args: q}).filters(r)
	if e != nil || slices.ContainsFunc(list, func(x listFilter) bool { return a.conceals(*x.field) }) {
		return true
	}
	for key := range q {
		if f := r.field(key); f != nil && a.conceals(*f) {
			return true
		}
	}
	return false
}

// hides tells whether the address of a list names a field that the application
// has and the caller does not see.
func (a *Engine) hides(r *Resource, q url.Values) bool {
	if a.namesHidden(q) {
		return true
	}
	main := a.main()
	full := main.resource(r.Route)
	if full == nil {
		return false
	}
	names := []string{q.Get("group"), q.Get("fromToday"), q.Get("dateField")}
	names = append(names, slices.Collect(maps.Keys(q))...)
	for _, key := range strings.Split(q.Get("sort"), ",") {
		names = append(names, strings.TrimPrefix(key, "-"))
	}
	for _, name := range names {
		if main.finds(full, name) && !a.finds(r, name) {
			return true
		}
	}
	return false
}

// fieldWord is how a field is written in an address.
var fieldWord = regexp.MustCompile(`[A-Za-z][A-Za-z0-9]{2}_[A-Za-z0-9_]+`)

// namesHidden tells whether an address has the name of a field that the caller does
// not see, in whatever part of it.
func (a *Engine) namesHidden(q url.Values) bool {
	main := a.main()
	hidden := func(text string) bool {
		for _, word := range fieldWord.FindAllString(text, -1) {
			for i := range main.model {
				full := &main.model[i]
				if full.prefix() == word[:3] && full.field(word) != nil && a.resource(full.Route).fieldOrNil(word) == nil {
					return true
				}
			}
		}
		return false
	}
	for key, values := range q {
		if hidden(key) || slices.ContainsFunc(values, hidden) {
			return true
		}
	}
	return false
}

// finds tells whether a name is a field of a list, or of a record it points at.
func (a *Engine) finds(r *Resource, name string) bool {
	own, next, linked := strings.Cut(name, ".")
	f := r.fieldOrNil(own)
	if f == nil || !linked {
		return f != nil
	}
	to := a.resource(f.Ref)
	return to != nil && to.fieldOrNil(next) != nil
}

// cardQuery reads the address of a list for a card. Only what is known stays, so
// nothing else hides in a card.
func (a *Engine) cardQuery(on, query string) url.Values {
	q, _ := url.ParseQuery(query)
	full := a.main().resource(on)
	for key := range q {
		if !slices.Contains(cardWords, key) && (full == nil || full.field(key) == nil) {
			q.Del(key)
		}
	}
	return q
}

// tidyCard checks a card that somebody adds. They can only add what they see.
func (v *view) tidyCard(c PageCard, route string) (PageCard, error) {
	a := v.a
	c.Name = strings.Join(strings.Fields(c.Name), " ")
	if utf8.RuneCountInString(c.Name) > 80 || strings.ContainsFunc(c.Name, unicode.IsControl) {
		return c, fmt.Errorf("a name can have 80 characters at most")
	}
	switch c.Kind {
	case "text":
		c.Text = strings.TrimSpace(strings.ReplaceAll(c.Text, "\r\n", "\n"))
		if c.Text == "" || utf8.RuneCountInString(c.Text) > mostCardText || strings.ContainsRune(c.Text, 0) {
			return c, fmt.Errorf("write a text of up to %d characters", mostCardText)
		}
		return PageCard{Kind: c.Kind, Name: c.Name, Text: c.Text}, nil
	case "fields":
		r, seen := a.resource(route), map[string]bool{}
		if r == nil || len(c.Fields) == 0 || len(c.Fields) > 40 {
			return c, fmt.Errorf("choose at least one field")
		}
		for _, name := range c.Fields {
			if f := r.field(name); f == nil || !cardField(f) || seen[name] {
				return c, fmt.Errorf("this record has no field %s, or it is on the card twice", name)
			}
			seen[name] = true
		}
		return PageCard{Kind: c.Kind, Name: c.Name, Fields: c.Fields}, nil
	case "list":
		if c.Link != "" {
			if !a.pointsAt(c.On, c.Link, route) || a.recordPath(c.On, 1) == "" {
				return c, errCard
			}
		}
		query, ok := a.tidyQuery(c.On, c.Query)
		if ok {
			q := a.cardQuery(c.On, query)
			if r := a.resource(c.On); r != nil && !a.knows(r, q) {
				return c, errCard
			}
			query = strings.TrimPrefix(address("", q), "?")
		}
		if r := a.resource(c.On); r == nil || !ok && (c.Link == "" || c.Query != "") {
			return c, errCard
		}
		if q, _ := url.ParseQuery(query); q.Get("scope") != "" && a.config.Views[c.On][q.Get("scope")] == nil {
			return c, errCard
		}
		return PageCard{Kind: c.Kind, Name: c.Name, On: c.On, Query: query, Link: c.Link}, nil
	case "record":
		r, seen := a.resource(c.On), map[string]bool{}
		c.Of = a.nowAt(c.On, c.Of)
		if r == nil || !a.canOpen(c.On, c.Of) {
			return c, errCard
		}
		if len(c.Fields) > 40 {
			return c, errCard
		}
		for _, name := range c.Fields {
			if f := r.fieldOrNil(name); f == nil || !cardField(f) || seen[name] {
				return c, fmt.Errorf("this record has no field %s, or it is on the card twice", name)
			}
			seen[name] = true
		}
		return PageCard{Kind: c.Kind, Name: c.Name, On: c.On, Of: c.Of, Fields: c.Fields}, nil
	case "report":
		if a.config.OwnReports == nil {
			return c, errCard
		}
		k, ok := a.ownReport(c.Report)
		if q, _ := url.ParseQuery(k.Query); !ok || c.Link != "" && !a.pointsAt(q.Get("on"), c.Link, route) {
			return c, errCard
		}
		return PageCard{Kind: c.Kind, Name: c.Name, Report: c.Report, Link: c.Link}, nil
	}
	return c, fmt.Errorf("a card has fields, a list, a report or a text")
}

// tidyPlaced checks an arrangement. A card that was there already comes without
// what is in it, because the page does not tell that to a reader who may not see
// it. It stays as it was.
func (v *view) tidyPlaced(next, old *Placed, route string) error {
	had := map[string]*PageCard{}
	if old != nil {
		for _, list := range old.Columns {
			for _, x := range list {
				had[x.Part] = x.Card
			}
		}
	}
	seen, cards := map[string]bool{}, 0
	for column, list := range next.Columns {
		if !columnName.MatchString(column) || len(next.Columns) > 8 {
			return fmt.Errorf("invalid column %q", column)
		}
		for i := range list {
			x := &list[i]
			if x.Part == "" || len(x.Part) > 200 || strings.ContainsFunc(x.Part, unicode.IsControl) || seen[x.Part] {
				return fmt.Errorf("a page has every part once")
			}
			if seen[x.Part] = true; len(seen) > mostPlaced {
				return fmt.Errorf("a page has room for %d parts", mostPlaced)
			}
			if !strings.HasPrefix(x.Part, cardMark) {
				if x.Card != nil {
					return errCard
				}
				continue
			}
			if cards++; cards > mostPageCards {
				return fmt.Errorf("a page has room for %d cards of your own", mostPageCards)
			}
			if x.Card == nil {
				if x.Card = had[x.Part]; x.Card == nil {
					// The arrangement it came from has changed.
					return conflict
				}
				continue
			}
			if x.Card == had[x.Part] {
				// keepUnseen put it back.
				continue
			}
			c, e := v.tidyCard(*x.Card, route)
			if e != nil {
				return e
			}
			x.Card = &c
		}
	}
	return nil
}

var columnName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// cardMark starts the name of a card, so it never takes the place of a part.
const cardMark = "card:"

// arrangeRow is what the bar above a page gets while somebody arranges it.
func (v *view) arrangeRow(p pageOrder, ctx Row) Row {
	a := v.a
	here := v.arrangeAt("")
	at := v.arrangeAt
	out := Row{"page": here, "done": here, "role": p.role, "for": "", "own": p.own, "version": p.version, "roles": []Row{}, "record": false, "fields": []Row{}, "lists": []Row{}, "reports": []Row{}}
	if a.policy == nil {
		root, _, _ := strings.Cut(strings.Trim(v.path, "/"), "/")
		roles := []Row{{"role": "", "label": a.say("Only me"), "href": at("yes"), "active": p.role == ""}, {"role": everyRole, "label": a.say("Everybody"), "href": at(everyRole), "active": p.role == everyRole}}
		for _, role := range a.roleNames() {
			if q, there := a.config.Policies[role]; there && !slices.Contains(q.Pages, root) {
				continue
			}
			roles = append(roles, Row{"role": role, "label": a.roleLabel(role), "href": at(role), "active": p.role == role})
		}
		for _, x := range roles {
			if x["active"] == true {
				out["for"] = x["label"]
			}
			if role := x["role"].(string); role != "" {
				x["kept"] = a.readPlaced(a.placedBy(p.page, a.config.OwnPages.Role, role)) != nil
			} else {
				x["kept"] = false
			}
		}
		out["roles"] = roles
	}
	route, _ := ctx["route"].(string)
	of := num(ctx["id"])
	if r := a.resource(route); r != nil && of > 0 {
		out["record"] = true
		out["fields"] = cardFields(r)
	} else {
		route = ""
	}
	out["lists"], out["reports"] = v.cardLists(route), v.cardReports(route)
	return out
}
func cardFields(r *Resource) []Row {
	fields := []Row{}
	for i := range r.Fields {
		if f := &r.Fields[i]; cardField(f) && !f.Quiet {
			fields = append(fields, Row{"field": f.Name, "label": f.Label})
		}
	}
	return fields
}

// cardLists are the lists that fit on a card: those with a link to the record of
// the page, or any list with its views. Only a view that somebody saved has a
// name. The application names the others.
func (v *view) cardLists(route string) []Row {
	a, out := v.a, []Row{}
	add := func(name, on, also string, c PageCard) {
		q := a.cardQuery(c.On, c.Query)
		if !a.knows(a.resource(c.On), q) {
			return
		}
		c.Query = strings.TrimPrefix(address("", q), "?")
		out = append(out, Row{"name": name, "on": on, "also": also, "card": string(encode(c))})
	}
	if route == "" {
		for _, x := range v.savedViews() {
			page, href := x["page"].(string), x["href"].(string)
			if _, query, _ := strings.Cut(href, "?"); a.resource(page) != nil && a.recordPath(page, 1) != "" {
				add(x["name"].(string), "", "", PageCard{Kind: "list", Name: x["name"].(string), On: page, Query: query})
			}
		}
	}
	first := len(out)
	for i := range a.model {
		r := &a.model[i]
		if r.Own != nil && r.Own.Archived != "" || a.recordPath(r.Route, 1) == "" {
			continue
		}
		if route != "" {
			for _, f := range a.pointers(r, route) {
				also := a.linkWord(r, f.Name, route)
				add("", r.Route, also, PageCard{Kind: "list", On: r.Route, Link: f.Name})
			}
			continue
		}
		if a.isLine(r.Route) || !a.opens(r.Route) {
			continue
		}
		add("", r.Route, "", PageCard{Kind: "list", On: r.Route})
		for _, scope := range a.viewsOf(r.Route) {
			also := a.word(strings.ReplaceAll(scope, "_", " "))
			add("", r.Route, also, PageCard{Kind: "list", On: r.Route, Query: "scope=" + scope})
		}
	}
	slices.SortStableFunc(out[first:], func(x, y Row) int { return strings.Compare(a.nounOf(x), a.nounOf(y)) })
	return out
}
func (a *Engine) nounOf(x Row) string { return a.resource(x["on"].(string)).plural() }

// pointers are the fields of a list that point at another one.
func (a *Engine) pointers(r *Resource, route string) (out []Field) {
	for _, f := range r.Fields {
		if !f.Managed && a.pointsAt(r.Route, f.Name, route) {
			out = append(out, f)
		}
	}
	return out
}

// linkWord tells by which field a list belongs to another one, when there are
// several.
func (a *Engine) linkWord(r *Resource, link, route string) string {
	if f := r.field(link); f != nil && len(a.pointers(r, route)) > 1 {
		return f.Label
	}
	return ""
}
func besides(name, also string) string { return strings.TrimSuffix(name+" · "+also, " · ") }
func (v *view) cardReports(route string) []Row {
	a, out := v.a, []Row{}
	for _, k := range a.ownReports() {
		if k.Broken {
			continue
		}
		on := a.resource(k.On)
		if route == "" {
			out = append(out, Row{"name": k.Name, "on": k.On, "also": "", "card": string(encode(PageCard{Kind: "report", Report: k.ID}))})
			continue
		}
		for _, f := range a.pointers(on, route) {
			out = append(out, Row{"name": k.Name, "on": k.On, "also": a.linkWord(on, f.Name, route), "card": string(encode(PageCard{Kind: "report", Report: k.ID, Link: f.Name}))})
		}
	}
	return out
}

// ownPagesHTTP saves an arrangement, takes it away, or draws a card that
// somebody is about to add.
func (a *Engine) ownPagesHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	c := a.config.OwnPages
	draws := r.URL.Path == "/own-pages/card"
	if c == nil || !editor && a.policy == nil || r.URL.Path != "/own-pages" && !draws {
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(405)
		return true
	}
	if r.ParseForm() != nil {
		http.Error(w, "Invalid form", 400)
		return true
	}
	if draws {
		text, e := a.drawCard(r)
		if e != nil {
			result(w, nil, e)
			return true
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(text)
		return true
	}
	x, e := a.keepPlaced(r)
	if e == nil && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, x["href"].(string), 303)
		return true
	}
	result(w, x, e)
	return true
}

// arrangedHere reads which page a form is about. The caller has to see it.
func (a *Engine) arrangedHere(r *http.Request) (*view, string, int, error) {
	path, query, _ := strings.Cut(r.PostForm.Get("page"), "?")
	args, e := url.ParseQuery(query)
	if e != nil {
		return nil, "", 0, missing
	}
	root, rest, record := strings.Cut(strings.Trim(path, "/"), "/")
	if a.actor.User <= 0 || !a.opens(root) {
		return nil, "", 0, missing
	}
	id := 0
	if record {
		if id = parseID(rest); id < 1 || a.resource(root) == nil || a.state.find(root, id) == nil {
			return nil, "", 0, missing
		}
	}
	v := a.newView(r)
	v.path, v.args = "/"+strings.Trim(path, "/"), args
	return v, root, id, nil
}
func (a *Engine) keepPlaced(r *http.Request) (Row, error) {
	c, form := a.config.OwnPages, r.PostForm
	v, root, id, e := a.arrangedHere(r)
	if e != nil {
		return nil, e
	}
	role := form.Get("role")
	if role != "" {
		if a.policy != nil {
			return nil, forbidden
		}
		if q, known := a.config.Policies[role]; role != everyRole && role != "admin" && (!known || !slices.Contains(q.Pages, root)) {
			return nil, fmt.Errorf("the role %s does not see this page", role)
		}
	}
	page := pageName("/"+root, id)
	arrange := cmp.Or(role, "yes")
	p := a.placement(page, arrange)
	if form.Has("version") && form.Get("version") != fmt.Sprint(p.version) {
		return nil, conflict
	}
	body := any(nil)
	if first, boards := form.Get("first"), a.boardsPage(root); boards && id == 0 {
		if form.Get("reset") != "yes" {
			if !slices.ContainsFunc(a.ownBoards(), func(k keptReport) bool { return k.ID == first && (role == "" || a.boardFor(k, role)) }) {
				return nil, missing
			}
			body = string(encode(Placed{First: first}))
		}
	} else if form.Get("reset") != "yes" {
		var next Placed
		if len(form.Get("placed")) > mostPlacedText {
			return nil, errPlaced
		}
		if strictJSON([]byte(form.Get("placed")), &next) != nil || next.Columns == nil || next.First != "" {
			return nil, fmt.Errorf("an arrangement has columns with parts")
		}
		var old *Placed
		if p.kept != nil {
			old = p.kept
		}
		keepUnseen(old, &next, form["gone"])
		route := ""
		if id > 0 {
			route = root
		}
		if e := v.tidyPlaced(&next, old, route); e != nil {
			return nil, e
		}
		text := string(encode(next))
		if len(text) > mostPlacedText {
			return nil, errPlaced
		}
		body = text
	}
	if body == nil && p.id == 0 {
		return Row{"href": v.arrangeAt(""), "changed": false}, nil
	}
	return Row{"href": v.arrangeAt(""), "changed": true}, a.writePlaced(p, role, c, body)
}

// boardsPage tells whether this is the page with the dashboards. There, an
// arrangement says which one opens first.
func (a *Engine) boardsPage(root string) bool {
	c := a.config.OwnReports
	return c != nil && c.Boards != nil && c.Boards.Page == root
}

// firstBoard is the dashboard that somebody chose to open first, for themselves
// or for a role.
func (a *Engine) firstBoard(role string) string {
	if a.config.OwnPages == nil {
		return ""
	}
	if p := a.placement("/"+a.config.OwnReports.Boards.Page, role).kept; p != nil {
		return p.First
	}
	return ""
}

// writePlaced saves an arrangement, or empties it.
func (a *Engine) writePlaced(p pageOrder, role string, c *OwnPages, body any) error {
	full := a.writer()
	r := *full.resource(c.Resource)
	in := Row{c.Body: body}
	if p.id > 0 {
		in[r.prefix()+"_version"] = float64(p.version)
	} else if in[c.Page] = p.page; role == "" {
		in[c.Owner] = float64(a.actor.User)
	} else {
		in[c.Role] = role
	}
	state := full.state.clone()
	if _, e := full.applyDocument(&state, r, p.id, in, true, ""); e != nil {
		return e
	}
	return a.main().commit(state)
}

// drawCard draws a card as the page will show it, with a name of its own.
func (a *Engine) drawCard(r *http.Request) ([]byte, error) {
	v, root, id, e := a.arrangedHere(r)
	if e != nil {
		return nil, e
	}
	var c PageCard
	if strictJSON([]byte(r.PostForm.Get("card")), &c) != nil {
		return nil, errCard
	}
	ctx := Row{"route": "", "id": 0.0}
	route := ""
	if id > 0 {
		route = root
		ctx = a.context(*a.resource(root), a.state.find(root, id), 0)
		ctx["route"], ctx["id"] = root, float64(id)
	}
	if c, e = v.tidyCard(c, route); e != nil {
		return nil, e
	}
	known, e := a.templates(v, ctx, io.Discard)
	if e != nil {
		return nil, e
	}
	if e = known.arranging(); e != nil {
		return nil, e
	}
	name := cardMark + strings.ToLower(rand.Text()[:10])
	row := v.cardRow(c, name, ctx)
	if row == nil {
		if c.Kind == "fields" {
			return nil, fmt.Errorf("this record has nothing in these fields")
		}
		return nil, errCard
	}
	var inner, out bytes.Buffer
	on, also := v.cardList(row)
	if e = known.set.ExecuteTemplate(&inner, pageCardPart, row); e != nil {
		return nil, e
	}
	e = known.set.ExecuteTemplate(&out, pagePart, Row{"part": name, "title": v.cardTitle(row), "off": false, "card": string(encode(c)), "note": noteOf(&c), "on": on, "also": also, "added": true, "inner": template.HTML(inner.String())})
	text := out.Bytes()
	if a.policy != nil {
		text = a.unlink(text)
	}
	return text, e
}

// arranging adds the components that draw an arrangement. A template takes no
// more of them once it ran.
func (t *templates) arranging() error {
	for _, name := range []string{pageCardPart, pagePart, pageBar} {
		if t.trees[name] == nil {
			return fmt.Errorf("the application has no component %s", name)
		}
		if e := t.use(name); e != nil {
			return e
		}
	}
	return nil
}
