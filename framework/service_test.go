package binnenkern

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParkedTenant(t *testing.T) {
	dsn := os.Getenv("BK_POOL_JOBS")
	if dsn == "" {
		t.Skip("run tests/fleet.sh")
	}
	var deliveries atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { deliveries.Add(1); w.WriteHeader(204) }))
	defer server.Close()
	o := Options{Dir: "../apps/dispatch", Tenant: "parked", Password: "fixture", DatabaseURL: dsn, CheckOnly: true, InitDatabase: true, Destinations: map[string]Destination{"test": {server.URL, strings.Repeat("t", 32), server.Client().Transport}}}
	open := func() *Engine {
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		return a
	}
	open().Close()
	o.InitDatabase = false
	a := open()
	done, e := a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	_, e = a.runAction("dispatch", Row{"id": 401.0, "version": 1.0, "ord_tec_owner_fk": 2.0}, true)
	done()
	if e != nil || len(a.state.Jobs) != 1 {
		t.Fatal("dispatch", e)
	}
	done, e = a.beginDecision()
	if e != nil {
		t.Fatal(e)
	}
	s := a.state.clone()
	s.Jobs[0].Due = time.Now().Add(-time.Minute)
	e = a.commit(s)
	done()
	if e != nil {
		t.Fatal(e)
	}
	ns := a.db.schema
	for _, query := range []string{
		"INSERT INTO " + ns + "outbox(revision,destination,operation,resource,record_id,model) VALUES(1,'test','dispatch','orders',401,1)",
		"INSERT INTO " + ns + "obs_event VALUES(now(),'old','','test','v1',0,'{}',now()-interval '1 minute',now())",
	} {
		if _, e = a.db.Exec(query); e != nil {
			t.Fatal(e)
		}
	}
	a.Close()
	for range 2 {
		a = open()
		if e = a.ServiceTenant(t.Context()); e != nil {
			t.Fatal(e)
		}
		a.Close()
	}
	a = open()
	var expired int
	if e = a.db.QueryRow("SELECT count(*) FROM " + ns + "obs_event WHERE trace='old'").Scan(&expired); e != nil || expired != 0 {
		t.Fatal("expired observation", e)
	}
	if deliveries.Load() != 1 || len(a.state.Jobs) != 1 || a.state.Jobs[0].Status != "done" || a.state.Jobs[0].Attempts != 1 || a.state.find("orders", 401)["alert"] != true {
		t.Fatalf("delivery=%d jobs=%v", deliveries.Load(), a.state.Jobs)
	}
}
