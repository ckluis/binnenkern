package binnenkern

import (
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	pictures "image"
	"image/color"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// A document on paper is drawn once, by its print component. The browser
// prints it, and this file turns the same markup into a PDF for a download or
// an email. It knows the parts of a business document and no style sheet:
//
//	h1 h2 h3 p strong small   text. Line breaks inside a p are kept.
//	table                     the head is repeated on every page. A cell with
//	                          the class num is set to the right.
//	dl                        names and values. data-sums sets them to the
//	                          right, and data-total on a row draws a line.
//	data-columns              children side by side, as wide as "3 2" says
//	data-align="right"        text to the right
//	data-rule                 a line below
//	data-tint                 a quiet background
//	data-sign                 places to sign
//	data-paper="no"           for the screen only
//	bk-keep                   stays on one page
//
// The letters are those of the two Helvetica fonts that every reader has, for
// the languages of western Europe. A document with other letters is refused
// here and printed from the browser instead.

const (
	pdfSide   = 43.0 // 15 mm
	pdfTop    = 46.0
	pdfBottom = 52.0
)

var pdfPapers = map[string][2]float64{"A4": {595.28, 841.89}, "Letter": {612, 792}, "80mm": {226.77, 0}, "58mm": {164.41, 0}}

// The widths of the characters 32 to 255, in thousandths of the size.
var pdfWidths = [2][224]int{
	{278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556, 1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556, 333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584, 750, 556, 350, 222, 556, 333, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350, 350, 222, 222, 333, 333, 350, 556, 1000, 333, 1000, 500, 333, 944, 350, 500, 667, 278, 333, 556, 556, 556, 556, 260, 556, 333, 737, 370, 556, 584, 333, 737, 552, 400, 549, 333, 333, 333, 576, 537, 333, 333, 333, 365, 556, 834, 834, 834, 611, 667, 667, 667, 667, 667, 667, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278, 722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611, 556, 556, 556, 556, 556, 556, 889, 500, 556, 556, 556, 556, 278, 278, 278, 278, 556, 556, 556, 556, 556, 556, 556, 549, 611, 556, 556, 556, 556, 500, 556, 500},
	{278, 333, 474, 556, 556, 889, 722, 238, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 333, 333, 584, 584, 584, 611, 975, 722, 722, 722, 722, 667, 611, 778, 722, 278, 556, 722, 611, 833, 722, 778, 667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 333, 278, 333, 584, 556, 333, 556, 611, 556, 611, 556, 333, 611, 611, 278, 278, 556, 278, 889, 611, 611, 611, 611, 389, 556, 333, 611, 556, 778, 556, 556, 500, 389, 280, 389, 584, 750, 556, 350, 278, 556, 500, 1000, 556, 556, 333, 1000, 667, 333, 1000, 350, 611, 350, 350, 278, 278, 500, 500, 350, 556, 1000, 333, 1000, 556, 333, 944, 350, 500, 667, 278, 333, 556, 556, 556, 556, 280, 556, 333, 737, 370, 556, 584, 333, 737, 552, 400, 549, 333, 333, 333, 576, 556, 333, 333, 333, 365, 556, 834, 834, 834, 611, 722, 722, 722, 722, 722, 722, 1000, 722, 667, 667, 667, 667, 278, 278, 278, 278, 722, 722, 778, 778, 778, 778, 778, 584, 778, 722, 722, 722, 722, 667, 667, 611, 556, 556, 556, 556, 556, 556, 889, 556, 556, 556, 556, 556, 278, 278, 278, 278, 611, 611, 611, 611, 611, 611, 611, 549, 611, 611, 611, 611, 611, 556, 611, 556},
}

type pdfInk [3]float64

var (
	pdfBlack = pdfInk{.114, .129, .169}
	pdfGray  = pdfInk{.38, .4, .46}
	pdfRule  = pdfInk{.72, .74, .79}
	pdfFaint = pdfInk{.886, .894, .92}
	pdfTint  = pdfInk{.957, .961, .973}
)

type pdfStyle struct {
	size  float64
	bold  bool
	ink   pdfInk
	right bool
}

// pdfOp draws a text, a line or a filled box. y counts down from the top of
// its block.
type pdfOp struct {
	kind       byte
	x, y, w, h float64
	text       string
	style      pdfStyle
}

// pdfBlock is what a page break never cuts.
type pdfBlock struct {
	height float64
	ops    []pdfOp
	// space is a gap that disappears at the top of a page.
	space bool
	// head is drawn again when the block starts a new page.
	head *pdfBlock
	// with keeps a heading on the page of what follows it.
	with bool
}

type markup struct {
	tag   string
	attrs map[string]string
	kids  []*markup
	text  string
}

func (n *markup) has(name string) bool { _, ok := n.attrs[name]; return ok }
func (n *markup) class(name string) bool {
	return slices.Contains(strings.Fields(n.attrs["class"]), name)
}

// readMarkup reads what a component wrote.
func readMarkup(src []byte) (*markup, error) {
	d := xml.NewDecoder(bytes.NewReader(src))
	d.Strict, d.AutoClose, d.Entity = false, xml.HTMLAutoClose, xml.HTMLEntity
	root := &markup{tag: "div"}
	stack := []*markup{root}
	for {
		t, e := d.Token()
		if e == io.EOF {
			return root, nil
		}
		if e != nil {
			return nil, fmt.Errorf("the print component is not well formed: %w", e)
		}
		top := stack[len(stack)-1]
		switch t := t.(type) {
		case xml.StartElement:
			n := &markup{tag: strings.ToLower(t.Name.Local), attrs: map[string]string{}}
			for _, x := range t.Attr {
				n.attrs[x.Name.Local] = x.Value
			}
			top.kids = append(top.kids, n)
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			top.kids = append(top.kids, &markup{text: string(t)})
		}
	}
}

// letterMissing is a letter that the fonts of a PDF do not have.
type letterMissing struct{ error }

// winAnsi writes a text in the letters of the fonts.
func winAnsi(v string) (string, error) {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r == '\n' || r >= 0x20 && r < 0x7f || r >= 0xa0 && r <= 0xff:
			b.WriteByte(byte(r))
		case r == '\t' || r == '\u202f' || r == '\u2009' || r == '\u2007':
			b.WriteByte(' ')
		case r == '\u2010' || r == '\u2011':
			b.WriteByte('-')
		case r == '\u2212':
			b.WriteByte(0x96)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		case symbolAt(r) >= 0:
			b.WriteByte(symbolByte(symbolAt(r)))
		default:
			at := strings.IndexRune(pdfExtra, r)
			if at < 0 {
				return "", letterMissing{fmt.Errorf("a PDF cannot show the letter %q yet. Print the document from the browser and save it as a PDF there", string(r))}
			}
			b.WriteByte(byte(0x80 + len([]rune(pdfExtra[:at]))))
		}
	}
	return b.String(), nil
}

// The characters 128 to 159. A space marks a place without one.
const pdfExtra = "€ ‚ƒ„…†‡ˆ‰Š‹Œ Ž  ‘’“”•–—˜™š›œ žŸ"

// Letters of technical texts, such as 24 Ω ± 5 %, come from a second font that
// every reader has. A text holds them as the bytes 1 to 8 and 14 to 31.
var pdfSymbols = []struct {
	letter rune
	code   byte
	width  int
}{{'Ω', 87, 768}, {'Δ', 68, 612}, {'μ', 109, 576}, {'π', 112, 549}, {'α', 97, 631}, {'β', 98, 549}, {'γ', 103, 411}, {'θ', 113, 521},
	{'λ', 108, 549}, {'σ', 115, 603}, {'φ', 102, 521}, {'Σ', 83, 592}, {'Φ', 70, 763}, {'≤', 163, 549}, {'≥', 179, 549}, {'≠', 185, 549},
	{'≈', 187, 549}, {'∞', 165, 713}, {'√', 214, 549}, {'→', 174, 987}, {'←', 172, 987}, {'↑', 173, 603}, {'↓', 175, 603}, {'′', 162, 247}, {'″', 178, 411}}

func symbolAt(r rune) int {
	switch r {
	case '\u2126':
		r = 'Ω'
	case '\u2206':
		r = 'Δ'
	}
	for i, s := range pdfSymbols {
		if s.letter == r {
			return i
		}
	}
	return -1
}
func symbolByte(i int) byte {
	if i < 8 {
		return byte(i + 1)
	}
	return byte(i + 6)
}
func symbolOf(b byte) int {
	switch {
	case b >= 1 && b <= 8:
		return int(b) - 1
	case b >= 14 && int(b)-6 < len(pdfSymbols):
		return int(b) - 6
	}
	return -1
}

// pdfShow writes a text, and takes each letter from the font that has it.
func pdfShow(v, font string, size float64) string {
	var b strings.Builder
	for v != "" {
		n, symbols := 0, symbolOf(v[0]) >= 0
		var part []byte
		for ; n < len(v) && (symbolOf(v[n]) >= 0) == symbols; n++ {
			if symbols {
				part = append(part, pdfSymbols[symbolOf(v[n])].code)
			} else {
				part = append(part, v[n])
			}
		}
		from := font
		if symbols {
			from = "F3"
		}
		fmt.Fprintf(&b, "/%s %s Tf (%s) Tj ", from, pdfNumber(size), pdfEscape(string(part)))
		v = v[n:]
	}
	return b.String()
}

func pdfWidth(v string, s pdfStyle) float64 {
	n, font := 0, 0
	if s.bold {
		font = 1
	}
	for i := range len(v) {
		if v[i] >= 32 {
			n += pdfWidths[font][v[i]-32]
		} else if at := symbolOf(v[i]); at >= 0 {
			n += pdfSymbols[at].width
		}
	}
	return float64(n) * s.size / 1000
}

type pdfWord struct {
	text  string
	style pdfStyle
	// glued follows the word before it without a space.
	glued, end bool
}

type pdfLayout struct {
	err  error
	ink  pdfInk
	logo pictures.Image
}

func (l *pdfLayout) letters(v string) string {
	out, e := winAnsi(v)
	if e != nil && l.err == nil {
		l.err = e
	}
	return out
}

var inlineTags = []string{"strong", "b", "small", "span", "a", "time", "i", "em", "mark", "br"}

func (l *pdfLayout) words(n *markup, s pdfStyle, lines bool, out *[]pdfWord) {
	if n.attrs["data-paper"] == "no" {
		return
	}
	switch n.tag {
	case "":
		text := l.letters(n.text)
		if lines {
			text = strings.ReplaceAll(text, "\r", "")
		} else {
			text = strings.ReplaceAll(text, "\n", " ")
		}
		glued := text != "" && text[0] != ' ' && text[0] != '\n'
		for i, line := range strings.Split(text, "\n") {
			if i > 0 {
				*out = append(*out, pdfWord{end: true, style: s})
				glued = false
			}
			for j, w := range strings.Fields(line) {
				*out = append(*out, pdfWord{text: w, style: s, glued: glued && j == 0 && len(*out) > 0})
			}
		}
		if len(text) > 0 && (text[len(text)-1] == ' ') {
			*out = append(*out, pdfWord{style: s})
		}
		return
	case "br":
		*out = append(*out, pdfWord{end: true, style: s})
		return
	case "strong", "b":
		s.bold = true
	case "small":
		s.size, s.ink = s.size*.87, pdfGray
	case "p", "div":
		// A paragraph inside a cell stands on lines of its own.
		newLine(s, out)
		defer newLine(s, out)
	}
	for _, k := range n.kids {
		l.words(k, s, lines, out)
	}
}

// newLine ends the line, unless nothing stands on it yet.
func newLine(s pdfStyle, out *[]pdfWord) {
	for i := len(*out) - 1; i >= 0 && !(*out)[i].end; i-- {
		if (*out)[i].text != "" {
			*out = append(*out, pdfWord{end: true, style: s})
			return
		}
	}
}

// trimLines drops empty lines at both ends, which come from the source of the
// component and not from what a person wrote.
func trimLines(words []pdfWord) []pdfWord {
	empty := func(w pdfWord) bool { return w.text == "" }
	for len(words) > 0 && empty(words[0]) {
		words = words[1:]
	}
	for len(words) > 0 && empty(words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	return words
}

// text sets words in lines of the given width, one block for each line.
func (l *pdfLayout) text(words []pdfWord, s pdfStyle, x, w float64) []pdfBlock {
	words = trimLines(words)
	if len(words) == 0 {
		return nil
	}
	type run struct {
		pdfWord
		x, w float64
	}
	var out []pdfBlock
	var line []run
	at := 0.0
	flush := func() {
		size := s.size
		for _, r := range line {
			size = max(size, r.style.size)
		}
		shift := 0.0
		if s.right {
			shift = w - at
		}
		b := pdfBlock{height: size * 1.42}
		for _, r := range line {
			b.ops = append(b.ops, pdfOp{kind: 't', x: x + shift + r.x, y: size * 1.08, text: r.text, style: r.style})
		}
		out = append(out, b)
		line, at = nil, 0
	}
	space := false
	for _, word := range words {
		if word.end {
			flush()
			space = false
			continue
		}
		if word.text == "" {
			space = true
			continue
		}
		width := pdfWidth(word.text, word.style)
		gap := 0.0
		if len(line) > 0 && (space || !word.glued) {
			gap = pdfWidth(" ", word.style)
		}
		if len(line) > 0 && at+gap+width > w+.01 {
			flush()
			gap = 0
		}
		// A word wider than the line, such as a long code, is cut.
		for width > w && len(word.text) > 1 {
			n := 1
			for n < len(word.text)-1 && pdfWidth(word.text[:n+1], word.style) <= w {
				n++
			}
			head := word
			head.text = word.text[:n]
			line, at = append(line, run{head, 0, 0}), pdfWidth(head.text, word.style)
			flush()
			word.text = word.text[n:]
			width = pdfWidth(word.text, word.style)
		}
		line = append(line, run{word, at + gap, width})
		at += gap + width
		space = false
	}
	flush()
	return out
}

func pdfGap(h float64) pdfBlock { return pdfBlock{height: h, space: true} }

// join makes one block of several, below each other.
func joinBlocks(list []pdfBlock) pdfBlock {
	out := pdfBlock{}
	for _, b := range list {
		for _, op := range b.ops {
			op.y += out.height
			out.ops = append(out.ops, op)
		}
		out.height += b.height
	}
	return out
}

func (l *pdfLayout) blocks(n *markup, s pdfStyle, x, w float64) []pdfBlock {
	if n.attrs["data-paper"] == "no" || n.tag == "style" || n.tag == "script" {
		return nil
	}
	if n.attrs["data-align"] == "right" {
		s.right = true
	}
	var out []pdfBlock
	inline := func(s pdfStyle, lines bool) []pdfBlock {
		var words []pdfWord
		for _, k := range n.kids {
			l.words(k, s, lines, &words)
		}
		return l.text(words, s, x, w)
	}
	switch n.tag {
	case "img":
		if !n.has("data-logo") || l.logo == nil {
			return nil
		}
		box := l.logo.Bounds()
		wide, high := float64(box.Dx()), float64(box.Dy())
		scale := min(181/wide, 48/high, w/wide)
		wide, high = wide*scale, high*scale
		if s.right {
			x += w - wide
		}
		return []pdfBlock{{height: high + 6, ops: []pdfOp{{kind: 'i', x: x, w: wide, h: high}}}}
	case "h1":
		s.size, s.bold, s.ink = 19, true, l.ink
		return append(inline(s, false), pdfGap(3))
	case "h2":
		s.size, s.ink = 8.5, pdfGray
		out = append(inline(s, false), pdfGap(2))
	case "h3":
		s.size, s.bold = 12, true
		out = append(inline(s, false), pdfGap(5))
	case "p":
		if n.has("data-mark") {
			s.size, s.bold = s.size+1, true
		}
		return append(inline(s, true), pdfGap(4))
	case "table":
		return append(l.table(n, s, x, w), pdfGap(8))
	case "dl":
		return append(l.pairs(n, s, x, w), pdfGap(4))
	default:
		out = l.children(n, s, x, w)
	}
	if n.tag == "h2" || n.tag == "h3" {
		for i := range out {
			out[i].with = true
		}
		return out
	}
	if n.has("data-tint") && len(out) > 0 {
		inner := *n
		inner.attrs = map[string]string{}
		b := joinBlocks(l.children(&inner, s, x+12, w-24))
		for i := range b.ops {
			b.ops[i].y += 11
		}
		b.height += 18
		b.ops = append([]pdfOp{{kind: 'r', x: x, w: w, h: b.height, style: pdfStyle{ink: pdfTint}}}, b.ops...)
		out = []pdfBlock{b}
	}
	if n.has("data-rule") {
		b := joinBlocks(out)
		b.height += 14
		b.ops = append(b.ops, pdfOp{kind: 'l', x: x, y: b.height, w: w, h: 1.4, style: pdfStyle{ink: l.ink}})
		out = []pdfBlock{b}
	}
	if len(out) > 0 && (n.tag == "section" || n.tag == "header") {
		out = append(out, pdfGap(16))
	}
	if n.class("bk-keep") && len(out) > 1 {
		out = []pdfBlock{joinBlocks(out)}
	}
	return out
}

// elements lists the children that are elements, without the space between.
func (n *markup) elements() []*markup {
	var out []*markup
	for _, k := range n.kids {
		if k.tag != "" && k.attrs["data-paper"] != "no" {
			out = append(out, k)
		}
	}
	return out
}

func (l *pdfLayout) children(n *markup, s pdfStyle, x, w float64) []pdfBlock {
	if parts := n.elements(); (n.has("data-columns") || n.has("data-sign")) && len(parts) > 0 {
		gap := 26.0
		shares := make([]float64, len(parts))
		sum := 0.0
		given := strings.Fields(cmpOr(n.attrs["data-columns"], n.attrs["data-sign"]))
		for i := range shares {
			shares[i] = 1
			if i < len(given) {
				if v, e := strconv.ParseFloat(given[i], 64); e == nil && v > 0 {
					shares[i] = v
				}
			}
			sum += shares[i]
		}
		row := pdfBlock{}
		room, at := w-gap*float64(len(parts)-1), x
		for i, part := range parts {
			width := room * shares[i] / sum
			style, top := s, 0.0
			if n.has("data-sign") {
				style.size, style.ink, top = 8.5, pdfGray, 40
				row.ops = append(row.ops, pdfOp{kind: 'l', x: at, y: top - 3, w: width, h: .7, style: pdfStyle{ink: pdfRule}})
			}
			b := joinBlocks(l.blocks(part, style, at, width))
			for _, op := range b.ops {
				op.y += top
				row.ops = append(row.ops, op)
			}
			row.height = max(row.height, b.height+top)
			at += width + gap
		}
		return []pdfBlock{row}
	}
	var out []pdfBlock
	var words []pdfWord
	flush := func() {
		out = append(out, l.text(words, s, x, w)...)
		words = nil
	}
	for _, k := range n.kids {
		if k.tag == "" || slices.Contains(inlineTags, k.tag) {
			// A name above other text, such as that of a customer.
			if k.tag == "strong" && len(trimLines(words)) == 0 {
				big := s
				big.size++
				l.words(k, big, false, &words)
				continue
			}
			l.words(k, s, false, &words)
			continue
		}
		flush()
		out = append(out, l.blocks(k, s, x, w)...)
	}
	flush()
	return out
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// pairs sets a dl. Each dt and dd pair is a row.
func (l *pdfLayout) pairs(n *markup, s pdfStyle, x, w float64) []pdfBlock {
	type pair struct {
		name, value *markup
		total       bool
	}
	var rows []pair
	var collect func(*markup, bool)
	collect = func(n *markup, total bool) {
		for _, k := range n.elements() {
			switch k.tag {
			case "dt":
				rows = append(rows, pair{name: k, total: total})
			case "dd":
				if len(rows) > 0 {
					rows[len(rows)-1].value = k
				}
			case "div":
				collect(k, k.has("data-total"))
			}
		}
	}
	collect(n, false)
	if n.has("data-sums") {
		size := min(w, 236)
		x, w = x+w-size, size
	}
	var out []pdfBlock
	for _, r := range rows {
		if r.value == nil {
			continue
		}
		name, value := s, s
		name.ink, name.right, value.right = pdfGray, false, true
		top := 0.0
		if r.total {
			name.ink, name.bold, value.bold, name.size, value.size, top = s.ink, true, true, s.size+2, s.size+2, 9
		}
		var left, right []pdfWord
		l.words(r.name, name, false, &left)
		l.words(r.value, value, false, &right)
		wide := 0.0
		for _, v := range right {
			wide += pdfWidth(v.text, v.style) + pdfWidth(" ", v.style)
		}
		wide = min(max(wide, w*.35), w*.62)
		a, b := joinBlocks(l.text(left, name, x, w-wide-8)), joinBlocks(l.text(right, value, x+w-wide, wide))
		row := pdfBlock{height: max(a.height, b.height) + top + 1.5}
		for _, op := range append(a.ops, b.ops...) {
			op.y += top
			row.ops = append(row.ops, op)
		}
		if r.total {
			row.ops = append(row.ops, pdfOp{kind: 'l', x: x, y: 5, w: w, h: .7, style: pdfStyle{ink: l.ink}})
			row.height += 3
		}
		out = append(out, row)
	}
	return out
}

func (l *pdfLayout) table(n *markup, s pdfStyle, x, w float64) []pdfBlock {
	type cell struct {
		words []pdfWord
		style pdfStyle
	}
	type row struct {
		cells []cell
		head  bool
	}
	var rows []row
	var walk func(*markup, bool)
	walk = func(n *markup, head bool) {
		for _, k := range n.elements() {
			switch k.tag {
			case "thead":
				walk(k, true)
			case "tbody", "tfoot":
				walk(k, false)
			case "tr":
				r := row{head: head}
				for _, c := range k.elements() {
					style := s
					style.right = c.class("num")
					if head {
						style.size, style.ink = 8.5, pdfGray
					}
					one := cell{style: style}
					l.words(c, style, false, &one.words)
					r.cells = append(r.cells, one)
				}
				rows = append(rows, r)
			}
		}
	}
	walk(n, false)
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r.cells))
	}
	if cols == 0 {
		return nil
	}
	const gap = 10.0
	want, least, fixed := make([]float64, cols), make([]float64, cols), make([]bool, cols)
	for _, r := range rows {
		for i, c := range r.cells {
			sum := 0.0
			for _, v := range c.words {
				one := pdfWidth(v.text, v.style)
				sum += one + pdfWidth(" ", v.style)
				least[i] = max(least[i], min(one, w/3))
			}
			want[i] = max(want[i], sum)
			fixed[i] = fixed[i] || c.style.right
		}
	}
	room, total := w-gap*float64(cols-1), 0.0
	for _, v := range want {
		total += v
	}
	if total <= room {
		// The widest text column takes what is left.
		best := 0
		for i := range want {
			if !fixed[i] && (fixed[best] || want[i] > want[best]) {
				best = i
			}
		}
		want[best] += room - total
	} else {
		loose, taken := 0.0, 0.0
		for i := range want {
			if fixed[i] {
				taken += want[i]
			} else {
				loose += want[i]
			}
		}
		if spare := room - taken; loose > 0 && spare > 60 {
			for i := range want {
				if !fixed[i] {
					want[i] = spare * want[i] / loose
				}
			}
			// Give a narrow column its longest word, at the cost of the widest.
			for i := range want {
				if short := least[i] - want[i]; !fixed[i] && short > 0 {
					best := i
					for j := range want {
						if !fixed[j] && want[j]-least[j] > want[best]-least[best] {
							best = j
						}
					}
					if best != i {
						want[i], want[best] = want[i]+short, want[best]-short
					}
				}
			}
		} else {
			for i := range want {
				want[i] = room * want[i] / total
			}
		}
	}
	var out []pdfBlock
	var head *pdfBlock
	for _, r := range rows {
		b, at := pdfBlock{}, x
		top := 5.0
		if r.head {
			top = 0
		}
		for i, c := range r.cells {
			one := joinBlocks(l.text(c.words, c.style, at, want[i]))
			for _, op := range one.ops {
				op.y += top
				b.ops = append(b.ops, op)
			}
			b.height = max(b.height, one.height+top)
			at += want[i] + gap
		}
		line, ink := .5, pdfFaint
		b.height += 4
		if r.head {
			line, ink = .75, pdfRule
		}
		b.ops = append(b.ops, pdfOp{kind: 'l', x: x, y: b.height, w: w, h: line, style: pdfStyle{ink: ink}})
		if r.head {
			b.with = true
			head = &b
		} else {
			b.head = head
		}
		out = append(out, b)
	}
	return out
}

// makePDF lays markup out on pages.
func makePDF(title, paper string, src []byte, look pdfLook) ([]byte, error) {
	size, ok := pdfPapers[paper]
	if !ok {
		size = pdfPapers["A4"]
	}
	root, e := readMarkup(paperSafe(src))
	if e != nil {
		return nil, e
	}
	l := &pdfLayout{ink: inkFrom(look.Ink), logo: look.logo}
	side, top, text := pdfSide, pdfTop, 9.5
	if roll(paper) {
		side, top, text = 8.5, 14.0, 8
	}
	if size := paperSizes[look.Size]; size > 0 {
		text += size - 9.5
	}
	if wide := paperSides[look.Sides]; wide > 0 && !roll(paper) {
		side = wide * 72 / 25.4
	}
	foot := ""
	if !roll(paper) {
		foot = l.letters(look.Foot)
	}
	list := l.blocks(root, pdfStyle{size: text, ink: pdfBlack}, side, size[0]-2*side)
	if l.err != nil {
		return nil, l.err
	}
	if roll(paper) {
		// The page of a receipt is as long as the receipt, plus room to tear.
		size[1] = 2*top + pdfBottom
		for _, b := range list {
			size[1] += b.height
		}
	}
	limit := size[1] - pdfBottom
	pages := []*bytes.Buffer{new(bytes.Buffer)}
	y := top
	draw := func(b pdfBlock) {
		page := pages[len(pages)-1]
		for _, op := range b.ops {
			at := size[1] - y - op.y
			switch op.kind {
			case 't':
				font := "F1"
				if op.style.bold {
					font = "F2"
				}
				fmt.Fprintf(page, "BT %s rg %s %s Td %sET\n", inkOf(op.style.ink), pdfNumber(op.x), pdfNumber(at), pdfShow(op.text, font, op.style.size))
			case 'l':
				fmt.Fprintf(page, "%s RG %s w %s %s m %s %s l S\n", inkOf(op.style.ink), pdfNumber(op.h), pdfNumber(op.x), pdfNumber(at), pdfNumber(op.x+op.w), pdfNumber(at))
			case 'i':
				fmt.Fprintf(page, "q %s 0 0 %s %s %s cm /I1 Do Q\n", pdfNumber(op.w), pdfNumber(op.h), pdfNumber(op.x), pdfNumber(at-op.h))
			case 'r':
				fmt.Fprintf(page, "%s rg %s %s %s %s re f\n", inkOf(op.style.ink), pdfNumber(op.x), pdfNumber(at-op.h), pdfNumber(op.w), pdfNumber(op.h))
			}
		}
		y += b.height
	}
	for i := 0; i < len(list); i++ {
		b := list[i]
		if b.space && y <= top {
			continue
		}
		need := b.height
		// A heading waits for the first line of what it is about.
		for j := i; list[j].with && j+1 < len(list); {
			j++
			need += list[j].height
		}
		if y+need > limit && y > top && !b.space {
			pages = append(pages, new(bytes.Buffer))
			y = top
			if b.head != nil {
				draw(*b.head)
			}
		}
		if len(pages) > 500 {
			return nil, fmt.Errorf("this document is too long for a PDF")
		}
		draw(b)
	}
	return pdfFile(title, size, pages, !roll(paper), side, foot, look.logo)
}
func inkOf(v pdfInk) string {
	return pdfNumber(v[0]) + " " + pdfNumber(v[1]) + " " + pdfNumber(v[2])
}
func pdfNumber(v float64) string {
	return strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64)
}
func pdfEscape(v string) string {
	return strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`, "\r", " ", "\n", " ").Replace(v)
}

func deflated(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	z.Write(raw)
	e := z.Close()
	return out.Bytes(), e
}

// pdfFile writes the objects of a PDF and where each of them starts.
func pdfFile(title string, size [2]float64, pages []*bytes.Buffer, numbered bool, side float64, foot string, logo pictures.Image) ([]byte, error) {
	var b bytes.Buffer
	var starts []int
	object := func(body string) {
		starts = append(starts, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(starts), body)
	}
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 6+2*i)
	}
	picture := ""
	if logo != nil {
		picture = fmt.Sprintf("/XObject<</I1 %d 0 R>>", 7+2*len(pages))
	}
	name := "FEFF"
	for _, u := range utf16.Encode([]rune(title)) {
		name += fmt.Sprintf("%04X", u)
	}
	object("<</Type/Catalog/Pages 2 0 R/ViewerPreferences<</DisplayDocTitle true>>>>")
	object(fmt.Sprintf("<</Type/Pages/Count %d/Kids[%s]/MediaBox[0 0 %s %s]/Resources<</Font<</F1 3 0 R/F2 4 0 R/F3 %d 0 R>>%s>>>>", len(pages), strings.Join(kids, " "), pdfNumber(size[0]), pdfNumber(size[1]), 6+2*len(pages), picture))
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>")
	object("<</Type/Font/Subtype/Type1/BaseFont/Helvetica-Bold/Encoding/WinAnsiEncoding>>")
	object("<</Title<" + name + ">>>")
	for i, page := range pages {
		number := fmt.Sprintf("%d / %d", i+1, len(pages))
		s := pdfStyle{size: 8, ink: pdfGray}
		if numbered {
			fmt.Fprintf(page, "BT %s rg /F1 8 Tf %s 26 Td (%s) Tj ET\n", inkOf(s.ink), pdfNumber(size[0]-side-pdfWidth(number, s)), number)
		}
		lines, small := footLines(foot, size[0]-2*side-60)
		for n, line := range lines {
			at := 26 + 9.5*float64(len(lines)-1-n)
			if len(lines) > 2 {
				at -= 9.5 // Three lines begin lower, to stay out of the text.
			}
			fmt.Fprintf(page, "BT %s rg %s %s Td %sET\n", inkOf(s.ink), pdfNumber(side), pdfNumber(at), pdfShow(line, "F1", small))
		}
		packed, e := deflated(page.Bytes())
		if e != nil {
			return nil, e
		}
		object(fmt.Sprintf("<</Type/Page/Parent 2 0 R/Contents %d 0 R>>", 7+2*i))
		object(fmt.Sprintf("<</Length %d/Filter/FlateDecode>>\nstream\n%s\nendstream", len(packed), packed))
	}
	object("<</Type/Font/Subtype/Type1/BaseFont/Symbol>>")
	if logo != nil {
		// The colors, and how much of each dot shows.
		box := logo.Bounds()
		var dots, clear []byte
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				c := color.NRGBAModel.Convert(logo.At(x, y)).(color.NRGBA)
				dots, clear = append(dots, c.R, c.G, c.B), append(clear, c.A)
			}
		}
		for i, raw := range [][]byte{dots, clear} {
			packed, e := deflated(raw)
			if e != nil {
				return nil, e
			}
			kind := fmt.Sprintf("/ColorSpace/DeviceRGB/SMask %d 0 R", 8+2*len(pages))
			if i == 1 {
				kind = "/ColorSpace/DeviceGray"
			}
			object(fmt.Sprintf("<</Type/XObject/Subtype/Image/Width %d/Height %d/BitsPerComponent 8%s/Length %d/Filter/FlateDecode>>\nstream\n%s\nendstream", box.Dx(), box.Dy(), kind, len(packed), packed))
		}
	}
	at := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(starts)+1)
	for _, n := range starts {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<</Size %d/Root 1 0 R/Info 5 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(starts)+1, at)
	return b.Bytes(), nil
}

// footLines breaks the text at the bottom of a page into at most three lines,
// in smaller letters when it needs more.
func footLines(text string, room float64) ([]string, float64) {
	size := 8.0
	for {
		var lines []string
		for _, word := range strings.Fields(text) {
			if n := len(lines) - 1; n >= 0 && pdfWidth(lines[n]+" "+word, pdfStyle{size: size}) <= room {
				lines[n] += " " + word
			} else {
				lines = append(lines, word)
			}
		}
		wide := slices.ContainsFunc(lines, func(s string) bool { return pdfWidth(s, pdfStyle{size: size}) > room })
		if len(lines) <= 3 && !wide || size <= 2 {
			return lines, size
		}
		size -= .5
	}
}
