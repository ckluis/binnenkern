package binnenkern

import (
	"os"
	"strings"
	"testing"
)

// What one request reads belongs to one moment, and to what it changed itself.
func TestReadsOfOneMoment(t *testing.T) {
	url := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if url == "" {
		t.Skip("needs PostgreSQL")
	}
	a := started(t, Options{Dir: "../apps/fieldwork", DatabaseURL: url, KeepRows: -1, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}}).a
	r := a.resource("contacts")
	owner := r.field("con_usr_owner_fk").Key
	all := func(Row) bool { return true }
	had := a.state.narrowed("contacts", owner, 1.0, all, "true")
	if len(had) < 3 {
		t.Fatal(had)
	}
	// Somebody else has the first one now, and that is not saved yet.
	s := a.state.clone()
	s.edit("contacts", num(had[0]["id"]))[owner] = 2.0
	if now := s.narrowed("contacts", owner, 1.0, all, "true"); len(now) != len(had)-1 || num(now[0]["id"]) == num(had[0]["id"]) {
		t.Errorf("%d of %d, from %v", len(now), len(had), now[0]["id"])
	}
	// Or they still have it, and it no longer fits.
	s = a.state.clone()
	s.edit("contacts", num(had[0]["id"]))["role"] = "Left"
	here := func(x Row) bool { return x["role"] != "Left" }
	if now := s.narrowed("contacts", owner, 1.0, here, "t.con_role IS DISTINCT FROM $2", "Left"); len(now) != len(had)-1 || num(now[0]["id"]) == num(had[0]["id"]) {
		t.Errorf("%d of %d fit, from %v", len(now), len(had), now[0]["id"])
	}

	// Another server saved something, which this one has not read yet. It must not
	// give new records with the number of the old ones.
	ask := func() (Row, error) {
		return a.querySQL(r, "", map[string][]Field{}, Row{"from": "contacts"}, nil, "", "")
	}
	if _, e := ask(); e != nil {
		t.Fatal(e)
	}
	if _, e := a.db.Exec("UPDATE " + a.db.schema + "registry SET revision=revision+1"); e != nil {
		t.Fatal(e)
	}
	if out, e := ask(); e != conflict {
		t.Errorf("%v, %v", out, e)
	}
	if _, e := a.db.Exec("UPDATE " + a.db.schema + "registry SET revision=revision-1"); e != nil && !strings.Contains(e.Error(), "revision") {
		t.Fatal(e)
	}
}
