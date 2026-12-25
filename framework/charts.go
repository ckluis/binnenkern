package binnenkern

import (
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Charts are drawn on the server, so they show at once, fit any width, follow
// the colors of the reader and need no script. Sizes are in SVG, because a page
// allows no styles in its text.
// Every mark has its number in the page, and every chart has its table.

//go:embed charts.css
var chartsCSS string

var reportCharts = [][2]string{{"bar", "Bars"}, {"column", "Columns"}, {"line", "Line"}, {"share", "Shares"}, {"number", "Number"}, {"table", "Table"}}

// shape is the chart that shows the report. A choice that cannot show it, such
// as a line without days, gives way to the closest one that can.
func (p *reportAsk) shape(x *reportAnswer) string {
	switch {
	case p.chart == "table" || p.chart == "number":
		return p.chart
	case len(p.by) == 0:
		return "number"
	case x.Timed:
		if p.chart == "" && (len(x.Rows) > 31 || len(p.by) == 2 && !p.sums[0].adds()) {
			return "line"
		}
		if p.chart == "" || p.chart == "share" {
			return "column"
		}
	case p.chart == "line":
		return "column"
	case p.chart == "share" && (len(p.by) == 2 || !p.sums[0].adds() || slices.ContainsFunc(x.Rows, func(row reportGroup) bool { return asFloat(row.Values[0].Number) < 0 })):
		return "bar"
	case p.chart == "":
		return "bar"
	}
	return p.chart
}

// lane is one series of a chart, and its number for each row.
type lane struct {
	label, class string
	cells        []reportValue
}

// lanes gives the series of the chart, and whether they lie on each other.
func (x *reportAnswer) lanes() ([]lane, bool) {
	var out []lane
	if len(x.Series) > 0 {
		stack := x.Sums[0].Adds
		for i, s := range x.Series {
			l := lane{label: s.Label, class: "bk-c" + strconv.Itoa(i+1)}
			if s.Rest {
				l.class = "bk-c0"
			} else if f := x.ask.by[1].f; len(f.Enum) <= mostSeries {
				// A choice keeps its color when a filter leaves others out.
				if n := slices.Index(f.Enum, s.key); n >= 0 {
					l.class = "bk-c" + strconv.Itoa(n+1)
				}
			}
			for _, row := range x.Rows {
				l.cells = append(l.cells, row.Cells[i])
				stack = stack && asFloat(row.Cells[i].Number) >= 0
			}
			out = append(out, l)
		}
		return out, stack
	}
	// Numbers of another kind would need an axis of their own. They are in the
	// table.
	for i, m := range x.Sums {
		if m.Unit != x.Sums[0].Unit || (m.Key == "count") != (x.Sums[0].Key == "count") || len(out) == 3 {
			continue
		}
		l := lane{label: m.Label, class: "bk-c" + strconv.Itoa(len(out)+1)}
		for _, row := range x.Rows {
			l.cells = append(l.cells, row.Values[i])
		}
		out = append(out, l)
		if x.Against != "" {
			was := lane{label: x.Against, class: "bk-was"}
			for _, row := range x.Rows {
				cell := reportValue{Text: "—"}
				if len(row.Before) > 0 {
					cell = row.Before[i]
				}
				was.cells = append(was.cells, cell)
			}
			return []lane{was, l}, false
		}
	}
	return out, false
}

// compact is a number for an axis, such as 1.2M.
func (a *Engine) compact(unit string, n float64) string {
	size, letter := math.Abs(n), ""
	for _, s := range []struct {
		from float64
		as   string
	}{{1e12, "T"}, {1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if size >= s.from {
			n, letter = n/s.from, s.as
			break
		}
	}
	text := a.readable(strconv.FormatFloat(tidy(math.Round(n*100)/100), 'f', -1, 64)) + letter
	if isMoney(unit) {
		sign := signs[unit]
		if sign == "" {
			sign = unit + "\u00a0"
		}
		if minus, ok := strings.CutPrefix(text, "-"); ok {
			return "-" + sign + minus
		}
		return sign + text
	}
	if unit == "%" {
		return text + "%"
	}
	return text
}

// ticks are round numbers from below the lowest to above the highest value.
func ticks(low, high float64, whole bool) []float64 {
	low, high = min(low, 0), max(high, 0)
	if low == high {
		high = 1
	}
	rough := (high - low) / 4
	size := math.Pow(10, math.Floor(math.Log10(rough)))
	step := 10 * size
	for _, n := range []float64{1, 2, 2.5, 5} {
		if n*size >= rough*0.999 {
			step = n * size
			break
		}
	}
	if whole {
		step = max(1, math.Ceil(step))
	}
	var out []float64
	for n := math.Floor(low/step+1e-9) * step; ; n += step {
		if out = append(out, tidy(n)); n >= high-step*1e-9 {
			return out
		}
	}
}

func styled(n float64) string { return strconv.FormatFloat(math.Round(n*1000)/1000, 'f', -1, 64) + "%" }

// page builds the text of a chart. What people wrote is always escaped.
type page struct {
	strings.Builder
	words *phrases
}

func (w *page) add(format string, args ...any) {
	for i, x := range args {
		if s, ok := x.(string); ok {
			args[i] = template.HTMLEscapeString(s)
		}
	}
	fmt.Fprintf(w, format, args...)
}

// Draw gives the chart. Most is how many groups fit where it stands.
func (x *reportAnswer) Draw(most int) template.HTML {
	w := &page{words: x.ask.a.words()}
	switch x.Chart {
	case "number":
		x.drawNumber(w)
	case "table":
		return ""
	default:
		if len(x.Rows) == 0 || !x.known() {
			w.add(`<p class="bk-none">%s</p>`, x.ask.a.say("Nothing to show for these choices."))
			break
		}
		shown := *x
		if left := len(x.Rows) - most; most > 0 && left > 1 && !x.Timed {
			shown.Rows = slices.Clone(x.Rows[:most])
		}
		w.add(`<div class="bk-chart" role="group" aria-label="%s">`, x.Title)
		switch x.Chart {
		case "column", "line":
			shown.drawColumns(w)
		case "share":
			x.drawShare(w, most)
		default:
			shown.drawBars(w)
		}
		if left := len(x.Rows) - len(shown.Rows); left > 0 && x.Chart != "share" {
			w.add(`<p class="bk-more">%s</p>`, fmt.Sprintf("%d more in the table", left))
		}
		if x.Over > 0 {
			w.add(`<p class="bk-more">%s</p>`, fmt.Sprintf("%d smaller series are left out", x.Over))
		}
		w.add(`</div>`)
	}
	return template.HTML(w.String())
}

// known tells whether the chart has a number at all. How long work took is
// empty until some of it is finished.
func (x *reportAnswer) known() bool {
	lanes, _ := x.lanes()
	return slices.ContainsFunc(lanes, func(l lane) bool {
		return slices.ContainsFunc(l.cells, func(v reportValue) bool { return v.Number != nil })
	})
}

func (x *reportAnswer) legend(w *page, lanes []lane) {
	if len(lanes) < 2 {
		return
	}
	w.add(`<ul class="bk-legend">`)
	for _, l := range lanes {
		w.add(`<li><i class="%s"></i>%s</li>`, l.class, l.label)
	}
	w.add(`</ul>`)
}

func (x *reportAnswer) drawNumber(w *page) {
	w.add(`<div class="bk-figures">`)
	for i, m := range x.Sums {
		w.add(`<div class="bk-figure"><b>%s</b>`, x.Total.Values[i].Text)
		if len(x.Sums) > 1 || x.ask.chart != "" || len(x.By) == 0 {
			unit := ""
			if m.Unit == "days" && !strings.Contains(m.Label, "days") {
				unit = " in days"
			}
			w.add(`<span>%s</span>`, m.Label+unit)
		}
		if len(x.Total.Before) > 0 {
			way := "bk-same"
			if n := asFloat(x.Total.Change[i].Number); n > 0 {
				way = "bk-up"
			} else if n < 0 {
				way = "bk-down"
			}
			if x.Total.Change[i].Number == nil {
				w.add(`<small>%s</small>`, x.ask.a.sayWith("was {1}", x.Total.Before[i].Text))
			} else {
				w.add(`<small><em class="%s">%s</em> %s</small>`, way, x.Total.Change[i].Text, x.ask.a.sayWith("was {1}", x.Total.Before[i].Text))
			}
		}
		w.add(`</div>`)
	}
	w.add(`</div>`)
}

// open starts a mark, which leads to its records when the reader may open them.
func (w *page) open(class, href, said string) string {
	if href == "" {
		w.add(`<span class="%s" tabindex="0" role="img" aria-label="%s">`, class, said)
		return "</span>"
	}
	w.add(`<a class="%s" href="%s" aria-label="%s">`, class, href, said)
	return "</a>"
}

// said is what a screen reader tells about a mark: its name and its numbers.
func (x *reportAnswer) said(i int, lanes []lane, stack bool) string {
	row := x.Rows[i]
	parts := []string{}
	for _, l := range lanes {
		label := x.Sums[0].Label
		if len(lanes) > 1 {
			label = l.label
		}
		parts = append(parts, label+" "+l.cells[i].Text)
	}
	if stack && len(lanes) > 1 {
		parts = append(parts, x.ask.a.say("Total")+" "+row.Values[0].Text)
	}
	if x.Against != "" && len(row.Change) > 0 && row.Change[0].Number != nil {
		parts = append(parts, x.ask.a.say("Change")+" "+row.Change[0].Text)
	}
	return row.Label + ": " + strings.Join(parts, ", ")
}

// tip shows the same on a pointer and with the keyboard.
func (x *reportAnswer) tip(w *page, i int, lanes []lane, stack bool) {
	row := x.Rows[i]
	w.add(`<span class="bk-tip" aria-hidden="true"><strong>%s</strong>`, row.Label)
	for _, l := range lanes {
		if len(lanes) > 1 {
			w.add(`<span><i class="%s"></i>%s <b>%s</b></span>`, l.class, l.label, l.cells[i].Text)
		} else {
			w.add(`<span>%s <b>%s</b></span>`, x.Sums[0].Label, l.cells[i].Text)
		}
	}
	if stack && len(lanes) > 1 {
		w.add(`<span>%s <b>%s</b></span>`, x.ask.a.say("Total"), row.Values[0].Text)
	}
	if x.Against != "" && len(row.Change) > 0 && row.Change[0].Number != nil {
		w.add(`<span>Change <b>%s</b></span>`, row.Change[0].Text)
	}
	w.add(`</span>`)
}

func (x *reportAnswer) extent(lanes []lane, stack bool) (low, high float64) {
	for i := range x.Rows {
		sum := 0.0
		for _, l := range lanes {
			n := asFloat(l.cells[i].Number)
			sum += n
			if !stack {
				low, high = min(low, n), max(high, n)
			}
		}
		if stack {
			high = max(high, sum)
		}
	}
	return low, high
}

// drawColumns draws columns or lines over groups that stand side by side.
func (x *reportAnswer) drawColumns(w *page) {
	lanes, stack := x.lanes()
	line := x.Chart == "line"
	stack = stack && !line
	low, high := x.extent(lanes, stack)
	marks := ticks(low, high, x.Sums[0].Key == "count")
	low, high = marks[0], marks[len(marks)-1]
	at := func(n float64) float64 { return (n - low) * 100 / (high - low) }
	x.legend(w, lanes)
	widest := ""
	for _, n := range marks {
		if text := x.ask.a.compact(x.Sums[0].Unit, n); len(text) > len(widest) {
			widest = text
		}
	}
	w.add(`<div class="bk-plot"><div class="bk-scale" aria-hidden="true"><span>%s</span><svg>`, widest)
	for _, n := range marks {
		w.add(`<text x="100%%" y="%s">%s</text>`, styled(100-at(n)), x.ask.a.compact(x.Sums[0].Unit, n))
	}
	w.add(`</svg></div><div class="bk-field"><svg class="bk-grid" aria-hidden="true">`)
	for _, n := range marks {
		w.add(`<line x2="100%%" y1="%s" y2="%s"%s/>`, styled(100-at(n)), styled(100-at(n)), template.HTML(map[bool]string{true: ` class="bk-zero"`}[n == 0]))
	}
	w.add(`</svg>`)
	count := len(x.Rows)
	if line {
		w.add(`<svg class="bk-trend" viewBox="0 0 1000 1000" preserveAspectRatio="none" aria-hidden="true">`)
		for _, l := range lanes {
			path, pen := "", "M"
			for i := range x.Rows {
				n, ok := l.cells[i].Number.(float64)
				if !ok {
					// A line stops where there is nothing to show.
					pen = "M"
					continue
				}
				path += fmt.Sprintf("%s%.1f %.1f", pen, (float64(i)+.5)*1000/float64(count), 1000-10*at(n))
				pen = "L"
			}
			w.add(`<path class="%s" d="%s"/>`, l.class, path)
		}
		w.add(`</svg>`)
	}
	w.add(`<div class="bk-slots">`)
	every := (count + 7) / 8
	for i, row := range x.Rows {
		class := "bk-slot"
		if i*2 >= count {
			class += " bk-late"
		}
		end := w.open(class, row.Href, x.said(i, lanes, stack))
		switch {
		case line:
			w.add(`<svg class="bk-dots" aria-hidden="true">`)
			for _, l := range lanes {
				if n, ok := l.cells[i].Number.(float64); ok {
					w.add(`<circle class="%s" cx="50%%" cy="%s" r="4"/>`, l.class, styled(100-at(n)))
				}
			}
			w.add(`</svg>`)
		case stack:
			w.add(`<svg class="bk-pile" aria-hidden="true">`)
			from := 0.0
			for _, l := range lanes {
				if n := asFloat(l.cells[i].Number); n > 0 {
					w.add(`<rect class="%s" width="100%%" y="%s" height="%s"/>`, l.class, styled(100-at(from+n)), styled(at(from+n)-at(from)))
					from += n
				}
			}
			w.add(`</svg>`)
		default:
			for _, l := range lanes {
				n := asFloat(l.cells[i].Number)
				below := ""
				if n < 0 {
					below = " bk-below"
				}
				w.add(`<svg class="bk-pile" aria-hidden="true"><rect class="%s" width="100%%" y="%s" height="%s"/></svg>`, l.class+below, styled(100-at(max(n, 0))), styled(at(max(n, 0))-at(min(n, 0))))
			}
		}
		x.tip(w, i, lanes, stack)
		w.WriteString(end)
	}
	w.add(`</div></div><div class="bk-ticks%s" aria-hidden="true">`, template.HTML(map[bool]string{true: " bk-named"}[!x.Timed]))
	for i, row := range x.Rows {
		text := ""
		if !x.Timed || i%every == 0 {
			text = row.Short
			if x.Timed && i > 0 && every > 1 && x.ask.by[0].Step == "month" {
				// The month that has the year in it may be between two others.
				if text = row.Label; len(text) > 3 && row.key != noGroup {
					text = text[:3] + " " + row.key[:4]
				}
			}
		}
		w.add(`<span>%s</span>`, text)
	}
	w.add(`</div></div>`)
}

// drawBars draws one bar below the other, so long names fit.
func (x *reportAnswer) drawBars(w *page) {
	lanes, stack := x.lanes()
	low, high := x.extent(lanes, stack)
	if low == high {
		high = 1
	}
	wide := func(n float64) float64 { return n * 100 / (high - low) }
	x.legend(w, lanes)
	w.add(`<div class="bk-bars">`)
	for i, row := range x.Rows {
		end := w.open("bk-bar", row.Href, x.said(i, lanes, stack))
		w.add(`<span class="bk-name">%s</span><span class="bk-track">`, row.Label)
		if stack {
			w.add(`<svg class="bk-pile" aria-hidden="true">`)
			from := 0.0
			for _, l := range lanes {
				if n := asFloat(l.cells[i].Number); n > 0 {
					w.add(`<rect class="%s" height="100%%" x="%s" width="%s"/>`, l.class, styled(wide(from)), styled(wide(n)))
					from += n
				}
			}
			w.add(`</svg>`)
		} else {
			for _, l := range lanes {
				n := asFloat(l.cells[i].Number)
				below := ""
				if n < 0 {
					below = " bk-below"
				}
				w.add(`<svg class="bk-pile" aria-hidden="true"><rect class="%s" height="100%%" x="%s" width="%s"/></svg>`, l.class+below, styled(wide(min(n, 0)-low)), styled(wide(math.Abs(n))))
			}
		}
		value := row.Values[0].Text
		if !stack && len(x.Series) == 0 && x.Against == "" {
			// Every bar that lies in the row has its number behind it.
			for _, l := range lanes[1:] {
				value += " · " + l.cells[i].Text
			}
		}
		w.add(`</span><span class="bk-value">%s</span>`, value)
		if len(lanes) > 1 {
			x.tip(w, i, lanes, stack)
		}
		w.WriteString(end)
	}
	w.add(`</div>`)
}

// drawShare shows the parts of a whole on one bar.
func (x *reportAnswer) drawShare(w *page, most int) {
	all := asFloat(x.Total.Values[0].Number)
	if all <= 0 {
		w.add(`<p class="bk-none">%s</p>`, x.ask.a.say("Nothing to show for these choices."))
		return
	}
	rows, limit := x.Rows, mostSeries
	if most > 0 {
		limit = min(most, mostSeries)
	}
	if len(rows) > limit {
		left := reportGroup{Label: x.ask.a.sayWith("Other ({1})", x.ask.a.whole(float64(len(rows)-limit+1))), Rest: true}
		n := 0.0
		for _, row := range rows[limit-1:] {
			n += asFloat(row.Values[0].Number)
		}
		left.Values = []reportValue{x.ask.value(x.ask.sums[0], tidy(n))}
		rows = append(slices.Clone(rows[:limit-1]), left)
	}
	class := func(i int, row reportGroup) string {
		if row.Rest {
			return "bk-c0"
		}
		return "bk-c" + strconv.Itoa(i+1)
	}
	w.add(`<svg class="bk-whole" aria-hidden="true">`)
	from := 0.0
	for i, row := range rows {
		if n := asFloat(row.Values[0].Number) * 100 / all; n > 0 {
			w.add(`<rect class="%s" height="100%%" x="%s" width="%s"><title>%s</title></rect>`, class(i, row), styled(from), styled(n), row.Label+" "+row.Values[0].Text)
			from += n
		}
	}
	w.add(`</svg><div class="bk-parts">`)
	for i, row := range rows {
		part := x.ask.a.reportText("%", asFloat(row.Values[0].Number)*100/all, false)
		end := w.open("bk-part", row.Href, row.Label+": "+row.Values[0].Text+", "+part)
		w.add(`<i class="%s"></i><span>%s</span><b>%s</b><em>%s</em>`, class(i, row), row.Label, row.Values[0].Text, part)
		w.WriteString(end)
	}
	w.add(`</div>`)
}

// Shares gives each row its part of the total, when the numbers add up.
func (x *reportAnswer) Shares() []string {
	all := asFloat(x.Total.Values[0].Number)
	if !x.Sums[0].Adds || len(x.Sums) > 1 || len(x.Series) > 0 || x.Against != "" || all <= 0 {
		return nil
	}
	var out []string
	for _, row := range x.Rows {
		out = append(out, x.ask.a.reportText("%", asFloat(row.Values[0].Number)*100/all, false))
	}
	return out
}
