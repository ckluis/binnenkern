package binnenkern

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"mime"
	"mime/quotedprintable"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The email of a report has the same numbers as its page. Mail programs show no
// SVG, so bars are cells of a table, and everything is there as text too.

// digest is a report that is ready to leave, worked out for one person.
type digest struct {
	text, html string
	files      []receivedFile
}

// mailOmitted is an email that does not have to go out after all.
type mailOmitted struct{ error }

const (
	mostMailRows  = 20
	mostMailTimes = 31
)

// The colors of charts.css on a light page.
var mailColors = []string{"#a9adba", "#257de0", "#f47230", "#00b894", "#f2a600", "#ee7fac", "#008a17", "#6a4ce2", "#ec4647"}

// isDigest tells whether an email is a report that goes out by itself.
func (a *Engine) isDigest(m *mailing, x Row) bool {
	c := a.config.OwnReports
	route, _ := splitRecord(x[m.about])
	return c != nil && c.Sends != nil && route == c.Sends.Resource
}

// fillDigest works out a report that was marked to leave. It reads like a
// person who opens the page, and does not hold up those who save.
func (a *Engine) fillDigest(l *letter) error {
	var e error
	for range 3 {
		e = steady(func() error {
			release, e := a.acquire(!a.distant())
			if e != nil {
				return e
			}
			defer release()
			m := a.mailing()
			x := m.full.state.find(m.r.Route, l.id)
			if x == nil {
				return mailOmitted{missing}
			}
			d, e := a.digestOf(m, x)
			if e != nil {
				return e
			}
			next, e := a.writeLetter(m, x, d)
			if e == nil {
				l.from, l.to, l.raw = next.from, next.to, next.raw
			}
			return e
		})
		if !errors.Is(e, conflict) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	var omitted mailOmitted
	if e == nil || errors.As(e, &omitted) {
		return e
	}
	return &mailFault{"The report could not be worked out.", true}
}

// digestOf finds out for whom an email is, and works the report out with the
// rights they have now.
func (a *Engine) digestOf(m *mailing, x Row) (*digest, error) {
	c := a.sending()
	_, id := splitRecord(x[m.about])
	y := a.state.find(c.r.Route, id)
	if y == nil || y[c.removed] == true {
		return nil, mailOmitted{fmt.Errorf("The schedule was removed")}
	}
	rule, _ := c.read(y)
	what, owner := argString(y, c.what), num(y[c.owner])
	readers := a.readers(a.pageOf(what))
	k, ok := a.byMaker(readers, owner, what)
	if !ok {
		return nil, mailOmitted{fmt.Errorf("The report was removed")}
	}
	to := argString(x, m.to)
	fits := func(who Identity) bool {
		r, ok := a.reached(who)
		return ok && r.String() == to
	}
	var reader *Engine
	for _, who := range rule.receivers(readers) {
		if fits(who) {
			reader = a.as(who)
		}
	}
	if reader == nil {
		// Whoever made it can try it out without being on the list.
		for _, who := range readers {
			if who.User == owner && fits(who) && a.as(who).sees(what, k) {
				reader = a.as(who)
				break
			}
		}
	}
	if reader == nil || !reader.sees(what, k) {
		return nil, mailOmitted{fmt.Errorf("This person may not get it any more")}
	}
	tiles := []BoardTile{}
	kind, name, _ := strings.Cut(what, "/")
	if tiles = k.Tiles; kind == "report" {
		tiles = []BoardTile{{Report: name}}
	}
	shown, _, e := reader.tilesOf(tiles, "", false)
	if e != nil {
		return nil, e
	}
	if rule.Some && !slices.ContainsFunc(shown, func(t shownTile) bool {
		if t.Card != nil {
			return t.Card["total"].(int) > 0
		}
		return t.Answer.Count > 0
	}) {
		return nil, mailOmitted{errNothing}
	}
	return reader.reportMail(k, what, shown, rule, owner), nil
}

func (a *Engine) reportMail(k keptReport, what string, tiles []shownTile, rule sendRule, owner int) *digest {
	base := ""
	if at := strings.TrimSuffix(a.main().opt.Address, "/"); at != "" {
		base = at
		if a.opt.AppPrefix != "" {
			base += "/" + a.opt.AppPrefix
		}
	}
	link := func(path string) string {
		if base == "" || path == "" {
			return ""
		}
		return base + path
	}
	kind, id, _ := strings.Cut(what, "/")
	out, w, text := &digest{}, &page{words: a.words()}, &strings.Builder{}
	w.add(`<!DOCTYPE html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta name="color-scheme" content="light dark"><style>@media(prefers-color-scheme:dark){.page{background:#17181c!important}.ink{color:#eceef3!important}.dim{color:#a2a6b3!important}.rule{border-color:#343741!important}.track{background:#17181c!important}}@media(max-width:520px){.bar{display:none!important}}</style></head>`)
	w.add(`<body class="page" style="margin:0;padding:0;background:#ffffff"><table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:24px 14px"><table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="max-width:680px;font-family:-apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:14px;line-height:1.45"><tr><td align="left">`)
	day := a.readableDay(a.day(0))
	if kind == "board" {
		w.add(`<h1 class="ink" style="margin:0;font-size:22px;line-height:1.3;color:#1a1e3a">%s</h1><p class="dim" style="margin:2px 0 8px;color:#666b7c">%s</p>`, k.Name, day)
		fmt.Fprintf(text, "%s\n%s\n", k.Name, day)
	}
	for _, t := range tiles {
		if t.Card != nil {
			a.mailCard(w, text, t, link)
			continue
		}
		x := t.Answer
		sub := x.Period
		if x.Against != "" {
			sub = a.sayWith("{1}, next to {2}", sub, x.Against)
		}
		if kind == "report" {
			sub = strings.TrimSuffix(day+" · "+sub, " · ")
		}
		w.add(`<h2 class="ink" style="margin:24px 0 0;font-size:%s;line-height:1.3;color:#1a1e3a">%s</h2>`, map[bool]string{true: "22px", false: "16px"}[kind == "report"], t.Name)
		if sub != "" {
			w.add(`<p class="dim" style="margin:1px 0 0;color:#666b7c;font-size:13px">%s</p>`, sub)
		}
		fmt.Fprintf(text, "\n%s\n", strings.Trim(t.Name+"\n"+sub, "\n"))
		x.mail(w, text, link)
		if at := link(t.Href); at != "" {
			w.add(`<p style="margin:8px 0 0;font-size:13px"><a href="%s" style="color:#257de0">%s</a></p>`, at, a.say("Open this report"))
			fmt.Fprintf(text, "%s\n", at)
		}
		if rule.File {
			var b bytes.Buffer
			x.csv(&b)
			title := cmpOr(plainName(t.Name, 60), "report")
			for n := 2; slices.ContainsFunc(out.files, func(f receivedFile) bool { return f.name == title+".csv" }); n++ {
				title = cmpOr(plainName(t.Name, 60), "report") + "-" + strconv.Itoa(n)
			}
			out.files = append(out.files, receivedFile{name: title + ".csv", raw: b.Bytes()})
		}
	}
	foot := a.sayWith("{1} sends this: {2}. The numbers count what you can see.", a.named(owner), lowerFirst(rule.words(a.words())))
	if owner == a.actor.User {
		foot = a.sayWith("You made this: {1}. The numbers count what you can see.", lowerFirst(rule.words(a.words())))
	}
	w.add(`<p class="dim rule" style="margin:28px 0 0;padding-top:12px;border-top:1px solid #e3e5ec;color:#666b7c;font-size:12px">%s`, foot)
	fmt.Fprintf(text, "\n--\n%s\n", foot)
	if at := link("/" + a.config.OwnReports.Page); at != "" {
		w.add(` <a href="%s" class="dim" style="color:#666b7c">Change or stop it</a>`, at)
		fmt.Fprintf(text, "%s: %s\n", a.say("Change or stop it"), at)
	}
	w.add(`</p></td></tr></table></td></tr></table></body></html>`)
	if at := link(address("/"+a.pageOf(what), url.Values{kind: {id}})); kind == "board" && at != "" {
		if _, ok := a.thing(what); ok {
			fmt.Fprintf(text, "%s: %s\n", a.say("Open the dashboard"), at)
		}
	}
	out.text, out.html = text.String(), w.String()
	return out
}

// mailCard writes a list or a text of a dashboard for an email.
func (a *Engine) mailCard(w *page, text *strings.Builder, t shownTile, link func(string) string) {
	if t.Name != "" {
		w.add(`<h2 class="ink" style="margin:24px 0 0;font-size:16px;line-height:1.3;color:#1a1e3a">%s</h2>`, t.Name)
		fmt.Fprintf(text, "\n%s\n", t.Name)
	}
	if t.Card["kind"] == "text" {
		said := t.Card["text"].(string)
		text.WriteString("\n" + said + "\n")
		for _, line := range strings.Split(said, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				w.add(`<p class="ink" style="margin:8px 0 0;color:#1a1e3a">%s</p>`, line)
			}
		}
		return
	}
	if t.Card["kind"] == "record" {
		a.mailRecord(w, text, t, link)
		return
	}
	rows := t.Card["rows"].([]Row)
	if len(rows) == 0 {
		w.add(`<p class="dim" style="margin:10px 0 0;color:#666b7c">Nothing to show.</p>`)
		fmt.Fprintf(text, "%s\n", a.say("Nothing to show."))
	}
	for _, x := range rows {
		number, title := x["number"].(string), x["title"].(string)
		if at := link(x["href"].(string)); at != "" {
			w.add(`<p class="rule" style="margin:0;padding:6px 0;border-bottom:1px solid #e3e5ec"><span class="dim" style="color:#666b7c;font-size:12px">%s</span> <a href="%s" style="color:#257de0">%s</a></p>`, number, at, title)
		} else {
			w.add(`<p class="rule ink" style="margin:0;padding:6px 0;border-bottom:1px solid #e3e5ec;color:#1a1e3a"><span class="dim" style="color:#666b7c;font-size:12px">%s</span> %s</p>`, number, title)
		}
		fmt.Fprintf(text, "%s %s\n", number, title)
	}
	if at := link(t.Href); at != "" && t.Card["total"].(int) > len(rows) {
		all := a.sayWith("All {1}", strconv.Itoa(t.Card["total"].(int)))
		w.add(`<p style="margin:8px 0 0;font-size:13px"><a href="%s" style="color:#257de0">%s</a></p>`, at, all)
		fmt.Fprintf(text, "%s: %s\n", all, at)
	}
}

// mailRecord writes the card of a record, with the fields that the reader sees.
func (a *Engine) mailRecord(w *page, text *strings.Builder, t shownTile, link func(string) string) {
	number, title := t.Card["number"].(string), t.Card["label"].(string)
	if at := link(t.Href); at != "" {
		w.add(`<p style="margin:6px 0 0"><span class="dim" style="color:#666b7c;font-size:12px">%s</span> <a href="%s" style="color:#257de0">%s</a></p>`, number, at, title)
	} else {
		w.add(`<p class="ink" style="margin:6px 0 0;color:#1a1e3a"><span class="dim" style="color:#666b7c;font-size:12px">%s</span> %s</p>`, number, title)
	}
	fmt.Fprintf(text, "%s %s\n", number, title)
	v, r, row := &view{a: a, cache: map[string][]Row{}}, a.resource(t.Card["on"].(string)), t.Card["row"].(Row)
	for _, name := range t.Card["fields"].([]string) {
		f := r.field(name)
		said := v.cell(*f, row)
		w.add(`<p class="rule ink" style="margin:0;padding:6px 0;border-bottom:1px solid #e3e5ec;color:#1a1e3a"><span class="dim" style="color:#666b7c;font-size:13px">%s</span> %s</p>`, f.Label, said)
		fmt.Fprintf(text, "%s: %s\n", f.Label, said)
	}
}

// mail writes a report for an email.
func (x *reportAnswer) mail(w *page, text *strings.Builder, link func(string) string) {
	cell := `<td class="ink rule" align="right" style="padding:5px 0 5px 12px;border-bottom:1px solid #e3e5ec;color:#1a1e3a;white-space:nowrap">%s</td>`
	if len(x.By) == 0 || x.Chart == "number" {
		w.add(`<table role="presentation" cellpadding="0" cellspacing="0" style="margin-top:8px">`)
		for i, m := range x.Sums {
			more := ""
			if len(x.Total.Before) > 0 {
				more = "was " + x.Total.Before[i].Text
				if x.Total.Change[i].Number != nil {
					more = x.Total.Change[i].Text + ", " + more
				}
			}
			w.add(`<tr><td style="padding:4px 0"><span class="ink" style="font-size:28px;font-weight:600;color:#1a1e3a">%s</span><br><span class="dim" style="color:#666b7c;font-size:13px">%s</span></td></tr>`, x.Total.Values[i].Text, strings.TrimSuffix(m.Label+" · "+more, " · "))
			fmt.Fprintf(text, "%s: %s\n", m.Label, strings.TrimSuffix(x.Total.Values[i].Text+", "+more, ", "))
		}
		w.add(`</table>`)
		return
	}
	if len(x.Rows) == 0 {
		w.add(`<p class="dim" style="margin:10px 0 0;color:#666b7c">Nothing to show.</p>`)
		text.WriteString("Nothing to show.\n")
		return
	}
	rows, over := x.Rows, ""
	if n := len(rows) - mostMailTimes; x.Timed && n > 0 {
		rows, over = rows[n:], w.words.with("{1} earlier ones are in the report.", strconv.Itoa(n))
	} else if n := len(rows) - mostMailRows; !x.Timed && n > 1 {
		rows, over = rows[:mostMailRows], w.words.with("{1} more are in the report.", strconv.Itoa(n))
	}
	// Bars start at nothing, so a number below it has no bar.
	parts, stack := []lane(nil), false
	if len(x.Series) > 0 {
		parts, stack = x.lanes()
	}
	high := 0.0
	for _, row := range rows {
		high = max(high, asFloat(row.Values[0].Number))
	}
	if stack {
		w.add(`<p class="dim" style="margin:8px 0 0;color:#666b7c;font-size:12px">`)
		for i, l := range parts {
			w.add(`<span style="white-space:nowrap"><span style="display:inline-block;width:9px;height:9px;background:%s">&nbsp;</span> %s</span> &nbsp; `, laneColor(l, i), l.label)
		}
		w.add(`</p>`)
	}
	w.add(`<table width="100%%" cellpadding="0" cellspacing="0" style="margin-top:8px;border-collapse:collapse;font-size:13px"><tr>`)
	head := `<th class="dim rule" align="%s" style="padding:4px 0 4px %s;border-bottom:1px solid #e3e5ec;color:#666b7c;font-weight:500;font-size:12px">%s</th>`
	w.add(head, "left", "0", x.By[0].Label)
	// A phone has no room for bars next to several numbers.
	bars := map[bool]string{true: "rule bar", false: "rule"}[len(x.Sums) > 1 || x.Against != ""]
	w.add(`<th class="%s" style="border-bottom:1px solid #e3e5ec"></th>`, bars)
	names := []string{}
	for _, m := range x.Sums {
		names = append(names, m.Label)
	}
	if x.Against != "" {
		names = append(names, "Change")
	}
	fmt.Fprintf(text, "%s: %s\n", x.By[0].Label, strings.Join(names, " · "))
	for _, m := range x.Sums {
		w.add(head, "right", "12px", m.Label)
	}
	if x.Against != "" {
		w.add(head, "right", "12px", "Change")
	}
	w.add(`</tr>`)
	for i, row := range rows {
		w.add(`<tr><td class="ink rule" style="padding:5px 12px 5px 0;border-bottom:1px solid #e3e5ec;color:#1a1e3a">`)
		if at := link(row.Href); at != "" {
			w.add(`<a href="%s" class="ink" style="color:#1a1e3a;text-decoration:none">%s</a>`, at, row.Label)
		} else {
			w.add(`%s`, row.Label)
		}
		w.add(`</td><td class="%s" width="%d%%" style="border-bottom:1px solid #e3e5ec">`, bars, map[bool]int{true: 20, false: 34}[len(names) > 3])
		if n := asFloat(row.Values[0].Number); high > 0 && n > 0 {
			w.add(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr>`)
			used := 0
			bar := func(n float64, color string) {
				if wide := int(math.Round(n * 100 / high)); wide > 0 {
					used += wide
					w.add(`<td width="%d%%" bgcolor="%s" style="height:10px;line-height:10px;font-size:1px">&nbsp;</td>`, wide, color)
				}
			}
			if stack {
				from := len(x.Rows) - len(rows)
				if !x.Timed {
					from = 0
				}
				for j, l := range parts {
					bar(asFloat(l.cells[from+i].Number), laneColor(l, j))
				}
			} else {
				bar(n, mailColors[1])
			}
			if used < 100 {
				w.add(`<td width="%d%%" style="font-size:1px">&nbsp;</td>`, 100-used)
			}
			w.add(`</tr></table>`)
		}
		w.add(`</td>`)
		var said []string
		for _, v := range row.Values {
			w.add(cell, v.Text)
			said = append(said, v.Text)
		}
		if x.Against != "" {
			change := "—"
			if len(row.Change) > 0 {
				change = row.Change[0].Text
			}
			w.add(cell, change)
			said = append(said, change)
		}
		w.add(`</tr>`)
		fmt.Fprintf(text, "%s: %s\n", row.Label, strings.Join(said, " · "))
	}
	w.add(`<tr><td class="ink" style="padding:6px 0;color:#1a1e3a;font-weight:600">Total</td><td class="%s" style="border:0"></td>`, bars)
	var said []string
	for _, v := range x.Total.Values {
		w.add(`<td class="ink" align="right" style="padding:6px 0 6px 12px;color:#1a1e3a;font-weight:600;white-space:nowrap">%s</td>`, v.Text)
		said = append(said, v.Text)
	}
	if x.Against != "" && len(x.Total.Change) > 0 {
		w.add(`<td class="ink" align="right" style="padding:6px 0 6px 12px;color:#1a1e3a;font-weight:600;white-space:nowrap">%s</td>`, x.Total.Change[0].Text)
		said = append(said, x.Total.Change[0].Text)
	}
	w.add(`</tr></table>`)
	fmt.Fprintf(text, "Total: %s\n", strings.Join(said, " · "))
	if over != "" {
		w.add(`<p class="dim" style="margin:6px 0 0;color:#666b7c;font-size:12px">%s</p>`, over)
		text.WriteString(over + "\n")
	}
}

func laneColor(l lane, i int) string {
	n, e := strconv.Atoi(strings.TrimPrefix(l.class, "bk-c"))
	if e != nil || n < 0 || n >= len(mailColors) {
		n = min(i+1, len(mailColors)-1)
	}
	return mailColors[n]
}

// write puts a report in an email, as text, as a page and with its files.
func (d *digest) write(b *bytes.Buffer, random []byte) {
	edge := "bk-" + hex.EncodeToString(random)
	if len(d.files) > 0 {
		fmt.Fprintf(b, "Content-Type: multipart/mixed; boundary=\"%s-all\"\r\n\r\n--%s-all\r\n", edge, edge)
	}
	fmt.Fprintf(b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", edge)
	for _, part := range [][2]string{{"plain", d.text}, {"html", d.html}} {
		fmt.Fprintf(b, "--%s\r\nContent-Type: text/%s; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", edge, part[0])
		q := quotedprintable.NewWriter(b)
		q.Write([]byte(strings.ReplaceAll(part[1], "\n", "\r\n")))
		q.Close()
		b.WriteString("\r\n")
	}
	fmt.Fprintf(b, "--%s--\r\n", edge)
	for _, f := range d.files {
		fmt.Fprintf(b, "\r\n--%s-all\r\nContent-Type: text/csv; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: %s\r\n\r\n", edge, mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
		coded := base64.StdEncoding.EncodeToString(f.raw)
		for len(coded) > 76 {
			b.WriteString(coded[:76] + "\r\n")
			coded = coded[76:]
		}
		b.WriteString(coded + "\r\n")
	}
	if len(d.files) > 0 {
		fmt.Fprintf(b, "--%s-all--\r\n", edge)
	}
}

// csv writes the table of a report as a file.
func (x *reportAnswer) csv(w interface{ Write([]byte) (int, error) }) {
	fmt.Fprint(w, "\ufeff")
	out := csv.NewWriter(w)
	out.UseCRLF = true
	var head []string
	if len(x.By) > 0 {
		head = append(head, sheetText(x.By[0].Label))
	}
	unit := func(m reportHead) string {
		if m.Unit != "" && m.Unit != "days" {
			return m.Label + " (" + m.Unit + ")"
		}
		return m.Label
	}
	for _, s := range x.Series {
		head = append(head, sheetText(s.Label))
	}
	for i, m := range x.Sums {
		if len(x.Series) > 0 && i == 0 {
			head = append(head, "Total")
		} else {
			head = append(head, sheetText(unit(m)))
		}
		if x.Against != "" {
			head = append(head, sheetText(unit(m)+", "+x.Against))
		}
	}
	out.Write(head)
	line := func(row reportGroup, label string) {
		var cells []string
		if len(x.By) > 0 {
			cells = append(cells, sheetText(label))
		}
		for _, cell := range row.Cells {
			cells = append(cells, plain(cell.Number))
		}
		for i := range x.Sums {
			cells = append(cells, plain(row.Values[i].Number))
			if x.Against != "" {
				was := ""
				if len(row.Before) > 0 {
					was = plain(row.Before[i].Number)
				}
				cells = append(cells, was)
			}
		}
		out.Write(cells)
	}
	for _, row := range x.Rows {
		label := row.Label
		if key, ok := row.Key.(string); ok && x.Timed {
			label = key
		}
		line(row, label)
	}
	if len(x.By) == 0 {
		line(x.Total, "")
	}
	out.Flush()
}

// startSends looks for schedules that are due.
func (a *Engine) startSends() {
	if a.config.OwnReports == nil || a.config.OwnReports.Sends == nil || a.opt.ReadAPI || a.opt.HoldSchedules {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.stopSends, a.sendsDone = cancel, make(chan struct{})
	go func() {
		defer close(a.sendsDone)
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for ctx.Err() == nil {
				var more bool
				if e := steady(func() (e error) { more, e = a.runSends(); return }); !more || e != nil {
					break
				}
			}
		}
	}()
}
