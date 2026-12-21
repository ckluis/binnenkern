package main

import (
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"time"
)

func main() {
	o := bk.Options{Dir: os.Args[1], DatabaseURL: os.Args[2], InitDatabase: true, CheckOnly: true, Password: "test"}
	a, e := bk.Open(o)
	if e != nil {
		panic(e)
	}
	a.Close()
	o.InitDatabase = false
	o.CheckOnly = false
	o.DisableObservation = os.Getenv("BK_BENCH_OFF") == "1"
	a, e = bk.Open(o)
	if e != nil {
		panic(e)
	}
	defer a.Close()
	h := a.Handler()
	if os.Getenv("BK_BENCH_MIXED") == "1" {
		mixed(h)
		return
	}
	var times []time.Duration
	for i := 1; i <= 23; i++ {
		r := httptest.NewRequest("PATCH", "http://localhost/api/opportunities/100", strings.NewReader(fmt.Sprintf(`{"opp_version":%d,"opp_amount":%d}`, i, 190000+i)))
		r.SetBasicAuth("demo", "test")
		r.Header.Set("Content-Type", "application/json")
		if os.Getenv("BK_BENCH_EVENT") == "1" {
			r.Method = "POST"
			r.URL.Path = "/api/actions/log_call"
			r.RequestURI = r.URL.RequestURI()
			body := fmt.Sprintf(`{"id":100,"version":%d,"message":"Sample call %d"}`, i, i)
			r.Body = io.NopCloser(strings.NewReader(body))
			r.ContentLength = int64(len(body))
		}
		w := httptest.NewRecorder()
		t := time.Now()
		h.ServeHTTP(w, r)
		elapsed := time.Since(t)
		if w.Code != 200 {
			panic(w.Body.String())
		}
		if i > 3 {
			times = append(times, elapsed)
		}
	}
	slices.Sort(times)
	fmt.Println("median", (times[9]+times[10])/2, "range", times[0], times[19])
}

// Two independent writers contend with six readers against the same workspace.
func mixed(h http.Handler) {
	type point struct {
		write bool
		d     time.Duration
	}
	results := make(chan point, 800)
	ready := make(chan struct{})
	for worker := 0; worker < 8; worker++ {
		go func() {
			<-ready
			for i := 1; i <= 100; i++ {
				method, url, body := "GET", "http://localhost/api/opportunities/100", ""
				if worker < 2 {
					method = "PATCH"
					url = fmt.Sprintf("http://localhost/api/opportunities/%d", 100+worker)
					body = fmt.Sprintf(`{"opp_version":%d,"opp_amount":%d}`, i, 190000+i)
				}
				r := httptest.NewRequest(method, url, strings.NewReader(body))
				r.SetBasicAuth("demo", "test")
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				at := time.Now()
				h.ServeHTTP(w, r)
				if w.Code != 200 {
					panic(w.Body.String())
				}
				results <- point{worker < 2, time.Since(at)}
			}
		}()
	}
	start := time.Now()
	close(ready)
	var reads, writes []time.Duration
	for i := 0; i < 800; i++ {
		p := <-results
		if p.write {
			writes = append(writes, p.d)
		} else {
			reads = append(reads, p.d)
		}
	}
	slices.Sort(reads)
	slices.Sort(writes)
	fmt.Printf("800 calls %v read p95=%v write p95=%v\n", time.Since(start), reads[569], writes[189])
}
