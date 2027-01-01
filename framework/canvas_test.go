package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// boards adds canvases to the application with documents. Makers draw on them,
// helpers see those that are open.
func boards(change ...string) []string {
	const field = `{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`
	table := func(route, table, prefix string, fields ...[3]string) string {
		out := []string{fmt.Sprintf(field, prefix+"_id", "id", "integer", ""), fmt.Sprintf(field, prefix+"_version", "version", "integer", "")}
		for _, x := range fields {
			out = append(out, fmt.Sprintf(field, prefix+"_"+x[0], strings.ReplaceAll(x[0], "_", " "), x[1], x[2]))
		}
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(out, ","))
	}
	const optional, private = `,"optional":true`, `,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`
	list := append(papers(),
		`{"route":"blocks"`, table("boards", "board_brd", "brd", [3]string{"name", "string", ""}, [3]string{"open", "boolean", `,"default":true`}, [3]string{"changed", "string", optional}, [3]string{"usr_fk", "integer", optional}, [3]string{"brd_from_fk", "integer", optional}, [3]string{"about", "string", `,"any":true,"optional":true`})+","+
			table("pieces", "piece_pie", "pie", [3]string{"about", "string", `,"any":true`}, [3]string{"key", "string", ""}, [3]string{"kind", "string", `,"enum":["note","text","box","oval","frame","line","record","diamond","pen"]`}, [3]string{"text", "string", private + optional}, [3]string{"x", "integer", ""}, [3]string{"y", "integer", ""}, [3]string{"w", "integer", ""}, [3]string{"h", "integer", ""}, [3]string{"color", "string", `,"enum":["yellow","blue"]`}, [3]string{"record", "string", `,"any":true,"optional":true`}, [3]string{"from", "string", optional}, [3]string{"to", "string", optional}, [3]string{"place", "number", ""}, [3]string{"usr_fk", "integer", ""}, [3]string{"at", "string", ""}, [3]string{"look", "string", optional}, [3]string{"path", "string", private + optional})+`,{"route":"blocks"`,
		`"Tied":{"papers":"ppr_about"}`, `"Tied":{"papers":"ppr_about","boards":"brd_about"}`,
		`"Views":{"papers"`, `"Views":{"boards":{"open":[{"Field":"brd_open","Op":"eq","Values":["true"]}]},"papers"`,
		`"Writing":{"On"`, `"Canvas":{"On":{"boards":{"At":"brd_changed","By":"brd_usr_fk","Copy":"brd_brd_from_fk"}},"Pieces":{"Resource":"pieces","About":"pie_about","Key":"pie_key","Kind":"pie_kind","Text":"pie_text","X":"pie_x","Y":"pie_y","Width":"pie_w","Height":"pie_h","Color":"pie_color","Record":"pie_record","From":"pie_from","To":"pie_to","Place":"pie_place","Author":"pie_usr_fk","At":"pie_at","Look":"pie_look","Path":"pie_path"}},"Writing":{"On"`,
		`{"maker":{"Shared":["papers",`, `{"maker":{"Shared":["boards","papers",`,
		`"Create":["papers",`, `"Create":["boards","papers",`, `"Edit":["papers",`, `"Edit":["boards","papers",`,
		`"helper":{"Only":{"papers":"open"},"Shared":["papers",`, `"helper":{"Only":{"boards":"open","papers":"open"},"Shared":["boards","papers",`,
	)
	return append(list, change...)
}

type board struct {
	chat
	about string
}

func (b board) draw(who string, want int, steps ...m) string {
	b.t.Helper()
	raw, _ := json.Marshal(m{"about": b.about, "steps": steps})
	r := httptest.NewRequest("POST", "http://localhost/api/canvas", strings.NewReader(string(raw)))
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	if w.Code != want {
		b.t.Fatalf("%s %s: %d %s", who, raw, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// seen is the whole canvas for somebody, one piece on a line.
func (b board) seen(who string) string {
	b.t.Helper()
	b.token = who
	var x struct {
		Items []struct {
			Key, Kind, Text, Color, From, To string
			X, Y, W, H                       int
		}
		Order []string
		Cards map[string]struct {
			Open                bool
			Number, Title, Href string
		}
	}
	if e := json.Unmarshal([]byte(b.get("/api/canvas?about="+b.about)), &x); e != nil {
		b.t.Fatal(e)
	}
	var out []string
	for i, y := range x.Items {
		if x.Order[i] != y.Key {
			b.t.Fatal("the order differs", x)
		}
		line := fmt.Sprintf("%s:%s:%s@%d,%d", y.Key[:1], y.Kind, y.Text, y.X, y.Y)
		if y.Kind == "line" {
			line = y.Key[:1] + ":" + y.From[:1] + ">" + y.To[:1]
		}
		if c, ok := x.Cards[y.Key]; ok {
			line += fmt.Sprintf("[%v %s %s]", c.Open, c.Number, c.Title)
		}
		out = append(out, line)
	}
	return strings.Join(out, "|")
}
func newBoard(t *testing.T, change ...string) board {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	b := board{chatting(t, bk.Options{Now: func() time.Time { now = now.Add(time.Millisecond); return now }}, boards(change...)...), "boards/1"}
	b.token = "ada"
	b.do("POST", "/api/boards", `{"brd_name":"Plan"}`, 200)
	return b
}

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestDrawingTogether(t *testing.T) {
	b := newBoard(t)
	is := func(want string) {
		t.Helper()
		if got := b.seen("bo"); got != want {
			t.Fatalf("the canvas is\n%s\nand not\n%s", got, want)
		}
	}
	is("")
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "note", "text": "Quick fox", "x": 10, "y": 20}, m{"key": "bbbbbb", "kind": "oval", "x": 400, "y": 20}, m{"key": "cccccc", "kind": "line", "from": "aaaaaa", "to": "bbbbbb"})
	is("a:note:Quick fox@10,20|b:oval:@400,20|c:a>b")

	// One moves a note while another writes in it, and both write in it at once.
	b.draw("ada", 200, m{"key": "aaaaaa", "x": 50})
	b.draw("bo", 200, m{"key": "aaaaaa", "was": "Quick fox", "text": "Quick fox jumps"})
	b.draw("ada", 200, m{"key": "aaaaaa", "was": "Quick fox", "text": "Quick brown fox"})
	is("a:note:Quick brown fox jumps@50,20|b:oval:@400,20|c:a>b")

	// The same again changes nothing, and neither does moving what is gone.
	before := b.get("/api/boards/1")
	b.draw("bo", 200, m{"key": "aaaaaa", "x": 50, "color": "yellow"}, m{"key": "zzzzzz", "x": 5}, m{"key": "yyyyyy", "kind": "note", "was": "Gone", "x": 5})
	if b.get("/api/boards/1") != before {
		t.Error("the record changed without a change")
	}
	is("a:note:Quick brown fox jumps@50,20|b:oval:@400,20|c:a>b")

	// The layers, another kind, and places far outside.
	b.draw("bo", 200, m{"key": "aaaaaa", "layer": "front", "kind": "box"}, m{"key": "bbbbbb", "x": 9999999, "y": -9999999, "w": 1})
	is("b:oval:@100000,-100000|c:a>b|a:box:Quick brown fox jumps@50,20")
	b.draw("bo", 200, m{"key": "aaaaaa", "layer": "back"}, m{"key": "bbbbbb", "x": 1, "y": 2})
	is("a:box:Quick brown fox jumps@50,20|b:oval:@1,2|c:a>b")

	// Somebody takes away a note in which another one went on: it stays. A line
	// goes with its piece.
	b.draw("ada", 200, m{"key": "aaaaaa", "do": "remove", "was": "Quick fox"})
	is("a:box:Quick brown fox jumps@50,20|b:oval:@1,2|c:a>b")
	b.draw("ada", 200, m{"key": "bbbbbb", "do": "remove"})
	is("a:box:Quick brown fox jumps@50,20")
	b.draw("ada", 200, m{"key": "dddddd", "kind": "line", "from": "aaaaaa", "to": "bbbbbb"}, m{"key": "bbbbbb", "do": "remove"})
	is("a:box:Quick brown fox jumps@50,20")

	// What does not fit is refused, and nothing of it is saved.
	many := make([]m, 1001)
	for i := range many {
		many[i] = m{"key": "aaaaaa", "x": i}
	}
	for name, steps := range map[string][]m{
		"key": {{"key": "A", "kind": "note"}}, "kind": {{"key": "eeeeee", "kind": "star"}}, "color": {{"key": "aaaaaa", "color": "url(x)"}}, "do": {{"key": "aaaaaa", "do": "burn"}},
		"long": {{"key": "aaaaaa", "was": "", "text": strings.Repeat("x", 4001)}}, "itself": {{"key": "eeeeee", "kind": "line", "from": "aaaaaa", "to": "aaaaaa"}},
		"into a line": {{"key": "aaaaaa", "kind": "line"}}, "empty card": {{"key": "eeeeee", "kind": "record"}}, "many": many, "half": {{"key": "aaaaaa", "x": 777}, {"key": "B"}},
	} {
		if text := b.draw("ada", 422, steps...); text == "" {
			t.Error(name, "is refused without a word")
		}
	}
	is("a:box:Quick brown fox jumps@50,20")
	for _, x := range [][2]string{{"PUT", "/api/canvas"}, {"GET", "/api/canvas?about=boards/9"}, {"GET", "/api/canvas?about=deals/1"}, {"GET", "/api/pieces"}, {"GET", "/api/pieces/1"}, {"GET", "/export/pieces"}} {
		if w := b.answer(x[0], x[1], "ada"); w < 400 {
			t.Error(x, w)
		}
	}
	b.token = "ada"
	b.do("PATCH", "/api/boards/1", `{"brd_version":3,"brd_changed":"2020-01-01T00:00:00Z"}`, 422)
}
func (b board) answer(method, path, who string) int {
	r := httptest.NewRequest(method, "http://localhost"+path, nil)
	r.Header.Set("Authorization", "Bearer "+who)
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	return w.Code
}

// A card shows a record to whoever can open it. Others get its number, and
// nobody opens a record by putting it on a canvas.
func TestCardsOnACanvas(t *testing.T) {
	b := newBoard(t, `"helper":{"Only":{"boards":"open","papers":"open"},`, `"helper":{"Create":["boards"],"Only":{"boards":"open","papers":"open"},`)
	b.do("POST", "/api/papers", `{"ppr_name":"Secret walrus","ppr_open":false}`, 200)
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "record", "record": "papers/1", "x": 5, "y": 5})
	if got := b.seen("ada"); got != "a:record:@5,5[true PPR-1 Secret walrus]" {
		t.Error("whoever reads it sees", got)
	}
	if got := b.seen("cy"); got != "a:record:@5,5[false PPR-1 ]" {
		t.Error("whoever does not sees", got)
	}
	for _, link := range []string{"papers/99", "blocks/1", "pieces/1", "nothing", "PPR-99"} {
		b.draw("ada", 404, m{"key": "bbbbbb", "kind": "record", "record": link})
	}
	// A note turns into a card, and not back.
	b.draw("bo", 200, m{"key": "cccccc", "kind": "note", "text": "Call them"})
	b.draw("bo", 200, m{"key": "cccccc", "kind": "record", "record": "PPR-1"})
	b.draw("bo", 422, m{"key": "cccccc", "kind": "note"})

	// Whoever only sees a canvas cannot draw, and a closed one is not there.
	b.draw("cy", 403, m{"key": "aaaaaa", "x": 9})
	b.token = "ada"
	b.do("POST", "/api/boards", `{"brd_name":"Closed","brd_open":false}`, 200)
	b.about = "boards/2"
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "note", "text": "Narwhal plan"})
	b.draw("cy", 404, m{"key": "aaaaaa", "x": 9})
	b.token = "cy"
	b.do("GET", "/api/canvas?about=boards/2", "", 404)
	without(t, b.get("/api/commands?q=narwhal"), "Closed", "Narwhal")
	b.token = "bo"
	has(t, b.get("/api/commands?q=narwhal"), "Closed", "Narwhal plan")

	// A copy takes along the pieces with their lines, but nobody copies what they
	// cannot see.
	b.draw("ada", 200, m{"key": "bbbbbb", "kind": "box"}, m{"key": "cccccc", "kind": "line", "from": "aaaaaa", "to": "bbbbbb"})
	b.token = "cy"
	b.do("POST", "/api/boards", `{"brd_name":"Mine","brd_brd_from_fk":2}`, 422)
	b.token = "bo"
	b.do("POST", "/api/boards", `{"brd_name":"Again","brd_brd_from_fk":2}`, 200)
	b.about = "boards/3"
	if got := b.seen("bo"); got != "a:note:Narwhal plan@0,0|b:box:@0,0|c:a>b" {
		t.Error("the copy has", got)
	}
	// An administrator copies too, although the pieces have no list there.
	b.token = "root"
	b.do("POST", "/api/boards", `{"brd_name":"Of the office","brd_brd_from_fk":2}`, 200)
	b.about = "boards/4"
	if got := b.seen("root"); got != "a:note:Narwhal plan@0,0|b:box:@0,0|c:a>b" {
		t.Error("the copy of an administrator has", got)
	}
}

// An agent reads and draws with the rights of its user.
func TestAgentsDraw(t *testing.T) {
	b := newBoard(t)
	has(t, b.rpc("tools/list", `{}`), "read_canvas", "draw_canvas")
	call := func(name, in string) string {
		return b.rpc("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, in))
	}
	call("draw_canvas", `{"about":"boards/1","steps":[{"key":"aaaaaa","kind":"note","text":"By an agent","x":10,"y":20}]}`)
	has(t, call("read_canvas", `{"about":"boards/1"}`), "By an agent", "aaaaaa")
	b.token = "cy"
	has(t, b.do("POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"draw_canvas","arguments":{"about":"boards/1","steps":[{"key":"aaaaaa","x":1}]}}}`, 200), `"isError":true`)
	if got := b.seen("bo"); got != "a:note:By an agent@10,20" {
		t.Error(got)
	}
}

// Definitions that cannot work do not start.
func TestCanvasDefinitions(t *testing.T) {
	for name, x := range map[string][2]string{
		"first kind": {`"enum":["note","text","box","oval","frame","line","record","diamond","pen"]`, `"enum":["box","note"]`}, "kind": {`"enum":["note","text","box","oval","frame","line","record","diamond","pen"]`, `"enum":["note","star"]`},
		"files": {`"enum":["note","text","box","oval","frame","line","record","diamond","pen"]`, `"enum":["note","file"]`}, "colors": {`,"enum":["yellow","blue"]`, ""}, "place": {`"X":"pie_x"`, `"X":"pie_place"`},
		"list": {`"Canvas":{"On":{"boards"`, `"Canvas":{"On":{"pieces"`}, "pen without a path": {`,"Path":"pie_path"`, ""}, "bare path": {`"Path":"pie_path"`, `"Path":"pie_to"`}, "moment": {`"At":"brd_changed"`, `"At":"brd_name"`}, "seen": {`"Shared":["boards","papers",`, `"Shared":["pieces","boards","papers",`},
	} {
		list := boards()
		found := false
		for i, v := range list {
			if i%2 == 1 && strings.Contains(v, x[0]) {
				list[i], found = strings.Replace(v, x[0], x[1], 1), true
				break
			}
		}
		if !found {
			t.Fatal(name, "is not in the definition")
		}
		if e := startsWith(t, list...); e == nil {
			t.Error(name, "starts")
		}
	}
	if e := startsWith(t, slices.Clone(boards())...); e != nil {
		t.Error("the definition itself:", e)
	}
}

func startsWith(t *testing.T, change ...string) error {
	t.Helper()
	a, e := bk.Open(bk.Options{Dir: chatFiles(t, change...)})
	if e == nil {
		a.Close()
	}
	return e
}

// Lines have a shape and arrows, words a size, and a hand draws. What a piece
// does not have is left out, and what no piece has is refused.
func TestLooksOnACanvas(t *testing.T) {
	b := newBoard(t)
	look := func(want string) {
		t.Helper()
		var x struct {
			Looks bool
			Items []struct{ Key, Kind, Look, Path string }
		}
		b.token = "bo"
		if e := json.Unmarshal([]byte(b.get("/api/canvas?about="+b.about)), &x); e != nil {
			t.Fatal(e)
		}
		out := []string{}
		for _, y := range x.Items {
			out = append(out, y.Kind+":"+y.Look+":"+y.Path)
		}
		if got := strings.Join(out, "|"); got != want || !x.Looks {
			t.Fatalf("the looks are\n%s\nand not\n%s", got, want)
		}
	}
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "note", "look": "locked large"}, m{"key": "bbbbbb", "kind": "diamond", "x": 400}, m{"key": "cccccc", "kind": "line", "from": "aaaaaa", "to": "bbbbbb", "look": "both dashed bent large"}, m{"key": "dddddd", "kind": "pen", "path": "0,0 500,1000 1000,20", "look": "huge", "w": 100, "h": 50})
	look("note:large locked:|diamond::|line:bent dashed both:|pen:huge:0,0 500,1000 1000,20")

	// One changes the look while another moves it, and a stroke stays as drawn.
	b.draw("bo", 200, m{"key": "aaaaaa", "x": 80}, m{"key": "cccccc", "look": "curved plain"}, m{"key": "dddddd", "path": "0,0 1,1", "w": 300})
	b.draw("ada", 200, m{"key": "aaaaaa", "look": ""}, m{"key": "bbbbbb", "kind": "box", "look": "small"})
	look("note::|box:small:|line:curved plain:|pen:huge:0,0 500,1000 1000,20")

	// Both change how one line looks at the same moment, and both stay.
	b.draw("ada", 200, m{"key": "cccccc", "look": "curved dashed plain", "saw": "curved plain"})
	b.draw("bo", 200, m{"key": "cccccc", "look": "bent plain", "saw": "curved plain"})
	look("note::|box:small:|line:bent dashed plain:|pen:huge:0,0 500,1000 1000,20")
	b.draw("ada", 200, m{"key": "cccccc", "look": "curved plain"})
	b.draw("ada", 422, m{"key": "aaaaaa", "look": "shiny", "saw": ""})

	// A locked piece stays as it is, and the answer says so, also to whoever had
	// not heard of the lock. A step that takes the lock off can change more.
	b.draw("ada", 200, m{"key": "aaaaaa", "look": "locked large"})
	at := b.draw("bo", 200, m{"key": "aaaaaa", "x": 900}, m{"key": "aaaaaa", "text": "Walrus"}, m{"key": "aaaaaa", "do": "remove"}, m{"key": "aaaaaa", "look": "huge", "saw": ""}, m{"key": "bbbbbb", "x": 420})
	has(t, at, `"locked":["aaaaaa","aaaaaa","aaaaaa","aaaaaa"]`, `"x":0`, `"x":420`)
	without(t, at, "Walrus", `"x":900`)
	look("note:large locked:|box:small:|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	// The lines of a piece that stays are not taken away or given to another.
	at = b.draw("bo", 200, m{"key": "eeeeee", "kind": "note"}, m{"key": "aaaaaa", "do": "remove"}, m{"key": "cccccc", "do": "remove"}, m{"key": "cccccc", "from": "eeeeee"}, m{"key": "eeeeee", "do": "remove"})
	has(t, at, `"locked":["aaaaaa","cccccc","cccccc"]`)
	look("note:large locked:|box:small:|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	// That also goes for a piece in which somebody else went on writing.
	b.draw("ada", 200, m{"key": "bbbbbb", "text": "More", "was": ""})
	// The answer has every piece that the request named, also when nothing
	// changed since, so that the page draws it again.
	b.token = "bo"
	at = b.do("POST", "/api/canvas", fmt.Sprintf(`{"about":%q,"since":"2999-01-01T00:00:00Z","steps":[{"key":"cccccc","do":"remove"},{"key":"bbbbbb","do":"remove","was":""}]}`, b.about), 200)
	has(t, at, `"locked":[]`, "More", `"key":"cccccc"`, `"key":"bbbbbb"`)
	without(t, at, `"key":"aaaaaa"`)
	// A new text takes no lock off, and a lock that goes takes its lines along.
	has(t, b.draw("bo", 200, m{"key": "aaaaaa", "text": "x"}, m{"key": "cccccc", "do": "remove"}, m{"key": "aaaaaa", "do": "remove"}), `"locked":["aaaaaa","cccccc","aaaaaa"]`)
	look("note:large locked:|box:small:|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	b.draw("ada", 200, m{"key": "bbbbbb", "text": "", "was": "More"})
	has(t, b.draw("bo", 200, m{"key": "aaaaaa", "look": "", "saw": "locked", "x": 160}), `"locked":[]`, `"x":160`)
	look("note:large:|box:small:|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	b.draw("ada", 200, m{"key": "aaaaaa", "look": ""})

	// A card has no words of its own to make small.
	b.token = "ada"
	b.do("POST", "/api/papers", `{"ppr_name":"Lease"}`, 200)
	b.draw("ada", 200, m{"key": "bbbbbb", "kind": "record", "record": "papers/1"})
	look("note::|record::|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	for name, step := range map[string]m{
		"look": {"key": "aaaaaa", "look": "large url(x)"}, "no path": {"key": "eeeeee", "kind": "pen"}, "one point": {"key": "eeeeee", "kind": "pen", "path": "1,1"},
		"words": {"key": "eeeeee", "kind": "pen", "path": `0,0 1,1"><script>`}, "far": {"key": "eeeeee", "kind": "pen", "path": "0,0 10000,1"},
		"long": {"key": "eeeeee", "kind": "pen", "path": "0,0" + strings.Repeat(" 1,1", 2000)}, "turned": {"key": "aaaaaa", "kind": "pen", "path": "0,0 1,1"}, "back": {"key": "dddddd", "kind": "note"},
	} {
		if text := b.draw("ada", 422, step); text == "" {
			t.Error(name, "is refused without a word")
		}
	}
	// A copy looks the same, and a program reads no points.
	b.token = "bo"
	b.do("POST", "/api/boards", `{"brd_name":"Again","brd_brd_from_fk":1}`, 200)
	b.about = "boards/2"
	look("note::|record::|line:curved plain:|pen:huge:0,0 500,1000 1000,20")
	seen := b.rpc("tools/call", `{"name":"read_canvas","arguments":{"about":"boards/2"}}`)
	has(t, seen, "curved plain")
	without(t, seen, "500,1000")
	without(t, b.rpc("tools/list", `{}`), `"pen"`)
}

// People talk about one piece. What a comment is about comes from the canvas
// and not from the page, so it never tells the name of a record on a card.
func TestCommentsOnAPiece(t *testing.T) {
	field := func(name, more string) string {
		return fmt.Sprintf(`{"name":"msg_%s","label":%q,"type":"string","description":"A field.","optional":true%s},`, name, name, more)
	}
	b := newBoard(t, `{"name":"msg_edited"`, field("passage", "")+field("quote", "")+field("settled", "")+`{"name":"msg_edited"`,
		`"Messages":{`, `"Messages":{"Passage":"msg_passage","Quote":"msg_quote","Settled":"msg_settled",`)
	b.do("POST", "/api/papers", `{"ppr_name":"Secret walrus","ppr_open":false}`, 200)
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "record", "record": "papers/1"}, m{"key": "bbbbbb", "kind": "note", "text": "Open the **gate**", "y": 400}, m{"key": "cccccc", "kind": "pen", "path": "0,0 9,9"})
	b.say("ada", 200, "do", "post", "about", "boards/1", "text", "Too early", "passage", "aaaaaa", "quote", "Secret walrus")
	b.say("cy", 200, "do", "post", "about", "boards/1", "text", "Which one", "passage", "bbbbbb", "quote", "Something else")
	b.token = "cy"
	seen := b.get("/api/discussions?about=boards/1")
	has(t, seen, `"passage":"aaaaaa"`, `"quote":"PPR-1"`, `"quote":"Open the gate"`)
	without(t, seen, "walrus", "Something else")

	// Not about what is not there, not with other words, and not by a stranger.
	b.say("ada", 404, "do", "post", "about", "boards/1", "text", "No", "passage", "zzzzzz")
	b.say("ada", 404, "do", "post", "about", "boards/1", "text", "No", "passage", "bbbbbb", "was", "Open the **gate**", "proposal", "Shut it")
	b.token = "ada"
	b.do("POST", "/api/boards", `{"brd_name":"Closed","brd_open":false}`, 200)
	b.about = "boards/2"
	b.draw("ada", 200, m{"key": "aaaaaa", "kind": "note", "text": "Narwhal"})
	b.say("cy", 404, "do", "post", "about", "boards/2", "text", "Hm", "passage", "aaaaaa")
}
