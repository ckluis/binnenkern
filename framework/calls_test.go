package binnenkern_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// switchboard stands in for the server that passes sound on.
type switchboard struct {
	mu      sync.Mutex
	rooms   map[string][]string
	screen  string
	changed map[string]func()
}

func (s *switchboard) Enter(_ context.Context, room, seat, offer string, changed func()) (string, error) {
	if offer == "bad" {
		return "", errors.New("this browser cannot take part in calls")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.rooms[room], seat) {
		s.rooms[room] = append(s.rooms[room], seat)
	}
	s.changed[seat] = changed
	return "answer to " + offer, nil
}
func (s *switchboard) Leave(room, seat string) {
	// A real server needs a moment to let somebody go. The others hear of it
	// before that, and may not get a place without a person.
	time.Sleep(30 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rooms[room] = slices.DeleteFunc(s.rooms[room], func(x string) bool { return x == seat }); len(s.rooms[room]) == 0 {
		delete(s.rooms, room)
	}
}
func (s *switchboard) Share(_, seat string) { s.mu.Lock(); s.screen = seat; s.mu.Unlock() }
func (s *switchboard) Seats(room, seat string) (seats []bk.CallSeat, places map[string]bk.CallPlace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	places = map[string]bk.CallPlace{}
	for i, x := range s.rooms[room] {
		seats = append(seats, bk.CallSeat{ID: x, Live: true})
		if x != seat {
			places[fmt.Sprint(3+i)] = bk.CallPlace{Seat: x}
		}
	}
	return
}
func (s *switchboard) Close() error { return nil }
func (s *switchboard) open() int    { s.mu.Lock(); defer s.mu.Unlock(); return len(s.rooms) }

func ringing() []string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":"cal_%s","label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	table := `{"route":"calls","table":"call_cal","fields":[` + strings.Join([]string{field("id", "integer", ""), field("version", "integer", ""), field("about", "string", `,"any":true`), field("usr_fk", "integer", ""), field("at", "string", ""), field("ended", "string", `,"optional":true`), field("people", "string", `,"optional":true`), field("going", "boolean", "")}, ",") + `]}`
	return []string{`{"route":"signs"`, table + `,{"route":"signs"`,
		`"Discussions":{`, `"Calls":{"Resource":"calls","About":"cal_about","By":"cal_usr_fk","At":"cal_at","Ended":"cal_ended","People":"cal_people","Going":"cal_going","On":["channels","deals"]},"Discussions":{`,
		`"packer":{"Shared":["users"]}`, `"packer":{"Shared":["users"]}`}
}

type phone struct {
	chat
	about string
}

func (p phone) post(who string, want int, body m) m {
	p.t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://localhost/api/call?about="+url.QueryEscape(p.about), strings.NewReader(string(raw)))
	r.Header.Set("Authorization", "Bearer "+who)
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if w.Code != want {
		p.t.Fatalf("%s %s on %s: %d %s", who, raw, p.about, w.Code, w.Body.String())
	}
	out := m{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

// hears opens the stream of a seat. Next gives who is there, or "over".
func (p phone) hears(site, who, seat string) (next func() string, hang func()) {
	p.t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	p.t.Cleanup(stop)
	r, _ := http.NewRequestWithContext(ctx, "GET", site+"/api/call?"+url.Values{"about": {p.about}, "seat": {seat}}.Encode(), nil)
	r.Header.Set("Authorization", "Bearer "+who)
	res, e := http.DefaultClient.Do(r)
	if e != nil {
		p.t.Fatal(e)
	}
	p.t.Cleanup(func() { res.Body.Close() })
	if res.StatusCode != 200 {
		return func() string { return fmt.Sprint(res.StatusCode) }, stop
	}
	lines := make(chan string, 100)
	go func() {
		defer close(lines)
		s := bufio.NewScanner(res.Body)
		for s.Scan() {
			lines <- s.Text()
		}
	}()
	return func() string {
		for {
			select {
			case x, ok := <-lines:
				if !ok {
					return "closed"
				}
				if x == "event: over" {
					return "over"
				}
				if text, found := strings.CutPrefix(x, "data: "); found && text != "{}" {
					var v struct {
						People []struct {
							Name                    string
							Mic, Camera, Screen, Me bool
						}
						Places map[string]struct{ Seat, Kind string }
					}
					if e := json.Unmarshal([]byte(text), &v); e != nil {
						p.t.Fatal(e)
					}
					var out []string
					for _, y := range v.People {
						s := y.Name
						for name, on := range map[string]bool{"*": y.Me} {
							if on {
								s += name
							}
						}
						if y.Mic {
							s += " mic"
						}
						if y.Camera {
							s += " camera"
						}
						if y.Screen {
							s += " screen"
						}
						out = append(out, s)
					}
					return strings.Join(out, ", ") + fmt.Sprintf(" /%d", len(v.Places))
				}
			case <-time.After(10 * time.Second):
				// Sooner than the stream repeats itself, which would hide a change that nobody heard of.
				return "nothing"
			}
		}
	}, stop
}
func (p phone) until(next func() string, want string) {
	p.t.Helper()
	last := ""
	for range 40 {
		if last = next(); last == want {
			return
		}
		if last == "nothing" || last == "closed" || last == "over" {
			break
		}
	}
	p.t.Fatalf("got %q, want %q", last, want)
}

func TestCalls(t *testing.T) { calling(t, "") }

// TestCallsOutside keeps the lists in PostgreSQL.
func TestCallsOutside(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") == "" {
		t.Skip("needs BK_TALK_TEST_DATABASE")
	}
	calling(t, "far")
}

func calling(t *testing.T, mode string) {
	server := &switchboard{rooms: map[string][]string{}, changed: map[string]func(){}}
	dir := chatFiles(t, ringing()...)
	page := `{{range callsNow}}rings {{.title}} by {{.by}}{{if .in}} in{{end}}: {{range .people}}{{.name}} {{end}}{{.href}};{{end}}`
	if e := os.MkdirAll(dir+"/pages/rings", 0o755); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(dir + "/pages/deals/[id].html")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(dir+"/pages/deals/[id].html", []byte(strings.Replace(string(raw), `<main source="deals" record=":id" live>`, `<main source="deals" record=":id" live>`+page+`{{with callOn (printf "deals/%v" .dea_id)}}call on {{.title}}{{if .going}} goes{{end}}{{end}}`, 1)), 0o600); e != nil {
		t.Fatal(e)
	}
	o := bk.Options{Dir: dir, Calls: server}
	if mode == "far" {
		o.DatabaseURL, o.InitDatabase = os.Getenv("BK_TALK_TEST_DATABASE"), true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
		o.KeepRows = -1
	}
	o.Identities = []bk.Identity{{Login: "ada", User: 1, Role: "maker", Secret: "ada"}, {Login: "bo", User: 2, Role: "maker", Secret: "bo"}, {Login: "cy", User: 3, Role: "helper", Secret: "cy"}, {Login: "di", User: 4, Role: "packer", Secret: "di"}, {Login: "root", User: 5, Role: "admin", Secret: "root"}}
	start := func() (*bk.Engine, phone) {
		a, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { a.Close() })
		return a, phone{chat{&suite{t: t, h: a.Handler()}}, "deals/1"}
	}
	engine, p := start()
	site := httptest.NewServer(p.h)
	// The streams end first, or closing would wait for them.
	t.Cleanup(site.Close)
	shows := func(who, want string, there bool) {
		t.Helper()
		got := ""
		for range 600 {
			if got = p.page(who, "/deals/1"); strings.Contains(got, want) == there {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("%s: %q is %v wrong in %s", who, want, there, got)
	}
	shows("ada", "call on Boats", true)

	// A record that somebody cannot open has no call for them.
	p.post("cy", 404, m{"do": "enter", "offer": "x"})
	p.post("di", 404, m{"do": "enter", "offer": "x"})
	p.post("ada", 422, m{"do": "enter", "offer": "bad"})
	p.post("ada", 422, m{"do": "dance"})
	if server.open() != 0 {
		t.Fatal("somebody is in")
	}
	if x := (phone{p.chat, "users/1"}); x.post("ada", 404, m{"do": "enter", "offer": "x"}) == nil {
		t.Fatal()
	}

	ada := p.post("ada", 200, m{"do": "enter", "offer": "x", "mic": true})
	if ada["answer"] != "answer to x" {
		t.Fatal(ada)
	}
	a := ada["seat"].(string)
	next, _ := p.hears(site.URL, "ada", a)
	p.until(next, "Ada* mic /0")
	shows("ada", "call on Boats goes", true)
	bo := p.post("bo", 200, m{"do": "enter", "offer": "y", "camera": true})
	b := bo["seat"].(string)
	theirs, _ := p.hears(site.URL, "bo", b)
	p.until(next, "Ada* mic, Bo camera /1")
	p.until(theirs, "Ada mic, Bo* camera /1")

	// Nobody acts or listens for another seat.
	p.post("bo", 404, m{"do": "say", "seat": a, "mic": false})
	p.post("bo", 403, m{"do": "enter", "seat": a, "offer": "z"})
	p.post("bo", 200, m{"do": "leave", "seat": a})
	if other, _ := p.hears(site.URL, "bo", a); other() != "204" {
		t.Error("Bo hears for Ada")
	}

	p.post("ada", 200, m{"do": "say", "seat": a, "mic": false, "screen": true})
	p.until(theirs, "Ada screen, Bo* camera /1")
	if server.screen != a {
		t.Error("the screen is not shared")
	}
	p.post("bo", 422, m{"do": "say", "seat": b, "screen": true})
	p.post("ada", 200, m{"do": "say", "seat": a, "screen": false})
	p.until(theirs, "Ada, Bo* camera /1")
	p.post("bo", 200, m{"do": "say", "seat": b, "screen": true})
	p.until(next, "Ada*, Bo camera screen /1")

	// The same seat comes back with a new connection.
	if x := p.post("bo", 200, m{"do": "enter", "seat": b, "offer": "again"}); x["seat"] != b {
		t.Error("Bo has two seats")
	}

	p.post("bo", 200, m{"do": "leave", "seat": b})
	p.until(next, "Ada* /0")
	if x := theirs(); x != "over" {
		for x != "over" && x != "nothing" && x != "closed" {
			x = theirs()
		}
		if x != "over" {
			t.Error("Bo hears", x)
		}
	}
	p.post("ada", 200, m{"do": "leave", "seat": a})
	shows("ada", "call on Boats goes", false)
	if server.open() != 0 {
		t.Error("the room stays")
	}

	// A direct message rings for the other one, and for nobody else.
	room := p.say("ada", 200, "do", "direct", "to", "2", "text", "Hello")
	about, _ := room["about"].(string)
	if about == "" {
		if x, ok := room["href"].(string); ok {
			about = strings.TrimPrefix(strings.SplitN(x, "#", 2)[0], "/")
		}
	}
	// Who types a name there sees that a third person cannot read it.
	r := httptest.NewRequest("GET", "http://localhost/api/discussions?people=&about="+url.QueryEscape(about), nil)
	r.Header.Set("Authorization", "Bearer ada")
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if text := w.Body.String(); !strings.Contains(text, `"name":"Bo","reads":true`) || strings.Count(text, `"reads":true`) != 1 {
		t.Error("who reads a direct message:", text)
	}
	q := phone{p.chat, about}
	q.post("cy", 404, m{"do": "enter", "offer": "x"})
	q.post("root", 404, m{"do": "enter", "offer": "x"})
	seat := q.post("ada", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	shows("bo", "rings Ada by Ada: Ada /call?about="+about, true)
	shows("ada", "rings Bo by Ada in: Ada", true)
	if x := q.page("root", "/deals/1"); strings.Contains(x, "rings") {
		t.Error("it rings for others", x)
	}
	q.post("ada", 200, m{"do": "leave", "seat": seat})
	shows("bo", "rings", false)

	// No role lists the calls, and nobody changes them.
	for _, path := range []string{"/api/calls", "/api/calls/1"} {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		r.Header.Set("Authorization", "Bearer root")
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		if w.Code == 200 {
			t.Error(path, w.Body.String())
		}
	}

	// A server that stops tells its browsers to come back, and closes what it
	// left open when it starts again.
	seat = q.post("ada", 200, m{"do": "enter", "offer": "x"})["seat"].(string)
	next, _ = q.hears(site.URL, "ada", seat)
	q.until(next, "Ada* /0")
	shows("bo", "rings", true)
	engine.Close()
	for x := next(); x != "closed"; x = next() {
		if x == "over" || x == "nothing" {
			t.Fatal("after the stop:", x)
		}
	}
	_, p = start()
	shows("bo", "rings", false)
}

func TestCallsNeedAServer(t *testing.T) {
	p := phone{chatting(t, bk.Options{}, ringing()...), "deals/1"}
	p.post("ada", 403, m{"do": "enter", "offer": "x"})
}

// A large call does not send everybody again whenever one of them does
// something, to a page that asks for that.
func TestCallsInParts(t *testing.T) {
	server := &switchboard{rooms: map[string][]string{}, changed: map[string]func(){}}
	p := phone{chatting(t, bk.Options{Calls: server}, ringing()...), "deals/1"}
	site := httptest.NewServer(p.h)
	t.Cleanup(site.Close)
	seats := []string{}
	for range bk.MostAllHeard + 1 {
		seats = append(seats, p.post("ada", 200, m{"do": "enter", "offer": "x", "mic": true})["seat"].(string))
	}
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	type news struct {
		People []struct {
			Seat string
			Mic  bool
			Me   bool
		}
		Gone   []string
		Places map[string]any
	}
	listen := func(more string) func() (news, string) {
		r, _ := http.NewRequestWithContext(ctx, "GET", site.URL+"/api/call?about=deals/1"+more+"&seat="+seats[0], nil)
		r.Header.Set("Authorization", "Bearer ada")
		res, e := http.DefaultClient.Do(r)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { res.Body.Close() })
		s := bufio.NewScanner(res.Body)
		s.Buffer(nil, 1<<20)
		return func() (x news, text string) {
			for s.Scan() {
				if text, ok := strings.CutPrefix(s.Text(), "data: "); ok {
					if e := json.Unmarshal([]byte(text), &x); e != nil {
						t.Fatal(e)
					}
					return x, text
				}
			}
			t.Fatal("the stream ends")
			return
		}
	}
	parts, whole := listen("&parts"), listen("")
	if x, text := parts(); len(x.People) != len(seats) || strings.Contains(text, `"gone"`) || !x.People[0].Me || x.People[16].Seat != seats[16] {
		t.Fatal("the first state is not whole:", text)
	}
	whole()
	// Others may have been told something in between, so this waits for the news.
	p.post("ada", 200, m{"do": "say", "seat": seats[3], "mic": false})
	for {
		x, text := parts()
		if !strings.Contains(text, `"gone"`) {
			t.Fatal("a whole state again:", text)
		}
		if len(x.People) == 0 {
			continue
		}
		if len(x.People) != 1 || x.People[0].Seat != seats[3] || x.People[0].Mic || len(x.Gone) != 0 || len(x.Places) != 16 {
			t.Fatal("the news are", text)
		}
		break
	}
	p.post("ada", 200, m{"do": "leave", "seat": seats[5]})
	for {
		x, text := parts()
		if len(x.Gone) == 0 {
			continue
		}
		if !slices.Equal(x.Gone, []string{seats[5]}) || len(x.People) != 0 {
			t.Fatal("somebody left:", text)
		}
		break
	}
	// A page that does not ask for parts always gets everybody.
	for range 2 {
		if x, text := whole(); len(x.People) < 16 || strings.Contains(text, `"gone"`) {
			t.Fatal("not everybody:", text)
		}
	}
	for range bk.MostInCall - bk.MostAllHeard {
		p.post("ada", 200, m{"do": "enter", "offer": "x"})
	}
	p.post("ada", 422, m{"do": "enter", "offer": "x"})
}
