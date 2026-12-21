package main

import (
	"encoding/json"
	bk "github.com/ckluis/binnenkern/framework"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func checkOperator(t *testing.T, next http.Handler) {
	t.Helper()
	users := []bk.Operator{}
	for _, role := range []string{"operations", "support", "aggregate"} {
		users = append(users, bk.Operator{Login: role, Secret: strings.Repeat(role, 6), Role: role, Tenants: []string{"north", "south"}})
	}
	h, e := bk.OperatorFleet(next, map[string]string{"north.test": "north", "south.test": "south"}, bk.OperatorDirectory{Host: "desk.test", Users: users})
	if e != nil {
		t.Fatal(e)
	}
	call := func(host, path, login, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "https://"+host+".test"+path, strings.NewReader(body))
		if host == "desk" {
			req.SetBasicAuth(login, strings.Repeat(login, 6))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			req.SetBasicAuth("member", login)
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Origin", "https://"+host+".test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s %d %.160s", host, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("desk", "/", "north", "", 401)
	call("desk", "/api/contacts", "operations", "", 404)
	data := call("desk", "/api/portfolio", "operations", "", 200)
	if !strings.Contains(data, "north") || !strings.Contains(data, "south") || strings.Contains(data, "Elena") {
		t.Fatal(data)
	}
	if x := call("desk", "/api/portfolio", "aggregate", "", 200); !strings.Contains(x, `"Suppressed":true`) || strings.Contains(x, "north") {
		t.Fatal(x)
	}
	if x := call("desk", "/", "support", "", 200); !strings.Contains(x, "Inspect record") {
		t.Fatal(x)
	}
	grant := func(field string) string {
		raw := call("north", "/api/operator", "north", `{"Op":"grant","Operator":"support","Resource":"contacts","Record":201,"Ticket":"case-25","Minutes":5,"Reveal":"`+field+`"}`, 200)
		var res struct{ Grant int }
		if json.Unmarshal([]byte(raw), &res) != nil || res.Grant < 1 {
			t.Fatal(raw)
		}
		return strconv.Itoa(res.Grant)
	}
	if !strings.Contains(call("north", "/platform/access", "north", "", 200), "Grant read access") {
		t.Fatal("no grant page")
	}
	k := grant("")
	body := "tenant=north&grant=" + k
	call("desk", "/support", "operations", body, 403)
	call("desk", "/support", "support", "tenant=south&grant="+k, 403)
	x := call("desk", "/support", "support", body, 200)
	if strings.Contains(x, "Elena") || strings.Contains(x, "555-") || !strings.Contains(x, "••••") {
		t.Fatal(x)
	}
	reply := `{"Op":"reply","Reply":"blocked","Grant":` + k + `}`
	call("north", "/api/operator", "north", reply, 200)
	call("desk", "/support", "support", body+"&reply=blocked", 403)
	thread := call("desk", "/support", "support", body+"&reply=investigating", 200)
	if !strings.Contains(thread, "We are blocked.") || !strings.Contains(thread, "investigating.") || strings.Contains(thread, "tenant/member") {
		t.Fatal("case messages")
	}
	if page := call("north", "/platform/access", "north", "", 200); !strings.Contains(page, "investigating.") || !strings.Contains(page, "We are blocked.") {
		t.Fatal("missing updates")
	}
	call("north", "/api/operator", "north", `{"Op":"revoke","Grant":`+k+`}`, 200)
	call("desk", "/support", "support", body, 403)
	call("north", "/api/operator", "north", reply, 403)
	x = call("desk", "/support", "support", "tenant=north&grant="+grant("con_name"), 200)
	if !strings.Contains(x, "Elena Brooks") || strings.Contains(x, "555-") || strings.Contains(x, "northwind.example") {
		t.Fatal(x)
	}
	call("desk", "/pause", "support", "tenant=north&confirm=pause", 403)
	call("desk", "/pause", "operations", "tenant=north&confirm=pause", 200)
	if x = call("north", "/api/operator", "north", "", 200); !strings.Contains(x, `"Paused":true`) || !strings.Contains(x, "operator/support") {
		t.Fatal(x)
	}
	if x = call("south", "/api/operator", "south", "", 200); strings.Contains(x, "operator/support") || !strings.Contains(x, `"Paused":false`) {
		t.Fatal(x)
	}
	call("north", "/api/operator", "north", `{"Op":"resume"}`, 200)
}
