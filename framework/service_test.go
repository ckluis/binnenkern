package binnenkern

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// Companies get their turn one after the other, also when opening them takes
// all the time of a pass. What failed waits for a change or the next day, and a
// pass that finds nothing saves nothing.
func TestParkedCompanies(t *testing.T) {
	dsn := os.Getenv("BK_SCHEDULES_TEST_DATABASE")
	if dsn == "" {
		t.Skip("run tests/lines.sh")
	}
	now := time.Now().UTC()
	dir := contracts(t, weekdays[now.Weekday()])
	for name, change := range map[string][2]string{
		"app.json":      {`"DefaultUser":1,`, `"DefaultUser":1,"Singles":["firm"],"Companies":{"Resource":"firm","Name":"frm_name","Shared":["users"]},`},
		"seed.json":     {`{"users"`, `{"firm":[{"id":1,"version":1,"name":"First"}],"users"`},
		"registry.json": {`[{"route":"users"`, `[{"route":"firm","table":"firm_frm","fields":[{"name":"frm_id","label":"id","type":"integer","description":"A field."},{"name":"frm_version","label":"version","type":"integer","description":"A field."},{"name":"frm_name","label":"name","type":"string","description":"A field."}]},{"route":"users"`},
	} {
		path := filepath.Join(dir, name)
		b, e := os.ReadFile(path)
		if e != nil || !strings.Contains(string(b), change[0]) {
			t.Fatal(name, e)
		}
		if e = os.WriteFile(path, []byte(strings.Replace(string(b), change[0], change[1], 1)), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	o := Options{Dir: dir, DatabaseURL: dsn, Tenant: "parked", InitDatabase: true, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
	open := func() *Engine {
		t.Helper()
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	open().Close()
	o.InitDatabase = false
	a := open()
	d := desk{t, a}
	d.post("boss", "/api/companies", `{"name":"North","word":"north"}`, 200)
	d.post("boss", "/api/companies", `{"name":"South","word":"south"}`, 200)
	// The fee of this contract is too low, so its schedule fails.
	d.post("boss", "/api/contracts", `{"ctr_name":"Free","ctr_status":"Active","ctr_every":"Month","ctr_next":"`+dayText(now)+`","ctr_amount":0}`, 200)
	a.Close()
	o.CheckOnly, o.HoldSchedules = true, false
	stand := func() string {
		a := open()
		defer a.Close()
		var out []string
		for _, ns := range []string{"bk_contracts", "bk_contracts__north", "bk_contracts__south"} {
			text := ""
			if e := a.db.QueryRow("SELECT (SELECT count(*) FROM " + ns + ".run_run WHERE run_status='Ran')||' '||(SELECT count(*) FROM " + ns + ".run_run WHERE run_status='Running')||' '||(SELECT coalesce(max(revision),0) FROM " + ns + ".commits)").Scan(&text); e != nil {
				t.Fatal(e)
			}
			out = append(out, text)
		}
		return strings.Join(out, ",")
	}
	did := func(text string) (n int) {
		for part := range strings.SplitSeq(text, ",") {
			if !strings.HasPrefix(part, "0 ") {
				n++
			}
		}
		return n
	}
	for i := range 2 {
		a := open()
		a.group = &group{main: a, members: map[string]*Engine{}, doors: map[string]http.Handler{}, retry: map[string]time.Time{}}
		if e := a.serveCompanies(t.Context(), time.Now().Add(-time.Second)); e != nil {
			t.Fatal(e)
		}
		if len(a.group.members) != 0 {
			t.Fatal("a company stays open")
		}
		a.Close()
		if n := did(stand()); n != i+1 {
			t.Fatalf("after pass %d %d companies had a turn: %s", i+1, n, stand())
		}
	}
	pass := func() {
		t.Helper()
		a := open()
		defer a.Close()
		if e := a.ServiceTenant(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	pass()
	was := stand()
	if did(was) != 3 || strings.Contains(was, " 1 ") {
		t.Fatal(was)
	}
	pass()
	pass()
	if is := stand(); is != was {
		t.Fatalf("a pass without work saves: %s, and it was %s", is, was)
	}
	over, cancel := context.WithCancel(t.Context())
	cancel()
	b := open()
	defer b.Close()
	if e := b.ServiceTenant(over); e == nil {
		t.Fatal("a pass that was ended says nothing")
	}
}

// A mail server that says nothing does not hold up the end of the work.
func TestMailEndsAtOnce(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		if c, e := l.Accept(); e == nil {
			cancel()
			io.Copy(io.Discard, c)
			c.Close()
		}
	}()
	start := time.Now()
	fault := &mailFault{}
	e = (&Mailer{Server: l.Addr().String(), Security: "none", From: "office@example.com"}).send(ctx, &letter{from: []string{"office@example.com"}, to: []string{"jo@example.com"}, raw: []byte("Hello")})
	if !errors.As(e, &fault) || !fault.again || time.Since(start) > 10*time.Second {
		t.Fatal(e, time.Since(start))
	}
}

// Somebody saves while others open an application with long lists.
func TestOpenWhileSomebodySaves(t *testing.T) {
	dsn := os.Getenv("BK_SCHEDULES_TEST_DATABASE")
	if dsn == "" {
		t.Skip("run tests/lines.sh")
	}
	o := Options{Dir: bureau(t), DatabaseURL: dsn, KeepRows: -1, InitDatabase: true, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
	x, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	x.Close()
	o.InitDatabase = false
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	d.post("boss", "/api/automations", `{"op":"service-save","name":"Chat","address":"https://chat.example.com/x"}`, 200)
	stop, saved := make(chan bool), make(chan bool)
	go func() {
		defer close(saved)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
				d.post("boss", "/api/jobs", `{"job_name":"More"}`, 200)
			}
		}
	}()
	o.CheckOnly, o.Trusted = true, true
	for range 25 {
		x, e := Open(o)
		if e != nil {
			t.Error(e)
			break
		}
		x.Close()
	}
	close(stop)
	<-saved
}

// An earlier release left a schedule that was finished as one that still runs.
// It ends without another run, and one that was broken off goes on.
func TestFinishedSchedulesStayFinished(t *testing.T) {
	dsn := os.Getenv("BK_SCHEDULES_TEST_DATABASE")
	if dsn == "" {
		t.Skip("run tests/lines.sh")
	}
	o := Options{Dir: contracts(t, weekdays[time.Now().UTC().Weekday()]), DatabaseURL: dsn, InitDatabase: true, HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}
	x, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	x.Close()
	o.InitDatabase = false
	add := func(a *Engine, name string) {
		t.Helper()
		desk{t, a}.post("boss", "/api/contracts", `{"ctr_name":"`+name+`","ctr_status":"Active","ctr_amount":50}`, 200)
	}
	// round opens the application, lets the schedules run and counts the reviews.
	round := func(name string) (reviews int, status string) {
		t.Helper()
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		defer a.Close()
		if name != "" {
			add(a, name)
		}
		for more := true; more; {
			if more, e = a.runSchedules(); e != nil {
				t.Fatal(e)
			}
		}
		if e = a.db.QueryRow("SELECT (SELECT count(*) FROM bk_contracts.review_rev WHERE rev_kind='week'),run_status FROM bk_contracts.run_run WHERE run_schedule='reviews' AND run_status<>'Resumed'").Scan(&reviews, &status); e != nil {
			t.Fatal(e)
		}
		return
	}
	if n, status := round("First"); n != 1 || status != "Ran" {
		t.Fatal(n, status)
	}
	db, e := sql.Open("pgx", dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	run := func(text string) {
		t.Helper()
		if r, e := db.Exec(text); e != nil {
			t.Fatal(text, e)
		} else if n, _ := r.RowsAffected(); n != 1 {
			t.Fatal(text, n)
		}
	}
	entry := "(SELECT run_id FROM bk_contracts.run_run WHERE run_schedule='reviews' AND run_status<>'Resumed')"
	var end int
	if e = db.QueryRow("SELECT max(revision) FROM bk_contracts.record_changes WHERE resource='runs' AND record_id=" + entry).Scan(&end); e != nil {
		t.Fatal(e)
	}
	// This is how the earlier release left it.
	before := func() {
		run(fmt.Sprintf("DELETE FROM bk_contracts.record_changes WHERE resource='runs' AND revision=%d", end))
		run("UPDATE bk_contracts.run_run SET run_status='Running',run_version=run_version-1 WHERE run_id=" + entry)
	}
	before()
	if n, status := round("Second"); n != 1 || status != "Ran" {
		t.Fatal("it ran again: ", n, status)
	}
	// Here it only noted that there was nothing to do for one record, and then
	// the server stopped.
	run("UPDATE bk_contracts.run_run SET run_status='Running' WHERE run_id=" + entry)
	run(fmt.Sprintf("INSERT INTO bk_contracts.history VALUES('fired','schedule/reviews/99/x',%d,'true')", end))
	if n, status := round(""); n != 2 || status != "Ran" {
		t.Fatal("what was broken off does not go on: ", n, status)
	}
}
