package binnenkern

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestPrivacySQL(t *testing.T) {
	dsn := os.Getenv("BK_PRIVACY_TEST_DATABASE")
	if dsn == "" {
		t.Skip("requires disposable postgres")
	}
	o := Options{Dir: "../apps/fieldwork", DatabaseURL: dsn, CheckOnly: true, InitDatabase: true, Password: "pass"}
	start := func() *Engine {
		b, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(b.Close)
		return b
	}
	a := start()
	ns := a.db.schema
	// Simulate an old, unfiltered historical image.
	if _, e := a.db.Exec("UPDATE " + ns + "record_changes SET body=body||'{\"con_email\":\"legacy@example.org\"}' WHERE resource='contacts' AND record_id=201"); e != nil {
		t.Fatal(e)
	}
	a.Close()
	o.InitDatabase = false
	o.Protect = true
	o.PrivacyKey = bytes.Repeat([]byte{9}, 32)
	a = start()
	o.Protect = false
	b := start()
	for _, key := range [][]byte{nil, bytes.Repeat([]byte{8}, 32)} {
		bad := o
		bad.PrivacyKey = key
		if c, e := Open(bad); e == nil {
			c.Close()
			t.Fatal("wrong key accepted")
		}
	}
	var ciphertext string
	if e := a.db.QueryRow("SELECT con_email FROM " + ns + "contact_con WHERE con_id=201").Scan(&ciphertext); e != nil || !strings.HasPrefix(ciphertext, "bk1:") {
		t.Fatal("plaintext", e)
	}
	if e := a.protectRow(*a.resource("contacts"), Row{"con_id": float64(202), "con_email": ciphertext}, false); e == nil {
		t.Fatal("cross-record replay")
	}
	// Both servers listen to each other, so each step holds the lock.
	run := func(in Row) {
		a.mu.Lock()
		defer a.mu.Unlock()
		v, e := a.cleanupRequest(in)
		if e != nil {
			t.Fatal(e)
		}
		in["confirm"] = v["confirmation"]
		in["revision"] = float64(a.state.Revision)
		if _, e = a.cleanupRequest(in); e != nil {
			t.Fatal(e)
		}
	}
	run(Row{"operation": "scrub_history"})
	a.mu.Lock()
	x := a.state.find("contacts", 201)
	_, e := a.write(*a.resource("contacts"), 201, Row{"con_version": x["version"], "con_email": "fixture@example.invalid"}, "")
	a.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	b.mu.Lock()
	e = b.syncRecords(t.Context())
	email := b.state.find("contacts", 201)["email"]
	b.mu.Unlock()
	if e != nil || email != "fixture@example.invalid" {
		t.Fatal("sync lost protected value", e)
	}
	var raw string
	if e := a.db.QueryRow("SELECT jsonb_agg(body)::text FROM " + ns + "record_changes").Scan(&raw); e != nil || strings.Contains(raw, "con_email") || strings.Contains(raw, "Elena Brooks") {
		t.Fatal("unsafe journal", e)
	}
	run(Row{"operation": "pseudonymize", "resource": "contacts", "id": float64(201)})
	run(Row{"operation": "expire", "days": float64(30)})
	if c := start(); c.state.find("contacts", 201)["name"] != "Removed 201" {
		t.Fatal("cleanup lost")
	}
}
