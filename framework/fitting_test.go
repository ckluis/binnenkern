package binnenkern_test

import (
	"os"
	"path/filepath"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// The best answers to a question come first, and only from what is published
// and what the reader can open.
func TestFitting(t *testing.T) {
	if os.Getenv("BK_TALK_TEST_DATABASE") != "" {
		t.Skip("the page is on files only")
	}
	dir := chatFiles(t, papers(`"Live":"ppr_live",`)...)
	page := `<main source="channels" live>{{range fitting "papers" (query "ask") 2}}[{{.ppr_name}}]{{end}}|{{range fitting "papers" (query "ask") 9 "open"}}[{{.ppr_name}}]{{end}}</main>`
	if e := os.WriteFile(filepath.Join(dir, "pages/channels/index.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	p := paper{chatting(t, bk.Options{Dir: dir}), ""}
	add := func(about, record, text string, publish bool) {
		p.token, p.about = "ada", about
		p.do("POST", "/api/papers", record, 200)
		p.steps("ada", 200, m{"key": "aaaaaa", "text": text})
		if publish {
			p.send("ada", 200, m{"do": "publish"})
		}
	}
	add("papers/1", `{"ppr_name":"Charging tablets"}`, "Clean the contacts of the dock.", true)
	add("papers/2", `{"ppr_name":"Dock on the wall"}`, "A tablet stands in it while it charges.", true)
	add("papers/3", `{"ppr_name":"Tablets that do not charge"}`, "Only a draft about charging tablets.", false)
	add("papers/4", `{"ppr_name":"Tablet charging prices","ppr_open":false}`, "What tablets cost.", true)
	add("papers/5", `{"ppr_name":"Holidays"}`, "Ask your team. One tablet stays here.", true)
	add("papers/6", `{"ppr_name":"Wall paint"}`, "Three colours for the hall. Dock doors are grey.", true)
	ask := "/channels?ask=Three+tablets+are+not+charging+in+the+dock"
	has(t, p.page("cy", ask), "[Charging tablets][Dock on the wall]|")
	without(t, p.page("cy", ask), "do not charge", "prices", "Holidays", "paint")
	has(t, p.page("bo", ask), "[Tablet charging prices]")
	without(t, p.page("bo", ask), "do not charge")
	without(t, p.page("bo", "/channels?ask=what+is+this"), "[Hol", "[Dock")

	// Nothing of a draft counts.
	p.about = "papers/5"
	p.steps("ada", 200, m{"key": "aaaaaa", "was": "Ask your team. One tablet stays here.", "text": "zebra crossing"})
	without(t, p.page("bo", "/channels?ask=zebra+crossing"), "Holidays")
}
