package binnenkern

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Many workspaces can wait for the same server, such as that of the payment
// provider. A maintenance pass visits them one by one, so a server that says
// nothing would cost each of them its whole time. After one of them waited for
// nothing, the others leave that server alone for a while. Then one asks again.

// longestSilence is how long nobody asks a server that keeps saying nothing.
const longestSilence = 10 * time.Minute

type silence struct {
	until time.Time
	times int
}

var hushed = struct {
	sync.Mutex
	of map[string]silence
}{of: map[string]silence{}}

type passMark struct{}

// inPass marks what a maintenance pass asks of others. A server that stays open
// waits for nobody else, so it asks as always.
func inPass(ctx context.Context) context.Context { return context.WithValue(ctx, passMark{}, true) }

// noteAnswer is told how a question to a server went that was asked at began.
// Any answer counts, also a refusal.
func noteAnswer(ctx context.Context, server string, began time.Time, e error) {
	if ctx.Value(passMark{}) == nil {
		return
	}
	hushed.Lock()
	defer hushed.Unlock()
	if e == nil {
		delete(hushed.of, server)
		return
	}
	// One that refuses a connection does so at once and holds up nobody, and a
	// pass that was stopped says nothing about the server.
	if time.Since(began) < outsideTurn/2 || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	x := hushed.of[server]
	if x.times > 0 && began.Before(x.until) && x.until.Sub(time.Now()) > probeFor {
		return // Several asked at the same time.
	}
	x.times++
	x.until = time.Now().Add(min(longestSilence, time.Minute<<min(x.times, 10)))
	hushed.of[server] = x
}

// probeFor is how long the others wait for the one that asks again.
const probeFor = 30 * time.Second

// saysNothing tells whether to leave a server alone now. Whoever hears no after
// a silence is the one that asks.
func saysNothing(ctx context.Context, server string) bool {
	if ctx.Value(passMark{}) == nil {
		return false
	}
	hushed.Lock()
	defer hushed.Unlock()
	x, ok := hushed.of[server]
	if !ok {
		return false
	}
	now := time.Now()
	if now.Before(x.until) {
		return true
	}
	x.until = now.Add(probeFor)
	hushed.of[server] = x
	return false
}
