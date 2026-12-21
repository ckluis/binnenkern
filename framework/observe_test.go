package binnenkern

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestObservation(t *testing.T) {
	dsn := os.Getenv("BK_OBS_DATABASE")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	o := Options{Dir: "../apps/fieldwork", InitDatabase: true, Tenant: "acme", DatabaseURL: dsn, Release: "pilot", Identities: []Identity{{Login: "viewer", Secret: "test1", Role: "admin", User: 1, Replay: true}, {Login: "owner", Secret: "test2", Role: "admin", User: 1}, {Login: "staff", Secret: "test3", Role: "rep", User: 1}}}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	a.Close()
	o.InitDatabase = false
	a, e = Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if a != nil {
			a.Close()
		}
	}()
	ns := a.db.schema
	exec := func(query string) {
		t.Helper()
		if _, e := a.db.Exec(strings.ReplaceAll(query, "@", ns)); e != nil {
			t.Fatal(e)
		}
	}
	req := func(who int, path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		id := o.Identities[who]
		r.SetBasicAuth(id.Login, id.Secret)
		r.Header.Set("X-BK-Session", "not-a-raw-session-123")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %d expected %d %.250s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	wait := func(sql string, n int) {
		t.Helper()
		var v int
		for i := 0; i < 60; i++ {
			if err := a.db.QueryRow(strings.ReplaceAll(sql, "@", ns)).Scan(&v); err != nil {
				t.Fatal(err)
			}
			if v == n {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("got %d want %d, drops %d", v, n, a.rec.dropped.Load())
	}
	const frame = `{"Kind":"click","Target":"button","X":32,"Y":44,"Boxes":[[2,1,2,3,4]]}`
	const send = "/observe/capture"
	req(0, send, frame, 403)
	exec("UPDATE @obs_control SET replay_enabled=true,live_enabled=true")
	req(0, send, `{"Kind":"click","Target":"button","label":"private"}`, 422)
	req(0, send, frame, 202)
	req(2, "/observe", "", 403)
	req(2, "/help?q=privateCustomer", "", 200)
	req(0, "/opportunities", "", 200)
	for i := 0; i < 2; i++ {
		req(0, "/api/actions/win_deal", `{"id":100,"version":5500}`, 409)
	}
	req(0, "/feedback", `{"level":"workflow","target":"unlisted","message":"privateCustomer"}`, 200)
	req(0, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"act_win_deal","arguments":{"id":100,"version":999}}}`, 200)
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 1)
	wait("SELECT count(*) FROM @obs_event WHERE feedback>0", 1)
	wait("SELECT count(*) FROM @obs_event WHERE body->>'Surface'='mcp' AND body->>'Outcome'='conflict'", 1)
	wait("SELECT count(*) FROM @obs_event WHERE body::text LIKE '%privateCustomer%' OR body::text LIKE '%not-a-raw-session%'", 0)
	var d evidence
	if err := json.Unmarshal([]byte(req(0, "/api/observe?view=sessions&feedback=1", "", 200)), &d); err != nil || len(d.Session) != 24 || d.Draft == nil || d.Draft.Tool != "act_win_deal" || len(d.Logs) < 4 {
		t.Fatalf("correlation %+v %v", d, err)
	}
	for _, v := range views {
		page := req(0, "/observe/"+v, "", 200)
		if !strings.Contains(page, "</html>") {
			t.Fatalf("template %s: %.250s", v, page)
		}
	}
	if !strings.Contains(req(0, "/observe/friction", "", 200), "action:win_deal") {
		t.Fatal("friction")
	}
	f := "/observe/frames?session=" + d.Session
	req(1, f, "", 403)
	req(2, f, "", 403)
	expect := func(show bool) {
		t.Helper()
		s := req(0, f+"&live=1", "", 200)
		if strings.Contains(s, "click") != show {
			t.Fatalf("live %t %s", show, s)
		}
	}
	expect(true)
	grant := `{"Op":"grant","Ticket":"case25","Resource":"opportunities","Record":100,"Minutes":5,"Operator":"casey","Session":"` + d.Session + `"}`
	req(1, "/api/operator", grant, 403)
	var approval struct{ Grant int64 }
	if json.Unmarshal([]byte(req(0, "/api/operator", grant, 200)), &approval) != nil || approval.Grant == 0 {
		t.Fatal("grant")
	}
	checkCase := func(want int) {
		t.Helper()
		c := fleetCall{Tenant: "acme", Operator: "casey", Grant: approval.Grant, Op: "support"}
		if err := a.operate(t.Context(), &c); err != nil || len(c.Record.Frames) != want {
			t.Fatalf("case frames %v %v", err, c.Record)
		}
	}
	checkCase(1)
	req(0, send, frame, 202)
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 2)
	checkCase(1)
	if other := os.Getenv("BK_OBS_SECOND"); other != "" {
		south := o
		south.Tenant = "south"
		south.DatabaseURL = other
		south.InitDatabase = true
		b, err := Open(south)
		if err != nil {
			t.Fatal(err)
		}
		b.Close()
		south.InitDatabase = false
		b, err = Open(south)
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		if _, err = b.db.Exec("UPDATE " + b.db.schema + "obs_control SET store_seconds=7200,use_seconds=120,sample_percent=10"); err != nil {
			t.Fatal(err)
		}
		p, err := b.replayPolicy(t.Context())
		if err != nil || p.Enabled || p.Live || p.StoreSeconds != 7200 || p.UseSeconds != 120 {
			t.Fatal("wrong contract", p, err)
		}
		fleet, err := Fleet(map[string]*Engine{"acme.test": a, "south.test": b})
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range []string{"acme.test", "south.test"} {
			r := httptest.NewRequest("GET", "https://"+host+f+"&live=1", nil)
			r.SetBasicAuth("viewer", "test1")
			w := httptest.NewRecorder()
			fleet.ServeHTTP(w, r)
			if w.Code != 200 || strings.Contains(w.Body.String(), "click") != (host == "acme.test") {
				t.Fatal("fleet isolation", host, w.Code, w.Body.String())
			}
		}
	}

	exec("UPDATE @obs_control SET live_enabled=false")
	expect(false)
	checkCase(0)
	if strings.Contains(req(0, f, "", 200), "click") {
		t.Fatal("recent historical frame")
	}
	exec("UPDATE @obs_event SET recorded=now()-interval '120 seconds' WHERE body ? 'Frame'")
	if !strings.Contains(req(0, f, "", 200), "click") {
		t.Fatal("historical frame missing")
	}
	exec("UPDATE @obs_control SET live_enabled=true,use_seconds=60")
	expect(false)
	checkCase(0)
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 2)
	checkCase(0)
	exec("UPDATE @obs_control SET use_seconds=3600")
	expect(false)
	checkCase(0)
	exec("UPDATE @obs_control SET use_seconds=60,store_seconds=60")
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 0)
	req(0, send, frame, 202)
	exec("UPDATE @obs_control SET live_enabled=false,replay_enabled=false")
	req(0, send, frame, 403)
	a.Close()
	a, e = Open(o)
	if e != nil {
		t.Fatal(e)
	}
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 0)
	wait("SELECT count(*) FROM @obs_event WHERE feedback=1", 1)
	req(0, "/feedback", `{"id":1,"status":"draft"}`, 200)
	if a.state.Checks[1].Tool != "act_win_deal" {
		t.Fatal("suggestion missing from regression suite")
	}
	if !strings.Contains(req(0, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"observe_friction","arguments":{}}}`, 200), "action:win_deal") {
		t.Fatal("MCP summary")
	}
	if strings.Contains(req(2, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200), "observe_health") {
		t.Fatal("unauthorized discovery")
	}
	exec("UPDATE @obs_control SET replay_enabled=true,live_enabled=true,sample_percent=0")
	req(0, send, frame, 403)
	exec("UPDATE @obs_control SET sample_percent=100")
	req(0, send, frame, 202)
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 1)
	// Exercise the same cleanup transaction as an application erasure.
	tx, err := a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err = a.cleanupSQL(t.Context(), tx, &cleanup{resource: "contacts", id: 201}); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	wait("SELECT count(*) FROM @obs_event WHERE body ? 'Frame'", 0)
	expect(false)
	checkCase(0)

}
