package binnenkern

import (
	"strings"
	"testing"
)

func TestTranslateSource(t *testing.T) {
	p, e := newPhrases("nl", map[string]string{
		"Open deals": "Open kansen", "{1} of {2} open": "Van {2} zijn er {1} open", "Search": "Zoeken", "Nothing yet.": "Nog niets.",
		"Write to {1}": "Schrijf aan {1}", "Open": "Geopend", "{1} is not a reference": "{1} is geen verwijzing", "A > B now": "A > B nu", "{1} from {2}": "van {2}: {1}",
		"their {1} became one as well": "hun {1} zijn ook één geworden", "Loyalty cards": "Klantenkaarten",
	})
	if e != nil {
		t.Fatal(e)
	}
	each := func(s string) string { to, _ := p.text(s); return to }
	for from, want := range map[string]string{
		`<h1>Open deals</h1>`:                                   `<h1>Open kansen</h1>`,
		"<p>\n  {{.left}} of {{len .rows}}\n open </p>":         "<p>\n  Van {{len .rows}} zijn er {{.left}} open </p>",
		`<input placeholder="Search" value="Search">`:           `<input placeholder="Zoeken" value="Search">`,
		`{{if eq .x "Open"}}Open{{end}}`:                        `{{if eq .x "Open"}}Geopend{{end}}`,
		`{{template "x" (dict "title" "Open" "state" "Open")}}`: `{{template "x" (dict "title" "Geopend" "state" "Open")}}`,
		`{{coalesce .x "Nothing yet."}}`:                        `{{coalesce .x "Nog niets."}}`,
		`<a title="{{printf "Write to %s" .n}}">`:               `<a title="{{printf "Schrijf aan %s" .n}}">`,
		`{{printf "%d from %s" .a .b}}`:                         `{{printf "van %[2]s: %[1]d" .a .b}}`,
		`<script>Search</script><code>Search</code>`:            `<script>Search</script><code>Search</code>`,
		`<a title="A > B now">x</a>`:                            `<a title="A > B nu">x</a>`,
		`<b>Not known</b>`:                                      `<b>Not known</b>`,
	} {
		if got := translateSource(from, each); got != want {
			t.Errorf("%s\n got %s\nwant %s", from, got, want)
		}
	}
	if got := p.said("Contact is not a reference"); got != "Contact is geen verwijzing" {
		t.Error(got)
	}
	for from, want := range map[string]string{
		"their loyalty cards became one as well": "hun klantenkaarten zijn ook één geworden",
	} {
		if got := p.said(from); got != want {
			t.Errorf("%s: got %s", from, got)
		}
	}
	if _, e := newPhrases("nl", map[string]string{"{1} open": "open"}); e == nil || !strings.Contains(e.Error(), "fills in") {
		t.Error("a lost gap was accepted", e)
	}
}
