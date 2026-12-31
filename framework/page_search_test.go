package binnenkern

import (
	"bytes"
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The quick searches through a finished page find exactly what these patterns do.
func TestPageSearchesLikePatterns(t *testing.T) {
	early := regexp.MustCompile(`<textarea\b[^>]*\sdata-enter\b|\sdata-rule-part=|<form\b[^>]*\sdata-layout\b`)
	link := regexp.MustCompile(`(?i)[[:space:]](?:href|action)\s*=\s*["']/[^"'<>]*["']`)
	mount := func(p string) string { return "/app" + p }
	both := func(page string) (bool, bool) {
		b := []byte(page)
		if got, want := usedEarly(b), early.Match(b); got != want {
			t.Fatalf("early script %v instead of %v for %q", got, want, page)
		}
		want := link.ReplaceAllFunc(b, func(attr []byte) []byte {
			i := bytes.IndexByte(attr, '/')
			return []byte(string(attr[:i]) + mount(string(attr[i:len(attr)-1])) + string(attr[len(attr)-1:]))
		})
		if got := mountLinks(b, mount); !bytes.Equal(got, want) {
			t.Fatalf("%q became %q instead of %q", page, got, want)
		}
		return early.Match(b), !bytes.Equal(want, b)
	}
	for _, page := range []string{"", "=", `<a href="/x">`, ` href='/'`, `href="/x"`, ` data-href="/x"`, ` HREF = "/x" action="/y"`, " \vaction\n=\t'/é?a=b'", ` href="/a"href="/b"`, ` href="/a<b"`, ` href="//x"`, ` href="/x`, ` href=`, ` href=/x`,
		"<textarea data-enter", "<textarea x data-entered>", "<textareas data-enter>", "<textarea> data-enter", "<textarea <b data-enter>", "<form\ndata-layout", "data-rule-part=", " data-rule-part=", " data-rule-part"} {
		both(page)
	}
	parts := strings.Split(`<textarea |<textarea| data-enter| data-layout|<form |<textareas|<form|<forms|<a|>|>|<| | |`+"\n|\v|\f|\t|\r|\u00a0|\xff|é"+`|data-enter|data-enters|data-rule-part|data-layout|_|href|HREF|Action|action|xhref|=|=|=|"|"|'|/|"/|="/|="/a"| href="/b"|?a=b|//|x`, "|")
	random, scripts, links := rand.New(rand.NewSource(1)), 0, 0
	for range 300000 {
		var page strings.Builder
		for range 1 + random.Intn(14) {
			page.WriteString(parts[random.Intn(len(parts))])
		}
		script, linked := both(page.String())
		if script {
			scripts++
		}
		if linked {
			links++
		}
	}
	if scripts < 3000 || links < 1000 {
		t.Fatalf("only %d pages with the script and %d with a link", scripts, links)
	}
	// Nobody makes the server slow with a long text that looks like these.
	long := []byte("<p>" + strings.Repeat(" data-enter data-layout href", 100000))
	start := time.Now()
	if usedEarly(long) || !bytes.Equal(mountLinks(long, mount), long) {
		t.Fatal("found something in a plain text")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatal("a long text took", took)
	}
}
