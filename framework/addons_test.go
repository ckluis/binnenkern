package binnenkern_test

import (
	"database/sql"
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
	// Choices can wait for another field without a word about which go together.
	a.own(200, `{"op":"add","resource":"customers","label":"Size","kind":"choice","choices":["S","L"]}`)
	a.own(200, `{"op":"add","resource":"customers","label":"Cut","kind":"choice","choices":["A","B"],"depends":"cus_x_size"}`)
	without(t, a.get("/api/add-ons?name=Sizes&make=x_cars&make=x_car_costs&make=customers"), "allows")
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

// fleet is an add-on with one list for cars, and whatever a test needs.
type fleet struct {
	*suite
	t *testing.T
}

const fleetCars = `{"key":"cars","name":"Cars","roles":{"clerk":"write"}}`

func fleetFile(version int, lists, fields string) string {
	return fmt.Sprintf(`{"addon":"fleet","name":"Fleet","version":%d,"lists":[%s],"fields":[%s]}`, version, lists, fields)
}
func fleetOf(t *testing.T, lists, fields string) fleet {
	t.Helper()
	emptied(t)
	a, _, _ := openLists(t)
	x := fleet{a, t}
	x.renew(1, lists, fields)
	return x
}

// emptied makes room for the next workspace of a test in the same database.
func emptied(t *testing.T) {
	t.Helper()
	at := os.Getenv("BK_FIGURES_TEST_DATABASE")
	if at == "" {
		return
	}
	db, e := sql.Open("pgx", at)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`DO $$ DECLARE n text; BEGIN FOR n IN SELECT nspname FROM pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('public','information_schema') LOOP EXECUTE format('DROP SCHEMA %I CASCADE', n); END LOOP; END $$`); e != nil {
		t.Fatal(e)
	}
}

// look offers a version and gives what it would do.
func (x fleet) look(version int, lists, fields string) string {
	x.t.Helper()
	x.do("POST", "/api/add-ons", offer(x.t, fleetFile(version, lists, fields)), 200)
	var page struct{ Open map[string]any }
	if e := json.Unmarshal([]byte(x.get("/api/add-ons?addon=fleet")), &page); e != nil {
		x.t.Fatal(e)
	}
	b, _ := json.Marshal([]any{page.Open["adds"], page.Open["addsNo"], page.Open["addsOK"]})
	return string(b)
}
func (x fleet) renew(version int, lists, fields string) string {
	x.t.Helper()
	said := x.look(version, lists, fields)
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	return said
}
func (x fleet) cars() string { return x.get("/api/own-fields?resource=x_cars") }

// A new version leaves alone what an administrator changed, also when its maker
// changed the same thing, and never shows a field to more people.
func TestAddonsKeepWhatPeopleChanged(t *testing.T) {
	pay := `{"key":"pay","on":"cars","label":"Salary","kind":"text"%s}`
	x := fleetOf(t, fleetCars, fmt.Sprintf(pay, `,"limited":true,"seen":["clerk"],"guarded":true,"changed":["clerk"]`))
	x.own(200, `{"op":"change","field":"x0a_x_salary","limited":true,"seen":["chief"]}`)
	x.made("x_cars", "x0a", `{"x0a_name":"Van","x0a_x_salary":"TOPSECRET"}`)
	x.renew(2, fleetCars, fmt.Sprintf(pay, ``))
	has(t, x.cars(), `"limited":true`, `"seen":["chief"]`, `"guarded":true`)
	x.token = "clerk"
	without(t, x.get("/api/x_cars/1"), "TOPSECRET")
	x.token = "admin"
	// A field that was open can become one for a few people.
	plate := `{"key":"plate","on":"cars","label":"Plate","kind":"text"%s}`
	x = fleetOf(t, fleetCars, fmt.Sprintf(plate, ``))
	has(t, x.renew(2, fleetCars, fmt.Sprintf(plate, `,"limited":true,"seen":["chief"]`)), `"roles":{"chief":"read"}`)
	has(t, x.cars(), `"limited":true`, `"seen":["chief"]`)

	costs := `{"key":"broken","on":"cars","label":"Broken","kind":"yesno"},{"key":"cost","on":"cars","label":%q,"kind":"text","group":%q,"needed":"when","when":[{"field":"broken","op":"eq","values":[%q]}]}`
	x = fleetOf(t, fleetCars+`,{"key":"trips","name":"Trips","about":"One."}`, fmt.Sprintf(costs, "Costs", "Money", "true"))
	x.own(200, `{"op":"change","field":"x0a_x_costs","label":"Ours","needed":""}`)
	x.lists(200, `{"op":"change","list":"x_trips","name":"Rides"}`)
	said := x.renew(2, fleetCars+`,{"key":"trips","name":"Journeys","about":"Two."}`, fmt.Sprintf(costs, "Theirs", "Prices", "false"))
	has(t, said, `"do":"yours","name":"Ours"`, `"do":"yours","name":"Rides"`)
	has(t, x.cars(), `"label":"Ours"`, `"group":"Prices"`)
	without(t, x.cars(), `"required":true`, "Theirs")
	has(t, x.get("/api/own-lists"), `"name":"Rides"`, `"about":"Two."`)
	without(t, x.get("/api/own-lists"), "Journeys")

	// What another name or the archive has does not stand in the way.
	state := `{"key":"state","on":"cars","label":"State","kind":"choice","choices":["Drives","Broken"]}`
	x = fleetOf(t, fleetCars+`,{"key":"costs","name":"Costs"}`, state)
	x.own(200, `{"op":"change","field":"x0a_x_state","choices":["Drives",{"name":"Defect","was":"Broken"}]}`)
	x.lists(200, `{"op":"archive","list":"x_costs"}`)
	said = x.renew(2, fleetCars+`,{"key":"costs","name":"Costs"}`, state+`,{"key":"why","on":"cars","label":"Why","kind":"text","needed":"when","when":[{"field":"state","op":"eq","values":["Broken"]}]}
		,{"key":"how","on":"cars","label":"How","kind":"choice","choices":["a","b"],"depends":"state","allows":{"Broken":["a"],"Drives":["b"]}},{"key":"bill","on":"cars","label":"Bill","kind":"link","to":"costs"}`)
	has(t, said, `"do":"keep","name":"Bill"`, `"do":"add","kind":"Text","name":"Why"`)
	has(t, x.cars(), `"values":["Defect"]`, `"allows":{"Defect":["a"],"Drives":["b"]}`)
	without(t, x.cars(), `"Bill"`)
}

// A new version can put something else in the place of what it had.
func TestAddonsReplaceParts(t *testing.T) {
	cost := `{"key":"cost","on":"cars","label":"Costs","kind":"text"}`
	x := fleetOf(t, fleetCars, cost)
	x.renew(2, fleetCars, `{"key":"cost2","on":"cars","label":"Costs","kind":"number"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[cost2] * 2"}`)
	has(t, x.cars(), `"kind":"number"`)
	// What a calculation needed goes after the calculation has changed.
	has(t, x.renew(3, fleetCars, `{"key":"cost3","on":"cars","label":"Price","kind":"number"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[cost3] * 2"}`), `"do":"away","name":"Costs"`)
	has(t, x.cars(), `"formula":"[Price] * 2"`)
	// The same key as another kind is another field.
	has(t, x.look(4, fleetCars, strings.Replace(cost, `"text"`, `"yesno"`, 1)), "another kind of field", "false]")
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 422)

	x = fleetOf(t, `{"key":"cars","name":"Cars","icon":"truck","place":"Sales"}`, cost)
	x.renew(2, `{"key":"wagons","name":"Cars"}`, strings.Replace(cost, `"on":"cars"`, `"on":"wagons"`, 1))
	has(t, x.get("/x_cars_2"), "<title>Cars</title>")
	x = fleetOf(t, `{"key":"cars","name":"Cars","icon":"truck","place":"Sales"}`, ``)
	x.renew(2, `{"key":"cars","name":"Cars"}`, ``)
	has(t, x.get("/api/own-lists"), `"icon":""`, `"place":""`)

	// Choices can be a text with lines, or have a name each.
	for _, form := range [][2]string{{`"A\nB"`, `"A\nB\nC"`}, {`[{"name":"A"},{"name":"B"}]`, `[{"name":"A"},{"name":"B"},{"name":"C"}]`}} {
		x = fleetOf(t, fleetCars, `{"key":"s","on":"cars","label":"State","kind":"choice","choices":`+form[0]+`}`)
		x.renew(2, fleetCars, `{"key":"s","on":"cars","label":"State","kind":"choice","choices":`+form[1]+`}`)
		has(t, x.cars(), `"C"`)
		without(t, x.cars(), "map[")
	}
	// Only the page for the real change sees the records, and so does a look.
	plate := `{"key":"p","on":"cars","label":"Plate","kind":"text"%s}`
	x = fleetOf(t, fleetCars, fmt.Sprintf(plate, ``))
	x.made("x_cars", "x0a", `{"x0a_name":"A","x0a_x_plate":"1"}`)
	x.made("x_cars", "x0a", `{"x0a_name":"B","x0a_x_plate":"1"}`)
	has(t, x.look(2, fleetCars, fmt.Sprintf(plate, `,"unique":true`)), "have the same Plate")
	// Nobody puts another file in the place of one that somebody looks at.
	x.do("POST", "/api/add-ons", offer(t, fleetFile(2, fleetCars, fmt.Sprintf(plate, `,"listed":true`))), 422)
	// A version with other words alone can be used as well.
	x = fleetOf(t, fleetCars, cost)
	has(t, x.look(2, fleetCars, cost), `[[],null,true]`)
}

// A key in a calculation is that of the file, and not a label that looks alike.
func TestAddonsCalculate(t *testing.T) {
	x := fleetOf(t, fleetCars, `{"key":"other","on":"cars","label":"Amount","kind":"number"},{"key":"amount","on":"cars","label":"Costs","kind":"number"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[amount] * 2"}`)
	has(t, x.do("POST", "/api/x_cars", `{"x0a_name":"Van","x0a_x_costs":5,"x0a_x_amount":100}`, 200), `"x0a_x_twice":10`)
	emptied(t)
	a, _, _ := openLists(t)
	x = fleet{a, t}
	x.own(200, `{"op":"add","resource":"customers","kind":"number","label":"Monthly"}`)
	x.renew(1, ``, `{"key":"yearly","on":"customers","label":"Year","kind":"formula","result":"number","formula":"[monthly] * 12"},{"key":"monthly","on":"customers","label":"Costs a month","kind":"number"}`)
	has(t, x.get("/api/own-fields?resource=customers"), `"formula":"[Costs a month] * 12"`)
	// A list of your own and records of the application never have one word.
	x.lists(200, `{"op":"add","name":"Goods!"}`)
	x.own(200, `{"op":"add","resource":"x_goods","kind":"text","label":"On the list"}`)
	x.own(200, `{"op":"add","resource":"goods","kind":"text","label":"On the goods"}`)
	has(t, x.get("/api/add-ons?name=Mix&make=x_goods&make=goods"), `"on": "goods_2"`, `"on": "goods"`)
}

// Going back to before a file came keeps the file.
func TestAddonsBackKeepsTheFile(t *testing.T) {
	plate := `{"key":"p","on":"cars","label":"Plate","kind":"text"%s}`
	x := fleetOf(t, fleetCars, fmt.Sprintf(plate, ``))
	x.renew(2, fleetCars, fmt.Sprintf(plate, `,"listed":true`))
	var versions []struct{ ID any }
	if e := json.Unmarshal([]byte(x.get("/api/own-versions")), &versions); e != nil {
		t.Fatal(e)
	}
	x.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%v}`, versions[2].ID), 200)
	has(t, x.get("/api/add-ons"), `"used":1`, `"version":2`, `"newer":true`)
	without(t, x.cars(), `"listed":true`)
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	has(t, x.cars(), `"listed":true`)
}

// A choice that gets another name in the file takes its rules along.
func TestAddonsRenameTogether(t *testing.T) {
	file := `{"key":"why","on":"cars","label":"Why","kind":"text","needed":"when","when":[{"field":"state","op":"eq","values":[%[1]q]}]},{"key":"state","on":"cars","label":"State","kind":"choice","choices":["Drives",%[1]q]}
		,{"key":"how","on":"cars","label":"How","kind":"choice","choices":["a","b"],"depends":"state","allows":{%[1]q:["a"],"Drives":["b"]}}`
	x := fleetOf(t, fleetCars, fmt.Sprintf(file, "Broken"))
	without(t, x.renew(2, fleetCars, fmt.Sprintf(file, "Defect")), `"yours"`)
	has(t, x.cars(), `"values":["Defect"]`, `"allows":{"Defect":["a"],"Drives":["b"]}`)
	x.do("POST", "/api/x_cars", `{"x0a_name":"Van","x0a_x_state":"Defect"}`, 422)

	// Something else takes the name of a field that a rule and a calculation
	// still use, and of a list that a field still links to.
	x = fleetOf(t, fleetCars+`,{"key":"costs","name":"Costs"}`, `{"key":"state","on":"cars","label":"State","kind":"choice","choices":["Drives","Broken"]},{"key":"why","on":"cars","label":"Why","kind":"text","needed":"when","when":[{"field":"state","op":"eq","values":["Broken"]}]}
		,{"key":"cost","on":"cars","label":"Cost","kind":"number"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[cost] * 2"},{"key":"bill","on":"cars","label":"Bill","kind":"link","to":"costs"}`)
	said := x.renew(2, fleetCars+`,{"key":"costs2","name":"Costs"}`, `{"key":"state2","on":"cars","label":"State","kind":"yesno"},{"key":"why","on":"cars","label":"Why","kind":"text","needed":"when","when":[{"field":"state2","op":"eq","values":["true"]}]}
		,{"key":"cost2","on":"cars","label":"Cost","kind":"number"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[cost2] * 2"},{"key":"bill2","on":"cars","label":"Bill","kind":"link","to":"costs2"}`)
	has(t, said, `"do":"away","name":"State"`, `"do":"away","name":"Cost"`, `"do":"away","name":"Bill"`, `"do":"away","name":"Costs"`)
	all := x.cars() + x.get("/api/own-lists")
	without(t, all, `\u0000`)
	has(t, x.do("POST", "/api/x_cars", `{"x0a_name":"Van","x0a_x_cost_2":4}`, 200), `"x0a_x_twice":8`)
	has(t, x.get("/x_costs_2"), "<title>Costs</title>")
	// An error names it without what the trial put behind it.
	x.own(200, `{"op":"add","resource":"x_cars","kind":"formula","result":"number","label":"Mine","formula":"[Cost] * 3"}`)
	said = x.look(3, fleetCars, `{"key":"why","on":"cars","label":"Why","kind":"text"}`)
	has(t, said, "Cost is part of the calculation of Mine")

	// Lists change places, and a part without what it needs stays away.
	x = fleetOf(t, fleetCars, `{"key":"s","on":"cars","label":"S","kind":"choice","choices":["a","b"]}`)
	x.own(200, `{"op":"change","field":"x0a_x_s","choices":["b"]}`)
	said = x.renew(2, `{"key":"new","name":"Cars"},{"key":"cars","name":"Wagons"}`, `{"key":"s","on":"cars","label":"S","kind":"choice","choices":["a","b"]}
		,{"key":"n","on":"cars","label":"N","kind":"number","needed":"when","when":[{"field":"s","op":"eq","values":["a"]}]},{"key":"c","on":"cars","label":"C","kind":"formula","result":"number","formula":"[n] * 2"}`)
	has(t, said, `"do":"keep","name":"N"`, `"do":"keep","name":"C"`, `"name":"Wagons"`)

	// A list that was gone for one version has only what the file says.
	x = fleetOf(t, fleetCars+`,{"key":"costs","name":"Costs"}`, `{"key":"a","on":"costs","label":"A","kind":"text"},{"key":"b","on":"costs","label":"B","kind":"text"}`)
	x.renew(2, fleetCars, ``)
	has(t, x.renew(3, fleetCars+`,{"key":"costs","name":"Costs"}`, `{"key":"a","on":"costs","label":"A","kind":"text"}`), `"do":"away","name":"B"`)

	// People took B back, so the next version leaves it there.
	x.own(200, `{"op":"restore","field":"x0b_x_b"}`)
	x.own(200, `{"op":"change","field":"x0b_x_a","label":"Ours"}`)
	without(t, x.renew(4, fleetCars+`,{"key":"costs","name":"Costs","about":"New."}`, `{"key":"a","on":"costs","label":"A","kind":"text","listed":true}`), `"away"`)
	x.renew(5, fleetCars, ``)
	has(t, x.renew(6, fleetCars+`,{"key":"costs","name":"Costs"}`, `{"key":"a","on":"costs","label":"A","kind":"text"}`), `"do":"yours","name":"Ours"`)
	has(t, x.get("/api/own-fields?resource=x_costs"), `"label":"Ours"`)

	// A field that goes while its list is in the archive keeps its name there.
	two := `{"key":"a","on":"cars","label":"A","kind":"text"}`
	x = fleetOf(t, fleetCars, two+`,{"key":"b","on":"cars","label":"B","kind":"text"}`)
	x.lists(200, `{"op":"archive","list":"x_cars"}`)
	x.renew(2, fleetCars, two)
	x.lists(200, `{"op":"restore","list":"x_cars"}`)
	has(t, x.cars(), `"archived":[{`, `"label":"B"`)
	without(t, x.cars(), `\u0000`)

	// Nor does a calculation in such a list stand in the way.
	sum := `{"key":%[1]q,"on":"cars","label":"Cost","kind":"number","description":"write \\u0000"},{"key":"twice","on":"cars","label":"Twice","kind":"formula","result":"number","formula":"[%[1]s] * 2"}`
	x = fleetOf(t, fleetCars, fmt.Sprintf(sum, "cost"))
	x.lists(200, `{"op":"archive","list":"x_cars"}`)
	x.renew(2, fleetCars, fmt.Sprintf(sum, "cost2"))
	x.lists(200, `{"op":"restore","list":"x_cars"}`)
	has(t, x.cars(), `"formula":"[Cost] * 2"`)

	// A condition goes on with the choices that are left.
	x = fleetOf(t, fleetCars, `{"key":"s","on":"cars","label":"S","kind":"choice","choices":["a","b","c"]}`)
	x.own(200, `{"op":"change","field":"x0a_x_s","choices":["b","c"]}`)
	x.renew(2, fleetCars, `{"key":"s","on":"cars","label":"S","kind":"choice","choices":["a","b","c"]},{"key":"n","on":"cars","label":"N","kind":"number","needed":"when","when":[{"field":"s","op":"eq","values":["a","b"]}]}`)
	has(t, x.cars(), `"values":["b"]`)

	// Going back to when it was only in the catalogue forgets nothing.
	x = fleetOf(t, fleetCars, `{"key":"plate","on":"cars","label":"Plate","kind":"text"}`)
	x.own(200, `{"op":"change","field":"x0a_x_plate","label":"Ours"}`)
	var versions []struct{ ID any }
	if e := json.Unmarshal([]byte(x.get("/api/own-versions")), &versions); e != nil {
		t.Fatal(e)
	}
	x.do("POST", "/api/own-versions", fmt.Sprintf(`{"version":%v}`, versions[2].ID), 200)
	has(t, x.get("/api/add-ons"), `"active":false`)
	x.do("POST", "/api/add-ons", `{"op":"install","addon":"fleet"}`, 200)
	has(t, x.cars(), `"label":"Ours"`)
}
