package binnenkern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCatalogEncoding(t *testing.T) {
	for _, app := range []string{"fieldwork", "dispatch", "reading"} {
		a, err := Open(Options{Dir: "../apps/" + app, CheckOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		c, e := mergeConfig(splitConfig(a.config))
		if e != nil || !bytes.Equal(encode(c), encode(a.config)) {
			t.Fatalf("definition roundtrip %s %v", app, e)
		}
		a.Close()
	}
}
func TestKernDatabase(t *testing.T) {
	dsn := os.Getenv("BK_KERN_TEST_DATABASE")
	if dsn == "" {
		t.Skip("requires dedicated empty database")
	}
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("../apps/fieldwork")); e != nil {
		t.Fatal(e)
	}
	o := Options{Dir: dir, DatabaseURL: dsn, CheckOnly: true, InitDatabase: true}
	start := func() *Engine {
		e, err := Open(o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Close)
		return e
	}
	a := start()
	o.InitDatabase = false
	for _, file := range []string{"app.json", "registry.json", "seed.json"} {
		if err := os.Remove(filepath.Join(dir, file)); err != nil {
			t.Fatal(err)
		}
	}
	b := start()
	get := func(e *Engine, path string) string {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		w := httptest.NewRecorder()
		e.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("GET %s status %d %.160s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(get(b, "/studio?node=field:opp_amount"), "</html>") {
		t.Fatal("incomplete studio")
	}
	var n int
	err := a.db.QueryRow("select count(*) from kern.impact('fieldwork','field:opp_amount') where dependent='metric:forecast.attainment'").Scan(&n)
	if err != nil || n != 1 {
		t.Fatal("missing SQL impact", n, err)
	}
	// A catalog that a later version wrote is named as such, before any word in
	// it that this version does not know.
	for _, x := range []string{`UPDATE kern.definition_def SET def_value=def_value||'{"Format":2,"NotYet":1}' WHERE def_kind='Settings'`, `UPDATE kern.field_fld SET fld_rules=fld_rules||'{"notYet":1}'`} {
		if _, err = a.db.Exec(x); err != nil {
			t.Fatal(err)
		}
	}
	if x, e := Open(o); e == nil || !strings.Contains(e.Error(), "in format 2") {
		if e == nil {
			x.Close()
		}
		t.Fatal("a later format in the catalog:", e)
	}
	for _, x := range []string{`UPDATE kern.definition_def SET def_value=def_value-'Format'-'NotYet' WHERE def_kind='Settings'`, `UPDATE kern.field_fld SET fld_rules=fld_rules-'notYet'`} {
		if _, err = a.db.Exec(x); err != nil {
			t.Fatal(err)
		}
	}
	file, err := Open(Options{Dir: "../apps/fieldwork", CheckOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for _, who := range []Identity{{Role: "admin", User: 1}, {Role: "rep", User: 1}, {Role: "manager", User: 2, Team: []int{1}}} {
		for _, query := range []Row{
			{"from": "opportunities", "concept": "open", "group": "opp_acc_fk.acc_name", "sum": "opp_amount"},
			{"from": "opportunities", "group": "opp_stage", "where": map[string]any{"opp_stage": "proposal"}},
			{"from": "opportunities", "concept": "open", "sum": "opp_amount", "where": map[string]any{"opp_usr_owner_fk": 1.0}},
		} {
			want, e := file.as(who).semanticQuery(query, who.Role == "admin")
			if e != nil {
				t.Fatal(e)
			}
			got, e := a.as(who).semanticQuery(query, who.Role == "admin")
			if e != nil {
				t.Fatal(e)
			}
			if !bytes.Equal(encode(want["groups"]), encode(got["groups"])) {
				t.Fatalf("query mismatch %.230s %.230s", encode(want), encode(got))
			}
		}
	}
	first := a.version
	edit := func(base int64) int {
		body := url.Values{"operation": {"edit"}, "label": {"Contract size"}, "description": {"Reviewed definition"}, "field": {"opp_amount"}, "base": {fmt.Sprint(base)}}
		r := httptest.NewRequest("POST", "http://localhost/studio", strings.NewReader(body.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != 303 && w.Code != 409 {
			t.Fatalf("publish %d: %.200s", w.Code, w.Body.String())
		}
		return w.Code
	}
	if edit(first) != 303 || edit(first) != 409 {
		t.Fatal("stale write accepted")
	}
	if !strings.Contains(get(b, "/help?q=opp_amount"), "Reviewed definition") || b.version != a.version {
		t.Fatal("remote refresh failed")
	}
	metric := a.config.Reports["forecast"].Metrics["attainment"]
	metric.Description = "Progress against our target"
	form := url.Values{"operation": {"definition"}, "node": {"metric:forecast.attainment"}, "body": {string(encode(metric))}, "base": {fmt.Sprint(a.version)}}
	r := httptest.NewRequest("POST", "http://localhost/studio", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 303 || !strings.Contains(get(b, "/studio?node=metric:forecast.attainment"), metric.Description) || b.graph(true).Version != a.version {
		t.Fatal("metric publish", w.Code, w.Body.String())
	}
	v := a.version
	var draft Snapshot
	json.Unmarshal(encode(a.snapshotModel()), &draft)
	delete(draft.Config.Actions, "log_call")
	if _, e := a.publish(draft, v, "test", "invalid"); e == nil || a.version != v {
		t.Fatal("bad draft published")
	}
	path := filepath.Join(dir, "snapshot.json")
	json.Unmarshal(encode(a.snapshotModel()), &draft)
	draft.Config.FieldTerms["opp_amount"] = []string{"deal size", "contract valuation"}
	if e := os.WriteFile(path, encode(draft), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := a.Catalog("publish", path, v, 0); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(get(b, "/api/fields?q=contract+valuation"), "opp_amount") {
		t.Fatal("CLI publish")
	}
	if _, e := b.Catalog("rollback", "", b.version, first); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(get(a, "/api/fields?q=contract+valuation"), "opp_amount") || a.version <= v {
		t.Fatal("restore failed")
	}
	c := start()
	if c.version != a.version {
		t.Fatal("restart failed")
	}
	o.Dir = "../apps/dispatch"
	o.InitDatabase = true
	relay := start()
	if _, err := relay.versionSnapshot(first); err == nil {
		t.Fatal("cross application version")
	}
	if !strings.Contains(get(relay, "/board"), "WO-401") {
		t.Fatal("relay missing")
	}
	o.InitDatabase = false
	rehearseUpgrade(t, relay, start(), get)
}

// Keep the old column available while both application instances move to a
// nullable replacement. Backfill through normal versioned decisions.
func rehearseUpgrade(t *testing.T, a, b *Engine, get func(*Engine, string) string) {
	t.Helper()
	if _, err := a.runAction("dispatch", Row{"id": 401.0, "version": 1.0, "ord_tec_owner_fk": 2.0}, true); err != nil {
		t.Fatal(err)
	}
	base := a.version
	snapshot, err := a.versionSnapshot(base)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range snapshot.Model {
		if r.Route == "orders" {
			snapshot.Model[i].Fields = append(r.Fields, Field{Name: "ord_deadline", Key: "deadline", Label: "Deadline", Description: "Replacement service date", Type: "date", Optional: true})
		}
	}
	if _, err = a.publishPlan(snapshot, base, "test", "expand", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get(b, "/api/orders/401"), "ord_deadline") {
		t.Fatal("second process missed the extension")
	}
	order := a.state.find("orders", 401)
	if _, err = a.write(*a.resource("orders"), 401, Row{"ord_version": order["version"], "ord_deadline": order["due"]}, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(get(b, "/api/orders/401"), "ord_deadline\":\""+order["due"].(string)) {
		t.Fatal("backfill unavailable")
	}
	expanded := a.version
	draft, err := a.versionSnapshot(expanded)
	if err != nil {
		t.Fatal(err)
	}
	draft.Config.Actions["escalate"].Set["ord_priority"] = "normal"
	if _, err = a.publish(draft, expanded, "test", "unsafe"); err == nil || !strings.Contains(err.Error(), "in-flight") {
		t.Fatalf("expected in-flight guard, got %v", err)
	}
	draft, err = a.versionSnapshot(expanded)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range draft.Model {
		if r.Route == "orders" {
			r.field("ord_deadline").Label = "Promised date"
		}
	}
	if _, err = a.publish(draft, expanded, "test", "cutover"); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Catalog("rollback", "", a.version, expanded); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get(b, "/api/contract"), "Promised date") {
		t.Fatal("rollback missed")
	}
	b.tick(time.Now().Add(time.Hour))
	if !strings.Contains(get(a, "/api/orders/401"), "ord_alert\":true") || b.state.Jobs[0].Attempts != 1 {
		t.Fatal("timer lost during upgrade")
	}
}
