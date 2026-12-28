package binnenkern_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// Who saves at the same moment shares a transaction. That must not show, also
// not when PostgreSQL refuses one of them.
func TestTogether(t *testing.T) { together(t, 0) }

// The lists stay in PostgreSQL.
func TestTogetherFar(t *testing.T) { together(t, -1) }

func together(t *testing.T, keep int) {
	address := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if address == "" {
		t.Skip("needs PostgreSQL")
	}
	db, e := sql.Open("pgx", address)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	o := bk.Options{Dir: studioFiles(t), DatabaseURL: address, HoldSchedules: true, InitDatabase: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	first, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
	o.InitDatabase, o.KeepRows = false, keep
	a := open(t, o)
	a.token = "admin"
	var schema, table string
	if e = db.QueryRow("SELECT schemaname,tablename FROM pg_tables WHERE tablename='team_tem'").Scan(&schema, &table); e != nil {
		t.Fatal(e)
	}
	table = `"` + schema + `".` + table
	if _, e = db.Exec("ALTER TABLE " + table + " ADD CHECK(tem_name<>'Refused')"); e != nil {
		t.Fatal(e)
	}

	type reply struct {
		code int
		body string
		row  map[string]any
	}
	// The lock keeps the first one waiting until all of them are there.
	atOnce := func(ctxs map[int]context.Context, keys []string, bodies ...string) []reply {
		t.Helper()
		hold, e := db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = hold.Exec("SELECT pg_advisory_xact_lock(hashtext($1))", `"`+schema+`".`); e != nil {
			t.Fatal(e)
		}
		out := make([]reply, len(bodies))
		var all sync.WaitGroup
		for i, body := range bodies {
			all.Go(func() {
				r := httptest.NewRequest("POST", "http://localhost/api/teams", strings.NewReader(body))
				if c := ctxs[i]; c != nil {
					r = r.WithContext(c)
				}
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json")
				r.Header.Set("Authorization", "Bearer admin")
				if keys != nil {
					r.Header.Set("Idempotency-Key", keys[i])
				}
				w := httptest.NewRecorder()
				a.h.ServeHTTP(w, r)
				out[i].code, out[i].body = w.Code, w.Body.String()
				json.Unmarshal(w.Body.Bytes(), &out[i].row)
			})
			// In this order.
			time.Sleep(20 * time.Millisecond)
		}
		hold.Rollback()
		all.Wait()
		return out
	}
	team := func(name string) string { return fmt.Sprintf(`{"tem_name":%q}`, name) }
	count := func(what, where string) (n int) {
		t.Helper()
		if e := db.QueryRow("SELECT " + what + " FROM " + table + " WHERE " + where).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}

	top := count("coalesce(max(tem_id),0)", "true")
	var bodies []string
	for i := range 8 {
		bodies = append(bodies, team(fmt.Sprint("Shared ", i)))
	}
	for i, x := range atOnce(nil, nil, bodies...) {
		if x.code != 200 || x.row["tem_id"] != float64(top+1+i) || x.row["tem_name"] != fmt.Sprint("Shared ", i) {
			t.Errorf("save %d: %d %s", i, x.code, x.body)
		}
	}
	if n := count("count(DISTINCT xmin::text)", "tem_name LIKE 'Shared%'"); n > 4 {
		// A bundle ends after a short time, so a slow machine needs some more.
		t.Errorf("eight saves took %d transactions", n)
	}

	// One is refused by PostgreSQL. The others do not notice, and it leaves
	// no gap in the numbers.
	var before int
	db.QueryRow(`SELECT revision FROM "` + schema + `".registry`).Scan(&before)
	out := atOnce(nil, nil, team("One"), team("Refused"), team("Two"), team("Three"))
	for i, x := range out {
		if (x.code == 200) != (i != 1) {
			t.Errorf("save %d next to a refused one: %d %s", i, x.code, x.body)
		}
	}
	if n := count("count(*)", fmt.Sprintf("tem_id BETWEEN %d AND %d AND tem_name IN ('One','Two','Three')", top+9, top+11)); n != 3 {
		t.Errorf("%d of three saves got the next numbers", n)
	}
	var after int
	db.QueryRow(`SELECT revision FROM "` + schema + `".registry`).Scan(&after)
	if after != before+3 {
		t.Errorf("three saves went from %d to %d", before, after)
	}

	// The same request twice at the same moment is one save.
	out = atOnce(nil, []string{"same", "same", "else"}, team("Twice"), team("Twice"), team("Once"))
	if out[0].code != 200 || out[1].code != 200 || out[1].row["replayed"] != true || out[2].code != 200 || count("count(*)", "tem_name='Twice'") != 1 {
		t.Errorf("a repeated save: %v", out)
	}

	// Whoever leaves does not take the others along.
	gone, leave := context.WithTimeout(ctx, 90*time.Millisecond)
	out = atOnce(map[int]context.Context{0: gone}, nil, team("Gone"), team("Stays"), team("Stays too"), team("Stays as well"), team("Stays last"))
	leave()
	for _, x := range out[1:] {
		if x.code != 200 {
			t.Errorf("next to somebody who left: %d %s", x.code, x.body)
		}
	}
	if n := count("count(*)", "tem_name='Gone'"); n > 0 != (out[0].code == 200) {
		t.Errorf("%d saved for somebody who got %d", n, out[0].code)
	}

	// A new server reads the same.
	fresh := open(t, o)
	fresh.token = "admin"
	if x, y := a.get("/api/teams"), fresh.get("/api/teams"); x != y {
		t.Errorf("a new server reads\n%s\ninstead of\n%s", y, x)
	}
	if n := count("count(*)", "true"); n != count("max(tem_id)", "true") {
		t.Errorf("%d teams have a gap in their numbers", n)
	}
}

// A record that is not as this server knows it stays as it is.
func TestSaveOverSomethingElse(t *testing.T) {
	address := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if address == "" {
		t.Skip("needs PostgreSQL")
	}
	db, e := sql.Open("pgx", address)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	o := bk.Options{Dir: "../apps/fieldwork", DatabaseURL: address, HoldSchedules: true, InitDatabase: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	first, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
	var schema, table string
	if e = db.QueryRow("SELECT schemaname,tablename FROM pg_tables WHERE tablename LIKE 'opportunity%_opp'").Scan(&schema, &table); e != nil {
		t.Fatal(e)
	}
	table = `"` + schema + `".` + table
	o.InitDatabase = false
	for _, apart := range []bool{false, true} {
		o.SaveApart = apart
		a := open(t, o)
		a.token = "admin"
		at := a.one("opportunities/100")["opp_version"].(float64)
		// Somebody works in the database itself.
		if _, e = db.Exec("UPDATE "+table+" SET opp_version=opp_version+1,opp_amount=77 WHERE opp_id=$1", 100); e != nil {
			t.Fatal(e)
		}
		a.do("PATCH", "/api/opportunities/100", fmt.Sprintf(`{"opp_version":%v,"opp_amount":5}`, at), 409)
		var amount float64
		if e = db.QueryRow("SELECT opp_amount FROM "+table+" WHERE opp_id=$1", 100).Scan(&amount); e != nil || amount != 77 {
			t.Fatal("the change is gone:", amount, e)
		}
		if _, e = db.Exec("UPDATE "+table+" SET opp_version=opp_version-1 WHERE opp_id=$1", 100); e != nil {
			t.Fatal(e)
		}
	}
}
