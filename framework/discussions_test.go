package binnenkern_test

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// talking adds discussions to the inbox fixture.
func talking(t *testing.T) string {
	t.Helper()
	dir := waiting(t, func(app map[string]any) {
		var d any
		if e := json.Unmarshal([]byte(`{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed"},
			"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},
			"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"},
			"Owners":{"orders":"sor_usr_fk"}}`), &d); e != nil {
			t.Fatal(e)
		}
		app["Discussions"] = d
		seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
		seller["Pages"], seller["Home"] = []any{"orders", "desk"}, "desk"
	})
	file := filepath.Join(dir, "registry.json")
	b, e := os.ReadFile(file)
	var model, more []any
	if e == nil {
		e = json.Unmarshal(b, &model)
	}
	if e == nil {
		e = json.Unmarshal([]byte(`[
		{"route":"messages","table":"message_msg","fields":[
			{"name":"msg_id","label":"Message ID","type":"integer","description":"Message ID."},
			{"name":"msg_version","label":"Version","type":"integer","description":"Version."},
			{"name":"msg_about","label":"About","type":"string","any":true,"description":"About."},
			{"name":"msg_text","label":"Text","type":"string","limit":4000,"privacy":{"class":"text","subject":"employee","purpose":"operations"},"description":"Text."},
			{"name":"msg_usr_fk","label":"Written by","type":"integer","description":"Written by."},
			{"name":"msg_at","label":"At","type":"string","description":"At."},
			{"name":"msg_edited","label":"Edited","type":"string","description":"Edited.","optional":true},
			{"name":"msg_removed","label":"Removed","type":"boolean","description":"Removed."}]},
		{"route":"mentions","table":"mention_mnt","fields":[
			{"name":"mnt_id","label":"Mention ID","type":"integer","description":"Mention ID."},
			{"name":"mnt_version","label":"Version","type":"integer","description":"Version."},
			{"name":"mnt_msg_fk","label":"Message","type":"integer","description":"Message."},
			{"name":"mnt_target","label":"Target","type":"string","any":true,"description":"Target."}]},
		{"route":"follows","table":"follow_flw","fields":[
			{"name":"flw_id","label":"Follow ID","type":"integer","description":"Follow ID."},
			{"name":"flw_version","label":"Version","type":"integer","description":"Version."},
			{"name":"flw_usr_fk","label":"Person","type":"integer","description":"Person."},
			{"name":"flw_about","label":"About","type":"string","any":true,"description":"About."},
			{"name":"flw_seen","label":"Seen","type":"integer","description":"Seen."},
			{"name":"flw_muted","label":"Muted","type":"boolean","description":"Muted."}]}]`), &more)
	}
	if e == nil {
		b, e = json.Marshal(append(model, more...))
	}
	if e == nil {
		e = os.WriteFile(file, b, 0o600)
	}
	page := `<main source="orders" record=":id" live>{{with discussion "orders" .sor_id}}{{.count}} messages, {{.new}} new, {{.older}} older{{range .items}}
<p>{{.id}} {{.name}}: {{.html}}{{if .edited}} edited{{end}}{{if .mine}} mine{{end}}</p>{{end}}{{end}}
back{{range mentionedIn "orders" .sor_id}} {{.number}} {{.name}} {{.html}}{{end}}</main>`
	if e == nil {
		e = os.WriteFile(filepath.Join(dir, "pages", "orders", "[id].html"), []byte(page), 0o600)
	}
	if e != nil {
		t.Fatal(e)
	}
	return dir
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestDiscussions(t *testing.T) {
	o := bk.Options{Dir: talking(t), DatabaseURL: os.Getenv("BK_TALK_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "ada", User: 1, Role: "seller", Secret: "ada"}, {Login: "admin", User: 1, Role: "admin", Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"
	for _, owner := range []string{"1", "2"} {
		a.do("POST", "/api/orders", `{"sor_name":"Desks `+owner+`","sor_date":"2026-01-09","sor_usr_fk":`+owner+`,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":70}]}`, 200)
	}
	talk := func(token string, want int, pairs ...string) string {
		t.Helper()
		form := url.Values{}
		for i := 0; i < len(pairs); i += 2 {
			form.Add(pairs[i], pairs[i+1])
		}
		path := "/api/discussions"
		if form.Has("item") {
			path = "/api/inbox"
		}
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Accept", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%v: %d %s", pairs, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	as := func(token, method, path string, want int) string {
		t.Helper()
		a.token = token
		return a.do(method, path, "", want)
	}

	// Order 2 belongs to person 1 and order 3 to person 2. A seller cannot read
	// what is said about an order of somebody else, nor add to it.
	talk("admin", 200, "about", "SOR-3", "text", "Can @Ben check SOR-2 against https://example.com/a?b=1&c=2, please? <b>Thanks</b>\nmail me@Ben")
	page := as("ben", "GET", "/orders/3", 200)
	has(t, page, "1 messages, 1 new", `<span class="bk-person" data-me>@Ben</span> check SOR-2 against <a href="https://example.com/a?b=1&amp;c=2" target="_blank" rel="noopener noreferrer nofollow">`, "&lt;b&gt;Thanks", "mail me@Ben")
	without(t, page, "/orders/2")
	has(t, as("admin", "GET", "/orders/3", 200), "0 new", `/orders/2" title="Order · Desks 1">SOR-2</a>`, " mine")
	has(t, as("admin", "GET", "/orders/2", 200), "back SOR-3 Ada")
	talk("admin", 200, "about", "orders/2", "text", "Not for @Ben, see SOR-3")
	has(t, as("ben", "GET", "/api/inbox", 200), `"key":"discussions/orders/3"`, "Ada mentioned you", `"when":"talk"`)
	without(t, as("ben", "GET", "/api/inbox", 200), "Not for")
	without(t, as("ben", "GET", "/orders/3", 200), "SOR-2 Ada", "Not for")
	as("ben", "GET", "/api/discussions?about=orders/2", 404)
	talk("ben", 404, "about", "orders/2", "text", "Hello")
	talk("ben", 422, "about", "orders/3", "text", "  ")
	talk("ben", 422, "about", "orders/3", "text", strings.Repeat("a", 20001))
	// An order is no channel.
	for _, do := range []string{"join", "leave", "invite"} {
		talk("ben", 404, "do", do, "about", "orders/3", "person", "1")
	}
	// Nothing happens to a message that is not there.
	for _, do := range []string{"edit", "remove"} {
		talk("ben", 404, "do", do, "id", "999", "text", "Hello")
	}
	talk("ben", 404, "about", "orders/99", "text", "Hello")
	talk("ben", 404, "about", "messages/1", "text", "Hello")
	has(t, as("admin", "GET", "/api/discussions?about=orders/2&people=b", 200), `"name":"Ben","reads":false`)
	has(t, as("admin", "GET", "/api/discussions?about=orders/3&people=b", 200), `"name":"Ben","reads":true`)

	// Reading clears the inbox, and an answer tells the others.
	talk("ben", 200, "do", "seen", "about", "orders/3", "id", "1")
	has(t, as("ben", "GET", "/orders/3", 200), "0 new")
	has(t, talk("ben", 200, "about", "orders/3", "text", "Done"), `"id":3`)
	has(t, as("admin", "GET", "/api/inbox", 200), "Ben: Done")
	talk("admin", 200, "do", "read", "item", "discussions/orders/3")
	without(t, as("admin", "GET", "/api/inbox", 200), "Ben: Done")

	// Only the author changes a message. A removed one keeps no text.
	talk("admin", 403, "do", "edit", "id", "3", "text", "Mine now")
	talk("ben", 403, "do", "remove", "id", "1")
	talk("ben", 200, "do", "edit", "id", "3", "text", "Done, see SOR-3 and SOR-1")
	has(t, as("ben", "GET", "/orders/3", 200), "SOR-1</a> edited")
	has(t, as("admin", "GET", "/orders/1", 200), "back SOR-3 Ben Done")
	talk("ben", 200, "do", "remove", "id", "3")
	without(t, as("admin", "GET", "/orders/1", 200), "back SOR-3")
	without(t, as("admin", "GET", "/api/messages", 200), "Done")

	// A muted record speaks up only for a mention.
	talk("ben", 200, "do", "mute", "about", "orders/3")
	talk("admin", 200, "about", "orders/3", "text", "Anyone?")
	without(t, as("ben", "GET", "/api/inbox", 200), "Anyone")
	talk("admin", 200, "about", "orders/3", "text", "@ben?")
	has(t, as("ben", "GET", "/api/inbox", 200), "mentioned you: @ben?", `"messages":1`)
	talk("ben", 200, "do", "read", "item", "discussions/orders/3")
	has(t, as("ben", "GET", "/api/inbox", 200), `"resource":"orders"`)

	// Nobody writes these records directly, or in the name of somebody else.
	a.token = "admin"
	a.do("POST", "/api/messages", `{"msg_about":"orders/3","msg_text":"Hi","msg_usr_fk":2,"msg_at":"now","msg_removed":false}`, 422)
	has(t, a.rpc("tools/call", `{"name":"post_message","arguments":{"about":"SOR-3","text":"From an agent"}}`), "orders/3")
	has(t, a.rpc("tools/call", `{"name":"discussion","arguments":{"about":"SOR-3"}}`), "From an agent", "mentionedIn")
	a.token = "ben"
	a.do("GET", "/api/messages", "", 404)
	without(t, a.rpc("tools/list", `{}`), "create_messages")
}
