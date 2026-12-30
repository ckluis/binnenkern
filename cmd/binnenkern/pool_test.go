package main

import (
	"context"
	"errors"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBoundedFleet(t *testing.T) {
	hosts := map[string]deployment{"a.test": {Tenant: "a", MaxResidentRows: 100}, "b.test": {Tenant: "b", MaxResidentRows: 100}}
	p, e := newPool(hosts, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	var opens, closed atomic.Int32
	p.load = func(h string, d deployment) (http.Handler, func(), error) {
		opens.Add(1)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(h)) }), func() { closed.Add(1) }, nil
	}
	run := func(host string) int {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequest("GET", "http://"+host+"/", nil))
		if w.Code == 200 && w.Body.String() != host {
			t.Error("wrong tenant")
		}
		return w.Code
	}
	if run("unknown.test") != 404 || opens.Load() != 0 {
		t.Fatal("unknown host loaded")
	}
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if run("a.test") != 200 {
				t.Error("same-host contention")
			}
		})
	}
	wg.Wait()
	busy := p.acquire(t.Context(), "a.test", hosts["a.test"])
	if busy == nil || run("b.test") != 503 || closed.Load() != 0 || opens.Load() != 1 {
		t.Fatal("busy slot stolen")
	}
	busy.users--
	if run("b.test") != 200 || closed.Load() != 1 || opens.Load() != 2 {
		t.Fatal("idle eviction")
	}
	p.live["b.test"].close()
	hosts["a.test"] = deployment{Tenant: "b", MaxResidentRows: 10}
	if _, err := newPool(hosts, 1, nil); err == nil {
		t.Fatal("duplicate tenant accepted")
	}
	hosts["a.test"] = deployment{Tenant: "a"}
	if _, err := newPool(hosts, 1, nil); err == nil {
		t.Fatal("missing row limit accepted")
	}
}

func TestFleetDatabases(t *testing.T) {
	hosts := map[string]deployment{}
	for _, name := range []string{"north", "south"} {
		key := "BK_POOL_" + strings.ToUpper(name)
		if os.Getenv(key) == "" {
			t.Skip("run tests/fleet.sh")
		}
		dir := "../../apps/fieldwork"
		file := filepath.Join(t.TempDir(), "members.json")
		if err := os.WriteFile(file, []byte(`[{"Login":"member","Secret":"`+name+`","User":1,"Role":"admin"}]`), 0600); err != nil {
			t.Fatal(err)
		}
		a, e := bk.Open(bk.Options{InitDatabase: true, Dir: dir, Tenant: name, DatabaseURL: os.Getenv(key), Password: "test"})
		if e != nil {
			t.Fatal(e)
		}
		a.Close()
		hosts[name+".test"] = deployment{Tenant: name, MaxResidentRows: 1000, Dir: dir, DatabaseEnv: key, IdentityFile: file}
	}
	p, e := newPool(hosts, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		for _, r := range p.live {
			r.close()
		}
	}()
	call := func(host, who, body string, status int, expect string) time.Duration {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "PATCH"
		}
		req := httptest.NewRequest(method, "http://"+host+".test/api/opportunities/100", strings.NewReader(body))
		req.SetBasicAuth("member", who)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		start := time.Now()
		p.ServeHTTP(w, req)
		elapsed := time.Since(start)
		if os.Getenv("BK_MEASURE") == "" {
			t.Log(host, method, w.Code, elapsed)
		}
		if w.Code != status || !strings.Contains(w.Body.String(), expect) {
			t.Fatalf("status %d expected %d %s", w.Code, status, expect)
		}
		return elapsed
	}
	call("north", "north", "", 200, "185000")
	call("north", "north", `{"opp_amount":192837,"opp_version":1}`, 200, "")
	call("south", "north", "", 401, "")
	call("south", "south", "", 200, "185000")
	p.sweep(context.Background())
	if len(p.live) != 1 || p.live["south.test"] == nil {
		t.Fatal("maintenance displaced hot tenant")
	}
	call("north", "north", "", 200, "192837")
	call("north", "north", "", 200, "192837")
	if os.Getenv("BK_MEASURE") != "" {
		var cold, warm []time.Duration
		for range 10 {
			for _, tenant := range []string{"south", "north"} {
				cold = append(cold, call(tenant, tenant, "", 200, "opp_amount"))
				warm = append(warm, call(tenant, tenant, "", 200, "opp_amount"))
			}
		}
		slices.Sort(cold)
		slices.Sort(warm)
		t.Logf("20 each, cold p50=%v p95=%v warm p50=%v p95=%v", cold[9], cold[18], warm[9], warm[18])
	}
	checkOperator(t, p)
	bad := hosts["south.test"]
	bad.DatabaseEnv = "BK_POOL_NORTH"
	hosts["south.test"] = bad
	call("south", "south", "", 503, "")
	call("north", "north", "", 200, "192837")
}

// Somebody downloads something large while the workspace is stopped and started
// again. The others get in, and the old engine closes.
func TestStoppedWhileBusy(t *testing.T) {
	hosts := map[string]deployment{"a.test": {Tenant: "a", MaxResidentRows: 100}}
	p, e := newPool(hosts, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	var opens, closed atomic.Int32
	var stopped atomic.Bool
	in, out := make(chan bool), make(chan bool)
	p.load = func(string, deployment) (http.Handler, func(), error) {
		opens.Add(1)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/slow" {
				close(in)
				<-out
				return
			}
			if r.Context().Err() != nil {
				http.Error(w, "over", 500)
			}
		}), func() { closed.Add(1) }, nil
	}
	p.shut = func(context.Context, string) bool { return stopped.Load() }
	get := func(path string) int {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequest("GET", "http://a.test"+path, nil))
		return w.Code
	}
	go get("/slow")
	<-in
	p.release(t.Context())
	if len(p.live) != 1 {
		t.Fatal("an open workspace was let go")
	}
	stopped.Store(true)
	p.sweep(t.Context())
	stopped.Store(false)
	for range 3 {
		if code := get("/"); code != 200 {
			t.Fatal("started again, and it answers ", code)
		}
	}
	p.leaving.Wait()
	if opens.Load() != 2 || closed.Load() != 1 {
		t.Fatal("the old engine still works: ", opens.Load(), closed.Load())
	}
	close(out)
	p.interval, p.pass = time.Minute, 20*time.Minute
	if p.every() != 21*time.Minute {
		t.Fatal(p.every())
	}
}

// A workspace that breaks while it opens is tried again later.
func TestBrokenOpening(t *testing.T) {
	p, e := newPool(map[string]deployment{"a.test": {Tenant: "a", MaxResidentRows: 100}}, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	broken := true
	p.load = func(string, deployment) (http.Handler, func(), error) {
		if broken {
			panic("broken")
		}
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), func() {}, nil
	}
	get := func() int {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, httptest.NewRequest("GET", "http://a.test/", nil))
		return w.Code
	}
	if code := get(); code != 503 {
		t.Fatal(code)
	}
	broken = false
	clear(p.retry)
	if code := get(); code != 200 {
		t.Fatal(code)
	}
}

// A pass ends soon after somebody stops the workspace, and that is no fault.
func TestPassEndsWithTheWorkspace(t *testing.T) {
	p := &tenantPool{}
	var stopped atomic.Bool
	p.shut = func(context.Context, string) bool { return stopped.Load() }
	fault := errors.New("fault")
	if e := p.service(t.Context(), "a.test", func(context.Context) error { return fault }); e != fault {
		t.Fatal(e)
	}
	if e := p.service(t.Context(), "a.test", func(ctx context.Context) error {
		stopped.Store(true)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Second):
			t.Error("the pass goes on")
			return nil
		}
	}); e != nil {
		t.Fatal(e)
	}
}
