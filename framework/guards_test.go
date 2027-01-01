package binnenkern

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The plain filter form ends in the short address of the list.
func TestFilterForm(t *testing.T) {
	for in, want := range map[string]string{
		"filter=name&op=contains&value=oak&page=3&scope=open":             "scope=open&where=name:contains:oak",
		"filter=name&op=missing&value=oak":                                "where=name:missing",
		"filter=stage&op=eq&value=b&value=+a+&value=":                     "where=stage:eq:a&where=stage:eq:b",
		"filter=name&op=eq&value=oak&where=name:eq:oak&where=a:present":   "where=a:present&where=name:eq:oak",
		"filter=&op=eq&value=oak&sort=name":                               "sort=name",
		"cols=name&cols=stage&sort=name":                                  "cols=name,stage&sort=name",
		"cols=name&cols=stage&cols=owner&filter=name&op=present&value=no": "cols=name,stage,owner&where=name:present",
	} {
		q, _ := url.ParseQuery(in)
		next, ok := tidyList(q)
		if got, _ := url.QueryUnescape(next.Encode()); !ok || got != want {
			t.Errorf("%s became %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{"", "scope=open&page=2", "cols=name,stage", "where=name:eq:oak"} {
		q, _ := url.ParseQuery(in)
		if _, ok := tidyList(q); ok {
			t.Errorf("%s is short already", in)
		}
	}
}

// Paper has an end.
func TestPaperLimits(t *testing.T) {
	if _, e := makePDF("Long", "A4", []byte(strings.Repeat("<p>line</p>", 60000)), pdfLook{}); e == nil || !strings.Contains(e.Error(), "too long") {
		t.Fatal(e)
	}
	if _, e := makePDF("Fine", "A4", []byte(strings.Repeat("<p>line</p>", 600)), pdfLook{}); e != nil {
		t.Fatal(e)
	}
	// Words share a line until it is full.
	raw, e := makePDF("Words", "A4", []byte("<p>"+strings.Repeat("word ", 600)+"</p>"), pdfLook{})
	if e != nil || strings.Count(string(raw), "/Type/Page/") != 1 {
		t.Fatal(strings.Count(string(raw), "/Type/Page/"), e)
	}
}

// A form starts with what the address says, then the default, and only a date
// that has to be filled in starts with today.
func TestFormDefaults(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork", Now: func() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	v := &view{a: a, args: url.Values{"tsk_name": {"Call"}}, cache: map[string][]Row{}}
	start := v.functions(Row{})["defaultValue"].(func(Field) any)
	for _, x := range []struct {
		f    Field
		want any
	}{
		{Field{Name: "tsk_name", Type: "string"}, "Call"},
		{Field{Name: "other", Type: "string"}, nil},
		{Field{Name: "other", Type: "date"}, "2026-12-22"},
		{Field{Name: "other", Type: "date", Optional: true}, nil},
		{Field{Name: "other", Type: "string", Default: "x"}, "x"},
	} {
		if got := start(x.f); got != x.want {
			t.Errorf("%v starts with %v", x.f, got)
		}
	}
}

// A record that another one points at stays, whoever asks for its removal.
func TestRecordInUse(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork"})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	s := a.state.clone()
	if e := a.drop(&s, *a.resource("accounts"), 1); e == nil || !strings.Contains(e.Error(), "is still in use") {
		t.Fatal(e)
	}
	if e := a.drop(&s, *a.resource("accounts"), 987654); e != missing {
		t.Fatal(e)
	}
}

func TestMessagesAndSteps(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork"})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	s := a.state.clone()
	in := Row{"id": 100.0, "version": 1.0, "message": "Called"}
	if _, e := a.act("log_call", in, true, &s); e == nil || !strings.Contains(e.Error(), "no preview") {
		t.Fatal(e)
	}
	in["extra"] = "x"
	if _, e := a.act("log_call", in, true, nil); e == nil || !strings.Contains(e.Error(), "expected id, version and message") {
		t.Fatal(e)
	}
	first := Example{Role: "rep", User: 1, Action: "win_deal", Input: Row{"id": 100.0, "version": 1.0}, Resource: "opportunities", ID: 100, Expect: Row{"opp_stage": "closedWon"}}
	for _, next := range []Example{{User: 1}, {Role: "rep"}, {Role: "rep", User: 1, Then: []Example{{}}}} {
		c := first
		c.Then = []Example{next}
		b, e := Open(Options{Dir: "../apps/fieldwork"})
		if e != nil {
			t.Fatal(e)
		}
		if e := b.example(c); e == nil || !strings.Contains(e.Error(), "step 2 requires") {
			t.Error(e)
		}
		b.Close()
	}
	if _, _, e := a.supply("nothing"); e == nil {
		t.Fatal("an unknown supply")
	}
	if _, e := a.trial("win_deal", "no such scenario", nil); e == nil {
		t.Fatal("an unknown scenario")
	}
}

// Days that came along are used first, and lapse after their last day and not on it.
func TestDaysLapse(t *testing.T) {
	a, e := Open(Options{Dir: office(t)})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	b, g := a.config.Allowances["leave"], a.config.Ranges["leave"]
	r, rights := a.resource("leave"), a.resource("rights")
	right := Row{}
	for name, v := range map[string]any{b.Rights.Carried: 5.0, b.Rights.Lapses: "2027-03-31", b.Rights.Days: 10.0, b.Rights.From: "2027-01-01", b.Rights.Until: "2027-12-31", b.Rights.Monthly: false} {
		right[rights.field(name).Key] = v
	}
	use := func(day string, days float64) Row {
		return Row{r.field(g.From).Key: day, r.field(g.Days).Key: days}
	}
	for _, x := range []struct {
		uses []Row
		day  string
		want string
	}{
		{nil, "2027-03-31", "15"},
		{nil, "2027-04-01", "10"},
		{[]Row{use("2027-03-31", 2)}, "2027-04-01", "10"},
		{[]Row{use("2027-04-01", 2)}, "2027-04-01", "8"},
		{[]Row{use("2027-02-01", 7)}, "2027-04-01", "8"},
	} {
		if got := a.leftOn(b, g, r, rights, right, x.uses, x.day).RatString(); got != x.want {
			t.Errorf("on %s after %v: %s days left, want %s", x.day, fmt.Sprint(x.uses), got, x.want)
		}
	}
}

// pageText is what the pages of a PDF draw.
func pageText(t *testing.T, raw []byte) string {
	t.Helper()
	var out strings.Builder
	for _, part := range bytes.Split(raw, []byte("/FlateDecode>>\nstream\n"))[1:] {
		x, e := zlib.NewReader(bytes.NewReader(part))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.Copy(&out, x); e != nil {
			t.Fatal(e)
		}
	}
	return out.String()
}

// latin makes one letter of every byte, so a pattern can name bytes.
func latin(s string) string {
	out := make([]rune, len(s))
	for i := range len(s) {
		out[i] = rune(s[i])
	}
	return string(out)
}

// Letters of technical texts come from the font that has them, and paragraphs
// in a cell stand below each other.
func TestPDFSymbols(t *testing.T) {
	raw, e := makePDF("Check", "A4", []byte("<table><tbody><tr><td>48 MΩ ≤ 50 Ω</td><td><p>One</p><p>Two</p></td></tr></tbody></table>"), pdfLook{})
	if e != nil {
		t.Fatal(e)
	}
	text := pageText(t, raw)
	if !strings.Contains(string(raw), "/BaseFont/Symbol") {
		t.Fatal("no font for symbols")
	}
	for _, want := range []string{`/F3 [0-9.]+ Tf \(W\) Tj`, `/F3 [0-9.]+ Tf \(\xa3\) Tj`} {
		if !regexp.MustCompile(`(?s)` + want).MatchString(latin(text)) {
			t.Fatalf("no %s in %q", want, text)
		}
	}
	at := func(word string) string {
		line := text[:strings.Index(text, "("+word+")")]
		return strings.Fields(line[strings.LastIndex(line, "rg"):])[2]
	}
	if at("One") == at("Two") {
		t.Fatal("two paragraphs on one line")
	}
	for i := range pdfSymbols {
		if symbolOf(symbolByte(i)) != i {
			t.Fatal(string(pdfSymbols[i].letter))
		}
	}
	if symbolAt('\u2126') != symbolAt('Ω') || symbolAt('q') >= 0 || symbolOf('A') >= 0 {
		t.Fatal("letters are mixed up")
	}
}

func TestHoursBack(t *testing.T) {
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	a := &Engine{opt: Options{Now: func() time.Time { return at }}}
	if got := a.hoursSince("2026-07-01T01:30:00Z"); got != 10.5 {
		t.Fatal(got)
	}
	if a.hoursSince("2026-07-01T13:00:00Z") != 0 || a.hoursSince("") != 0 || a.hoursSince(nil) != 0 {
		t.Fatal("a moment to come is in the past")
	}
	if got, ok := momentOf(a.resolveDay("last10hours")); !ok || !got.Equal(at.Add(-10*time.Hour)) {
		t.Fatal(got)
	}
	if timed("last0hours") || !timed("last10hours") {
		t.Fatal("hours")
	}
}

func TestEndsOfMonths(t *testing.T) {
	for day, want := range map[string][5]string{
		"2026-12-31": {"2026-12-01", "2026-12-31", "2026-11-30", "2025-01-01", "2025-12-31"},
		"2027-01-31": {"2027-01-01", "2027-01-31", "2026-12-31", "2026-01-01", "2026-12-31"},
		"2028-02-01": {"2028-02-01", "2028-02-29", "2028-01-31", "2027-01-01", "2027-12-31"},
	} {
		at, _ := time.Parse(time.DateOnly, day)
		a := &Engine{opt: Options{Now: func() time.Time { return at.Add(12 * time.Hour) }}}
		for i, word := range []string{"$monthStart", "$monthEnd", "$lastMonthEnd", "$lastYearStart", "$lastYearEnd"} {
			if got := a.relative(word); !isRelativeDay(word) || got != want[i] {
				t.Fatal(day, word, got)
			}
		}
	}
}
