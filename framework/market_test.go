package binnenkern_test

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// booth is a list of add-ons, and the keys of two makers.
type booth struct {
	t    *testing.T
	dir  string
	keys map[string]ed25519.PrivateKey
	list []map[string]any
}

func newBooth(t *testing.T) *booth {
	s := &booth{t: t, dir: t.TempDir(), keys: map[string]ed25519.PrivateKey{}}
	for i, name := range []string{"ada", "eve", "bob"} {
		s.keys[name] = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{byte(i + 1)}, 32))
	}
	return s
}
func (s *booth) key(who string) string {
	return "ed25519:" + base64.StdEncoding.EncodeToString(s.keys[who].Public().(ed25519.PublicKey))
}

// put signs a file and adds it to the list.
func (s *booth) put(who, file string, change map[string]any) {
	s.t.Helper()
	var x map[string]any
	if e := json.Unmarshal([]byte(file), &x); e != nil {
		s.t.Fatal(e)
	}
	name := fmt.Sprintf("%v-%v-%s.json", x["addon"], x["version"], who)
	y := map[string]any{"file": name, "key": s.key(who), "signature": base64.StdEncoding.EncodeToString(ed25519.Sign(s.keys[who], append([]byte("binnenkern add-on 1\n"), file...)))}
	for _, word := range []string{"addon", "name", "version", "author", "about"} {
		if x[word] != nil {
			y[word] = x[word]
		}
	}
	for word, v := range change {
		y[word] = v
	}
	s.write(name, file)
	s.list = append(s.list, y)
	s.write("index.json", string(mustJSON(s.t, map[string]any{"name": "Friends", "addons": s.list, "later": true})))
}
func (s *booth) write(name, text string) {
	s.t.Helper()
	if e := os.WriteFile(filepath.Join(s.dir, name), []byte(text), 0o600); e != nil {
		s.t.Fatal(e)
	}
}
func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// shopOf opens a workspace with a list of others.
func shopOf(t *testing.T, m *bk.Market, inside ...string) fleet {
	t.Helper()
	emptied(t)
	_, _, o := openLists(t)
	o.Market, o.InsideServices = m, inside
	a := open(t, o)
	a.token = "admin"
	return fleet{a, t}
}
func (x fleet) bring(s *booth, who, addon string, status int) string {
	x.t.Helper()
	x.do("POST", "/api/add-ons", `{"op":"look"}`, 200)
	return x.do("POST", "/api/add-ons", string(mustJSON(x.t, map[string]any{"op": "bring", "addon": addon, "key": s.key(who)})), status)
}

const fleetPlain = `{"addon":"fleet","name":"Fleet","version":%d,"author":"Ada","about":"What we drive.","lists":[{"key":"cars","name":"Cars","roles":{"clerk":"write"}}],"fields":[{"key":"plate","on":"cars","label":"Plate","kind":"text"%s},{"key":"half","on":"cars","label":"Half","kind":"formula","result":"number","formula":"[seats] / 2"},{"key":"seats","on":"cars","label":"Seats","kind":"number"}]}`

// An administrator finds an add-on that somebody else made, sees who signed it
// and all that it does, and gets new versions from the same maker only.
func TestMarket(t *testing.T) {
	s := newBooth(t)
	s.put("ada", fmt.Sprintf(fleetPlain, 1, `,"required":true`), nil)
	s.put("eve", strings.ReplaceAll(fmt.Sprintf(fleetPlain, 9, ""), `"Ada"`, `"Ada"`), nil)
	x := shopOf(t, &bk.Market{From: filepath.Join(s.dir, "index.json"), Makers: []bk.MarketMaker{{Name: "Ada of the garage", Keys: []string{s.key("ada"), s.key("bob")}}}})
	// Nothing is read by itself.
	has(t, x.get("/api/add-ons?others"), `"total":0`, `"read":""`)
	has(t, x.do("POST", "/api/add-ons", `{"op":"look"}`, 200), `"total":2`)
	page := x.get("/api/add-ons?others=drive+GARAGE")
	has(t, page, `"found":1`, `"maker":"Ada of the garage"`, `"name":"Friends"`, bk.MarketKeyMark(s.key("ada")))
	has(t, x.get("/api/add-ons?others"), `"found":2`, `"maker":""`)
	for _, who := range []string{"clerk", "chief"} {
		x.token = who
		x.do("POST", "/api/add-ons", `{"op":"look"}`, 403)
		x.do("POST", "/api/add-ons", `{"op":"bring","addon":"fleet"}`, 403)
		without(t, x.do("GET", "/api/add-ons?others", "", 403), "Fleet")
	}
	x.token = "admin"

	has(t, x.bring(s, "ada", "fleet", 200), `"version":1`)
	without(t, x.get("/api/own-lists"), "x_cars")
	has(t, x.get("/api/add-ons?addon=fleet"), `"maker":"Ada of the garage"`, `"list":"Friends"`, `"own":false`, `{"name":"required","now":"true"}`, `{"name":"formula","now":"[Seats] / 2"}`)
	has(t, x.get("/api/add-ons?others"), `"state":"here"`, "Take that out first")
	has(t, x.bring(s, "eve", "fleet", 422), "another one with that name")
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	has(t, x.bring(s, "eve", "fleet", 422), "another maker")
	has(t, x.get("/api/add-ons?others"), `"state":"used"`)

	// The same maker renews it with another key, and the steps say what changes.
	s.put("bob", strings.Replace(fmt.Sprintf(fleetPlain, 2, `,"description":"With dashes","unique":true`), `"Plate"`, `"Number plate"`, 1), nil)
	x.do("POST", "/api/add-ons", `{"op":"look"}`, 200)
	has(t, x.get("/api/add-ons?others"), `"state":"newer"`)
	x.bring(s, "bob", "fleet", 200)
	has(t, x.get("/api/add-ons?addon=fleet"), `"do":"change"`, `{"name":"label","now":"Number plate"}`, `{"name":"unique","now":"true"}`, `{"name":"required","now":"`)
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	has(t, x.cars(), `"Number plate"`)

	// A file of an administrator has no maker, so a list cannot renew it later.
	x.do("POST", "/api/add-ons", offer(t, strings.ReplaceAll(fmt.Sprintf(fleetPlain, 3, ""), `"addon":"fleet"`, `"addon":"own"`)), 200)
	s.put("ada", strings.ReplaceAll(fmt.Sprintf(fleetPlain, 4, ""), `"addon":"fleet"`, `"addon":"own"`), nil)
	has(t, x.bring(s, "ada", "own", 422), "Take that out first")
	// Nor does a file say by itself where it came from.
	x.do("POST", "/api/add-ons", offer(t, strings.Replace(fmt.Sprintf(fleetPlain, 5, ""), `{"addon"`, `{"from":{"key":"`+s.key("ada")+`"},"addon"`, 1)), 422)
}

// What was changed on the way, or says something else than its maker did, stays
// out, and so does a list that leads elsewhere.
func TestMarketRefuses(t *testing.T) {
	s := newBooth(t)
	named := func(name string) string {
		return strings.Replace(fmt.Sprintf(fleetPlain, 1, ""), `"addon":"fleet"`, `"addon":"`+name+`"`, 1)
	}
	s.put("ada", named("changed"), nil)
	s.write("changed-1-ada.json", strings.Replace(named("changed"), "Plate", "Plates", 1))
	s.put("ada", named("renamed"), map[string]any{"name": "Free money"})
	s.put("ada", named("newer"), map[string]any{"version": 7})
	s.put("ada", named("swapped"), map[string]any{"addon": "vans"})
	s.put("eve", named("stolen"), map[string]any{"key": s.key("ada")})
	s.put("ada", strings.Replace(named("hidden"), "Plate", "Pla\u202ete", 1), nil)
	s.put("ada", named("linked"), nil)
	secret := filepath.Join(t.TempDir(), "linked-1-ada.json")
	os.WriteFile(secret, []byte(named("linked")), 0o600)
	os.Remove(filepath.Join(s.dir, "linked-1-ada.json"))
	if e := os.Symlink(secret, filepath.Join(s.dir, "linked-1-ada.json")); e != nil {
		t.Skip(e)
	}
	s.put("ada", named("large"), nil)
	s.write("large-1-ada.json", named("large")+strings.Repeat(" ", 200<<10))
	s.put("ada", named("up"), map[string]any{"file": "../up.json"})
	s.put("ada", named("far"), map[string]any{"file": "https://example.com/far.json"})
	s.put("ada", named("weird"), map[string]any{"name": "Fl\u200beet"})
	s.put("ada", named("unsigned"), map[string]any{"key": ""})
	s.put("ada", named("good"), nil)
	x := shopOf(t, &bk.Market{From: filepath.Join(s.dir, "index.json")})
	for addon, why := range map[string]string{"changed": "not what its maker signed", "stolen": "not what its maker signed", "renamed": "something else", "newer": "something else", "vans": "something else", "hidden": "nobody can see", "linked": "cannot be read", "large": "cannot be read"} {
		has(t, x.bring(s, "ada", addon, 422), why)
	}
	for _, addon := range []string{"up", "far", "weird", "unsigned"} {
		x.bring(s, "ada", addon, 404)
	}
	has(t, x.get("/api/add-ons?others"), `"left":4`)
	without(t, x.get("/api/add-ons"), `"addon":"`)
	x.bring(s, "ada", "good", 200)

	for _, text := range []string{"", "[]", "null", `{"name":"x"}`, `{"addons":{}}`, strings.Repeat("[", 100000), `{"addons":[` + strings.Repeat("1,", 3000) + `1]}`, strings.Repeat(" ", 3<<20) + `{"addons":[]}`} {
		s.write("index.json", text)
		has(t, x.do("POST", "/api/add-ons", `{"op":"look"}`, 422), "not a list")
	}
	// What was read before stays.
	has(t, x.get("/api/add-ons?others"), `"found":9`)
}

// The server asks one address and follows nothing that leads away from it.
func TestMarketAddress(t *testing.T) {
	s := newBooth(t)
	s.put("ada", fmt.Sprintf(fleetPlain, 1, ""), nil)
	var asked []string
	how := ""
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, "SECRET")
		w.Write([]byte(`{"addons":[]}`))
	}))
	defer inside.Close()
	files := http.FileServer(http.Dir(s.dir))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch how {
		case "moved":
			http.Redirect(w, r, inside.URL+"/index.json", 302)
		case "packed":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write([]byte("x"))
		case "gone":
			w.WriteHeader(500)
		default:
			r.URL.Path = strings.TrimPrefix(r.URL.Path, "/shop")
			r.URL.Path = strings.Replace(r.URL.Path, "index.json", "./index.json", 1)
			files.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	x := shopOf(t, &bk.Market{From: server.URL + "/shop/index.json"}, u.Host)
	has(t, x.bring(s, "ada", "fleet", 200), `"version":1`)
	if got := strings.Join(asked, " "); got != "/shop/index.json /shop/fleet-1-ada.json" {
		t.Fatal(got)
	}
	for _, how = range []string{"moved", "packed", "gone"} {
		said := x.do("POST", "/api/add-ons", `{"op":"look"}`, 422)
		has(t, said, "cannot be read now")
		without(t, said, "127.0.0.1")
	}
	without(t, strings.Join(asked, " "), "SECRET")

	// A server starts only with an address that it may ask.
	emptied(t)
	_, _, o := openLists(t)
	for from, why := range map[string]string{
		"": "needs From", "http://127.0.0.1:1/index.json": "https://", "https://127.0.0.1/index.json": "inside", "https://[::1]/index.json": "inside", "https://169.254.169.254/index.json": "inside", "https://localhost/index.json": "inside",
		"https://user:pw@example.com/index.json": "password", "https://example.com/": "ends in the name", "https://example.com/index.json?key=1": "ends in the name", "file:///etc/passwd": "whole address", "ftp://example.com/index.json": "https://"} {
		o.Market = &bk.Market{From: from}
		if a, e := bk.Open(o); e == nil || !strings.Contains(e.Error(), why) {
			if e == nil {
				a.Close()
			}
			t.Fatal(from, e)
		}
	}
	for _, makers := range [][]bk.MarketMaker{{{Name: "", Keys: []string{s.key("ada")}}}, {{Name: "Ada"}}, {{Name: "Ada", Keys: []string{"ed25519:AAAA"}}}, {{Name: "Ada", Keys: []string{s.key("ada")}}, {Name: "Eve", Keys: []string{s.key("ada")}}}} {
		o.Market = &bk.Market{From: "x.json", Makers: makers}
		if _, e := bk.Open(o); e == nil {
			t.Fatal(makers)
		}
	}
}

// With Only, makers that the operator does not know are not even shown.
func TestMarketOnlyKnown(t *testing.T) {
	s := newBooth(t)
	s.put("ada", fmt.Sprintf(fleetPlain, 1, ""), nil)
	s.put("eve", fmt.Sprintf(fleetPlain, 2, ""), nil)
	x := shopOf(t, &bk.Market{From: filepath.Join(s.dir, "index.json"), Only: true, Makers: []bk.MarketMaker{{Name: "Ada", Keys: []string{s.key("ada")}}}})
	x.bring(s, "eve", "fleet", 404)
	has(t, x.get("/api/add-ons?others"), `"total":1`, `"only":true`)
	x.bring(s, "ada", "fleet", 200)
}

// The largest file that somebody can think of does not hold up a workspace.
func TestMarketLargeFile(t *testing.T) {
	s := newBooth(t)
	var lists, fields []string
	for n := range 10 {
		lists = append(lists, fmt.Sprintf(`{"key":"l%d","name":"List %d"}`, n, n))
		for i := 49; i > 0; i-- {
			// Each needs the next one in the file, which is the worst order.
			fields = append(fields, fmt.Sprintf(`{"key":"f%d","on":"l%d","label":"F%d","kind":"formula","result":"number","formula":"[f%d] + 1"}`, i, n, i, i-1))
		}
		fields = append(fields, fmt.Sprintf(`{"key":"f0","on":"l%d","label":"F0","kind":"number"}`, n))
	}
	s.put("ada", fleetFile(1, strings.Join(lists, ","), strings.Join(fields, ",")), nil)
	x := shopOf(t, &bk.Market{From: filepath.Join(s.dir, "index.json")})
	x.bring(s, "ada", "fleet", 200)
	at := time.Now()
	said := x.get("/api/add-ons?addon=fleet")
	if took := time.Since(at); took > 15*time.Second || !strings.Contains(said, `"addsOK":true`) && took < 10*time.Second {
		t.Fatal(said[:300], "a file held up the workspace for", time.Since(at))
	}
}
