package binnenkern_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	bk "github.com/ckluis/binnenkern/framework"
	"os"
	"strings"
	"testing"
	"time"
)

func TestContactPrivacyBoundary(t *testing.T) {
	o := scopedOptions("")
	o.Password = "pass"
	o.ReaderToken = "read"
	a := open(t, o)
	const email = "elena.brooks@northwind.example"
	const phone = "202-555-0110"
	has(t, a.get("/api/contacts/201"), email, phone)
	for _, out := range []string{a.get("/api/snapshot"), a.rpc("tools/call", `{"name":"get_contacts","arguments":{"id":201}}`)} {
		for _, v := range []string{email, phone, "Elena Brooks"} {
			if strings.Contains(out, v) {
				t.Fatal("secondary disclosure", v)
			}
		}
	}
	for _, token := range []string{"read", "r1"} {
		a.token = token
		has(t, a.get("/api/contacts/201"), "[masked]")
		for _, output := range []string{a.get("/api/contacts"), a.get("/api/contract"), a.get("/api/fields"), a.get("/help"), a.get("/openapi.json"), a.get("/client.ts"), a.rpc("tools/list", "{}"), a.rpc("tools/call", `{"name":"get_contacts","arguments":{"id":201}}`), a.rpc("resources/read", `{"uri":"binnenkern://help"}`)} {
			for _, secret := range []string{email, phone, "con_email", "con_phone"} {
				if strings.Contains(output, secret) {
					t.Fatal("private contact data exposed", token)
				}
			}
		}
		a.do("GET", "/api/history?resource=contacts&id=201", "", 403)
		a.do("GET", "/api/changes", "", 403)
	}
	a.do("POST", "/query", `{"from":"contacts","group":"con_email"}`, 404)
	a.do("POST", "/feedback", `{"field":"con_email","message":"test"}`, 422)
}

func TestPrivacyLifecycle(t *testing.T) {
	o := scopedOptions("")
	o.Password = "pass"
	o.File = t.TempDir() + "/state.json"
	o.PrivacyKey = bytes.Repeat([]byte{7}, 32)
	o.Identities[0].Purposes = []string{"sales"}
	a := open(t, o)
	has(t, a.get("/privacy"), "con_email", "AES-GCM", "person-1@example.invalid", "Cleanup")
	has(t, a.get("/api/privacy"), "purpose:sales", "con_name", "restricted")
	has(t, a.get("/api/fields?q=con_name"), "personal", "contact", "sales")
	a.token = "r1"
	has(t, a.get("/api/contacts/201"), "Elena Brooks")
	a.do("GET", "/api/privacy", "", 403)
	a.do("POST", "/api/privacy/cleanup", `{"operation":"expire","days":5}`, 403)
	a.do("POST", "/query", `{"from":"contacts","where":{"con_name":"Elena Brooks"}}`, 404)
	a.token = ""
	msg := a.do("POST", "/feedback", `{"field":"opp_amount","message":"Elena Brooks sent other@example.org 202-555-0110 Bearer abcsecret"}`, 200)
	has(t, msg, "[redacted]")
	// A fractional second may contain the phone suffix. Exclude only a
	// verified RFC3339 timestamp, and still check every other response field.
	var item bk.Feedback
	if err := json.Unmarshal([]byte(msg), &item); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339Nano, item.Created); err != nil {
		t.Fatal(err)
	}
	msg = strings.Replace(msg, `"created":"`+item.Created+`"`, "", 1)
	for _, v := range []string{"Elena", "other@", "0110", "abcsecret"} {
		if strings.Contains(msg, v) {
			t.Fatal("feedback leaked", v)
		}
	}
	raw, e := os.ReadFile(o.File)
	if e != nil || !bytes.HasPrefix(raw, []byte("bk1:")) || bytes.Contains(raw, []byte("Elena")) {
		t.Fatal("unprotected file", e)
	}
	a = open(t, o)
	has(t, a.get("/api/contacts/201"), "Elena Brooks")
	o.PrivacyKey = nil
	if b, e := bk.Open(o); e == nil {
		b.Close()
		t.Fatal("missing key accepted")
	}
	preview := a.do("POST", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"contacts","id":201}`, 200)
	has(t, preview, "con_name", "con_phone", `"applied":false`)
	has(t, a.get("/api/contacts/201"), "Elena Brooks")
	var p map[string]any
	json.Unmarshal([]byte(preview), &p)
	body := fmt.Sprintf(`{"operation":"pseudonymize","resource":"contacts","id":201,"revision":%v,"confirm":%q}`, p["revision"], p["confirmation"])
	has(t, a.do("POST", "/api/privacy/cleanup", body, 200), `"applied":true`)
	a.do("POST", "/api/privacy/cleanup", body, 409)
	has(t, a.get("/api/contacts/201"), "Removed 201", "person-201@example.invalid")
	b := open(t, bk.Options{Dir: "../apps/dispatch"})
	has(t, b.get("/privacy"), "ord_note", "Pattern screening", "tec_name")
}
