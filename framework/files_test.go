package binnenkern

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// corresponding adds customers, files and emails to the books fixture.
func corresponding(t *testing.T, change func(app map[string]any, model *[]any)) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("testdata/books")); e != nil {
		t.Fatal(e)
	}
	decode := func(s string) (v any) {
		if e := json.Unmarshal([]byte(s), &v); e != nil {
			t.Fatal(e)
		}
		return v
	}
	var model []any
	app := map[string]any{}
	for name, v := range map[string]any{"registry.json": &model, "app.json": &app} {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e == nil {
			e = json.Unmarshal(b, v)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	for _, r := range model {
		if r := r.(map[string]any); r["route"] == "orders" {
			r["fields"] = append(r["fields"].([]any), decode(`{"name":"sor_cli_fk","label":"Client","type":"integer","description":"Client.","optional":true}`))
		}
	}
	const own = `"privacy":{"class":"personal","subject":"contact","purpose":"sales"}`
	model = append(model, decode(strings.ReplaceAll(`[
		{"route":"clients","table":"client_cli","fields":[
			{"name":"cli_id","label":"Client ID","type":"integer","description":"Client ID."},
			{"name":"cli_version","label":"Version","type":"integer","description":"Version."},
			{"name":"cli_name","label":"Name","type":"string","description":"Name."},
			{"name":"cli_email","label":"Email","type":"string","description":"General address.","optional":true}]},
		{"route":"persons","table":"person_psn","fields":[
			{"name":"psn_id","label":"Person ID","type":"integer","description":"Person ID."},
			{"name":"psn_version","label":"Version","type":"integer","description":"Version."},
			{"name":"psn_name","label":"Name","type":"string","description":"Name.",OWN},
			{"name":"psn_email","label":"Email","type":"string","description":"Email.",OWN},
			{"name":"psn_cli_fk","label":"Client","type":"integer","description":"Client."}]},
		{"route":"files","table":"file_fil","fields":[
			{"name":"fil_id","label":"File ID","type":"integer","description":"File ID."},
			{"name":"fil_version","label":"Version","type":"integer","description":"Version."},
			{"name":"fil_about","label":"About","type":"string","any":true,"description":"About."},
			{"name":"fil_usr_fk","label":"Added by","type":"integer","description":"Added by."},
			{"name":"fil_at","label":"At","type":"string","description":"At."},
			{"name":"fil_title","label":"Name","type":"string","description":"Name.",OWN},
			{"name":"fil_type","label":"Type","type":"string","description":"Type."},
			{"name":"fil_size","label":"Size","type":"integer","description":"Size."},
			{"name":"fil_store","label":"Contents","type":"string","description":"Contents.","optional":true},
			{"name":"fil_key","label":"Key","type":"string","description":"Key.","optional":true,OWN},
			{"name":"fil_removed","label":"Removed","type":"boolean","description":"Removed."}]},
		{"route":"emails","table":"email_eml","fields":[
			{"name":"eml_id","label":"Email ID","type":"integer","description":"Email ID."},
			{"name":"eml_version","label":"Version","type":"integer","description":"Version."},
			{"name":"eml_about","label":"About","type":"string","any":true,"description":"About."},
			{"name":"eml_usr_fk","label":"Written by","type":"integer","description":"Written by."},
			{"name":"eml_at","label":"At","type":"string","description":"At."},
			{"name":"eml_to","label":"To","type":"string","description":"To.",OWN},
			{"name":"eml_copy","label":"Copy","type":"string","description":"Copy.","optional":true,OWN},
			{"name":"eml_subject","label":"Subject","type":"string","limit":250,"description":"Subject.",OWN},
			{"name":"eml_body","label":"Text","type":"string","limit":2000,"description":"Text.",OWN},
			{"name":"eml_files","label":"Files","type":"string","description":"Files.","optional":true},
			{"name":"eml_status","label":"Status","type":"string","enum":["queued","sending","sent","kept","failed","canceled"],"default":"queued","description":"Status."},
			{"name":"eml_detail","label":"Detail","type":"string","description":"Detail.","optional":true,OWN},
			{"name":"eml_tries","label":"Tries","type":"integer","description":"Tries."},
			{"name":"eml_next","label":"Next","type":"string","description":"Next.","optional":true}]},
		{"route":"letters","table":"letter_ltr","fields":[
			{"name":"ltr_id","label":"Letter ID","type":"integer","description":"Letter ID."},
			{"name":"ltr_version","label":"Version","type":"integer","description":"Version."},
			{"name":"ltr_name","label":"Name","type":"string","description":"Name."},
			{"name":"ltr_for","label":"For","type":"string","enum":["orders"],"default":"orders","description":"For."},
			{"name":"ltr_subject","label":"Subject","type":"string","description":"Subject."},
			{"name":"ltr_body","label":"Text","type":"string","description":"Text."}]}]`, "OWN", own)).([]any)...)
	app["Files"] = decode(`{"Resource":"files","About":"fil_about","Author":"fil_usr_fk","At":"fil_at","Title":"fil_title","Type":"fil_type","Size":"fil_size","Store":"fil_store","Key":"fil_key","Removed":"fil_removed","MaxMegabytes":1}`)
	app["Mail"] = decode(`{"Emails":{"Resource":"emails","About":"eml_about","Author":"eml_usr_fk","At":"eml_at","To":"eml_to","Copy":"eml_copy","Subject":"eml_subject","Body":"eml_body","Files":"eml_files","Status":"eml_status","Detail":"eml_detail","Tries":"eml_tries","Next":"eml_next"},
		"Templates":{"Resource":"letters","Name":"ltr_name","For":"ltr_for","Subject":"ltr_subject","Body":"ltr_body"},
		"Addresses":{"clients":"cli_email"},"People":{"Resource":"persons","Address":"psn_email","Parties":{"clients":"psn_cli_fk"}},
		"Records":{"orders":{"Party":"sor_cli_fk","Words":{"client":"sor_cli_fk","total":"sor_total"},"Then":"confirm_order","Subject":"Order {number}","Body":"Hello {first name},\n\n{title} for {client} is attached.\n\n{me}"},"persons":{}}}`)
	app["Prints"] = decode(`{"orders":{"Component":"order-print","Name":"sor_usr_fk","Paper":"Letter"}}`)
	seller := app["Policies"].(map[string]any)["seller"].(map[string]any)
	seller["Pages"], seller["Shared"], seller["Email"] = []any{"orders"}, []any{"users", "clients", "persons"}, []any{"orders"}
	if change != nil {
		change(app, &model)
	}
	for name, v := range map[string]any{"registry.json": model, "app.json": app} {
		b, e := json.Marshal(v)
		if e == nil {
			e = os.WriteFile(filepath.Join(dir, name), b, 0o600)
		}
		if e != nil {
			t.Fatal(e)
		}
	}
	for name, text := range map[string]string{
		"components/order-print.html": `<h1>Order</h1><p>{{.number}} {{sor_name}}</p><table><tr><th>What</th><th class="num">Amount</th></tr>{{range lines "order_lines" .id}}<tr><td>{{.sol_name}}</td><td class="num">{{exact "sol_net" .sol_net}}</td></tr>{{end}}</table>`,
		"pages/orders/index.html":     `<main source="orders" live>{{len .rows}}</main>`,
		"pages/orders/[id].html":      `<main source="orders" record=":id" live>{{sor_name}} {{sor_status}}</main>`,
	} {
		path := filepath.Join(dir, name)
		if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// desk sends requests as one person after the other.
type desk struct {
	t *testing.T
	a *Engine
}

func (d desk) send(token, method, path, kind string, body io.Reader, want int) (string, map[string][]string) {
	d.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, body)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept", "application/json")
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	w := httptest.NewRecorder()
	d.a.Handler().ServeHTTP(w, r)
	if w.Code != want {
		d.t.Fatalf("%s %s %s: %d, wanted %d: %.300s", token, method, path, w.Code, want, w.Body.String())
	}
	return w.Body.String(), w.Header()
}
func (d desk) get(token, path string, want int) string {
	d.t.Helper()
	s, _ := d.send(token, "GET", path, "", nil, want)
	return s
}
func (d desk) post(token, path, body string, want int) string {
	d.t.Helper()
	s, _ := d.send(token, "POST", path, "application/json", strings.NewReader(body), want)
	return s
}
func (d desk) form(token, path string, want int, pairs ...string) string {
	d.t.Helper()
	form := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		form.Add(pairs[i], pairs[i+1])
	}
	s, _ := d.send(token, "POST", path, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), want)
	return s
}
func (d desk) upload(token, about string, want int, files ...string) string {
	d.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("about", about)
	for i := 0; i < len(files); i += 2 {
		p, _ := w.CreateFormFile("file", files[i])
		io.WriteString(p, files[i+1])
	}
	w.Close()
	s, _ := d.send(token, "POST", "/api/attachments", w.FormDataContentType(), &b, want)
	return s
}
func holds(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, x := range want {
		if !strings.Contains(s, x) {
			t.Fatalf("missing %q in %.1500s", x, s)
		}
	}
}
func lacks(t *testing.T, s string, want ...string) {
	t.Helper()
	for _, x := range want {
		if strings.Contains(s, x) {
			t.Fatalf("unexpected %q in %.1500s", x, s)
		}
	}
}

// postbox is a mail server on this computer that keeps what it gets.
type postbox struct {
	sync.Mutex
	address string
	// refuse answers a command, such as "RCPT", with an error.
	refuse map[string]string
	// silent closes the connection instead of confirming an email.
	silent  bool
	letters []string
	to      []string
}

func newPostbox(t *testing.T) *postbox {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	p := &postbox{address: l.Addr().String(), refuse: map[string]string{}}
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			p.serve(c)
		}
	}()
	return p
}
func (p *postbox) serve(c net.Conn) {
	defer c.Close()
	in := bufio.NewReader(c)
	say := func(s string) { io.WriteString(c, s+"\r\n") }
	say("220 test")
	for {
		line, e := in.ReadString('\n')
		if e != nil {
			return
		}
		word := strings.ToUpper(strings.Fields(line + " x")[0])
		p.Lock()
		no, silent := p.refuse[word], p.silent
		p.Unlock()
		switch {
		case no != "":
			say(no)
		case word == "DATA":
			say("354 go on")
			var b strings.Builder
			for {
				line, e := in.ReadString('\n')
				if e != nil || line == ".\r\n" {
					break
				}
				b.WriteString(strings.TrimPrefix(line, "."))
			}
			p.Lock()
			p.letters = append(p.letters, b.String())
			p.Unlock()
			if silent {
				return
			}
			say("250 kept")
		case word == "RCPT":
			p.Lock()
			p.to = append(p.to, strings.TrimSpace(line))
			p.Unlock()
			say("250 ok")
		case word == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// Set BK_FILES_TEST_DATABASE to repeat the same steps on PostgreSQL with
// protected fields.
func startCorrespondence(t *testing.T, o Options) desk {
	t.Helper()
	if o.DatabaseURL != "" {
		o.PrivacyKey = bytes.Repeat([]byte{7}, 32)
		first := o
		first.InitDatabase = true
		first.PrivacyKey = nil
		x, e := Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		first = o
		first.Protect = true
		if x, e = Open(first); e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	o.FileDirectory = t.TempDir()
	people := o.Identities
	o.Identities = []Identity{
		{Login: "admin", User: 1, Role: "admin", Secret: "admin"}, {Login: "ada", User: 1, Role: "seller", Secret: "ada"},
		{Login: "ben", User: 2, Role: "seller", Secret: "ben"}, {Login: "sam", User: 2, Role: "seller", Secret: "sam", Purposes: []string{"sales"}},
		{Login: "books", User: 1, Role: "books", Secret: "books"}}
	if people != nil {
		o.Identities = people
	}
	a, e := Open(o)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(a.Close)
	d := desk{t, a}
	for _, x := range []string{`{"cli_name":"Acme, Inc.","cli_email":"office@acme.example"}`, `{"cli_name":"Bolt"}`} {
		d.post("admin", "/api/clients", x, 200)
	}
	d.post("admin", "/api/persons", `{"psn_name":"Zoë Quill","psn_email":"zoe@acme.example","psn_cli_fk":1}`, 200)
	d.post("admin", "/api/persons", `{"psn_name":"Max Bolt","psn_email":"max@bolt.example","psn_cli_fk":2}`, 200)
	// Order 1 is of the fixture, 2 of person 2 for Acme, 3 of person 2 for Bolt.
	for _, client := range []string{"1", "2"} {
		d.post("admin", "/api/orders", `{"sor_name":"Desks `+client+`","sor_date":"2026-01-09","sor_usr_fk":2,"sor_cli_fk":`+client+`,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":70}]}`, 200)
	}
	return d
}

const smallPicture = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

func TestFiles(t *testing.T) {
	o := Options{Dir: corresponding(t, nil), DatabaseURL: os.Getenv("BK_FILES_TEST_DATABASE")}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	d := startCorrespondence(t, o)

	// The type is what the contents are. The name loses what could mislead.
	out := d.upload("ben", "SOR-2", 200, "../../plan\u202egnp.png", smallPicture, "page.html", "<script>alert(1)</script>", "Zürich \"offer\".csv", "a,b\n1,2")
	holds(t, out, `"name":"plangnp.png"`, `"shown":"image"`, `"name":"page.html"`, `"shown":""`, `"name":"Zürich offer.csv"`, `"shown":"text"`)
	body, head := d.send("ben", "GET", "/attachment/1?view=1", "", nil, 200)
	if body != smallPicture || head["Content-Type"][0] != "image/png" || !strings.HasPrefix(head["Content-Disposition"][0], "inline") {
		t.Fatal(head)
	}
	body, head = d.send("ben", "GET", "/attachment/2?view=1", "", nil, 200)
	if !strings.HasPrefix(body, "<script>") || head["Content-Type"][0] != "application/octet-stream" || !strings.HasPrefix(head["Content-Disposition"][0], "attachment") || head["X-Content-Type-Options"][0] != "nosniff" {
		t.Fatal(head)
	}
	_, head = d.send("ben", "GET", "/attachment/3", "", nil, 200)
	holds(t, head["Content-Disposition"][0], `filename="Z_rich offer.csv"`, "filename*=UTF-8''Z%C3%BCrich%20offer.csv")

	// A file is as private as its record, and the table is nobody's to list.
	d.get("ada", "/attachment/1", 404)
	d.get("books", "/attachment/1", 404)
	d.get("ada", "/api/attachments?about=orders/2", 404)
	d.upload("ada", "orders/2", 404, "a.txt", "a")
	d.upload("ben", "files/1", 404, "a.txt", "a")
	d.upload("ben", "orders/99", 404, "a.txt", "a")
	d.get("ben", "/api/files", 404)
	d.post("admin", "/api/files", `{"fil_about":"orders/2"}`, 422)
	d.upload("ben", "orders/2", 422, "empty.txt", "")
	holds(t, d.upload("ben", "orders/2", 422, "big.bin", strings.Repeat("x", 1<<20+1)), "larger than 1 MB")
	d.upload("ben", "orders/2", 422)

	// What lies on the disk is sealed.
	dir := d.a.fileDir()
	stored, _ := filepath.Glob(filepath.Join(dir, "??", "*"))
	if len(stored) != 3 {
		t.Fatal(stored)
	}
	for _, path := range stored {
		raw, _ := os.ReadFile(path)
		if bytes.Contains(raw, []byte("script")) || bytes.Contains(raw, []byte("PNG")) {
			t.Fatal("contents are readable")
		}
	}

	// Only who added a file removes it, and then the contents are gone.
	d.upload("admin", "orders/2", 200, "mine.txt", "of the office")
	d.form("ben", "/api/attachments", 403, "do", "remove", "id", "4")
	d.form("ada", "/api/attachments", 404, "do", "remove", "id", "1")
	d.form("ben", "/api/attachments", 200, "do", "remove", "id", "1")
	d.get("ben", "/attachment/1", 404)
	d.form("ben", "/api/attachments", 404, "do", "remove", "id", "1")
	lacks(t, d.get("ben", "/api/attachments?about=orders/2", 200), "plangnp")
	if stored, _ = filepath.Glob(filepath.Join(dir, "??", "*")); len(stored) != 3 {
		t.Fatal(stored)
	}

	// The check finds what is missing, damaged and left over.
	x := d.a.state.find("files", 2)
	k := d.a.filing()
	path, _ := d.a.blobPath(argString(x, k.store))
	os.WriteFile(path, []byte("changed"), 0o600)
	d.get("ben", "/attachment/2", 410)
	path, _ = d.a.blobPath(argString(d.a.state.find("files", 3), k.store))
	os.Remove(path)
	left, _ := d.a.blobPath(strings.Repeat("ab", 16))
	os.MkdirAll(filepath.Dir(left), 0o700)
	os.WriteFile(left, []byte("x"), 0o600)
	report, e := d.a.FileCheck(true)
	if e != nil || fmt.Sprint(report["files"], report["damaged"], report["missing"], report["unused"], report["removed"]) != "3 [2] [3] 1 0" {
		t.Fatal(report, e)
	}
	os.Chtimes(left, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
	if report, e = d.a.FileCheck(true); e != nil || report["removed"] != 1 {
		t.Fatal(report, e)
	}
}

// Several records get an email each, and what cannot go out says why.
func TestMailEach(t *testing.T) {
	box := newPostbox(t)
	o := Options{Dir: corresponding(t, nil), File: filepath.Join(t.TempDir(), "state.json"), Mailer: &Mailer{Server: box.address, Security: "none", From: "desk@shop.example"}}
	d := startCorrespondence(t, o)
	d.a.stopMail()
	<-d.a.mailDone
	d.a.stopMail = nil
	sam := func() *Engine { return d.a.as(Identity{User: 2, Role: "seller", Purposes: []string{"sales"}}) }
	l := sam().letters("orders", []int{2, 3, 2, 99}, 0)
	items := l["items"].([]Row)
	if len(items) != 2 || l["count"] != 2 || l["then"] == nil || items[1]["to"] != `"Max Bolt" <max@bolt.example>` {
		t.Fatal(l)
	}
	// Ben may not see who works for the client of order 3.
	d.form("books", "/api/emails", 403, "do", "each", "about", "orders", "rows", "2")
	d.form("sam", "/api/emails", 422, "do", "each", "about", "orders")
	holds(t, d.form("ben", "/api/emails", 422, "do", "each", "about", "orders", "rows", "3"), "There is no email address")
	var out Row
	if e := json.Unmarshal([]byte(d.form("ben", "/api/emails", 200, "do", "each", "about", "orders", "rows", "2,3")), &out); e != nil {
		t.Fatal(e)
	}
	if len(out["done"].([]any)) != 1 || len(out["failed"].([]any)) != 1 || d.a.state.find("orders", 2)["status"] != "Confirmed" || d.a.state.find("orders", 3)["status"] != "Draft" {
		t.Fatal(out)
	}
	link, _ := url.Parse(argString(out, "href"))
	if link.Query().Get("rows") != "3" {
		t.Fatal(link)
	}
	d.form("sam", "/api/emails", 200, "do", "each", "about", "orders", "rows", "3")
	last := len(d.a.state.all("emails"))
	list := fmt.Sprintf("%s,%d", link.Query().Get("sent"), last)
	if x := sam().sentMails(list); x["count"] != 2 {
		t.Fatal(x)
	}
	if x := d.a.as(Identity{User: 1, Role: "seller"}).sentMails(list); len(x["items"].([]Row)) != 0 {
		t.Fatal(x)
	}
	holds(t, d.form("sam", "/api/emails", 200, "do", "cancel", "id", list), `"count":2`)
	d.form("sam", "/api/emails", 422, "do", "cancel", "id", list)
	if len(box.letters) != 0 {
		t.Fatal("an email left early")
	}
}

// Set BK_MAIL_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestMail(t *testing.T) {
	box := newPostbox(t)
	o := Options{Dir: corresponding(t, nil), DatabaseURL: os.Getenv("BK_MAIL_TEST_DATABASE"), Mailer: &Mailer{Server: box.address, Security: "none", From: "desk@shop.example", ReplyTo: "answers@shop.example"}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	d := startCorrespondence(t, o)
	d.a.stopMail()
	<-d.a.mailDone
	later := time.Now()
	next := func(want string, id int) Row {
		t.Helper()
		later = later.Add(12 * time.Hour)
		if sent, e := d.a.mailNext(context.Background(), later); !sent || e != nil {
			t.Fatal(sent, e)
		}
		x := d.a.state.find("emails", id)
		if x["status"] != want {
			t.Fatal(x)
		}
		return x
	}

	// The page starts with the text, and only shows addresses a role may see.
	x := d.a.as(Identity{User: 2, Role: "seller", Purposes: []string{"sales"}}).compose("orders", 2, 0)
	if x["to"] != `"Acme, Inc." <office@acme.example>` || x["body"] != "Hello,\n\nDesks 1 for Acme, Inc. is attached.\n\nBen" || len(x["people"].([]Row)) != 2 || x["then"] == nil || x["document"].(Row)["name"] != "SOR-2 Ben.pdf" {
		t.Fatal(x)
	}
	if x = d.a.as(Identity{User: 2, Role: "seller", Purposes: []string{"sales"}}).compose("orders", 3, 0); x["to"] != `"Max Bolt" <max@bolt.example>` || !strings.HasPrefix(argString(x, "body"), "Hello Max,") {
		t.Fatal(x)
	}
	if x = d.a.as(Identity{User: 2, Role: "seller"}).compose("orders", 3, 0); x["to"] != "" || len(x["people"].([]Row)) != 0 {
		t.Fatal(x)
	}
	if d.a.as(Identity{User: 1, Role: "seller"}).compose("orders", 2, 0) != nil || d.a.as(Identity{User: 2, Role: "seller"}).compose("persons", 1, 0) != nil {
		t.Fatal("a role writes about what it may not")
	}

	// Everything that could stop an email does so before the order changes.
	for _, bad := range [][]string{{"to", "nobody"}, {"to", ""}, {"to", "a@b.example\r\nBcc: c@d.example"}, {"subject", ""}, {"body", "Dear {first name}"}, {"files", "99"}, {"to", strings.Repeat("a@b.example,", 21)}} {
		form := map[string]string{"about": "SOR-2", "to": "office@acme.example", "subject": "Order", "body": "Hello", "then": "confirm_order", "document": "yes"}
		form[bad[0]] = bad[1]
		var pairs []string
		for k, v := range form {
			pairs = append(pairs, k, v)
		}
		if bad[0] == "to" && strings.Contains(bad[1], "Bcc") {
			holds(t, d.form("sam", "/api/emails", 422, pairs...), "not an email address")
			continue
		}
		d.form("sam", "/api/emails", 422, pairs...)
	}
	if d.a.state.find("orders", 2)["status"] != "Draft" || len(d.a.state.all("emails")) != 0 {
		t.Fatal("a refused email left something behind")
	}
	d.form("ada", "/api/emails", 404, "about", "orders/2", "to", "a@b.example", "subject", "x", "body", "x")
	d.form("ada", "/api/emails", 404, "about", "persons/9", "to", "a@b.example", "subject", "x", "body", "x")
	d.form("sam", "/api/emails", 403, "about", "persons/1", "to", "a@b.example", "subject", "x", "body", "x")

	// An email with the document and a file, in letters of other languages.
	d.upload("sam", "orders/2", 200, "Maße.txt", ".first line\nsecond")
	subject := "Größe " + strings.Repeat("ü", 120)
	holds(t, d.form("sam", "/api/emails", 200, "about", "orders/2", "to", `"Acme, Inc." <office@acme.example>; zoe@acme.example`, "copy", "boss@shop.example", "subject", subject, "body", "Grüße\n.\nBen", "document", "yes", "files", "1", "then", "confirm_order"), `"status":"queued"`, `"href":"/orders/2"`)
	if d.a.state.find("orders", 2)["status"] == "Draft" {
		t.Fatal("the action did not run")
	}
	if sent, _ := d.a.mailNext(context.Background(), time.Now()); sent {
		t.Fatal("an email left before it could be taken back")
	}
	next("sent", 1)
	if len(box.letters) != 1 || len(box.to) != 3 {
		t.Fatal(box.letters, box.to)
	}
	for line := range strings.SplitSeq(box.letters[0], "\r\n") {
		if len(line) > 998 {
			t.Fatal("a line is too long")
		}
	}
	msg, e := mail.ReadMessage(strings.NewReader(box.letters[0]))
	if e != nil {
		t.Fatal(e)
	}
	if got, e := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject")); got != subject || e != nil {
		t.Fatal(got, e)
	}
	if to, e := msg.Header.AddressList("To"); e != nil || len(to) != 2 || to[0].Name != "Acme, Inc." || msg.Header.Get("Reply-To") != "answers@shop.example" || msg.Header.Get("Bcc") != "" {
		t.Fatal(to, e)
	}
	_, kind, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	parts := multipart.NewReader(msg.Body, kind["boundary"])
	var names, texts []string
	for {
		p, e := parts.NextPart()
		if e != nil {
			break
		}
		raw, _ := io.ReadAll(p)
		if p.Header.Get("Content-Transfer-Encoding") == "base64" {
			raw, _ = base64.StdEncoding.DecodeString(strings.ReplaceAll(string(raw), "\r\n", ""))
		}
		names, texts = append(names, p.FileName()), append(texts, string(raw))
	}
	if !slices.Equal(names, []string{"", "SOR-2 Ben.pdf", "Maße.txt"}) || texts[0] != "Grüße\r\n.\r\nBen\r\n" || !strings.HasPrefix(texts[1], "%PDF-") || texts[2] != ".first line\nsecond" {
		t.Fatalf("%q %q", names, texts)
	}

	// The email and its document belong to the order. A colleague without the
	// purpose reads whom it went to only by company.
	holds(t, d.get("sam", "/api/emails?about=orders/2", 200), "zoe@acme.example", `"name":"SOR-2 Ben.pdf"`)
	d.get("sam", "/attachment/2", 200)
	d.get("ada", "/attachment/2", 404)
	d.get("ada", "/api/emails/1", 404)
	d.get("ada", "/api/emails?about=orders/2", 404)
	d.form("sam", "/api/attachments", 403, "do", "remove", "id", "2")
	m := d.a.mailing()
	if got := m.discreet(`office@acme.example, zoe@acme.example`); got != "office@acme.example, someone at acme.example" {
		t.Fatal(got)
	}
	d.get("ben", "/api/emails", 404)
	d.post("admin", "/api/emails/1", `{}`, 405)

	write := func(id string) {
		d.form("sam", "/api/emails", 200, "about", "orders/3", "to", "max@bolt.example", "subject", "Note "+id, "body", "Hello Max")
	}
	// Taken back in time, nothing leaves.
	write("2")
	d.form("ada", "/api/emails", 404, "do", "cancel", "id", "2")
	d.form("sam", "/api/emails", 200, "do", "cancel", "id", "2")
	if sent, _ := d.a.mailNext(context.Background(), later.Add(time.Hour)); sent || len(box.letters) != 1 {
		t.Fatal("a canceled email left")
	}
	d.form("sam", "/api/emails", 422, "do", "cancel", "id", "1")
	d.form("sam", "/api/emails", 409, "do", "retry", "id", "1")

	// A busy server gets it again later, and a refusal goes to the inbox.
	write("3")
	box.Lock()
	box.refuse["RCPT"] = "451 try later"
	box.Unlock()
	if y := next("queued", 3); y["tries"] != 1.0 || !strings.Contains(argString(y, "detail"), "451 try later") {
		t.Fatal(y)
	}
	box.Lock()
	box.refuse["RCPT"] = "550 nobody here"
	box.Unlock()
	next("failed", 3)
	if y := d.a.as(Identity{User: 2, Role: "seller"}).undelivered(); len(y) != 1 || y[0]["href"] != "/orders/3#emails" {
		t.Fatal(y)
	}
	if len(d.a.as(Identity{User: 1, Role: "seller"}).undelivered()) != 0 {
		t.Fatal("somebody else sees it")
	}
	box.Lock()
	delete(box.refuse, "RCPT")
	box.Unlock()
	d.form("sam", "/api/emails", 200, "do", "retry", "id", "3")
	next("sent", 3)

	// When nobody knows whether it arrived, a person decides.
	write("4")
	box.Lock()
	box.silent = true
	box.Unlock()
	if y := next("failed", 4); !strings.Contains(argString(y, "detail"), "may have arrived") {
		t.Fatal(y)
	}
	box.Lock()
	box.silent = false
	box.Unlock()
	write("5")
	if l, e := d.a.claimMail(later.Add(time.Hour)); l == nil || e != nil {
		t.Fatal(l, e)
	}
	// The server stopped here. The next one finds the mark.
	count := len(box.letters)
	if y := next("failed", 5); !strings.Contains(argString(y, "detail"), "interrupted") || len(box.letters) != count {
		t.Fatal(y)
	}

	// Without a mail server nothing leaves, and the email can go by hand.
	d.a.opt.Mailer = nil
	write("6")
	next("kept", 6)
	raw, head := d.send("sam", "GET", "/api/emails/6", "", nil, 200)
	holds(t, raw, "X-Unsent: 1", "Subject: Note 6")
	holds(t, head["Content-Disposition"][0], "Note 6.eml")
	d.form("sam", "/api/emails", 422, "do", "retry", "id", "6")

	// Erasing a person takes the emails to them and what was attached. What
	// went to the company about the same order goes too if it names them.
	stored := func() int {
		p, _ := filepath.Glob(filepath.Join(d.a.fileDir(), "??", "*"))
		return len(p)
	}
	before := stored()
	s := d.a.state.clone()
	d.a.forget(&s, "persons", 1)
	if e := d.a.commit(s); e != nil {
		t.Fatal(e)
	}
	y := d.a.state.find("emails", 1)
	if y["to"] != erasedMail || y["body"] != erasedMail || y["copy"] != nil || stored() != before-1 {
		t.Fatal(y, before, stored())
	}
	d.get("sam", "/attachment/2", 404)
	d.get("sam", "/attachment/1", 200)
	d.get("sam", "/api/emails/1", 404)
	d.form("sam", "/api/emails", 409, "do", "retry", "id", "1")
	if d.a.state.find("emails", 6)["to"] == erasedMail {
		t.Fatal("the email to somebody else is gone")
	}
}

func TestMailSettings(t *testing.T) {
	for _, bad := range []Mailer{{From: "a@b.example"}, {Server: "smtp.example.com", From: "a@b.example"}, {Server: "smtp.example.com:25", Security: "none", From: "a@b.example"}, {Server: "smtp.example.com:587"}, {Folder: "out", From: "a@b.example"}, {Server: "smtp.example.com:587", From: "a@b.example", ReplyTo: "x"}} {
		if bad.check() == nil {
			t.Fatal(bad)
		}
	}
	// A server that cannot be trusted with the password gets nothing.
	box := newPostbox(t)
	m := &Mailer{Server: box.address, From: "a@b.example", User: "u", Password: "p"}
	if e := m.check(); e != nil {
		t.Fatal(e)
	}
	if e := m.send(context.Background(), &letter{from: []string{"a@b.example"}, to: []string{"c@d.example"}, raw: []byte("x")}); e == nil || !strings.Contains(e.Error(), "no secure connection") || len(box.letters) != 0 {
		t.Fatal(e)
	}
	for name, change := range map[string]func(app map[string]any, model *[]any){
		"unknown word": func(app map[string]any, _ *[]any) {
			app["Mail"].(map[string]any)["Records"].(map[string]any)["orders"].(map[string]any)["Body"] = "{nonsense}"
		},
		"cannot write emails": func(app map[string]any, _ *[]any) {
			app["Policies"].(map[string]any)["books"].(map[string]any)["Email"] = []any{"orders"}
		},
		"through their records": func(app map[string]any, _ *[]any) {
			p := app["Policies"].(map[string]any)["books"].(map[string]any)
			p["Shared"] = append(p["Shared"].([]any), "files")
		},
		"megabytes": func(app map[string]any, _ *[]any) { app["Files"].(map[string]any)["MaxMegabytes"] = 500 },
	} {
		a, e := Open(Options{Dir: corresponding(t, change), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), name) {
			t.Fatal(name, e)
		}
	}
}

func TestPDF(t *testing.T) {
	src := `<header data-columns="1 1" data-rule><div><strong>Shop</strong><p>1 Road<br>Town</p></div><div data-align="right"><h1>Invoice</h1></div></header>
<p data-mark>Draft</p><p data-paper="no">Only on the screen</p><table><thead><tr><th>What</th><th class="num">Amount</th></tr></thead><tbody>` + strings.Repeat(`<tr><td>Long table (row) \ Größe</td><td class="num">€1,000.00</td></tr>`, 90) + `</tbody></table><dl data-sums><div data-total><dt>Total</dt><dd>€90,000.00</dd></div></dl>`
	raw, e := makePDF("Invoice – 1", "A4", []byte(src), pdfLook{})
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.HasPrefix(raw, []byte("%PDF-1.4")) || !bytes.HasSuffix(bytes.TrimSpace(raw), []byte("%%EOF")) || strings.Contains(pageText(t, raw), "Only on") || !strings.Contains(pageText(t, raw), "Draft") || bytes.Count(raw, []byte("/Type/Page/")) < 2 {
		t.Fatalf("%.300s", raw)
	}
	// Each entry of the table of contents has to point at its object.
	at := 0
	fmt.Sscanf(string(raw[bytes.LastIndex(raw, []byte("startxref"))+10:]), "%d", &at)
	lines := strings.Split(string(raw[at:]), "\n")
	for i, line := range lines[3:] {
		var offset, generation int
		if n, _ := fmt.Sscanf(line, "%d %d n", &offset, &generation); n < 2 {
			break
		}
		if !strings.HasPrefix(string(raw[offset:]), fmt.Sprintf("%d 0 obj", i+1)) {
			t.Fatalf("object %d is not at %d", i+1, offset)
		}
	}
	if _, e = makePDF("x", "A4", []byte("<p>Привет</p>"), pdfLook{}); e == nil {
		t.Fatal("letters the font does not have went through")
	}
}

// A restricted field can open up to the people who work with it, and only so.
func TestOpenField(t *testing.T) {
	field := func(private bool, class, purpose string) func(map[string]any, *[]any) {
		return func(_ map[string]any, model *[]any) {
			for _, r := range *model {
				for _, f := range r.(map[string]any)["fields"].([]any) {
					if f := f.(map[string]any); f["name"] == "psn_name" {
						f["private"], f["privacy"] = private, map[string]any{"class": class, "subject": "contact", "purpose": purpose}
					}
				}
			}
		}
	}
	load := func(change func(map[string]any, *[]any)) *Engine {
		a, e := Open(Options{Dir: corresponding(t, change), CheckOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(a.Close)
		return a
	}
	closed, opened, other := load(field(true, "restricted", "sales")), load(field(false, "personal", "sales")), load(field(false, "personal", "support"))
	if _, e := closed.plan(opened.snapshotModel(), true); e != nil {
		t.Fatal(e)
	}
	for _, x := range []struct {
		from, to *Engine
		extend   bool
	}{{closed, opened, false}, {closed, other, true}, {opened, closed, true}} {
		if _, e := x.from.plan(x.to.snapshotModel(), x.extend); e == nil {
			t.Fatal("a change of who sees a field went through")
		}
	}
}

// A paper about a stretch of time is about the chosen one, in the file and in
// the text of the email that brings it.
func TestPrintsOfAPeriod(t *testing.T) {
	dir := corresponding(t, func(app map[string]any, _ *[]any) {
		app["Prints"].(map[string]any)["orders"].(map[string]any)["Period"] = "month"
		orders := app["Mail"].(map[string]any)["Records"].(map[string]any)["orders"].(map[string]any)
		orders["Subject"], orders["Body"] = "Orders of {period}", "See {period}."
		delete(orders, "Then")
	})
	os.WriteFile(filepath.Join(dir, "components", "order-print.html"), []byte(`<h1>About {{periodName (query "period")}}</h1>`), 0o600)
	box := newPostbox(t)
	d := startCorrespondence(t, Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), Mailer: &Mailer{Server: box.address, Security: "none", From: "desk@shop.example"}})
	d.a.stopMail()
	<-d.a.mailDone
	d.a.stopMail = nil
	now, _ := d.a.periods("month", 1)
	name := d.a.periodName(now[0])
	holds(t, d.get("sam", "/print/orders/2", 200), "About "+name, name+"</title>", `<option value="?`, "<optgroup label=\"Quarters\">")
	page := d.get("sam", "/print/orders?period=2020-03", 200)
	if strings.Count(page, "About March 2020") != strings.Count(page, "<article") || !strings.Contains(page, `<option value="?period=2020-03" selected>March 2020`) {
		t.Fatal(page)
	}
	d.get("sam", "/print/orders/2?period=2020-13", 422)
	sam := d.a.as(Identity{User: 2, Role: "seller", Purposes: []string{"sales"}})
	l := sam.composeOver("orders", 2, 0, "2020-03")
	if l["subject"] != "Orders of March 2020" || l["body"] != "See March 2020." || l["period"] != "2020-03" {
		t.Fatal(l)
	}
	holds(t, fmt.Sprint(l["document"]), "period=2020-03", "March 2020.pdf")
	if l = sam.compose("orders", 2, 0); l["period"] != now[0] {
		t.Fatal(l)
	}
	d.form("sam", "/api/emails", 422, "do", "each", "about", "orders", "rows", "2,3", "period", "March")
	d.form("sam", "/api/emails", 422, "about", "orders/2", "to", "max@bolt.example", "subject", "A", "body", "B", "document", "yes", "period", "March")
	var out Row
	json.Unmarshal([]byte(d.form("sam", "/api/emails", 200, "do", "each", "about", "orders", "rows", "2,3", "period", "2020-03")), &out)
	holds(t, argString(out, "href"), "period=2020-03")
	for _, x := range d.a.state.all("emails") {
		if x["subject"] != "Orders of March 2020" {
			t.Fatal(x)
		}
	}
	files := d.a.state.all("files")
	if len(out["done"].([]any)) != 2 || len(files) < 2 {
		t.Fatal(out, files)
	}
	for _, x := range files[len(files)-2:] {
		holds(t, argString(x, "title"), "March 2020.pdf")
	}
	// Only a print with a period has that word, and no field may take its place.
	for _, change := range []func(map[string]any){
		func(app map[string]any) { delete(app["Prints"].(map[string]any)["orders"].(map[string]any), "Period") },
		func(app map[string]any) { app["Prints"].(map[string]any)["orders"].(map[string]any)["Period"] = "week" },
	} {
		raw, _ := os.ReadFile(filepath.Join(dir, "app.json"))
		var app map[string]any
		json.Unmarshal(raw, &app)
		change(app)
		other := t.TempDir()
		os.CopyFS(other, os.DirFS(dir))
		raw, _ = json.Marshal(app)
		os.WriteFile(filepath.Join(other, "app.json"), raw, 0o600)
		if x, e := Open(Options{Dir: other, File: filepath.Join(t.TempDir(), "state.json")}); e == nil {
			x.Close()
			t.Fatal("a wrong period was accepted")
		}
	}
}
