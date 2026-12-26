package binnenkern_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// slowly writes a text in pieces, and waits before the last one for a sign.
func slowly(goOn chan struct{}, pieces ...string) step {
	return func(ctx context.Context, q bk.ModelQuestion) (bk.ModelAnswer, error) {
		for i, x := range pieces {
			if i == len(pieces)-1 {
				select {
				case <-goOn:
				case <-ctx.Done():
					return bk.ModelAnswer{}, ctx.Err()
				}
			}
			if q.Tell != nil {
				q.Tell(x)
			}
		}
		return bk.ModelAnswer{Text: strings.Join(pieces, ""), Read: 100, Written: 10, Cost: 0.25}, nil
	}
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL, where the
// person looks at another server than the one that writes the answer.
func TestAnswerShowsWhileItIsWritten(t *testing.T) {
	a := newAdvice(t)
	site := httptest.NewServer(a.h)
	t.Cleanup(site.Close)
	ada, bo := hear(t, site.URL, "ada"), hear(t, site.URL, "bo")
	ada.until(`"start":true`)
	bo.until(`"start":true`)
	goOn := make(chan struct{})
	a.will(slowly(goOn, "The deal **Bo", "ats** is <b>open</b>, see DEA-1", ". Done."))
	x := a.tell("ada", 200, "text", "Which deals are open?")
	heard := ada.until("answer {")
	if !strings.Contains(heard, fmt.Sprintf(`"chat":%d`, x.ID)) {
		t.Fatal(heard)
	}
	if !strings.Contains(heard, "DEA-1") {
		heard = ada.until("DEA-1")
	}
	for _, want := range []string{`\u003cstrong\u003eBoats\u003c/strong\u003e`, `\u0026lt;b\u0026gt;open`, `/deals/1`} {
		if !strings.Contains(heard, want) {
			t.Errorf("no %s in %s", want, heard)
		}
	}
	// Who opens the page now finds what there is, and nobody else gets a word.
	page := a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", x.ID))
	if !strings.Contains(page, `"state":"working"`) || !strings.Contains(page, "Boats") || strings.Contains(page, "Done.") {
		t.Fatal(page)
	}
	if other := bo.calm(); strings.Contains(other, "Boats") || strings.Contains(other, "answer") {
		t.Fatal("somebody else heard", other)
	}
	close(goOn)
	if y := a.see("ada", x.ID); y.String() != "idle|question:Which deals are open?|answer:The deal **Boats** is <b>open</b>, see DEA-1. Done." {
		t.Fatal(y)
	}
	if page = a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", x.ID)); !strings.Contains(page, `"writing":""`) {
		t.Fatal("the answer is there twice:", page)
	}
	// An answer that is stopped leaves nothing behind.
	a.will(slowly(make(chan struct{}), "Half of ", "it"))
	x = a.tell("ada", 200, "text", "And now?")
	ada.until("Half of")
	a.tell("ada", 200, "chat", fmt.Sprint(x.ID), "do", "stop")
	if page = a.page("ada", fmt.Sprintf("/api/assistant?chat=%d", x.ID)); strings.Contains(page, "Half of") {
		t.Fatal(page)
	}
}

func TestAnswerReachesAnotherServer(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") == "" {
		t.Skip("set BK_TALK_TEST_DATABASE")
	}
	a := newAdvice(t)
	// The same application a second time, on the same database.
	other := chatting(t, bk.Options{Dir: chatFiles(t, advised()...), Model: &scripted{}})
	site := httptest.NewServer(other.h)
	t.Cleanup(site.Close)
	ada := hear(t, site.URL, "ada")
	ada.until(`"start":true`)
	time.Sleep(300 * time.Millisecond)
	goOn := make(chan struct{})
	long := strings.Repeat("Één zin over boten. ", 300)
	a.will(slowly(goOn, "Begin. ", long, "Last. ", "End."))
	x := a.tell("ada", 200, "text", "Tell me all")
	if got := ada.until("Last."); !strings.Contains(got, "Begin.") || strings.Contains(got, "�") {
		t.Fatal(got)
	}
	close(goOn)
	a.see("ada", x.ID)
}

// write asks for help with a text, and gives the pieces and the end.
func (a advice) write(who string, want int, pairs ...string) (more string, last map[string]string) {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost/api/assistant/write", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "text/event-stream")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%v: %d %s", pairs, w.Code, w.Body.String())
	}
	if want == 200 && w.Header().Get("Content-Type") != "text/event-stream" {
		a.t.Fatal(w.Header())
	}
	for line := range strings.SplitSeq(w.Body.String(), "\n\n") {
		if text, ok := strings.CutPrefix(line, "data: "); ok {
			last = nil
			if e := json.Unmarshal([]byte(text), &last); e != nil {
				a.t.Fatal(e)
			}
			more += last["more"]
		}
	}
	return
}

func TestTextShowsWhileItIsWritten(t *testing.T) {
	a := newAdvice(t)
	ready := make(chan struct{})
	close(ready)
	a.will(slowly(ready, " Dear", " Bo", "  "))
	if more, last := a.write("ada", 200, "do", "draft"); more != " Dear Bo  " || last["text"] != "Dear Bo" {
		t.Fatalf("%q %v", more, last)
	}
	// Before the first word a refusal is an ordinary one, and later it is said.
	a.write("ada", 422, "do", "shorter")
	a.write("cy", 404, "do", "draft", "about", "deals/1")
	a.will(func(ctx context.Context, q bk.ModelQuestion) (bk.ModelAnswer, error) {
		q.Tell("Dear")
		return bk.ModelAnswer{}, fmt.Errorf("sk-secret")
	})
	if _, last := a.write("ada", 200, "do", "draft"); last["error"] == "" || strings.Contains(last["error"], "secret") {
		t.Fatal(last)
	}
}
