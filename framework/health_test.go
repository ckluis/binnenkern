package binnenkern

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFaultsOfADay(t *testing.T) {
	f, now := &faultWatch{}, time.Now()
	for _, ago := range []int{48, 30, 24, 23, 5, 0, 0} {
		f.add("north", now.Add(-time.Duration(ago)*time.Hour))
	}
	if n := f.count("north", now); n != 4 {
		t.Fatal(n)
	}
	if n := f.count("north", now.Add(25*time.Hour)); n != 0 {
		t.Fatal(n)
	}
	if n := f.count("south", now); n != 0 {
		t.Fatal(n)
	}
}

func TestFaultsAreSeen(t *testing.T) {
	f, of := &faultWatch{}, func() string { return "north" }
	ask := func(h http.HandlerFunc) (trouble any) {
		defer func() { trouble = recover() }()
		f.watch(h, httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), of)
		return nil
	}
	ask(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("fine")) })
	ask(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 404) })
	ask(func(w http.ResponseWriter, r *http.Request) {
		if http.NewResponseController(w).Flush() != nil {
			t.Error("a page that listens cannot send")
		}
	})
	// Somebody who goes away is no fault, and nothing swallows a panic.
	if ask(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }) != http.ErrAbortHandler {
		t.Fatal("lost a panic")
	}
	if n := f.count("north", time.Now()); n != 0 {
		t.Fatal(n)
	}
	ask(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(103); w.WriteHeader(502) })
	if ask(func(http.ResponseWriter, *http.Request) { panic("broken") }) != "broken" {
		t.Fatal("lost a panic")
	}
	if n := f.count("north", time.Now()); n != 2 {
		t.Fatal(n)
	}
}

func TestKeptReportsGrowOld(t *testing.T) {
	p := KeptReports(time.Minute)
	for tenant, ago := range map[string]time.Duration{"north": 0, "south": time.Hour} {
		if e := p.publish(t.Context(), &TenantReport{Tenant: tenant, At: time.Now().Add(-ago)}); e != nil {
			t.Fatal(e)
		}
	}
	all, e := p.reports(t.Context(), []string{"north", "south", "west"})
	if e != nil || len(all) != 2 || all["north"].Stale || !all["south"].Stale {
		t.Fatal(all, e)
	}
	p.Close()
}

func TestHealthInWords(t *testing.T) {
	if (*Health)(nil).issues() != nil || (&Health{Room: 89}).issues() != nil {
		t.Fatal("something is wrong with nothing")
	}
	if n := len((&Health{EmailsFailed: 1, RunsFailed: 2, SchedulesFailed: 3, Room: 90}).issues()); n != 4 {
		t.Fatal(n)
	}
}
