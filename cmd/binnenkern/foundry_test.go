package main

import (
	"context"
	"database/sql"
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFoundry(t *testing.T) {
	if os.Getenv("BK_HUB") == "" {
		t.Skip("use tests/foundry.sh")
	}
	ctx := context.Background()
	hub, e := bk.OpenPortfolio(ctx, os.Getenv("BK_HUB"), time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	defer hub.Close()
	hosts := map[string]deployment{}
	for k, app := range map[string]string{"north": "fieldwork", "south": "dispatch"} {
		file := filepath.Join(t.TempDir(), "users.json")
		if e := os.WriteFile(file, []byte(`[{"Login":"admin","User":1,"Role":"admin","Secret":"`+k+`"}]`), 0600); e != nil {
			t.Fatal(e)
		}
		dir := "../../apps/" + app
		hosts[k+".test"] = deployment{Dir: dir, Tenant: k, DatabaseEnv: "BK_" + strings.ToUpper(k), IdentityFile: file, MaxResidentRows: 1000, Bootstrap: dir + "/seed.json", portfolio: hub}
	}
	p, e := planFleet(ctx, hosts)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range p.Targets {
		d := hosts[v.Host]
		if v.Operation != "initialize" {
			t.Fatal(v)
		}
		if e = applyTenant(ctx, d, v); e != nil {
			t.Fatal(e)
		}
		if e = applyTenant(ctx, d, v); e == nil {
			t.Fatal("accepted stale initialization")
		}
		a, e := d.open(true)
		if e != nil {
			t.Fatal(e)
		}
		if e = a.SendReport(ctx); e != nil {
			t.Fatal(e)
		}
		if v.Tenant == "north" {
			if e = a.Subscribe("starter", time.Now().Add(time.Hour), 1); e != nil {
				t.Fatal(e)
			}
			if e = a.SendReport(ctx); e != nil {
				t.Fatal(e)
			}
			if e = a.SendReport(ctx); e != nil {
				t.Fatal(e)
			}
		}
		a.Close()
	}
	p, e = planFleet(ctx, hosts)
	if e != nil || p.Targets[0].Operation != "verify" {
		t.Fatal(p, e)
	}
	pool, e := newPool(hosts, 1, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		for _, r := range pool.live {
			r.close()
		}
	}()
	secret := strings.Repeat("a", 32)
	desk, e := bk.OperatorFleet(pool, map[string]string{"north.test": "north", "south.test": "south"}, bk.OperatorDirectory{Host: "desk.test", Portfolio: hub, Users: []bk.Operator{{Login: "ops", Role: "operations", Secret: secret, Tenants: []string{"north", "south"}}}})
	if e != nil {
		t.Fatal(e)
	}
	call := func(host, path, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "https://"+host+".test"+path, strings.NewReader(body))
		if host == "desk" {
			r.SetBasicAuth("ops", secret)
		} else {
			r.SetBasicAuth("admin", host)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://"+host+".test")
		if path == "/" {
			r.Header.Del("Content-Type")
		}
		w := httptest.NewRecorder()
		desk.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %d %.200s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	raw := call("desk", "/api/portfolio", "", 200)
	var page struct {
		Days      []bk.FleetDay
		Reports   []bk.TenantReport
		MRR       int
		Movements []bk.Movement
	}
	if json.Unmarshal([]byte(raw), &page) != nil || len(page.Days) == 0 || page.Days[0].MRR != 2900 || page.MRR != 2900 || len(page.Movements) != 1 || len(page.Reports) != 2 || len(pool.live) != 0 || strings.Contains(raw, "Northwind") {
		t.Fatal(raw)
	}
	if s := call("desk", "/", "", 200); !strings.Contains(s, "$29.00") || !strings.Contains(s, "calls") {
		t.Fatalf("dashboard %.300s", s)
	}
	var batch []bk.Directive
	for _, v := range page.Reports {
		f := v.Features[0]
		batch = append(batch, bk.Directive{Tenant: v.Tenant, Catalog: v.Catalog, Key: f.Key, Target: f.Target, Percent: 0})
	}
	b, _ := json.Marshal(batch)
	if x := call("desk", "/rollout", string(b), 200); strings.Count(x, "\"applied\"") != 2 {
		t.Fatal(x)
	}
	if x := call("desk", "/rollout", string(b), 200); strings.Count(x, "\"stale\"") != 2 {
		t.Fatal(x)
	}
	call("north", "/api/actions/log_call", `{"id":100,"version":1,"message":"test"}`, 403)
	call("south", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 403)
	for i := range batch {
		batch[i].Percent = 100
		batch[i].Generation++
	}
	b, _ = json.Marshal(batch)
	if x := call("desk", "/rollout", string(b), 200); strings.Count(x, "\"applied\"") != 2 {
		t.Fatal(x)
	}
	call("south", "/api/actions/dispatch", `{"id":401,"version":1,"ord_tec_owner_fk":2}`, 200)
	db, e := sql.Open("pgx", os.Getenv("BK_HUB"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("UPDATE bk_hub.tenant_tnt SET observed=now()-interval '2 hours' WHERE tenant='north'"); e != nil {
		t.Fatal(e)
	}
	if x := call("desk", "/api/portfolio", "", 200); !strings.Contains(x, `"Stale":["north"]`) || !strings.Contains(x, `"MRR":0`) {
		t.Fatal(x)
	}
}
