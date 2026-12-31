package binnenkern

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The styles of the framework and its examples say start and end, so that a page
// can run either way.
func TestStylesMirror(t *testing.T) {
	files, _ := filepath.Glob("*.css")
	more, _ := filepath.Glob("../apps/*/public/*.css")
	if len(files) < 10 || len(more) == 0 {
		t.Fatal("where are the stylesheets?", files, more)
	}
	// Places on a canvas are places, whichever way people read.
	place := regexp.MustCompile(`\.bk-layer|\.bk-piece|\.bk-canvas-more|\.bk-shape|\.bk-cursor`)
	for _, name := range append(files, more...) {
		raw, e := os.ReadFile(name)
		if e != nil {
			t.Fatal(e)
		}
		for _, one := range sidedStyles(string(raw)) {
			if !place.MatchString(one) {
				t.Error(name, one)
			}
		}
	}
	for css, want := range map[string]int{
		`a{margin-left:3px}`:                                       1,
		`a{color:red;right:0}`:                                     1,
		`a{text-align:left}b{text-align:end}`:                      2,
		`a{border-top-left-radius:3px;float:right}`:                2,
		`a{margin-inline-start:3px;text-align:var(--end,right)}`:   0,
		`[dir=rtl] a{left:0}`:                                      0,
		`a{left:50%;transform:translateX(-50%)}`:                   0,
		`/* A map, either-side. */ a{left:0}b{color:red}`:          0,
		`/* A map. */ a{left:0}`:                                   1,
		`a{background-position:left;transition:left .2s}`:          0,
		`@media(max-width:9px){a{padding-right:0}}`:                1,
		`a{left:0;right:0;margin-left:auto;margin-right:auto}`:     0,
		`a{left:0;right:2px}`:                                      2,
		`a{left:50%;translate:-50% 0}`:                             0,
		`[dir=rtl]{a{left:0}}`:                                     0,
		`a{margin:0 0 0 8px;inset:0 0 0 auto}`:                     2,
		`a{margin:0 8px 0 8px;padding:1px 2px}`:                    0,
		`a{margin:0 calc(1px + 2px) 0 calc(1px + 2px)}`:            0,
		`a{border-radius:3px 0 0 3px}b{border-radius:3px 3px 0 0}`: 1,
		`.a{margin-left:3px;.b{color:red}}`:                        1,
		`.a{.b{color:red}LEFT:0}`:                                  1,
		`a{left:50%;right:auto;transform:translate3d(-50%,0,0)}`:   0,
		`/* either-side */ /* a map */ a{left:0}`:                  0,
		`a{background:url(it's.png)}b{left:0}`:                     1,
		"a{content:\"x\n}b{left:0}":                                1,
		`a{left:0`:                                                 1,
		`a{content:"}";margin-left:3px}`:                           1,
		`a{background:url(data:image/png;base64,AA/*B);left:0}`:    1,
	} {
		if got := sidedStyles(css); len(got) != want {
			t.Error(css, got)
		}
	}
}

func TestTextFromRightToLeft(t *testing.T) {
	p, e := newPhrases("ar", map[string]string{"Tax number {1}": "الرقم الضريبي {1}", "{1} · {2}": "{1} · {2}", "Next": "التالي", "{1} of {2}": "{1} من {2}"})
	if e != nil {
		t.Fatal(e)
	}
	// A number with a dash would turn around behind Arabic letters.
	if got := p.with("Tax number {1}", "23-1100987"); got != "الرقم الضريبي \u206823-1100987\u2069" {
		t.Fatalf("%q", got)
	}
	if got := p.said("Tax number 23-1100987"); got != "الرقم الضريبي \u206823-1100987\u2069" {
		t.Fatalf("%q", got)
	}
	if got := p.with("{1} · {2}", "A", "B"); got != "A · B" {
		t.Fatalf("%q", got)
	}
	if got := p.pointed(`<a>← Back</a><b>1 → 2</b><a>All →</a>`); got != `<a>→ Back</a><b>1 → 2</b><a>All ←</a>` {
		t.Fatal(got)
	}
	english, _ := newPhrases("nl", map[string]string{"Tax number {1}": "Btw-nummer {1}"})
	if got := english.with("Tax number {1}", "23-1") + english.pointed(`<a>← Back</a>`) + (*phrases)(nil).side(); got != "Btw-nummer 23-1<a>← Back</a>ltr" {
		t.Fatal(got)
	}
	for text, want := range map[string]string{"": "", "12-3": "", "3 boxes": "ltr", "«مرحبا» Ann": "rtl", "שלום": "rtl", "Ann مرحبا": "ltr"} {
		if got := sideOf(text); got != want {
			t.Error(text, got)
		}
	}
	if got := mirroredMeasure("-4,800.00 USD"); got != "\u200f\u2066-4,800.00\u2069\u00a0USD" || mirroredMeasure("12") != "12" {
		t.Fatalf("%q", got)
	}
}

func TestPagesFromRightToLeft(t *testing.T) {
	const arabic = `{"Tickets":"البلاغات","Hello {1}":"مرحبا {1}","Offer":"عرض","Price":"السعر","Sign in":"تسجيل الدخول","Saved":"تم الحفظ"}`
	region := `"de-DE":{"Language":"de"`
	dir := speakingApp(t, region, `"ar-AE":{"Language":"ar","DateFormat":"02/01/2006","Direction":"rtl"},`+region)
	os.WriteFile(filepath.Join(dir, "languages", "ar.json"), []byte(arabic), 0o600)
	os.MkdirAll(filepath.Join(dir, "public", "more"), 0o755)
	os.WriteFile(filepath.Join(dir, "public", "more", "own.css"), []byte("nav{margin-left:3px}"), 0o600)
	c := newCustomers(t, func(o *Options) { o.Dir = dir })
	d := c.d
	c.offer(1, "Boats", true)
	page := d.asked("boss", "/hello", "en", "ar-AE").Body.String()
	holds(t, page, `<html lang="ar" dir="rtl">`, "البلاغات", "مرحبا \u2068")
	holds(t, d.asked("boss", "/hello", "en", "nl-NL").Body.String(), `<html lang="nl" dir="ltr">`)
	holds(t, d.asked("", "/portal/login", "en", "ar-AE").Body.String(), `dir="rtl"`)

	// The fonts of a PDF have no Arabic letters, so that paper is in the language
	// of the application. The page itself prints from the browser.
	holds(t, d.get("boss", "/print/offers/1?language=ar-AE", 200), "<h1>عرض</h1>", `dir="rtl"`)
	w := d.asked("boss", "/print/offers/1?language=ar-AE&pdf=1", "en")
	if w.Code != 303 || !strings.Contains(w.Header().Get("Location"), "language=en-US") || !strings.Contains(w.Header().Get("Location"), "pdf=1") {
		t.Fatal(w.Code, w.Header())
	}
	if w = d.asked("boss", w.Header().Get("Location"), "en"); w.Code != 200 || !strings.HasPrefix(w.Body.String(), "%PDF") {
		t.Fatal(w.Code)
	}

	found := d.a.StyleChecks()
	if len(found) == 0 || found[len(found)-1].Pass && found[0].Pass {
		t.Fatal(found)
	}
	for _, one := range found {
		if strings.Contains(one.Name, "own.css") && (one.Pass || !strings.Contains(one.Actual, "margin-left: 3px")) {
			t.Fatal(one)
		}
	}
}
