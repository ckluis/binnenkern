package binnenkern

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"
)

// Many workspaces can need the same server, such as that of the payment
// provider. A maintenance pass visits them one by one, so a server that says
// nothing would cost each of them its whole time. When two workspaces waited
// for nothing, the others still ask, but wait only a moment for a first answer.
// One of them in a minute waits as long as always, so that a slow server is
// noticed too. Any answer ends the hurry, and so does some time.

const (
	// hurriedFor is how long a workspace waits for the first answer of a server
	// that said nothing to two others.
	hurriedFor = time.Second
	// patientEach is how often one of them waits its whole time all the same.
	patientEach = time.Minute
	// hushedFor is how long that lasts, and how far apart the two can be.
	hushedFor = 10 * time.Minute
)

// silence is when each workspace last waited for nothing, and until when others
// hurry. Tried is when each had its whole time meanwhile, and last when any had.
type silence struct {
	missed, tried map[string]time.Time
	until, last   time.Time
}

var hushed = struct {
	sync.Mutex
	of map[string]*silence
}{of: map[string]*silence{}}

type (
	passMark  struct{}
	hurryMark struct{}
	heardMark struct{}
)

// errQuiet is why the time to ask a server in ended early. Nobody reads it.
var errQuiet error = saidNothing{}

type saidNothing struct{}

func (saidNothing) Error() string { return "the server says nothing" }

// patient tells whether a workspace gets its whole time all the same. They take
// turns, because a server can be silent to one of them only.
func (x *silence) patient(who string, now time.Time) bool {
	if now.Sub(x.tried[who]) < outsideTurn {
		return true // Its other questions go along.
	}
	if now.Sub(x.last) < patientEach || now.Sub(x.tried[who]) < hushedFor {
		return false
	}
	x.tried[who], x.last = now, now
	return true
}

// inPass marks what a maintenance pass asks of others for a workspace. A server
// that stays open waits for nobody else, so it asks as always.
func (a *Engine) inPass(ctx context.Context) context.Context {
	return context.WithValue(ctx, passMark{}, a.opt.DatabaseURL)
}

// noteAnswer is told how a question to a server went that was asked at began.
// Any answer counts, also a refusal.
func noteAnswer(ctx context.Context, server string, began time.Time, e error) {
	who, ok := ctx.Value(passMark{}).(string)
	if !ok {
		return
	}
	hushed.Lock()
	defer hushed.Unlock()
	if e == nil {
		delete(hushed.of, server)
		if heard, ok := ctx.Value(heardMark{}).(func()); ok {
			heard()
		}
		return
	}
	// One that refuses a connection does so at once and holds up nobody. Whoever
	// hurried does not know, and a pass that was stopped does not either.
	if time.Since(began) < outsideTurn/2 || ctx.Value(hurryMark{}) != nil || errors.Is(ctx.Err(), context.Canceled) && context.Cause(ctx) != errQuiet {
		return
	}
	now := time.Now()
	maps.DeleteFunc(hushed.of, func(_ string, x *silence) bool {
		maps.DeleteFunc(x.missed, func(_ string, at time.Time) bool { return now.Sub(at) > hushedFor })
		return len(x.missed) == 0 && now.After(x.until)
	})
	x := hushed.of[server]
	if x == nil {
		x = &silence{missed: map[string]time.Time{}, tried: map[string]time.Time{}}
		hushed.of[server] = x
	}
	x.last = now // The next that waits this long comes a while after this one.
	if x.missed[who] = now; len(x.missed) > 1 {
		x.until = now.Add(hushedFor)
	}
}

// cutShort tells whether the time of a pass ended before the answer came. That
// says nothing about what was asked, so it stays due for the next pass.
func cutShort(ctx context.Context) bool {
	return ctx.Value(passMark{}) != nil && ctx.Err() != nil
}

// saysNothing tells whether two workspaces just waited for a server in vain.
func saysNothing(ctx context.Context, server string) bool {
	if ctx.Value(passMark{}) == nil {
		return false
	}
	hushed.Lock()
	defer hushed.Unlock()
	x := hushed.of[server]
	return x != nil && time.Now().Before(x.until)
}

// hurried gives the time to ask a server in. Short tells that it is only a
// moment, unless the server answers in it.
func hurried(ctx context.Context, server string) (out context.Context, cancel func(), short bool) {
	if !saysNothing(ctx, server) {
		return ctx, func() {}, false
	}
	hushed.Lock()
	x := hushed.of[server]
	whole := x == nil || x.patient(ctx.Value(passMark{}).(string), time.Now())
	hushed.Unlock()
	if whole {
		return ctx, func() {}, false
	}
	out, end := context.WithCancelCause(context.WithValue(ctx, hurryMark{}, true))
	wait := time.AfterFunc(hurriedFor, func() {
		if saysNothing(ctx, server) {
			end(errQuiet)
		}
	})
	return out, func() { wait.Stop(); end(nil) }, true
}

// whileAnswers gives time that goes on as long as others answer: each is how
// long the next answer can take, and most is the end for all of them.
func whileAnswers(ctx context.Context, each, most time.Duration) (context.Context, func()) {
	ctx, stop := context.WithTimeout(ctx, most)
	ctx, end := context.WithCancelCause(ctx)
	wait := time.AfterFunc(each, func() { end(errQuiet) })
	// An answer that comes too late does not start it again.
	heard := func() {
		if wait.Stop() {
			wait.Reset(each)
		}
	}
	return context.WithValue(ctx, heardMark{}, heard), func() { wait.Stop(); end(nil); stop() }
}
