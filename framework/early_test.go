package binnenkern

import (
	"strings"
	"testing"
)

// A page in which Enter sends or a form is drawn again has the small script in front
// of what it shows, and other pages do without it.
func TestEnterIsHeardFromTheStart(t *testing.T) {
	head := `<html><head><title>x</title></head><body><main live>`
	page := string(withEarly([]byte(head + `<textarea name="text" required data-enter></textarea></main>`)))
	if at := strings.Index(page, `<script src="/early.js?v=`); at < 0 || at > strings.Index(page, "</head>") {
		t.Error("the script is not in the head:", page)
	}
	for _, x := range []string{`<select data-rule-part="of"><option>A</option></select>`, `<form method="post" data-layout data-create="no">`} {
		if page := string(withEarly([]byte(head + x))); !strings.Contains(page, earlyTag+"</head>") {
			t.Error("a choice is not heard:", page)
		}
	}
	if page := string(withEarly([]byte(`<main live><textarea data-enter></textarea></main>`))); !strings.HasPrefix(page, "<script src=") {
		t.Error("a page without a head:", page)
	}
	for _, x := range []string{`<textarea name="text"></textarea>`, `<input data-enter type="search">`, `<textarea data-entered></textarea>`, `<select name="of"><option>A</option></select>`, `<input type="checkbox">`} {
		if page := string(withEarly([]byte(head + x))); page != head+x {
			t.Error("not needed here:", page)
		}
	}
}
