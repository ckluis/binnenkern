package binnenkern

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The browser does the same with these, in tests/tables.test.mjs.
func TestTablesComeTogether(t *testing.T) {
	b, e := os.ReadFile("testdata/tables.json")
	if e != nil {
		t.Fatal(e)
	}
	var list []struct {
		Name                     string
		Base, Theirs, Mine, Want []string
	}
	if e = json.Unmarshal(b, &list); e != nil {
		t.Fatal(e)
	}
	text := func(lines []string) string { return strings.ReplaceAll(strings.Join(lines, "\n"), "|", "\t") }
	for _, x := range list {
		if got := mergedAs("table", text(x.Base), text(x.Theirs), text(x.Mine)); got != text(x.Want) {
			t.Errorf("%s:\n%s\nshould be\n%s", x.Name, got, text(x.Want))
		}
	}
}

func TestTablesFromMarkdown(t *testing.T) {
	g, e := tableIn("| Part | Price |\n|---|---:|\n| Sensor \\| cold | 12 |\n| Hub<br>large | 80 |", nil)
	if e != nil {
		t.Fatal(e)
	}
	const want = "| Part | Price |\n| --- | ---: |\n| Sensor \\| cold | 12 |\n| Hub<br>large | 80 |"
	if got := g.markdown(); got != want {
		t.Fatal(got)
	}
	// Names stay with what says the same.
	h, _ := tableIn("| Part | Price |\n|---|---:|\n| Cable | 3 |\n| Sensor \\| cold | 14 |\n| Hub<br>large | 80 |", g)
	if h.rows[0] != g.rows[0] || h.rows[3] != g.rows[2] || strings.Join(h.cols, "") != strings.Join(g.cols, "") {
		t.Fatal(h, g)
	}
	k, _ := tableIn("| Price |\n|---:|\n| 12 |\n| 80 |", g)
	if len(k.cols) != 1 || k.cols[0] != g.cols[1] {
		t.Fatal(k, g)
	}
	for text, want := range map[string]string{"a\tb\nc\td": "a | b\nc | d", "one": "one", "|---|": "---"} {
		if g, e = tableIn(text, nil); e != nil || spoken("table", g.String()) != want {
			t.Fatal(text, g, e)
		}
	}
	if _, e = tableIn(" \n", nil); e == nil {
		t.Fatal("an empty table")
	}
	if e = gridOf(make([][]string, 301), false, nil, nil).fits(10000); e == nil {
		t.Fatal("too many rows")
	}
	for _, bad := range []string{"", "head", "head\tabcd", "head\tabcd\tabcd\nefgh", "head\tabcd\nefgh\nefgh", "head\tabcd\nefgh\tx\ty", "text\tabcd\nefgh"} {
		if readGrid(bad) != nil {
			t.Fatal(bad)
		}
	}
}

func TestTablesForgetNames(t *testing.T) {
	names := []alias{{pattern: regexp.MustCompile(`(?i)Ada[\s\x{a0}\x{2028}|]+Lovelace`), rare: "Lovelace"}}
	was := "head\taaaa\tbbbb\tcccc\nrrrr\tFirst\tLast\tWho\nssss\tAda\tLovelace\tx\nlove\tBo\tAda" + cellBreak + "Lovelace\t\nlace\t\t\tAda"
	if got, want := nameless(was, names), "head\taaaa\tbbbb\tcccc\nrrrr\tFirst\tLast\tWho\nssss\t"+removedText+"\t\tx\nlove\tBo\t"+removedText+"\t\nlace\t\t\tAda"; got != want {
		t.Fatalf("%q\nand not\n%q", got, want)
	}
	if got := nameless(spoken("table", was), names); strings.Contains(got, "Lovelace") {
		t.Fatal(got)
	}
}
