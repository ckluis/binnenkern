package binnenkern

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const portalConfig = `"Portal":{"Title":"Help for customers","People":"persons","Address":"psn_email","Party":"psn_shp_fk","Stewards":["helper"],"Records":[
	{"Resource":"tickets","Party":"tic_shp_fk","Label":"Questions","One":"Question","Scope":"anything","State":"tic_status","States":{"Waiting":{"Label":"Your turn","Tone":"wait"}},"Waits":{"Label":"Questions to answer","Scope":"waiting"},"Views":[{"Label":"Solved","Scope":"solved"}],
		"Columns":["tic_priority"],"Fields":["tic_text","tic_priority","tic_ofr_fk"],"Talk":true,"About":{"offers":"tic_ofr_fk"},"Links":["tic_ofr_fk"],
		"New":{"Title":"Ask a question","Button":"Send","Talk":true,"Values":{"tic_name":"{subject}","tic_text":"{text}","tic_from":"{subject}"},"Inputs":[{"Name":"subject","Label":"Subject","Limit":40},{"Name":"text","Label":"Question","Kind":"long"}]}},
	{"Resource":"offers","Party":"ofr_shp_fk","Label":"Offers","One":"Offer","Scope":"sent","State":"ofr_status","Waits":{"Label":"Offers to answer","Scope":"open"},"Columns":["ofr_price"],"Fields":["ofr_price"],"Lines":{"Resource":"offer_lines","Columns":["ofl_name","ofl_price"]},
		"Actions":[{"Action":"accept","Label":"Accept","Values":{"ofr_signer":"{person}"},"Inputs":[{"Name":"ofr_reference","Label":"Your reference","Optional":true,"Limit":20}],"Done":"Thank you for the order."},{"Action":"decline","Label":"Decline","Quiet":true,"Inputs":[{"Name":"ofr_reason","Label":"Why","Kind":"long","Limit":60}]}]}],
	"Forms":{"question":{"Title":"Ask us","Button":"Send","Opens":"tickets","Talk":true,"Values":{"tic_name":"{subject}","tic_text":"{text}","tic_from":"{address}"},"Inputs":[{"Name":"name","Label":"Name"},{"Name":"address","Label":"Email","Kind":"email"},{"Name":"subject","Label":"Subject","Limit":40},{"Name":"text","Label":"Question","Kind":"long"}],"Hourly":8},
		"shop":{"Title":"Open a shop","Button":"Send","Opens":"shops","Done":"We call you.","Values":{"shp_name":"{company}"},"Inputs":[{"Name":"company","Label":"Company","Limit":30}]}}},`

func portalApp(t *testing.T, change ...string) string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	offers := `{"route":"offers","table":"offer_ofr","fields":[` + strings.Join([]string{field("ofr_id", "integer", ""), field("ofr_version", "integer", ""), field("ofr_name", "string", ""), field("ofr_shp_fk", "integer", ""), field("ofr_status", "string", `,"enum":["Draft","Sent","Accepted","Declined"],"default":"Draft"`), field("ofr_price", "number", ""), field("ofr_margin", "number", `,"optional":true`), field("ofr_usr_fk", "integer", `,"optional":true`), field("ofr_signer", "string", `,"optional":true`), field("ofr_reference", "string", `,"optional":true,"limit":20`), field("ofr_reason", "string", `,"optional":true`)}, ",") + `]},
		{"route":"offer_lines","table":"offer_line_ofl","fields":[` + strings.Join([]string{field("ofl_id", "integer", ""), field("ofl_version", "integer", ""), field("ofl_ofr_fk", "integer", ""), field("ofl_position", "integer", ""), field("ofl_name", "string", ""), field("ofl_price", "number", ""), field("ofl_cost", "number", `,"optional":true`)}, ",") + `]},{"route":"runs"`
	return helpdesk(t, append([]string{
		`{"route":"runs"`, offers,
		`{"name":"tic_shp_fk"`, field("tic_ofr_fk", "integer", `,"optional":true`) + `,` + field("tic_secret", "string", `,"optional":true`) + `,{"name":"tic_shp_fk"`,
		`"Schedules":{"Page"`, portalConfig + `"Schedules":{"Page"`,
		`"Lines":{`, `"Lines":{"offer_lines":{"Parent":"offers","Link":"ofl_ofr_fk","Position":"ofl_position"},`,
		`"Views":{`, `"Views":{"offers":{"sent":[{"Field":"ofr_status","Op":"not","Values":["Draft"]}],"open":[{"Field":"ofr_status","Op":"eq","Values":["Sent"]}]},`,
		`"tickets":{"open":`, `"tickets":{"anything":[{"Field":"tic_id","Op":"gte","Values":["1"]}],"open":`,
		`"Actions":{`, `"Actions":{"accept":{"Description":"Accept.","Resource":"offers","Scope":"open","Inputs":["ofr_signer","ofr_reference"],"Optional":["ofr_signer","ofr_reference"],"Set":{"ofr_status":"Accepted"}},"decline":{"Description":"Decline.","Resource":"offers","Scope":"open","Inputs":["ofr_reason"],"Set":{"ofr_status":"Declined"}},"send":{"Description":"Send.","Resource":"offers","Set":{"ofr_status":"Sent"}},`,
		`{"name":"tic_text","label":"Text","type":"string","description":"A field.","optional":true}`, `{"name":"tic_text","label":"Text","type":"string","description":"A field.","optional":true,"limit":2000}`,
	}, change...)...)
}

// customers is a workspace with two customers: Zoe at Acme, and Max at Bolt.
type customers struct {
	*porch
	d desk
}

func newCustomers(t *testing.T, more func(*Options)) *customers {
	t.Helper()
	mostTries := mailHold
	mailHold = 0
	t.Cleanup(func() { mailHold = mostTries })
	p := &porch{t: t, now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	p.o = Options{Dir: portalApp(t), DatabaseURL: os.Getenv("BK_PORTAL_TEST_DATABASE"), HoldSchedules: true, FileDirectory: t.TempDir(), Now: p.clock,
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}, {Login: "ben", User: 2, Role: "helper", Secret: "ben", Purposes: []string{"help"}}, {Login: "eve", User: 1, Role: "helper", Secret: "eve"}}}
	if p.o.DatabaseURL == "" {
		p.o.File = filepath.Join(t.TempDir(), "state.json")
	}
	if more != nil {
		more(&p.o)
	}
	p.start(true)
	t.Cleanup(func() { p.a.Close() })
	c := &customers{p, desk{t, p.a}}
	c.d.post("boss", "/api/shops", `{"shp_name":"Bolt","shp_email":"office@bolt.example"}`, 200)
	c.d.post("boss", "/api/persons", `{"psn_name":"Max Ohm","psn_email":"max@bolt.example","psn_shp_fk":2}`, 200)
	return c
}

var handed = regexp.MustCompile(`value="http://localhost(/[^"]*join\?key=[^"]+)"`)

// invited signs somebody in who was invited to the portal.
func (c *customers) invited(person int, login, address string) *guest {
	c.t.Helper()
	body := c.d.form("boss", "/outsiders", 200, "person", fmt.Sprint(person), "do", "invite")
	link := handed.FindStringSubmatch(body)
	if link == nil {
		c.t.Fatal("no link in", said(body))
	}
	g := c.guest(address)
	g.get(link[1], 200)
	key := strings.TrimPrefix(link[1], "/portal/join?key=")
	g.post("/portal/join", 200, "key", key, "password", testWords)
	g.post("/portal/login", 303, "login", login, "password", testWords)
	g.get("/portal/", 200)
	return g
}

// offer makes an offer for a customer, which only counts once it is sent.
func (c *customers) offer(shop int, name string, sent bool) int {
	c.t.Helper()
	c.d.post("boss", "/api/offers", fmt.Sprintf(`{"ofr_name":%q,"ofr_shp_fk":%d,"ofr_price":120,"ofr_margin":77123,"ofr_usr_fk":2,"offer_lines":[{"ofl_name":"Part of %s","ofl_price":120,"ofl_cost":43219}]}`, name, shop, name), 200)
	id := c.a.state.size("offers")
	if sent {
		c.d.post("boss", "/api/actions/send", fmt.Sprintf(`{"id":%d,"version":%v}`, id, c.a.state.find("offers", id)["version"]), 200)
	}
	return id
}

func (g *guest) upload(path string, code int, files map[string]string, form ...string) heard {
	g.p.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for i := 0; i < len(form); i += 2 {
		w.WriteField(form[i], form[i+1])
	}
	for name, text := range files {
		f, _ := w.CreateFormFile("files", name)
		io.WriteString(f, text)
	}
	w.Close()
	r := httptest.NewRequest("POST", "http://localhost"+path, &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	for k, v := range g.cookies {
		r.Header.Add("Cookie", k+"="+v)
	}
	out := httptest.NewRecorder()
	g.p.a.Handler().ServeHTTP(out, r)
	return g.want(heard{out.Code, out.Body.String(), out.Header().Get("Location"), out.Header()}, "POST "+path, code)
}

func (c *customers) deliver() {
	c.t.Helper()
	for {
		if more, e := c.a.mailNext(c.t.Context(), c.clock()); e != nil {
			c.t.Fatal(e)
		} else if !more {
			return
		}
	}
}

func TestPortalShowsOnlyWhatBelongsToACustomer(t *testing.T) {
	c := newCustomers(t, nil)
	zoe, max := c.invited(1, "zoe@acme.example", "203.0.113.5"), c.invited(2, "max@bolt.example", "203.0.113.6")
	mine, draft, theirs := c.offer(1, "Lamps for Acme", true), c.offer(1, "Hidden draft", false), c.offer(2, "Bolts for Bolt", true)
	c.d.post("boss", "/api/tickets", `{"tic_name":"Acme question","tic_shp_fk":1,"tic_ofr_fk":2,"tic_secret":"they pay late"}`, 200)
	c.d.post("boss", "/api/tickets", `{"tic_name":"Bolt question","tic_shp_fk":2}`, 200)
	c.d.post("boss", "/api/tickets", `{"tic_name":"Nobody's question"}`, 200)

	home := zoe.get("/portal/", 200).body
	holds(t, home, "Hello Zoe", "Acme", "Lamps for Acme", "Offers to answer")
	// The numbers are long, because a form also has a random code in it.
	never := []string{"Bolt", "Hidden draft", "Nobody", "77123", "77,123", "43219", "43,219", "they pay late", "margin", "Margin", "secret"}
	for _, path := range []string{"/portal/", "/portal/offers", "/portal/tickets", "/portal/offers?q=o", "/portal/tickets?view=solved", fmt.Sprintf("/portal/offers/%d", mine), "/portal/tickets/1", "/portal/my_access", "/portal/tickets/new", "/portal/tickets/new?about=offers/3"} {
		lacks(t, zoe.get(path, 200).body, never...)
	}
	holds(t, zoe.get(fmt.Sprintf("/portal/offers/%d", mine), 200).body, "Part of Lamps for Acme", "Accept", "Decline")

	// A record of somebody else, a draft, and one that never was look the same.
	gone := zoe.get("/portal/offers/999", 404).body
	for _, path := range []string{fmt.Sprintf("/portal/offers/%d", draft), fmt.Sprintf("/portal/offers/%d", theirs), "/portal/tickets/2", "/portal/tickets/3", "/portal/tickets/02", "/portal/offers/0", "/portal/offers/-1", "/portal/offers/1x"} {
		if body := zoe.get(path, 404).body; body != gone {
			t.Fatal("another answer for", path)
		}
	}
	// Acme's question is about a draft, which shows neither name nor number.
	lacks(t, zoe.get("/portal/tickets/1", 200).body, "Hidden", "OFR-2", "offers/2")
	lacks(t, max.get("/portal/tickets/2", 200).body, "Lamps", "Acme")
	lacks(t, zoe.get(fmt.Sprintf("/portal/offers/%d", mine), 200).body, "Bolt question", "TIC-2")

	// A key of a program opens nothing here, also next to a good sign-in.
	zoe.header = map[string]string{"Authorization": "Bearer boss"}
	if x := zoe.do("GET", "/portal/offers", nil); x.code != 401 || strings.Contains(x.body, "Lamps") {
		t.Fatal(x.code, said(x.body))
	}
	zoe.header = nil

	// Nothing else has an address, whatever it is called.
	for _, path := range []string{"/portal/shops", "/portal/shops/1", "/portal/users", "/portal/persons/2", "/portal/emails", "/portal/emails/1", "/portal/files/1", "/portal/offer_lines/1", "/portal/runs", "/portal/api/tickets", "/portal/api/offers/3", "/portal/query", "/portal/mcp", "/portal/export/offers", "/portal/print/offers/1", "/portal/help", "/portal/access", "/portal/outsiders", "/portal/history", "/portal/observe", "/portal/openapi.json", "/portal/offers/1/pdf", "/portal/offers/1/file/1", "/portal/offers/new", "/portal/statement", "/portal/tickets/1/file/1", "/portal/tickets/1/edit", "/portal/attachment/1", "/portal/live.js", "/portal/api/live", "/portal/../api/tickets", "/portal//api"} {
		if x := zoe.do("GET", path, nil); x.code != 404 {
			t.Fatalf("%s answers %d: %.200s", path, x.code, said(x.body))
		}
	}
	// The sign-in of the portal is none for the application, by any door.
	for _, path := range []string{"/app/", "/app/tickets", "/app/tickets/1", "/api/tickets", "/api/offers/1", "/api/emails?about=tickets/1", "/attachment/1", "/api/snapshot", "/api/graph", "/openapi.json", "/query", "/help", "/history", "/outsiders", "/app/outsiders", "/export/offers", "/print/offers/1", "/api/changes", "/api/revision", "/live.js", "/observe"} {
		if x := zoe.do("GET", path, nil); x.code < 400 && x.code != 303 && (x.code != 307 || !strings.HasPrefix(x.to, "/app/")) || strings.Contains(x.body, "Lamps") {
			t.Fatalf("%s answers %d: %.200s", path, x.code, said(x.body))
		}
	}
	for _, path := range []string{"/api/tickets", "/actions/accept/1", "/api/actions/accept", "/mcp", "/api/batch", "/outsiders", "/api/emails", "/api/attachments", "/query"} {
		if x := zoe.do("POST", path, url.Values{"id": {"1"}}); x.code < 400 {
			t.Fatalf("POST %s answers %d", path, x.code)
		}
	}
	// And the keys of the application open nothing in the portal.
	for _, key := range []string{"Bearer boss", "Bearer bkk_x", "Basic Ym9zczpib3Nz"} {
		stranger := c.guest("203.0.113.9")
		stranger.header["Authorization"] = key
		stranger.get("/portal/offers", 401)
		stranger.get("/portal/", 401)
		stranger.get("/portal/portal.css", 200) // The staff page uses it too.
	}
	if x := c.guest("203.0.113.9").do("GET", "/portal/offers", nil); x.code != 303 || !strings.HasPrefix(x.to, "/portal/login") {
		t.Fatal(x)
	}
	foreign := c.guest("203.0.113.9")
	foreign.cookies = zoe.cookies
	foreign.header["Host"] = "evil.example"
	foreign.get("/portal/", 403)
}

func TestPortalWritesOnlyToWhatBelongsToACustomer(t *testing.T) {
	c := newCustomers(t, nil)
	zoe, max := c.invited(1, "zoe@acme.example", "203.0.113.5"), c.invited(2, "max@bolt.example", "203.0.113.6")
	mine, theirs, other := c.offer(1, "Lamps", true), c.offer(2, "Bolts", true), c.offer(1, "Shades", true)
	draft := c.offer(1, "Draft", false)
	row := func(id int) Row { return c.a.state.find("offers", id) }
	version := func(id int) string { return fmt.Sprint(num(row(id)["version"])) }
	at := func(id int) string { return fmt.Sprintf("/portal/offers/%d", id) }

	before := c.a.state.Revision
	zoe.post(at(theirs), 404, "do", "accept", "version", version(theirs))
	zoe.post(at(draft), 404, "do", "accept", "version", version(draft))
	zoe.post(at(mine), 422, "do", "send", "version", version(mine))
	zoe.post(at(mine), 422, "do", "message", "text", "hello")
	zoe.post(at(mine), 409, "do", "accept", "version", "0")
	zoe.post(at(mine), 409, "do", "accept")
	zoe.post(at(mine), 422, "do", "accept", "version", version(mine), "ofr_reference", strings.Repeat("x", 21))
	zoe.post(at(mine), 422, "do", "decline", "version", version(mine))
	zoe.post("/portal/offers", 404, "ofr_name", "Mine now")
	zoe.post("/portal/shops", 404, "shp_name", "Mine now")
	zoe.post("/portal/persons/2", 404, "psn_shp_fk", "1")
	zoe.post("/portal/", 404, "do", "accept")
	c.guest("203.0.113.7").post(at(mine), 303, "do", "accept", "version", version(mine))
	evil := c.guest("203.0.113.5")
	evil.cookies = zoe.cookies
	evil.header["Sec-Fetch-Site"], evil.header["Origin"] = "cross-site", "https://evil.example"
	evil.post(at(mine), 403, "do", "accept", "version", version(mine))
	if c.a.state.Revision != before {
		t.Fatal("something was saved")
	}

	// The name comes from the sign-in, and nothing else in the form counts.
	zoe.post(at(mine), 303, "do", "accept", "version", version(mine), "ofr_reference", " PO 7 ", "ofr_signer", "Somebody else", "ofr_price", "1", "ofr_shp_fk", "2")
	if x := row(mine); x["status"] != "Accepted" || x["signer"] != "Zoe Ash" || x["reference"] != "PO 7" || x["price"] != 120.0 || num(x["shp_fk"]) != 1 {
		t.Fatal(x)
	}
	holds(t, zoe.get(at(mine)+"?done=accept", 200).body, "Thank you for the order.")
	lacks(t, zoe.get(at(mine)+"?done=%3Cb%3Ehello", 200).body, "hello")
	lacks(t, zoe.get(at(mine), 200).body, `value="accept"`)
	zoe.post(at(mine), 409, "do", "accept", "version", version(mine))
	zoe.post(at(other), 303, "do", "decline", "version", version(other), "ofr_reason", "Too <b>dear</b>")
	if x := row(other); x["status"] != "Declined" || x["reason"] != "Too <b>dear</b>" {
		t.Fatal(x)
	}
	if x := row(theirs); x["status"] != "Sent" {
		t.Fatal(x)
	}

	// A question belongs to whoever is signed in, and the form cannot say
	// otherwise. A link to somebody else's offer is left out.
	nonce := func(g *guest, path string) string {
		m := regexp.MustCompile(`name="form" value="([^"]+)"`).FindStringSubmatch(g.get(path, 200).body)
		if m == nil {
			t.Fatal("no form at", path)
		}
		return m[1]
	}
	key := nonce(zoe, "/portal/tickets/new")
	send := []string{"form", key, "subject", "Broken {text}", "text", "It is <i>dark</i>.", "tic_shp_fk", "2", "tic_secret", "x", "about", fmt.Sprintf("offers/%d", theirs), "tic_priority", "High"}
	to := zoe.upload("/portal/tickets", 303, map[string]string{"photo.txt": "the lamp"}, send...).to
	if to != "/portal/tickets/1?done=new" {
		t.Fatal(to)
	}
	x := c.a.state.find("tickets", 1)
	if num(x["shp_fk"]) != 1 || num(x["psn_fk"]) != 1 && x["psn_fk"] != nil || x["secret"] != nil || x["ofr_fk"] != nil || x["name"] != "Broken {text}" || x["priority"] != "Low" {
		t.Fatal(x)
	}
	// Sent twice, it is there once.
	if again := zoe.upload("/portal/tickets", 303, nil, send...).to; again != to || c.a.state.size("tickets") != 1 {
		t.Fatal(again, c.a.state.size("tickets"))
	}
	page := zoe.get("/portal/tickets/1", 200).body
	holds(t, page, "It is &lt;i&gt;dark&lt;/i&gt;.", "photo.txt", "/portal/tickets/1/file/1")
	if got := zoe.get("/portal/tickets/1/file/1", 200); got.body != "the lamp" || !strings.Contains(got.h.Get("Content-Disposition"), "attachment") {
		t.Fatal(got)
	}
	max.get("/portal/tickets/1/file/1", 404)
	max.get("/portal/tickets/1", 404)
	before = c.a.state.Revision
	max.post("/portal/tickets/1", 404, "do", "message", "text", "me too")
	if c.a.state.Revision != before {
		t.Fatal("somebody else wrote")
	}

	// People here answer, and only what went to this customer shows.
	c.d.form("ben", "/api/emails", 200, "about", "tickets/1", "to", "zoe@acme.example", "subject", "Re: Broken", "body", "Which lamp is it?", "then", "answer")
	c.d.form("ben", "/api/emails", 200, "about", "tickets/1", "to", "maker@lamps.example", "subject", "Acme again", "body", "They always complain.")
	c.d.upload("ben", "tickets/1", 200, "internal.txt", "our cost is 43")
	lacks(t, zoe.get("/portal/tickets/1", 200).body, "always complain")
	c.deliver()
	if a, b := c.a.state.find("emails", 2), c.a.state.find("emails", 3); a["status"] != mailSent || b["status"] != mailKept {
		t.Fatal(a["status"], b["status"])
	}
	page = zoe.get("/portal/tickets/1", 200).body
	holds(t, page, "Which lamp is it?", "Your turn", "Ben")
	lacks(t, page, "always complain", "internal.txt", "maker@")
	zoe.get("/portal/tickets/1/file/2", 404)
	if x := c.a.state.find("tickets", 1); x["status"] != "Waiting" {
		t.Fatal(x)
	}
	key = nonce(zoe, "/portal/tickets/1")
	zoe.upload("/portal/tickets/1", 303, nil, "do", "message", "form", key, "text", "The green one.")
	zoe.upload("/portal/tickets/1", 303, nil, "do", "message", "form", key, "text", "The green one.")
	if x := c.a.state.find("tickets", 1); x["status"] != "Open" || c.a.state.size("emails") != 4 {
		t.Fatal(x, c.a.state.size("emails"))
	}
	if x := c.a.state.find("emails", 4); !strings.Contains(argString(x, "from"), "zoe@acme.example") || num(x["usr_fk"]) != 2 {
		t.Fatal(x)
	}
	// A question about an own offer keeps the link.
	holds(t, zoe.get(at(mine), 200).body, fmt.Sprintf("/portal/tickets/new?about=offers/%d", mine))
	zoe.upload("/portal/tickets", 303, nil, "subject", "About it", "text", "When?", "about", fmt.Sprintf("offers/%d", mine))
	if x := c.a.state.find("tickets", 2); num(x["ofr_fk"]) != mine {
		t.Fatal(x)
	}
	holds(t, zoe.get(at(mine), 200).body, "TIC-2")
	// A question that moves to another customer takes along nothing they wrote.
	c.d.send("boss", "PATCH", "/api/tickets/1", "application/json", strings.NewReader(fmt.Sprintf(`{"tic_shp_fk":2,"tic_version":%v}`, c.a.state.find("tickets", 1)["version"])), 200)
	zoe.get("/portal/tickets/1", 404)
	zoe.get("/portal/tickets/1/file/1", 404)
	lacks(t, max.get("/portal/tickets/1", 200).body, "green", "photo.txt", "Which lamp")
	max.get("/portal/tickets/1/file/1", 404)
}

func TestPortalLetsInOnlyWhoWasInvited(t *testing.T) {
	c := newCustomers(t, nil)
	// Who cannot read an address cannot invite, and nobody else sees the page.
	holds(t, c.d.form("eve", "/outsiders", 200, "person", "1", "do", "invite"), "email address you can see")
	if len(c.a.lobby.door.list()) != 0 {
		t.Fatal("invited")
	}
	zoe := c.invited(1, "zoe@acme.example", "203.0.113.5")
	holds(t, c.d.get("ben", "/outsiders", 200), "Zoe Ash", "Has access")
	lacks(t, c.d.get("eve", "/outsiders", 200), "zoe@")
	if c.a.signins() != nil && len(c.a.signins()) != 3 {
		t.Fatal("a customer is among the people who work here")
	}
	change := func(path, body string) {
		t.Helper()
		route, id := splitRecord(path)
		c.d.send("boss", "PATCH", "/api/"+path, "application/json", strings.NewReader(fmt.Sprintf(`{%s,%q:%v}`, body, c.a.resource(route).prefix()+"_version", c.a.state.find(route, id)["version"])), 200)
	}
	// Another customer, or another address, ends the access at once.
	c.offer(1, "Lamps", true)
	change("persons/1", `"psn_shp_fk":2`)
	holds(t, zoe.get("/portal/offers", 403).body, "no longer works")
	zoe = c.guest("203.0.113.5")
	zoe.post("/portal/login", 303, "login", "zoe@acme.example", "password", testWords)
	zoe.get("/portal/offers", 403)
	change("persons/1", `"psn_shp_fk":1,"psn_email":"zoe@home.example"`)
	zoe.post("/portal/login", 303, "login", "zoe@acme.example", "password", testWords)
	zoe.get("/portal/offers", 403)
	holds(t, c.d.get("boss", "/outsiders?person=1", 200), "Invite again")
	zoe = c.invited(1, "zoe@home.example", "203.0.113.5")
	holds(t, zoe.get("/portal/offers", 200).body, "Lamps")
	c.guest("203.0.113.5").post("/portal/login", 422, "login", "zoe@acme.example", "password", testWords)

	// Stopping works at once as well, and a program or a role is no way in.
	c.d.form("ben", "/outsiders", 200, "person", "1", "do", "stop")
	zoe.get("/portal/offers", 303)
	// An invitation is no way around that, and nobody
	// comes back who never came.
	holds(t, c.d.form("ben", "/outsiders", 200, "person", "1", "do", "invite"), "back in first")
	lacks(t, c.d.form("ben", "/outsiders", 200, "person", "2", "do", "back"), "can sign in again")
	c.d.get("boss", "/portal/offers", 401)
	x := c.guest("203.0.113.5").post("/portal/login", 422, "login", "zoe@home.example", "password", testWords)
	holds(t, x.body, "stopped")
	lacks(t, x.body, "administrator")
	for _, do := range []string{"ask", "passkey", "step", "first"} {
		c.guest("203.0.113.8").post("/portal/login", 400, "do", do)
	}
	c.d.form("ben", "/outsiders", 200, "person", "1", "do", "back")
	zoe.post("/portal/login", 303, "login", "zoe@home.example", "password", testWords, "next", "https://evil.example/")
	for _, do := range []string{"add", "ready", "single", "remove", ""} {
		zoe.post("/portal/my_access", 400, "do", do)
	}
	zoe.post("/portal/my_access", 303, "do", "password", "old", testWords, "password", otherWords)
	zoe.get("/portal/offers", 200)
	// Guessing gets slow.
	g := c.guest("203.0.113.10")
	for range freeTries {
		g.post("/portal/login", 422, "login", "zoe@home.example", "password", "wrong words here")
	}
	g.post("/portal/login", 429, "login", "zoe@home.example", "password", otherWords)
	if x := g.do("GET", "/portal/login?next=https://evil.example/", nil); strings.Contains(x.body, "evil") {
		t.Fatal("leads away")
	}
	// Removing the personal data of somebody removes the sign-in as well.
	max := c.invited(2, "max@bolt.example", "203.0.113.6")
	max.get("/portal/offers", 200)
	ask := func(more string) string {
		return c.d.post("boss", "/api/privacy/cleanup", `{"operation":"pseudonymize","resource":"persons","id":2`+more+`}`, 200)
	}
	var plan struct {
		Confirmation string
		Revision     int
	}
	if e := json.Unmarshal([]byte(ask("")), &plan); e != nil {
		t.Fatal(e)
	}
	ask(fmt.Sprintf(`,"revision":%d,"confirm":%q`, plan.Revision, plan.Confirmation))
	max.get("/portal/offers", 303)
	if n := len(c.a.lobby.door.list()); n != 1 {
		t.Fatal(n)
	}
	// It all holds after a restart.
	c.a.Close()
	c.start(false)
	c.d.a = c.a
	zoe.get("/portal/offers", 200)
}

func TestPortalFormsTakeLittle(t *testing.T) {
	c := newCustomers(t, nil)
	zoe := c.invited(1, "zoe@acme.example", "203.0.113.5")
	stamp := regexp.MustCompile(`name="form" value="([^"]+)"`)
	open := func(g *guest, name string) string {
		t.Helper()
		return stamp.FindStringSubmatch(g.get("/portal/form/"+name, 200).body)[1]
	}
	g := c.guest("198.51.100.1")
	key := open(g, "question")
	ask := func(g *guest, key string, code int, more ...string) heard {
		t.Helper()
		form := twos([]string{"form", key, "name", "Zoe", "address", "zoe@acme.example", "subject", "Hello", "text", "Can you help?"})
		for i := 0; i < len(more); i += 2 {
			form.Set(more[i], more[i+1])
		}
		return g.want(g.do("POST", "/portal/form/question", form), "the form", code)
	}
	ask(g, key, 422) // too quick
	c.later(time.Minute)
	ask(g, "", 422)
	ask(g, "12-abc", 422)
	ask(g, key, 422, "website", "http://spam.example")
	ask(g, key, 422, "address", "nobody")
	ask(g, key, 422, "address", "a@b.example, c@d.example")
	ask(g, key, 422, "text", " ")
	ask(g, key, 422, "text", strings.Repeat("x", 5001))
	holds(t, ask(g, key, 422, "subject", strings.Repeat("y", 41)).body, "up to 40 characters", "Can you help?")
	if c.a.state.size("tickets") != 0 {
		t.Fatal("saved")
	}
	ask(g, key, 303, "tic_shp_fk", "1", "tic_secret", "x")
	ask(g, key, 303)
	x := c.a.state.find("tickets", 1)
	if c.a.state.size("tickets") != 1 || x["shp_fk"] != nil || x["psn_fk"] != nil || x["secret"] != nil || x["from"] != "zoe@acme.example" {
		t.Fatal(c.a.state.size("tickets"), x)
	}
	// Typing the address of a customer shows nothing to that customer, and
	// sends no email to anybody.
	lacks(t, zoe.get("/portal/tickets", 200).body, "Hello")
	zoe.get("/portal/tickets/1", 404)
	if c.a.state.size("emails") != 1 || c.a.state.find("emails", 1)["status"] != mailRead {
		t.Fatal("an email went out")
	}
	// People here can write back.
	holds(t, fmt.Sprint(c.a.as(Identity{User: 2, Role: "helper", Purposes: []string{"help"}}).compose("tickets", 1, 0)["to"]), "zoe@acme.example")

	// One address gets a few an hour.
	for range formPerHour - 2 {
		key = open(g, "question")
		c.later(5 * time.Second)
		ask(g, key, 303)
	}
	key = open(g, "question")
	c.later(5 * time.Second)
	if x := ask(g, key, 429); x.h.Get("Retry-After") == "" {
		t.Fatal(x.h)
	}
	// Many together make a form busy. It then asks each browser for some work,
	// and stays open for everybody who does it.
	size := c.a.state.size("tickets")
	for i := range 40 {
		h := c.guest(fmt.Sprintf("192.0.%d.9", i))
		page := h.get("/portal/form/question", 200).body
		key = stamp.FindStringSubmatch(page)[1]
		c.later(5 * time.Second)
		busy := formPerHour+i >= 8
		if strings.Contains(page, "data-work=") != busy {
			t.Fatal(i, page)
		}
		if !busy {
			ask(h, key, 303)
			continue
		}
		x := ask(h, key, 422).body
		holds(t, x, "Can you help?", `value="`+key+`"`, "data-go", "Many messages")
		ask(h, key, 422, "work", "1")
		bits := parseID(regexp.MustCompile(`data-work="(\d+)"`).FindStringSubmatch(x)[1])
		if want := formWork + map[bool]int{false: 0, true: 1}[formPerHour+i >= 16] + map[bool]int{false: 0, true: 1}[formPerHour+i >= 32]; bits != want {
			t.Fatal(i, bits, want)
		}
		if i%9 == 0 {
			n := 0
			for workDone(key, fmt.Sprint(n)) < bits {
				n++
			}
			ask(h, key, 303, "work", fmt.Sprint(n))
			ask(h, strings.Replace(key, "-", "-x", 1), 422, "work", fmt.Sprint(n))
			continue
		}
		c.a.lobby.door.store.change(t.Context(), func(s accountTx) error {
			return s.try(try{tokenHash("portal:form:question"), "elsewhere", false, c.clock()})
		})
	}
	if n := c.a.state.size("tickets") - size; n < 5 {
		t.Fatal("the form was closed", n)
	}
	// Neighbors count together.
	c.later(2 * time.Hour)
	for i := range formPerNet + 1 {
		h := c.guest(fmt.Sprintf("192.0.2.%d", i+1))
		key = open(h, "shop")
		c.later(5 * time.Second)
		h.post("/portal/form/shop", map[bool]int{true: 303, false: 429}[i < formPerNet], "form", key, "company", fmt.Sprint("Row ", i))
	}
	c.later(2 * time.Hour)
	key = open(g, "question")
	c.later(5 * time.Second)
	ask(g, key, 303)

	h := c.guest("198.51.100.99")
	key = open(h, "shop")
	c.later(5 * time.Second)
	h.post("/portal/form/shop", 303, "form", key, "company", "  Nut   and Co ", "shp_email", "x@y.example")
	if x := c.a.state.find("shops", 3+formPerNet); x["name"] != "Nut and Co" || x["email"] != nil {
		t.Fatal(x)
	}
	holds(t, h.get("/portal/form/shop/thanks", 200).body, "We call you.")
	h.get("/portal/form/users", 404)
	h.get("/portal/form/", 404)
	h.want(h.do("POST", "/portal/form/shop", url.Values{"company": {strings.Repeat("x", 70000)}}), "a large form", 400)
}

func TestNeighbors(t *testing.T) {
	for in, want := range map[string]string{"192.0.2.77": "192.0.2.0/24", "2001:db8:1:2::/64": "2001:db8:1::/48", "2001:db8:1:ff::1": "2001:db8:1::/48", "odd": "odd"} {
		if got := neighbors(in); got != want {
			t.Error(in, got)
		}
	}
	// work.js finds the same.
	if workDone("abc", "") != 0 || workDone("1766600000-abcdef0123456789abcdef08", "297360") < 18 {
		t.Error("work")
	}
}

func TestPortalRights(t *testing.T) {
	a, e := Open(Options{Dir: portalApp(t)})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	holds(t, strings.Join(a.Rights(), "\n")+"\n", "portal lets helper invite people\n", "portal shows ofr_price\n", "portal shows offers by ofr_shp_fk in sent [", "portal takes messages about tickets\n", `portal runs accept with {"ofr_signer":"{person}"} and ["ofr_reference"]`, `everybody makes shops with the form shop and {"shp_name":"{company}"}`)
}

func TestPortalIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Fields":["ofr_price"]`, `"Fields":["ofr_price","psn_name"]`, "unknown field"},
		{`"Fields":["ofr_price"]`, `"Fields":["ofr_usr_fk"]`, "customers cannot see"},
		{`"Fields":["tic_text",`, `"Fields":["tic_from",`, "personal"},
		{`"Scope":"sent"`, `"Scope":"nothing"`, "what customers see"},
		{`"Party":"ofr_shp_fk"`, `"Party":"ofr_usr_fk"`, "no link to the customer"},
		{`"Action":"accept"`, `"Action":"solve"`, "unknown action"},
		{`"Resource":"offers","Party"`, `"Resource":"offer_lines","Party"`, "cannot see"},
		{`"Opens":"shops"`, `"Opens":"users"`, "cannot make"},
		{`"Opens":"shops"`, `"Opens":"emails"`, "cannot make"},
		{`"Values":{"shp_name":"{company}"}`, `"Values":{"shp_name":"{firm}"}`, "unknown word"},
		{`"Title":"Help for customers"`, `"Title":"Help"`, "title of its own"},
		{`"ofr_signer":"{person}"`, `"ofr_signer":"{contact}"`, "does not take ofr_signer"},
		{`"Stewards":["helper"]`, `"Stewards":["boss"]`, "unknown role"},
		{`"Lines":{"Resource":"offer_lines"`, `"Lines":{"Resource":"tickets"`, "tickets are not its lines"},
		{`"Columns":["ofl_name","ofl_price"]}`, `"Columns":[]}`, "offer_lines are not its lines"},
		{`"decline":{`, `"decline":{"Told":true,`, "decline is not for people outside"},
	} {
		if _, e := Open(Options{Dir: portalApp(t, x[0], x[1])}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// shopApp is a portal where customers order goods, and read answers.
func shopApp(t *testing.T, change ...string) string {
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, p string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]},`, route, table, strings.Join(append([]string{field(p+"_id", "integer", ""), field(p+"_version", "integer", "")}, fields...), ","))
	}
	const private = `,"optional":true,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`
	return portalApp(t, append([]string{
		`{"route":"offer_lines"`, table("goods", "good_gds", "gds", field("gds_name", "string", ""), field("gds_price", "number", ""), field("gds_open", "boolean", `,"default":false`), field("gds_cost", "number", `,"optional":true,"private":true`)) +
			table("answers", "answer_ans", "ans", field("ans_name", "string", ""), field("ans_open", "boolean", `,"default":false`), field("ans_live", "integer", `,"optional":true`)) +
			table("blocks", "block_blk", "blk", field("blk_about", "string", `,"any":true`), field("blk_key", "string", ""), field("blk_kind", "string", `,"enum":["text","h1","bullet"]`), field("blk_text", "string", private), field("blk_depth", "integer", ""), field("blk_checked", "boolean", ""), field("blk_place", "number", ""), field("blk_usr_fk", "integer", ""), field("blk_at", "string", "")) +
			table("editions", "edition_edi", "edi", field("edi_about", "string", `,"any":true`), field("edi_name", "string", `,"optional":true`), field("edi_usr_fk", "integer", ""), field("edi_at", "string", ""), field("edi_text", "string", strings.Replace(private, `,"optional":true`, "", 1))) + `{"route":"offer_lines"`,
		field("ofr_reason", "string", `,"optional":true`), field("ofr_reason", "string", `,"optional":true`) + "," + field("ofr_psn_from_fk", "integer", `,"optional":true`) + "," + field("ofr_day", "date", `,"optional":true`) + "," + field("ofr_total", "number", `,"formula":"sum(ofl_price)"`),
		field("ofl_name", "string", ""), field("ofl_gds_fk", "integer", `,"optional":true`) + "," + field("ofl_count", "number", `,"default":1,"minimum":0`) + "," + field("ofl_name", "string", `,"from":"ofl_gds_fk.gds_name"`),
		field("ofl_price", "number", ""), field("ofl_price", "number", `,"from":"ofl_gds_fk.gds_price"`),
		`"offers":{"sent":`, `"goods":{"open":[{"Field":"gds_open","Op":"eq","Values":["true"]}]},"answers":{"open":[{"Field":"ans_open","Op":"eq","Values":["true"]}]},"offers":{"placed":[{"Field":"ofr_psn_from_fk","Op":"present"}],"sent":`,
		`"Lines":{"Resource":"offer_lines","Columns":["ofl_name","ofl_price"]},`, `"Lines":{"Resource":"offer_lines","Columns":["ofl_name","ofl_price"]},"Totals":["ofr_total"],
			"Shop":{"Title":"Order goods","Button":"Order","Placed":"placed","Contact":"ofr_psn_from_fk","Item":"ofl_gds_fk","Scope":"open","Quantity":"ofl_count","Price":"ofl_price","Columns":["ofl_name","ofl_count","ofl_price"],"Again":"Again","Values":{"ofr_name":"{items}","ofr_day":"{day}","ofr_price":0},"Inputs":[{"Name":"day","Label":"Day","Kind":"date","Optional":true}]},`,
		`"Forms":{"question"`, `"Help":{"Resource":"answers","Label":"Answers","Scope":"open"},"Forms":{"question"`,
		portalWriting[0], portalWriting[1],
	}, change...)...)
}

var portalWriting = [2]string{`"Schedules":{"Page"`, `"Writing":{"On":{"answers":{"Live":"ans_live"}},"Blocks":{"Resource":"blocks","About":"blk_about","Key":"blk_key","Kind":"blk_kind","Text":"blk_text","Depth":"blk_depth","Checked":"blk_checked","Place":"blk_place","Author":"blk_usr_fk","At":"blk_at"},"Editions":{"Resource":"editions","About":"edi_about","Name":"edi_name","Author":"edi_usr_fk","At":"edi_at","Text":"edi_text"}},"Schedules":{"Page"`}

func TestPortalShop(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir = shopApp(t) })
	c.d.post("boss", "/api/goods", `{"gds_name":"Lamp","gds_price":40,"gds_open":true,"gds_cost":11}`, 200)
	c.d.post("boss", "/api/goods", `{"gds_name":"Plan","gds_price":7000}`, 200)
	c.d.post("boss", "/api/goods", `{"gds_name":"Rope","gds_price":3,"gds_open":true}`, 200)
	zoe, max := c.invited(1, "zoe@acme.example", "203.0.113.5"), c.invited(2, "max@bolt.example", "203.0.113.6")
	holds(t, zoe.get("/portal/", 200).body, "Order goods", "Answers")
	page := zoe.get("/portal/offers/order", 200).body
	holds(t, page, "Lamp", "Rope", `name="i1"`)
	lacks(t, page, "Plan", "7", "11")
	value := func(name string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatal("no", name, said(page))
		}
		return m[1]
	}
	page = zoe.get("/portal/offers/order?go=check&i1=2&i2=1&i3=4", 200).body
	holds(t, page, "43", "One product cannot be ordered here")
	lacks(t, page, "Plan")
	send := []string{"do", "order", "i1", "2", "i3", "4", "form", value("form"), "total", value("total"), "day", "2026-12-28", "ofr_shp_fk", "2", "ofl_price", "1", "ofr_margin", "5", "ofr_status", "Accepted"}
	zoe.post("/portal/offers", 409, append(append([]string{}, send...), "i2", "1")...)
	// More offers than sign-ins, so that the two numbers differ.
	for range 4 {
		c.offer(2, "Theirs", false)
	}
	size := c.a.state.size("offers")
	zoe.post("/portal/offers", 303, send...)
	zoe.post("/portal/offers", 303, send...)
	if c.a.state.size("offers") != size+1 {
		t.Fatal(c.a.state.size("offers"))
	}
	x := c.a.state.find("offers", size+1)
	if x["shp_fk"] != 1.0 || x["psn_from_fk"] != 1.0 || x["status"] != "Draft" || x["margin"] != nil || x["day"] != "2026-12-28" || x["name"] != "Lamp and 1 more" || x["total"] != 43.0 {
		t.Fatal(x)
	}
	at := fmt.Sprintf("/portal/offers/%d", size+1)
	holds(t, zoe.get(at, 200).body, "Lamp", "Again")
	max.get(at, 404)
	lacks(t, max.get(fmt.Sprintf("/portal/offers/order?from=%d", size+1), 200).body, "before you send it")
	holds(t, zoe.get(fmt.Sprintf("/portal/offers/order?from=%d", size+1), 200).body, "before you send it")
	// The customer keeps seeing it, and a draft from here stays inside.
	zoe.get(fmt.Sprintf("/portal/offers/%d", c.offer(1, "Ours", false)), 404)
	zoe.post("/portal/tickets", 422, "do", "order", "i1", "1")
}

func TestPortalShopIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Placed":"placed"`, `"Placed":"nothing"`, "what customers placed"},
		{`"Contact":"ofr_psn_from_fk"`, `"Contact":"ofr_usr_fk"`, "no person of a customer"},
		{`"Item":"ofl_gds_fk"`, `"Item":"ofl_price"`, "no link to a product"},
		{`"ofl_gds_fk","Scope":"open"`, `"ofl_gds_fk","Scope":"all"`, "customers may choose"},
		{`"Quantity":"ofl_count"`, `"Quantity":"ofl_name"`, "no quantity"},
		{`"Columns":["ofl_name","ofl_count","ofl_price"]`, `"Columns":["ofl_name","ofl_margin"]`, "unknown field"},
		{`"Price":"ofl_price","Columns"`, `"Fields":["gds_cost"],"Price":"ofl_price","Columns"`, "private"},
		{`"ofr_price":0`, `"ofr_price":"{day}"`, "cannot set"},
		{`"Name":"day"`, `"Name":"items"`, "invalid form"},
		{`"Help":{"Resource":"answers"`, `"Help":{"Resource":"offers"`, "a list of its own"},
		{`"Help":{"Resource":"answers"`, `"Help":{"Resource":"goods"`, "no published texts"},
		{`"Label":"Answers","Scope":"open"`, `"Label":"Answers","Scope":"all"`, "what customers see"},
		{`"Label":"Answers",`, `"Label":"Answers","Topic":"ans_live",`, "invalid topic"},
	} {
		if _, e := Open(Options{Dir: shopApp(t, x[0], x[1])}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestPortalHelp(t *testing.T) {
	c := newCustomers(t, func(o *Options) { o.Dir = shopApp(t) })
	c.d.post("boss", "/api/answers", `{"ans_name":"Change a bulb","ans_open":true}`, 200)
	c.d.post("boss", "/api/answers", `{"ans_name":"Margins","ans_open":false}`, 200)
	for id, text := range map[int]string{1: "Unscrew the old bulb, see ANS-2 and ANS-1", 2: "Never tell a margin"} {
		c.d.post("boss", "/api/texts", fmt.Sprintf(`{"about":"answers/%d","steps":[{"key":"aaaaaa","text":%q}]}`, id, text), 200)
	}
	zoe := c.invited(1, "zoe@acme.example", "203.0.113.5")
	zoe.get("/portal/answers/1", 404)
	c.d.post("boss", "/api/texts", `{"about":"answers/1","do":"publish"}`, 200)
	c.d.post("boss", "/api/texts", `{"about":"answers/2","do":"publish"}`, 200)
	c.d.post("boss", "/api/texts", `{"about":"answers/1","steps":[{"key":"bbbbbb","text":"Not said yet"}]}`, 200)
	page := zoe.get("/portal/answers/1", 200).body
	holds(t, page, "Unscrew the old bulb", "ANS-2", `<a href="/portal/answers/1">Change a bulb</a>`)
	lacks(t, page, "Not said yet", "Margins")
	page = zoe.get("/portal/answers", 200).body
	holds(t, page, "Change a bulb")
	lacks(t, page, "Margins")
	lacks(t, zoe.get("/portal/answers?q=margin", 200).body, "Never tell")
	holds(t, zoe.get("/portal/answers?like=my+bulb+has+to+change", 200).body, "Change a bulb")
	zoe.get("/portal/answers/2", 404)
	zoe.get("/portal/answers/01", 404)
	c.guest("203.0.113.9").get("/portal/answers", 303)
}

func TestPublicFormAboutARecord(t *testing.T) {
	shop := `"shop":{"Title":"Open a shop"`
	c := newCustomers(t, func(o *Options) {
		o.Dir = portalApp(t, shop, `"apply":{"Title":"Apply","Brand":"The Bakery","Button":"Send","Opens":"tickets","Done":"Thank you.","Values":{"tic_name":"{name}"},"Inputs":[{"Name":"name","Label":"Name"}],
			"About":{"Resource":"offers","Scope":"open","Link":"tic_ofr_fk","Label":"Open jobs","None":"Nothing is open.","Columns":["ofr_price"],"Names":{"ofr_price":"Pay"},"Text":"ofr_reference"},
			"Files":{"Label":"CV","Kinds":["pdf","docx"],"Most":1,"Size":1}},`+shop)
	})
	c.offer(1, "Baker", true)
	c.offer(1, "Secret plan", false)
	g := c.guest("198.51.100.7")
	list := g.get("/portal/form/apply", 200).body
	holds(t, list, "The Bakery", "Open jobs", "Baker", "Pay", "/portal/form/apply/1")
	lacks(t, list, "Secret plan", "noindex", "77123", "77,123")
	v := &view{a: c.a}
	if got := []string{v.formPath("apply"), v.formPath("apply", 1), v.formPath("apply", 2), v.formPath("shop", 1), v.formPath("none")}; !slices.Equal(got, []string{"/portal/form/apply", "/portal/form/apply/1", "", "", ""}) {
		t.Error(got)
	}
	page := g.get("/portal/form/apply/1", 200).body
	holds(t, page, "Baker", "multipart/form-data", `accept=".pdf,.docx"`, "PDF, DOCX, up to 1 MB")
	for _, at := range []string{"2", "9", "01", "x", "1/x", "0"} {
		lacks(t, g.get("/portal/form/apply/"+at, 404).body, "Secret plan")
	}
	key := regexp.MustCompile(`name="form" value="([^"]+)"`).FindStringSubmatch(page)[1]
	c.later(time.Minute)
	pdf := "%PDF-1.4 my life"
	send := func(at string, code int, files map[string]string) heard {
		t.Helper()
		return g.upload("/portal/form/apply/"+at, code, files, "form", key, "name", "Zoe Quill", "tic_ofr_fk", "2")
	}
	holds(t, send("1", 422, nil).body, "Choose a file", "Zoe Quill")
	holds(t, send("1", 422, map[string]string{"cv.exe": pdf}).body, "does not fit")
	holds(t, send("1", 422, map[string]string{"cv.pdf": "<html>"}).body, "does not fit", "Choose it again")
	send("1", 422, map[string]string{"a.pdf": pdf, "b.pdf": pdf})
	send("1", 422, map[string]string{"a.pdf": pdf + strings.Repeat("x", 1<<20)})
	send("1", 413, map[string]string{"a.pdf": pdf + strings.Repeat("x", 2<<20)})
	send("2", 404, map[string]string{"cv.pdf": pdf})
	if left, _ := filepath.Glob(c.o.FileDirectory + "/*/*"); c.a.state.size("tickets") != 0 || len(left) != 0 {
		t.Fatal("kept", c.a.state.size("tickets"), left)
	}
	if x := send("1", 303, map[string]string{"cv.pdf": pdf}); x.to != "/portal/form/apply/1/thanks" {
		t.Fatal(x.to)
	}
	send("1", 303, map[string]string{"cv.pdf": pdf})
	holds(t, g.get("/portal/form/apply/1/thanks", 200).body, "Thank you.")
	k := c.a.filing()
	if x := c.a.state.find("tickets", 1); c.a.state.size("tickets") != 1 || num(x["ofr_fk"]) != 1 || c.a.state.size("files") != 1 || c.a.state.find("files", 1)[k.about] != "tickets/1" {
		t.Fatal(x, c.a.state.size("files"))
	}
	c.d.post("boss", "/api/actions/decline", fmt.Sprintf(`{"id":1,"version":%v,"ofr_reason":"No"}`, c.a.state.find("offers", 1)["version"]), 200)
	holds(t, g.get("/portal/form/apply", 200).body, "Nothing is open.")
	holds(t, g.get("/portal/form/apply/1", 404).body, "no longer open", "Open jobs")
	send("1", 404, map[string]string{"cv.pdf": pdf})
	holds(t, g.get("/portal/form/apply/1/thanks", 200).body, "Thank you.")
}
