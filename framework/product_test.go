package binnenkern

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestContractExtension(t *testing.T) {
	a, e := Open(Options{Dir: "../apps/fieldwork", CheckOnly: true, Operations: map[string]Operation{"invalid": func(x, in Row) (Row, error) { return Row{"opp_stage": "closedWon"}, nil }}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := a.config.Actions["apply_discount"]
	d.DifferentFrom = "opp_usr_owner_fk"
	a.config.Actions["apply_discount"] = d
	a.actor.User = num(a.state.find(d.Resource, 100)[a.resource(d.Resource).field(d.DifferentFrom).Key])
	if a.actor.User <= 0 || a.blockedBy("apply_discount", Row{"id": float64(100)}) == "" {
		t.Fatal("self approval")
	}
	d.DifferentFrom = ""
	a.config.Actions["apply_discount"] = d
	d.Extension.Handler = "invalid"
	_, e = a.runAction("apply_discount", Row{"id": float64(100), "version": float64(1)}, true)
	if e == nil || a.state.Revision != 1 {
		t.Fatal("undeclared changes accepted")
	}
	if a.checkExtension(Action{Extension: &Extension{"invalid", []string{"con_email"}, []string{"con_name"}}}, a.resource("contacts")) == nil {
		t.Fatal("protected binding")
	}
}
func TestProductDatabase(t *testing.T) {
	dsn := os.Getenv("BK_PRODUCT_DATABASE")
	if dsn == "" {
		t.Skip("requires dedicated database")
	}
	var delivered atomic.Bool
	var first atomic.Value
	secret := strings.Repeat("k", 32)
	webhook := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		h := hmac.New(sha256.New, []byte(secret))
		h.Write([]byte(r.Header.Get("X-BK-Time") + "."))
		h.Write(raw)
		if fmt.Sprintf("%x", h.Sum(nil)) != r.Header.Get("X-BK-Signature") || bytes.Contains(raw, []byte("Northwind")) || !bytes.Contains(raw, []byte("win_deal")) {
			t.Error("unsafe delivery")
		}
		key := r.Header.Get("Idempotency-Key")
		if first.Load() == nil {
			first.Store(key)
		} else if first.Load() != key {
			t.Error("event ID changed")
		}
		if !delivered.Load() {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	}))
	defer webhook.Close()
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		if !ok || u != "client" || p != "secret" {
			w.WriteHeader(401)
			return
		}
		token := r.FormValue("token")
		claims := Row{"active": true, "iss": "issuer", "sub": "member", "exp": time.Now().Unix() + 300, "aud": []string{"app"}, "tenant": "north", "acr": "stepup"}
		switch token {
		case "revoked":
			claims["active"] = false
		case "other":
			claims["tenant"] = "south"
		case "expired":
			claims["exp"] = 1
		case "wrong":
			claims["aud"] = "wrong"
		case "weak":
			delete(claims, "acr")
		}
		reply(w, claims)
	}))
	defer provider.Close()
	o := Options{DatabaseURL: dsn, Dir: "../apps/fieldwork", Tenant: "north", CheckOnly: true, InitDatabase: true, Password: "pass", Identities: []Identity{{Login: "rep", Subject: "member", Role: "rep", User: 1}}, Federation: &Federation{Endpoint: provider.URL, Client: provider.Client(), ClientID: "client", ClientSecret: "secret", Issuer: "issuer", Audience: "app", RequiredACR: "stepup"}, Destinations: map[string]Destination{"fulfillment": {webhook.URL, secret, webhook.Client().Transport}}}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	o.InitDatabase = false
	fleet, e := Fleet(map[string]*Engine{"north.test": a})
	if e != nil {
		t.Fatal(e)
	}
	request := func(host, path, token, body, key string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "https://"+host+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		if token == "" {
			r.SetBasicAuth("demo", "pass")
		} else {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		fleet.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d wanted %d %.200s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	request("south.test", "/api/accounts", "ok", "", "", 404)
	for _, token := range []string{"other", "expired", "wrong", "weak", "revoked"} {
		request("north.test", "/api/accounts", token, "", "", 401)
	}
	request("north.test", "/api/accounts", "ok", "", "", 200)
	request("north.test", "/api/platform", "ok", "", "", 403)
	if !strings.Contains(request("north.test", "/api/plan?resource=opportunities&fields=opp_amount", "", "", "", 200), `"mode":"row"`) {
		t.Fatal("missing plan")
	}
	if !strings.Contains(request("north.test", "/api/plan?resource=opportunities&fields=opp_stage", "", "", "", 200), "workspace") {
		t.Fatal("unsafe workflow plan")
	}
	var snap Snapshot
	json.Unmarshal(encode(a.snapshotModel()), &snap)
	d := snap.Config.Actions["win_deal"]
	d.Description = "Changed"
	snap.Config.Actions["win_deal"] = d
	if _, e = a.plan(snap, false); e == nil {
		t.Fatal("certified change allowed")
	}
	until := time.Now().Add(time.Hour)
	if e = a.Subscribe("starter", until, a.state.Revision); e != nil {
		t.Fatal(e)
	}
	request("north.test", "/api/actions/apply_discount", "", `{"id":100,"version":1}`, "", 403)
	if strings.Contains(request("north.test", "/api/operations", "", "", "", 200), "apply_discount") {
		t.Fatal("plan leaked")
	}
	if e = a.Subscribe("team", until, a.state.Revision); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(request("north.test", "/api/actions/apply_discount", "", `{"id":100,"version":1}`, "", 200), "157250") {
		t.Fatal("discount")
	}
	path := "/api/actions/win_deal"
	request("north.test", path, "", `{"id":100,"version":2}`, "once", 200)
	request("north.test", path, "", `{"id":100,"version":2}`, "once", 200)
	if !strings.Contains(request("north.test", "/api/usage", "", "", "", 200), `"usageCents":10`) {
		t.Fatal("double charge")
	}
	b, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	if e = b.deliverBatch(t.Context(), "fulfillment", o.Destinations["fulfillment"], 1); e != nil {
		t.Fatal(e)
	}
	ns := a.db.schema
	if _, e = a.db.Exec("UPDATE " + ns + "outbox SET attempts=5,next_attempt=now()"); e != nil {
		t.Fatal(e)
	}
	if e = b.deliverBatch(t.Context(), "fulfillment", o.Destinations["fulfillment"], 1); e != nil {
		t.Fatal(e)
	}
	var ticket string
	if e = a.db.QueryRow("SELECT ticket::text FROM " + ns + "outbox WHERE status='dead'").Scan(&ticket); e != nil {
		t.Fatal(e)
	}
	request("north.test", "/api/platform/retry", "", string(encode(Row{"ticket": ticket})), "", 200)
	delivered.Store(true)
	if e = b.deliverBatch(t.Context(), "fulfillment", o.Destinations["fulfillment"], 1); e != nil {
		t.Fatal(e)
	}
	page := request("north.test", "/platform", "", "", "", 200)
	if !strings.Contains(page, "</html>") || !strings.Contains(page, "sent") {
		t.Fatalf("console %.250s", page)
	}
	// Add 24 earlier wins to the one committed above, then switch plans.
	if _, e = a.db.Exec("INSERT INTO " + ns + "product_usage(revision,offer,feature,cents,model) SELECT -n,'team','action:win_deal',10,1 FROM generate_series(1,24) n"); e != nil {
		t.Fatal(e)
	}
	if e = a.Subscribe("starter", until, a.state.Revision); e != nil {
		t.Fatal(e)
	}
	before := a.state.Revision
	request("north.test", path, "", `{"id":101,"version":1}`, "", 422)
	if before != a.state.Revision || a.state.find("opportunities", 101)["stage"] == "closedWon" {
		t.Fatal("failed quota changed data")
	}
	var count int
	if e = a.db.QueryRow("SELECT count(*) FROM " + ns + "outbox").Scan(&count); e != nil || count != 1 {
		t.Fatal("outbox rollback", e)
	}
	if e = a.db.QueryRow("SELECT count(*) FROM " + ns + "product_usage WHERE feature='action:win_deal'").Scan(&count); e != nil || count != 25 {
		t.Fatal("quota changed usage", e)
	}
	if e = a.Subscribe("starter", time.Now().Add(-time.Hour), a.state.Revision); e != nil {
		t.Fatal(e)
	}
	expired, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	defer expired.Close()
	if expired.permits("win_deal", true, true) {
		t.Fatal("expired entitlement")
	}

	// The healthy destination must cross two batch boundaries before the stalled one replies.
	release := make(chan struct{})
	blocked := make(chan struct{}, 1)
	slow := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case blocked <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(204)
	}))
	defer slow.Close()
	fast := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer fast.Close()
	defer close(release)
	expired.opt.Destinations = map[string]Destination{"slow": {slow.URL, secret, slow.Client().Transport}, "fast": {fast.URL, secret, fast.Client().Transport}}
	if _, err = a.db.Exec("INSERT INTO " + ns + "outbox(revision,destination,operation,resource,record_id,model) SELECT n,CASE WHEN n=0 THEN 'slow' ELSE 'fast' END,'win_deal','opportunities',100,1 FROM generate_series(0,65) n"); err != nil {
		t.Fatal(err)
	}
	expired.startDelivery()
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("stalled receiver never entered")
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		if err = a.db.QueryRow("SELECT count(*) FROM " + ns + "outbox WHERE destination='fast' AND status='sent' AND attempts=1").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 65 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d healthy deliveries while stalled", count)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
