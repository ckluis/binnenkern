package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestRetry(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Header().Set("X-Checkpoint", "0")
			if calls.Load() >= 2 {
				fmt.Fprint(w, "[]")
			} else {
				fmt.Fprint(w, `[{"revision":10}]`)
			}
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
		}
	}))
	defer s.Close()
	d := t.TempDir()
	if drain(s.Client(), s.URL, d, "demo", "") == nil {
		t.Fatal("missed failed checkpoint")
	}
	if e := drain(s.Client(), s.URL, d, "demo", ""); e != nil {
		t.Fatal(e)
	}
	if save(d, 10, []byte("changed")) == nil {
		t.Fatal("overwrote revision")
	}
}
