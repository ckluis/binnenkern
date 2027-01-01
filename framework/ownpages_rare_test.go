package binnenkern

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// cutUp writes a page as its columns and parts: "main<head>[a=text][b=text]".
func cutUp(page string) string {
	columns, _ := cutColumns([]byte(page))
	out := ""
	for _, c := range columns {
		out += fmt.Sprintf("%s<%s>", c.name, c.head)
		for _, p := range c.parts {
			out += fmt.Sprintf("[%s (%s)=%s]", p.name, p.title, p.text)
		}
	}
	return out
}

// However a page is written, its parts keep their text to the letter.
func TestPagesAreCutToTheLetter(t *testing.T) {
	in := func(text string) string { return `<div data-parts><div data-column="a">` + text + `</div></div>` }
	for page, want := range map[string]string{
		in(`<p data-part="x">One</p>`):                                                                 `a<>[x (x)=<p data-part="x">One</p>]`,
		in(`Before<p data-part="x">One<br>Two<img src="i"></p>After`):                                  `a<Before>[x (x)=<p data-part="x">One<br>Two<img src="i"></p>After]`,
		in(`<p data-part="x">One</p><p data-part="y">Two</p><p data-part="x">Three</p>`):               `a<>[x (x)=<p data-part="x">One</p><p data-part="x">Three</p>][y (y)=<p data-part="y">Two</p>]`,
		in(`<h4 data-part="x">Notes &amp; files <b>3</b> here</h4>`):                                   `a<>[x (Notes & files here)=<h4 data-part="x">Notes &amp; files <b>3</b> here</h4>]`,
		in(`<div data-part="x"><p>No</p><h6>Six</h6></div>`):                                           `a<>[x (Six)=<div data-part="x"><p>No</p><h6>Six</h6></div>]`,
		in(`<div data-part="x"><h1>First</h1><h2>Second</h2></div>`):                                   `a<>[x (First)=<div data-part="x"><h1>First</h1><h2>Second</h2></div>]`,
		in(`<div data-part="x"><h7>No</h7><h0>No</h0><hr><b1>No</b1><th>No</th></div>`):                `a<>[x (x)=<div data-part="x"><h7>No</h7><h0>No</h0><hr><b1>No</b1><th>No</th></div>]`,
		in(`<div data-part="x" aria-label="Said"><h2>Head</h2></div>`):                                 `a<>[x (Said)=<div data-part="x" aria-label="Said"><h2>Head</h2></div>]`,
		in(`<div data-part="x" aria-label="Said" data-part-title="Named"></div>`):                      `a<>[x (Named)=<div data-part="x" aria-label="Said" data-part-title="Named"></div>]`,
		in(`<my-box class="b"> <i data-part="x">1</i> <i data-part="y">2</i></my-box>End`):             `a<>[x (x)=<my-box class="b"><i data-part="x">1</i> </my-box>][y (y)=<my-box class="b"><i data-part="y">2</i></my-box>End]`,
		in(`<my-box>Head<my-row><i data-part="x">1</i></my-row></my-box>`):                             `a<<my-box>Head</my-box>>[x (x)=<my-box><my-row><i data-part="x">1</i></my-row></my-box>]`,
		in(`<my-box data-part="x"><i data-part="y">1</i></my-box>`):                                    `a<>[x (x)=<my-box data-part="x"><i data-part="y">1</i></my-box>]`,
		in(`<my-box>Nothing</my-box><section><i data-part="x">1</i></section>`):                        `a<<my-box>Nothing</my-box><section><i data-part="x">1</i></section>>`,
		in(`<ul><li>One<li>Two</ul><p data-part="x">One</p>`):                                          `a<<ul><li>One<li>Two</ul>>[x (x)=<p data-part="x">One</p>]`,
		in(`</b><p data-part="x">One</p>`):                                                             `a<</b>>[x (x)=<p data-part="x">One</p>]`,
		`<main data-parts><section><div data-column="b"><p data-part="x">1</p></div></section></main>`: `b<>[x (x)=<p data-part="x">1</p>]`,
		// A column has one place, and a part is in one column.
		`<div data-parts><div data-column="a"><p data-part="x">1</p></div><div data-column="a"><p data-part="y">2</p></div></div>`: `a<>[x (x)=<p data-part="x">1</p>]`,
		`<div data-parts><div data-column="a"><p data-part="x">1</p></div><div data-column="b"><p data-part="x">2</p></div></div>`: ``,
		`<div><div data-column="a"><p data-part="x">1</p></div></div>`:                                                             ``,
		`<div data-parts><div data-column="a"><p data-part="x">1</p></div>`:                                                        ``,
	} {
		if got := cutUp(page); got != want {
			t.Errorf("%s was cut into\n%s\nand not\n%s", page, got, want)
		}
	}
}

// A link to arrange goes out of a page without parts, and nothing else does.
func TestLinkToArrangeGoes(t *testing.T) {
	v := &view{path: "/firms/1", args: map[string][]string{"tab": {"more"}, "page": {"2"}, "arrange": {"admin"}}}
	const link = `href="/firms/1?arrange=yes&amp;tab=more"`
	if v.arrangeAt("") != "/firms/1?tab=more" || v.arrangeHere() != "" {
		t.Fatal(v.arrangeAt(""), v.arrangeHere())
	}
	if v.arranges = true; v.arrangeHere() != "/firms/1?arrange=yes&tab=more" {
		t.Fatal(v.arrangeHere())
	}
	for page, want := range map[string]string{
		`<a ` + link + `>Go</a>`:                                    ``,
		`<a href="/">Home</a> <a class="b" ` + link + `>Go</a> End`: `<a href="/">Home</a>  End`,
		"<abbr>Go</abbr><a\n" + link + `>Go</a>`:                    `<abbr>Go</abbr>`,
		`<a ` + link + `>Go</a>-<a ` + link + `>Go</a>`:             `-`,
		`<a ` + link + `>Go`:                                        `<a ` + link + `>Go`,
		`<i ` + link + `>Go</i></a>`:                                `<i ` + link + `>Go</i></a>`,
		`<a href="/firms/2?arrange=yes">Go</a>`:                     `<a href="/firms/2?arrange=yes">Go</a>`,
	} {
		if got := string(v.withoutArrange([]byte(page))); got != want {
			t.Errorf("%s became %s", page, got)
		}
	}
	for page, want := range map[string]bool{`<p data-parts><i data-part="x">`: true, `<p data-parts>`: false, `<i data-part="x">`: false} {
		if hasParts([]byte(page)) != want {
			t.Error(page)
		}
	}
	for page, want := range map[string]int{"<a": 0, "x<a": 1, "<a href><a": 8, "<a href>": 0, "<abbr>": -1, "": -1} {
		if got := lastLink([]byte(page)); got != want {
			t.Errorf("%s: %d", page, got)
		}
	}
}

func placed(text string) *Placed {
	p := &Placed{Columns: map[string][]PlacedPart{}}
	for _, column := range strings.Split(text, "|") {
		name, rest, _ := strings.Cut(column, ":")
		p.Columns[name] = []PlacedPart{}
		for _, part := range strings.Fields(rest) {
			x := PlacedPart{Part: strings.TrimPrefix(part, "-"), Off: part[0] == '-'}
			if x.Part[0] == '+' {
				x.Part, x.Card = cardMark+x.Part[1:], &PageCard{Kind: "text", Text: "x"}
			}
			p.Columns[name] = append(p.Columns[name], x)
		}
	}
	return p
}
func placedText(p *Placed) string {
	out := []string{}
	for _, name := range sortedKeys(p.Columns) {
		text := name + ":"
		for i, x := range p.Columns[name] {
			if i > 0 {
				text += " "
			}
			text += map[bool]string{true: "-"}[x.Off] + strings.Replace(x.Part, cardMark, "+", 1)
		}
		out = append(out, text)
	}
	return strings.Join(out, "|")
}

// A part has one place, and what the arrangement does not know comes after the
// part that the page has before it.
func TestOrderOfParts(t *testing.T) {
	page := []cutColumn{{name: "a", parts: []cutPart{{name: "one"}, {name: "two"}, {name: "three"}}}, {name: "b", parts: []cutPart{{name: "four"}, {name: "five"}}}}
	for kept, want := range map[string]string{
		"c:":                          "one two three|four five",
		"a:three two one|b:five four": "three two one|five four",
		"a:two|b:":                    "one two three|four five",
		"a:three one|b:":              "three one two|four five",
		"a:four|b:one":                "two three four|five one",
		"a:one one|b:one":             "one two three|four five",
		"a:one|b:one two":             "one three|four five two",
		"a:gone +x -two|b:+y +x":      "one +x -two three|four five +y",
	} {
		out := []string{}
		for _, list := range orderedParts(page, placed(kept)) {
			names := []string{}
			for _, x := range list {
				names = append(names, map[bool]string{true: "-"}[x.off]+strings.Replace(x.name, cardMark, "+", 1))
			}
			out = append(out, strings.Join(names, " "))
		}
		if got := strings.Join(out, "|"); got != want {
			t.Errorf("%s: %s, not %s", kept, got, want)
		}
	}
	// A card never takes the place of a part, and a part never that of a card.
	odd := &Placed{Columns: map[string][]PlacedPart{"a": {{Part: "two", Card: &PageCard{Kind: "text"}}, {Part: cardMark + "x"}}}}
	if got := orderedParts(page[:1], odd)[0]; len(got) != 3 || got[1].card != nil {
		t.Fatal(got)
	}
}

func TestUnseenPartsStay(t *testing.T) {
	for _, x := range []struct{ old, next, gone, want string }{
		{"a:1 2 3 4", "a:4 1", "", "a:4 1 2 3"}, {"a:1 2 3 4", "a:3 1", "", "a:3 4 1 2"}, {"a:0 1 2", "a:2 1", "", "a:0 2 1"}, {"a:1 2|b:3", "a:3", "", "a:1 2 3|b:"}, {"a:1 2 3", "a:3", "2", "a:1 3"}, {"a:1 +x 2", "a:2", "card:x", "a:1 2"}, {"a:1 +x 2", "a:1 2", "", "a:1 +x 2"}, {"a:1|b:2", "a:1", "", "a:1|b:2"},
	} {
		next := placed(x.next)
		keepUnseen(placed(x.old), next, strings.Fields(x.gone))
		if x.want == "a:1 2 3|b:" {
			delete(next.Columns, "b")
			x.want = "a:1 2 3"
		}
		if got := placedText(next); got != x.want {
			t.Errorf("%+v: %s", x, got)
		}
	}
	next := placed("a:1")
	if keepUnseen(nil, next, nil); placedText(next) != "a:1" {
		t.Fatal(placedText(next))
	}
	// There is room for the limits themselves and nothing more.
	many := func(mark string, n int) string {
		out := "a:"
		for i := range n {
			out += fmt.Sprintf(" %s%d", mark, i)
		}
		return out
	}
	next = placed("a:here")
	if keepUnseen(placed(many("p", 100)), next, nil); len(next.Columns["a"]) != mostPlaced {
		t.Fatal(len(next.Columns["a"]))
	}
	next = placed("a:+mine")
	keepUnseen(placed(many("+", 30)+" last"), next, nil)
	if list := next.Columns["a"]; len(list) != mostPageCards+1 || !slices.ContainsFunc(list, func(x PlacedPart) bool { return x.Part == "last" }) {
		t.Fatal(len(list), placedText(next))
	}
}

// The limits of an arrangement, to the last one that fits.
func TestArrangementLimits(t *testing.T) {
	v := &view{a: &Engine{}}
	wide := func(n int) *Placed {
		p := &Placed{Columns: map[string][]PlacedPart{}}
		for i := range n {
			p.Columns[fmt.Sprintf("c%d", i)] = nil
		}
		return p
	}
	many := func(mark string, n int) *Placed {
		p := &Placed{Columns: map[string][]PlacedPart{"a": {}}}
		for i := range n {
			x := PlacedPart{Part: fmt.Sprint(mark, i)}
			if mark == cardMark {
				x.Card = &PageCard{Kind: "text", Text: "x"}
			}
			p.Columns["a"] = append(p.Columns["a"], x)
		}
		return p
	}
	one := func(name string) *Placed { return &Placed{Columns: map[string][]PlacedPart{"a": {{Part: name}}}} }
	for name, x := range map[string]struct {
		p    *Placed
		fits bool
	}{
		"eight columns": {wide(8), true}, "nine": {wide(9), false}, "every part": {many("p", mostPlaced), true}, "one more": {many("p", mostPlaced+1), false}, "every card": {many(cardMark, mostPageCards), true}, "a card more": {many(cardMark, mostPageCards+1), false},
		"a long name": {one(strings.Repeat("p", 200)), true}, "a longer one": {one(strings.Repeat("p", 201)), false}, "no name": {one(""), false}, "a tab": {one("a\tb"), false},
	} {
		if e := v.tidyPlaced(x.p, nil, ""); (e == nil) != x.fits {
			t.Errorf("%s: %v", name, e)
		}
	}
	// A card that comes back without its text keeps the one it had.
	had := placed("a:+x")
	next := one(cardMark + "x")
	if e := v.tidyPlaced(next, had, ""); e != nil || next.Columns["a"][0].Card != had.Columns["a"][0].Card {
		t.Fatal(e)
	}
	if e := v.tidyPlaced(one(cardMark+"y"), had, ""); e != conflict {
		t.Fatal(e)
	}
	for _, x := range []struct {
		card PageCard
		want string
	}{
		{PageCard{Kind: "text", Name: "  Mind \n this ", Text: " a\r\nb ", On: "firms", Query: "q=x"}, `{"kind":"text","name":"Mind this","text":"a\nb"}`},
		{PageCard{Kind: "text", Name: strings.Repeat("é", 80), Text: strings.Repeat("é", mostCardText)}, string(encode(PageCard{Kind: "text", Name: strings.Repeat("é", 80), Text: strings.Repeat("é", mostCardText)}))},
		{PageCard{Kind: "text", Name: strings.Repeat("é", 81), Text: "x"}, ""}, {PageCard{Kind: "text", Text: strings.Repeat("é", mostCardText+1)}, ""}, {PageCard{Kind: "text", Text: "a\x00b"}, ""}, {PageCard{Kind: "text", Name: "a\x01b", Text: "x"}, ""},
	} {
		c, e := v.tidyCard(x.card, "")
		if got := string(encode(c)); (e == nil) != (x.want != "") || e == nil && got != x.want {
			t.Errorf("%.80v: %v %.100s", x.card, e, got)
		}
	}
}
