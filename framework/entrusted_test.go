package binnenkern

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// entrusted is a bakery that also bakes from what its customers bring. Flour can
// belong to somebody, and what goes back follows the number of cakes.
func entrusted(t *testing.T, change ...string) string {
	t.Helper()
	const more = `"description":"A field."`
	return bakery(t, append([]string{
		`{"name":"goo_least",`, `{"name":"goo_usr_fk","label":"Belongs to","type":"integer",` + more + `,"optional":true,"rests":"goo_stock"},{"name":"goo_given","label":"Given","type":"boolean",` + more + `,"default":false},{"name":"goo_least",`,
		`{"name":"bat_quantity",`, `{"name":"bat_usr_fk","label":"For","type":"integer",` + more + `,"optional":true},{"name":"bat_quantity",`,
		`{"name":"ing_goo_fk","label":"` + label("goo_fk") + `","type":"integer",` + more, `{"name":"ing_usr_fk","label":"For","type":"integer",` + more + `,"optional":true,"derived":true,"follows":"ing_bat_fk.bat_usr_fk"},{"name":"ing_goo_fk","label":"Part","type":"integer",` + more + `,"agrees":{"ing_usr_fk":"goo_usr_fk"},"common":true`,
		`{"name":"ret_bat_fk",`, `{"name":"ret_units","label":"Units","type":"number",` + more + `,"default":0,"minimum":0},{"name":"ret_bat_fk",`,
		`"Resource":"batches","Creates":{"Create":"returns"`, `"Resource":"batches","Inputs":["ret_units"],"Suggest":{"ret_units":"$bat_quantity"},"Creates":{"Create":"returns"`,
		`"Most":"$ing_used","Values":{"rtl_ing_fk":"$ing_id","rtl_quantity":"$ing_spare"}`, `"Follows":["ret_units"],"Most":"$ing_needed","Values":{"rtl_ing_fk":"$ing_id","rtl_quantity":"= max(up(ing_per * ret_units) - ing_used, 0)"}`,
		`"Made":"goo_made"`, `"Made":"goo_made","Given":"goo_given"`,
	}, change...)...)
}

func TestEntrustedIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`,"agrees":{"ing_usr_fk":"goo_usr_fk"},"common":true`, `,"common":true`, "nothing to have in common"},
		{`"rests":"goo_stock"`, `"rests":"goo_name"`, "cannot wait for goo_name"},
		{`"rests":"goo_stock"`, `"rests":"goo_nothing"`, "cannot wait for goo_nothing"},
		{`"Given":"goo_given"`, `"Given":"goo_least"`, "what customers bring"},
		{`"Follows":["ret_units"]`, `"Follows":["ret_name"]`, "give_back"},
		{`"Inputs":["ret_units"],"Suggest":{"ret_units":"$bat_quantity"}`, `"Inputs":[]`, "give_back"},
	} {
		a, e := Open(Options{Dir: entrusted(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
		}
		if e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

func TestEntrusted(t *testing.T) {
	a, e := Open(Options{Dir: entrusted(t), File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC) },
		Identities: []Identity{{Login: "boss", User: 1, Role: "admin", Secret: "boss"}}})
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	d := desk{t, a}
	patch := func(path, body string, want int) string {
		t.Helper()
		var x Row
		json.Unmarshal([]byte(d.get("boss", path, 200)), &x)
		for k, v := range x {
			if strings.HasSuffix(k, "_version") {
				body = fmt.Sprintf(`{%q:%v,%s`, k, v, body[1:])
			}
		}
		out, _ := d.send("boss", "PATCH", path, "application/json", strings.NewReader(body), want)
		return out
	}

	d.post("boss", "/api/users", `{"usr_name":"Ben"}`, 200)

	// Somebody's goods cannot get another owner while they are here.
	holds(t, patch("/api/goods/3", `{"goo_usr_fk":2}`, 422), "Belongs to can change once this is zero")
	patch("/api/goods/3", `{"goo_stock":0}`, 200)
	patch("/api/goods/3", `{"goo_usr_fk":2,"goo_given":true}`, 200)

	// They go into work for their owner only, next to what belongs to nobody.
	const batch = `{"bat_name":"Bread","bat_goo_made_fk":2,"bat_rcp_fk":2,"bat_quantity":4%s}`
	holds(t, d.post("boss", "/api/batches", fmt.Sprintf(batch, ``), 422), "Flour has another for")
	holds(t, d.post("boss", "/api/batches", fmt.Sprintf(batch, `,"bat_usr_fk":1`), 422), "Flour has another for")
	d.post("boss", "/api/batches", fmt.Sprintf(batch, `,"bat_usr_fk":2`), 200)
	holds(t, patch("/api/batches/1", `{"bat_usr_fk":1}`, 422), "Flour has another for")

	// The amounts follow the units that a person enters, up to what is asked.
	version := func() string {
		var x Row
		json.Unmarshal([]byte(d.get("boss", "/api/batches/1", 200)), &x)
		return fmt.Sprint(x["bat_version"])
	}
	quantities := func(ret int) (out string) {
		var x struct {
			Lines []struct {
				Quantity float64 `json:"rtl_quantity"`
			} `json:"return_lines"`
		}
		json.Unmarshal([]byte(d.get("boss", fmt.Sprintf("/api/returns/%d", ret), 200)), &x)
		for _, l := range x.Lines {
			out += fmt.Sprint(l.Quantity, " ")
		}
		return out
	}
	give := func(more string) {
		t.Helper()
		d.post("boss", "/api/actions/give_back", fmt.Sprintf(`{"id":1,"version":%s%s}`, version(), more), 200)
	}
	give(`,"ret_units":4`)
	give(`,"ret_units":2`)
	give(`,"ret_units":2,"return_lines":[{"rtl_ing_fk":2,"rtl_quantity":9}]`)
	for i, want := range []string{"4 12 ", "2 6 ", "9 "} {
		if got := quantities(i + 1); got != want {
			t.Errorf("return %d has %s, wanted %s", i+1, got, want)
		}
	}
	x, e := a.previewAction("give_back", Row{"id": 1.0, "version": a.state.find("batches", 1)["version"], "ret_units": 3.0}, true)
	if e != nil || fmt.Sprint(x["suggested"]) != "map[return_lines[0][rtl_quantity]:3 return_lines[1][rtl_quantity]:9]" {
		t.Error(x, e)
	}

	// The plan asks its owner for flour, and buys the rest.
	d.post("boss", "/api/sales", `{"sal_name":"More","sal_goo_fk":3,"sal_quantity":5}`, 200)
	d.post("boss", "/api/sales", `{"sal_name":"Eggs","sal_goo_fk":4,"sal_quantity":50}`, 200)
	plan := d.get("boss", "/api/supply/week", 200)
	if strings.Count(plan, `"kind":"ask"`) != 1 || strings.Count(plan, `"kind":"buy"`) != 1 {
		t.Error(plan)
	}
}
