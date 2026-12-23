package binnenkern_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// rewrite changes a JSON file of an application.
func rewrite(t *testing.T, path string, change func(any)) {
	t.Helper()
	b, e := os.ReadFile(path)
	var v any
	if e == nil {
		e = json.Unmarshal(b, &v)
	}
	if e == nil {
		change(v)
		b, e = json.Marshal(v)
	}
	if e == nil {
		e = os.WriteFile(path, b, 0o600)
	}
	if e != nil {
		t.Fatal(e)
	}
}

// A new record starts with the fields that Short names. What the address
// fills in comes along, and a record that exists shows everything.
func TestShortForm(t *testing.T) {
	dir := listing(t)
	short := func(names ...any) {
		rewrite(t, filepath.Join(dir, "app.json"), func(v any) {
			v.(map[string]any)["Presentation"].(map[string]any)["orders"].(map[string]any)["Short"] = names
		})
	}
	page := `<main id="app" live>{{range formParts "orders" (query "id")}}{{if .More}}more{{else}}first{{end}}{{range .Fields}} {{.Name}}{{end}};{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages", "short.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	short("sor_name", "sor_usr_fk")
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/short"), "first sor_name sor_usr_fk;more sor_status sor_date;")
	has(t, a.get("/short?sor_date=2026-02-01"), "first sor_name sor_usr_fk sor_date;more sor_status;</main>")
	has(t, a.get("/short?id=1"), "first sor_id", "sor_total")
	without(t, a.get("/short?id=1"), "more")

	for _, bad := range [][]any{{"sor_nothing"}, {"sor_name"}, {"sor_name", "sor_usr_fk", "sor_total"}, {"sor_name", "sor_usr_fk", "sor_name"}} {
		short(bad...)
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			x.Close()
			t.Errorf("a short form with %v was accepted", bad)
		}
	}
}

// Names of people stand on the pages of an administrator, but not in what the
// framework writes down.
func TestPersonalNamesOnPages(t *testing.T) {
	dir := listing(t)
	rewrite(t, filepath.Join(dir, "registry.json"), func(v any) {
		for _, r := range v.([]any) {
			for _, f := range r.(map[string]any)["fields"].([]any) {
				if f := f.(map[string]any); f["name"] == "usr_name" {
					f["privacy"] = map[string]any{"class": "personal", "subject": "person", "purpose": "work"}
				}
			}
		}
	})
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders.html"), []byte(`<main id="app" source="orders" live>{{range .rows}}{{recordTitle "users" .sor_usr_fk}} {{cell (field "sor_usr_fk") .}};{{end}}</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/orders"), "Ben Ben;")
	without(t, a.get("/orders"), "User #")
}

// Whoever chose light or dark gets every page that way from the first moment.
func TestThemeOfBrowser(t *testing.T) {
	dir := listing(t)
	if e := os.WriteFile(filepath.Join(dir, "pages", "plain.html"), []byte(`<!doctype html><html lang="en"><body><main id="app" live>{{plain 1}}</main></body></html>`), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	for value, want := range map[string]string{"dark": `<html data-theme="dark" lang="en"`, "light": `<html data-theme="light" lang="en"`, "": `<html lang="en"`, `x-onload`: `<html lang="en"`} {
		r := httptest.NewRequest("GET", "/app/plain", nil)
		r.Host = "localhost"
		r.AddCookie(&http.Cookie{Name: "bk_theme", Value: value})
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("%q: %s", value, w.Body.String())
		}
	}
}

// A list is not put in groups by what is private, and nothing offers it.
func TestPrivateGroups(t *testing.T) {
	dir := listing(t)
	rewrite(t, filepath.Join(dir, "registry.json"), func(v any) {
		for _, r := range v.([]any) {
			for _, f := range r.(map[string]any)["fields"].([]any) {
				if f := f.(map[string]any); f["name"] == "sor_date" {
					f["private"] = true
				}
			}
		}
	})
	if e := os.WriteFile(filepath.Join(dir, "pages", "orders.html"), []byte(`<main id="app" source="orders" live>{{range groups "orders" .rows .allRows}}[{{.field}}{{.label}}]{{end}}{{range groupBy "orders"}} {{.name}}{{end}}</main>`), 0o600); e != nil {
		t.Fatal(e)
	}
	a := open(t, bk.Options{Dir: dir})
	has(t, a.get("/orders?group=sor_date"), "[] ", " sor_status")
	without(t, a.get("/orders?group=sor_date"), "sor_date")
}
