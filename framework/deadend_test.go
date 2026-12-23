package binnenkern_test

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Somebody who opens a wrong address in a browser gets a page that says what
// happened. Programs get the same plain text as before.
func TestDeadEnds(t *testing.T) {
	dir := listing(t)
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, "pages", name)
		if e := os.MkdirAll(filepath.Dir(p), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	o := bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	a := open(t, o)
	h := a.h
	ask := func(who, method, path string, browser bool) (int, string, string) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		r.Host = "localhost"
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		if browser {
			r.Header.Set("Sec-Fetch-Mode", "navigate")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Header().Get("Content-Type"), w.Body.String()
	}
	check := func(who, path string, code int, want ...string) {
		t.Helper()
		got, kind, body := ask(who, "GET", path, true)
		if got != code || !strings.HasPrefix(kind, "text/html") {
			t.Fatalf("%s %s: %d %s %s", who, path, got, kind, body)
		}
		for _, x := range want {
			if !strings.Contains(body, x) {
				t.Errorf("%s %s: no %q in %s", who, path, x, body)
			}
		}
	}

	// Without a page of the application the framework has one.
	check("admin", "/app/nothing", 404, "<h1>This page does not exist</h1>", `href="/app/"`)
	check("", "/app/orders", 401, "<h1>You cannot open this</h1>")
	write("broken.html", `<main id="app" live>{{.nothing}}</main>`)
	check("admin", "/app/broken", 500, "<h1>Something went wrong</h1>")
	if _, _, body := ask("admin", "GET", "/app/broken", true); strings.Contains(body, "nothing") {
		t.Errorf("the page tells how it is built: %s", body)
	}

	write("problem.html", `<main id="app" live>{{with problem}}{{.kind}}|{{.code}}|{{.text}}|{{.record}}|{{.id}}|{{.list}}|{{.back}}|{{range .others}}{{.href}}{{end}}|{{end}}</main>`)
	write("users/[id].html", `<main id="app" source="users" live>{{usr_name}}</main>`)
	check("admin", "/app/nothing", 404, "missing|404|||0||||")
	check("admin", "/app/orders/77", 404, "missing|404||", "|77|/orders|||")
	check("admin", "/app/orders?where=sor_total:gte:much", 422, "refused|422|One of the filters", "|/orders||")
	check("admin", "/app/broken", 500, "broken|500||")
	check("admin", "/app/problem", 404, "missing|404|")
	// A page that the role has not got is closed. Whether the record exists
	// stays unsaid.
	check("ben", "/app/users/1", 404, "closed|404||")
	// Help is for every role, also when the application has a page for it.
	write("help/index.html", `<main id="app" live>Help for you</main>`)
	check("ben", "/app/help", 200, "Help for you")
	check("ben", "/help", 200, "Help for you")
	check("ben", "/app/users/99", 404, "closed|404||")
	check("ben", "/app/nothing/1", 404, "missing|404||")

	for _, path := range []string{"/app/nothing", "/app/orders/77"} {
		if code, kind, body := ask("admin", "GET", path, false); code != 404 || !strings.HasPrefix(kind, "text/plain") || strings.Contains(body, "missing") {
			t.Errorf("%s for a program: %d %s %s", path, code, kind, body)
		}
	}
	if code, kind, _ := ask("admin", "GET", "/api/orders/77", true); code != 404 || !strings.HasPrefix(kind, "text/") {
		t.Errorf("a record of the api: %d %s", code, kind)
	}
}

// When another page of a role shows the record of a closed page, the page
// about the problem leads there.
func TestDeadEndLeadsOn(t *testing.T) {
	dir := listing(t)
	for name, text := range map[string]string{
		"problem.html":     `<main id="app" live>{{with problem}}{{.kind}}:{{.title}}{{range .others}} {{.page}} {{.href}}{{end}}:{{range .facts}} {{.label}}={{.value}}{{end}}{{end}}</main>`,
		"queue/[id].html":  `<main id="app" source="orders" live>{{sor_name}}</main>`,
		"orders/[id].html": `<main id="app" source="orders" live>{{sor_name}}</main>`,
	} {
		p := filepath.Join(dir, "pages", name)
		if e := os.MkdirAll(filepath.Dir(p), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	b, e := os.ReadFile(filepath.Join(dir, "app.json"))
	if e != nil {
		t.Fatal(e)
	}
	b = []byte(strings.Replace(string(b), `"Pages":["orders"]`, `"Pages":["queue"]`, 1))
	b = []byte(strings.Replace(string(b), `"Shared":["users"]`, `"Shared":["products"]`, 1))
	if e = os.WriteFile(filepath.Join(dir, "app.json"), b, 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}}})
	r := httptest.NewRequest("GET", "/app/orders/1", nil)
	r.Host = "localhost"
	r.Header.Set("Authorization", "Bearer ben")
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	has(t, w.Body.String(), "closed:", "Opening order queue /queue/1:", " Status=Draft")
	// A link to a kind of record they cannot see stays out.
	without(t, w.Body.String(), "Owner=")
	r = r.Clone(r.Context())
	r.URL.Path = "/app/orders/999"
	w = httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	has(t, w.Body.String(), "closed::")
	// A kind of record without a page of its own keeps the plain workspace.
	a.token = "ben"
	has(t, a.get("/products"), "My workspace")
}
