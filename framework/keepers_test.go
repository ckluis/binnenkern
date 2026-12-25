package binnenkern_test

import (
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// Whoever looks after a private group is in it, and nobody takes it from them.
func TestKeeperInside(t *testing.T) {
	const keeper = `"Keepers":{"channels":{"Person":"chn_usr_fk","Inside":true,"Explanation":"Ask whoever looks after it."}},"Discussions":{`
	change := []string{`"Discussions":{`, keeper,
		`{"name":"chn_archived"`, `{"name":"chn_usr_fk","label":"keeper","type":"integer","description":"A field.","optional":true},{"name":"chn_archived"`}
	a := chatting(t, bk.Options{}, change...)
	set := func(who, values string, want int) string {
		t.Helper()
		a.token = who
		row := a.get("/api/channels/1")
		version := strings.SplitN(strings.SplitN(row, `"chn_version":`, 2)[1], ",", 2)[0]
		return a.do("PATCH", "/api/channels/1", `{"chn_version":`+strings.TrimRight(version, "}\n")+`,`+values+`}`, want)
	}
	a.token = "root"
	a.do("POST", "/api/channels", `{"chn_name":"Bo and co","chn_private":true,"chn_usr_fk":2}`, 200)
	set("bo", `"chn_name":"Bo and friends"`, 200) // came in as the one who looks after it
	has(t, set("root", `"chn_usr_fk":5`, 403), "passes it on")
	has(t, set("bo", `"chn_usr_fk":1`, 403), "has to be in it")
	set("bo", `"chn_usr_fk":5`, 200)
	has(t, set("bo", `"chn_usr_fk":2`, 403), "Ask whoever")
	set("root", `"chn_usr_fk":2`, 200)

	// Once they are out, an administrator decides again.
	a.say("bo", 200, "do", "leave", "about", "channels/1")
	set("root", `"chn_usr_fk":5`, 200)

	change[1] = strings.Replace(keeper, `"channels":{"Person":"chn_usr_fk"`, `"deals":{"Person":"dea_usr_fk"`, 1)
	if _, e := bk.Open(bk.Options{Dir: chatFiles(t, change...)}); e == nil || !strings.Contains(e.Error(), "inside a circle") {
		t.Fatal(e)
	}
}
