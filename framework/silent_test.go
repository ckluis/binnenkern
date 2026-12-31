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

// After one workspace waited for nothing, the others leave a server alone until
// one of them asks again.
func TestServersThatSayNothing(t *testing.T) {
	const name = "silent.example"
	no, long := errors.New("no answer"), time.Now().Add(-time.Minute)
	ctx := inPass(t.Context())
	set := func(ago time.Duration) {
		hushed.Lock()
		x := hushed.of[name]
		x.until = time.Now().Add(-ago)
		hushed.of[name] = x
		hushed.Unlock()
	}
	rest := func() time.Duration {
		hushed.Lock()
		defer hushed.Unlock()
		return time.Until(hushed.of[name].until).Round(time.Minute)
	}
	noteAnswer(t.Context(), name, long, no) // Not a pass.
	noteAnswer(ctx, name, time.Now(), no)   // It refused at once.
	stopped, stop := context.WithCancel(ctx)
	stop()
	noteAnswer(stopped, name, long, no)
	if saysNothing(ctx, name) {
		t.Fatal("it is left alone without a reason")
	}
	noteAnswer(ctx, name, long, no)
	noteAnswer(ctx, name, long, no) // Asked at the same time.
	if !saysNothing(ctx, name) || rest() != 2*time.Minute {
		t.Fatal("asked again at once, or after ", rest())
	}
	if saysNothing(t.Context(), name) {
		t.Fatal("a server that stays open does not ask")
	}
	for _, want := range []time.Duration{4, 8, 10, 10} {
		set(time.Second)
		if saysNothing(ctx, name) || !saysNothing(ctx, name) {
			t.Fatal("not exactly one asks again")
		}
		if noteAnswer(ctx, name, long, no); rest() != want*time.Minute {
			t.Fatal(rest(), " and not ", want)
		}
	}
	noteAnswer(ctx, name, long, nil)
	if saysNothing(ctx, name) {
		t.Fatal("it answered, and is still left alone")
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
	ctx, cancel := context.WithTimeout(inPass(t.Context()), 200*time.Millisecond)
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
