package binnenkern

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPrivacyScreening(t *testing.T) {
	for _, v := range []string{"+44 20 7946 0958", "123-45-6789", "4111 1111 1111 1111", "127.0.0.1", "person@exa\u200bmple.org", "ghp_1234567890123456", "-----BEGIN PRIVATE KEY-----\ncontent\n-----END PRIVATE KEY-----", "eyJabcd.efgh.ijkl"} {
		if screen(v) != "[redacted]" {
			t.Errorf("missed fixture %q -> %q", v, screen(v))
		}
	}
	if screen("Order 100 due 2026-11-10") != "Order 100 due 2026-11-10" {
		t.Fatal("corrupted normal data")
	}
	a, e := Open(Options{Dir: "../apps/dispatch", StrictText: true, CheckOnly: true})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	x, e := a.feedback(Row{"message": "Unknown person from a remote village", "field": "ord_note"})
	if e != nil || x.Message != "[withheld]" {
		t.Fatal("strict feedback", x, e)
	}
}
func TestPrivacyMaintenance(t *testing.T) {
	dsn := os.Getenv("BK_LIFECYCLE_DATABASE")
	if dsn == "" {
		t.Skip("requires disposable postgres")
	}
	o := Options{Dir: "../apps/fieldwork", DatabaseURL: dsn, KeyDirectory: t.TempDir(), ErasureDirectory: t.TempDir(), InitDatabase: true, Password: "pass", CheckOnly: true}
	for _, d := range []string{o.KeyDirectory, o.ErasureDirectory} {
		if e := os.Chmod(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	open := func() *Engine {
		b, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(b.Close)
		return b
	}
	o.Identities = []Identity{{Role: "delivery", Login: "sync", Destination: "archive", Secret: "sync-only"}}
	a := open()
	o.InitDatabase = false
	b := open()
	ns := a.db.schema
	request := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.SetBasicAuth("demo", "pass")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d %.250s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(request("GET", "/privacy", "", 200), "</html>") {
		t.Fatal("truncated privacy page")
	}
	run := func(in Row) {
		t.Helper()
		var out Row
		if json.Unmarshal([]byte(request("POST", "/api/privacy/cleanup", string(encode(in)), 200)), &out) != nil {
			t.Fatal("preview")
		}
		in["confirm"] = out["confirmation"]
		in["revision"] = out["revision"]
		request("POST", "/api/privacy/cleanup", string(encode(in)), 200)
	}
	run(Row{"operation": "schedule", "schedule": Schedule{1, 1, []string{"archive"}}})
	// The key of a language model is encrypted again as well.
	x := &connection{Provider: "openai", At: time.Now()}
	var e error
	if x.Key, e = a.connectionKey(x, "a secret", true); e != nil {
		t.Fatal(e)
	}
	if e = a.keepConnection(nil, x); e != nil {
		t.Fatal(e)
	}
	old := a.keyID()
	now := time.Now().Add(72 * time.Hour)
	if e := a.maintain(now); e != nil {
		t.Fatal(e)
	}
	if a.keyID() == old {
		t.Fatal("key did not rotate")
	}
	a.connected.read = time.Time{}
	y, e := a.connection()
	if e != nil || y.Key == x.Key {
		t.Fatal("the key of the model did not rotate", e)
	}
	if key, e := a.connectionKey(y, y.Key, false); e != nil || key != "a secret" {
		t.Fatal(key, e)
	}
	rev := a.state.Revision
	if e := b.maintain(now); e != nil || a.keyID() != b.keyID() || rev != b.state.Revision {
		t.Fatal("duplicate or missed maintenance", e)
	}
	if !strings.Contains(request("GET", "/api/contacts/201", "", 200), "Elena Brooks") {
		t.Fatal("rotation lost values")
	}
	if e := a.db.QueryRow("SELECT count(*) FROM " + ns + "privacy_rotations").Scan(&rev); e != nil || rev != 1 {
		t.Fatal("duplicate rotation", e)
	}
	path := "/api/privacy/orders?consumer=archive"
	for path, want := range map[string]int{"/api/privacy/orders?consumer=archive": 200, "/api/privacy/orders?consumer=other": 403, "/api/contacts": 403, "/mcp": 403, "/privacy": 403} {
		req := httptest.NewRequest("GET", "http://localhost"+path, nil)
		req.Header.Set("Authorization", "Bearer sync-only")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("delivery scope %s = %d", path, w.Code)
		}
	}
	var orders []Row
	if json.Unmarshal([]byte(request("GET", path, "", 200)), &orders) != nil || len(orders) != 1 {
		t.Fatal("missing order", orders)
	}
	request("POST", "/api/changes/ack?consumer=archive", `{"revision":1,"previous":0}`, 409)
	for i := 0; i < 2; i++ {
		request("POST", path, string(encode(Row{"ticket": orders[0]["ticket"]})), 200)
	}
	if strings.TrimSpace(request("GET", path, "", 200)) != "[]" {
		t.Fatal("outstanding delivery")
	}
	run(Row{"operation": "pseudonymize", "resource": "contacts", "id": 201})
	files, e := os.ReadDir(o.ErasureDirectory)
	if e != nil || len(files) != 3 {
		t.Fatal("archive", files, e)
	}
	// So does what a merge keeps to be taken back.
	a.config.Merges = map[string]Merge{"contacts": {Alike: [][]string{{"con_email"}}}}
	s := a.state.clone()
	twin := maps.Clone(s.find("contacts", 202))
	twin["id"], twin["name"], twin["version"] = 299.0, "Twin Person", 1.0
	s.put("contacts", twin)
	if e := a.commit(s); e != nil {
		t.Fatal(e)
	}
	s = a.state.clone()
	if _, e := a.merge(&s, *a.resource("contacts"), 202, 299, nil); e != nil {
		t.Fatal(e)
	}
	if e := a.commit(s); e != nil {
		t.Fatal(e)
	}
	run(Row{"operation": "rotate"})
	var note string
	if e := a.db.QueryRow("SELECT body->'merge'->'row'->>'con_name' FROM " + ns + "history WHERE body->'merge' IS NOT NULL").Scan(&note); e != nil || !strings.HasPrefix(note, "bk1:") {
		t.Fatal("a name in the history", note, e)
	}
	s = a.state.clone()
	if _, _, _, e := a.unmerge(&s, *a.resource("contacts"), 299, nil); e != nil || s.find("contacts", 299)["name"] != "Twin Person" {
		t.Fatal(e, s.find("contacts", 299))
	}
	if c := open(); c.state.find("contacts", 201)["name"] != "Removed 201" {
		t.Fatal("restart")
	}
	// Restore simulation with encrypted data and the pre-erase order table.
	if _, e = a.db.Exec("DELETE FROM " + ns + "privacy_deliveries;DELETE FROM " + ns + "privacy_orders"); e != nil {
		t.Fatal(e)
	}
	if c, e := Open(o); e == nil {
		c.Close()
		t.Fatal("served before reconciliation")
	}
	o.ReplayPrivacy = true
	c := open()
	o.ReplayPrivacy = false
	if d := open(); d.state.Revision != c.state.Revision {
		t.Fatal("replay repeated")
	}
}
