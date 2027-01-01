package binnenkern_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

const fleetOne = `{"addon":"fleet","name":"Fleet","version":1,"author":"Ada","about":"What we drive.",
"lists":[{"key":"cars","name":"Cars","one":"Car","code":"CAR","icon":"truck","place":"Sales","roles":{"clerk":"write","pilot":"write"},"lanes":"state"},
 {"key":"costs","name":"Car costs","icon":"rocket"}],
"fields":[{"key":"double","on":"costs","label":"Twice","kind":"formula","formula":"[amount] * 2"},
 {"key":"amount","on":"costs","label":"Costs","kind":"amount"},
 {"key":"car","on":"costs","label":"For car","kind":"link","to":"cars"},
 {"key":"last","on":"cars","label":"Last cost","kind":"link","to":"costs"},
 {"key":"state","on":"cars","label":"State","kind":"choice","choices":["Drives","Broken"]},
 {"key":"why","on":"cars","label":"What broke","kind":"text","needed":"when","when":[{"field":"state","op":"eq","values":["Broken"]}]},
 {"key":"usual","on":"customers","label":"Usual car","kind":"link","to":"cars"}]}`

func offer(t *testing.T, file string) string {
	t.Helper()
	body, e := json.Marshal(map[string]string{"op": "offer", "file": file})
	if e != nil {
		t.Fatal(e)
	}
	return string(body)
}

// An add-on brings lists and fields in one step. A new version keeps what an
// administrator changed, and taking it away keeps every record.
func TestAddons(t *testing.T) {
	a, again, _ := openLists(t)
	post := func(status int, body string) string { t.Helper(); return a.do("POST", "/api/add-ons", body, status) }
	post(200, offer(t, fleetOne))
	page := a.get("/api/add-ons?addon=fleet")
	has(t, page, `"name":"Fleet"`, `"do":"add","what":"list","name":"Cars"`, `"do":"norole","what":"list","name":"Cars","kind":"pilot"`, `"where":"Customers"`, `"addsNo":null`)
	// Looking changes nothing.
	without(t, a.get("/api/own-lists"), "x_cars")
	post(422, `{"op":"install","addon":"fleet","version":2}`)
	has(t, post(200, `{"op":"install","addon":"fleet","version":"1"}`), `"version":1`)
	has(t, a.get("/api/own-lists"), `"list":"x_cars"`, `"addon":"Fleet"`, `"code":"CAR"`, `"lanes":"x0a_x_state"`, `"clerk":"write"`)
	without(t, a.get("/api/own-lists"), "rocket\",\"lanes", "pilot")
	has(t, a.get("/api/own-fields?resource=x_car_costs"), `"formula":"[Costs] * 2"`, `"to":"x_cars"`)
	a.do("POST", "/api/x_cars", `{"x0a_name":"Van","x0a_x_state":"Broken"}`, 422)
	a.made("x_cars", "x0a", `{"x0a_name":"Van","x0a_x_state":"Broken","x0a_x_what_broke":"Clutch"}`)
	a.do("PATCH", "/api/customers/1", `{"cus_version":1,"cus_x0a_x_usual_car_fk":1}`, 200)

	// Two people choose their own words and their own roles.
	a.own(200, `{"op":"change","field":"x0a_x_what_broke","label":"Damage"}`)
	a.own(200, `{"op":"change","field":"x0a_x_state","choices":["Drives","Broken","Lent out"]}`)
	a.lists(200, `{"op":"change","list":"x_cars","about":"Ours.","roles":{"chief":"read"}}`)
	a.own(200, `{"op":"archive","field":"x0b_x_twice"}`)
	two := strings.NewReplacer(`"version":1`, `"version":2`, `["Drives","Broken"]`, `["Drives","Broken","Sold"]`, `"label":"What broke"`, `"label":"What broke","description":"In a few words"`, `"one":"Car"`, `"one":"Automobile"`,
		`"clerk":"write","pilot":"write"`, `"clerk":"own"`, `[amount] * 2`, `[amount] * 3`,
		`{"key":"usual","on":"customers","label":"Usual car","kind":"link","to":"cars"}`, `{"key":"seats","on":"cars","label":"Seats","kind":"number"}`).Replace(fleetOne)
	post(200, offer(t, two))
	has(t, a.get("/api/add-ons?addon=fleet"), `"newer":true`, `"do":"away","what":"field","name":"Usual car"`, `"do":"keep","what":"field","name":"Twice"`, `"removes":[`)
	post(200, `{"op":"install","addon":"fleet"}`)
	cars := a.get("/api/own-fields?resource=x_cars")
	has(t, cars, `"label":"Damage"`, `"In a few words"`, `"label":"Seats"`, `"Sold"`, `"Lent out"`)
	lists := a.get("/api/own-lists")
	has(t, lists, `"one":"Automobile"`, `"about":"Ours."`, `"chief":"read"`)
	without(t, lists, `"clerk":"`)
	post(422, offer(t, two))

	a = again()
	has(t, a.get("/x_cars"), "Van")
	// A field of somebody else is in the way of taking it away.
	mine := a.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Second car","to":"x_cars"}`)
	has(t, post(422, `{"op":"remove","addon":"fleet"}`), "Second car")
	a.own(200, fmt.Sprintf(`{"op":"archive","field":%q}`, mine.Field))
	post(200, `{"op":"remove","addon":"fleet"}`)
	a.do("GET", "/x_cars", "", 404)
	has(t, a.get("/api/add-ons"), `"active":false`)
	post(404, `{"op":"remove","addon":"fleet"}`)
	a = again()
	post(200, `{"op":"install","addon":"fleet"}`)
	has(t, a.get("/x_cars"), "Van")
	has(t, a.get("/api/own-fields?resource=x_cars"), `"label":"Damage"`)

	// Going back to the time before it puts it away as well.
	var versions []struct {
		ID      any
		Message string
	}
	if e := json.Unmarshal([]byte(a.get("/api/own-versions")), &versions); e != nil {
		t.Fatal(e)
	}
	before := ""
	for i, x := range versions {
		if x.Message == "Add the add-on Fleet" && i+1 < len(versions) {
			before = fmt.Sprint(versions[i+1].ID)
		}
	}
	a.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%s}`, before), 200)
	a.do("GET", "/x_cars", "", 404)
	has(t, a.get("/api/add-ons"), `"active":false`)
	post(200, `{"op":"install","addon":"fleet"}`)
	has(t, a.get("/x_cars"), "Van")
	for _, who := range []string{"clerk", ""} {
		a.token = who
		if x := a.do("POST", "/api/add-ons", `{"op":"remove","addon":"fleet"}`, map[string]int{"clerk": 403, "": 401}[who]); strings.Contains(x, "Fleet") {
			t.Fatal(x)
		}
	}
}

// A file that does not fit changes nothing, and says why.
func TestAddonsThatDoNotFit(t *testing.T) {
	a, _, o := openLists(t)
	post := func(status int, body string) string { t.Helper(); return a.do("POST", "/api/add-ons", body, status) }
	for _, x := range [][2]string{
		{`{"addon":"Fleet"`, "not the file of an add-on"},
		{strings.Replace(fleetOne, `"about"`, `"run"`, 1), "not the file of an add-on"},
		{strings.Replace(fleetOne, `"addon":"fleet"`, `"addon":"Fleet car"`, 1), "small letters"},
		{strings.Replace(fleetOne, `"version":1`, `"version":0`, 1), "is a number"},
		{strings.Replace(fleetOne, `"icon"`, `"script"`, 1), "script"},
		{strings.Replace(fleetOne, `"key":"costs"`, `"key":"cars"`, 1), "twice"},
		{strings.Replace(fleetOne, `"formula":"[amount] * 2"`, `"unique":false`, 1), "no calculation"},
		{`{"addon":"empty","name":"Empty","version":1}`, "no lists and no fields"},
		{strings.Replace(fleetOne, `What we drive.`, strings.Repeat("x", 300000), 1), "kB"},
	} {
		has(t, post(422, offer(t, x[0])), x[1])
	}
	a.lists(200, `{"op":"add","name":"Cars"}`)
	post(200, offer(t, fleetOne))
	has(t, a.get("/api/add-ons?addon=fleet"), "there is a list called Cars already", `"adds":null`)
	was := a.get("/api/own-lists")
	has(t, post(422, `{"op":"install","addon":"fleet"}`), "there is a list called Cars already")
	if now := a.get("/api/own-lists"); now != was {
		t.Fatal(now)
	}
	post(200, `{"op":"forget","addon":"fleet"}`)
	post(404, `{"op":"install","addon":"fleet"}`)
	post(200, offer(t, strings.NewReplacer(`"on":"customers"`, `"on":"planets"`, `"name":"Cars"`, `"name":"Wagons"`).Replace(fleetOne)))
	has(t, a.get("/api/add-ons?addon=fleet"), "does not have")

	// The folder of the application is a catalogue too, and one bad file does
	// not take the others along.
	folder := filepath.Join(o.Dir, "addons")
	if e := os.MkdirAll(folder, 0o700); e != nil {
		t.Fatal(e)
	}
	for name, text := range map[string]string{"bad.json": `{`, "trips.json": `{"addon":"trips","name":"Trips","version":3,"lists":[{"key":"trips","name":"Trips"}]}`} {
		if e := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	has(t, a.get("/api/add-ons"), `"file":"bad.json"`, `"name":"Trips"`)
	post(200, `{"op":"install","addon":"trips","version":3}`)
	has(t, a.get("/x_trips"), "<title>Trips</title>")
}

// What somebody made here works in another workspace, with other names inside.
func TestAddonsMade(t *testing.T) {
	a, _, _ := openLists(t)
	a.do("POST", "/api/add-ons", offer(t, fleetOne), 200)
	a.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	a.made("x_cars", "x0a", `{"x0a_name":"Secret van","x0a_x_state":"Drives"}`)
	has(t, a.do("GET", "/api/add-ons?name=Garage&make=x_cars", "", 422), "Choose that list as well")
	file := a.get("/api/add-ons?name=Garage&version=4&author=Ada&make=x_cars&make=x_car_costs&make=customers")
	has(t, file, `"addon": "garage"`, `"version": 4`, `[costs] * 2`, `"field": "state"`)
	without(t, file, "Secret van", "x0a", "x_cars")
	a.token = "clerk"
	if x := a.do("GET", "/api/add-ons?name=Garage&make=x_cars", "", 403); strings.Contains(x, "garage") {
		t.Fatal(x)
	}

	dir := countingHouse(t, ownHouse(`"Links":["users","goods"]}`, `"Links":["users","goods","customers"],"Lists":{"Places":["Sales"],"Icons":["truck"]}}`)...)
	withListPages(t, dir)
	b := open(t, bk.Options{Dir: dir, File: filepath.Join(t.TempDir(), "state.json"), HoldSchedules: true, Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}})
	b.token = "admin"
	// Another list comes first, so the names inside are not the same.
	b.lists(200, `{"op":"add","name":"Boats"}`)
	b.do("POST", "/api/add-ons", offer(t, file), 200)
	b.do("POST", "/api/add-ons", `{"op":"install","addon":"garage"}`, 200)
	b.do("POST", "/api/x_cars", `{"x0b_name":"Van","x0b_x_state":"Broken"}`, 422)
	has(t, b.get("/api/own-lists"), `"lanes":"x0b_x_state"`)
	has(t, b.get("/api/own-fields?resource=x_car_costs"), `"formula":"[Costs] * 2"`)
}
