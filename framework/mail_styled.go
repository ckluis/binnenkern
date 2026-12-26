package binnenkern

import (
	"fmt"
	"html"
	"html/template"
	"io"
	"mime/quotedprintable"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	webhtml "golang.org/x/net/html"
)

// letterText is the text of an email with its formatting: lines with headings,
// lists, quotes, bold and links. HTML from outside is never passed on. It is
// read into these lines, and a page writes them anew from a few safe tags.
// Pictures, colors and everything else stay out, so an email cannot report that
// somebody opened it, and cannot look like a part of the application.
type letterText struct {
	lines []styledLine
}
type styledLine struct {
	// in lists what the line stands in, from the outside: a quote, a list with
	// dots or one with numbers.
	in []byte
	// item starts a new item of the innermost list, and gap a new paragraph.
	item, gap, rule bool
	head            int
	runs            []styledRun
}
type styledRun struct {
	text                       string
	bold, italic, struck, code bool
	href                       string
}

const (
	inQuote, inDots, inNumbers = 'q', 'u', 'o'

	mostStyledDepth = 6    // quotes and lists in each other
	mostStyledLines = 5000 // of one email
	mostStyledStack = 200  // open tags
	mostStyledText  = 1 << 20
)

var (
	boldStyle    = regexp.MustCompile(`(?i)(^|;)\s*font-weight\s*:\s*(bold|bolder|[6-9]00)\b`)
	normalStyle  = regexp.MustCompile(`(?i)(^|;)\s*font-weight\s*:\s*(normal|lighter|[1-5]00)\b`)
	italicStyle  = regexp.MustCompile(`(?i)(^|;)\s*font-style\s*:\s*italic\b`)
	struckStyle  = regexp.MustCompile(`(?i)(^|;)\s*text-decoration[a-z-]*\s*:[^;]*line-through`)
	hiddenStyle  = regexp.MustCompile(`(?i)(^|;)\s*(display\s*:\s*none|visibility\s*:\s*hidden|mso-hide\s*:\s*all)\b`)
	looksAddress = regexp.MustCompile(`(?i)^(?:https?://)?((?:[a-z0-9-]+\.)+[a-z]{2,})(?:[/:?#]\S*)?$`)
)

// blockTags start a line of their own, and voidTags have no end.
var (
	blockTags  = []string{"address", "article", "aside", "blockquote", "body", "center", "dd", "div", "dl", "dt", "fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "li", "main", "nav", "ol", "p", "pre", "section", "table", "tbody", "tfoot", "thead", "tr", "ul"}
	voidTags   = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"}
	hiddenTags = []string{"audio", "button", "canvas", "head", "iframe", "math", "noscript", "object", "script", "select", "style", "svg", "template", "textarea", "title", "video"}
)

type styledTag struct {
	name                                                string
	bold, plain, italic, struck, code, hide, raw, tight bool
	href                                                string
	in                                                  byte
	head                                                int
}

// readStyled reads HTML from anywhere.
func readStyled(page string) *letterText {
	d := &letterText{}
	var open []styledTag
	var line *styledLine
	size, gap, item, space := 0, false, false, false
	full := func() bool { return len(d.lines) >= mostStyledLines || size >= mostStyledText }
	// ends closes the line, if there is something on it.
	ends := func() {
		if line != nil {
			d.lines = append(d.lines, *line)
		}
		line, space = nil, false
	}
	write := func(text string) {
		var now styledRun
		raw := false
		for _, t := range open {
			if t.hide {
				return
			}
			now.bold = (now.bold || t.bold) && !t.plain
			now.italic, now.struck, now.code, raw = now.italic || t.italic, now.struck || t.struck, now.code || t.code, raw || t.raw
			if t.href != "" {
				now.href = t.href
			}
		}
		parts := []string{text}
		if raw {
			parts = strings.Split(text, "\n")
		}
		for i, part := range parts {
			if i > 0 {
				ends()
			}
			var b strings.Builder
			for _, r := range part {
				switch {
				case raw && (r == ' ' || r == '\t'):
					r = '\u00a0'
				case r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\f':
					space = true
					continue
				case unicode.IsControl(r) || r == utf8.RuneError || r == '\u200b' || r == '\ufeff' || r == '\u00ad' || r == '\u034f' || r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069':
					// Such letters hide something, or turn the text around.
					continue
				}
				if space && (line != nil || b.Len() > 0) {
					b.WriteByte(' ')
				}
				space = false
				b.WriteRune(r)
			}
			now.text = b.String()
			if now.text == "" || full() {
				continue
			}
			if line == nil {
				if strings.Trim(now.text, "\u00a0") == "" && !raw {
					// Programs write an empty line this way.
					gap = true
					continue
				}
				line = &styledLine{gap: gap, item: item}
				for _, t := range open {
					if t.in != 0 && len(line.in) < mostStyledDepth {
						line.in = append(line.in, t.in)
					}
					line.head = max(line.head, t.head)
				}
				gap, item = false, false
			}
			size += len(now.text)
			line.add(now)
		}
	}
	closes := func(name string, until ...string) {
		for i := len(open) - 1; i >= 0; i-- {
			if open[i].name == name {
				open = open[:i]
				return
			}
			if slices.Contains(until, open[i].name) {
				return
			}
		}
	}
	z := webhtml.NewTokenizer(strings.NewReader(page))
	for !full() {
		kind := z.Next()
		if kind == webhtml.ErrorToken {
			break
		}
		t := z.Token()
		block := slices.Contains(blockTags, t.Data)
		switch kind {
		case webhtml.TextToken:
			write(t.Data)
		case webhtml.EndTagToken:
			if block {
				ends()
				gap = gap || t.Data == "blockquote" || t.Data == "p" && !slices.ContainsFunc(open, func(t styledTag) bool { return t.tight })
			}
			if t.Data == "td" || t.Data == "th" {
				space = true
			}
			closes(t.Data, "td", "th", "table")
		case webhtml.StartTagToken, webhtml.SelfClosingTagToken:
			with := map[string]string{}
			for _, x := range t.Attr {
				if with[x.Key] == "" {
					with[x.Key] = x.Val
				}
			}
			if block {
				ends()
			}
			x := styledTag{name: t.Data, bold: boldStyle.MatchString(with["style"]), plain: normalStyle.MatchString(with["style"]), italic: italicStyle.MatchString(with["style"]), struck: struckStyle.MatchString(with["style"]), hide: hiddenStyle.MatchString(with["style"]) || slices.Contains(hiddenTags, t.Data)}
			switch t.Data {
			case "br":
				if line == nil {
					gap = true
				}
				ends()
			case "hr":
				if !slices.ContainsFunc(open, func(t styledTag) bool { return t.hide }) {
					d.lines = append(d.lines, styledLine{rule: true})
					gap = true
				}
			case "img":
				// What a picture says is worth reading, the picture itself could
				// report who looks at it.
				if text := strings.TrimSpace(with["alt"]); len(text) > 1 && !x.hide {
					write(" " + cut(text, 200) + " ")
				}
			case "p":
				closes("p", "td", "th", "table", "li", "blockquote", "div")
				// Office programs write every line as a paragraph without room.
				x.tight = strings.Contains(strings.ToLower(with["class"]), "msonormal")
				gap = gap || !x.tight
			case "h1", "h2", "h3", "h4", "h5", "h6":
				x.head, gap = min(int(t.Data[1]-'0'), 3), true
			case "b", "strong":
				x.bold = !x.plain
			case "i", "em", "cite":
				x.italic = true
			case "s", "del", "strike":
				x.struck = true
			case "code", "tt", "kbd", "samp":
				x.code = true
			case "pre":
				x.code, x.raw, gap = true, true, true
			case "a":
				closes("a")
				x.href = mailLink(with["href"])
			case "blockquote":
				x.in, gap = inQuote, true
			case "ul", "ol":
				x.in = inDots
				if t.Data == "ol" {
					x.in = inNumbers
				}
				gap = gap || !slices.ContainsFunc(open, func(t styledTag) bool { return t.in == inDots || t.in == inNumbers })
			case "li":
				closes("li", "ul", "ol")
				item = true
			case "td", "th":
				space = true
			}
			if !slices.Contains(voidTags, t.Data) && kind == webhtml.StartTagToken && len(open) < mostStyledStack {
				open = append(open, x)
			}
		}
	}
	ends()
	for len(d.lines) > 0 && d.lines[len(d.lines)-1].rule {
		d.lines = d.lines[:len(d.lines)-1]
	}
	// An item outside a list is a line like any other.
	for i := range d.lines {
		if x := &d.lines[i]; len(x.in) == 0 || x.in[len(x.in)-1] == inQuote {
			x.item = false
		}
	}
	return d
}

// add puts text at the end of a line.
func (x *styledLine) add(now styledRun) {
	if n := len(x.runs); n > 0 {
		last := &x.runs[n-1]
		text := now.text
		same := *last
		same.text = text
		if same == now {
			last.text += text
			return
		}
		// A space before a word in bold is not bold itself.
		if strings.HasPrefix(text, " ") && !last.bold && !last.italic && !last.struck && !last.code && (last.href == "" || last.href == now.href) {
			last.text += " "
			now.text = text[1:]
		}
	}
	x.runs = append(x.runs, now)
}

// mailLink gives an address that a link in an email may lead to, or nothing.
func mailLink(text string) string {
	text = strings.TrimSpace(text)
	u, e := url.Parse(text)
	if e != nil || len(text) > 4000 || strings.ContainsFunc(text, unicode.IsControl) {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		if u.Host == "" || u.User != nil {
			return ""
		}
	case "mailto", "tel":
		if u.Opaque == "" {
			return ""
		}
	default:
		return ""
	}
	return u.String()
}

// trimmed leaves out empty lines at both ends.
func (d *letterText) trimmed() *letterText {
	lines := d.lines
	for len(lines) > 0 && lines[0].text() == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1].text() == "" {
		lines = lines[:len(lines)-1]
	}
	return &letterText{lines}
}

// text is a line without its formatting.
func (x styledLine) text() string {
	var b strings.Builder
	for _, r := range x.runs {
		b.WriteString(r.text)
	}
	return strings.TrimSpace(b.String())
}

// shaped tells whether the text says more than its plain letters do.
func (d *letterText) shaped() bool {
	for _, x := range d.lines {
		if x.rule || x.head > 0 || slices.ContainsFunc(x.in, func(c byte) bool { return c != inQuote }) {
			return true
		}
		for _, r := range x.runs {
			if r.bold || r.italic || r.struck || r.code || r.href != "" && !r.shows() {
				return true
			}
		}
	}
	return false
}

// shows tells that a link has its own address as its text.
func (r styledRun) shows() bool {
	bare := func(v string) string {
		v = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v)), "/")
		for _, x := range []string{"mailto:", "tel:", "https://", "http://"} {
			v = strings.TrimPrefix(v, x)
		}
		return v
	}
	return bare(r.text) == bare(r.href)
}

// answer leaves out the earlier emails that a mail program quotes.
func (d *letterText) answer() *letterText {
	list := make([]string, len(d.lines))
	for i, x := range d.lines {
		if list[i] = x.text(); slices.Contains(x.in, inQuote) {
			list[i] = "> " + list[i]
		}
	}
	from, to := answerIn(list)
	return &letterText{d.lines[from:to]}
}

// plain writes the text for programs that show no formatting.
func (d *letterText) plain() string {
	var b strings.Builder
	var count [mostStyledDepth]int
	for i, x := range d.lines {
		if i > 0 {
			if b.WriteByte('\n'); x.gap || x.head > 0 || x.rule || d.lines[i-1].head > 0 {
				b.WriteByte('\n')
			}
		}
		for n := len(x.in); n < len(count); n++ {
			count[n] = 0
		}
		for n, c := range x.in {
			last := n == len(x.in)-1
			switch {
			case c == inQuote:
				b.WriteString("> ")
			case last && x.item && c == inDots:
				b.WriteString("- ")
			case last && x.item:
				count[n]++
				fmt.Fprintf(&b, "%d. ", count[n])
			case c == inNumbers:
				b.WriteString("   ")
			default:
				b.WriteString("  ")
			}
		}
		if x.rule {
			b.WriteString("---")
		}
		for j, r := range x.runs {
			b.WriteString(r.text)
			if r.href != "" && !r.shows() && (j == len(x.runs)-1 || x.runs[j+1].href != r.href) {
				b.WriteString(" (" + strings.TrimPrefix(r.href, "mailto:") + ")")
			}
		}
	}
	return cleanText(b.String())
}

// How a tag looks in an email, where no stylesheet can be relied on.
var letterLooks = map[string]string{
	"p": "margin:0 0 14px", "h1": "margin:22px 0 8px;font-size:22px;line-height:1.3", "h2": "margin:20px 0 8px;font-size:18px;line-height:1.3", "h3": "margin:18px 0 6px;font-size:16px;line-height:1.3",
	"ul": "margin:0 0 14px;padding-left:24px", "ol": "margin:0 0 14px;padding-left:24px", "li": "margin:0 0 4px", "blockquote": "margin:0 0 14px;padding-left:12px;border-left:3px solid #d0d4db;color:#565d6b",
	"hr": "border:0;border-top:1px solid #d0d4db;margin:18px 0", "code": "font-family:Menlo,Consolas,monospace;font-size:13px", "a": "color:#2557c7",
}

const (
	styledKept = iota
	styledShown
	styledSent
)

// html writes the text from a few tags: as it is kept, as a page shows it, or
// as it is sent.
func (d *letterText) html(use int) string {
	var b strings.Builder
	tag := func(name string) {
		b.WriteString("<" + name)
		if look := letterLooks[name]; use == styledSent && look != "" {
			b.WriteString(` style="` + look + `"`)
		}
		b.WriteByte('>')
	}
	var in []byte
	para := "" // the open paragraph or heading
	end := func() {
		if para != "" {
			b.WriteString("</" + para + ">")
		}
		para = ""
	}
	names := map[byte]string{inQuote: "blockquote", inDots: "ul", inNumbers: "ol"}
	leave := func(depth int) {
		for len(in) > depth {
			end()
			c := in[len(in)-1]
			if in = in[:len(in)-1]; c != inQuote {
				b.WriteString("</li>")
			}
			b.WriteString("</" + names[c] + ">")
		}
	}
	for _, x := range d.lines {
		same := 0
		for same < len(in) && same < len(x.in) && in[same] == x.in[same] {
			same++
		}
		fresh := len(in) != len(x.in) || same < len(in)
		if same < len(in) {
			leave(same)
		}
		for _, c := range x.in[same:] {
			end()
			if tag(names[c]); c != inQuote {
				tag("li")
			}
			in = append(in, c)
		}
		listed := len(in) > 0 && in[len(in)-1] != inQuote
		if x.item && listed && same == len(x.in) {
			end()
			b.WriteString("</li>")
			tag("li")
			fresh = true
		}
		if x.rule {
			end()
			tag("hr")
			continue
		}
		want := "p"
		if listed {
			want = ""
		}
		if x.head > 0 {
			want = fmt.Sprintf("h%d", x.head)
		}
		switch {
		case want == "" && !fresh:
			if para == "" {
				b.WriteString("<br>")
			}
			end()
		case want == para && want == "p" && !x.gap && !fresh:
			b.WriteString("<br>")
		default:
			if end(); want != "" {
				tag(want)
				para = want
			}
		}
		x.write(&b, use, tag)
	}
	leave(0)
	end()
	return b.String()
}

func (x styledLine) write(b *strings.Builder, use int, tag func(string)) {
	for j, r := range x.runs {
		var ends []string
		put := func(name string) { tag(name); ends = append(ends, "</"+name+">") }
		first := j == 0 || x.runs[j-1].href != r.href
		if r.href != "" && first {
			b.WriteString(`<a href="` + html.EscapeString(r.href) + `"`)
			switch use {
			case styledShown:
				b.WriteString(` target="_blank" rel="noopener noreferrer nofollow" title="` + html.EscapeString(r.href) + `"`)
			case styledSent:
				b.WriteString(` style="` + letterLooks["a"] + `"`)
			}
			b.WriteByte('>')
		}
		if r.bold {
			put("strong")
		}
		if r.italic {
			put("em")
		}
		if r.struck {
			put("s")
		}
		if r.code {
			put("code")
		}
		b.WriteString(html.EscapeString(r.text))
		for _, v := range slices.Backward(ends) {
			b.WriteString(v)
		}
		if r.href != "" && (j == len(x.runs)-1 || x.runs[j+1].href != r.href) {
			b.WriteString("</a>")
			if host := x.elsewhere(j); use == styledShown && host != "" {
				b.WriteString(` <small data-host>(` + html.EscapeString(host) + `)</small>`)
			}
		}
	}
}

// elsewhere gives the server a link really leads to when its text names
// another one.
func (x styledLine) elsewhere(last int) string {
	href, text := x.runs[last].href, ""
	for j := last; j >= 0 && x.runs[j].href == href; j-- {
		text = x.runs[j].text + text
	}
	said := looksAddress.FindStringSubmatch(strings.TrimSpace(text))
	u, e := url.Parse(href)
	if said == nil || e != nil || u.Host == "" {
		return ""
	}
	bare := func(v string) string { return strings.TrimPrefix(strings.ToLower(v), "www.") }
	if bare(said[1]) == bare(u.Hostname()) {
		return ""
	}
	return u.Hostname()
}

// styledIn gives the formatted text of an email as a page shows it, or nothing
// when it has none. It is read anew, whoever wrote it there.
func (a *Engine) styledIn(m *mailing, x Row) template.HTML {
	text := ""
	if m.styled != "" {
		text = argString(x, m.styled)
	}
	if text == "" {
		return ""
	}
	return template.HTML(readStyled(a.answersShown(text)).html(styledShown))
}

// keepsStyled puts the formatted text into an email that is about to be kept.
// Without room for it, the plain text says the same.
func (m *mailing) keepsStyled(in Row, d *letterText) bool {
	if m.styled == "" || d == nil || !d.shaped() {
		return true
	}
	text := d.html(styledKept)
	if limit := m.r.field(m.Emails.Styled).Limit; limit > 0 && utf8.RuneCountInString(text) > limit {
		return false
	}
	in[m.Emails.Styled] = text
	return true
}

// writeStyled writes the part of an email with the formatted text.
func writeStyled(b io.Writer, d *letterText) {
	io.WriteString(b, "Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	q := quotedprintable.NewWriter(b)
	io.WriteString(q, `<!doctype html><html><body style="margin:0;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:15px;line-height:1.5;color:#1f2328">`+d.html(styledSent)+"</body></html>\r\n")
	q.Close()
}
