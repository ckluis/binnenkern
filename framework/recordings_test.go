package binnenkern_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

func recorded() []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":"rec_%s","label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	const personal = `,"optional":true,"privacy":{"class":"personal","subject":"employee","purpose":"operations"}`
	table := `{"route":"tapes","table":"tape_rec","fields":[` + strings.Join([]string{field("id", "integer", ""), field("version", "integer", ""), field("about", "string", `,"any":true`), field("usr_fk", "integer", ""), field("at", "string", ""),
		field("seconds", "integer", `,"optional":true`), field("picture", "boolean", ""), field("wide", "boolean", ""), field("people", "string", `,"optional":true`), field("names", "string", personal), field("until", "string", ""),
		field("size", "integer", `,"optional":true`), field("store", "string", `,"optional":true`), field("key", "string", personal)}, ",") + `]}`
	return append(ringing(), `{"route":"calls"`, table+`,{"route":"calls"`,
		`"Going":"cal_going",`, `"Going":"cal_going","Recordings":{"Resource":"tapes","About":"rec_about","By":"rec_usr_fk","At":"rec_at","Seconds":"rec_seconds","Picture":"rec_picture","Wide":"rec_wide","People":"rec_people","Names":"rec_names","Until":"rec_until","Size":"rec_size","Store":"rec_store","Key":"rec_key","Days":2},`)
}

// aWebm is five seconds of a recording, as a browser sends it.
func aWebm() []byte {
	put := func(id uint32, body []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, id)
		for out[0] == 0 {
			out = out[1:]
		}
		return append(binary.BigEndian.AppendUint64(out, 1<<56|uint64(len(body))), body...)
	}
	open := []byte{0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	out := put(0x1A45DFA3, put(0x4282, []byte("webm")))
	out = append(append(out, 0x18, 0x53, 0x80, 0x67), open...)
	out = append(out, put(0x1549A966, put(0x2AD7B1, []byte{0x0f, 0x42, 0x40}))...)
	out = append(out, put(0x1654AE6B, put(0xAE, append(put(0xD7, []byte{1}), put(0x83, []byte{2})...)))...)
	out = append(append(out, 0x1F, 0x43, 0xB6, 0x75), open...)
	out = append(out, put(0xE7, []byte{0})...)
	for i := range 6 {
		out = append(out, put(0xA3, append([]byte{0x81, byte(i * 1000 >> 8), byte(i * 1000 & 255), 0x80}, bytes.Repeat([]byte{byte(i)}, 500)...))...)
	}
	return out
}

func TestRecordings(t *testing.T) {
	server := &switchboard{rooms: map[string][]string{}, changed: map[string]func(){}}
	dir := chatFiles(t, recorded()...)
	at := filepath.Join(dir, "pages/deals/[id].html")
	raw, e := os.ReadFile(at)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(at, []byte(strings.Replace(string(raw), `live>`, `live>{{range recordings}}tape {{.id}} of {{.title}}, {{.long}}, {{.names}}{{if .delete}}, may delete{{end}};{{end}}`, 1)), 0o600); e != nil {
		t.Fatal(e)
	}
	var later atomic.Int64
	files := t.TempDir()
	o := bk.Options{Dir: dir, Calls: server, FileDirectory: files, File: filepath.Join(t.TempDir(), "state.json"), Now: func() time.Time { return time.Now().Add(time.Duration(later.Load())) }}
	o.Identities = []bk.Identity{{Login: "ada", User: 1, Role: "maker", Secret: "ada"}, {Login: "bo", User: 2, Role: "maker", Secret: "bo"}, {Login: "di", User: 4, Role: "packer", Secret: "di"}, {Login: "cy", User: 3, Role: "maker", Secret: "cy"}, {Login: "root", User: 5, Role: "admin", Secret: "root"}}
	if at := os.Getenv("BK_TALK_TEST_DATABASE"); at != "" {
		o.File, o.DatabaseURL, o.InitDatabase = "", at, true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	engine, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	p := phone{chat{&suite{t: t, h: engine.Handler()}}, "deals/1"}
	kept := func() int { x, _ := filepath.Glob(filepath.Join(files, "*", "*")); return len(x) }
	ask := func(who, method, query string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://localhost/api/recording?"+query, bytes.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+who)
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		return w
	}
	want := func(status int, who, method, query string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		w := ask(who, method, query, body)
		if w.Code != status {
			t.Fatalf("%s %s %s: %d %s", who, method, query, w.Code, w.Body)
		}
		return w
	}
	shows := func(who, text string, there bool) {
		t.Helper()
		got := ""
		for range 600 {
			if got = p.page(who, "/deals/1"); strings.Contains(got, text) == there {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: %q is %v wrong in %s", who, text, there, got)
	}
	tape := func(x m) string { y, _ := x["recorded"].(map[string]any); s, _ := y["id"].(string); return s }

	a := p.post("ada", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	b := p.post("bo", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	// Whoever comes while a question is open has to know of it, and learns its
	// number that way.
	number := func() string { t.Helper(); return tape(p.post("root", 200, m{"do": "enter", "offer": "x"})) }
	p.post("ada", 200, m{"do": "record", "seat": a, "wide": false})
	id := number()
	if id == "" {
		t.Fatal("somebody comes in without knowing of the recording")
	}
	p.post("bo", 422, m{"do": "record", "seat": b})
	if w := ask("ada", "PUT", "of="+id+"&n=0", aWebm()); w.Code != 404 {
		t.Fatal("it records before Bo agrees", w.Code)
	}
	// One no ends it for everybody.
	p.post("bo", 200, m{"do": "allow", "seat": b, "allow": id, "yes": false})
	c := p.post("root", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	p.post("root", 200, m{"do": "leave", "seat": c})
	if kept() != 0 {
		t.Fatal("something is kept")
	}

	p.post("ada", 200, m{"do": "record", "seat": a})
	id = number()
	p.post("bo", 200, m{"do": "allow", "seat": b, "allow": "another", "yes": true})
	want(404, "ada", "PUT", "of="+id+"&n=0", aWebm())
	p.post("bo", 200, m{"do": "allow", "seat": b, "allow": id, "yes": true})
	want(404, "bo", "PUT", "of="+id+"&n=0", aWebm()) // Only the browser that records sends it.
	all := aWebm()
	want(200, "ada", "PUT", "of="+id+"&n=0", all[:700])
	want(200, "ada", "PUT", "of="+id+"&n=0", all[:700]) // An answer got lost.
	if x := want(200, "ada", "PUT", "of="+id+"&n=5", all[700:]).Body.String(); !strings.Contains(x, `"next":1`) {
		t.Error("a piece is missing and nobody says so", x)
	}
	want(200, "ada", "PUT", "of="+id+"&n=1", all[700:])
	shows("ada", "tape", false)
	// Whoever comes later agrees first, and can open it afterwards.
	c = p.post("root", 200, m{"do": "enter", "offer": "x", "allow": id})["seat"].(string)
	p.post("root", 200, m{"do": "stop", "seat": c})
	want(200, "ada", "PUT", "of="+id+"&n=1&last", nil)
	shows("ada", "tape 1 of Boats, 0:05, Ada, Bo,", true)
	shows("bo", "tape 1 of Boats", true)
	shows("root", "may delete", true)
	if x := p.page("bo", "/deals/1"); strings.Contains(x, "may delete") {
		t.Error("Bo may delete what Ada recorded")
	}

	w := want(200, "bo", "GET", "id=1", nil)
	if w.Header().Get("Content-Type") != "video/webm" || !bytes.Contains(w.Body.Bytes(), bytes.Repeat([]byte{4}, 500)) {
		t.Error("the recording is not there", w.Header())
	}
	r := httptest.NewRequest("GET", "http://localhost/api/recording?id=1", nil)
	r.Header.Set("Authorization", "Bearer bo")
	r.Header.Set("Range", "bytes=10-19")
	part := httptest.NewRecorder()
	p.h.ServeHTTP(part, r)
	if part.Code != http.StatusPartialContent || !bytes.Equal(part.Body.Bytes(), w.Body.Bytes()[10:20]) {
		t.Error("a player cannot jump", part.Code)
	}
	want(404, "di", "GET", "id=1", nil)
	// Cy reads the deal and was not there, so the recording does not exist.
	want(404, "cy", "GET", "id=1", nil)
	want(404, "cy", "DELETE", "id=1", nil)
	want(404, "di", "DELETE", "id=1", nil)
	want(404, "root", "DELETE", "id=9", nil)
	shows("cy", "tape", false)
	want(403, "bo", "DELETE", "id=1", nil)
	if kept() != 1 {
		t.Error(kept(), "files are kept")
	}

	// A recorder who leaves ends it. Everybody who reads the deal can open this one.
	p.post("root", 200, m{"do": "leave", "seat": c})
	p.post("bo", 200, m{"do": "leave", "seat": b})
	p.post("ada", 200, m{"do": "record", "seat": a, "wide": true})
	id = number()
	want(200, "ada", "PUT", "of="+id+"&n=0", all)
	p.post("ada", 200, m{"do": "leave", "seat": a})
	want(200, "ada", "PUT", "of="+id+"&n=0&last", nil)
	shows("bo", "tape 2 of Boats", true)
	shows("cy", "tape 2 of Boats", true)
	want(200, "cy", "GET", "id=2", nil)
	want(200, "ada", "DELETE", "id=2", nil)
	shows("bo", "tape 2", false)
	want(404, "bo", "GET", "id=2", nil)

	// A server that stops in the middle finishes the recording at its next start.
	a = p.post("ada", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	p.post("ada", 200, m{"do": "record", "seat": a})
	want(200, "ada", "PUT", "of="+number()+"&n=0", all[:len(all)-200])
	engine.Close()
	for _, x := range func() []string { x, _ := filepath.Glob(filepath.Join(files, "*", "*")); return x }() {
		old := time.Now().Add(-time.Hour)
		os.Chtimes(x, old, old)
	}
	if engine, e = bk.Open(o); e != nil {
		t.Fatal(e)
	}
	p.h = engine.Handler()
	shows("ada", "tape 2 of Boats, 0:04", true)
	engine.Close()

	// After two days all of them are gone, and their files too.
	later.Store(int64(49 * time.Hour))
	if engine, e = bk.Open(o); e != nil {
		t.Fatal(e)
	}
	defer engine.Close()
	p.h = engine.Handler()
	for i := 0; kept() > 0; i++ {
		if i > 500 {
			t.Fatal(kept(), "files stay")
		}
		time.Sleep(20 * time.Millisecond)
	}
	shows("ada", "tape", false)
	want(404, "ada", "GET", "id=1", nil)
}
