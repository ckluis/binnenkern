package binnenkern_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// withFiles adds files that go with a message, and pins.
func withFiles() []string {
	const private = `,"privacy":{"class":"personal","subject":"employee","purpose":"operations"}`
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, name, kind, more)
	}
	files := `{"route":"files","table":"file_fil","fields":[` + strings.Join([]string{field("fil_id", "integer", ""), field("fil_version", "integer", ""), field("fil_about", "string", `,"any":true`), field("fil_usr_fk", "integer", ""), field("fil_at", "string", ""), field("fil_title", "string", private), field("fil_type", "string", ""), field("fil_size", "integer", ""), field("fil_store", "string", `,"optional":true`), field("fil_key", "string", `,"optional":true`+private), field("fil_removed", "boolean", ""), field("fil_msg_fk", "integer", `,"optional":true`)}, ",") + `]},`
	return []string{`{"route":"mentions"`, files + `{"route":"mentions"`,
		`{"name":"msg_removed"`, `{"name":"msg_pinned","label":"pinned","type":"string","description":"A field.","any":true,"optional":true},{"name":"msg_removed"`,
		`"Under":"msg_msg_under_fk"}`, `"Under":"msg_msg_under_fk","Pinned":"msg_pinned"}`,
		`"Discussions":{`, `"Files":{"Resource":"files","About":"fil_about","Author":"fil_usr_fk","At":"fil_at","Title":"fil_title","Type":"fil_type","Size":"fil_size","Store":"fil_store","Key":"fil_key","Removed":"fil_removed","Message":"fil_msg_fk","MaxMegabytes":1},"Discussions":{`}
}

// send posts a message with files.
func (a chat) send(who string, want int, about, text string, files ...string) string {
	a.t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("about", about)
	w.WriteField("text", text)
	for i := 0; i < len(files); i += 2 {
		p, _ := w.CreateFormFile("file", files[i])
		io.WriteString(p, files[i+1])
	}
	w.Close()
	r := httptest.NewRequest("POST", "http://localhost/api/discussions", &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Accept", "application/json")
	out := httptest.NewRecorder()
	a.h.ServeHTTP(out, r)
	if out.Code != want {
		a.t.Fatalf("%s sends %v about %s: %d %s", who, files, about, out.Code, out.Body)
	}
	return out.Body.String()
}

type toldFiles struct {
	Items []struct {
		ID     int
		Text   string
		Pinned bool
		Files  []struct{ Name, Href string }
	}
}

func (a chat) told(who, about string) (x toldFiles) {
	a.t.Helper()
	if e := json.Unmarshal([]byte(a.page(who, "/api/discussions?about="+about)), &x); e != nil {
		a.t.Fatal(e)
	}
	return x
}

// What goes with a message can be opened by whoever reads the message, and
// goes away with it.
func TestFilesWithAMessage(t *testing.T) {
	a := chatting(t, bk.Options{FileDirectory: t.TempDir()}, withFiles()...)
	a.send("ada", 200, "deals/1", "The plan", "plan.txt", "Secret plan")
	a.send("ada", 200, "deals/1", "", "one.txt", "1", "two.txt", "2")
	x := a.told("bo", "deals/1")
	if len(x.Items) != 2 || x.Items[0].Text != "The plan" || len(x.Items[0].Files) != 1 || x.Items[1].Text != "" || len(x.Items[1].Files) != 2 {
		t.Fatalf("%+v", x)
	}
	plan := x.Items[0].Files[0].Href
	has(t, a.page("bo", plan), "Secret plan")
	has(t, a.page("bo", "/api/attachments?about=deals/1"), "plan.txt", "two.txt")
	has(t, a.page("bo", "/api/inbox"), "one.txt, two.txt")
	a.as("cy").do("GET", plan, "", 404)
	a.say("ada", 200, "do", "remove", "id", fmt.Sprint(x.Items[0].ID))
	a.as("bo").do("GET", plan, "", 404)

	// Nobody else opens what two people send each other, administrators included.
	a.say("ada", 200, "to", "2", "text", "Hello")
	a.send("ada", 200, "channels/1", "For you", "note.txt", "Between us")
	href := a.told("bo", "channels/1").Items[1].Files[0].Href
	has(t, a.page("bo", href), "Between us")
	for _, who := range []string{"root", "cy"} {
		a.as(who).do("GET", href, "", 404)
		a.as(who).do("GET", "/api/attachments?about=channels/1", "", 404)
		a.send(who, 404, "channels/1", "", "x.txt", "x")
	}

	// Too much, too many and nothing at all.
	a.send("ada", 413, "deals/1", "", "big.txt", strings.Repeat("x", 2<<20))
	many := []string{}
	for i := range 11 {
		many = append(many, fmt.Sprintf("%d.txt", i), "x")
	}
	has(t, a.send("ada", 422, "deals/1", "", many...), "up to 10 files")
	has(t, a.send("ada", 422, "deals/1", "", "empty.txt", ""), "is empty")
	a.send("ada", 422, "deals/1", "")
	if n := len(a.told("bo", "deals/1").Items); n != 2 {
		t.Error(n, "messages after refusals")
	}
}

func TestPinnedMessages(t *testing.T) {
	a := chatting(t, bk.Options{FileDirectory: t.TempDir()}, withFiles()...)
	a.token = "ada"
	a.do("POST", "/api/channels", `{"chn_name":"Boats"}`, 200)
	a.say("ada", 200, "about", "channels/1", "text", "Rules")
	id := fmt.Sprint(a.told("ada", "channels/1").Items[0].ID)
	pinned := func(want bool) {
		t.Helper()
		if x := a.told("ada", "channels/1").Items[0]; x.Pinned != want {
			t.Fatalf("%+v", x)
		}
	}
	a.say("bo", 403, "do", "pin", "id", id) // reads it, and is not in it
	a.say("di", 404, "do", "pin", "id", id)
	a.say("ada", 200, "do", "pin", "id", id)
	a.say("ada", 200, "do", "pin", "id", id)
	pinned(true)
	a.say("bo", 200, "do", "join", "about", "channels/1")
	a.say("bo", 200, "do", "unpin", "id", id)
	pinned(false)
	a.say("bo", 200, "do", "pin", "id", id)
	a.say("ada", 200, "do", "remove", "id", id)
	pinned(false)
	a.say("ada", 403, "do", "pin", "id", id)

	// So many that nobody reads them are no longer what matters.
	for i := range 51 {
		a.say("ada", 200, "about", "channels/1", "text", fmt.Sprint("Rule ", i))
		n := a.told("ada", "channels/1").Items
		last := fmt.Sprint(n[len(n)-1].ID)
		if i < 50 {
			a.say("ada", 200, "do", "pin", "id", last)
			id = last
			continue
		}
		a.say("ada", 422, "do", "pin", "id", last)
		a.say("ada", 200, "do", "pin", "id", id) // This one is there already.
		a.say("ada", 200, "do", "unpin", "id", id)
		a.say("ada", 200, "do", "pin", "id", last)
	}
}

func TestFilesWithAMessageDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"Message":"fil_msg_fk"`, `"Message":"fil_usr_fk"`, `invalid field "fil_usr_fk" for files`},
		{`"Pinned":"msg_pinned"`, `"Pinned":"msg_edited"`, `invalid field "msg_edited" for discussions`},
	} {
		if _, e := bk.Open(bk.Options{Dir: chatFiles(t, append(withFiles(), x[0], x[1])...)}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Fatal(x[1], e)
		}
	}
}
