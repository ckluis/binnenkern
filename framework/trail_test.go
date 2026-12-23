package binnenkern

import (
	"os"
	"strings"
	"testing"
)

// Two processes share one database. Each must see the history the other one
// writes, a commit must store only what it adds, and a database of an earlier
// release must move over without losing an entry.
func TestHistoryRows(t *testing.T) {
	url := os.Getenv("BK_HISTORY_TEST_DATABASE")
	if url == "" {
		t.Skip("set BK_HISTORY_TEST_DATABASE")
	}
	o := Options{Dir: "../apps/fieldwork", DatabaseURL: url, InitDatabase: true}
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
	a, b := open(), open()
	do := func(x *Engine, f func() error) {
		t.Helper()
		done, e := x.beginDecision()
		if e != nil {
			t.Fatal(e)
		}
		defer done()
		if e = f(); e != nil {
			t.Fatal(e)
		}
	}
	count := func(where string) (n int) {
		t.Helper()
		if e := a.db.QueryRow("SELECT count(*) FROM " + a.db.schema + "history WHERE " + where).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return
	}
	same := func(x, y *Engine) {
		t.Helper()
		do(x, func() error { return nil })
		do(y, func() error { return nil })
		part := func(x *Engine) string {
			s, rows := x.state, map[string][]Row{}
			for _, r := range x.model {
				rows[r.Route] = s.all(r.Route)
			}
			return string(encode([]any{x.everyEvent(), s.Runs, s.Jobs, s.Fired, s.Revision, rows}))
		}
		if l, r := part(x), part(y); l != r {
			t.Fatalf("processes differ\n%.600s\n%.600s", l, r)
		}
	}
	id := num(a.state.all("contacts")[0]["id"])
	note := func(x *Engine, text string) {
		t.Helper()
		do(x, func() error {
			return x.batch(Row{"revision": float64(x.state.Revision), "changes": []any{map[string]any{"route": "contacts", "id": float64(id), "note": text}}})
		})
	}
	total := count("true")
	note(a, "First note")
	note(b, "Second note")
	if n := count("true"); n != total+2 {
		t.Fatalf("two notes stored %d entries", n-total)
	}
	same(a, b)
	// A name in a value of an entry goes when it turns private later.
	change := func(route string, id int, values Row) {
		t.Helper()
		do(b, func() error {
			r := b.resource(route)
			values[r.prefix()+"_version"] = b.state.find(route, id)["version"]
			_, e := b.write(*r, id, values, "")
			return e
		})
	}
	change("accounts", 2, Row{"acc_name": "Zelda Quist Foods"})
	if n := count("body->>'changes' LIKE '%Zelda Quist%'"); n != 1 {
		t.Fatalf("%d entries keep the new name", n)
	}
	change("contacts", id, Row{"con_name": "Zelda Quist"})
	if n := count("body::text LIKE '%Zelda Quist%'"); n != 0 {
		t.Fatalf("%d entries keep a name that is private now", n)
	}
	if n := count("body->>'changes' LIKE '%Harbor Foods%'"); n != 1 {
		t.Fatalf("%d entries keep the value from before", n)
	}
	same(a, b)
	// Winning an opportunity starts a workflow that creates a record.
	var deal Row
	for _, x := range a.state.all("opportunities") {
		if x["stage"] != "closedWon" && x["stage"] != "closedLost" && deal == nil {
			deal = x
		}
	}
	runs := len(a.state.Runs)
	do(b, func() error {
		_, e := b.write(*b.resource("opportunities"), num(deal["id"]), Row{"opp_version": deal["version"], "opp_stage": "closedWon"}, "")
		return e
	})
	same(a, b)
	if len(a.state.Runs) <= runs {
		t.Fatal("no workflow ran")
	}
	do(a, func() error {
		in := Row{"operation": "pseudonymize", "resource": "contacts", "id": float64(id)}
		plan, e := a.cleanupRequest(in)
		if e != nil {
			return e
		}
		in["confirm"], in["revision"] = plan["confirmation"], float64(num(plan["revision"]))
		if v, ok := plan["revision"].(int); ok {
			in["revision"] = float64(v)
		}
		_, e = a.cleanupRequest(in)
		return e
	})
	same(a, b)
	if n := count("body->>'text' LIKE '%note%' AND kind='event' AND body->>'id'='" + strings.TrimSpace(plain(float64(id))) + "' AND body->>'kind'='" + a.resource("contacts").Alias + "'"); n != 0 {
		t.Fatalf("%d erased notes are still stored", n)
	}
	reopened := open()
	same(a, reopened)
	reopened.Close()
	b.Close()

	// Put the database back into the layout of the earlier release.
	want := string(encode([]any{a.everyEvent(), a.state.Runs, a.state.Jobs, a.state.Fired}))
	revision := a.state.Revision
	old := a.state
	old.Events = a.everyEvent()
	old.Rows = nil
	ns := a.db.schema
	for _, step := range []struct {
		query string
		args  []any
	}{
		{"UPDATE " + ns + "registry SET meta=$1", []any{encode(old)}},
		{"DROP TABLE " + ns + "history", nil},
		{"UPDATE " + ns + "runtime_version SET version=2", nil},
	} {
		if _, e := a.db.Exec(step.query, step.args...); e != nil {
			t.Fatal(e)
		}
	}
	a.Close()

	// A check of a newer release leaves the database to the running server.
	o.CheckOnly = true
	if x, e := Open(o); e == nil {
		x.Close()
		t.Fatal("a check upgraded the database")
	} else if !strings.Contains(e.Error(), "earlier release") {
		t.Fatal(e)
	}
	o.CheckOnly = false
	a = open()
	defer a.Close()
	if got := string(encode([]any{a.everyEvent(), a.state.Runs, a.state.Jobs, a.state.Fired})); got != want {
		t.Fatalf("the upgrade changed the history\n%.600s\n%.600s", got, want)
	}
	if a.state.Revision != revision+1 {
		t.Fatal("processes of the earlier release would not notice the upgrade")
	}
	var meta string
	if e := a.db.QueryRow("SELECT meta FROM " + ns + "registry").Scan(&meta); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(meta, "events\": [{") || strings.Contains(meta, "runs") {
		t.Fatalf("history is still in the registry: %.300s", meta)
	}
	again := open()
	same(a, again)
	again.Close()
}
