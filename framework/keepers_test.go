package binnenkern_test

import (
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const keeper = `"Keepers":{"channels":{"Person":"chn_usr_fk","Inside":true,"Explanation":"Ask whoever looks after it."}},"Discussions":{`

func changesChannel(t *testing.T, a chat) func(who, values string, want int) string {
	return func(who, values string, want int) string {
		t.Helper()
		a.token = who
		row := a.get("/api/channels/1")
		version := strings.SplitN(strings.SplitN(row, `"chn_version":`, 2)[1], ",", 2)[0]
		return a.do("PATCH", "/api/channels/1", `{"chn_version":`+strings.TrimRight(version, "}\n")+`,`+values+`}`, want)
	}
}

// Whoever looks after a private group is in it, and nobody takes it from them.
func TestKeeperInside(t *testing.T) {
	change := []string{`"Discussions":{`, keeper,
		`{"name":"chn_archived"`, `{"name":"chn_usr_fk","label":"keeper","type":"integer","description":"A field.","optional":true},{"name":"chn_archived"`}
	a := chatting(t, bk.Options{}, change...)
	set := changesChannel(t, a)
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

// Whoever was taken out finds the settings as they were when they are back.
func TestKeeperTakenOver(t *testing.T) {
	before := []string{`"Discussions":{`, strings.Replace(keeper, `"Inside":true`, `"Inside":true,"Before":"chn_usr_was_fk"`, 1),
		`{"name":"chn_archived"`, `{"name":"chn_usr_fk","label":"keeper","type":"integer","description":"A field.","optional":true},{"name":"chn_usr_was_fk","label":"before","type":"integer","description":"A field.","optional":true,"ref":"users"},{"name":"chn_archived"`}
	a := chatting(t, bk.Options{}, before...)
	set := changesChannel(t, a)
	a.token = "root"
	a.do("POST", "/api/channels", `{"chn_name":"Bo and co","chn_private":true,"chn_usr_fk":2}`, 200)
	has(t, set("root", `"chn_usr_was_fk":2`, 403), "follows by itself")
	a.say("root", 200, "do", "invite", "about", "channels/1", "person", "1")
	a.say("bo", 200, "do", "leave", "about", "channels/1")
	set("root", `"chn_usr_fk":1`, 200)
	a.token = "bo"
	a.do("GET", "/api/channels/1", "", 404) // out is out
	a.say("root", 200, "do", "invite", "about", "channels/1", "person", "2")
	set("bo", `"chn_name":"Still ours"`, 200)
	has(t, set("bo", `"chn_usr_was_fk":null`, 403), "follows by itself")
	set("bo", `"chn_usr_fk":2`, 200)
	has(t, set("root", `"chn_usr_fk":1`, 403), "passes it on")
	has(t, a.get("/api/channels/1"), `"chn_usr_was_fk":null`)
	// Whoever passes it on by choice does not keep a hand in it.
	set("bo", `"chn_usr_fk":1`, 200)
	has(t, set("bo", `"chn_name":"Mine"`, 403), "Ask whoever")
}
