package binnenkern_test

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// put sets one value deep inside the rules of an application, given as JSON.
func put(t *testing.T, file, path, value string) {
	t.Helper()
	b, e := os.ReadFile(file)
	var rules map[string]any
	if e == nil {
		e = json.Unmarshal(b, &rules)
	}
	var v any
	if e == nil {
		e = json.Unmarshal([]byte(value), &v)
	}
	if e != nil {
		t.Fatal(e)
	}
	at, names := rules, strings.Split(path, "/")
	for _, name := range names[:len(names)-1] {
		next, ok := at[name].(map[string]any)
		if !ok {
			next = map[string]any{}
			at[name] = next
		}
		at = next
	}
	at[names[len(names)-1]] = v
	if b, e = json.Marshal(rules); e == nil {
		e = os.WriteFile(file, b, 0600)
	}
	if e != nil {
		t.Fatal(e)
	}
}

// Rules that contradict each other or the model stop the application at the
// start, with words that name what is wrong.
func TestWrongRulesStopTheStart(t *testing.T) {
	fieldwork := func(t *testing.T) string {
		dir := t.TempDir()
		if e := os.CopyFS(dir, os.DirFS("../apps/fieldwork")); e != nil {
			t.Fatal(e)
		}
		return dir
	}
	desk := func(t *testing.T) string { return waiting(t, nil) }
	for _, x := range []struct {
		app         func(*testing.T) string
		path, value string
		want        string
	}{
		{desk, "Lifecycles/sor_status/Frozen", `["sor_nothing"]`, "invalid frozen field sor_nothing"},
		{desk, "Lifecycles/sor_status/Frozen", `["sor_status"]`, "invalid frozen field sor_status"},
		{desk, "Lifecycles/sor_status/Fixed", `{"Lost":{"sor_name":"x"}}`, "unknown state Lost"},
		{desk, "Lifecycles/sor_status/Required", `{"Lost":["sor_name"]}`, "unknown required state Lost"},
		{desk, "Lifecycles/sor_status/Required", `{"Draft":["sor_nothing"]}`, "unknown required field sor_nothing"},
		{desk, "Inbox/Marks/Resource", `"nothing"`, "inbox marks need a resource and people"},
		{talking, "Discussions/Owners", `{"orders":"sor_date"}`, `invalid owner "sor_date"`},
		{talking, "Discussions/Owners", `{"nothing":"sor_usr_fk"}`, `invalid owner "sor_usr_fk"`},
		{desk, "Inbox/Marks/Person", `"ibm_item"`, `for inbox marks`},
		{desk, "Inbox/Marks/Until", `"ibm_read"`, `for inbox marks`},
		{fieldwork, "Rollup/Phase/Stop", `["closedWon"]`, `invalid inactive phase closedWon`},
		{fieldwork, "Rollup/Phase/Stop", `["gone"]`, `invalid inactive phase gone`},
		{fieldwork, "Views/contacts/mail", `[{"Field":"con_email","Op":"eq","Values":["a@b.example"]}]`, `protected view predicate con_email`},
		{fieldwork, "Policies/success", `{"Owner":{"accounts":"acc_usr_success_fk","tasks":"tsk_usr_owner_fk"},"Shared":["users"],"Actions":["accept_handoff","complete_task"],"Queue":{"tasks":{"Field":"tsk_handoff","Value":"nothing","Assignee":"tsk_usr_success_fk"}}}`, `invalid queue on tasks`},
		{fieldwork, "Policies/success", `{"Owner":{"accounts":"acc_usr_success_fk","tasks":"tsk_usr_owner_fk"},"Shared":["users"],"Actions":["accept_handoff","complete_task"],"Queue":{"tasks":{"Field":"tsk_handoff","Value":"pending","Assignee":"tsk_name"}}}`, `invalid queue on tasks`},
		{fieldwork, "Policies/success", `{"Owner":{"accounts":"acc_usr_success_fk","tasks":"tsk_usr_owner_fk"},"Shared":["users"],"Actions":["accept_handoff","complete_task"],"Queue":{"tasks":{"Field":"tsk_nothing","Value":"pending","Assignee":"tsk_usr_success_fk"}}}`, `invalid queue on tasks`},
		{fieldwork, "name", `""`, "missing app name or resources"},
		{fieldwork, "Reports/empty", `{"Description":"Nothing","Collections":{}}`, "invalid report empty"},
		{fieldwork, "Stewards/action:win_deal/Status", `"maybe"`, "invalid stewardship for action:win_deal"},
		{fieldwork, "Stewards/action:win_deal/Owner", `""`, "invalid stewardship for action:win_deal"},
		{fieldwork, "Budgets/action:win_deal", `{"P95MS":0,"ErrorBPS":0}`, "invalid performance budget"},
		{fieldwork, "Topics", `[{"Title":"Lost","Terms":["lost it"],"Answer":"x","Resource":"opportunities","Scope":"nowhere","Link":"/opportunities"}]`, "invalid help scope for Lost"},
		{fieldwork, "Policies/executive", `{"Shared":["users","accounts","opportunities","quotas"],"Reports":["forecast","renewals"],"Only":{"opportunities":"won"},"Hidden":{"opportunities":["opp_stage"]}}`, "hidden opp_stage"},
		{fieldwork, "Policies/executive", `{"Shared":["users","accounts","opportunities","quotas"],"Reports":["forecast","renewals"],"Only":{"opportunities":"soon"}}`, "depends on the day"},
	} {
		t.Run(x.want, func(t *testing.T) {
			dir := x.app(t)
			put(t, filepath.Join(dir, "app.json"), x.path, x.value)
			a, e := bk.Open(bk.Options{Dir: dir})
			if e == nil {
				a.Close()
				t.Fatal("it starts")
			}
			if !strings.Contains(e.Error(), x.want) {
				t.Fatal(e)
			}
		})
	}
	// The same for the fields of a record.
	for _, x := range [][2]string{
		{`"limit":-1`, "invalid length on opp_name"},
		{`"minimum":5`, "invalid numeric constraints on opp_name"},
		{`"any":true,"unique":true`, "invalid link to any record opp_name"},
	} {
		dir := fieldwork(t)
		file := filepath.Join(dir, "registry.json")
		b, e := os.ReadFile(file)
		var model []map[string]any
		if e == nil {
			e = json.Unmarshal(b, &model)
		}
		more := map[string]any{}
		if e == nil {
			e = json.Unmarshal([]byte("{"+x[0]+"}"), &more)
		}
		for _, r := range model {
			for _, f := range r["fields"].([]any) {
				if f := f.(map[string]any); f["name"] == "opp_name" {
					maps.Copy(f, more)
				}
			}
		}
		if e == nil {
			b, e = json.Marshal(model)
		}
		if e == nil {
			e = os.WriteFile(file, b, 0600)
		}
		if e != nil {
			t.Fatal(e)
		}
		if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			a.Close()
			t.Errorf("starts with %s", x[0])
		} else if !strings.Contains(e.Error(), x[1]) {
			t.Errorf("%v, want %s", e, x[1])
		}
	}
	for want, o := range map[string]bk.Options{
		"tenant requires":                   {Tenant: "acme"},
		"replay access requires":            {Identities: []bk.Identity{{Login: "x", User: 1, Role: "rep", Secret: "x", Replay: true}}},
		"invalid automation binding":        {Identities: []bk.Identity{{Login: "x", User: 1, Role: "rep", Secret: "x", Automation: &bk.Automation{Name: "helper"}}}},
		"privacy protection requires":       {PrivacyKey: []byte("short")},
		"set an editor password when":       {ReaderToken: "x"},
		"run restore reconciliation offlin": {ReplayPrivacy: true},
	} {
		o.Dir = "../apps/fieldwork"
		a, e := bk.Open(o)
		if e == nil {
			a.Close()
			t.Errorf("starts without: %s", want)
		} else if !strings.Contains(e.Error(), want) {
			t.Errorf("%v, want %s", e, want)
		}
	}
}

// The list of rights says what a role gained and lost, and every mistake in the
// rules of the closed dates, roles and actions shows in it.
func TestRights(t *testing.T) {
	dir := waiting(t, nil)
	file := filepath.Join(dir, "app.json")
	list := func() *bk.Engine {
		a, e := bk.Open(bk.Options{Dir: dir, CheckOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	a := list()
	saved := strings.Join(a.Rights(), "\n")
	a.Close()
	has(t, saved, "role seller ", "action confirm_order needs another person than sor_usr_fk", "state sor_status goes from Draft to ")
	before, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	if a = list(); true {
		changes, e := a.CompareRights(strings.NewReader("# what everybody may do\n\n" + saved + "\nrole ghost runs everything\n"))
		if e != nil || strings.Join(changes, "\n") != "- role ghost runs everything" {
			t.Fatal(changes, e)
		}
		a.Close()
	}
	all, e := bk.Mistakes(dir, nil)
	if e != nil || len(all) < 5 {
		t.Fatal(len(all), e)
	}
	none, e := bk.Mistakes(dir, before)
	if e != nil || len(none) != 0 {
		t.Fatal(none, e)
	}
	for _, m := range all {
		if m.Kind == "reaction" {
			continue
		}
		text, e := m.Rules()
		if e == nil {
			e = os.WriteFile(file, text, 0600)
		}
		if e != nil {
			t.Fatal(e)
		}
		a, e := bk.Open(bk.Options{Dir: dir, CheckOnly: true})
		if e != nil {
			continue
		}
		changes, e := a.CompareRights(strings.NewReader(saved))
		a.Close()
		if e != nil || len(changes) == 0 {
			t.Errorf("%s: %s is not in the list", m.Kind, m.Name)
		}
	}
	os.WriteFile(file, before, 0600)
	put(t, file, "Actions/confirm_order/DifferentFrom", `""`)
	some, e := bk.Mistakes(dir, before)
	if e != nil || len(some) == 0 || len(some) >= len(all) {
		t.Fatal(len(some), len(all), e)
	}
	for _, m := range some {
		has(t, m.Name, "confirm_order")
	}
}

// A page shows an edited component on the next request, and roles share what
// they see only while the words for it stay the same.
func TestSharedPartsFollowChanges(t *testing.T) {
	dir := roleApp(t, map[string]any{"Pages": []string{"orders", "desk"}, "Hidden": map[string]any{"products": []string{}}})
	os.MkdirAll(filepath.Join(dir, "components"), 0700)
	write := func(name, text string) {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write("components/note-card.html", `{{define "note-card"}}first {{template "note-line" .}}{{end}}`)
	write("components/note-line.html", `{{define "note-line"}}line one{{end}}`)
	write("pages/orders/index.html", `<main source="orders" live>{{template "note-card" .}}</main>`)
	a := open(t, bk.Options{Dir: dir, Identities: []bk.Identity{{Login: "sell", User: 1, Role: "seller", Secret: "sell"}}})
	a.token = "sell"
	has(t, a.get("/orders"), "first line one")
	write("components/note-line.html", `{{define "note-line"}}line two, changed{{end}}`)
	has(t, a.get("/orders"), "first line two, changed")
	// What a page defines itself goes before a component of that name.
	write("pages/orders/index.html", `{{define "note-line"}}own line{{end}}<main source="orders" live>{{template "note-card" .}}</main>`)
	has(t, a.get("/orders"), "first own line")
	write("pages/orders/index.html", `<main source="orders" live>{{template "note-card" .}}</main>`)
	has(t, a.get("/orders"), "first line two, changed")
	r := httptest.NewRequest("GET", "http://localhost/entries", nil)
	r.Header.Set("Authorization", "Bearer sell")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code == 200 && strings.Contains(w.Body.String(), "all entries") {
		t.Fatal("a page the role may not open")
	}
}
