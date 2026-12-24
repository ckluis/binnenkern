package binnenkern

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// boxTalk gives the helpdesk with mailboxes a place for messages.
var boxTalk = []string{
	`{"route":"runs"`, `{"route":"messages","table":"message_msg","fields":[{"name": "msg_id", "label": "id", "type": "integer", "description": "A field."},{"name": "msg_version", "label": "version", "type": "integer", "description": "A field."},{"name": "msg_about", "label": "about", "type": "string", "description": "A field.", "any": true},{"name": "msg_text", "label": "text", "type": "string", "description": "A field.", "limit": 4000, "privacy": {"class": "text", "subject": "employee", "purpose": "operations"}},{"name": "msg_usr_fk", "label": "usr_fk", "type": "integer", "description": "A field."},{"name": "msg_at", "label": "at", "type": "string", "description": "A field."},{"name": "msg_edited", "label": "edited", "type": "string", "description": "A field.", "optional": true},{"name": "msg_removed", "label": "removed", "type": "boolean", "description": "A field."},{"name": "msg_rule", "label": "rule", "type": "string", "description": "A field.", "optional": true}]},{"route":"mentions","table":"mention_mnt","fields":[{"name": "mnt_id", "label": "id", "type": "integer", "description": "A field."},{"name": "mnt_version", "label": "version", "type": "integer", "description": "A field."},{"name": "mnt_msg_fk", "label": "msg_fk", "type": "integer", "description": "A field."},{"name": "mnt_target", "label": "target", "type": "string", "description": "A field.", "any": true}]},{"route":"follows","table":"follow_flw","fields":[{"name": "flw_id", "label": "id", "type": "integer", "description": "A field."},{"name": "flw_version", "label": "version", "type": "integer", "description": "A field."},{"name": "flw_usr_fk", "label": "usr_fk", "type": "integer", "description": "A field."},{"name": "flw_about", "label": "about", "type": "string", "description": "A field.", "any": true},{"name": "flw_seen", "label": "seen", "type": "integer", "description": "A field."},{"name": "flw_muted", "label": "muted", "type": "boolean", "description": "A field."}]},{"route":"runs"`,
	`"Circles":{"boxes"`, `"Discussions":{"Messages":{"Resource":"messages","About":"msg_about","Text":"msg_text","Author":"msg_usr_fk","At":"msg_at","Edited":"msg_edited","Removed":"msg_removed","Rule":"msg_rule"},"Mentions":{"Resource":"mentions","Message":"mnt_msg_fk","Target":"mnt_target"},"Follows":{"Resource":"follows","Person":"flw_usr_fk","About":"flw_about","Seen":"flw_seen","Muted":"flw_muted"}},"Circles":{"boxes"`,
}

// An administrator sets up mailboxes. What colleagues see of one is up to the
// people in it, and they hear of whoever comes in.
func TestMailboxGuard(t *testing.T) {
	p := openPost(t, boxTalk...)
	set := func(user int, role, route string, id int, in Row) error {
		_, e := p.does(user, role, func(a *Engine) (Row, error) {
			full := a.writer()
			r := *full.resource(route)
			s := full.state.clone()
			if id > 0 {
				in[r.prefix()+"_version"] = s.find(route, id)["version"]
			}
			x, e := full.applyDocument(&s, r, id, in, true, "")
			if e == nil {
				e = p.a.commit(s)
			}
			return x, e
		})
		return e
	}
	share := func(user int, role, to string) error { return set(user, role, "boxes", 1, Row{"box_share": to}) }
	told := func(user int) string {
		var out []string
		done, e := p.a.beginDecision()
		if e != nil {
			t.Fatal(e)
		}
		defer done()
		for _, x := range p.as(user, "admin").unheard() {
			out = append(out, argString(x, "detail"))
		}
		return strings.Join(out, "\n")
	}
	if e := share(3, "admin", "everything"); e == nil || !strings.Contains(e.Error(), "Only somebody in this mailbox") {
		t.Fatal("an administrator opens a mailbox of somebody else:", e)
	}
	if e := share(0, "admin", "subject"); e == nil {
		t.Fatal("something without a person opens a mailbox")
	}
	if e := share(3, "admin", "nothing"); e != nil {
		t.Fatal(e)
	}
	holds(t, told(1), "Cem changed what colleagues see of this mailbox: nothing. Before, it was that there was contact.")
	if e := share(3, "admin", "contact"); e == nil {
		t.Fatal("and back")
	}
	if e := share(1, "admin", "everything"); e != nil {
		t.Fatal(e)
	}
	// Letting oneself in is possible, and the others hear of it.
	if e := set(3, "admin", "members", 0, Row{"mbr_box_fk": 1.0, "mbr_usr_fk": 3.0}); e != nil {
		t.Fatal(e)
	}
	holds(t, told(1), "Cem joined, and now reads everything")
	// Moving a membership is the same as making one.
	if e := set(3, "admin", "members", 4, Row{"mbr_box_fk": 1.0, "mbr_usr_fk": 2.0}); e != nil {
		t.Fatal(e)
	}
	holds(t, told(1), "Cem let Ben in")
	if e := set(3, "admin", "boxes", 1, Row{"box_address": "cem@us.example"}); e != nil {
		t.Fatal(e)
	}
	holds(t, told(1), "Cem changed the address of this mailbox")
	// A second mailbox with the same address would get a copy of everything.
	if e := set(3, "admin", "boxes", 0, Row{"box_name": "Mine", "box_address": " BEN@us.example"}); e == nil || !strings.Contains(e.Error(), "another mailbox") {
		t.Fatal(e)
	}
	// Nobody takes the message back.
	id := len(p.a.state.all("messages"))
	for _, do := range []string{"remove", "edit"} {
		if _, e := p.does(3, "admin", func(a *Engine) (Row, error) {
			return a.discuss(url.Values{"do": {do}, "id": {strconv.Itoa(id)}, "text": {"x"}})
		}); e == nil {
			t.Fatal(do, "of what happened to a mailbox")
		}
	}
}
