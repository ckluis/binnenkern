package binnenkern

import (
	"fmt"
	"strings"
	"testing"
)

// A page is cut into its parts to the letter: put back in the same order it is
// the same page, whatever its elements look like.
func TestPagesAreCutIntoParts(t *testing.T) {
	for _, x := range []struct{ page, want string }{
		{`<p>no parts</p>`, ""},
		{`<div data-parts><p data-part="a">a</p></div>`, ""},
		{`<main><div data-parts><div data-column="main">x<h4 data-part="a">A <b>2</b> &amp; more</h4><br><img src=x>y<h4 data-part="b">B</h4>z</div></div>tail</main>`, "main: a=A & more b=B"},
		{`<div data-parts><section><div data-column="one"><h4 data-part="a" aria-label="Named">A</h4></div></section><div data-column="two"><p data-part="b">b</p><p data-part="c" data-part-title="See">c</p></div></div>`, "one: a=Named; two: b=b c=See"},
		// The element of a component holds several parts.
		{`<div data-parts><div data-column="side"><record-side class="s"><h4 data-part="a">A</h4><p>1</p><h4 data-part="b">B</h4><p>2</p></record-side><p data-part="c">C</p></div></div>`, "side: a=A b=B c=c"},
		// Text and scripts that look like elements are no elements.
		{`<div data-parts><div data-column="one"><p data-part="a">a &lt;div data-part="no"&gt;</p><script>let x='<div data-part="no">'</script><!-- <p data-part="no"> --><textarea><p data-part="no"></textarea></div></div>`, "one: a=a"},
		// The same part again belongs to the first one.
		{`<div data-parts><div data-column="one"><p data-part="a">1</p><p data-part="b">2</p><p data-part="a">3</p></div></div>`, "one: a=a b=b"},
		// A part in two columns, and an element that never ends, cannot be moved.
		{`<div data-parts><div data-column="one"><p data-part="a">1</p></div><div data-column="two"><p data-part="a">2</p></div></div>`, ""},
		{`<div data-parts><div data-column="one"><p data-part="a">1</p>`, ""},
	} {
		columns, start := cutColumns([]byte(x.page))
		got := []string{}
		for _, c := range columns {
			line := c.name + ":"
			for _, p := range c.parts {
				line += fmt.Sprintf(" %s=%s", p.name, p.title)
			}
			got = append(got, line)
		}
		if strings.Join(got, "; ") != x.want {
			t.Errorf("%s\ngives %q, wanted %q", x.page, strings.Join(got, "; "), x.want)
		}
		if len(columns) == 0 || strings.Contains(x.page, "<record-side") || strings.Contains(x.page, ">3<") {
			continue
		}
		if !strings.HasPrefix(x.page[start:], "<div data-parts") {
			t.Errorf("%s starts at %d", x.page, start)
		}
		back, at := "", 0
		for _, c := range columns {
			back += x.page[at:c.start] + string(c.head)
			for _, p := range c.parts {
				back += string(p.text)
			}
			at = c.end
		}
		if back += x.page[at:]; back != x.page {
			t.Errorf("%s\nbecame %s", x.page, back)
		}
	}
	columns, _ := cutColumns([]byte(`<div data-parts><div data-column="side"><record-side class="s"><h4 data-part="a">A</h4><p>1</p><h4 data-part="b">B</h4></record-side></div></div>`))
	if got := string(columns[0].parts[0].text) + "|" + string(columns[0].parts[1].text); got != `<record-side class="s"><h4 data-part="a">A</h4><p>1</p></record-side>|<record-side class="s"><h4 data-part="b">B</h4></record-side>` {
		t.Error(got)
	}
}
