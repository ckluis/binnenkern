package binnenkern_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// TestUpgradeStopped stops a change that rewrites records at every step, by
// killing the process or by cutting its connections. The database has to be as
// it was each time, and the change has to work afterwards. It ends with the
// same records as a change that holds all of them in memory.
//
// Set BK_STOP_TEST_DATABASE to an empty database. The test makes a few more
// next to it, with its name in front.
func TestUpgradeStopped(t *testing.T) {
	url := os.Getenv("BK_STOP_TEST_DATABASE")
	if url == "" {
		t.Skip("set BK_STOP_TEST_DATABASE")
	}
	if os.Getenv("BK_STOP_CHILD") != "" {
		stoppedChild(t, url)
		return
	}
	db := connect(t, url)
	var name string
	if e := db.QueryRow("SELECT current_database()").Scan(&name); e != nil {
		t.Fatal(e)
	}
	at := func(copy string) string { return strings.Replace(url, "/"+name, "/"+copy, 1) }
	fresh := func(from, to string) string {
		t.Helper()
		c := connect(t, at("postgres"))
		for _, stmt := range []string{"DROP DATABASE IF EXISTS " + to + " WITH (FORCE)", "CREATE DATABASE " + to + " TEMPLATE " + from} {
			if _, e := c.Exec(stmt); e != nil {
				t.Fatal(e)
			}
		}
		t.Cleanup(func() { connect(t, at("postgres")).Exec("DROP DATABASE IF EXISTS " + to + " WITH (FORCE)") })
		return at(to)
	}

	// Orders with parts that fall due, one of which has a part too many. The
	// change removes that one, adds accounts and rewrites the rest.
	dir, next := books(t)
	due(t, dir)
	o := bk.Options{Dir: dir, DatabaseURL: url, InitDatabase: true, KeepRows: -1}
	a, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	s := &suite{t, a.Handler(), ""}
	for range 5 {
		s.do("POST", "/api/orders", before, 200)
	}
	a.Close()
	if _, e = db.Exec("INSERT INTO bk_books.due_due SELECT 90,1,due_sor_fk,2,5,5,due_day FROM bk_books.due_due WHERE due_sor_fk=2"); e != nil {
		t.Fatal(e)
	}
	db.Close()
	next(2.5)

	run := func(url, how string, step int, keep string) string {
		t.Helper()
		c := exec.Command(os.Args[0], "-test.run", "^TestUpgradeStopped$", "-test.v")
		c.Env = append(os.Environ(), "BK_STOP_TEST_DATABASE="+url, "BK_STOP_CHILD="+dir, "BK_STOP_HOW="+how, "BK_STOP_AT="+strconv.Itoa(step), "BK_STOP_KEEP="+keep)
		out, e := c.CombinedOutput()
		if killed := strings.Contains(fmt.Sprint(e), "killed"); how == "kill" && !killed || how != "kill" && e != nil {
			t.Fatalf("%s at step %d: %v\n%s", how, step, e, out)
		}
		return string(out)
	}
	whole := fresh(name, name+"_whole")
	run(whole, "", 0, "all")
	parts := fresh(name, name+"_parts")
	said := run(parts, "", 0, "")
	want := contents(t, parts, false)
	if other := contents(t, whole, false); !maps.Equal(want, other) {
		t.Fatalf("in parts and in one go differ: %s", differ(want, other))
	}
	c := connect(t, parts)
	var n int
	if e = c.QueryRow("SELECT count(*) FROM bk_books.record_changes WHERE body->>'removed'='true' AND resource='dues'").Scan(&n); e != nil || n != 1 {
		t.Fatal("the part too many should be gone", n, e)
	}
	c.Close()
	var steps []string
	for line := range strings.Lines(said) {
		if _, what, ok := strings.Cut(line, "step: "); ok {
			steps = append(steps, strings.TrimSpace(what))
		}
	}
	if len(steps) < 20 || !slices.Contains(steps, "put away") || !slices.Contains(steps, "store") {
		t.Fatalf("the change took only these steps: %v", steps)
	}
	was := contents(t, at(name), true)
	copied := fresh(name, name+"_stop")
	for i, what := range steps {
		how := []string{"kill", "cut"}[i%2]
		if what == "commit" || what == "done" || what == "begin" {
			how = "kill"
		}
		run(copied, how, i+1, "")
		now := contents(t, copied, true)
		if what == "done" || how == "cut" {
			// After a cut the same process tried again. PostgreSQL does not give the
			// number of a failed version again.
			got, want := contents(t, copied, false), maps.Clone(want)
			for _, m := range []map[string]string{got, want} {
				maps.DeleteFunc(m, func(table, _ string) bool { return strings.HasPrefix(table, "kern.") || table == "bk_books.commits" })
			}
			if !maps.Equal(got, want) {
				t.Fatalf("%s at step %d (%s), then the change: %s", how, i+1, what, differ(got, want))
			}
			copied = fresh(name, name+"_stop")
			continue
		}
		if !maps.Equal(was, now) {
			t.Fatalf("%s at step %d (%s) changed the database: %s", how, i+1, what, differ(was, now))
		}
	}
	t.Logf("%d steps", len(steps))
}

// stoppedChild makes the change, and stops at the step it was told.
func stoppedChild(t *testing.T, url string) {
	at, _ := strconv.Atoi(os.Getenv("BK_STOP_AT"))
	o := bk.Options{Dir: os.Getenv("BK_STOP_CHILD"), DatabaseURL: url, KeepRows: -1, CheckOnly: true}
	if os.Getenv("BK_STOP_KEEP") != "" {
		o.KeepRows = 0
	}
	n, failed := 0, false
	bk.AsideStep(func(what string) {
		n++
		fmt.Println("step:", what)
		if n != at {
			return
		}
		if os.Getenv("BK_STOP_HOW") == "kill" {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		c := connect(t, url)
		if _, e := c.Exec("SELECT pg_terminate_backend(pid,5000) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()"); e != nil {
			t.Error(e)
		}
		c.Close()
	})
	a, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	extend := func() error {
		p, e := a.Catalog("history", "", 0, 0)
		if e != nil {
			return e
		}
		_, e = a.Catalog("extend", "", p.([]bk.Row)[0]["id"].(int64), 0)
		return e
	}
	e = extend()
	if at > 0 {
		if e == nil {
			t.Fatal("the change went on without its connection")
		}
		failed = true
		for i := 0; i < 5 && e != nil; i++ {
			e = extend()
		}
	}
	if e != nil {
		t.Fatal(failed, e)
	}
}

func connect(t *testing.T, url string) *sql.DB {
	t.Helper()
	db, e := sql.Open("pgx", url)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// contents gives a digest of every table. Without all, it leaves out what says
// when something happened.
func contents(t *testing.T, url string, all bool) map[string]string {
	t.Helper()
	db := connect(t, url)
	defer db.Close()
	rows, e := db.Query("SELECT table_schema,table_name,string_agg(column_name||' '||data_type||' '||is_nullable,',' ORDER BY column_name) FROM information_schema.columns WHERE table_schema LIKE 'bk%' OR table_schema='kern' GROUP BY 1,2")
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var schema, table, columns string
		if e = rows.Scan(&schema, &table, &columns); e != nil {
			t.Fatal(e)
		}
		out[schema+"."+table] = columns
	}
	for table, columns := range out {
		schema, name, _ := strings.Cut(table, ".")
		row := "to_jsonb(t)"
		if !all {
			row += "-'recorded'-'ver_created'"
		}
		var digest string
		if e = db.QueryRow(fmt.Sprintf(`SELECT count(*)||' '||coalesce(md5(string_agg((%s)::text,',' ORDER BY (%s)::text)),'') FROM %q.%q t`, row, row, schema, name)).Scan(&digest); e != nil {
			t.Fatal(table, e)
		}
		out[table] = digest + " " + columns
	}
	return out
}
func differ(x, y map[string]string) string {
	var out []string
	for k := range x {
		if x[k] != y[k] {
			out = append(out, k+"\n  "+x[k]+"\n  "+y[k])
		}
	}
	return strings.Join(out, "\n")
}

// due has the books keep a part for the amount of every order.
func due(t *testing.T, dir string) {
	t.Helper()
	var model []object
	edit(t, filepath.Join(dir, "registry.json"), &model, func() {
		var money object
		for _, r := range model {
			if r["route"] == "orders" {
				list := r["fields"].([]any)
				for _, f := range list {
					if f.(object)["name"] == "sor_total" {
						b, _ := json.Marshal(f)
						json.Unmarshal(b, &money)
					}
				}
				r["fields"] = append(list, object{"name": "sor_due", "key": "due", "type": "date", "label": "Due", "description": "Due.", "default": "$today"})
			}
		}
		amount := func(name, key string) object {
			f := maps.Clone(money)
			delete(f, "formula")
			f["name"], f["key"], f["label"] = name, key, key
			return f
		}
		plain := func(name, key, kind string) object {
			return object{"name": name, "key": key, "type": kind, "label": key, "description": key + "."}
		}
		link := plain("due_sor_fk", "order", "integer")
		link["ref"] = "orders"
		model = append(model, object{"route": "dues", "table": "due_due", "fields": []any{
			plain("due_id", "id", "integer"), plain("due_version", "version", "integer"), link, plain("due_position", "position", "integer"), amount("due_amount", "amount"), amount("due_open", "open"), plain("due_day", "day", "date"),
		}})
	})
	var seed object
	edit(t, filepath.Join(dir, "seed.json"), &seed, func() {
		x := seed["orders"].([]any)[0].(object)
		x["due"] = x["date"]
	})
	var app object
	edit(t, filepath.Join(dir, "app.json"), &app, func() {
		app["Instalments"] = object{"dues": object{"Link": "due_sor_fk", "Position": "due_position", "Amount": "due_amount", "Open": "due_open", "Due": "due_day",
			"Document": object{"Amount": "sor_total", "Open": "sor_total", "Date": "sor_date", "Due": "sor_due"}}}
	})
}
