package binnenkern

import (
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"sync"
	"time"
)

// Many workspaces can need the same server, such as that of the payment
// provider. A maintenance pass visits them one by one, so a server that says
// nothing would cost each of them its whole time. When two workspaces waited
// for nothing, the others still ask, but do not wait long. Any answer ends
// that, and so does some time, because a server can also be slow.

const (
	// hurriedFor is how long a workspace waits for a server that said nothing to
	// two others.
	hurriedFor = 3 * time.Second
	// hushedFor is how long that lasts, and how far apart the two can be.
	hushedFor = 10 * time.Minute
)

// silence is when each workspace last waited for nothing, and until when others
// hurry.
type silence struct {
	missed map[string]time.Time
	until  time.Time
}

var hushed = struct {
	sync.Mutex
	of map[string]*silence
}{of: map[string]*silence{}}

type (
	passMark  struct{}
	hurryMark struct{}
)

// patient tells whether one gets its whole time all the same. Chance picks one
// in three, so that a slow server that does answer is reached in the end, and
// not all of them wait at the same pass.
var patient = func() bool { return rand.IntN(3) == 0 }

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
		return
	}
	// One that refuses a connection does so at once and holds up nobody. Whoever
	// hurried does not know, and a pass that was stopped does not either.
	if time.Since(began) < outsideTurn/2 || ctx.Value(hurryMark{}) != nil || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	now := time.Now()
	maps.DeleteFunc(hushed.of, func(_ string, x *silence) bool {
		maps.DeleteFunc(x.missed, func(_ string, at time.Time) bool { return now.Sub(at) > hushedFor })
		return len(x.missed) == 0 && now.After(x.until)
	})
	x := hushed.of[server]
	if x == nil {
		x = &silence{missed: map[string]time.Time{}}
		hushed.of[server] = x
	}
	if x.missed[who] = now; len(x.missed) > 1 {
		x.until = now.Add(hushedFor)
	}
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
// moment.
func hurried(ctx context.Context, server string) (out context.Context, cancel func(), short bool) {
	if !saysNothing(ctx, server) || patient() {
		return ctx, func() {}, false
	}
	out, cancel = context.WithTimeout(context.WithValue(ctx, hurryMark{}, true), hurriedFor)
	return out, cancel, true
}
