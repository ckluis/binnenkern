package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

func TestReceiveCommand(t *testing.T) {
	const secret = "0123456789abcdef0123456789abcdef"
	const email = "From: a@example.com\r\nSubject: Help\r\n\r\nHello\r\n"
	status, calls := 200, 0
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/api/mail/incoming" || string(body) != email {
			t.Errorf("%s got %q", r.URL.Path, body)
		}
		stamp, want := bk.Sign(secret, body, time.Now())
		if got := r.Header.Get("X-BK-Time"); got == stamp && r.Header.Get("X-BK-Signature") != want {
			t.Error("the signature does not match")
		}
		w.WriteHeader(status)
	}))
	defer app.Close()
	dir := t.TempDir()
	good, bare := filepath.Join(dir, "mail.json"), filepath.Join(dir, "bare.json")
	for path, text := range map[string]string{good: `{"from":"x@example.com","folder":"/tmp","incoming":"` + secret + `"}`, bare: `{"from":"x@example.com"}`} {
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	run := func(want int, args ...string) {
		t.Helper()
		var out strings.Builder
		if got := receiveCommand(args, strings.NewReader(email), &out); got != want {
			t.Errorf("%v: exit %d, want %d: %s", args, got, want, out.String())
		}
	}
	for answer, code := range map[int]int{200: 0, 401: mailLater, 422: mailRefused, 413: mailRefused, 503: mailLater, 302: mailLater} {
		status = answer
		run(code, "-server", app.URL+"/", "-mail", good)
	}
	if calls != 6 {
		t.Errorf("%d calls", calls)
	}
	run(mailLater, "-server", app.URL, "-mail", bare)
	run(mailLater, "-server", "http://example.com", "-mail", good)
	if calls != 6 {
		t.Error("a call went out without a secret or in the clear")
	}
	app.Close()
	run(mailLater, "-server", app.URL, "-mail", good)
}
