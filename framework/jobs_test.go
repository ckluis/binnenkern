package binnenkern

import (
	"path/filepath"
	"testing"
	"time"
)

func TestRestartJob(t *testing.T) {
	for _, started := range []bool{false, true} {
		o := Options{Dir: "../apps/dispatch", File: filepath.Join(t.TempDir(), "store.json")}
		load := func() *Engine {
			a, e := Open(o)
			if e != nil {
				t.Fatal(e)
			}
			return a
		}
		a := load()
		a.mu.Lock()
		_, err := a.runAction("dispatch", Row{"id": 401.0, "version": 1.0, "ord_tec_owner_fk": 2.0}, true)
		if err == nil && started {
			_, err = a.runAction("start", Row{"id": 401.0, "version": 2.0}, true)
		}
		a.mu.Unlock()
		a.Close()
		if err != nil {
			t.Fatal(err)
		}
		a = load()
		a.tick(time.Now().Add(time.Hour))
		a.Close()
		a = load()
		a.tick(time.Now().Add(2 * time.Hour))
		a.Close()
		want := "done"
		if started {
			want = "skipped"
		}
		if len(a.state.Jobs) != 1 || a.state.Jobs[0].Status != want || a.state.Jobs[0].Attempts != 1 || a.state.find("orders", 401)["alert"] != !started {
			t.Fatalf("unexpected job %+v", a.state.Jobs)
		}
	}
}

func TestWorkflowRollbackAndChangedTimer(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork", CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	a.config.Workflows["onboard"].Steps[0].Create.Values["tsk_usr_owner_fk"] = float64(999999)
	if _, e = a.runAction("win_deal", Row{"id": 100.0, "version": 1.0}, true); e == nil {
		t.Fatal("bad reference accepted")
	}
	if a.state.find("opportunities", 100)["stage"] != "proposal" || len(a.state.Runs) > 0 || len(a.state.Fired) > 0 {
		t.Fatal("partial workflow committed")
	}
	b, e := Open(Options{Dir: "../apps/dispatch", CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if _, e = b.runAction("dispatch", Row{"id": 401.0, "version": 1.0, "ord_tec_owner_fk": 2.0}, true); e != nil {
		t.Fatal(e)
	}
	b.config.Actions["escalate"].Set["ord_priority"] = "normal"
	b.tick(time.Now().Add(time.Hour))
	if b.state.Runs[0].Status != "failed" || b.state.find("orders", 401)["alert"] != false {
		t.Fatal("changed delayed action executed")
	}
}

// What a sequence does at the click of a person is theirs. What it does later
// by the clock happened by itself.
func TestClicked(t *testing.T) {
	start := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	a := &Engine{state: State{Runs: []Run{{ID: 1, Actor: 4, Started: start}}}}
	event := func(after time.Duration, run int) Row {
		return Row{"run": float64(run), "at": start.Add(after).Format(time.RFC3339Nano)}
	}
	for _, c := range []struct {
		after  time.Duration
		run    int
		person int
		want   bool
	}{
		{0, 1, 4, true}, {59 * time.Second, 1, 4, true}, {time.Minute, 1, 4, false}, {24 * time.Hour, 1, 4, false},
		{24 * time.Hour, 1, 5, true}, {0, 1, 0, false}, {time.Hour, 0, 4, true}, {time.Hour, 2, 4, true},
	} {
		if got := a.clicked(event(c.after, c.run), c.person); got != c.want {
			t.Errorf("%v after run %d for person %d: %v", c.after, c.run, c.person, got)
		}
	}
}
