package binnenkern

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	pictures "image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	syntax "text/template/parse"
	"unicode"
	"unicode/utf8"
)

//go:embed designs.js
var designsJS string

// Design is how an administrator arranged one kind of printed document. The
// component that draws the document marks its pieces with data-piece. A piece
// that the design does not name, such as one from a later version of the
// application, stays behind the piece it stands behind in the component.
type Design struct {
	// Title goes in place of the name of the document, such as Invoice.
	Title string `json:"title,omitempty"`
	// Order lists the pieces. Each only moves among the pieces beside it: a
	// column among the columns, a fact among the facts.
	Order  []string `json:"order,omitempty"`
	Hidden []string `json:"hidden,omitempty"`
	// Names are other words above a column, for a fact or above a section.
	Names map[string]string `json:"names,omitempty"`
	// Texts are sections of the administrator, by a name such as text1. A field
	// in braces, such as {inv_due}, is filled in for each record.
	Texts map[string]string `json:"texts,omitempty"`
	Look
}

// Look is how paper looks. What one kind of document leaves empty is as for
// all of them.
type Look struct {
	Ink   string `json:"ink,omitempty"`   // a color such as #1d4ed8
	Size  string `json:"size,omitempty"`  // small, usual or large
	Sides string `json:"sides,omitempty"` // narrow, usual or wide
	Head  string `json:"head,omitempty"`  // usual, or turned with the company on the right
	Paper string `json:"paper,omitempty"` // A4 or Letter
	Foot  string `json:"foot,omitempty"`  // at the bottom of every page
}

// allPrints is the design with the look of every document.
const allPrints = "all"

const (
	mostDesignTexts = 10
	mostDesignText  = 2000
	mostDesignFoot  = 200
	mostLogo        = 8 << 20
	mostLogoDots    = 12_000_000
)

var (
	inkColor    = regexp.MustCompile(`^#[0-9a-f]{6}$`)
	designText  = regexp.MustCompile(`^text([1-9]|[1-9][0-9])$`)
	paperBraces = regexp.MustCompile(`\{[^{}\n]{1,120}\}`)
	paperSizes  = map[string]float64{"small": 8.5, "usual": 9.5, "large": 10.5}
	// Millimeters beside the text.
	paperSides = map[string]float64{"narrow": 10, "usual": 15, "wide": 22}
)

func (d Design) empty() bool { return string(encode(d)) == "{}" }

// over fills in what a kind of document does not say itself.
func (l Look) over(all Look) Look {
	return Look{cmp.Or(l.Ink, all.Ink), cmp.Or(l.Size, all.Size), cmp.Or(l.Sides, all.Sides), cmp.Or(l.Head, all.Head), cmp.Or(l.Paper, all.Paper), cmp.Or(l.Foot, all.Foot)}
}

// designFor is the design of a kind of document with its whole look, in the
// words of this engine.
func (a *Engine) designFor(route string) Design {
	return a.wholeDesign(a.config.Designs[route], a.config.Designs[allPrints].Look)
}
func (a *Engine) wholeDesign(d Design, all Look) Design {
	d.Look = d.Look.over(all)
	words := a.words()
	d.Title, _ = words.own(d.Title)
	d.Foot, _ = words.own(d.Foot)
	named := func(in map[string]string) map[string]string {
		out := map[string]string{}
		for key, text := range in {
			out[key], _ = words.own(text)
		}
		return out
	}
	d.Names, d.Texts = named(d.Names), named(d.Texts)
	return d
}

// lookOf is the look of a kind of document for whoever may print it.
func (a *Engine) lookOf(route, locale string) Look {
	p, known := a.config.Prints[route]
	if a.config.Regions[locale].Language != "" {
		a = a.speaking(locale)
	}
	if !known || !a.opens(p.page(route)) {
		return Look{}
	}
	return a.designFor(route).Look
}

// css says the same to a browser.
func (l Look) css(roll bool) string {
	var out strings.Builder
	less := .5
	if roll {
		less = -.5
	}
	if side := paperSides[l.Sides]; l.Sides != "" && side > 0 {
		fmt.Fprintf(&out, "@page{margin:16mm %gmm 18mm}.bk-sheet{--side:%gmm}", side, side)
	}
	if l.Ink != "" {
		fmt.Fprintf(&out, ".bk-sheet{--ink:%s}", l.Ink)
	}
	if size := paperSizes[l.Size]; l.Size != "" && size > 0 {
		fmt.Fprintf(&out, ".bk-sheet{font-size:%gpt}", size+less)
	}
	if l.Foot != "" && !roll {
		fmt.Fprintf(&out, `@page{@bottom-left{content:%s;font:8pt system-ui,sans-serif;color:#6b7080;width:75%%}}`, cssText(l.Foot))
	}
	return out.String()
}

// cssText writes a text so that nothing in it can end it.
func cssText(v string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range v {
		if r < 128 && !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' {
			fmt.Fprintf(&out, `\%x `, r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String() + `"`
}

func inkFrom(v string) pdfInk {
	n, e := strconv.ParseUint(strings.TrimPrefix(v, "#"), 16, 32)
	if e != nil || v == "" {
		return pdfBlack
	}
	return pdfInk{float64(n>>16&255) / 255, float64(n>>8&255) / 255, float64(n&255) / 255}
}

// dark tells whether letters in this color can be read on white paper.
func (i pdfInk) dark() bool {
	light := 0.0
	for n, part := range []float64{.2126, .7152, .0722} {
		v := i[n]
		if v <= .03928 {
			v /= 12.92
		} else {
			v = math.Pow((v+.055)/1.055, 2.4)
		}
		light += part * v
	}
	return 1.05/(light+.05) >= 4.5
}

// A paperPiece is something in a printed document that can move, go away or
// have another name.
type paperPiece struct {
	name, title string
	// group is where it stands: parts, head, or a number for each table and
	// each list of facts.
	group, kind, about string
	named              bool // it has words of its own that can change
	kept               bool // the document is not complete without it
}

var markupTag = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9-]*)([^<>]*)>`)
var markupWord = regexp.MustCompile(`([a-z-]+)(?:="([^"]*)")?`)

// printPieces reads which pieces a document has, without a record. A part that
// the component only draws for another kind of document is left out.
func (a *Engine) printPieces(t *templates, route string) []paperPiece {
	var text strings.Builder
	a.flat(t, t.trees[a.config.Prints[route].Component], route, &text, 0)
	src := text.String()
	var out []paperPiece
	group, kind, groups, about, head := "parts", "part", 0, "", ""
	tags := markupTag.FindAllStringSubmatchIndex(src, -1)
	for i, at := range tags {
		tag, closes := strings.ToLower(src[at[4]:at[5]]), at[2] != at[3]
		switch tag {
		case "table", "dl", "header":
			if closes {
				group, kind, about = "parts", "part", ""
				break
			}
			groups++
			group, kind = strconv.Itoa(groups), map[string]string{"table": "column", "dl": "fact", "header": "head"}[tag]
		}
		if closes {
			continue
		}
		raw := ""
		if i+1 < len(tags) {
			raw = strings.TrimSpace(html.UnescapeString(src[at[1]:tags[i+1][0]]))
		}
		switch tag {
		case "h3":
			// The heading above a table tells two tables apart.
			if head = raw; strings.Contains(raw, "\x00") {
				head = ""
			}
		case "table", "dl", "header":
			about, head = head, ""
		}
		attrs := map[string]string{}
		for _, m := range markupWord.FindAllStringSubmatch(src[at[6]:at[7]], -1) {
			attrs[m[1]] = m[2]
		}
		p := paperPiece{name: attrs["data-piece"], title: attrs["data-title"], group: group, kind: kind, about: about}
		if p.name == "" || slices.ContainsFunc(out, func(x paperPiece) bool { return x.name == p.name }) {
			continue
		}
		if tag == "table" || tag == "dl" || tag == "header" {
			p.group, p.kind, p.about = "parts", "part", ""
		}
		kept, is := attrs["data-kept"]
		p.kept = is && kept != "logo"
		words := func(i int) string {
			if i+1 >= len(tags) {
				return ""
			}
			return strings.TrimSpace(html.UnescapeString(strings.ReplaceAll(src[tags[i][1]:tags[i+1][0]], "\x00", "")))
		}
		if tag == "th" || tag == "dt" {
			p.named, p.title = raw != "" && !strings.Contains(raw, "\x00") || p.title != "" && p.kind == "column", cmp.Or(p.title, words(i))
		} else if i+1 < len(tags) && tags[i+1][2] == tags[i+1][3] {
			if next := src[tags[i+1][4]:tags[i+1][5]]; (next == "h2" || next == "h3") && p.kind == "part" {
				p.named, p.title = true, cmp.Or(p.title, words(i+1))
			}
		}
		p.title = cmp.Or(p.title, a.word(p.name))
		out = append(out, p)
	}
	return out
}

// flat writes the texts of a component one after the other, with both sides of
// every question that depends on the record.
func (a *Engine) flat(t *templates, tree *syntax.Tree, route string, out *strings.Builder, depth int) {
	if tree == nil || depth > 20 {
		return
	}
	var walk func(n syntax.Node)
	list := func(l *syntax.ListNode) {
		if l != nil {
			for _, n := range l.Nodes {
				walk(n)
			}
		}
	}
	walk = func(n syntax.Node) {
		switch n := n.(type) {
		case *syntax.TextNode:
			out.Write(n.Text)
		case *syntax.ActionNode:
			if len(n.Pipe.Decl) > 0 {
				return
			}
			// {{label "Order"}} is a word as well.
			if c := n.Pipe.Cmds; len(c) == 1 && len(c[0].Args) == 2 && c[0].Args[0].String() == "label" {
				if s, ok := c[0].Args[1].(*syntax.StringNode); ok {
					out.WriteString(html.EscapeString(a.labelOf(s.Text)))
					return
				}
			}
			out.WriteByte(0)
		case *syntax.IfNode:
			is := a.askedRoute(n.Pipe, route)
			if is >= 0 {
				list(n.List)
			}
			if is <= 0 {
				list(n.ElseList)
			}
		case *syntax.RangeNode:
			list(n.List)
			list(n.ElseList)
		case *syntax.WithNode:
			list(n.List)
			list(n.ElseList)
		case *syntax.TemplateNode:
			a.flat(t, t.trees[n.Name], route, out, depth+1)
		}
	}
	list(tree.Root)
}

// askedRoute reads a question such as eq $r "quotes" "orders". It is 1 when the
// answer is yes for this kind of document, -1 when it is no, and 0 when the
// record decides.
func (a *Engine) askedRoute(pipe *syntax.PipeNode, route string) int {
	if pipe == nil || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) < 2 {
		return 0
	}
	args := pipe.Cmds[0].Args
	switch args[0].String() {
	case "eq":
		if len(args) < 3 {
			return 0
		}
		is := -1
		for _, x := range args[2:] {
			s, ok := x.(*syntax.StringNode)
			if !ok {
				return 0
			}
			if _, known := a.config.Prints[s.Text]; !known {
				return 0
			}
			if s.Text == route {
				is = 1
			}
		}
		return is
	case "and":
		is := 1
		for _, x := range args[1:] {
			if p, ok := x.(*syntax.PipeNode); ok {
				is = min(is, a.askedRoute(p, route))
			} else {
				is = min(is, 0)
			}
		}
		return is
	}
	return 0
}

// arranged puts names in the order of a design, without the hidden ones.
func (d Design) arranged(names []string, all bool) []int {
	rank := make([]int, len(names))
	last := -1
	for i, name := range names {
		if at := slices.Index(d.Order, name); at >= 0 {
			last = at
		}
		rank[i] = last
	}
	var out []int
	for i, name := range names {
		if all || !slices.Contains(d.Hidden, name) {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(x, y int) int { return rank[x] - rank[y] })
	return out
}

// textNames are the texts of a design, in a steady order.
func (d Design) textNames() []string {
	names := sortedKeys(d.Texts)
	slices.SortStableFunc(names, func(x, y string) int { return len(x) - len(y) })
	return names
}

// An element is a part of markup by its place in the source, so that what does
// not change comes out as it was.
type element struct {
	tag                      string
	attrs                    map[string]string
	start, open, close, stop int
	kids                     []*element
}

func (n *element) has(name string) bool { _, ok := n.attrs[name]; return ok }

// paperSafe puts spaces in place of what no document can hold, such as the
// line break that a text from a word processor brings. Each place stays where
// it was.
func paperSafe(src []byte) []byte {
	out := src
	for i := 0; i < len(src); {
		r, n := utf8.DecodeRune(src[i:])
		if r < ' ' && r != '\n' && r != '\t' && r != '\r' || r == utf8.RuneError && n == 1 || r == 0xFFFE || r == 0xFFFF {
			if &out[0] == &src[0] {
				out = slices.Clone(src)
			}
			for j := range n {
				out[i+j] = ' '
			}
		}
		i += n
	}
	return out
}

func readElements(src []byte) (*element, error) {
	d := xml.NewDecoder(bytes.NewReader(src))
	d.Strict, d.AutoClose, d.Entity = false, xml.HTMLAutoClose, xml.HTMLEntity
	root := &element{close: len(src), stop: len(src)}
	stack := []*element{root}
	at := 0
	for {
		t, e := d.Token()
		if e == io.EOF {
			return root, nil
		}
		if e != nil {
			return nil, fmt.Errorf("the print component is not well formed: %w", e)
		}
		to := int(d.InputOffset())
		top := stack[len(stack)-1]
		switch t := t.(type) {
		case xml.StartElement:
			n := &element{tag: strings.ToLower(t.Name.Local), attrs: map[string]string{}, start: at, open: to, close: to, stop: to}
			for _, x := range t.Attr {
				n.attrs[x.Name.Local] = x.Value
			}
			top.kids = append(top.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			// A tag such as br has no end of its own. What was read by now is
			// what comes after it.
			if to > at && !bytes.HasPrefix(src[at:to], []byte("</")) {
				continue
			}
			top.close, top.stop = at, to
		}
		at = to
	}
}

// A designer writes a document again in the order of a design.
type designer struct {
	Design
	src  []byte
	logo int
	// fill reads the fields in the texts.
	fill   func(string) string
	titled bool
	out    bytes.Buffer
}

// A paperUnit is a piece as it stands between others: an element, or a dt with
// the dd behind it.
type paperUnit struct {
	name  string
	parts []*element
}

func (d *designer) draw() ([]byte, error) {
	root, e := readElements(d.src)
	if e != nil {
		return nil, e
	}
	if d.logo == 0 {
		// The name of the company can only make room for its logo.
		d.Hidden = slices.DeleteFunc(slices.Clone(d.Hidden), root.keptForLogo)
	}
	d.inside(root, root, nil)
	return d.out.Bytes(), nil
}

// keptForLogo tells whether a piece only goes away when there is a logo.
func (n *element) keptForLogo(name string) bool {
	return n.attrs["data-piece"] == name && n.attrs["data-kept"] == "logo" || slices.ContainsFunc(n.kids, func(k *element) bool { return k.keptForLogo(name) })
}

func (d *designer) units(n *element) (list []any) {
	for i := 0; i < len(n.kids); i++ {
		k := n.kids[i]
		name := k.attrs["data-piece"]
		if name == "" || k.tag == "th" {
			list = append(list, k)
			continue
		}
		u := &paperUnit{name, []*element{k}}
		for k.tag == "dt" && i+1 < len(n.kids) && n.kids[i+1].tag == "dd" {
			i++
			u.parts = append(u.parts, n.kids[i])
		}
		list = append(list, u)
	}
	return list
}

// inside writes what stands in an element. named is the heading or the cell
// that gets another name.
func (d *designer) inside(root, n *element, columns []int) {
	if name := d.Names[n.attrs["data-piece"]]; name != "" && (n.tag == "th" || n.tag == "dt") {
		d.out.WriteString(html.EscapeString(name))
		return
	}
	if n.tag == "h1" && d.Title != "" && !d.titled && !n.has("data-kept") {
		d.titled = true
		d.out.WriteString(html.EscapeString(d.Title))
		return
	}
	if n.tag == "tr" && columns != nil && len(n.kids) == columns[0] {
		for _, i := range columns[1:] {
			d.element(root, n.kids[i], nil)
		}
		return
	}
	if n.tag == "table" {
		columns = d.columns(n)
	}
	if n.has("data-company") && d.logo > 0 {
		fmt.Fprintf(&d.out, `<img class="bk-logo" data-logo src="/print-logo?v=%d" alt="">`, d.logo)
	}
	list := d.units(n)
	var names []string
	var units []*paperUnit
	for _, x := range list {
		if u, ok := x.(*paperUnit); ok {
			names, units = append(names, u.name), append(units, u)
		}
	}
	if n == root {
		names = append(names, d.textNames()...)
	}
	order := d.arranged(names, false)
	// Each piece takes the place of one that shows, and the texts go along with
	// the piece behind them.
	next := func(last bool) {
		for len(order) > 0 {
			i := order[0]
			order = order[1:]
			if i < len(units) {
				d.unit(root, units[i])
				if !last {
					return
				}
				continue
			}
			d.text(names[i])
		}
	}
	// Other elements keep their place. A company on the right changes places
	// with the title.
	turned := n.tag == "header" && n.has("data-letterhead") && d.Head == "turned" && len(n.kids) == 2
	at, head := n.open, strings.NewReplacer(` data-align="right"`, "")
	for i, x := range list {
		switch x := x.(type) {
		case *paperUnit:
			d.out.Write(d.src[at:x.parts[0].start])
			at = x.parts[len(x.parts)-1].stop
			if !slices.Contains(d.Hidden, x.name) {
				next(false)
			}
		case *element:
			d.out.Write(d.src[at:x.start])
			at = x.stop
			if turned {
				x = n.kids[1-i]
				tag := head.Replace(string(d.src[x.start:x.open]))
				if i == 1 {
					tag = strings.TrimSuffix(tag, ">") + ` data-align="right">`
				}
				d.out.WriteString(tag)
				d.inside(root, x, nil)
				d.out.Write(d.src[x.close:x.stop])
				continue
			}
			d.element(root, x, columns)
		}
	}
	d.out.Write(d.src[at:n.close])
	next(true)
}

func (d *designer) element(root, n *element, columns []int) {
	d.out.Write(d.src[n.start:n.open])
	d.inside(root, n, columns)
	d.out.Write(d.src[n.close:n.stop])
}

// unit writes a piece, with its heading in other words when it has them.
func (d *designer) unit(root *element, u *paperUnit) {
	at := u.parts[0].start
	for _, n := range u.parts {
		d.out.Write(d.src[at:n.start])
		at = n.stop
		name := d.Names[u.name]
		if name == "" || len(n.kids) == 0 || n.kids[0].tag != "h2" && n.kids[0].tag != "h3" {
			d.element(root, n, nil)
			continue
		}
		head := n.kids[0]
		d.out.Write(d.src[n.start:head.open])
		d.out.WriteString(html.EscapeString(name))
		rest := *n
		rest.open, rest.kids = head.close, n.kids[1:]
		d.inside(root, &rest, nil)
		d.out.Write(d.src[n.close:n.stop])
	}
}

func (d *designer) text(name string) {
	text := strings.TrimSpace(d.fill(d.Texts[name]))
	if text == "" {
		return
	}
	d.out.WriteString(`<section class="bk-text bk-keep">`)
	if head := d.Names[name]; head != "" {
		d.out.WriteString("<h2>" + html.EscapeString(head) + "</h2>")
	}
	d.out.WriteString("<p>" + html.EscapeString(text) + "</p></section>")
}

// columns reads the heads of a table: how many there are, and which of them
// show in which order.
func (d *designer) columns(n *element) []int {
	for _, head := range n.kids {
		if head.tag != "thead" || len(head.kids) == 0 {
			continue
		}
		var names []string
		marked := false
		for _, c := range head.kids[0].kids {
			names = append(names, c.attrs["data-piece"])
			marked = marked || c.attrs["data-piece"] != ""
		}
		if marked {
			return append([]int{len(names)}, d.arranged(names, false)...)
		}
	}
	return nil
}

// designed gives a printed document the design of its kind.
func (p *printer) designed(src []byte, id int) ([]byte, error) {
	d := p.design
	logo := p.a.logoID()
	if d.Title == "" && d.Head != "turned" && len(d.Order)+len(d.Hidden)+len(d.Names)+len(d.Texts)+logo == 0 {
		return src, nil
	}
	r := p.a.resource(p.route)
	row := p.a.printRow(r, id)
	w := &designer{Design: d, src: paperSafe(src), logo: logo, fill: func(text string) string {
		return paperBraces.ReplaceAllStringFunc(text, func(name string) string {
			name = name[1 : len(name)-1]
			if name == "number" {
				return plain(row["number"])
			}
			// A role that does not see the field prints nothing there.
			if f := r.fieldOrNil(name); f != nil && !f.protected() {
				if f.kind() == "date" && row[f.Name] != nil {
					return p.a.fullDate(row[f.Name]) // Paper lasts, so it names the year.
				}
				return p.view.cell(*f, row)
			}
			return ""
		})
	}}
	return w.draw()
}

// pdfLook is the look of a PDF with the picture at its head.
type pdfLook struct {
	Look
	logo pictures.Image
}

func (a *Engine) pdfLook(l Look) pdfLook { return pdfLook{l, a.logoImage()} }

// designFields are what a text can name between braces.
func (a *Engine) designFields(route string) []Row {
	r := a.resource(route)
	out := []Row{{"name": "number", "label": a.say("Number")}}
	for _, f := range r.Fields {
		if f.Key != "id" && f.Key != "version" && !f.protected() && !f.Private {
			out = append(out, Row{"name": f.Name, "label": f.Label})
		}
	}
	// Two fields can have the same label, so those also say their name.
	count := map[string]int{}
	for _, f := range out {
		count[strings.ToLower(plain(f["label"]))]++
	}
	for _, f := range out {
		if label := plain(f["label"]); count[strings.ToLower(label)] > 1 && f["name"] != "number" {
			f["label"] = label + " (" + plain(f["name"]) + ")"
		}
	}
	return out
}

// designRow is what the page of an administrator shows of a design.
func (v *view) designRow(route string) (Row, error) {
	a := v.a
	if a.policy != nil || a.main().config.OwnFields == nil {
		return nil, nil
	}
	types := []Row{}
	for _, name := range sortedKeys(a.config.Prints) {
		types = append(types, Row{"route": name, "label": a.labelOf(name), "changed": !a.config.Designs[name].empty()})
	}
	slices.SortStableFunc(types, func(x, y Row) int { return strings.Compare(plain(x["label"]), plain(y["label"])) })
	first := ""
	if a.follower() {
		first = *a.first.name.Load()
	}
	d := a.config.Designs[route]
	out := Row{"types": types, "first": first, "changed": !d.empty(), "route": route, "look": d.Look, "general": a.config.Designs[allPrints].Look, "groups": []Row{}, "title": d.Title, "usual": "", "sample": 0, "roll": false, "fields": []Row{}, "logo": a.logoID(), "logoed": a.config.Letterhead != "", "ink": cmp.Or(d.Ink, a.config.Designs[allPrints].Ink, "#1d4e89")}
	if _, known := a.config.Prints[route]; !known {
		return out, nil
	}
	out["sample"] = a.samplePrint(route)
	out["roll"] = roll(a.config.Prints[route].Paper)
	out["fields"] = a.designFields(route)
	t, e := a.templates(v, Row{"route": route, "id": 0}, io.Discard)
	if e != nil {
		return nil, e
	}
	pieces := a.printPieces(t, route)
	var groups []Row
	for _, p := range pieces {
		if !slices.ContainsFunc(groups, func(g Row) bool { return g["name"] == p.group }) {
			groups = append(groups, Row{"name": p.group, "kind": p.kind, "about": p.about})
		}
	}
	if !slices.ContainsFunc(groups, func(g Row) bool { return g["name"] == "parts" }) {
		groups = append(groups, Row{"name": "parts", "kind": "part", "about": ""})
	}
	slices.SortStableFunc(groups, func(x, y Row) int {
		return strings.Compare(strings.Replace(plain(x["name"]), "parts", "", 1), strings.Replace(plain(y["name"]), "parts", "", 1))
	})
	for _, g := range groups {
		var names []string
		var here []paperPiece
		for _, p := range pieces {
			if p.group == g["name"] {
				names, here = append(names, p.name), append(here, p)
			}
		}
		if g["name"] == "parts" {
			for _, name := range d.textNames() {
				names, here = append(names, name), append(here, paperPiece{name: name, named: true})
			}
		}
		items := []Row{}
		for _, i := range d.arranged(names, true) {
			p := here[i]
			text, own := d.Texts[p.name]
			items = append(items, Row{"name": p.name, "title": p.title, "named": p.named, "kept": p.kept, "shown": !slices.Contains(d.Hidden, p.name), "words": d.Names[p.name], "own": own, "text": a.bracesOut(route, text)})
		}
		g["items"] = items
	}
	out["groups"] = groups
	return out, nil
}

// samplePrint is the newest record of a kind.
func (a *Engine) samplePrint(route string) int {
	rows := a.state.all
	if a.main().state.distant(route) != nil {
		if l, ok := (&view{a: a, cache: map[string][]Row{}}).listOf(route).(*list); ok {
			rows = func(string) []Row { return l.newest(1) }
		}
	}
	list := rows(route)
	if len(list) == 0 {
		return 0
	}
	return num(list[len(list)-1]["id"])
}

// bracesOut writes fields in a text with the words that people know them by,
// and bracesIn reads those.
func (a *Engine) bracesOut(route, text string) string {
	fields := a.designFields(route)
	return paperBraces.ReplaceAllStringFunc(text, func(name string) string {
		for _, f := range fields {
			if f["name"] == name[1:len(name)-1] {
				return "{" + plain(f["label"]) + "}"
			}
		}
		return name
	})
}
func (a *Engine) bracesIn(route, text string) (string, error) {
	fields := a.designFields(route)
	var wrong error
	text = paperBraces.ReplaceAllStringFunc(text, func(name string) string {
		word := strings.TrimSpace(name[1 : len(name)-1])
		for _, key := range []string{"name", "label"} {
			for _, f := range fields {
				if strings.EqualFold(plain(f[key]), word) {
					return "{" + plain(f["name"]) + "}"
				}
			}
		}
		if wrong == nil {
			wrong = fmt.Errorf("there is no field %s to fill in", word)
		}
		return name
	})
	return text, wrong
}

func (a *Engine) tidyLook(l Look) (Look, error) {
	if l.Ink = strings.ToLower(strings.TrimSpace(l.Ink)); l.Ink != "" {
		if !inkColor.MatchString(l.Ink) {
			return l, fmt.Errorf("choose a color")
		}
		if !inkFrom(l.Ink).dark() {
			return l, fmt.Errorf("this color is hard to read on white paper. Choose a darker one")
		}
	}
	_, size := paperSizes[l.Size]
	_, side := paperSides[l.Sides]
	if l.Size != "" && !size || l.Sides != "" && !side || !slices.Contains([]string{"", "usual", "turned"}, l.Head) || !slices.Contains([]string{"", "A4", "Letter"}, l.Paper) {
		return l, fmt.Errorf("choose one of the looks")
	}
	var e error
	l.Foot, e = a.printable(l.Foot, mostDesignFoot, false)
	return l, e
}

// printable checks words that go on paper. The letters of a PDF do not cover
// every language, and a document without a PDF cannot go out by email.
func (a *Engine) printable(text string, most int, lines bool) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if utf8.RuneCountInString(text) > most {
		return text, fmt.Errorf("a text here has at most %d characters", most)
	}
	for _, r := range text {
		if unicode.IsControl(r) && (r != '\n' || !lines) {
			return text, fmt.Errorf("use letters, numbers and signs")
		}
	}
	l := &pdfLayout{}
	l.letters(a.main().word("January"))
	if l.err == nil {
		if l.letters(text); l.err != nil {
			return text, l.err
		}
	}
	return text, nil
}

func (a *Engine) tidyDesign(route string, d Design) (Design, error) {
	look, e := a.tidyLook(d.Look)
	if e != nil {
		return d, e
	}
	if route == allPrints {
		return Design{Look: look}, nil
	}
	if roll(a.config.Prints[route].Paper) {
		look.Paper, look.Sides, look.Foot, look.Head = "", "", "", ""
	}
	out := Design{Look: look, Names: map[string]string{}, Texts: map[string]string{}}
	if out.Title, e = a.printable(d.Title, 80, false); e != nil {
		return d, e
	}
	if len(d.Texts) > mostDesignTexts {
		return d, fmt.Errorf("a document has room for %d texts of your own", mostDesignTexts)
	}
	for _, name := range sortedKeys(d.Texts) {
		if !designText.MatchString(name) {
			return d, fmt.Errorf("a text is called text1, text2 and so on")
		}
		text, e := a.printable(d.Texts[name], mostDesignText, true)
		if e == nil {
			text, e = a.bracesIn(route, text)
		}
		if e != nil {
			return d, e
		}
		if text != "" {
			out.Texts[name] = text
		}
	}
	t, e := a.templates(&view{a: a, cache: map[string][]Row{}}, Row{"route": route, "id": 0}, io.Discard)
	if e != nil {
		return d, e
	}
	pieces := a.printPieces(t, route)
	var usual []string
	for _, p := range pieces {
		usual = append(usual, p.name)
		if slices.Contains(d.Hidden, p.name) {
			if p.kept {
				return d, fmt.Errorf("the document is not complete without %s", p.title)
			}
			out.Hidden = append(out.Hidden, p.name)
		}
		if name, e := a.printable(d.Names[p.name], 80, false); e != nil {
			return d, e
		} else if name != "" && p.named && name != p.title {
			out.Names[p.name] = name
		}
	}
	usual = append(usual, out.textNames()...)
	for _, name := range out.textNames() {
		if out.Names[name], e = a.printable(d.Names[name], 80, false); e != nil {
			return d, e
		}
		if out.Names[name] == "" {
			delete(out.Names, name)
		}
	}
	for _, name := range d.Order {
		if slices.Contains(usual, name) && !slices.Contains(out.Order, name) {
			out.Order = append(out.Order, name)
		}
	}
	// The usual order needs no list, so a later version can still change it.
	sorted := true
	for i, at := range out.arranged(usual, true) {
		sorted = sorted && i == at
	}
	if sorted {
		out.Order = nil
	}
	if len(out.Names) == 0 {
		out.Names = nil
	}
	if len(out.Texts) == 0 {
		out.Texts = nil
	}
	return out, nil
}

// changeDesign saves a design, takes it away, or shows what one looks like
// before anybody saves it.
func (a *Engine) changeDesign(in Row) (Row, error) {
	asked := a
	a = a.main()
	if a.config.OwnFields == nil {
		return nil, missing
	}
	route := argString(in, "resource")
	_, known := a.config.Prints[route]
	if !known && route != allPrints {
		return nil, fmt.Errorf("choose which document to change")
	}
	read := func() (Design, error) {
		text, ok := in["design"].(string)
		if !ok {
			text = string(encode(in["design"]))
		}
		var d Design
		if strictJSON([]byte(text), &d) != nil {
			return d, fmt.Errorf("a design has a title, order, hidden, names, texts and a look")
		}
		return asked.tidyDesign(route, d)
	}
	op := argString(in, "op")
	if op == "preview" {
		d, e := read()
		if e != nil {
			return nil, e
		}
		return asked.previewDesign(route, d, argString(in, "on"), idIn(in["id"]))
	}
	if a.follower() {
		return nil, fmt.Errorf("every company has the same printed documents. Change them in %s", *a.first.name.Load())
	}
	own := a.snapshotModel().own()
	name := "all documents"
	if known {
		name = inside(a.resource(route).plural())
	}
	message := "Change how " + name + " print"
	before := own.Designs[route]
	switch op {
	case "save":
		d, e := read()
		if e != nil {
			return nil, e
		}
		if own.Designs[route] = d; d.empty() {
			delete(own.Designs, route)
		}
	case "reset":
		delete(own.Designs, route)
		message = "Print " + name + " as usual again"
	default:
		return nil, fmt.Errorf("expected save, reset or preview")
	}
	if !bytesEqual(own.Designs[route], before) {
		if e := a.redefine(own, message); e != nil {
			return nil, e
		}
	}
	return Row{"resource": route, "changed": !a.config.Designs[route].empty()}, nil
}

// previewDesign draws one record with a design that is not saved.
func (a *Engine) previewDesign(route string, d Design, on string, id int) (Row, error) {
	general := a.config.Designs[allPrints].Look
	if route == allPrints {
		route, general, d = on, d.Look, a.config.Designs[on]
	}
	p, known := a.config.Prints[route]
	if !known {
		return nil, fmt.Errorf("choose which document to change")
	}
	if id == 0 || a.state.find(route, id) == nil {
		id = a.samplePrint(route)
	}
	if id == 0 {
		return Row{"id": 0, "html": "", "css": ""}, nil
	}
	b := a
	if p.Outside {
		b = a.towards(route, id)
	}
	args := map[string][]string{}
	if period, e := b.printPeriod(route, ""); e != nil {
		return nil, e
	} else if period != "" {
		args["period"] = []string{period}
	}
	press, e := b.printer(&view{a: b, args: args, cache: map[string][]Row{}}, route, id)
	if e != nil {
		return nil, e
	}
	press.design = b.wholeDesign(d, general)
	var sheet bytes.Buffer
	if e = press.sheet(&sheet, id); e != nil {
		return nil, e
	}
	paper := b.paperOf(p, press.design.Look)
	css := strings.ReplaceAll(printStyle(paper, true, press.design.Look), ":root{", ":host{")
	if more, e := os.ReadFile(filepath.Join(a.main().opt.Dir, "public", "print.css")); e == nil {
		css += string(more)
	}
	page := fmt.Sprintf(`<article class="bk-sheet" lang="%s" dir="%s">%s</article>`, b.words().code(), b.words().side(), sheet.Bytes())
	return Row{"id": id, "html": page, "css": css, "paper": paper, "foot": press.design.Foot, "number": numberOf(a.resource(route), id)}, nil
}

// logoTitle marks the picture at the head of documents among the files of the
// company. A file that somebody adds there cannot have this name.
const logoTitle = "/logo.png"

func (k *filing) logos(s *State, about string) []Row {
	return slices.DeleteFunc(slices.Clone(k.ofRecord(s, about)), func(x Row) bool { return argString(x, k.title) != logoTitle })
}

// logoAbout is the record that the picture belongs to.
func (a *Engine) logoAbout() string {
	if a.config.Letterhead == "" || a.config.Files == nil {
		return ""
	}
	id := a.main().samplePrint(a.config.Letterhead)
	if id == 0 {
		return ""
	}
	return joinRecord(a.config.Letterhead, id)
}
func (a *Engine) logoRow() (*filing, Row) {
	about := a.logoAbout()
	if about == "" {
		return nil, nil
	}
	k := a.filing()
	list := k.logos(&k.full.state, about)
	if len(list) == 0 {
		return k, nil
	}
	return k, list[len(list)-1]
}
func (a *Engine) logoID() int {
	_, x := a.logoRow()
	return num(x["id"])
}
func (a *Engine) logoBytes() []byte {
	k, x := a.logoRow()
	if x == nil {
		return nil
	}
	raw, e := a.main().readBlob(argString(x, k.store), argString(x, k.key))
	if e != nil {
		return nil // Documents go on without the picture.
	}
	return raw
}
func (a *Engine) logoImage() pictures.Image {
	raw := a.logoBytes()
	if raw == nil {
		return nil
	}
	m, e := png.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil
	}
	return m
}

// smallLogo reads a picture and keeps what paper needs of it. Only the dots
// stay, so nothing else that was in the file goes out with a document.
func smallLogo(raw []byte) ([]byte, error) {
	wrong := fmt.Errorf("choose a picture that is a PNG, a JPEG or a GIF")
	size, _, e := pictures.DecodeConfig(bytes.NewReader(raw))
	if e != nil || size.Width < 1 || size.Height < 1 {
		return nil, wrong
	}
	if size.Width*size.Height > mostLogoDots || size.Width > 20000 || size.Height > 20000 {
		return nil, fmt.Errorf("this picture is too large")
	}
	m, _, e := pictures.Decode(bytes.NewReader(raw))
	if e != nil {
		return nil, wrong
	}
	box := m.Bounds()
	if box.Empty() || box.Dx() > size.Width || box.Dy() > size.Height {
		return nil, wrong
	}
	scale := min(1, 900/float64(box.Dx()), 400/float64(box.Dy()))
	to := pictures.NewNRGBA(pictures.Rect(0, 0, max(1, int(float64(box.Dx())*scale)), max(1, int(float64(box.Dy())*scale))))
	w, h := to.Bounds().Dx(), to.Bounds().Dy()
	for y := range h {
		// Only the lines that are needed are there twice.
		y0 := y * box.Dy() / h
		y1 := max(y0+1, (y+1)*box.Dy()/h)
		from := pictures.NewNRGBA(pictures.Rect(0, 0, box.Dx(), y1-y0))
		draw.Draw(from, from.Bounds(), m, box.Min.Add(pictures.Pt(0, y0)), draw.Src)
		for x := range w {
			// The average of the dots that end up here.
			x0 := x * box.Dx() / w
			x1 := max(x0+1, (x+1)*box.Dx()/w)
			var sum [4]uint64
			for yy := range y1 - y0 {
				for xx := x0; xx < x1; xx++ {
					dot := from.Pix[from.PixOffset(xx, yy):]
					alpha := uint64(dot[3])
					sum[0], sum[1], sum[2], sum[3] = sum[0]+uint64(dot[0])*alpha, sum[1]+uint64(dot[1])*alpha, sum[2]+uint64(dot[2])*alpha, sum[3]+alpha
				}
			}
			dot := to.Pix[to.PixOffset(x, y):]
			if sum[3] > 0 {
				dot[0], dot[1], dot[2] = uint8(sum[0]/sum[3]), uint8(sum[1]/sum[3]), uint8(sum[2]/sum[3])
			}
			dot[3] = uint8(sum[3] / uint64((x1-x0)*(y1-y0)))
		}
	}
	var out bytes.Buffer
	if e = png.Encode(&out, to); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}

// logoHTTP shows the picture, and takes one from whoever may change the company.
func (a *Engine) logoHTTP(w http.ResponseWriter, r *http.Request, editor bool) bool {
	switch r.URL.Path {
	case "/print-logo":
		raw := a.logoBytes()
		if raw == nil || r.Method != "GET" && r.Method != "HEAD" {
			http.NotFound(w, r)
			return true
		}
		a.sendFile(w, r, "logo.png", "image/png", raw)
		return true
	case "/api/print-logo":
	default:
		return false
	}
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	e := a.keepLogo(w, r, editor)
	if e == nil && r.Header.Get("Accept") != "application/json" {
		http.Redirect(w, r, a.formReturn(r), http.StatusSeeOther)
		return true
	}
	result(w, Row{"logo": a.logoID()}, e)
	return true
}
func (a *Engine) keepLogo(w http.ResponseWriter, r *http.Request, editor bool) error {
	if a.config.Letterhead == "" || a.config.Files == nil {
		return missing
	}
	if may, e := a.may("edit", a.config.Letterhead); e != nil || !may || !editor || a.actor.Support != nil {
		return forbidden
	}
	about := a.logoAbout()
	if about == "" {
		return fmt.Errorf("fill in the name of the company first")
	}
	r.Body = http.MaxBytesReader(w, r.Body, mostLogo+formRoom)
	if e := r.ParseMultipartForm(mostLogo + formRoom); e != nil && !errors.Is(e, http.ErrNotMultipart) {
		return fmt.Errorf("choose a picture of at most %d MB", mostLogo>>20)
	}
	k := a.filing()
	s := k.full.state.clone()
	old := k.logos(&s, about)
	if r.PostForm.Get("do") != "remove" {
		sent, e := k.sent(r)
		if e != nil {
			return e
		}
		if len(sent) != 1 {
			return fmt.Errorf("choose a picture that is a PNG, a JPEG or a GIF")
		}
		raw, e := smallLogo(sent[0].raw)
		if e != nil {
			return e
		}
		id, e := k.add(a, &s, about, "logo.png", raw)
		if e != nil {
			return e
		}
		s.edit(k.r.Route, id)[k.title] = logoTitle
	}
	for _, x := range old {
		k.take(&s, num(x["id"]), "")
	}
	return a.main().commit(s)
}

func (a *Engine) checkLetterhead() error {
	if route := a.config.Letterhead; route != "" && (a.config.Files == nil || !slices.Contains(a.config.Singles, route)) {
		return fmt.Errorf("Letterhead names a single record, and needs Files")
	}
	if _, taken := a.config.Prints[allPrints]; taken {
		return fmt.Errorf("a print cannot be called %s", allPrints)
	}
	return nil
}
