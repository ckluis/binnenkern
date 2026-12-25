package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// A server that starts with no tenant at all takes in somebody who signs up,
// and keeps the workspaces in the bounded pool.
func TestSignUpServer(t *testing.T) {
	at := os.Getenv("BK_SIGNUP_TEST_DATABASE")
	if at == "" {
		t.Skip("workspaces of their own need PostgreSQL")
	}
	dir := t.TempDir()
	os.Chmod(dir, 0700)
	app := filepath.Join(dir, "app")
	if e := os.CopyFS(app, os.DirFS("../../apps/fieldwork")); e != nil {
		t.Fatal(e)
	}
	os.RemoveAll(filepath.Join(app, ".data"))
	edit := func(name string, change func(raw []byte) any) {
		raw, _ := os.ReadFile(filepath.Join(app, name))
		out, _ := json.Marshal(change(raw))
		if e := os.WriteFile(filepath.Join(app, name), out, 0600); e != nil {
			t.Fatal(e)
		}
	}
	edit("app.json", func(raw []byte) any {
		var x map[string]any
		json.Unmarshal(raw, &x)
		x["Singles"], x["Accounts"] = []string{"firm"}, map[string]any{}
		x["SignUp"] = map[string]any{"Resource": "firm", "Name": "frm_name"}
		return x
	})
	edit("registry.json", func(raw []byte) any {
		var x []any
		json.Unmarshal(raw, &x)
		field := func(name, label, kind string) any {
			return map[string]any{"name": name, "label": label, "type": kind, "description": "A field."}
		}
		return append(x, map[string]any{"route": "firm", "table": "firm_frm", "fields": []any{field("frm_id", "id", "integer"), field("frm_version", "version", "integer"), field("frm_name", "name", "string")}})
	})
	edit("seed.json", func(raw []byte) any {
		var x map[string]any
		json.Unmarshal(raw, &x)
		x["firm"] = []any{map[string]any{"id": 1, "version": 1, "name": "Fieldwork"}}
		return x
	})
	write := func(name string, x any) string {
		b, _ := json.Marshal(x)
		path := filepath.Join(dir, name)
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
		return path
	}
	letters, kept := filepath.Join(dir, "letters"), filepath.Join(dir, "kept")
	os.Mkdir(letters, 0700)
	os.Mkdir(kept, 0700)
	file := write("signup.json", map[string]any{"Address": "http://start.localhost:8200", "Domain": "localhost", "DatabaseEnv": "BK_SIGNUP_TEST_DATABASE", "Prefix": os.Getenv("BK_SIGNUP_TEST_PREFIX"), "Directory": kept,
		"Workspace": map[string]any{"Dir": app, "MaxResidentRows": 1000, "MailFile": write("mail.json", map[string]string{"folder": letters, "from": "hello@example.com"})}})
	if _, e := openHall(file, map[string]deployment{"start.localhost": {Tenant: "one"}}, true); e == nil {
		t.Fatal("a tenant and the sign-up share an address")
	}
	hall, e := openHall(file, nil, false)
	if e != nil {
		t.Fatal(e)
	}
	pool, e := newPool(nil, 1, hall)
	if e != nil {
		t.Fatal(e)
	}
	server := besideHall(hall, pool)
	t.Cleanup(func() {
		for _, r := range pool.live {
			r.close()
		}
		list := hall.List(context.Background())
		hall.Close()
		db, _ := sql.Open("pgx", at)
		defer db.Close()
		for _, w := range list {
			if _, e := db.Exec(`DROP DATABASE IF EXISTS "` + w.Database + `" WITH (FORCE)`); e != nil {
				t.Error(e)
			}
		}
	})
	send := func(method, host, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://"+host+":8200"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		return w
	}
	if w := send("GET", "quay.localhost", "/app/", nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	stamp := regexp.MustCompile(`name="form" value="([^"]+)"`).FindStringSubmatch(send("GET", "start.localhost", "/", nil).Body.String())
	time.Sleep(3500 * time.Millisecond)
	if w := send("POST", "start.localhost", "/", url.Values{"form": {stamp[1]}, "email": {"ann@quay.example"}}); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	key := ""
	for i := 0; key == "" && i < 100; i++ {
		time.Sleep(50 * time.Millisecond)
		files, _ := filepath.Glob(filepath.Join(letters, "*"))
		for _, name := range files {
			raw, _ := os.ReadFile(name)
			if m, e := mail.ReadMessage(bytes.NewReader(raw)); e == nil {
				text, _ := io.ReadAll(quotedprintable.NewReader(m.Body))
				if m := regexp.MustCompile(`key=([A-Za-z0-9_-]{43})`).FindSubmatch(text); m != nil {
					key = string(m[1])
				}
			}
		}
	}
	if w := send("POST", "start.localhost", "/start", url.Values{"key": {key}, "company": {"Quay"}, "person": {"Ann"}}); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	for i := 0; send("GET", "quay.localhost", "/app/", nil).Code == 404; i++ {
		if i > 600 {
			t.Fatal("no workspace")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if w := send("GET", "quay.localhost", "/app/", nil); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "/app/login") {
		t.Fatal(w.Code, w.Header())
	}
	to, _ := url.Parse(send("POST", "start.localhost", "/start", url.Values{"key": {key}}).Header().Get("Location"))
	if w := send("GET", to.Hostname(), to.RequestURI(), nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Welcome, Ann") {
		t.Fatal(w.Code, w.Body)
	}
	pool.sweep(t.Context())

	// The command of the operator reaches a server that runs.
	run := func(args ...string) (string, int) {
		var out bytes.Buffer
		code := workspacesCommand(append([]string{"-signup", file}, args...), &out, &out)
		return out.String(), code
	}
	if text, code := run(); code != 0 || !strings.Contains(text, "ann@quay.example") {
		t.Fatal(code, text)
	}
	if text, code := run("stop", "quay"); code != 0 || !strings.Contains(text, "stopped") {
		t.Fatal(code, text)
	}
	time.Sleep(3200 * time.Millisecond)
	if w := send("GET", "quay.localhost", "/app/", nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "stopped") {
		t.Fatal(w.Code, w.Body)
	}
	pool.sweep(t.Context())
	if len(pool.live) != 0 {
		t.Fatal("a stopped workspace still runs")
	}
	if _, code := run("start", "quay"); code != 0 {
		t.Fatal(code)
	}
	if _, code := run("drop", "quay"); code == 0 {
		t.Fatal("dropped a workspace")
	}
	time.Sleep(3200 * time.Millisecond)
	if w := send("GET", "quay.localhost", "/app/", nil); w.Code != 303 {
		t.Fatal(w.Code)
	}
}
