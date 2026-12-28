package binnenkern_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// The documents and canvases of a forgotten person are emptied, and the name
// leaves every other one. Set BK_TALK_TEST_DATABASE to repeat it on PostgreSQL.
func TestForgottenNameLeavesTheTexts(t *testing.T) {
	forget := `"Actions":{"wipe":{"Description":"Forget.","Resource":"deals","Forgets":{"Fields":["dea_name"]}}},"Policies":{"maker":{"Actions":["wipe"],`
	for _, keep := range []int{0, -1} {
		if keep < 0 && os.Getenv("BK_TALK_TEST_DATABASE") != "" {
			break // One database, one round. The lists stay outside there.
		}
		o := bk.Options{KeepRows: keep}
		if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
			o.KeepRows = -1
		}
		a := chatting(t, o, boards(`"Policies":{"maker":{`, forget)...)
		a.token = "ada"
		a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_name":"Zoë Quill"}`, 200)
		a.do("POST", "/api/deals", `{"dea_name":"Max Ohm","dea_usr_fk":1}`, 200)
		for _, name := range []string{"Shortlist with Zoë Quill", "Private words"} {
			about := "null"
			if name == "Private words" {
				about = `"deals/1"`
			}
			a.do("POST", "/api/papers", fmt.Sprintf(`{"ppr_name":%q,"ppr_about":%s}`, name, about), 200)
			a.do("POST", "/api/boards", fmt.Sprintf(`{"brd_name":%q,"brd_about":%s}`, name, about), 200)
		}
		text := "Ask zoë\nQUILL, not Zoë Quillson or Max Ohm"
		for i := 1; i <= 2; i++ {
			p := paper{a, fmt.Sprintf("papers/%d", i)}
			p.steps("ada", 200, m{"key": "aaaaaa", "text": text})
			p.send("ada", 200, m{"do": "keep", "name": "Zoë Quill first"})
			board{a, fmt.Sprintf("boards/%d", i)}.draw("ada", 200, m{"key": "aaaaaa", "kind": "note", "text": text, "x": 0, "y": 0, "w": 100, "h": 100}, m{"key": "bbbbbb", "kind": "record", "record": "deals/1", "x": 200, "y": 0, "w": 100, "h": 100})
		}
		a.token = "ada"
		a.do("PATCH", "/api/boards/1", `{"brd_version":2,"brd_name":"Shortlist"}`, 200)
		a.say("ada", 200, "about", "deals/2", "text", "Better than Zoë Quill?")
		// What was said and done elsewhere stays as it is.
		told := func() (out []string) {
			t.Helper()
			var x struct {
				Events []struct {
					Kind string
					ID   int
					Text string
				}
			}
			token := a.token
			a.token = "root"
			if e := json.Unmarshal([]byte(a.get("/api/snapshot")), &x); e != nil {
				t.Fatal(e)
			}
			a.token = token
			for _, y := range x.Events {
				if y.Kind == "deals" && y.ID == 2 && y.Text != "" {
					out = append(out, y.Text)
				}
			}
			return
		}
		before := told()
		a.do("POST", "/api/actions/wipe", `{"id":1,"version":2}`, 200)
		if after := told(); len(before) == 0 || !slices.Equal(before, after) {
			t.Fatal(before, after)
		}

		a.token = "root"
		all := a.get("/api/snapshot")
		a.token = "ada"
		for _, path := range []string{"/api/papers", "/api/boards", "/api/texts?about=papers/1", "/api/texts?about=papers/2", "/api/canvas?about=boards/1", "/api/canvas?about=boards/2", "/deals/2", "/api/deals"} {
			all += a.get(path)
		}
		if low := strings.ToLower(strings.ReplaceAll(all, "Zoë Quillson", "")); strings.Contains(low, "quill") || strings.Contains(low, "private words") {
			i := max(strings.Index(low, "quill"), strings.Index(low, "private words"))
			t.Fatal(low[max(0, i-300):min(len(low), i+100)])
		}
		if url := os.Getenv("BK_TALK_TEST_DATABASE"); url != "" {
			db, e := sql.Open("pgx", url)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			for _, table := range []string{"record_changes", "commits", "history", "piece_pie", "block_blk", "edition_edi", "message_msg", "paper_ppr", "board_brd"} {
				// The schema of the application comes from the catalog.
				var name string
				if e := db.QueryRow("SELECT quote_ident(schemaname)||'.'||quote_ident(tablename) FROM pg_tables WHERE tablename=$1", table).Scan(&name); e != nil {
					t.Fatal(table, e)
				}
				var left string
				if e := db.QueryRow("SELECT coalesce(string_agg(x::text,' '),'') FROM " + name + " x WHERE replace(x::text,'Quillson','') ~* 'quill|private words'").Scan(&left); e != nil || left != "" {
					t.Error(table, left, e)
				}
			}
		}
		has(t, paper{a, "papers/1"}.text("ada"), "Ask [removed], not Zoë Quillson or Max Ohm")
		has(t, board{a, "boards/1"}.seen("ada"), "Ask [removed], not Zoë Quillson or Max Ohm", "Removed 1")
		if left := (paper{a, "papers/2"}).text("ada") + (board{a, "boards/2"}).seen("ada"); left != "" {
			t.Fatal(left)
		}
		has(t, a.get("/api/papers"), "Shortlist with [removed]", "Removed 2")
		has(t, a.get("/deals/2"), "Better than [removed]?")
	}
}

// A name that somebody else has as well stays in the texts until nobody has it.
func TestForgottenNameOfTwoPeople(t *testing.T) {
	forget := `"Actions":{"wipe":{"Description":"Forget.","Resource":"deals","Forgets":{"Fields":["dea_name"]}}},"Policies":{"maker":{"Actions":["wipe"],`
	a := chatting(t, bk.Options{}, append(papers(), `"Policies":{"maker":{`, forget)...)
	a.token = "ada"
	a.do("PATCH", "/api/deals/1", `{"dea_version":1,"dea_name":"Max Ohm"}`, 200)
	a.do("POST", "/api/deals", `{"dea_name":"Max Ohm","dea_usr_fk":1}`, 200)
	a.do("POST", "/api/papers", `{"ppr_name":"List"}`, 200)
	p := paper{a, "papers/1"}
	p.steps("ada", 200, m{"key": "aaaaaa", "text": "Max Ohm"})
	a.do("POST", "/api/actions/wipe", `{"id":1,"version":2}`, 200)
	if got := p.text("ada"); got != "text:Max Ohm" {
		t.Fatal(got)
	}
	a.do("POST", "/api/actions/wipe", `{"id":2,"version":1}`, 200)
	if got := p.text("ada"); got != "text:[removed]" {
		t.Fatal(got)
	}
}
