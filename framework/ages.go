package binnenkern

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Ages sorts amounts by the days between a date and today. Days lists the last
// day of each step in rising order, such as 0, 30, 60 and 90. What is older
// goes in one more step. A record without the date counts in the first.
type Ages struct {
	Date string
	Days []int
	// First names the first step, such as "Not due".
	First string `json:"First,omitempty"`
}

func (a *Engine) checkAges(r *Resource, c Collection) bool {
	g := c.Ages
	if g == nil {
		return true
	}
	f := r.field(g.Date)
	if f == nil || f.protected() || f.Type != "date" || c.Weight != "" || c.Less != "" || len(g.Days) == 0 || len(g.Days) > 12 {
		return false
	}
	for i, n := range g.Days {
		if n < 0 || i > 0 && n <= g.Days[i-1] {
			return false
		}
	}
	return true
}

func (b *bucket) age(v *view, c Collection, x Row) {
	if c.Ages == nil {
		return
	}
	if b.Ages == nil {
		b.Ages = c.Ages.steps(v.a.words())
	}
	at := 0
	if days, ok := v.a.daysSince(x[c.Ages.Date]); ok {
		for at < len(c.Ages.Days) && days > c.Ages.Days[at] {
			at++
		}
	}
	b.Ages[at].add(v, Collection{Sum: c.Sum}, x)
}
func (g *Ages) steps(p *phrases) []*bucket {
	out := make([]*bucket, len(g.Days)+1)
	for i := range out {
		out[i] = &bucket{Label: g.label(p, i)}
	}
	return out
}
func (g *Ages) label(p *phrases, i int) string {
	switch {
	case i == 0 && g.First != "":
		return g.First
	case i == 0:
		return p.with("Up to {1} days", strconv.Itoa(g.Days[0]))
	case i == len(g.Days):
		return p.with("Over {1} days", strconv.Itoa(g.Days[i-1]))
	}
	return p.with("{1}–{2} days", strconv.Itoa(g.Days[i-1]+1), strconv.Itoa(g.Days[i]))
}

// finishAges rounds each step and links it to the records behind it.
func (a *Engine) finishAges(b *bucket, c Collection, unit string, args url.Values) {
	if c.Ages == nil {
		return
	}
	if b.Ages == nil {
		b.Ages = c.Ages.steps(a.words())
	}
	for i, step := range b.Ages {
		if isMoney(unit) {
			step.finalizeMoney(false, unit)
		}
		if b.Total != 0 {
			step.Share = step.Total * 100 / b.Total
		}
		link := maps.Clone(args)
		link["where"] = slices.Clone(args["where"])
		if i < len(c.Ages.Days) {
			link.Add("where", c.Ages.Date+":gte:"+a.day(-c.Ages.Days[i]))
		}
		if i > 0 {
			link.Add("where", c.Ages.Date+":lte:"+a.day(-c.Ages.Days[i-1]-1))
		}
		step.Link = a.reportLink(c.Resource, link)
	}
}

// daysSince counts from a date to today. A date ahead gives a negative number.
func (a *Engine) daysSince(date any) (int, bool) {
	then, e := time.Parse(time.DateOnly, fmt.Sprint(date))
	if e != nil {
		return 0, false
	}
	now, _ := time.Parse(time.DateOnly, a.day(0))
	return int(now.Sub(then).Hours() / 24), true
}
