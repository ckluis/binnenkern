package binnenkern

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// In a state that is partly editable people change what is not frozen, and
// actions change the rest.
func TestPartlyEditable(t *testing.T) {
	life := func(partly string) string {
		return `"Lifecycles":{"thg_status":{"Resource":"things","Allowed":{"":["Draft","Used"],"Draft":["Used"],"Used":["Gone"]},"Via":{"Gone":"sell"},"ActionOnly":true,"Editable":["Draft"],"Partly":["` + partly + `"],"Frozen":["thg_price","thg_start"]}},"Spreads":{"parts"`
	}
	open := func(partly string) (*Engine, error) {
		dir := machines(t, `"Spreads":{"parts"`, life(partly), `"Actions":{`, `"Actions":{"reprice":{"Description":"Change the price.","Resource":"things","Scope":"here","Inputs":["thg_price"]},`)
		os.WriteFile(filepath.Join(dir, "pages/things/index.html"), []byte(`<main source="things" live>{{range .rows}}{{thg_name}}: {{editable "things" .thg_id}} {{fixed "things" .thg_id "thg_price"}} {{fixed "things" .thg_id "thg_months"}}; {{end}}</main>`), 0o600)
		return Open(Options{Dir: dir, File: filepath.Join(t.TempDir(), "s.json"), HoldSchedules: true, Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	}
	for _, wrong := range []string{"Draft", "Lost"} {
		if _, e := open(wrong); e == nil || !strings.Contains(e.Error(), "partly editable") {
			t.Fatal(wrong, e)
		}
	}
	a, e := open("Used")
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	patch := func(more string, want int) string {
		t.Helper()
		s, _ := d.send("boss", "PATCH", "/api/things/1", "application/json", strings.NewReader(fmt.Sprintf(`{"thg_version":%d,%s}`, num(a.state.find("things", 1)["version"]), more)), want)
		return s
	}
	do := func(action, more string, want int) {
		t.Helper()
		d.post("boss", "/api/actions/"+action, fmt.Sprintf(`{"id":1,"version":%d%s}`, num(a.state.find("things", 1)["version"]), more), want)
	}
	d.post("boss", "/api/things", `{"thg_name":"Press","thg_price":1200}`, 200)
	d.post("boss", "/api/things", `{"thg_name":"Saw","thg_price":1200,"thg_status":"Draft"}`, 200)
	holds(t, d.get("boss", "/things", 200), "Press: true true false", "Saw: true false false")
	patch(`"thg_months":6`, 200)
	holds(t, patch(`"thg_price":5`, 422), "fixed")
	patch(`"thg_status":"Gone"`, 422)
	do("reprice", `,"thg_price":900`, 200)
	do("sell", `,"enx_date":"2026-12-22"`, 200)
	patch(`"thg_months":7`, 422)
	holds(t, d.get("boss", "/things", 200), "Press: false false false")
}
