package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// chatFiles is an application with channels, direct messages and deals to talk
// about. Changes come in pairs.
func chatFiles(t testing.TB, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, no = `,"optional":true`, `,"default":false`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("deals", "deal_dea", "dea", field("dea_name", "string", ""), field("dea_usr_fk", "integer", "")),
		table("channels", "channel_chn", "chn", field("chn_name", "string", `,"limit":120`), field("chn_private", "boolean", no), field("chn_direct", "boolean", no), field("chn_key", "string", optional), field("chn_archived", "boolean", no)),
		table("seats", "seat_sea", "sea", field("sea_chn_fk", "integer", ""), field("sea_usr_fk", "integer", `,"within":["sea_chn_fk"]`), field("sea_here", "boolean", `,"default":true`)),
		table("messages", "message_msg", "msg", field("msg_about", "string", `,"any":true`), field("msg_text", "string", `,"limit":4000,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`), field("msg_usr_fk", "integer", ""), field("msg_at", "string", ""), field("msg_edited", "string", optional), field("msg_removed", "boolean", ""), field("msg_msg_under_fk", "integer", optional)),
		table("mentions", "mention_mnt", "mnt", field("mnt_msg_fk", "integer", ""), field("mnt_target", "string", `,"any":true`)),
		table("follows", "follow_flw", "flw", field("flw_usr_fk", "integer", ""), field("flw_about", "string", `,"any":true`), field("flw_seen", "integer", ""), field("flw_muted", "boolean", "")),
		table("signs", "sign_sgn", "sgn", field("sgn_msg_fk", "integer", ""), field("sgn_usr_fk", "integer", ""), field("sgn_sign", "string", `,"enum":["yes","eyes"]`)),
	}, ",") + "]"
	app := `{"name":"Talk","home":"/deals","IdentityResource":"users","DefaultUser":1,
	"Circles":{"channels":{"Private":"chn_private","Members":"seats","Of":"sea_chn_fk","Who":"sea_usr_fk","Active":"sea_here","Creator":true}},
	"Discussions":{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed","Under":"msg_msg_under_fk"},
		"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},
		"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"},
		"Reactions":{"Resource":"signs","Message":"sgn_msg_fk","Person":"sgn_usr_fk","Sign":"sgn_sign"},
		"Rooms":{"Resource":"channels","Name":"chn_name","Direct":"chn_direct","Key":"chn_key","Archived":"chn_archived"},
		"Owners":{"deals":"dea_usr_fk"}},
	"Policies":{"maker":{"Shared":["users","deals","channels","seats"],"Pages":["deals","channels"],"Create":["deals","channels"],"Edit":["deals","channels"]},
		"helper":{"Shared":["users","channels","seats"],"Pages":["channels"]},
		"packer":{"Shared":["users"]}}}`
	for i := 0; i < len(change); i += 2 {
		if !strings.Contains(app+model, change[i]) {
			t.Fatal("nothing to change:", change[i])
		}
		app, model = strings.Replace(app, change[i], change[i+1], 1), strings.Replace(model, change[i], change[i+1], 1)
	}
	dir := t.TempDir()
	message := `[{{.id}} {{.name}}: {{.html}}{{if .joined}} joined{{end}}{{if .new}} new{{end}}{{range .reactions}} {{.sign}}{{.count}}{{if .mine}}mine{{end}} by {{.names}}{{end}}{{if .answers}} answers:{{.answers}} of {{range .answerers}}{{.}},{{end}} new:{{.newAnswers}}{{end}}{{range .cards}} card:{{.number}}={{.title}}{{end}}{{range .closed}} closed:{{.}}{{end}}]`
	talk := `{{with discussion $r $id}}{{.count}} messages, {{.new}} new, {{.older}} older{{if not .may}} over{{end}}{{range .items}}
` + message + `{{end}}{{range .answered}}(answered {{.id}} {{.name}} {{.text}} {{.new}}){{end}}{{end}}{{with query "under"}}{{with answersTo .}}thread {{with .root}}` + message + `{{end}}{{range .items}}` + message + `{{end}}{{end}}{{end}}`
	for name, text := range map[string]string{"registry.json": model, "app.json": app,
		"seed.json":             `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Bo"},{"id":3,"version":1,"name":"Cy"},{"id":4,"version":1,"name":"Di"},{"id":5,"version":1,"name":"Eve"}],"deals":[{"id":1,"version":1,"name":"Boats","usr_fk":2}]}`,
		"pages/deals/[id].html": `{{$r := "deals"}}{{$id := .dea_id}}<main source="deals" record=":id" live>` + talk + `{{range mentionedIn $r $id}}named in {{.title}}{{end}}</main>`,
		"pages/channels/[id].html": `{{$r := "channels"}}{{$id := .chn_id}}<main source="channels" record=":id" live>{{with room $r $id}}{{.name}}{{if .direct}} direct{{end}}{{if .private}} private{{end}}{{if .archived}} archived{{end}}{{if .member}} member{{end}} with {{range .people}}{{.name}},{{end}}{{end}}
` + talk + `</main>`,
		"pages/channels/index.html": `<main source="channels" live>{{range rooms}}<{{.name}}{{if .direct}} direct{{end}}{{if .muted}} muted{{end}} {{.new}}/{{.forMe}} {{.by}}: {{.text}}>{{end}} {{with unread}}{{.rooms}} rooms, {{.forMe}} for me{{end}}{{range rows "channels"}} open:{{.chn_name}}{{end}}</main>`,
		"pages/deals/index.html":    `<main source="deals" live>{{range rows "deals"}}{{.dea_name}}{{end}}{{with assistant}} spent {{.used}}.{{end}}</main>`} {
		file := filepath.Join(dir, name)
		e := os.MkdirAll(filepath.Dir(file), 0o700)
		if e == nil {
			e = os.WriteFile(file, []byte(text), 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

type chat struct{ *suite }

func (a chat) as(who string) chat { a.token = who; return a }

// say sends a form of a discussion and gives the answer.
func (a chat) say(who string, want int, pairs ...string) map[string]any {
	a.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	r := httptest.NewRequest("POST", "http://localhost/api/discussions", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != want {
		a.t.Fatalf("%s %v: %d %s", who, pairs, w.Code, w.Body.String())
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}
func (a chat) page(who, path string) string {
	a.t.Helper()
	a.token = who
	return a.get(path)
}

// chatting opens the application. Bo and Ada make deals, Cy helps without
// seeing them, Di has no messages, and Ada also signs in as administrator.
func chatting(t *testing.T, o bk.Options, change ...string) chat {
	t.Helper()
	filled := o.Dir != ""
	if !filled {
		o.Dir = chatFiles(t, change...)
	}
	o.DatabaseURL = os.Getenv("BK_TALK_TEST_DATABASE")
	if o.DatabaseURL != "" && !filled {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ada", User: 1, Role: "maker", Secret: "ada"}, {Login: "bo", User: 2, Role: "maker", Secret: "bo"}, {Login: "cy", User: 3, Role: "helper", Secret: "cy"}, {Login: "di", User: 4, Role: "packer", Secret: "di"}, {Login: "root", User: 5, Role: "admin", Secret: "root"}}
	return chat{open(t, o)}
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestRooms(t *testing.T) { rooms(t, bk.Options{}) }

// TestRoomsOutside keeps the lists in PostgreSQL.
func TestRoomsOutside(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") == "" {
		t.Skip("needs BK_TALK_TEST_DATABASE")
	}
	dir := chatFiles(t)
	rooms(t, bk.Options{KeepRows: -1})
	// A server that starts now finds the messages in PostgreSQL, where another one
	// with room for them reads the same from memory.
	near, far := chatting(t, bk.Options{Dir: dir}), chatting(t, bk.Options{Dir: dir, KeepRows: -1})
	for _, who := range []string{"ada", "bo", "cy"} {
		for _, path := range []string{"/channels", "/channels/1", "/channels/2", "/channels/1?messages=1", "/deals/1"} {
			seen := []string{}
			for _, a := range []chat{near, far} {
				r := httptest.NewRequest("GET", "http://localhost"+path, nil)
				r.Header.Set("Authorization", "Bearer "+who)
				w := httptest.NewRecorder()
				a.h.ServeHTTP(w, r)
				page := w.Body.String()
				if i := strings.Index(page, "<main"); i >= 0 {
					page = page[i:]
				}
				seen = append(seen, fmt.Sprint(w.Code, page))
			}
			if seen[0] != seen[1] || strings.HasPrefix(seen[0], "500") {
				t.Errorf("%s at %s: from memory\n%s\nfrom PostgreSQL\n%s", who, path, seen[0], seen[1])
			}
		}
	}
	has(t, far.page("ada", "/channels/1"), "Hello", "DEA-1")
}

func rooms(t *testing.T, o bk.Options) {
	a := chatting(t, o)
	a.token = "ada"
	a.do("POST", "/api/channels", `{"chn_name":"Sales"}`, 200)
	a.do("POST", "/api/channels", `{"chn_name":"Board","chn_private":true}`, 200)

	// Whoever makes a channel is in it. An open one is there for all to read, and
	// whoever writes in it joins.
	has(t, a.page("ada", "/channels/1"), "Sales member with Ada,")
	a.say("ada", 200, "about", "channels/1", "text", "Hello")
	has(t, a.page("bo", "/channels/1"), "Sales with Ada,", "1 messages, 0 new", "Ada: Hello")
	without(t, a.page("bo", "/channels"), "<Sales")
	a.say("bo", 200, "do", "post", "about", "channels/1", "text", "I need help with DEA-1")
	has(t, a.page("bo", "/channels"), "&lt;Sales 0/0 Bo: I need help with DEA-1>")
	has(t, a.page("ada", "/channels"), "&lt;Sales 1/0 Bo", "1 rooms, 0 for me")
	a.say("cy", 200, "do", "join", "about", "channels/1")
	has(t, a.page("cy", "/channels"), "&lt;Sales 0/0")

	// A record in a message is a card for those who can open it. For others it is
	// closed, with nothing of the record.
	has(t, a.page("ada", "/channels/1"), "card:DEA-1=Boats", "1 new")
	page := a.page("cy", "/channels/1")
	has(t, page, "closed:DEA-1")
	without(t, page, "Boats", "card:")
	has(t, a.page("ada", "/deals/1"), "named in Sales")

	// A private channel does not exist for others.
	a.say("ada", 200, "about", "channels/2", "text", "Quiet, please")
	a.say("bo", 404, "about", "channels/2", "text", "Let me in")
	a.say("bo", 404, "do", "join", "about", "channels/2")
	a.token = "bo"
	a.do("GET", "/channels/2", "", 404)
	without(t, a.page("bo", "/channels"), "open:Board")
	a.say("bo", 422, "do", "invite", "about", "channels/1", "person", "9")
	a.say("bo", 422, "do", "invite", "about", "channels/1", "person", "deals/1")
	a.say("bo", 422, "do", "invite", "about", "channels/1", "person", "-1")
	a.say("bo", 404, "do", "leave", "about", "channels/2")
	a.say("bo", 422, "do", "react", "id", "1", "sign", "<b>")
	a.say("bo", 404, "do", "react", "id", "99", "sign", "👍")
	a.say("ada", 422, "do", "invite", "about", "channels/2", "person", "4") // no messages in this role
	a.say("ada", 200, "do", "invite", "about", "channels/2", "person", "2")
	has(t, a.page("bo", "/channels/2"), "Board private member with Ada,Bo,", "Added", "@Bo")
	has(t, a.page("bo", "/channels"), "&lt;Board 1/1")
	a.say("bo", 200, "do", "leave", "about", "channels/2")
	a.do("GET", "/channels/2", "", 404)
	a.say("ada", 422, "do", "leave", "about", "channels/2")
	a.say("ada", 200, "do", "invite", "about", "channels/2", "person", "users/2")
	a.say("bo", 200, "do", "leave", "about", "channels/1")
	has(t, a.page("bo", "/channels/1"), "Sales with Ada,Cy,")
	a.say("bo", 403, "do", "invite", "about", "channels/1", "person", "4")
	a.say("bo", 200, "do", "join", "about", "channels/1")

	// The same people find the same direct room, whoever starts.
	room := a.say("ada", 200, "to", "users/2", "text", "Lunch?")["about"]
	if again := a.say("bo", 200, "to", "1", "text", "Yes, at noon")["about"]; again != room {
		t.Fatalf("two rooms for the same people: %v %v", room, again)
	}
	if other := a.say("bo", 200, "do", "direct", "to", "1", "to", "3")["about"]; other == room {
		t.Fatal("three people share the room of two")
	}
	dm := "/" + room.(string)
	has(t, a.page("ada", "/channels"), "&lt;Bo direct 1/1 Bo: Yes, at noon>", "&lt;Bo, Cy direct 0/0")
	has(t, a.page("bo", dm), "Ada direct private member with Ada,Bo,", "2 messages, 0 new")
	a.token = "cy"
	a.do("GET", dm, "", 404)
	a.say("cy", 404, "about", room.(string), "text", "Hi")
	a.say("ada", 422, "do", "invite", "about", room.(string), "person", "3")
	a.say("ada", 422, "do", "leave", "about", room.(string))
	a.say("ada", 422, "to", "4", "text", "Hi")
	a.say("ada", 422, "to", "77", "text", "Hi")
	a.say("ada", 422, "text", "To nobody")
	has(t, a.page("ada", "/api/inbox"), `"title":"Bo"`, "Yes, at noon")
	if self := a.say("ada", 200, "do", "direct")["about"].(string); self == room {
		t.Fatal("notes to oneself are somewhere else")
	} else {
		has(t, a.page("ada", "/"+self), "Notes to yourself direct")
	}

	// Nobody takes a seat by an ordinary form, and a direct room stays as it is.
	for _, who := range []string{"bo", "root"} {
		a.token = who
		for path, body := range map[string]string{
			"/api/seats":            fmt.Sprintf(`{"sea_chn_fk":%s,"sea_usr_fk":5}`, strings.TrimPrefix(room.(string), "channels/")),
			"/api/channels":         `{"chn_name":"Trap","chn_direct":true,"chn_key":"1,3"}`,
			"/api/" + room.(string): `{"chn_version":1,"chn_private":false}`,
		} {
			method := map[bool]string{true: "PATCH", false: "POST"}[strings.Contains(path, "channels/")]
			r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+who)
			w := httptest.NewRecorder()
			a.h.ServeHTTP(w, r)
			if w.Code < 400 {
				t.Fatalf("%s %s %s: %d %s", who, path, body, w.Code, w.Body.String())
			}
		}
	}

	// An administrator opens channels, but not what others say to each other.
	has(t, a.page("root", "/channels/2"), "Quiet, please")
	without(t, a.page("root", dm), "Lunch", "noon")
	a.token = "root"
	a.do("GET", "/api/discussions?about="+room.(string), "", 404)
	for _, path := range []string{"/api/messages", "/api/messages/1", "/api/follows", "/api/signs"} {
		a.do("GET", path, "", 404)
	}
	without(t, a.get("/api/snapshot"), "Lunch", "Quiet")

	// Answers stand under a message, also an answer to an answer.
	first := fmt.Sprint(a.say("ada", 200, "about", "channels/1", "text", "Who takes the boats?")["id"])
	reply := fmt.Sprint(a.say("cy", 200, "about", "channels/1", "text", "I do", "under", first)["id"])
	a.say("bo", 200, "about", "channels/1", "text", "Thanks", "under", reply)
	a.say("bo", 404, "about", "channels/2", "text", "Elsewhere", "under", first)
	page = a.page("ada", "/channels/1?under="+first)
	has(t, page, "3 messages, 2 new", "answers:2 of Cy,Bo, new:2", "(answered "+first+" Ada Who takes the boats? 2)", "thread ["+first+" Ada", "Cy: I do", "Bo: Thanks")
	has(t, a.page("cy", "/api/inbox"), "Bo: Thanks") // they are part of it
	has(t, a.page("ada", "/channels"), "&lt;Sales 2/2")
	secret := fmt.Sprint(a.say("ada", 200, "about", room.(string), "text", "Between us")["id"])
	without(t, a.page("cy", "/channels/1?under="+secret), "Between us", "thread")

	// A search finds messages only for who can read them, and leads to the place.
	found := func(who, words string) string { return a.page(who, "/api/commands?path=/&q="+words) }
	has(t, found("ada", "between+US"), "Between us", "#message-"+secret)
	without(t, found("cy", "between+us"), "Between us")
	without(t, found("root", "between+us"), "Between us")
	has(t, found("bo", "takes+the+boats"), "Who takes the boats?")
	has(t, found("bo", "i+do"), "channels/1?under="+first+"#message-"+reply+"-in")

	// Signs under a message go on and off.
	a.say("cy", 200, "do", "react", "id", first, "sign", "yes")
	a.say("bo", 200, "do", "react", "id", first, "sign", "yes")
	a.say("bo", 200, "do", "react", "id", first, "sign", "eyes")
	has(t, a.page("cy", "/channels/1"), "yes2mine by Cy, Bo eyes1 by Bo")
	a.say("cy", 200, "do", "react", "id", first, "sign", "yes")
	has(t, a.page("cy", "/channels/1"), "yes1 by Bo")
	a.say("cy", 422, "do", "react", "id", first, "sign", "no")
	a.say("cy", 404, "do", "react", "id", secret, "sign", "yes")
	a.say("di", 404, "do", "react", "id", first, "sign", "yes")

	// Somebody shares a record with a line of their own. It names what they can
	// open themselves, and nothing else.
	has(t, a.page("cy", "/channels/1"), "closed:DEA-1")
	a.say("ada", 200, "to", "channels/2", "record", "deals/1", "text", "Look")
	has(t, a.page("bo", "/channels/2"), "Look", "card:DEA-1=Boats")
	a.say("cy", 404, "to", "channels/1", "record", "deals/1", "text", "Look")
	a.say("cy", 404, "to", "channels/2", "text", "Look")

	// What was seen is seen up to a message, and a muted room is quiet.
	a.say("ada", 200, "do", "seen", "about", "channels/1", "id", "9999")
	has(t, a.page("ada", "/channels"), "&lt;Sales 0/0")
	a.say("ada", 200, "do", "mute", "about", "channels/1")
	a.say("bo", 200, "about", "channels/1", "text", "Anybody?")
	has(t, a.page("ada", "/channels"), "&lt;Sales muted 1/0")
	a.say("bo", 200, "about", "channels/1", "text", "@Ada?")
	has(t, a.page("ada", "/channels"), "&lt;Sales muted 2/1")

	// Nobody writes in an archived channel.
	a.token = "ada"
	x := a.get("/api/channels/1")
	var row map[string]any
	if e := json.Unmarshal([]byte(x), &row); e != nil {
		t.Fatal(e)
	}
	a.do("PATCH", "/api/channels/1", fmt.Sprintf(`{"chn_version":%v,"chn_archived":true}`, row["chn_version"]), 200)
	a.say("bo", 422, "about", "channels/1", "text", "Still here?")
	has(t, a.page("bo", "/channels/1"), "archived", " over")

	// Agents talk as the person they work for.
	a.token = "ada"
	has(t, a.rpc("tools/call", `{"name":"rooms","arguments":{}}`), "Sales", "channels/1")
	has(t, a.rpc("tools/call", `{"name":"post_message","arguments":{"to":"channels/2","record":"DEA-1","text":"From an agent"}}`), "channels/2")
	has(t, a.page("bo", "/channels/2"), "From an agent", "card:DEA-1")
	without(t, a.as("cy").rpc("tools/call", `{"name":"rooms","arguments":{}}`), "Lunch?")
}

func TestRoomDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Direct":"chn_direct"`, `"Direct":"chn_name"`, "invalid fields for rooms"},
		{`"Key":"chn_key"`, `"Key":"chn_name"`, "invalid fields for rooms"},
		{`"Archived":"chn_archived"`, `"Archived":"chn_key"`, "invalid fields for rooms"},
		{`"Name":"chn_name"`, `"Name":"chn_nothing"`, "invalid fields for rooms"},
		{`"Active":"sea_here",`, ``, "rooms need a circle"},
		{`,"Creator":true`, ``, "rooms need a circle"},
		{`"Rooms":{"Resource":"channels"`, `"Rooms":{"Resource":"deals"`, "rooms need a circle"},
		{`"Under":"msg_msg_under_fk"`, `"Under":"msg_usr_fk"`, "invalid field"},
		{`"Sign":"sgn_sign"`, `"Sign":"sgn_usr_fk"`, "reactions need"},
		{`"Reactions":{"Resource":"signs"`, `"Reactions":{"Resource":"nothing"`, "unknown resource"},
		{`"packer":{"Shared":["users"]`, `"packer":{"Shared":["users","signs"]`, "through their records only"},
	} {
		if _, e := bk.Open(bk.Options{Dir: chatFiles(t, x[0], x[1])}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Fatalf("%s: %v", x[1], e)
		}
	}
}

// What counts as new, who hears of a message, and in which order rooms stand.
func TestRoomNews(t *testing.T) {
	a := chatting(t, bk.Options{})
	a.token = "ada"
	for _, name := range []string{"beta", "Alpha", "Closed"} {
		a.do("POST", "/api/channels", fmt.Sprintf(`{"chn_name":%q,"chn_private":%v}`, name, name == "Closed"), 200)
	}
	a.say("ada", 200, "do", "invite", "about", "channels/1", "person", "2", "person", "3")
	has(t, a.page("cy", "/channels/1"), "Added <span", "@Bo</span>, <span", "@Cy</span>")
	a.say("ada", 422, "do", "invite", "about", "channels/1", "person", "2")
	a.say("ada", 422, "do", "invite", "about", "channels/1", "person", "1")
	a.say("bo", 200, "do", "leave", "about", "channels/2") // was never there
	a.say("root", 200, "do", "invite", "about", "channels/3", "person", "2")
	has(t, a.page("bo", "/channels/3"), "Closed private member with Ada,Bo,")
	a.say("root", 200, "do", "join", "about", "channels/3")
	has(t, a.page("bo", "/channels/3"), "with Ada,Bo,Eve,")

	// A message that is gone is no news, and neither is what somebody wrote.
	a.say("ada", 200, "do", "seen", "about", "channels/1", "id", "9999")
	gone := fmt.Sprint(a.say("bo", 200, "about", "channels/1", "text", "@Ada wrong channel")["id"])
	has(t, a.page("ada", "/channels"), "&lt;beta 1/1 Bo: ")
	a.say("bo", 200, "do", "remove", "id", gone)
	page := a.page("ada", "/channels")
	has(t, page, "&lt;beta 0/0 Bo: >", "1 rooms, 0 for me")
	without(t, page, "wrong channel")

	// The answers that are new, without those that are gone or one's own.
	first := fmt.Sprint(a.say("ada", 200, "about", "channels/1", "text", "Who packs?")["id"])
	late := fmt.Sprint(a.say("bo", 200, "about", "channels/1", "text", "Not me", "under", first)["id"])
	a.say("cy", 200, "about", "channels/1", "text", "I do", "under", first)
	a.say("bo", 200, "do", "remove", "id", late)
	has(t, a.page("ada", "/channels/1"), "(answered "+first+" Ada Who packs? 1)")
	a.say("ada", 200, "about", "channels/1", "text", "Thanks", "under", first)
	without(t, a.page("ada", "/channels/1"), "(answered")
	a.say("ada", 200, "do", "react", "id", first, "sign", "eyes")
	a.say("cy", 200, "do", "react", "id", first, "sign", "eyes")
	a.say("cy", 200, "do", "react", "id", first, "sign", "eyes")
	has(t, a.page("cy", "/channels/1"), "eyes1 by Ada")

	// The owner of a record hears what is said about it, whoever follows it.
	a.say("ada", 200, "about", "deals/1", "text", "They want two")
	has(t, a.page("bo", "/api/inbox"), "They want two")
	without(t, a.page("ada", "/api/inbox"), "They want two")

	// Rooms stand by name, and people by who spoke last.
	a.say("ada", 200, "to", "2", "text", "One")
	a.say("ada", 200, "to", "3", "text", "Two")
	order := func(names ...string) {
		t.Helper()
		page, at := a.page("ada", "/channels"), -1
		for _, name := range names {
			next := strings.Index(page, "&lt;"+name)
			if next <= at {
				t.Fatalf("%s does not follow in %s", name, page)
			}
			at = next
		}
	}
	order("Alpha", "beta", "Closed")
	order("Cy direct", "Bo direct")
	a.say("bo", 200, "to", "1", "text", "Three")
	order("Bo direct", "Cy direct")

	// A record that is named often is one card, and a room is none.
	a.say("ada", 200, "about", "channels/2", "text", "DEA-1 and DEA-1 and CHN-1")
	page = a.page("ada", "/channels/2")
	if strings.Count(page, "card:") != 1 {
		t.Fatal(page)
	}
}
