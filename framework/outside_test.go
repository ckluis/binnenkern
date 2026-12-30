package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// standIn is an outside service on this computer. It answers with what a test
// tells it to, and remembers what it got.
type standIn struct {
	*httptest.Server
	mu   sync.Mutex
	code []int
	got  []map[string]string
	slow time.Duration
}

func newStandIn(t *testing.T) *standIn {
	x := &standIn{}
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		x.mu.Lock()
		code := 200
		if len(x.code) > 0 {
			code, x.code = x.code[0], x.code[1:]
		}
		x.got = append(x.got, map[string]string{"method": r.Method, "path": r.URL.RequestURI(), "key": r.Header.Get("Idempotency-Key"), "token": r.Header.Get("X-Token"), "stamp": r.Header.Get("X-BK-Time"), "signed": r.Header.Get("X-BK-Signature"), "body": string(raw)})
		x.mu.Unlock()
		if code == 0 {
			// It takes the call and breaks off without an answer.
			if c, _, e := w.(http.Hijacker).Hijack(); e == nil {
				c.Close()
			}
			return
		}
		if code == 302 {
			w.Header().Set("Location", "http://127.0.0.1:1/")
		}
		w.WriteHeader(code)
		fmt.Fprint(w, "Thanks for ", r.Header.Get("X-Token"))
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *standIn) take() []map[string]string {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := x.got
	x.got = nil
	return out
}
func (x *standIn) say(code ...int) { x.mu.Lock(); x.code = code; x.mu.Unlock() }

func TestOutside(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	outer := newStandIn(t)
	at, _ := url.Parse(outer.URL)
	o := Options{Dir: bureau(t), DatabaseURL: os.Getenv("BK_AUTOMATIONS_TEST_DATABASE"), HoldSchedules: true, Now: func() time.Time { return now }, FileDirectory: t.TempDir(), InsideServices: []string{at.Host},
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "clerk", User: 2, Role: "clerk", Secret: "clerk"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	open := func() desk {
		t.Helper()
		a, e := Open(o)
		if e != nil {
			t.Fatal(e)
		}
		return desk{t, a}
	}
	d := open()
	defer func() { d.a.Close() }()
	settle := func() {
		t.Helper()
		for more, e := true, error(nil); more; {
			if more, e = d.a.runAutomations(); e != nil {
				t.Fatal(e)
			}
		}
		for more, e := true, error(nil); more; {
			if more, e = d.a.makeCalls(context.Background()); e != nil {
				t.Fatal(e)
			}
		}
	}
	ask := func(body string, status int) string {
		t.Helper()
		return d.post("boss", "/api/automations", body, status)
	}
	calls := func() []Row { return d.a.automating().dialing().full.state.all("calls") }
	last := func(status, detail string) Row {
		t.Helper()
		list := calls()
		x := list[len(list)-1]
		if x["status"] != status || !strings.Contains(argString(x, "detail"), detail) {
			t.Fatalf("the call is %v: %v, not %s: %s", x["status"], x["detail"], status, detail)
		}
		return x
	}
	job := func(name string, size int) {
		t.Helper()
		d.post("clerk", "/api/jobs", fmt.Sprintf(`{"job_name":%q,"job_size":%d}`, name, size), 200)
	}

	// Nothing inside the network can be reached, whatever it is called.
	for _, bad := range []string{"http://example.com/", "https://127.0.0.1/", "https://10.1.2.3/", "https://[::1]/", "https://[::ffff:10.0.0.1]/", "https://169.254.169.254/latest/meta-data/", "https://localhost/", "https://printer/", "https://db.internal/", "https://nas.local/", "https://me:pw@example.com/", "ftp://example.com/", "example.com"} {
		ask(fmt.Sprintf(`{"op":"service-save","name":"Bad","address":%q}`, bad), 422)
	}
	for text, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1111": true, "100.64.1.1": false, "192.168.1.1": false, "172.31.0.1": false, "0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false, "fd00::1": false, "fe80::1": false, "64:ff9b::a00:1": false, "2002:a00:1::": false, "::ffff:127.0.0.1": false, "::": false} {
		if outsideAddress(netip.MustParseAddr(text)) != want {
			t.Fatal(text, "is not", want)
		}
	}
	// A name that leads inside is stopped when it connects, after every check of
	// the name itself.
	d.a.opt.InsideServices = nil
	if _, e := d.a.serviceClient(&url.URL{Scheme: "https", Host: "example.com"}).Transport.(*http.Transport).DialContext(context.Background(), "tcp", at.Host); e == nil || !strings.Contains(e.Error(), "inside the network") {
		t.Fatal(e)
	}
	d.a.opt.InsideServices = o.InsideServices

	// Only an administrator adds a service. Its key is nowhere to be read.
	d.post("clerk", "/api/automations", `{"op":"service-save","name":"Mine","address":"https://example.com/"}`, 403)
	ask(fmt.Sprintf(`{"op":"service-save","name":"Plant","address":%q,"header":"Host","value":"x"}`, outer.URL), 422)
	ask(fmt.Sprintf(`{"op":"service-save","name":"Plant","address":%q,"header":"X-Token","value":"s3cret-key"}`, outer.URL+"/hidden-hook"), 200)
	shown := fmt.Sprint(d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).services()) + d.get("boss", "/api/services", 404) + d.get("boss", "/api/services/1", 404)
	stored := fmt.Sprint(d.a.state.all("services"))
	if o.File != "" {
		raw, _ := os.ReadFile(o.File)
		stored += string(raw)
	}
	for _, secret := range []string{"s3cret-key", "hidden-hook"} {
		if strings.Contains(shown, secret) || strings.Contains(stored, secret) {
			t.Fatal(secret, "can be read")
		}
	}
	if sealed := argString(d.a.state.find("services", 1), "secret"); strings.Contains(shown, sealed) {
		t.Fatal("what is encrypted is shown")
	} else if _, e := d.a.openAccess("evil.example:443", sealed); e == nil {
		t.Fatal("a key can move to another host")
	}
	// Another host needs the key again. The same one keeps it.
	ask(`{"op":"service-save","id":1,"name":"Plant","address":"https://evil.example/","header":"X-Token"}`, 422)
	ask(`{"op":"service-save","id":1,"name":"The plant","header":"X-Token"}`, 200)
	ask(`{"op":"service-test","id":1}`, 200)
	settle()
	if got := outer.take(); len(got) != 1 || got[0]["token"] != "s3cret-key" || got[0]["path"] != "/hidden-hook" {
		t.Fatal(got)
	}
	if x := last("Done", "200 OK Thanks for …"); x["request"] != nil {
		t.Fatal("what was sent stayed")
	}

	// A choice takes the first branch that fits, or the last one.
	for _, bad := range []string{
		`{"do":"choose","branches":[{"then":[{"do":"set","values":{"job_note":"X"}}]}]}`,
		`{"do":"choose","branches":[{"if":[{"field":"job_size","op":"present"}],"then":[]}]}`,
		`{"do":"choose","branches":[{"if":[{"field":"job_size","op":"present"}],"then":[{"do":"choose","branches":[{"if":[{"field":"job_size","op":"present"}],"then":[{"do":"set","values":{"job_note":"X"}}]}]}]}]}`,
		`{"do":"call","service":9,"send":[{"name":"text","text":"X"}]}`,
		`{"do":"call","service":1}`,
		`{"do":"call","service":1,"method":"GET","send":[{"name":"text","text":"X"}]}`,
		`{"do":"call","service":1,"path":"../admin","send":[{"name":"a","text":"{Colour}"}]}`,
		`{"do":"call","service":1,"send":[{"name":"a","text":"X"},{"name":"a.b","text":"X"}]}`,
		`{"do":"email","subject":"X","text":"X"}`,
	} {
		ask(`{"op":"save","name":"Bad","rule":{"of":"jobs","when":{"kind":"created"},"then":[`+bad+`]}}`, 422)
	}
	rule := `{"of":"jobs","when":{"kind":"created"},"then":[{"do":"choose","branches":[
		{"if":[{"field":"job_size","op":"gte","values":["50"]}],"then":[{"do":"set","values":{"job_note":"Large"}},{"do":"call","service":1,"path":"jobs/{number}/{Name}","send":[{"name":"text","text":"{Name} is {job_note}"},{"name":"job.size","text":"{Size}"},{"name":"job.due","text":"{Due}"}]}]},
		{"if":[{"field":"job_size","op":"gte","values":["20"]}],"then":[{"do":"turns","field":"job_usr_fk","people":[2,3]}]},
		{"then":[{"do":"turns","field":"job_usr_fk","people":[2,3]},{"do":"set","values":{"job_note":"Small"}}]}]}]}`
	if got := ask(`{"op":"save","name":"Sort","rule":`+rule+`}`, 200); !strings.Contains(got, "1") {
		t.Fatal(got)
	}
	if got := ask(`{"op":"service-delete","id":1}`, 422); !strings.Contains(got, "Sort") {
		t.Fatal(got)
	}
	job("Pump 1/2 ..", 60)
	settle()
	got := outer.take()
	if len(got) != 1 || got[0]["method"] != "POST" || !strings.HasPrefix(got[0]["path"], "/hidden-hook/jobs/") || !strings.HasSuffix(got[0]["path"], "/Pump%201%2F2%20..") || len(got[0]["key"]) != 32 {
		t.Fatal(got)
	}
	var body map[string]any
	if json.Unmarshal([]byte(got[0]["body"]), &body); fmt.Sprint(body) != "map[job:map[due:<nil> size:60] text:Pump 1/2 .. is Large]" {
		t.Fatal(body)
	}
	job("Hose", 30)
	job("Tap", 5)
	job("Bolt", 30)
	settle()
	for id, want := range map[int]string{2: "2 <nil>", 3: "3 Small", 4: "2 <nil>"} {
		if x := d.a.state.find("jobs", id); fmt.Sprint(x["usr_fk"], " ", x["note"]) != want {
			t.Fatal(id, x, want)
		}
	}
	if rows := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).automationRuns(1, "", 50); !strings.Contains(fmt.Sprint(rows), "Because Size is at least 50:") || !strings.Contains(fmt.Sprint(rows), "Otherwise:") || !strings.Contains(fmt.Sprint(rows), "200 OK") {
		t.Fatal(rows)
	}

	// A trial calls nobody.
	before := len(calls())
	if got := ask(`{"op":"try","rule":{"of":"jobs","when":{"kind":"created"},"then":[{"do":"call","service":1,"send":[{"name":"text","text":"{Name}"}]}]}}`, 200); !strings.Contains(got, "Bolt") {
		t.Fatal(got)
	}
	if settle(); len(calls()) != before || len(outer.take()) != 0 {
		t.Fatal("a trial went out")
	}

	// Without knowing better, a call that may have arrived does not go again by
	// itself. A person decides, and it keeps its key.
	outer.say(0)
	job("Break", 70)
	settle()
	x := last("Failed", "may have had the call")
	first := outer.take()
	now = now.Add(24 * time.Hour)
	if settle(); len(first) != 1 || len(outer.take()) != 0 {
		t.Fatal("it went again")
	}
	if list := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).broken(); len(list) != 1 || list[0]["title"] != "Sort: 1 not done" {
		t.Fatal(list)
	}
	ask(fmt.Sprintf(`{"op":"call-again","id":%d}`, num(x["id"])), 200)
	settle()
	last("Done", "200 OK")
	if again := outer.take(); len(again) != 1 || again[0]["key"] != first[0]["key"] || again[0]["body"] != first[0]["body"] {
		t.Fatal(first, again)
	}
	outer.say(500)
	job("Fault", 70)
	settle()
	x = last("Failed", "500 Internal Server Error")
	ask(fmt.Sprintf(`{"op":"call-leave","id":%d}`, num(x["id"])), 200)
	if x = last("Left", "500"); x["request"] != nil || len(outer.take()) != 1 {
		t.Fatal(x)
	}

	// Too busy means that nothing happened, so it waits as long as it was asked.
	outer.say(429)
	job("Busy", 70)
	settle()
	last("Waiting", "429")
	now = now.Add(2 * time.Minute)
	settle()
	last("Done", "200 OK")
	if two := outer.take(); len(two) != 2 || two[0]["key"] != two[1]["key"] {
		t.Fatal(two)
	}

	// A refusal and a redirect end it. Nobody follows where it points.
	for code, words := range map[int]string{400: "refused: 400", 302: "has moved: 302"} {
		outer.say(code)
		job("No", 70)
		settle()
		last("Failed", words)
		outer.take()
	}

	// A service that skips what it had gets a call again by itself, six times at
	// most, and also after the server stopped halfway.
	ask(`{"op":"service-save","id":1,"name":"The plant","header":"X-Token","repeats":true}`, 200)
	outer.say(0, 500, 503, 500, 500, 500, 500)
	job("Again", 70)
	for range 9 {
		settle()
		now = now.Add(5 * time.Hour)
	}
	x = last("Failed", "500")
	tries := outer.take()
	if len(tries) != callTries {
		t.Fatal(len(tries), x)
	}
	for _, y := range tries {
		if y["key"] != tries[0]["key"] {
			t.Fatal("the key changed")
		}
	}
	outer.say()
	halfway := func(name string) {
		t.Helper()
		job(name, 70)
		if _, e := d.a.runAutomations(); e != nil {
			t.Fatal(e)
		}
		if list, e := d.a.claimCalls(); e != nil || len(list) != 1 {
			t.Fatal(list, e)
		}
		d.a.Close()
		d = open()
		if settle(); len(outer.take()) != 0 {
			t.Fatal("it went out while another server may still be busy with it")
		}
		now = now.Add(callLease + time.Second)
		settle()
	}
	halfway("Stop")
	last("Done", "200 OK")
	if len(outer.take()) != 1 {
		t.Fatal("it did not go out")
	}
	ask(`{"op":"service-save","id":1,"name":"The plant","header":"X-Token"}`, 200)
	halfway("Stop again")
	last("Failed", "interrupted")
	if len(outer.take()) != 0 {
		t.Fatal("it went out again")
	}

	// What nobody can reach waits, and the reason holds nothing secret.
	outer.Close()
	job("Gone", 70)
	settle()
	x = last("Waiting", "could not be reached")
	if strings.Contains(argString(x, "detail"), "hidden") {
		t.Fatal(x)
	}
	// Somebody who has to be forgotten is not sent any more.
	s := d.a.state.clone()
	d.a.forgetCalls(&s, joinRecord("jobs", d.a.state.size("jobs")))
	if y := s.find("calls", num(x["id"])); y["status"] != callLeft || y["request"] != nil {
		t.Fatal(y)
	}
	// Without its key, what is stored is worth nothing, and the page says so.
	if e := os.Remove(filepath.Join(d.a.fileDir(), "services.key")); e != nil {
		t.Fatal(e)
	}
	if list := d.a.as(Identity{Login: "boss", User: 1, Role: "admin"}).services(); !strings.Contains(fmt.Sprint(list), "enter it again") {
		t.Fatal(list)
	}
	ask(`{"op":"delete","id":1}`, 200)
	ask(`{"op":"service-delete","id":1}`, 200)
	if len(calls()) != 0 {
		t.Fatal(calls())
	}
}

func TestOutsideKeepsSecrets(t *testing.T) {
	x := access{Address: "https://hooks.example.com/in/7f3a9c?token=q1w2e3", Header: "Authorization", Value: "Bearer s3cr3t-key"}
	said := x.without(`no Bearer s3cr3t-key; key s3cr3t-key; https://hooks.example.com/in/7f3a9c?token=q1w2e3; /in/7f3a9c; token=q1w2e3; fine`)
	for _, word := range []string{"s3cr3t", "7f3a9c", "q1w2e3"} {
		if strings.Contains(said, word) {
			t.Fatal(said)
		}
	}
	if !strings.HasSuffix(said, "fine") {
		t.Fatal(said)
	}
	// Without a path there is nothing to hide in it.
	if said = (access{Address: "https://example.com/"}).without("a/b is fine"); said != "a/b is fine" {
		t.Fatal(said)
	}
}

// The key of a call survives the rules that take private things out of a text.
func TestCallKeysStay(t *testing.T) {
	seen := map[string]bool{}
	for range 2000 {
		key := callKey()
		if len(key) != 32 || screen(key) != key || seen[key] {
			t.Fatal(key)
		}
		seen[key] = true
	}
}
