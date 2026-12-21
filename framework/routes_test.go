package binnenkern_test

import (
	bk "github.com/ckluis/binnenkern/framework"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageMount(t *testing.T) {
	o := bk.Options{Dir: "../apps/fieldwork", Password: "pass", AppPrefix: "desk", CheckOnly: true}
	a := open(t, o)
	request := func(path string, auth bool, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		if auth {
			r.SetBasicAuth("demo", "pass")
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s got %d expected %d %.150s", path, w.Code, code, w.Body.String())
		}
		return w
	}
	for _, path := range []string{"/", "/site.css", "/desk/login"} {
		s := request(path, false, 200).Body.String()
		if strings.Contains(s, "live.js") || strings.Contains(s, "Northwind") || strings.Contains(s, "{{app}}") || path != "/site.css" && !strings.Contains(s, "/desk/") {
			t.Error(path)
		}
	}
	for _, path := range []string{"/desk/", "/desk/opportunities", "/desk/studio", "/api/opportunities", "/static/workspace.css", "/desk/feedback", "/desk/guide", "/desk/help"} {
		request(path, false, 401)
	}
	for _, path := range []string{"/app/", "/desk/api/opportunities", "/desk/static/workspace.css", "/desk/../accounts"} {
		request(path, true, 404)
	}
	for _, path := range []string{"/desk/opportunities/100", "/desk/search?q=Northwind", "/desk/opportunities?mode=board", "/static/workspace.css", "/desk/guide", "/desk/help"} {
		request(path, true, 200)
	}
	s := request("/desk/", true, 200).Body.String()
	for _, part := range []string{`href="/desk/opportunities/100"`, `href="/desk/help"`, `data-base="/desk"`, `data-home="/opportunities"`, `href="/static/workspace.css"`} {
		if !strings.Contains(s, part) {
			t.Error(part)
		}
	}
	if got := request("/opportunities?mode=board", true, 307).Header().Get("Location"); got != "/desk/opportunities?mode=board" {
		t.Error(got)
	}
	r := httptest.NewRequest("POST", "http://localhost/actions/opportunities/100", strings.NewReader("opp_version=1&opp_amount=123000"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.SetBasicAuth("demo", "pass")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != 303 || w.Header().Get("Location") != "/desk/opportunities" {
		t.Errorf("%d %s %.100s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	for _, prefix := range []string{"../app", "pipeline", "deals", "api", "static", "opportunities", "login", "help"} {
		o.AppPrefix = prefix
		if app, err := bk.Open(o); err == nil {
			app.Close()
			t.Error(prefix)
		}
	}
	relay := open(t, bk.Options{Dir: "../apps/dispatch", CheckOnly: true})
	if !strings.Contains(relay.get("/"), "/app/login") || !strings.Contains(relay.get("/app/"), "/app/board") {
		t.Error("Relay links")
	}
}
