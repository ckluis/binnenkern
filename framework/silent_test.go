package binnenkern

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// After two workspaces waited for nothing, the others wait only a moment, until
// there is an answer or some time went by. One alone says nothing about a server.
func TestServersThatSayNothing(t *testing.T) {
	const name = "silent.example"
	no, long := errors.New("no answer"), time.Now().Add(-time.Minute)
	of := func(workspace string) context.Context {
		return (&Engine{opt: Options{DatabaseURL: workspace}}).inPass(t.Context())
	}
	quiet := func(want bool, why string) {
		t.Helper()
		_, cancel, short := hurried(of("c"), name)
		defer cancel()
		if short != want {
			t.Fatal(why)
		}
	}
	noteAnswer(t.Context(), name, long, no) // Not a pass.
	stopped, stop := context.WithCancel(of("a"))
	stop()
	noteAnswer(stopped, name, long, no)
	noteAnswer(of("a"), name, long, no)
	noteAnswer(of("a"), name, long, no)
	noteAnswer(of("b"), name, time.Now(), no) // It refused at once.
	quiet(false, "one workspace decides for all")
	noteAnswer(of("b"), name, long, no)
	quiet(true, "two waited for nothing, and the others still wait as long")
	if _, _, short := hurried(t.Context(), name); short {
		t.Fatal("a server that stays open hurries")
	}

	// One that hurries waits a moment, and does not count.
	began := time.Now()
	soon, cancel, _ := hurried(of("d"), name)
	defer cancel()
	select {
	case <-soon.Done():
	case <-time.After(20 * time.Second):
	}
	if took := time.Since(began); context.Cause(soon) != errQuiet || took < hurriedFor || took > 15*time.Second {
		t.Fatal("it waited ", took, context.Cause(soon))
	}
	noteAnswer(soon, name, long, no)
	then := func(work func(x *silence)) {
		hushed.Lock()
		defer hushed.Unlock()
		work(hushed.of[name])
	}
	then(func(x *silence) {
		if len(x.missed) != 2 {
			t.Error("one that hurried counts as well")
		}
	})

	// Once in a while one of them waits its whole time, and each in its turn.
	then(func(x *silence) { x.last = time.Now().Add(-patientEach) })
	quiet(false, "nobody ever gets the whole time")
	quiet(false, "its second question has less time")
	if _, cancel, short := hurried(of("d"), name); !short {
		t.Fatal("two at once get the whole time")
	} else {
		cancel()
	}
	then(func(x *silence) { x.last, x.tried["c"] = time.Now().Add(-patientEach), time.Now().Add(-time.Minute) })
	quiet(true, "the same one has its turn again")
	if _, _, short := hurried(of("d"), name); short {
		t.Fatal("the next one has no turn")
	}

	then(func(x *silence) {
		x.until = time.Now()
		for who := range x.missed {
			x.missed[who] = time.Now().Add(-hushedFor - time.Second)
		}
	})
	quiet(false, "nobody gives it its time again")
	noteAnswer(of("a"), name, long, no)
	quiet(false, "what was long ago still counts")
	noteAnswer(of("b"), name, long, no)
	late, cancel, short := hurried(of("e"), name)
	defer cancel()
	noteAnswer(of("c"), name, long, nil)
	quiet(false, "it answered")
	time.Sleep(hurriedFor + 200*time.Millisecond)
	if !short || late.Err() != nil {
		t.Fatal("one that hurried goes on once the server answers: ", short, late.Err())
	}
}

// Time that lasts while a server answers ends soon after the last answer.
func TestTimeWhileAServerAnswers(t *testing.T) {
	const name = "slow.example"
	pass := (&Engine{opt: Options{DatabaseURL: "slow"}}).inPass(t.Context())
	began := time.Now()
	ctx, cancel := whileAnswers(pass, 2*time.Second, time.Minute)
	defer cancel()
	for range 5 {
		time.Sleep(600 * time.Millisecond)
		noteAnswer(ctx, name, began, nil)
	}
	if ctx.Err() != nil {
		t.Fatal("it ended between two answers")
	}
	<-ctx.Done()
	if context.Cause(ctx) != errQuiet || !cutShort(ctx) || time.Since(began) > 30*time.Second {
		t.Fatal("it waits on without an answer: ", context.Cause(ctx), time.Since(began))
	}
	noteAnswer(ctx, name, began, nil)
	if ctx.Err() == nil {
		t.Fatal("an answer that is too late starts it again")
	}
	most, cancel := whileAnswers(pass, time.Minute, 100*time.Millisecond)
	defer cancel()
	<-most.Done()
	if most.Err() != context.DeadlineExceeded {
		t.Fatal(most.Err())
	}
	gone, stop := context.WithCancel(t.Context())
	if stop(); cutShort(gone) {
		t.Fatal("a server that stays open counts as a pass")
	}
}

// A provider can replace a sign-in when it is used. The answer is kept, also
// when the time of a pass is up meanwhile.
func TestRenewedSignInIsNotLost(t *testing.T) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		time.Sleep(600 * time.Millisecond)
		w.Write([]byte(`{"access_token":"a","refresh_token":"new","expires_in":3600}`))
	}))
	defer s.Close()
	a := &Engine{opt: Options{MailAddresses: map[string]string{"microsoft": s.URL}}}
	ctx, cancel := context.WithTimeout((&Engine{}).inPass(t.Context()), 200*time.Millisecond)
	defer cancel()
	p := mailMakerOf("microsoft")
	got, e := a.askToken(ctx, p, &mailApp{Client: "c"}, "s", url.Values{})
	if e != nil || got.Refresh != "new" {
		t.Fatal("the new sign-in is lost: ", got, e)
	}
	if _, e = a.askToken(ctx, p, &mailApp{Client: "c"}, "s", url.Values{}); e == nil || asked.Load() != 1 {
		t.Fatal("it asks after its time is up")
	}
}

// Two passes of one workspace at once share nothing in memory.
func TestPassesAtOnceShareNoMemory(t *testing.T) {
	open := func() *Engine { return &Engine{opt: Options{DatabaseURL: "at once"}, db: &database{schema: "x."}} }
	a, b := open(), open()
	first, second := a.outsideMemory(), b.outsideMemory()
	if first == second || a.outsideMemory() != first {
		t.Fatal("two passes have the same memory, or one has two")
	}
	b.leaveOutside()
	if b.outsideMemory() == first {
		t.Fatal("one gives back what another has")
	}
	a.leaveOutside()
	if b.outsideMemory() != first {
		t.Fatal("the next pass knows nothing of the last one")
	}
	b.leaveOutside()
}

// Two companies that took all the time to open still have a turn, and only one.
func TestSlowCompaniesHaveATurn(t *testing.T) {
	g := &group{}
	if g.begins(); g.late() || g.started {
		t.Fatal("a server that stays open has no end")
	}
	g.until = time.Now().Add(-time.Minute)
	if g.begins(); g.late() || time.Until(g.until) > outsideTurn {
		t.Fatal("they have no turn")
	}
	g.until = time.Now().Add(-time.Minute)
	if g.begins(); !g.late() {
		t.Fatal("their turn has no end")
	}
}
