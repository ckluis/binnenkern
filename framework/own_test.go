package binnenkern_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

func ownHouse(change ...string) []string {
	return append(inlineHouse(), append([]string{
		`"Presentation":{`, `"OwnFields":{"Resources":["customers","buys","bills","goods"],"Links":["users","goods"]},"Presentation":{`,
		`"Actions":{"drop"`, `"Lifecycles":{"buy_status":{"Resource":"buys","Allowed":{"":["Asked"],"Asked":["Approved","Dropped"]},"Via":{"Approved":["approve"],"Dropped":["drop"]},"ActionOnly":true,"Editable":["Asked"],"Frozen":["buy_day"]}},"Actions":{"drop"`,
	}, change...)...)
}

type ownField struct {
	Field, Label, Formula, Unit, Archived string
	Filled                                int
	Choices                               []struct {
		Name   string
		Closed bool
	}
}

func (a *suite) own(status int, body string) (f ownField) {
	a.t.Helper()
	out := a.do("POST", "/api/own-fields", body, status)
	if status == 200 {
		if e := json.Unmarshal([]byte(out), &f); e != nil {
			a.t.Fatal(e, out)
		}
	} else {
		f.Label = out
	}
	return f
}

// An administrator adds fields, people fill them in, and they come back after a
// restart.
func TestOwnFields(t *testing.T) {
	a, check := house(t, ownHouse()...)
	number := a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Contract number","listed":true}`)
	if number.Field != "buy_x_contract_number" {
		t.Fatal(number)
	}
	amount := a.own(200, `{"op":"add","resource":"buys","kind":"amount","label":"Déposit"}`)
	if amount.Field != "buy_x_deposit" || amount.Unit != "USD" {
		t.Fatal(amount)
	}
	double := a.own(200, `{"op":"add","resource":"buys","kind":"formula","label":"Twice","formula":"[Déposit] × 2"}`)
	if double.Formula != "[Déposit] * 2" {
		t.Fatal(double)
	}
	person := a.own(200, `{"op":"add","resource":"buys","kind":"link","label":"Buddy","to":"users"}`)
	if person.Field != "buy_usr_x_buddy_fk" {
		t.Fatal(person)
	}
	for kind, value := range map[string]string{"long": `"One\nTwo"`, "number": "-2.5", "date": `"2026-08-01"`, "yesno": "false", "email": `"ada@example.com"`, "phone": `"+31 20 123"`, "web": `"https://example.com/a"`} {
		f := a.own(200, fmt.Sprintf(`{"op":"add","resource":"customers","kind":%q,"label":%q}`, kind, "My "+kind))
		x := a.one("customers/1")
		a.do("PATCH", "/api/customers/1", fmt.Sprintf(`{"cus_version":%v,%q:%s}`, x["cus_version"], f.Field, value), 200)
		if got, _ := json.Marshal(a.one("customers/1")[f.Field]); string(got) != value {
			t.Fatal(kind, string(got))
		}
	}
	for field, value := range map[string]string{"cus_x_my_email": `"ada"`, "cus_x_my_web": `"javascript:alert(1)"`, "cus_x_my_date": `"soon"`, "cus_x_my_number": `"many"`, "cus_x_my_phone": `"call me"`} {
		a.do("PATCH", "/api/customers/1", fmt.Sprintf(`{"cus_version":%v,%q:%s}`, a.one("customers/1")["cus_version"], field, value), 422)
	}

	id := a.made("buys", "buy", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_x_contract_number":"C-7","buy_x_deposit":12.5,"buy_usr_x_buddy_fk":2,"buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`)
	other := a.buy("Saw")
	path := fmt.Sprintf("buys/%d", id)
	if x := a.one(path); x["buy_x_twice"] != 25.0 || x["buy_x_contract_number"] != "C-7" {
		t.Fatal(x)
	}
	if list := a.get("/export/buys?where=buy_x_contract_number:has:c-7"); !strings.Contains(list, "Contract number") || !strings.Contains(list, "C-7") || strings.Contains(list, "Saw") {
		t.Fatal(list)
	}
	if html := a.do("POST", "/query/field", fmt.Sprintf("resource=buys&id=%d&field=buy_x_deposit", id), 200); !strings.Contains(html, `value="12.5"`) {
		t.Fatal(html)
	}
	// A calculation follows when it changes, also on records from before.
	a.own(200, `{"op":"change","field":"buy_x_twice","formula":"[Déposit] * 3"}`)
	if x := a.one(path); x["buy_x_twice"] != 37.5 {
		t.Fatal(x)
	}
	// One that does not work out never stops a record.
	a.own(200, `{"op":"change","field":"buy_x_twice","formula":"10 / [Déposit]"}`)
	a.do("PATCH", "/api/"+path, fmt.Sprintf(`{"buy_version":%v,"buy_x_deposit":0}`, a.one(path)["buy_version"]), 200)
	if x := a.one(path); x["buy_x_twice"] != nil {
		t.Fatal(x)
	}

	// Archived values are out of sight and come back.
	refused := a.own(422, `{"op":"archive","field":"buy_x_deposit"}`)
	if !strings.Contains(refused.Label, "Twice") {
		t.Fatal(refused.Label)
	}
	a.own(422, `{"op":"delete","field":"buy_x_contract_number","sure":"Contract number"}`)
	a.own(200, `{"op":"archive","field":"buy_x_contract_number"}`)
	if x := a.one(path); x["buy_x_contract_number"] != nil {
		t.Fatal("still there:", x)
	}
	a.do("PATCH", "/api/"+path, fmt.Sprintf(`{"buy_version":%v,"buy_name":"Rope 2"}`, a.one(path)["buy_version"]), 200)
	a.own(200, `{"op":"restore","field":"buy_x_contract_number"}`)
	if x := a.one(path); x["buy_x_contract_number"] != "C-7" {
		t.Fatal("lost:", x)
	}
	a.own(200, `{"op":"archive","field":"buy_x_contract_number"}`)
	a.own(422, `{"op":"delete","field":"buy_x_contract_number","sure":"yes"}`)
	a.own(200, `{"op":"delete","field":"buy_x_contract_number","sure":"Contract number"}`)
	again := a.own(200, `{"op":"add","resource":"buys","kind":"number","label":"Contract number"}`)
	if again.Field != "buy_x_contract_number" || a.one(path)["buy_x_contract_number"] != nil {
		t.Fatal(again, a.one(path))
	}
	_ = other
	check("/api/buys", "/api/customers")
}

func TestOwnChoices(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	f := a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","silver tier","Bronze"]}`)
	give := func(id int, v string, status int) string {
		t.Helper()
		return a.do("PATCH", fmt.Sprintf("/api/customers/%d", id), fmt.Sprintf(`{"cus_version":%v,"cus_x_tier":%s}`, a.one(fmt.Sprintf("customers/%d", id))["cus_version"], v), status)
	}
	give(1, `"Gold"`, 200)
	give(2, `"silver tier"`, 200)
	give(3, `"Lead"`, 422)
	// A new name moves along with the records. A choice in use is only closed,
	// and one that nobody has goes away.
	f = a.own(200, `{"op":"change","field":"cus_x_tier","choices":[{"name":"Platinum","was":"Gold"},{"name":"Basic"}]}`)
	if len(f.Choices) != 3 || !f.Choices[2].Closed || f.Choices[2].Name != "silver tier" {
		t.Fatal(f)
	}
	if v := a.one("customers/1")["cus_x_tier"]; v != "Platinum" {
		t.Fatal(v)
	}
	if text := give(3, `"silver tier"`, 422); !strings.Contains(text, "any more") {
		t.Fatal(text)
	}
	give(2, `"silver tier"`, 200)
	if html := a.do("POST", "/query/field", "resource=customers&id=3&field=cus_x_tier", 200); strings.Contains(html, "silver") || !strings.Contains(html, ">Basic<") {
		t.Fatal(html)
	}
	for _, body := range []string{
		`{"op":"change","field":"cus_x_tier","choices":[]}`,
		`{"op":"change","field":"cus_x_tier","choices":["A","a"]}`,
		`{"op":"change","field":"cus_x_tier","choices":[{"name":"X","was":"Nothing"}]}`,
		`{"op":"change","field":"cus_x_tier","choices":[{"name":"Basic","was":"Platinum"},{"name":"Platinum","was":"Basic"}]}`,
	} {
		a.own(422, body)
	}
}

// What an administrator limits holds in every way in.
func TestOwnFieldsOfRoles(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Secret","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Checked","guarded":true,"changed":[]}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Late note","late":true}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"number","label":"Hidden number","limited":true}`)
	// A calculation tells its parts, also through another calculation.
	a.own(200, `{"op":"add","resource":"buys","kind":"formula","label":"Leak","formula":"[Hidden number] + 1","result":"number"}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"formula","label":"Leak again","formula":"[Leak] * 2","result":"number"}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"number","label":"Pieces"}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"formula","label":"Open one","formula":"[Pieces] * 2","result":"number"}`)
	a.own(200, `{"op":"order","resource":"buys","fields":["buy_x_leak_again","buy_x_leak"]}`)
	leaks := func(role string, want bool) {
		t.Helper()
		a.token = role
		text := a.get("/export/buys?cols=buy_name,buy_x_leak,buy_x_leak_again,buy_x_open_one")
		if strings.Contains(text, "Leak") != want || strings.Contains(text, "Leak again") != want || !strings.Contains(text, "Open one") {
			t.Fatal(role, text)
		}
		a.token = "admin"
	}
	leaks("clerk", false)
	leaks("chief", false)
	has(t, a.get("/api/own-fields?resource=buys"), `"unseen":["chief","clerk"]`)
	a.own(200, `{"op":"change","field":"buy_x_hidden_number","seen":["chief"]}`)
	leaks("clerk", false)
	leaks("chief", true)
	a.own(200, `{"op":"change","field":"buy_x_hidden_number","seen":[]}`)
	leaks("chief", false)
	a.own(200, `{"op":"archive","field":"buy_x_leak_again"}`)
	a.own(200, `{"op":"archive","field":"buy_x_leak"}`)
	a.own(200, `{"op":"archive","field":"buy_x_hidden_number"}`)
	a.own(422, `{"op":"restore","field":"buy_x_leak"}`)
	a.own(200, `{"op":"restore","field":"buy_x_hidden_number"}`)
	a.own(200, `{"op":"restore","field":"buy_x_leak"}`)
	id := a.made("buys", "buy", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_x_secret":"S","buy_x_checked":"C","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`)
	path := fmt.Sprintf("buys/%d", id)
	patch := func(status int, body string) string {
		t.Helper()
		return a.do("PATCH", "/api/"+path, fmt.Sprintf(`{"buy_version":%v,%s}`, a.one(path)["buy_version"], body), status)
	}
	a.token = "clerk"
	if text := a.get("/api/" + path); strings.Contains(text, "secret") || strings.Contains(text, "hidden") || !strings.Contains(text, `"buy_x_checked":"C"`) {
		t.Fatal(text)
	}
	if text := a.get("/export/buys?cols=buy_x_secret,buy_name"); strings.Contains(text, "ecret") || !strings.Contains(text, "Rope") {
		t.Fatal(text)
	}
	a.do("GET", "/export/buys?where=buy_x_secret:eq:S", "", 422)
	patch(422, `"buy_x_secret":"T"`)
	patch(422, `"buy_x_checked":"D"`)
	patch(200, `"buy_x_checked":"C","buy_x_late_note":"First"`)
	a.do("POST", "/api/buys/each", fmt.Sprintf(`{"rows":[{"id":%d,"version":%v}],"values":{"buy_x_secret":"T"}}`, id, a.one(path)["buy_version"]), 422)
	a.do("POST", "/query/field", fmt.Sprintf("resource=buys&id=%d&field=buy_x_checked", id), 422)
	for _, method := range []string{"GET", "POST"} {
		a.do(method, "/api/own-fields", `{"op":"add","resource":"buys","kind":"text","label":"Mine"}`, 403)
	}
	// After approval only the late one is open.
	a.token = "admin"
	a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":%v}`, id, a.one(path)["buy_version"]), 200)
	a.token = "clerk"
	patch(422, `"buy_name":"Other"`)
	patch(422, `"buy_x_late_note":"Second","buy_name":"Other"`)
	patch(200, `"buy_x_late_note":"Second"`)
	a.do("POST", "/query/field", fmt.Sprintf("resource=buys&id=%d&field=buy_x_late_note", id), 200)
	a.do("POST", "/query/field", fmt.Sprintf("resource=buys&id=%d&field=buy_name", id), 422)
	a.token = "chief"
	if text := a.get("/api/" + path); !strings.Contains(text, `"buy_x_secret":"S"`) || strings.Contains(text, "hidden_number") {
		t.Fatal(text)
	}
	patch(403, `"buy_x_late_note":"Third"`)
}

// Required asks people, and leaves what was there before alone.
func TestOwnRequired(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Reason","required":true}`)
	if text := a.do("POST", "/api/buys", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`, 422); !strings.Contains(text, "Fill in Reason") {
		t.Fatal(text)
	}
	a.own(200, `{"op":"change","field":"buy_x_reason","required":false}`)
	id := a.buy("Rope")
	a.own(200, `{"op":"change","field":"buy_x_reason","required":true}`)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", id), `{"buy_version":1,"buy_name":"Rope 2"}`, 200)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", id), `{"buy_version":2,"buy_x_reason":"Because"}`, 200)
	a.do("PATCH", fmt.Sprintf("/api/buys/%d", id), `{"buy_version":3,"buy_x_reason":null}`, 422)
	// No and nothing are answers, and nobody is asked what they may not fill in.
	a.own(200, `{"op":"add","resource":"buys","kind":"yesno","label":"Checked","required":true}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"number","label":"Boxes","required":true}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Office","required":true,"guarded":true}`)
	body := func(more string) string {
		return `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}],"buy_x_reason":"R"` + more + `}`
	}
	a.do("POST", "/api/buys", body(`,"buy_x_checked":false,"buy_x_boxes":0`), 422)
	a.do("POST", "/api/buys", body(`,"buy_x_checked":false,"buy_x_boxes":0,"buy_x_office":"O"`), 200)
	a.token = "clerk"
	a.do("POST", "/api/buys", body(`,"buy_x_boxes":0`), 422)
	a.do("POST", "/api/buys", body(`,"buy_x_checked":false,"buy_x_boxes":0`), 200)
}

func TestOwnRefusals(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	for body, want := range map[string]string{
		`{"op":"add","resource":"sales","kind":"text","label":"X"}`:                                                                                           "choose which",
		`{"op":"add","resource":"buys","kind":"text","label":" "}`:                                                                                            "name",
		`{"op":"add","resource":"buys","kind":"text","label":"[X]"}`:                                                                                          "brackets",
		`{"op":"add","resource":"buys","kind":"text","label":"Day"}`:                                                                                          "already",
		`{"op":"add","resource":"buys","kind":"magic","label":"X"}`:                                                                                           "kind",
		`{"op":"add","resource":"buys","kind":"link","label":"X","to":"ledger"}`:                                                                              "links to",
		`{"op":"add","resource":"buys","kind":"formula","label":"X","formula":"1+1"}`:                                                                         "at least one",
		`{"op":"add","resource":"buys","kind":"formula","label":"X","formula":"[Nothing]*2"}`:                                                                 "no number",
		`{"op":"add","resource":"bills","kind":"formula","label":"X","formula":"[amount]*"}`:                                                                  "does not work",
		`{"op":"add","resource":"bills","kind":"formula","label":"X","formula":"sum(frl_share)"}`:                                                             "",
		`{"op":"add","resource":"buys","kind":"text","label":"X","limited":true,"seen":["nobody"]}`:                                                           "no role",
		`{"op":"add","resource":"buys","kind":"text","label":"` + strings.Repeat("x", 61) + `"}`:                                                              "characters",
		`{"op":"add","resource":"buys","kind":"text","label":"A\u0007b"}`:                                                                                     "characters",
		`{"op":"add","resource":"buys","kind":"choice","label":"X"}`:                                                                                          "choice",
		`{"op":"add","resource":"buys","kind":"choice","label":"X","choices":["` + strings.Repeat("y", 121) + `"]}`:                                           "",
		`{"op":"add","resource":"buys","kind":"choice","label":"X","choices":["1` + strings.Join(strings.Split(strings.Repeat("z", 201), ""), `z","`) + `"]}`: "",
		`{"op":"add","resource":"bills","kind":"formula","label":"X","formula":"[amount]` + strings.Repeat("+1", 250) + `"}`:                                  "too long",
		`{"op":"add","resource":"bills","kind":"formula","label":"X"}`:                                                                                        "write what",
		`{"op":"nothing","resource":"buys"}`:                                                                                                                  "expected",
	} {
		if f := a.own(422, body); !strings.Contains(f.Label, want) {
			t.Errorf("%s: %s", body, f.Label)
		}
	}
	a.own(404, `{"op":"change","field":"buy_name","label":"Other"}`)
	// A formula of a formula follows, a circle is refused and nothing is kept.
	a.own(200, `{"op":"add","resource":"bills","kind":"formula","label":"One","formula":"[amount] * 2"}`)
	a.own(200, `{"op":"add","resource":"bills","kind":"formula","label":"Two","formula":"[One] + 1"}`)
	a.own(422, `{"op":"change","field":"bil_x_one","formula":"[Two] + 1"}`)
	id := a.made("bills", "bil", `{"bil_name":"B","bil_amount":10}`)
	if x := a.one(fmt.Sprintf("bills/%d", id)); x["bil_x_two"] != 21.0 {
		t.Fatal(x)
	}
}

// The order of steps protects what others need.
func TestOwnLife(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"bills","kind":"number","label":"Pieces","printed":true,"personal":true}`)
	a.own(200, `{"op":"add","resource":"bills","kind":"formula","label":"Pairs","formula":"[Pieces] / 2","result":"number"}`)
	id := a.made("bills", "bil", `{"bil_name":"B","bil_amount":10,"bil_x_pieces":0}`)
	if x := a.one(fmt.Sprintf("bills/%d", id)); x["bil_x_pieces"] != 0.0 || x["bil_x_pairs"] != 0.0 {
		t.Fatal(x)
	}
	has(t, a.get("/api/own-fields?resource=bills"), `"printed":true`, `"personal":true`, `"filled":1`, `"uses":["Pairs"]`, `"unit":""`)
	refuse := func(want, body string) {
		t.Helper()
		if f := a.own(422, body); !strings.Contains(f.Label, want) {
			t.Fatal(f.Label)
		}
	}
	refuse("part of the calculation of Pairs", `{"op":"archive","field":"bil_x_pieces"}`)
	refuse("before you delete", `{"op":"delete","field":"bil_x_pairs","sure":"Pairs"}`)
	a.own(200, `{"op":"archive","field":"bil_x_pairs"}`)
	a.own(200, `{"op":"archive","field":"bil_x_pieces"}`)
	refuse("back into use", `{"op":"change","field":"bil_x_pieces","label":"Units"}`)
	refuse("write Pieces", `{"op":"delete","field":"bil_x_pieces","sure":"pieces"}`)
	a.own(200, `{"op":"delete","field":"bil_x_pairs","sure":"Pairs"}`)
	a.own(200, `{"op":"restore","field":"bil_x_pieces"}`)
	if x := a.one(fmt.Sprintf("bills/%d", id)); x["bil_x_pieces"] != 0.0 {
		t.Fatal(x)
	}
	// The same label twice gives two names, and there is an end to it.
	a.own(200, `{"op":"change","field":"bil_x_pieces","label":"Units"}`)
	if f := a.own(200, `{"op":"add","resource":"bills","kind":"text","label":"Pieces"}`); f.Field != "bil_x_pieces_2" {
		t.Fatal(f.Field)
	}
	for i := 3; i <= 60; i++ {
		a.own(200, fmt.Sprintf(`{"op":"add","resource":"bills","kind":"text","label":"Extra %d"}`, i))
	}
	refuse("room for 60", `{"op":"add","resource":"bills","kind":"text","label":"One more"}`)
	a.do("PUT", "/api/own-fields", `{}`, 405)
}

// The page sends a form. Boxes without a tick and renamed choices count.
func TestOwnForm(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	send := func(form url.Values) {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/own-fields", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Authorization", "Bearer admin")
		r.Host = "localhost"
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code != 303 {
			t.Fatal(w.Code, w.Body)
		}
	}
	send(url.Values{"op": {"add"}, "resource": {"customers"}, "kind": {"choice"}, "label": {"Tier"}, "choices": {"Gold\nSilver\n"}, "_box": {"listed", "required"}, "listed": {"on"}, "_list": {"seen"}})
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x_tier":"Gold"}`, 200)
	has(t, a.get("/api/own-fields?resource=customers"), `"listed":true`, `"required":false`)
	send(url.Values{"op": {"change"}, "field": {"cus_x_tier"}, "choice": {"Top", "", "Low"}, "was": {"Gold", "Silver", ""}, "_box": {"listed"}})
	has(t, a.get("/api/own-fields?resource=customers"), `"listed":false`, `"name":"Top"`, `"name":"Low"`)
	if x := a.one("customers/1"); x["cus_x_tier"] != "Top" {
		t.Fatal(x)
	}
}

// An application cannot use the names that these fields have, nor offer them
// for something that is not a record.
func TestOwnDefinitions(t *testing.T) {
	for want, dir := range map[string]string{
		"kept for fields":   countingHouse(t, ownHouse(`{"name":"cus_grp_fk"`, `{"name":"cus_x_code","label":"code","type":"string","optional":true,"description":"A field."},{"name":"cus_grp_fk"`)...),
		"OwnFields names q": countingHouse(t, ownHouse(`"Links":["users"`, `"Links":["quarrels"`)...),
		"OwnFields names b": countingHouse(t, ownHouse(`"Links":["users"`, `"Links":["buy_lines"`)...),
	} {
		if x, e := bk.Open(bk.Options{Dir: dir}); e == nil || !strings.Contains(e.Error(), want) {
			if e == nil {
				x.Close()
			}
			t.Error(want, e)
		}
	}
}

// A file store keeps the fields, and a new version of the application leaves
// them alone.
func TestOwnFieldsStay(t *testing.T) {
	dir := countingHouse(t, ownHouse()...)
	o := bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Now: func() time.Time { return time.Date(2026, 7, 15, 12, 0, 0, 0, time.UTC) }, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	open1 := func() *suite { a := open(t, o); a.token = "admin"; return a }
	a := open1()
	a.own(200, `{"op":"add","resource":"customers","kind":"text","label":"Region"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"text","label":"Old"}`)
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x_region":"North","cus_x_old":"Kept"}`, 200)
	a.own(200, `{"op":"archive","field":"cus_x_old"}`)
	file := filepath.Join(dir, "registry.json")
	text, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	next := strings.Replace(string(text), `{"name":"cus_grp_fk"`, `{"name":"cus_code","label":"code","type":"string","optional":true,"description":"A field."},{"name":"cus_grp_fk"`, 1)
	if e = os.WriteFile(file, []byte(next), 0o600); e != nil {
		t.Fatal(e)
	}
	a = open1()
	if x := a.one("customers/1"); x["cus_x_region"] != "North" || x["cus_x_old"] != nil {
		t.Fatal(x)
	}
	a.do("PATCH", "/api/customers/1", `{"cus_version":2,"cus_code":"H"}`, 200)
	a.own(200, `{"op":"restore","field":"cus_x_old"}`)
	if x := a.one("customers/1"); x["cus_x_old"] != "Kept" || x["cus_code"] != "H" {
		t.Fatal(x)
	}
	// Adding a formula says in the file which definitions it has now, so the
	// next start has nothing to work out.
	a.own(200, `{"op":"add","resource":"customers","kind":"amount","label":"Deposit"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"Twice","formula":"[Deposit] * 2"}`)
	worked := func() any {
		var s map[string]any
		text, e := os.ReadFile(o.File)
		if e == nil {
			e = json.Unmarshal(text, &s)
		}
		if e != nil || s["worked"] == nil {
			t.Fatal(e, "the file does not say which formulas it has")
		}
		return s["worked"]
	}
	was := worked()
	a = open1()
	x := a.one("customers/1")
	a.do("PATCH", "/api/customers/1", fmt.Sprintf(`{"cus_version":%v,"cus_code":"I"}`, x["cus_version"]), 200)
	if worked() != was {
		t.Fatal("the next start took the definitions for other ones")
	}
}

// Every company has the same fields. The values of a shared list are shared,
// those of a list of its own are not.
func TestOwnFieldsOfCompanies(t *testing.T) {
	a, stop, o := dealer(t, `"Singles":["firm"],`, `"Singles":["firm"],"OwnFields":{"Resources":["customers","orders"],"Links":["users","places"]},`)
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","Silver"]}`)
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x_tier":"Gold"}`, 200)
	a.do("POST", "/api/companies", `{"name":"Harbour North","word":"harbour-north"}`, 200)
	there := func(path string) (x map[string]any) {
		t.Helper()
		if e := json.Unmarshal([]byte(a.get("/harbour-north/api/"+path)), &x); e != nil {
			t.Fatal(e)
		}
		return
	}
	if x := there("customers/1"); x["cus_x_tier"] != "Gold" {
		t.Fatal(x)
	}
	a.own(200, `{"op":"add","resource":"orders","kind":"text","label":"Gate"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"Room","formula":"[most] - 1"}`)
	a.own(200, `{"op":"change","field":"cus_x_tier","choices":[{"name":"First","was":"Gold"},{"name":"Silver"}]}`)
	if x := there("customers/1"); x["cus_x_tier"] != "First" || x["cus_x_room"] != 4999.0 {
		t.Fatal(x)
	}
	a.do("POST", "/harbour-north/api/orders", `{"ord_name":"North","ord_cus_fk":1,"ord_god_fk":2,"ord_x_gate":"7"}`, 200)
	if x := there("orders/1"); x["ord_x_gate"] != "7" || a.one("orders/1")["ord_x_gate"] != nil {
		t.Fatal(x)
	}
	// What the other company fills in on a shared record arrives here.
	a.do("PATCH", "/harbour-north/api/customers/1", fmt.Sprintf(`{"cus_version":%v,"cus_x_tier":"Silver"}`, there("customers/1")["cus_version"]), 200)
	if x := a.one("customers/1"); x["cus_x_tier"] != "Silver" {
		t.Fatal(x)
	}
	if text := a.do("POST", "/harbour-north/api/own-fields", `{"op":"add","resource":"orders","kind":"text","label":"Other"}`, 422); !strings.Contains(text, "Tools & Co") {
		t.Fatal(text)
	}
	if f := a.own(422, `{"op":"add","resource":"customers","kind":"link","label":"Place","to":"places"}`); !strings.Contains(f.Label, "share") {
		t.Fatal(f.Label)
	}
	a.own(200, `{"op":"add","resource":"orders","kind":"link","label":"Place","to":"places"}`)
	a.own(200, `{"op":"archive","field":"cus_x_tier"}`)
	if x := there("customers/1"); x["cus_x_tier"] != nil {
		t.Fatal(x)
	}
	stop()
	a, _ = trade(t, o)
	if x := there("orders/1"); x["ord_x_gate"] != "7" {
		t.Fatal(x)
	}
	a.own(200, `{"op":"restore","field":"cus_x_tier"}`)
	if x := there("customers/1"); x["cus_x_tier"] != "Silver" {
		t.Fatal(x)
	}
}

// Another server with the same database notices a new field at once, and a long
// list gets its index while people work on.
func TestOwnFieldsOfTwoServers(t *testing.T) {
	url := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if url == "" {
		t.Skip("needs PostgreSQL")
	}
	o := bk.Options{Dir: countingHouse(t, ownHouse()...), DatabaseURL: url, HoldSchedules: true, InitDatabase: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	first, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
	o.InitDatabase, o.KeepRows = false, -1
	a := open(t, o)
	b := open(t, o)
	a.token, b.token = "admin", "admin"
	// Somebody reads for a long time, so the index of the first field waits. The
	// second field does not have to.
	db, e := sql.Open("pgx", url)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	long, e := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = long.Exec("SELECT count(*) FROM pg_class"); e != nil {
		t.Fatal(e)
	}
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","Silver"]}`)
	for n := 0; ; n++ {
		var there bool
		if e = db.QueryRow("SELECT EXISTS (SELECT FROM pg_index WHERE NOT indisvalid AND indexrelid::regclass::text ~ '_customer_cus_cus_x_')").Scan(&there); e != nil {
			t.Fatal(e)
		}
		if there {
			break
		}
		if n == 100 {
			t.Fatal("no index waits")
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.own(200, `{"op":"add","resource":"customers","kind":"date","label":"Since"}`)
	if e = long.Rollback(); e != nil {
		t.Fatal(e)
	}
	b.do("PATCH", "/api/customers/2", `{"cus_version":1,"cus_x_tier":"Gold","cus_x_since":"2026-02-01"}`, 200)
	if x := a.one("customers/2"); x["cus_x_tier"] != "Gold" {
		t.Fatal(x)
	}
	a.own(200, `{"op":"change","field":"cus_x_tier","choices":[{"name":"First","was":"Gold"},{"name":"Silver"}]}`)
	if x := b.one("customers/2"); x["cus_x_tier"] != "First" {
		t.Fatal(x)
	}
	if text := b.get("/export/customers?where=cus_x_tier:eq:First&sort=cus_x_since"); !strings.Contains(text, "Mill") || strings.Contains(text, "Harbor") {
		t.Fatal(text)
	}
	// Going back to an earlier version keeps what an administrator added.
	check := o
	check.CheckOnly = true
	c, e := bk.Open(check)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	if _, e = c.Catalog("rollback", "", 4, 1); e != nil {
		t.Fatal(e)
	}
	if x := a.one("customers/2"); x["cus_x_tier"] != "First" {
		t.Fatal("lost:", x)
	}
	for n := 0; ; n++ {
		var found int
		if e = db.QueryRow("SELECT count(*) FROM pg_index WHERE indisvalid AND indexrelid::regclass::text ~ '(state|far)_customer_cus_cus_x_'").Scan(&found); e != nil {
			t.Fatal(e)
		}
		if found == 2 {
			break
		}
		if n == 100 {
			t.Fatal("indexes for new fields:", found)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A server that keeps its records in memory reads the values of a field that
// came or changed, on this server or on another one.
func TestOwnFieldsInMemory(t *testing.T) {
	url := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if url == "" {
		t.Skip("needs PostgreSQL")
	}
	o := bk.Options{Dir: countingHouse(t, ownHouse()...), DatabaseURL: url, HoldSchedules: true, InitDatabase: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	first, e := bk.Open(o)
	if e != nil {
		t.Fatal(e)
	}
	first.Close()
	o.InitDatabase = false
	a, b := open(t, o), open(t, o)
	a.token, b.token = "admin", "admin"
	b.get("/api/customers")
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","Silver"]}`)
	a.do("PATCH", "/api/customers/2", `{"cus_version":1,"cus_x_tier":"Gold"}`, 200)
	a.do("PATCH", "/api/customers/3", `{"cus_version":1,"cus_x_tier":"Silver"}`, 200)
	if x := b.one("customers/2"); x["cus_x_tier"] != "Gold" {
		t.Fatal(x)
	}
	a.own(200, `{"op":"change","field":"cus_x_tier","choices":[{"name":"First","was":"Gold"},{"name":"Silver"}]}`)
	for id, want := range map[int]any{1: nil, 2: "First", 3: "Silver"} {
		for _, server := range []*suite{a, b} {
			if x := server.one(fmt.Sprintf("customers/%d", id)); x["cus_x_tier"] != want {
				t.Error(x)
			}
		}
	}
	for _, server := range []*suite{a, b} {
		has(t, server.get("/export/customers?where=cus_x_tier:eq:First"), "Mill")
	}
	// What this server saves next keeps it.
	b.do("PATCH", "/api/customers/2", `{"cus_version":`+fmt.Sprint(b.one("customers/2")["cus_version"])+`,"cus_name":"Mill 2"}`, 200)
	if x := a.one("customers/2"); x["cus_x_tier"] != "First" || x["cus_name"] != "Mill 2" {
		t.Error(x)
	}
}

// People go on working while an administrator changes the fields.
func TestOwnFieldsMeanwhile(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	ask := func(method, path, token, body string) int {
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		return w.Code
	}
	var people sync.WaitGroup
	done := make(chan struct{})
	for i, token := range []string{"admin", "clerk", "chief"} {
		people.Go(func() {
			for n := 0; ; n++ {
				select {
				case <-done:
					return
				default:
				}
				for _, path := range []string{"/api/buys", "/buys", "/export/buys", "/api/own-fields", "/", "/api/revision", "/nothing"} {
					if code := ask("GET", path, token, ""); code >= 500 {
						t.Error(path, code)
					}
				}
				if i == 0 {
					ask("POST", "/api/buys", token, `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`)
				}
			}
		})
	}
	for i := range 8 {
		a.own(200, fmt.Sprintf(`{"op":"add","resource":"buys","kind":"text","label":"Field %d"}`, i))
	}
	close(done)
	people.Wait()
}

// workedOut tells which definitions the values in a file come from.
func workedOut(t *testing.T, file string) string {
	t.Helper()
	var s struct{ Worked string }
	text, e := os.ReadFile(file)
	if e == nil {
		e = json.Unmarshal(text, &s)
	}
	if e != nil || s.Worked == "" {
		t.Fatal(e, "the file does not say which definitions it has")
	}
	return s.Worked
}

// A calculation follows the ones it reads, and is empty when it does not work
// out any more. Files and PostgreSQL give the same.
func TestOwnCalculationsFollow(t *testing.T) {
	a, stop, o := dealer(t, `"Singles":["firm"],`, `"Singles":["firm"],"OwnFields":{"Resources":["customers"]},`)
	is := func(want map[string]any) {
		t.Helper()
		x := a.one("customers/1")
		for name, v := range want {
			if x[name] != v {
				t.Errorf("%s is %v and not %v", name, x[name], v)
			}
		}
	}
	a.own(200, `{"op":"add","resource":"customers","kind":"number","label":"Part"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","Silver"]}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"One","formula":"[Part] * 2","result":"number"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"Two","formula":"[One] * 10","result":"number"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"Three","formula":"[Two] + 1","result":"number"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"formula","label":"Share","formula":"100 / [owes]","result":"number"}`)
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x_part":1}`, 200)
	is(map[string]any{"cus_x_one": 2.0, "cus_x_two": 20.0, "cus_x_three": 21.0, "cus_owes": 200.0, "cus_x_share": 0.5})
	a.own(200, `{"op":"change","field":"cus_x_one","formula":"[Part] * 3"}`)
	is(map[string]any{"cus_x_one": 3.0, "cus_x_two": 30.0, "cus_x_three": 31.0})

	// Nothing is owed any more, so there is no share of it.
	a.do("PATCH", "/api/orders/1", `{"ord_version":1,"ord_price":0}`, 200)
	is(map[string]any{"cus_owes": 0.0, "cus_x_share": nil})
	a.do("PATCH", "/api/orders/1", `{"ord_version":2,"ord_price":50}`, 200)
	is(map[string]any{"cus_owes": 100.0, "cus_x_share": 1.0})

	// The same when a new version of the application owes nothing.
	owes := func(formula string) {
		t.Helper()
		var model []object
		edit(t, filepath.Join(o.Dir, "registry.json"), &model, func() {
			for _, r := range model {
				for _, f := range r["fields"].([]any) {
					if f := f.(object); f["name"] == "cus_owes" {
						f["formula"] = formula
					}
				}
			}
		})
		stop()
		if o.DatabaseURL != "" {
			x, e := bk.Open(o)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(must(x.Catalog("plan", "", 0, 0)))
			var plan struct{ Version int64 }
			json.Unmarshal(b, &plan)
			must(x.Catalog("extend", "", plan.Version, 0))
			x.Close()
		}
		a, stop = trade(t, o)
	}
	owes("sum(ord_amount) * 0")
	is(map[string]any{"cus_owes": 0.0, "cus_x_share": nil})
	if o.File == "" {
		return
	}

	// An empty calculation is no reason to go over all records at every start.
	version := a.one("customers/1")["cus_version"]
	a.do("PATCH", "/api/orders/1", `{"ord_version":3,"ord_name":"Again"}`, 200)
	was := workedOut(t, o.File)
	stop()
	var s object
	edit(t, o.File, &s, func() {
		s["rows"].(object)["goods"].([]any)[0].(object)["sold"] = 77.0
	})
	a, stop = trade(t, o)
	if x := a.one("goods/1"); x["god_sold"] != 77.0 || a.one("customers/1")["cus_version"] != version {
		t.Fatal("the start went over the records:", x, version)
	}
	if workedOut(t, o.File) != was {
		t.Fatal("other definitions")
	}
}

func must(x any, e error) any {
	if e != nil {
		panic(e)
	}
	return x
}

// A list without a route in the registry takes that of its table, and keeps its
// own fields and prices in every company.
func TestOwnFieldsWithoutRoute(t *testing.T) {
	a, stop, o := bookkeepers(t, `"IdentityResource":"users",`, `"IdentityResource":"users","OwnFields":{"Resources":["makers"]},`, `{"route":"makers",`, `{`, `{"route":"goods",`, `{`)
	a.do("POST", "/api/companies", `{"name":"Euro","word":"euro","currency":"EUR"}`, 200)
	a.own(200, `{"op":"add","resource":"makers","kind":"amount","label":"Room"}`)
	a.do("PATCH", "/api/makers/1", fmt.Sprintf(`{"mak_version":%v,"mak_x_room":25}`, a.one("makers/1")["mak_version"]), 200)
	price := func() any {
		t.Helper()
		var x map[string]any
		if e := json.Unmarshal([]byte(a.get("/euro/api/goods/1")), &x); e != nil {
			t.Fatal(e)
		}
		return x["god_price"]
	}
	was := price()
	if was == 100.0 {
		t.Fatal("the price is not in euros")
	}
	stop()
	a, _ = trade(t, o)
	if x := a.one("makers/1"); x["mak_x_room"] != 25.0 {
		t.Fatal(x)
	}
	if now := price(); now != was {
		t.Fatalf("the price was %v and is %v", was, now)
	}
}
