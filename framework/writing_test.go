package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// papers adds documents to the application with channels. Only makers change
// them, helpers read those that are open.
func papers(live ...string) []string {
	const field = `{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`
	table := func(route, table, prefix string, fields ...[3]string) string {
		out := []string{fmt.Sprintf(field, prefix+"_id", "id", "integer", ""), fmt.Sprintf(field, prefix+"_version", "version", "integer", "")}
		for _, x := range fields {
			out = append(out, fmt.Sprintf(field, prefix+"_"+x[0], strings.ReplaceAll(x[0], "_", " "), x[1], x[2]))
		}
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(out, ","))
	}
	const optional, private = `,"optional":true`, `,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`
	return []string{
		`{"route":"signs"`, table("papers", "paper_ppr", "ppr", [3]string{"name", "string", ""}, [3]string{"open", "boolean", `,"default":true`}, [3]string{"changed", "string", optional}, [3]string{"usr_fk", "integer", optional}, [3]string{"start", "string", optional}, [3]string{"live", "integer", optional}, [3]string{"ppr_from_fk", "integer", optional}, [3]string{"about", "string", `,"any":true,"optional":true`}) + "," +
			table("blocks", "block_blk", "blk", [3]string{"about", "string", `,"any":true`}, [3]string{"key", "string", ""}, [3]string{"kind", "string", `,"enum":["text","h1","h2","bullet","check","code","line","table"]`}, [3]string{"text", "string", private + optional}, [3]string{"depth", "integer", ""}, [3]string{"checked", "boolean", ""}, [3]string{"place", "number", ""}, [3]string{"usr_fk", "integer", ""}, [3]string{"at", "string", ""}) + "," +
			table("editions", "edition_edi", "edi", [3]string{"about", "string", `,"any":true`}, [3]string{"name", "string", optional}, [3]string{"usr_fk", "integer", ""}, [3]string{"at", "string", ""}, [3]string{"text", "string", private}) + `,{"route":"signs"`,
		`"Discussions":{`, `"Tied":{"papers":"ppr_about"},"Views":{"papers":{"open":[{"Field":"ppr_open","Op":"eq","Values":["true"]}]}},"Writing":{"On":{"papers":{"At":"ppr_changed","By":"ppr_usr_fk","Excerpt":"ppr_start",` + strings.Join(live, "") + `"Copy":"ppr_ppr_from_fk"}},"Blocks":{"Resource":"blocks","About":"blk_about","Key":"blk_key","Kind":"blk_kind","Text":"blk_text","Depth":"blk_depth","Checked":"blk_checked","Place":"blk_place","Author":"blk_usr_fk","At":"blk_at"},
			"Editions":{"Resource":"editions","About":"edi_about","Name":"edi_name","Author":"edi_usr_fk","At":"edi_at","Text":"edi_text"}},"Discussions":{`,
		`{"maker":{"Shared":["users","deals",`, `{"maker":{"Shared":["papers","users","deals",`,
		`"Create":["deals",`, `"Create":["papers","deals",`, `"Edit":["deals",`, `"Edit":["papers","deals",`,
		`"helper":{"Shared":["users",`, `"helper":{"Only":{"papers":"open"},"Shared":["papers","users",`,
	}
}

type paper struct {
	chat
	about string
}

// send writes in a text as a page does and gives what comes back.
func (p paper) send(who string, want int, body map[string]any) map[string]any {
	p.t.Helper()
	body["about"] = p.about
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "http://localhost/api/texts", strings.NewReader(string(b)))
	r.Header.Set("Authorization", "Bearer "+who)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if w.Code != want {
		p.t.Fatalf("%s %s: %d %s", who, b, w.Code, w.Body.String())
	}
	out := map[string]any{}
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}
func (p paper) steps(who string, want int, steps ...map[string]any) map[string]any {
	p.t.Helper()
	return p.send(who, want, map[string]any{"steps": steps})
}

// text is the whole text for somebody, one paragraph on a line.
func (p paper) text(who string) string {
	p.t.Helper()
	p.token = who
	var x struct {
		Items []struct {
			Key, Kind, Text string
			Checked         bool
			Depth           int
		}
		Order []string
	}
	if e := json.Unmarshal([]byte(p.get("/api/texts?about="+p.about)), &x); e != nil {
		p.t.Fatal(e)
	}
	var out []string
	for i, y := range x.Items {
		if x.Order[i] != y.Key {
			p.t.Fatal("the order differs", x)
		}
		line := y.Kind + ":" + y.Text
		if y.Checked {
			line += " x"
		}
		if y.Depth > 0 {
			line += fmt.Sprint(" >", y.Depth)
		}
		out = append(out, line)
	}
	return strings.Join(out, "|")
}

type m = map[string]any

// Set BK_TALK_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestWritingTogether(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	p := paper{chatting(t, bk.Options{Now: func() time.Time { now = now.Add(time.Millisecond); return now }}, papers()...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	is := func(want string) {
		t.Helper()
		if got := p.text("bo"); got != want {
			t.Fatalf("the text is\n%s\nand not\n%s", got, want)
		}
	}
	is("")
	first := p.steps("ada", 200, m{"key": "aaaaaa", "text": "The quick fox", "after": ""}, m{"key": "cccccc", "text": "Last", "kind": "check", "after": "aaaaaa"})
	is("text:The quick fox|check:Last")
	p.steps("bo", 200, m{"key": "bbbbbb", "text": "Middle", "kind": "bullet", "depth": 1, "after": "aaaaaa"})
	is("text:The quick fox|bullet:Middle >1|check:Last")

	// Both start from the same text. No word is lost, and sending something again
	// changes nothing.
	p.steps("ada", 200, m{"key": "aaaaaa", "was": "The quick fox", "text": "The quick brown fox"})
	p.steps("bo", 200, m{"key": "aaaaaa", "was": "The quick fox", "text": "The quick fox jumps"})
	is("text:The quick brown fox jumps|bullet:Middle >1|check:Last")
	again := p.steps("bo", 200, m{"key": "aaaaaa", "was": "The quick brown fox jumps", "text": "The quick brown fox jumps"}, m{"key": "bbbbbb", "text": "Middle", "after": "aaaaaa"})
	is("text:The quick brown fox jumps|bullet:Middle >1|check:Last")
	if len(again["order"].([]any)) != 3 {
		t.Fatal(again)
	}

	// Somebody takes away a paragraph in which another one went on: it stays.
	p.steps("ada", 200, m{"key": "bbbbbb", "was": "Middle", "text": "Middle of it"})
	p.steps("bo", 200, m{"key": "bbbbbb", "do": "remove", "was": "Middle"})
	is("text:The quick brown fox jumps|bullet:Middle of it >1|check:Last")
	p.steps("bo", 200, m{"key": "bbbbbb", "do": "remove", "was": "Middle of it"})
	p.steps("ada", 200, m{"key": "bbbbbb", "was": "Middle of it", "text": "Middle of it"}) // nothing new
	is("text:The quick brown fox jumps|check:Last")
	p.steps("ada", 200, m{"key": "bbbbbb", "was": "Middle of it", "text": "Middle of it all", "after": "aaaaaa"})
	is("text:The quick brown fox jumps|text:Middle of it all|check:Last")

	// Moving, ticking, and a place for as many as somebody puts between two.
	p.steps("ada", 200, m{"key": "cccccc", "after": ""}, m{"key": "cccccc", "checked": true, "depth": 99})
	is("check:Last x >5|text:The quick brown fox jumps|text:Middle of it all")
	p.steps("ada", 200, m{"key": "cccccc", "after": "bbbbbb"})
	p.steps("ada", 200, m{"key": "aaaaaa", "after": "bbbbbb"})
	is("text:Middle of it all|text:The quick brown fox jumps|check:Last x >5")
	for i := 0; i < 60; i++ {
		p.steps("ada", 200, m{"key": fmt.Sprintf("many%02d", i), "text": fmt.Sprint(i), "after": "bbbbbb"})
	}
	if got := p.text("bo"); !strings.HasPrefix(got, "text:Middle of it all|text:59|text:58|") || !strings.Contains(got, "|text:1|text:0|text:The quick") {
		t.Fatal(got)
	}
	gone := []map[string]any{}
	for i := 0; i < 60; i++ {
		gone = append(gone, m{"key": fmt.Sprintf("many%02d", i), "do": "remove", "was": fmt.Sprint(i)})
	}
	p.steps("ada", 200, gone...)

	// A page asks only for what changed since it looked.
	now = now.Add(5 * time.Minute)
	last := p.steps("ada", 200, m{"key": "cccccc", "checked": false})["at"].(string)
	now = now.Add(5 * time.Minute)
	p.steps("bo", 200, m{"key": "aaaaaa", "was": "The quick brown fox jumps", "text": "A fox jumps"})
	p.token = "ada"
	news := p.get("/api/texts?about=papers/1&since=" + strings.ReplaceAll(last, "+", "%2B"))
	has(t, news, "A fox jumps", `"order":["bbbbbb","aaaaaa","cccccc"]`)
	without(t, news, "Middle of it all")

	// The record says who wrote last and how the text starts.
	x := p.get("/api/papers/1")
	has(t, x, `"ppr_usr_fk":2`, `"ppr_start":"Middle of it all A fox jumps Last"`, `"ppr_changed":"2026-12-24T09:`)

	// Marks, people and records show for who may see them. Nothing typed is HTML.
	p.steps("ada", 200, m{"key": "dddddd", "text": "**Ask** @Cy about _DEA-1_ `<b>` [here](https://example.com/a) [bad](javascript:x) <i>", "after": "cccccc"})
	show := func(who string) string {
		p.token = who
		return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\"`, `"`, `\u0026`, "&").Replace(p.get("/api/texts?about=papers/1"))
	}
	has(t, show("ada"), "<strong>Ask</strong>", `<span class="bk-person">@Cy</span>`, "<em><a class=\"bk-record\"", "<code>&lt;b&gt;</code>", `<a href="https://example.com/a"`, "[bad](javascript:x) &lt;i&gt;")
	has(t, show("cy"), "<em>DEA-1</em>")
	has(t, p.page("cy", "/api/inbox"), "In the text: Ask @Cy about DEA-1")
	p.steps("ada", 200, m{"key": "dddddd", "was": "**Ask** @Cy about _DEA-1_ `<b>` [here](https://example.com/a) [bad](javascript:x) <i>", "text": "DEA-1"})
	has(t, show("ada"), `"card":"<a class="bk-card" data-open href="/deals/1"><strong>Boats`)
	without(t, show("cy"), "Boats")

	// Reading is not writing, and a record that is closed has no text either.
	p.steps("cy", 403, m{"key": "eeeeee", "text": "Hi"})
	p.steps("di", 404, m{"key": "eeeeee", "text": "Hi"})
	p.steps("ada", 422, m{"key": "x", "text": "Hi"})
	p.steps("ada", 422, m{"key": "eeeeee", "text": "Hi", "kind": "video"})
	p.steps("ada", 422, m{"key": "eeeeee", "text": strings.Repeat("long", 4000)})
	p.token = "ada"
	p.token = "ada"
	p.do("PATCH", "/api/papers/1", `{"ppr_version":`+fmt.Sprint(p.one("papers/1")["ppr_version"])+`,"ppr_open":false}`, 200)
	p.token = "cy"
	p.do("GET", "/api/texts?about=papers/1", "", 404)
	for _, who := range []string{"ada", "root"} {
		p.token = who
		p.do("GET", "/api/blocks", "", 404)
		p.do("GET", "/api/editions", "", 404)
	}
	if first["may"] != true {
		t.Fatal(first)
	}
}

// What was written before stays, by itself and by name, and readers keep what
// was published while somebody goes on.
func TestEditions(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	p := paper{chatting(t, bk.Options{Now: func() time.Time { now = now.Add(time.Millisecond); return now }}, papers(`"Live":"ppr_live",`)...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.send("ada", 422, m{"do": "publish"})
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "One"}, m{"key": "bbbbbb", "text": "Two"})
	p.send("bo", 200, m{"do": "publish"})
	live := p.one("papers/1")["ppr_live"]
	if num(live) == 0 {
		t.Fatal("nothing is published")
	}
	now = now.Add(time.Hour)
	p.steps("bo", 200, m{"key": "aaaaaa", "was": "One", "text": "One and a half"}, m{"key": "bbbbbb", "do": "remove", "was": "Two"}, m{"key": "cccccc", "text": "Three"})
	p.send("bo", 200, m{"do": "keep", "name": "With three"})
	p.send("bo", 422, m{"do": "keep", "name": " "})
	if now := p.one("papers/1")["ppr_live"]; now != live {
		t.Fatal("readers got the new text", now)
	}
	now = now.Add(time.Hour)
	p.steps("ada", 200, m{"key": "cccccc", "was": "Three", "text": "Four"})
	p.send("ada", 200, m{"do": "back", "id": live})
	if got := p.text("bo"); got != "text:One|text:Two" {
		t.Fatal(got)
	}
	p.send("ada", 404, m{"do": "back", "id": 99})
	p.send("cy", 403, m{"do": "back", "id": live})
	p.send("cy", 403, m{"do": "publish"})
	p.send("ada", 200, m{"do": "withdraw"})
	if p.one("papers/1")["ppr_live"] != nil {
		t.Fatal("it is still published")
	}
	p.send("ada", 422, m{"do": "shred"})
}

func TestWritingDefinitions(t *testing.T) {
	for _, x := range [][3]string{
		{`"On":{"papers":{"At":"ppr_changed"`, `"On":{"papers":{"At":"ppr_name"`, "invalid field"},
		{`"On":{"papers":`, `"On":{"blocks":`, "invalid list"},
		{`"enum":["text","h1"`, `"enum":["h1","text"`, "first text"},
		{`"enum":["text","h1"`, `"enum":["text","film"`, "first text"},
		{`"Place":"blk_place"`, `"Place":"blk_depth"`, "invalid field"},
		{`"packer":{"Shared":["users"]`, `"packer":{"Shared":["users","blocks"]`, "through their records only"},
		{`"Resource":"editions"`, `"Resource":"nothing"`, "unknown resource"},
	} {
		if _, e := bk.Open(bk.Options{Dir: chatFiles(t, append(papers(), x[0], x[1])...)}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Fatalf("%s: %v", x[1], e)
		}
	}
}

// A paper about a record is for those who can read that record.
func TestTied(t *testing.T) {
	p := paper{chatting(t, bk.Options{KeepRows: -1}, papers()...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Free"}`, 200)
	p.do("POST", "/api/papers", `{"ppr_name":"Of the deal","ppr_about":"deals/1"}`, 200)
	p.do("POST", "/api/papers", `{"ppr_name":"Of a paper","ppr_about":"papers/1"}`, 422)
	has(t, p.get("/api/papers"), "Free", "Of the deal")
	p.token = "cy"
	all := p.get("/api/papers")
	has(t, all, "Free")
	without(t, all, "Of the deal")
	p.do("GET", "/api/papers/2", "", 404)
	p.do("GET", "/api/texts?about=papers/2", "", 404)
}

// An agent reads, finds and writes with the rights of its user.
func TestAgentsWrite(t *testing.T) {
	p := paper{chatting(t, bk.Options{}, papers()...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Of the deal","ppr_about":"deals/1"}`, 200)
	has(t, p.rpc("tools/list", `{}`), "read_text", "write_text", "search_texts")
	call := func(name, in string) string {
		return p.rpc("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, in))
	}
	call("write_text", `{"about":"papers/1","steps":[{"key":"aaaaaa","text":"Prices rise"},{"key":"bbbbbb","kind":"check","text":"Tell Bo"}]}`)
	p.steps("bo", 200, m{"key": "aaaaaa", "was": "Prices rise", "text": "Prices rise in May"})
	call("write_text", `{"about":"papers/1","steps":[{"key":"aaaaaa","was":"Prices rise","text":"All prices rise"}]}`)
	if got := p.text("bo"); got != "text:All prices rise in May|check:Tell Bo" {
		t.Fatal(got)
	}
	p.token = "ada"
	has(t, call("read_text", `{"about":"papers/1"}`), "All prices rise in May", "bbbbbb")
	has(t, call("search_texts", `{"words":"prices rise"}`), "Of the deal")
	p.token = "cy"
	without(t, call("search_texts", `{"words":"prices rise"}`), "Of the deal")
	for name, in := range map[string]string{"read_text": `{"about":"papers/1"}`, "write_text": `{"about":"papers/1","steps":[{"key":"aaaaaa","text":"Mine"}]}`} {
		has(t, p.do("POST", "/mcp", fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, in), 200), `"isError":true`)
	}
	p.token = "ada"
	without(t, call("read_text", `{"about":"papers/1"}`), "Mine")
}

// A new record starts with the text of its template, and goes its own way.
func TestTextCopies(t *testing.T) {
	p := paper{chatting(t, bk.Options{KeepRows: -1}, papers()...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Template"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "Goal", "kind": "h1"}, m{"key": "bbbbbb", "text": "First", "kind": "check", "checked": true})
	p.token = "bo"
	p.do("POST", "/api/papers", `{"ppr_name":"New","ppr_ppr_from_fk":1}`, 200)
	p.about = "papers/2"
	if got := p.text("bo"); got != "h1:Goal|check:First" {
		t.Fatal(got)
	}
	p.token = "root"
	p.do("POST", "/api/papers", `{"ppr_name":"Of the office","ppr_ppr_from_fk":1}`, 200)
	p.about = "papers/3"
	if got := p.text("root"); got != "h1:Goal|check:First" {
		t.Fatal(got)
	}
	p.about = "papers/2"
	p.steps("bo", 200, m{"key": "aaaaaa", "was": "Goal", "text": "Goals"})
	p.about = "papers/1"
	if got := p.text("bo"); got != "h1:Goal|check:First x" {
		t.Fatal(got)
	}
}

// Readers get what was published, also in a search, and nothing of the draft.
func TestPublished(t *testing.T) {
	p := paper{chatting(t, bk.Options{KeepRows: -1}, papers(`"Live":"ppr_live",`)...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "A fox jumps"}, m{"key": "bbbbbb", "text": "For @Cy and @Bo"})
	if got := p.text("cy"); got != "" {
		t.Fatal("a reader gets the draft", got)
	}
	without(t, p.page("cy", "/api/inbox"), "In the text")
	has(t, p.page("bo", "/api/inbox"), "In the text")
	without(t, p.page("cy", "/api/commands?q=fox"), "Plan")
	p.send("ada", 200, m{"do": "publish"})
	p.steps("ada", 200, m{"key": "aaaaaa", "was": "A fox jumps", "text": "A secret plan"})
	if got := p.text("cy"); got != "text:A fox jumps|text:For @Cy and @Bo" {
		t.Fatal("a reader gets", got)
	}
	has(t, p.page("bo", "/api/commands?q=secret"), "A secret plan")
	without(t, p.page("cy", "/api/commands?q=secret"), "Plan")
	// Nor do the first words on the record tell a reader about the draft.
	p.token = "cy"
	without(t, p.do("GET", "/api/papers/1", "", 200), "secret")
	has(t, p.do("GET", "/api/papers/1", "", 200), "A fox jumps")
	p.token = "ada"
	p.do("PATCH", "/api/papers/1", `{"ppr_version":4,"ppr_live":1}`, 422)
	// An empty paragraph is where the next words go.
	p.steps("ada", 200, m{"key": "cccccc", "text": ""}, m{"key": "bbbbbb", "was": "For @Cy and @Bo", "text": ""})
	p.steps("ada", 200, m{"key": "cccccc", "was": "", "text": "More"})
	if got := p.text("ada"); got != "text:A secret plan|text:|text:More" {
		t.Fatal("empty paragraphs give", got)
	}
	has(t, p.page("cy", "/api/commands?q=fox%20jumps"), `"title":"Plan"`)
	without(t, p.page("bo", "/api/commands?q=fox%20jumps"), "Plan")
}

// A table is one paragraph in which several people work at once.
func TestTablesTogether(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	p := paper{chatting(t, bk.Options{Now: func() time.Time { now = now.Add(time.Millisecond); return now }}, papers(`"Live":"ppr_live",`)...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Costs: fair/March"}`, 200)
	cells := func(lines ...string) string { return strings.ReplaceAll(strings.Join(lines, "\n"), "|", "\t") }
	is := func(who string, want ...string) {
		t.Helper()
		if got := p.text(who); got != "table:"+cells(want...) {
			t.Fatalf("%s has\n%s\nand not\n%s", who, got, cells(want...))
		}
	}
	start := cells("head|aaaa|bbbb>", "rrrr|Item|Cost", "ssss|Stand|3000", "tttt|Hotel|900")
	p.steps("ada", 200, m{"key": "aaaaaa", "kind": "table", "text": start, "after": ""})
	p.steps("ada", 200, m{"key": "aaaaaa", "was": start, "text": cells("head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "ssss|Stand|3000|@Bo", "tttt|Hotel|900|")})
	p.steps("bo", 200, m{"key": "aaaaaa", "was": start, "text": cells("head|aaaa|bbbb>", "rrrr|Item|Cost", "tttt|Hotel|950", "ssss|Stand|3000", "uuuu|**Food**|200")})
	is("bo", "head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "tttt|Hotel|950|", "ssss|Stand|3000|@Bo", "uuuu|**Food**|200|")

	// The words are found and told without the names that only the table needs.
	inbox := p.page("bo", "/api/inbox")
	has(t, inbox, "In the text", "@Bo")
	without(t, inbox, "aaaa", "ssss")
	has(t, p.page("bo", "/api/commands?q=stand"), "Costs")
	without(t, p.page("bo", "/api/commands?q=ssss"), "Costs")
	without(t, p.get("/api/papers/1"), "uuuu")
	p.token = "ada"
	has(t, p.get("/api/texts?about=papers/1"), `data-right`, `\u003cstrong\u003eFood`, `class=\"bk-person\"`)

	// A program reads and writes Markdown, and what others did meanwhile stays.
	call := func(name, in string) string {
		return p.rpc("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, name, in))
	}
	has(t, call("read_text", `{"about":"papers/1"}`), `| Hotel | 950 |  |`)
	p.steps("bo", 200, m{"key": "aaaaaa", "was": cells("head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "tttt|Hotel|950|", "ssss|Stand|3000|@Bo", "uuuu|**Food**|200|"),
		"text": cells("head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "tttt|Hotel|950|", "ssss|Stand|3100|@Bo", "uuuu|**Food**|200|")})
	const read = `| Item | Cost | Who |\n|---|---:|---|\n| Hotel | 950 | |\n| Stand | 3000 | @Bo |\n| **Food** | 200 | |`
	out := call("write_text", fmt.Sprintf(`{"about":"papers/1","steps":[{"key":"aaaaaa","was":"%s","text":"%s"}]}`, read, strings.Replace(read, "950 | |", "950 | @Cy |", 1)))
	has(t, out, "3100", "@Cy")
	is("bo", "head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "tttt|Hotel|950|@Cy", "ssss|Stand|3100|@Bo", "uuuu|**Food**|200|")

	// A version shows what changed in it, and comes back whole.
	p.send("ada", 200, m{"do": "publish"})
	live := p.one("papers/1")["ppr_live"]
	now = now.Add(time.Hour)
	then := cells("head|aaaa|bbbb>|cccc", "rrrr|Item|Cost|Who", "tttt|Hotel|950|@Cy", "ssss|Stand|3100|@Bo", "uuuu|**Food**|200|")
	p.steps("ada", 200, m{"key": "aaaaaa", "was": then, "text": cells("plain|aaaa|bbbb>", "rrrr|Item|Cost", "ssss|Stand|3100", "uuuu|Food|250")})
	is("cy", strings.Split(strings.ReplaceAll(then, "\t", "|"), "\n")...)
	p.send("ada", 200, m{"do": "back", "id": live})
	is("ada", strings.Split(strings.ReplaceAll(then, "\t", "|"), "\n")...)

	// Somebody turns it into words while another one writes in it: it stays.
	p.steps("ada", 200, m{"key": "aaaaaa", "was": start, "text": "Words", "kind": "text"})
	is("ada", strings.Split(strings.ReplaceAll(then, "\t", "|"), "\n")...)
	p.steps("ada", 200, m{"key": "aaaaaa", "was": then, "text": "Words", "kind": "text"})
	if got := p.text("ada"); got != "text:Words" {
		t.Fatal(got)
	}
	p.steps("ada", 422, m{"key": "aaaaaa", "kind": "table"})
	p.steps("ada", 422, m{"key": "bbbbbb", "kind": "table", "text": strings.Repeat("a\tb\n", 301)})
	p.steps("ada", 422, m{"key": "bbbbbb", "kind": "table", "text": strings.Repeat("a\t", 20) + "b\nc"})
}

func TestTextAsMarkdown(t *testing.T) {
	p := paper{chatting(t, bk.Options{KeepRows: -1}, papers()...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Fair","ppr_about":"deals/1"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "kind": "h2", "text": "Costs"}, m{"key": "bbbbbb", "text": "# no **heading**\nsecond"}, m{"key": "cccccc", "kind": "bullet", "text": "one"},
		m{"key": "dddddd", "kind": "check", "text": "two", "depth": 1, "checked": true}, m{"key": "eeeeee", "text": ""}, m{"key": "ffffff", "kind": "code", "text": "a ``` b"},
		m{"key": "gggggg", "kind": "line"}, m{"key": "hhhhhh", "kind": "table", "text": "| a | b |\n|---|--:|\n| 1 \\| 2 | 3 |"})
	const want = "# Fair\n\n## Costs\n\n\\# no **heading**  \nsecond\n\n- one\n    - [x] two\n\n````\na ``` b\n````\n\n---\n\n| a | b |\n| --- | ---: |\n| 1 \\| 2 | 3 |\n"
	if got := p.get("/api/texts?as=markdown&about=papers/1"); got != want {
		t.Fatalf("%s\nand not\n%s", got, want)
	}
	p.token = "cy"
	p.do("GET", "/api/texts?as=markdown&about=papers/1", "", 404)
}

// A comment belongs to a paragraph, collects answers and can be settled.
func TestPassages(t *testing.T) {
	swaps := append(papers(), `{"name":"msg_edited"`, `{"name":"msg_passage","label":"Passage","type":"string","description":"A field.","optional":true},{"name":"msg_quote","label":"Quote","type":"string","description":"A field.","optional":true},{"name":"msg_settled","label":"Settled","type":"string","description":"A field.","optional":true},{"name":"msg_edited"`,
		`"Messages":{`, `"Messages":{"Passage":"msg_passage","Quote":"msg_quote","Settled":"msg_settled",`)
	dir := chatFiles(t, swaps...)
	page := `<main source="deals" live>{{range comments "papers" 1}}{{with .root}}({{.id}} {{.passage}} {{.quote}} {{.name}}: {{.text}}{{end}}, {{.count}} answers){{if .root.settled}} settled{{end}}{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/deals/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
		t.Skip("the page is on files only")
	}
	p := paper{chatting(t, bk.Options{Dir: dir}), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "One"}, m{"key": "bbbbbb", "text": "Two **words**"})
	p.say("bo", 200, "do", "post", "about", "papers/1", "text", "Why two", "passage", "bbbbbb", "quote", "**words**")
	p.say("ada", 200, "do", "post", "about", "papers/1", "text", "Because", "under", "1")
	p.say("ada", 404, "do", "post", "about", "papers/1", "text", "No", "under", "1", "passage", "aaaaaa")
	p.say("ada", 404, "do", "post", "about", "deals/1", "text", "No", "passage", "aaaaaa")
	p.say("ada", 404, "do", "settle", "id", "2")
	p.say("di", 404, "do", "settle", "id", "1")
	show := func() string { return p.page("ada", "/deals?") }
	has(t, show(), "(1 bbbbbb words Bo: Why two, 1 answers)")
	p.say("cy", 200, "do", "settle", "id", "1")
	has(t, show(), "(1 bbbbbb words Bo: Why two, 1 answers) settled")
	p.say("ada", 200, "do", "reopen", "id", "1")
	without(t, show(), "settled")
}

// chattingIn opens the application in a directory, on the database for these
// tests when there is one.
func chattingIn(t *testing.T, dir string) chat {
	t.Helper()
	if at := os.Getenv("BK_TALK_TEST_DATABASE"); at != "" {
		x, e := bk.Open(bk.Options{Dir: dir, DatabaseURL: at, InitDatabase: true})
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	return chatting(t, bk.Options{Dir: dir})
}

func suggesting(more ...string) []string {
	const kept = `,"privacy":{"class":"text","subject":"employee","purpose":"operations"}`
	field := func(name, more string) string {
		return fmt.Sprintf(`{"name":"msg_%s","label":%q,"type":"string","description":"A field.","optional":true%s},`, name, name, more)
	}
	return append(papers(more...), `{"name":"msg_edited"`, field("passage", "")+field("quote", "")+field("settled", "")+field("proposal", kept)+field("before", kept)+field("taken", "")+`{"name":"msg_edited"`,
		`"Messages":{`, `"Messages":{"Passage":"msg_passage","Quote":"msg_quote","Settled":"msg_settled","Proposal":"msg_proposal","Before":"msg_before","Taken":"msg_taken",`)
}

// Somebody suggests other words, and whoever may write takes them over. What was
// written meanwhile stays.
func TestSuggestedWords(t *testing.T) {
	dir := chatFiles(t, suggesting()...)
	page := `<main source="channels" live>{{range comments "papers" 1}}{{with .root}}({{.id}} {{.name}}: {{.text}} [{{.proposal}}]{{if .fits}} fits{{end}}{{if .taken}} taken{{end}}{{if .settled}} settled{{end}}){{end}}{{if .writes}} writer{{end}}{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	p := paper{chattingIn(t, dir), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "We open in May"}, m{"key": "bbbbbb", "text": "| A |\n| --- |\n| b |", "kind": "table"}, m{"key": "cccccc", "text": "Bye"})
	post := func(who string, want int, key, words string, more ...string) {
		t.Helper()
		p.say(who, want, append([]string{"do", "post", "about", "papers/1", "passage", key, "was", "We open in May", "proposal", words}, more...)...)
	}
	// Cy reads the paper and does not write in it.
	post("cy", 200, "aaaaaa", "We open in **June**")
	post("bo", 200, "aaaaaa", "We will open in May", "text", "It is not sure")
	post("bo", 422, "aaaaaa", "We open in May")
	post("bo", 422, "aaaaaa", "  ")
	post("bo", 422, "bbbbbb", "Words")
	post("bo", 422, "zzzzzz", "Words")
	post("di", 404, "aaaaaa", "Words")
	p.say("bo", 404, "do", "post", "about", "papers/1", "proposal", "Words")
	show := func(who string) string { t.Helper(); return p.page(who, "/channels?") }
	has(t, show("ada"), "(1 Cy:  [We open in <del>May</del><ins>June</ins>] fits) writer", "(2 Bo: It is not sure [We <ins>will </ins>open in May] fits) writer")
	if got := p.text("bo"); !strings.HasPrefix(got, "text:We open in May|") {
		t.Fatal("a suggestion changed the text", got)
	}
	p.say("cy", 403, "do", "take", "id", "1")
	p.say("cy", 403, "do", "settle", "id", "2")
	p.say("di", 404, "do", "take", "id", "1")
	p.steps("ada", 200, m{"key": "aaaaaa", "was": "We open in May", "text": "We open in May, at nine"})
	p.say("ada", 200, "do", "take", "id", "1")
	p.say("ada", 200, "do", "take", "id", "2")
	if got := p.text("bo"); !strings.HasPrefix(got, "text:We will open in **June**, at nine|") {
		t.Fatal(got)
	}
	has(t, show("ada"), "] fits taken settled)")
	for _, do := range []string{"reopen", "settle"} {
		p.say("ada", 422, "do", do, "id", "1")
	}
	p.say("ada", 404, "do", "take", "id", "1")
	// One that is turned down can come back, and one whose paragraph is gone cannot be used.
	post("cy", 200, "cccccc", "Goodbye", "was", "Bye")
	p.say("cy", 200, "do", "settle", "id", "3")
	p.say("ada", 404, "do", "take", "id", "3")
	p.say("ada", 200, "do", "reopen", "id", "3")
	p.steps("ada", 200, m{"key": "cccccc", "do": "remove", "was": "Bye"})
	p.say("ada", 422, "do", "take", "id", "3")
	// What somebody takes back leaves nothing of the words.
	p.say("cy", 200, "do", "remove", "id", "3")
	without(t, show("ada"), "Goodbye")
}

// Two older texts next to each other, and one paragraph back.
func TestEditionsApart(t *testing.T) {
	for _, live := range []string{"", `"Live":"ppr_live",`} {
		if live != "" && os.Getenv("BK_TALK_TEST_DATABASE") != "" {
			break // a database has room for one application
		}
		dir := chatFiles(t, papers(live)...)
		page := `<main source="channels" live>{{len (editions "papers" 1)}} editions; {{textHTML (compared "papers" 1 1 2)}}; today {{textHTML (compared "papers" 1 1) "back" "Bring back"}}; plain {{textHTML (edition "papers" 1 1)}}</main>`
		if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
			t.Fatal(e)
		}
		p := paper{chattingIn(t, dir), "papers/1"}
		p.token = "ada"
		p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
		p.steps("ada", 200, m{"key": "aaaaaa", "text": "First"}, m{"key": "bbbbbb", "text": "Second"}, m{"key": "cccccc", "text": "Third"})
		p.send("ada", 200, m{"do": "keep", "name": "One"})
		p.steps("ada", 200, m{"key": "aaaaaa", "was": "First", "text": "First again"})
		p.send("ada", 200, m{"do": "keep", "name": "Two"})
		p.steps("ada", 200, m{"key": "bbbbbb", "do": "remove", "was": "Second"}, m{"key": "cccccc", "was": "Third", "text": "Last"})
		got := p.page("ada", "/channels?")
		between, today, _ := strings.Cut(got, "; today")
		has(t, between, "2 editions", "First<ins> again</ins>", "Second", "Third")
		without(t, between, "Last", "Bring back", `data-change="gone"`)
		has(t, today, `data-change="gone"`, "Last", `form="back" name="key" value="bbbbbb"`)
		if n := strings.Count(today, "bk-bring"); n != 3 {
			t.Fatal(n, today)
		}
		// Whoever reads the paper compares too, unless readers get only what is published.
		got = p.page("cy", "/channels?")
		without(t, got, "Bring back")
		if live == "" {
			has(t, got, "2 editions", "First<ins> again</ins>")
		} else {
			has(t, got, "0 editions")
			without(t, got, "First", "Second")
		}
		p.send("cy", 403, m{"do": "back", "id": 1, "key": "bbbbbb"})
		p.send("ada", 404, m{"do": "back", "id": 1, "key": "zzzzzz"})
		p.send("ada", 200, m{"do": "back", "id": 1, "key": "bbbbbb"})
		if got := p.text("ada"); got != "text:First again|text:Second|text:Last" {
			t.Fatal(got)
		}
		p.send("ada", 200, m{"do": "back", "id": 1, "key": "aaaaaa"})
		if got := p.text("ada"); got != "text:First|text:Second|text:Last" {
			t.Fatal(got)
		}
	}
}

// A text that starts from a template has the words of its record filled in, as
// far as its writer may read them.
func TestFilledTemplate(t *testing.T) {
	fill := `"Copy":"ppr_ppr_from_fk","Fill":{"today":["@today"],"author":["@me"],"deal":["@about"],"owner":["deals.dea_usr_fk"]}`
	swaps := append(papers(), `"Copy":"ppr_ppr_from_fk"`, fill)
	p := paper{chatting(t, bk.Options{Now: func() time.Time { return time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC) }}, swaps...), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan for {deal}"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "{Deal} by {author}, {today}. {nothing} {} {"})
	p.do("POST", "/api/papers", `{"ppr_name":"Plan for {deal}","ppr_ppr_from_fk":1,"ppr_about":"deals/1"}`, 200)
	title := p.one("papers/2")["ppr_name"].(string)
	name := strings.TrimPrefix(title, "Plan for ")
	if strings.Contains(title, "{") || name == "" {
		t.Fatal(title)
	}
	p.about = "papers/2"
	has(t, p.text("ada"), name+" by Ada, ", "2026", "{nothing} {} {")
	// Without a record, the word stays for somebody to fill in.
	p.do("POST", "/api/papers", `{"ppr_name":"Loose","ppr_ppr_from_fk":1}`, 200)
	p.about = "papers/3"
	has(t, p.text("ada"), "{Deal} by Ada")
	p.about = "papers/1"
	has(t, p.text("ada"), "{Deal} by {author}")
	for _, bad := range []string{`["deals.nothing"]`, `["nowhere"]`, `["@you"]`} {
		if _, e := bk.Open(bk.Options{Dir: chatFiles(t, append(papers(), `"Copy":"ppr_ppr_from_fk"`, `"Copy":"ppr_ppr_from_fk","Fill":{"deal":`+bad+`}`)...)}); e == nil || !strings.Contains(e.Error(), "cannot fill in deal") {
			t.Fatal(bad, e)
		}
	}
}

// Readers of a list with published texts never get the draft, not by comparing
// and not by starting a text of their own from it.
func TestDraftStaysHome(t *testing.T) {
	dir := chatFiles(t, append(papers(`"Live":"ppr_live",`), `"Pages":["channels"]}`, `"Pages":["channels"],"Create":["papers"]}`)...)
	page := `<main source="channels" live>({{textHTML (compared "papers" 1 "live")}})({{textHTML (compared "papers" 1 "live" 1)}})</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	p := paper{chattingIn(t, dir), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "Public"})
	p.send("ada", 200, m{"do": "publish"})
	p.steps("ada", 200, m{"key": "aaaaaa", "was": "Public", "text": "Public and a draft"})
	has(t, p.page("ada", "/channels?"), "<ins> and a draft</ins>")
	has(t, p.page("cy", "/channels?"), "()()")
	for i, who := range []string{"cy", "ada"} {
		p.token = who
		p.do("POST", "/api/papers", `{"ppr_name":"Mine","ppr_ppr_from_fk":1}`, 200)
		p.about = fmt.Sprintf("papers/%d", i+2)
		if got := p.text("ada"); got != "text:Public"+[]string{"", " and a draft"}[i] {
			t.Fatal(who, got)
		}
	}
}

// Whoever takes words over sees first what the paragraph becomes, also when only
// the address of a link would change.
func TestSuggestionShowsResult(t *testing.T) {
	dir := chatFiles(t, suggesting()...)
	page := `<main source="channels" live>{{range comments "papers" 1}}[{{.root.proposal}}]{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	p := paper{chattingIn(t, dir), "papers/1"}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	bank := "Pay at [the bank](https://good.example)"
	p.steps("ada", 200, m{"key": "aaaaaa", "text": bank}, m{"key": "bbbbbb", "text": "We open in May"})
	p.say("cy", 200, "do", "post", "about", "papers/1", "passage", "aaaaaa", "was", bank, "proposal", "Pay at [the bank](https://other.example)")
	for _, month := range []string{"June", "July"} {
		p.say("cy", 200, "do", "post", "about", "papers/1", "passage", "bbbbbb", "was", "We open in May", "proposal", "We open in "+month)
	}
	two := "[Acme](https://a.example) or Bond"
	p.steps("ada", 200, m{"key": "cccccc", "text": two})
	p.say("cy", 200, "do", "post", "about", "papers/1", "passage", "cccccc", "was", two, "proposal", "Acme or [Bond](https://a.example) today")
	has(t, p.page("ada", "/channels?"), "a.example", "[Bond")
	got := p.page("ada", "/channels?")
	has(t, got, "<del>", "good", "other", "<del>May</del><ins>July</ins>")
	p.say("ada", 200, "do", "take", "id", "2")
	has(t, p.page("ada", "/channels?"), "We open in June<ins> July</ins>")
}

// A kept version loses only private words. Its keys are no telephone numbers, and
// a word at the end of one paragraph takes nothing of the next one along.
func TestEditionsStayWhole(t *testing.T) {
	dir := chatFiles(t, papers()...)
	page := `<main source="channels" live>{{textHTML (compared "papers" 1 1)}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "state.json")
	var p paper
	if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
		p = paper{chattingIn(t, dir), "papers/1"}
	} else {
		p = paper{chatting(t, bk.Options{Dir: dir, File: file}), "papers/1"}
	}
	p.token = "ada"
	p.do("POST", "/api/papers", `{"ppr_name":"Plan"}`, 200)
	p.steps("ada", 200, m{"key": "2345672345", "text": "What they said", "kind": "h2"}, m{"key": "bbbbbb", "text": "Password:"}, m{"key": "cccccc", "text": "Ask Bo"}, m{"key": "dddddd", "text": "Call 202 555 0113"})
	const whole = "h2:What they said|text:Password:|text:Ask Bo|text:Call [redacted]"
	if got := p.text("ada"); got != whole {
		t.Fatal(got)
	}
	p.send("ada", 200, m{"do": "keep", "name": "One"})
	p.steps("ada", 200, m{"key": "cccccc", "was": "Ask Bo", "text": "Ask Cy"})
	got := p.page("ada", "/channels?")
	has(t, got, "What they said", "Password:", "Call [redacted]")
	without(t, got, `data-change="gone"`, `data-change="new"`)
	p.send("ada", 200, m{"do": "back", "id": 1})
	if got := p.text("ada"); got != whole {
		t.Fatal(got)
	}
	// Versions from before kept a mark instead of such a key.
	if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
		return
	}
	b, _ := os.ReadFile(file)
	old := strings.ReplaceAll(string(b), `\"k\":\"2345672345\"`, `\"k\":\"[redacted]\"`)
	if old == string(b) {
		t.Fatal("no kept version has the key")
	}
	file = filepath.Join(t.TempDir(), "state.json")
	if e := os.WriteFile(file, []byte(old), 0o600); e != nil {
		t.Fatal(e)
	}
	p = paper{chatting(t, bk.Options{Dir: dir, File: file}), "papers/1"}
	p.token = "ada"
	p.steps("ada", 200, m{"key": "cccccc", "was": "Ask Bo", "text": "Ask Cy"})
	without(t, p.page("ada", "/channels?"), `data-change="gone"`, `data-change="new"`)
	p.send("ada", 200, m{"do": "back", "id": 1})
	if got := p.text("ada"); got != whole {
		t.Fatal(got)
	}
	// When no paragraph says the same any more, it comes back as one of its own.
	p.steps("ada", 200, m{"key": "2345672345", "was": "What they said", "text": "Said"})
	p.send("ada", 200, m{"do": "back", "id": 1})
	if got := p.text("ada"); got != whole {
		t.Fatal(got)
	}
}
