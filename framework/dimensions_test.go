package binnenkern_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// A line that a step makes takes what it belongs to from the record it is
// about, or else from the document. A rule does not have to name it.
func TestDimensions(t *testing.T) {
	const person = `,{"name":"%_usr_fk","label":"Person","type":"integer","description":"A.","optional":true}`
	on := func(field, prefix string) []string {
		return []string{field, strings.Replace(person, "%", prefix, 1)[1:] + "," + field}
	}
	const dimensions = `"Dimensions":{"entry_lines":{"When":[{"Field":"enl_cod_fk.cod_name","Op":"not","Values":["None"]}],"Fields":{"enl_usr_fk":{"From":{"sale_lines":"sln_usr_fk","sales":"sal_usr_fk"}}}}},`
	const start = `"Actions":{"book"`
	change := append(on(`{"name":"sal_state"`, "sal"), on(`{"name":"sln_net"`, "sln")...)
	change = append(change, on(`{"name":"enl_net"`, "enl")...)
	a, _ := bothWays(t, bk.Options{Dir: partsHouse(t, append(change, start, dimensions+start)...), DatabaseURL: os.Getenv("BK_PARTS_TEST_DATABASE"), HoldSchedules: true,
		Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	for _, name := range []string{"Bo", "Cy"} {
		a.do("POST", "/api/users", `{"usr_name":"`+name+`"}`, 200)
	}
	// Two lines with one code add up only when they belong to the same person.
	a.do("POST", "/api/sales", `{"sal_name":"Mixed","sal_usr_fk":2,"sale_lines":[{"sln_cod_fk":1,"sln_net":10},{"sln_cod_fk":1,"sln_net":5,"sln_usr_fk":3},{"sln_cod_fk":1,"sln_net":7},{"sln_cod_fk":4,"sln_net":9}]}`, 200)
	a.do("POST", "/api/actions/book", `{"id":1,"version":1}`, 200)
	entry := a.get("/api/entries/1")
	has(t, entry, `"enl_net":17,"enl_position":1`, `"enl_net":5,"enl_position":2`, `"enl_net":9,"enl_position":3`)
	if n := strings.Count(entry, `"enl_usr_fk":2`); n != 1 || strings.Count(entry, `"enl_usr_fk":3`) != 1 {
		t.Fatal("the lines belong to somebody else:", entry)
	}

	// What belongs to nobody is never added to what belongs to somebody.
	a.do("POST", "/api/sales", `{"sal_name":"Loose","sale_lines":[{"sln_cod_fk":1,"sln_net":5,"sln_usr_fk":3},{"sln_cod_fk":1,"sln_net":10},{"sln_cod_fk":1,"sln_net":2}]}`, 200)
	a.do("POST", "/api/actions/book", `{"id":2,"version":1}`, 200)
	entry = a.get("/api/entries/2")
	has(t, entry, `"enl_net":5,"enl_position":1`, `"enl_net":12,"enl_position":2`)
	if strings.Count(entry, `"enl_usr_fk":3`) != 1 {
		t.Fatal("somebody has what belongs to nobody:", entry)
	}

	for _, wrong := range [][3]string{
		{`"sales":"sal_usr_fk"`, `"sales":"sal_name"`, "cannot take enl_usr_fk from sal_name of sales"},
		{`"sales":"sal_usr_fk"`, `"shops":"sal_usr_fk"`, "cannot take"},
		{`{"enl_usr_fk":{`, `{"enl_ent_fk":{`, "need an optional link"},
		{`enl_cod_fk.cod_name`, `enl_cod_fk.cod_word`, "cannot look at"},
		{`"Op":"not"`, `"Op":"like"`, "cannot look at"},
		{`{"entry_lines":{"When"`, `{"entries":{"When"`, "need the lines of a document"},
	} {
		house := partsHouse(t, append(append([]string{}, change...), start, strings.Replace(dimensions, wrong[0], wrong[1], 1)+start)...)
		if _, e := bk.Open(bk.Options{Dir: house, File: filepath.Join(t.TempDir(), "state.json")}); e == nil || !strings.Contains(e.Error(), wrong[2]) {
			t.Fatalf("%s: %v", wrong[1], e)
		}
	}
}
