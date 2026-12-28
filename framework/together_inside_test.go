package binnenkern

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

// Pages that follow each other without a moment in between do not keep a save
// from its turn.
func TestReadersLetASaveGoFirst(t *testing.T) {
	a := &Engine{}
	var people sync.WaitGroup
	done := make(chan struct{})
	for i := range 12 {
		people.Go(func() {
			time.Sleep(time.Duration(i) * time.Millisecond)
			if i == 0 {
				// One of them reads something long first.
				free, e := a.acquire(true)
				if e != nil {
					t.Error(e)
					return
				}
				time.Sleep(1500 * time.Millisecond)
				free()
			}
			for {
				select {
				case <-done:
					return
				default:
				}
				free, e := a.acquire(true)
				if e != nil {
					t.Error(e)
					return
				}
				time.Sleep(4 * time.Millisecond)
				free()
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	for range 10 {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		began := time.Now()
		if e := a.lockAfterReaders(ctx); e != nil {
			t.Fatal("after ", time.Since(began), ": ", e)
		}
		a.mu.Unlock()
		cancel()
	}
	// A save that is given up holds nobody up afterwards.
	free, e := a.acquire(true)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	if e := a.lockAfterReaders(ctx); e == nil || a.waited.Load() != nil {
		t.Error("given up: ", e)
	}
	cancel()
	free()
	close(done)
	people.Wait()
	// Somebody who reads already and looks again does not wait for ever.
	a.mu.RLock()
	saved := make(chan error)
	go func() {
		e := a.lockAfterReaders(t.Context())
		a.mu.Unlock()
		saved <- e
	}()
	for a.waited.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	a.letSaveGoFirst()
	a.mu.RLock()
	a.mu.RUnlock()
	a.mu.RUnlock()
	if e := <-saved; e != nil {
		t.Fatal(e)
	}
}

// Adding a company holds the first one and then the list of open ones. Whoever
// asks for an unknown company at that moment keeps nothing from it.
func TestUnknownCompanyWhileOneIsAdded(t *testing.T) {
	a := &Engine{}
	g := &group{main: a, members: map[string]*Engine{}, doors: map[string]http.Handler{}, retry: map[string]time.Time{}}
	a.mu.Lock()
	asked := make(chan error)
	go func() {
		_, _, e := g.member("nowhere")
		asked <- e
	}()
	for g.opening.TryLock() {
		g.opening.Unlock()
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	free := false
	for range 2000 {
		if free = g.mu.TryLock(); free {
			g.mu.Unlock()
			break
		}
		time.Sleep(time.Millisecond)
	}
	a.mu.Unlock()
	if e := <-asked; !free || e != missing {
		t.Fatal(free, e)
	}
	// It is not looked for again right away.
	if until := g.retry["nowhere"]; until.IsZero() {
		t.Fatal("nothing keeps it from being looked for again")
	}
	g.retry["nowhere"] = time.Now().Add(time.Hour)
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, _, e := g.member("nowhere"); e != missing {
		t.Fatal(e)
	}
}
