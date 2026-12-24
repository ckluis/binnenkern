package binnenkern

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The conversations beside a record follow the rights on that record, and a
// member always sees their own.
func TestMailboxBesideRecords(t *testing.T) {
	p := openPost(t)
	p.comes("zoe@acme.example", "ada@us.example", "One", "One", "Message-ID: <1@acme.example>")
	beside := func(user int, role, route string, id int) string {
		x := p.as(user, role).contacted(route, id)
		if x == nil {
			return "closed"
		}
		out := ""
		for _, y := range x["items"].([]Row) {
			out += fmt.Sprintf("[%v|%v|%v]", y["with"], y["subject"], y["start"])
		}
		return out
	}
	step := func(user int, pairs ...string) {
		t.Helper()
		if _, e := p.step(user, pairs...); e != nil {
			t.Fatal(pairs, e)
		}
	}
	if a := p.as(3, "plain"); a.reads("persons", 1) || !a.reads("shops", 1) {
		t.Fatal("this test needs a role that reads shops and no persons")
	}
	const all = "[zoe@acme.example|One|One]"
	for _, x := range []struct {
		user        int
		role, route string
		id          int
		want        string
	}{
		{3, "plain", "persons", 1, "closed"}, {1, "plain", "persons", 1, "closed"}, {1, "helper", "shops", 99, "closed"}, {1, "helper", "talks", 1, "closed"},
		{1, "plain", "shops", 1, all}, {3, "plain", "shops", 1, "[||]"}, {1, "helper", "persons", 1, all},
	} {
		if got := beside(x.user, x.role, x.route, x.id); got != x.want {
			t.Errorf("%d as %s sees %s beside %s/%d instead of %s", x.user, x.role, got, x.route, x.id, x.want)
		}
	}
	step(1, "do", "share", "id", "1", "share", "nothing")
	if got := beside(1, "helper", "shops", 1); got != all {
		t.Error("a member no longer sees what they closed:", got)
	}
	if got := beside(3, "helper", "shops", 1); got != "" {
		t.Error("others see what is closed:", got)
	}

	// A link by hand, and taking it away.
	p.comes("yan@else.example", "help@us.example", "Broken", "It broke", "Message-ID: <9@else.example>")
	step(1, "do", "link", "id", "1", "about", "tickets/1")
	if got := beside(1, "helper", "tickets", 1); got != all {
		t.Error("beside the linked record:", got)
	}
	step(1, "do", "link", "id", "1", "about", "")
	if got := beside(1, "helper", "tickets", 1); got != "" {
		t.Error("the link stays:", got)
	}

	// Steps without a person, for too many at once, and leaving what was taken.
	if _, e := p.step(0, "do", "done", "id", "1"); e == nil {
		t.Error("nobody in particular finishes a conversation")
	}
	if len(p.as(0, "helper").mailboxes()) != 0 {
		t.Error("nobody in particular has a mailbox")
	}
	many := "1"
	for i := range mostAtOnce {
		many += fmt.Sprint(",", i+2)
	}
	if _, e := p.step(1, "do", "done", "id", many); e == nil || !strings.Contains(e.Error(), "choose 1 to") {
		t.Error("too many at once:", e)
	}
	step(1, "do", "take", "id", "1")
	step(1, "do", "leave", "id", "1")
	if x := p.talk(1); x["usr_fk"] != nil {
		t.Error("still taken:", x)
	}

	// Whatever happens to a conversation that was put off, the day goes.
	for _, do := range []string{"done", "open"} {
		step(1, "do", "later", "id", "1", "until", "2027-01-05")
		step(1, "do", do, "id", "1")
		if x := p.talk(1); x["until"] != nil {
			t.Error(do, "keeps the day:", x)
		}
	}
	step(1, "do", "later", "id", "1", "until", "2027-01-05")
	p.comes("zoe@acme.example", "ada@us.example", "One", "Quickly", "Message-ID: <2@acme.example>", "References: <1@acme.example>")
	if x := p.talk(1); x["until"] != nil || x["unread"] != true {
		t.Error("an answer waits for the day:", x)
	}
}

// Mailboxes that could show or lose emails do not start.
func TestMailboxDefinitions(t *testing.T) {
	for name, x := range map[string][3]string{
		"open circle":     {`"Private":"box_private","Members":"members","Of":"mbr_box_fk","Who":"mbr_usr_fk","Records":{"talks":"tlk_box_fk"}`, `"Members":"members","Of":"mbr_box_fk","Who":"mbr_usr_fk","Records":{"talks":"tlk_box_fk"}`, ""},
		"outside":         {`"Records":{"talks":"tlk_box_fk"}}`, `"Records":{}}`, "private circle"},
		"no letters":      {`"talks":{"Subject":"","Body":""}`, `"persons":{"Subject":"","Body":""}`, ""},
		"other field":     {`"Ours":"tlk_ours"`, `"Ours":"tlk_state"`, "tlk_state"},
		"must be there":   {`"With":"tlk_with"`, `"With":"tlk_name"`, "tlk_name"},
		"link elsewhere":  {`"Taker":"tlk_usr_fk"`, `"Taker":"tlk_box_fk"`, "tlk_box_fk"},
		"link to nothing": {`"About":"tlk_about"`, `"About":"tlk_until"`, "tlk_until"},
		"own words":       {`"State":"tlk_state"`, `"State":"tlk_last"`, "tlk_last"},
		"open signature":  {`"Signature":"box_signature"`, `"Signature":"box_name"`, "box_name"},
		"edited by hand":  {`"Policies":{"plain":{`, `"Policies":{"plain":{"Create":["talks"],`, "by writing emails only"},
	} {
		dir := posted(t, x[0], x[1])
		a, e := Open(Options{Dir: dir, HoldSchedules: true, Mailer: &Mailer{Folder: t.TempDir(), From: "Help <help@us.example>", Incoming: helpSecret}})
		if e == nil {
			a.Close()
			t.Error(name, "starts")
		} else if os.IsNotExist(e) || !strings.Contains(e.Error(), x[2]) {
			t.Error(name, "says", e)
		}
	}
}
