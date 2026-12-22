package binnenkern

import (
	"os"
	"path/filepath"
	"testing"
)

// The parts that make records of different people and kinds work together.
func TestRecordsThatPointAnywhere(t *testing.T) {
	const page = `<main live>{{with linked "tickets/1"}}{{.number}} {{.title}} {{.href}}{{end}}[{{with linked "tickets/99"}}no{{end}}][{{with linked "nothing"}}no{{end}}]` +
		`{{share 1 3}} {{share 0 0}} {{average (where (rows "tickets") "tic_name" "eq" "Lamp") "tic_answer_hours"}} {{lower "ABC"}} {{len (related "tsk_about" "tickets/1")}} {{len (related "tsk_about" "shops/1")}}</main>`
	const tasks = `{"route":"tasks","table":"task_tsk","fields":[{"name":"tsk_id","label":"Id","type":"integer","description":"A field."},{"name":"tsk_version","label":"Version","type":"integer","description":"A field."},` +
		`{"name":"tsk_name","label":"Name","type":"string","description":"A field."},{"name":"tsk_about","label":"About","type":"string","description":"A field.","any":true,"optional":true},` +
		`{"name":"tsk_usr_fk","label":"Person","type":"integer","description":"A field."},{"name":"tsk_tic_fk","label":"Ticket","type":"integer","description":"A field.","optional":true},` +
		`{"name":"tsk_tsk_same_fk","label":"Same as","type":"integer","description":"A field.","optional":true,"differs":"tsk_id"}]},{"route":"files",`
	dir := helpdesk(t, `{"route":"files",`, tasks,
		`"Actions":{`, `"Actions":{"take":{"Description":"Take it.","Resource":"tickets","Set":{"tic_usr_fk":"$me"}},"visit":{"Description":"Visit them.","Resource":"tickets","Creates":{"Create":"tasks","Values":{"tsk_name":"Visit for {tic_name}","tsk_usr_fk":"$me","tsk_about":""}}},`+
			`"same":{"Description":"Same.","Resource":"tasks","Inputs":["tsk_tsk_same_fk"],"Choices":{"tsk_tsk_same_fk":{"First":true}}},`,
		`"tsk_about":""`, `"tsk_tic_fk":"$tic_id"`)
	if e := os.WriteFile(filepath.Join(dir, "pages/parts.html"), []byte(page), 0o600); e != nil {
		t.Fatal(e)
	}
	a, e := Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{{Login: "ben", User: 2, Role: "admin", Secret: "ben"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := &desk{t, a}
	d.post("ben", "/api/tickets", `{"tic_name":"Lamp","tic_usr_fk":1}`, 200)
	// A blank choice on a form leaves the usual value.
	d.form("ben", "/actions/tickets", 200, "tic_name", "Door", "tic_lvl_fk", "", "tic_priority", "")
	if x := a.state.find("tickets", 2); num(x["lvl_fk"]) != 1 || x["priority"] != "Low" {
		t.Fatal(x)
	}
	d.post("ben", "/api/actions/take", `{"id":2,"version":1}`, 200)
	if x := a.state.find("tickets", 2); num(x["usr_fk"]) != 2 {
		t.Fatal("somebody else took it: ", x)
	}
	// Ben can work on a ticket that Ada looks after.
	d.post("ben", "/api/actions/visit", `{"id":1,"version":1}`, 200)
	if x := a.state.find("tasks", 1); x["name"] != "Visit for Lamp" || num(x["usr_fk"]) != 2 || num(x["tic_fk"]) != 1 {
		t.Fatal(x)
	}
	d.post("ben", "/api/tasks", `{"tsk_name":"Call","tsk_usr_fk":2,"tsk_about":"tickets/1"}`, 200)
	d.post("ben", "/api/tasks", `{"tsk_name":"Call","tsk_usr_fk":2,"tsk_about":"tickets/99"}`, 422)
	d.post("ben", "/api/tasks", `{"tsk_name":"Call","tsk_usr_fk":2,"tsk_about":"elsewhere/1"}`, 422)
	holds(t, d.get("ben", "/parts", 200), "25", "TIC-1 Lamp /tickets/1[][]", " 8 abc 1 0")
	// A record is never the same as itself.
	holds(t, d.post("ben", "/api/actions/same", `{"id":1,"version":1,"tsk_tsk_same_fk":1}`, 422), "Same as")
	d.post("ben", "/api/actions/same", `{"id":1,"version":1,"tsk_tsk_same_fk":2}`, 200)
}

func TestTextsNameFields(t *testing.T) {
	for text, want := range map[string]string{`"Visit {tic_other}"`: "tic_other", `"Visit {tic_from}"`: "tic_from"} {
		_, e := Open(Options{Dir: helpdesk(t, `"Set":{"tic_late":true}`, `"Set":{"tic_late":true},"Creates":{"Create":"tickets","Values":{"tic_name":`+text+`}}`), CheckOnly: true})
		if e == nil {
			t.Errorf("%s is accepted", want)
		}
	}
}

func TestOpeningHoursEndAfterTheyStart(t *testing.T) {
	a, e := Open(Options{Dir: helpdesk(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []Identity{{Login: "ben", User: 2, Role: "admin", Secret: "ben"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := &desk{t, a}
	holds(t, d.post("ben", "/api/times", `{"tms_name":"Night","openings":[{"opn_day":"Monday","opn_from":"13:00","opn_to":"12:00"}]}`, 422), "later than")
	d.post("ben", "/api/times", `{"tms_name":"Night","openings":[{"opn_day":"Monday","opn_from":"12:00","opn_to":"13:00"}]}`, 200)
}
