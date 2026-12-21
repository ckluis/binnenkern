package binnenkern

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAggregateProjection(t *testing.T) {
	hosts := map[string]string{}
	u := Operator{Login: "analyst", Secret: strings.Repeat("test", 8), Role: "aggregate"}
	for i := range 5 {
		k := fmt.Sprintf("private%d", i)
		hosts[k+".test"] = k
		u.Tenants = append(u.Tenants, k)
	}
	offline := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := r.Context().Value(fleetKey{}).(*fleetCall)
		if !ok || c.Op != "report" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected request")
		}
		if offline && c.Tenant == "private4" {
			w.WriteHeader(503)
			return
		}
		c.Report = &TenantReport{Tenant: c.Tenant, Trials: 20, Misses: 1, Plan: "secretplan"}
		c.Err = nil
	})
	h, err := OperatorFleet(next, hosts, OperatorDirectory{Host: "desk.test", Users: []Operator{u}})
	if err != nil {
		t.Fatal(err)
	}
	for _, fail := range []bool{false, true} {
		offline = fail
		r := httptest.NewRequest("GET", "https://desk.test/api/portfolio?tenant=private1", nil)
		r.SetBasicAuth(u.Login, u.Secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		raw := w.Body.String()
		if w.Code != 200 || strings.Contains(raw, "private") || strings.Contains(raw, "secretplan") {
			t.Fatal(raw)
		}
		if fail && (!strings.Contains(raw, `"Suppressed":true`) || !strings.Contains(raw, `"Total":0`)) || !fail && (!strings.Contains(raw, `"Total":100`) || !strings.Contains(raw, `"Misses":5`)) {
			t.Fatal(raw)
		}
	}
}
