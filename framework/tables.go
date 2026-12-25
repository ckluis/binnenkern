package binnenkern

import (
	"fmt"
	"html/template"
	"maps"
	mathrand "math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// A table in a text is one paragraph. Its rows and columns have names, so what
// two people do to it at the same time comes together cell by cell. It is kept
// as lines of text:
//
//	head	abcd	efgh>
//	mnop	Part	Price
//	qrst	Sensor	12
//
// The first line says whether the first row is a heading ("plain" when it is
// not) and names the columns. A > after a column puts it to the right. Every
// other line is a row: its name and its cells, with a tab between them. A line
// break within a cell is U+2028. tables.js does the same in the browser.
type grid struct {
	head  bool
	cols  []string
	right map[string]bool
	rows  []string
	cells map[[2]string]string // row, column
}

const (
	mostTableRows    = 300
	mostTableColumns = 20
	cellBreak        = "\u2028"
)

var gridName = regexp.MustCompile(`^[a-z]{4}$`)

func newGrid() *grid { return &grid{right: map[string]bool{}, cells: map[[2]string]string{}} }

// readGrid reads a table as it is kept. It gives nil for any other text.
func readGrid(text string) *grid {
	lines := strings.Split(text, "\n")
	top := strings.Split(lines[0], "\t")
	if len(top) < 2 || top[0] != "head" && top[0] != "plain" {
		return nil
	}
	g := newGrid()
	g.head = top[0] == "head"
	for _, name := range top[1:] {
		name, right := strings.CutSuffix(name, ">")
		if !gridName.MatchString(name) || slices.Contains(g.cols, name) {
			return nil
		}
		g.cols = append(g.cols, name)
		if right {
			g.right[name] = true
		}
	}
	seen := map[string]bool{}
	for _, line := range lines[1:] {
		parts := strings.Split(line, "\t")
		if !gridName.MatchString(parts[0]) || seen[parts[0]] || len(parts) > len(g.cols)+1 {
			return nil
		}
		seen[parts[0]] = true
		g.rows = append(g.rows, parts[0])
		for i, cell := range parts[1:] {
			if cell != "" {
				g.cells[[2]string{parts[0], g.cols[i]}] = cell
			}
		}
	}
	if len(g.rows) == 0 {
		return nil
	}
	return g
}

func (g *grid) String() string {
	var b strings.Builder
	b.WriteString("plain")
	if g.head {
		b.Reset()
		b.WriteString("head")
	}
	for _, c := range g.cols {
		b.WriteString("\t" + c)
		if g.right[c] {
			b.WriteString(">")
		}
	}
	for _, r := range g.rows {
		b.WriteString("\n" + r)
		for _, c := range g.cols {
			b.WriteString("\t" + g.cells[[2]string{r, c}])
		}
	}
	return b.String()
}

// line gives the cells of a row.
func (g *grid) line(row string) []string {
	out := make([]string, len(g.cols))
	for i, c := range g.cols {
		out[i] = g.cells[[2]string{row, c}]
	}
	return out
}

// each gives a table with every cell changed.
func (g *grid) each(change func(string) string) *grid {
	out := *g
	out.cells = make(map[[2]string]string, len(g.cells))
	for at, text := range g.cells {
		if text = oneCell(change(text)); text != "" {
			out.cells[at] = text
		}
	}
	return &out
}

// oneCell keeps a text from breaking out of its cell.
var oneCell = strings.NewReplacer("\t", " ", "\r\n", cellBreak, "\n", cellBreak, "\r", "").Replace

func freshName(taken func(string) bool) string {
	for {
		b := make([]byte, 4)
		for i := range b {
			b[i] = byte('a' + mathrand.IntN(26))
		}
		if name := string(b); !taken(name) {
			return name
		}
	}
}

// gridOf makes a table of cells. Names of an older table stay where the row or
// column says the same, so what others do to them still fits.
func gridOf(cells [][]string, head bool, right []bool, old *grid) *grid {
	g := newGrid()
	g.head = head
	wide := 0
	for _, row := range cells {
		wide = max(wide, len(row))
	}
	if old == nil {
		old = newGrid()
	}
	var was, now [][]string
	for _, r := range old.rows {
		was = append(was, old.line(r))
	}
	for _, row := range cells {
		line := make([]string, wide)
		for i, text := range row {
			line[i] = oneCell(strings.TrimSpace(text))
		}
		now = append(now, line)
	}
	for i := range wide {
		if i < len(old.cols) && wide >= len(old.cols) {
			g.cols = append(g.cols, old.cols[i])
			continue
		}
		g.cols = append(g.cols, freshName(func(x string) bool { return slices.Contains(g.cols, x) || slices.Contains(old.cols, x) }))
	}
	if wide < len(old.cols) {
		// A column went. The headings tell which are left.
		for i := range g.cols {
			for j, c := range old.cols {
				if len(was) > 0 && was[0][j] == now[0][i] && !slices.Contains(g.cols, c) {
					g.cols[i] = c
					break
				}
			}
		}
	}
	for i, c := range g.cols {
		if i < len(right) && right[i] {
			g.right[c] = true
		}
	}
	names := make([]string, len(now))
	a, b := make([]string, len(was)), make([]string, len(now))
	for i, x := range was {
		a[i] = strings.Join(x, "\t")
	}
	for i, x := range now {
		b[i] = strings.Join(x, "\t")
	}
	// Between rows that stayed, one that changed keeps the name of the one it
	// replaces.
	i, j := 0, 0
	for _, h := range append(hunks(a, b), hunk{from: len(a), to: len(a)}) {
		for ; i < h.from && j < len(names); i, j = i+1, j+1 {
			names[j] = old.rows[i]
		}
		for n := range h.words {
			if i+n < h.to {
				names[j+n] = old.rows[i+n]
			}
		}
		i, j = h.to, j+len(h.words)
	}
	for n, name := range names {
		if name == "" {
			name = freshName(func(x string) bool { return slices.Contains(names, x) || slices.Contains(old.rows, x) })
			names[n] = name
		}
		for k, text := range now[n] {
			if text != "" {
				g.cells[[2]string{name, g.cols[k]}] = text
			}
		}
	}
	g.rows = names
	return g
}

var ruleOfTable = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)

// tableIn reads a table that a program sends: as it is kept, as Markdown, or
// with tabs between the cells.
func tableIn(text string, old *grid) (*grid, error) {
	if g := readGrid(text); g != nil {
		return g, nil
	}
	var cells [][]string
	var right []bool
	head := false
	for _, line := range strings.Split(strings.Trim(text, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.Contains(line, "\t") || !strings.Contains(line, "|") {
			cells = append(cells, strings.Split(line, "\t"))
			continue
		}
		if len(cells) == 1 && !head && ruleOfTable.MatchString(line) {
			head = true
			for _, x := range barred(line) {
				right = append(right, strings.HasSuffix(strings.TrimSpace(x), ":") && !strings.HasPrefix(strings.TrimSpace(x), ":"))
			}
			continue
		}
		cells = append(cells, barred(line))
	}
	if len(cells) == 0 {
		return nil, fmt.Errorf("a table needs a row. Send it as Markdown, with | between the cells")
	}
	return gridOf(cells, head, right, old), nil
}

// barred splits a row of Markdown at its bars.
func barred(line string) (out []string) {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			b.WriteByte('|')
			i++
		case line[i] == '|':
			out = append(out, strings.ReplaceAll(b.String(), "<br>", cellBreak))
			b.Reset()
		default:
			b.WriteByte(line[i])
		}
	}
	if rest := b.String(); strings.TrimSpace(rest) != "" {
		out = append(out, strings.ReplaceAll(rest, "<br>", cellBreak))
	}
	return out
}

// markdown writes a table as Markdown, which always has a heading.
func (g *grid) markdown() string {
	var b strings.Builder
	row := func(cells []string) {
		b.WriteString("|")
		for _, x := range cells {
			b.WriteString(" " + strings.ReplaceAll(strings.ReplaceAll(x, "|", `\|`), cellBreak, "<br>") + " |")
		}
		b.WriteString("\n")
	}
	rows := g.rows
	if g.head {
		row(g.line(rows[0]))
		rows = rows[1:]
	} else {
		row(make([]string, len(g.cols)))
	}
	b.WriteString("|")
	for _, c := range g.cols {
		if g.right[c] {
			b.WriteString(" ---: |")
		} else {
			b.WriteString(" --- |")
		}
	}
	b.WriteString("\n")
	for _, r := range rows {
		row(g.line(r))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// fits says what is wrong with the size of a table.
func (g *grid) fits(limit int) error {
	if len(g.rows) > mostTableRows || len(g.cols) > mostTableColumns {
		return fmt.Errorf("a table has up to %d rows and %d columns", mostTableRows, mostTableColumns)
	}
	if utf8.RuneCountInString(g.String()) > limit {
		return fmt.Errorf("this table is too long. Put the rest in a second one")
	}
	return nil
}

// spoken is what a paragraph says, without what only the framework needs.
func spoken(kind, text string) string {
	if kind != "table" {
		return text
	}
	g := readGrid(text)
	if g == nil {
		return ""
	}
	var out []string
	for _, r := range g.rows {
		out = append(out, strings.Join(slices.DeleteFunc(g.line(r), func(x string) bool { return x == "" }), " | "))
	}
	return strings.ReplaceAll(strings.Join(out, "\n"), cellBreak, " ")
}

// mergedAs brings together what two people made of a paragraph of some kind.
func mergedAs(kind, base, theirs, mine string) string {
	if kind != "table" || theirs == base || theirs == mine || mine == base {
		return merged(base, theirs, mine)
	}
	x, y := readGrid(theirs), readGrid(mine)
	if y == nil {
		return theirs
	}
	if x == nil {
		// Somebody wrote in the line that became a table.
		row := "zzzz"
		if slices.Contains(y.rows, row) {
			row = freshName(func(name string) bool { return slices.Contains(y.rows, name) })
		}
		y.rows = append(y.rows, row)
		y.cells[[2]string{row, y.cols[0]}] = oneCell(theirs)
		return y.String()
	}
	old := readGrid(base)
	if old == nil {
		old = newGrid()
	}
	return mergedGrid(old, x, y).String()
}

func mergedGrid(old, theirs, mine *grid) *grid {
	out := newGrid()
	out.head = theirs.head
	if theirs.head == old.head {
		out.head = mine.head
	}
	// A row or column that one of them took away stays when the other wrote in it.
	wrote := func(g *grid, name string, column bool) bool {
		across := g.cols
		if column {
			across = g.rows
		}
		for _, x := range across {
			at := [2]string{name, x}
			if column {
				at = [2]string{x, name}
			}
			if g.cells[at] != old.cells[at] && g.cells[at] != "" && (column && slices.Contains(old.rows, x) || !column && slices.Contains(old.cols, x)) {
				return true
			}
		}
		return false
	}
	names := func(o, t, m []string, column bool) []string {
		return mergedNames(o, t, m, func(name string, inTheirs bool) bool {
			if inTheirs {
				return wrote(theirs, name, column)
			}
			return wrote(mine, name, column)
		})
	}
	out.cols, out.rows = names(old.cols, theirs.cols, mine.cols, true), names(old.rows, theirs.rows, mine.rows, false)
	if len(out.cols) == 0 {
		out.cols = theirs.cols
	}
	if len(out.rows) == 0 {
		out.rows = theirs.rows
	}
	for _, c := range out.cols {
		right := theirs.right[c]
		if right == old.right[c] && slices.Contains(mine.cols, c) {
			right = mine.right[c]
		}
		if right {
			out.right[c] = true
		}
		for _, r := range out.rows {
			at := [2]string{r, c}
			has := func(g *grid) bool { return slices.Contains(g.rows, r) && slices.Contains(g.cols, c) }
			text := ""
			switch {
			case !has(theirs):
				text = mine.cells[at]
			case !has(mine):
				text = theirs.cells[at]
			default:
				text = merged(old.cells[at], theirs.cells[at], mine.cells[at])
			}
			if text != "" {
				out.cells[at] = text
			}
		}
	}
	return out
}

// mergedNames brings two orders of the same names together. Kept tells whether
// a name that only one of them still has stays.
func mergedNames(old, theirs, mine []string, kept func(name string, inTheirs bool) bool) []string {
	common := func(list, other []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(x string) bool { return !slices.Contains(other, x) })
	}
	first, second := theirs, mine
	if !slices.Equal(common(old, mine), common(mine, old)) {
		first, second = mine, theirs // it was moved here
	}
	stays := func(x string) bool {
		t, m := slices.Contains(theirs, x), slices.Contains(mine, x)
		return t && m || !slices.Contains(old, x) || kept(x, t)
	}
	var out []string
	for _, x := range first {
		if stays(x) {
			out = append(out, x)
		}
	}
	for i, x := range second {
		if slices.Contains(out, x) || !stays(x) {
			continue
		}
		at := 0
		for j := i - 1; j >= 0; j-- {
			if k := slices.Index(out, second[j]); k >= 0 {
				at = k + 1
				break
			}
		}
		out = slices.Insert(out, at, x)
	}
	return out
}

// html draws a table. Cell gives the inside of a cell.
func (g *grid) html(cell func(row, column, text string) template.HTML, change func(row, column string) string) template.HTML {
	var b strings.Builder
	b.WriteString(`<div class="bk-wide"><table class="bk-table"`)
	if g.head {
		b.WriteString(` data-head`)
	}
	b.WriteString(`><tbody>`)
	for i, r := range g.rows {
		fmt.Fprintf(&b, `<tr data-row="%s"%s>`, r, change(r, ""))
		tag, scope := "td", ""
		if i == 0 && g.head {
			tag, scope = "th", ` scope="col"`
		}
		for _, c := range g.cols {
			fmt.Fprintf(&b, `<%s%s data-col="%s"`, tag, scope, c)
			if g.right[c] {
				b.WriteString(` data-right`)
			}
			fmt.Fprintf(&b, `%s>%s</%s>`, change("", c), cell(r, c, strings.ReplaceAll(g.cells[[2]string{r, c}], cellBreak, "\n")), tag)
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table></div>`)
	return template.HTML(b.String())
}

// tableHTML draws a table for a reader.
func (a *Engine) tableHTML(text string, people []person) template.HTML {
	g := readGrid(text)
	if g == nil {
		return ""
	}
	return g.html(func(_, _, text string) template.HTML { return a.textHTML(text, people) }, func(_, _ string) string { return "" })
}

// differsTable draws a table with what went and came since an older one.
func differsTable(before, after string) template.HTML {
	old, now := readGrid(before), readGrid(after)
	if old == nil || now == nil {
		return differs(plainText(spoken("table", before)), plainText(spoken("table", after)))
	}
	keep := func(string, bool) bool { return true }
	all := *now
	all.rows, all.cols = mergedNames(old.rows, old.rows, now.rows, keep), mergedNames(old.cols, old.cols, now.cols, keep)
	mark := func(was, is bool) string {
		if !was {
			return ` data-change="new"`
		} else if !is {
			return ` data-change="gone"`
		}
		return ""
	}
	return all.html(func(r, c, _ string) template.HTML {
		at := [2]string{r, c}
		text := func(g *grid) string { return strings.ReplaceAll(plainText(g.cells[at]), cellBreak, "\n") }
		return differs(text(old), text(now))
	}, func(r, c string) string {
		if r != "" {
			return mark(slices.Contains(old.rows, r), slices.Contains(now.rows, r))
		}
		return mark(slices.Contains(old.cols, c), slices.Contains(now.cols, c))
	})
}

// tabled reads a table that somebody sends, together with the one they had
// before them, so that what others did meanwhile stays.
func tabled(text, was, now string) (string, string, error) {
	base := readGrid(was)
	if base == nil {
		if base = readGrid(now); base != nil && was != "" {
			if g, e := tableIn(was, base); e == nil {
				base = g
			}
		}
	}
	g, e := tableIn(text, base)
	if e != nil {
		return "", "", e
	}
	if base != nil {
		was = base.String()
	}
	return g.String(), was, nil
}

// forPrograms gives the tables of a text as Markdown, which a program reads and
// writes more easily than the form in which they are kept.
func forPrograms(x Row) Row {
	items, _ := x["items"].([]Row)
	for _, y := range items {
		if g := readGrid(argString(y, "text")); y["kind"] == "table" && g != nil {
			y["text"], y["html"] = g.markdown(), template.HTML("")
		}
	}
	return x
}

var signAtStart = regexp.MustCompile("^(#{1,6}\\s|[-*+>]\\s|\\d+[.)]\\s|\\||```|---)")

// markdownOf writes a text as Markdown, for taking it elsewhere.
func (a *Engine) markdownOf(title string, x Row) string {
	var b strings.Builder
	if title != "" {
		b.WriteString("# " + title + "\n")
	}
	items, _ := x["items"].([]Row)
	before, counts := "", map[int]int{}
	for _, y := range items {
		kind, text := argString(y, "kind"), argString(y, "text")
		depth, _ := y["depth"].(int)
		list := kind == "bullet" || kind == "number" || kind == "check"
		if kind != "number" {
			delete(counts, depth)
		}
		if list {
			maps.DeleteFunc(counts, func(n, _ int) bool { return n > depth })
		} else {
			clear(counts)
			if text == "" && kind != "line" {
				before = ""
				continue
			}
		}
		if b.Len() > 0 && !(list && (before == "bullet" || before == "number" || before == "check")) {
			b.WriteString("\n")
		}
		before = kind
		pad := strings.Repeat("    ", depth)
		lines := func(sign, more string) {
			b.WriteString(pad + sign + strings.ReplaceAll(text, "\n", "  \n"+pad+more) + "\n")
		}
		switch kind {
		case "h1", "h2", "h3":
			b.WriteString(strings.Repeat("#", int(kind[1]-'0')) + " " + strings.ReplaceAll(text, "\n", " ") + "\n")
		case "bullet":
			lines("- ", "  ")
		case "number":
			counts[depth]++
			sign := fmt.Sprint(counts[depth]) + ". "
			lines(sign, strings.Repeat(" ", len(sign)))
		case "check":
			if y["checked"] == true {
				lines("- [x] ", "  ")
			} else {
				lines("- [ ] ", "  ")
			}
		case "quote":
			lines("> ", "> ")
		case "code":
			fence := "```"
			for strings.Contains(text, fence) {
				fence += "`"
			}
			b.WriteString(fence + "\n" + text + "\n" + fence + "\n")
		case "line":
			b.WriteString("---\n")
		case "table":
			if g := readGrid(text); g != nil {
				b.WriteString(g.markdown() + "\n")
			}
		case "file":
			name := "A file"
			if k := a.filing(); k != nil {
				if f := a.opened(parseID(text)); f != nil && f[k.about] == x["about"] {
					name = argString(a.fileRow(k, f), "name")
				}
			}
			b.WriteString("*" + name + "*\n")
		default:
			if signAtStart.MatchString(text) {
				b.WriteString("\\")
			}
			lines("", "")
		}
	}
	return b.String()
}
