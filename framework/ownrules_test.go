package binnenkern_test

import (
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

func (a *suite) patch(path string, status int, body string) string {
	a.t.Helper()
	route, _, _ := strings.Cut(path, "/")
	version := map[string]string{"customers": "cus", "buys": "buy", "bills": "bil"}[route] + "_version"
	return a.do("PATCH", "/api/"+path, fmt.Sprintf(`{%q:%v,%s}`, version, a.one(path)[version], body), status)
}

// says checks that a refusal has these words.
func says(t *testing.T, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Fatalf("no %q in %s", w, text)
		}
	}
}

func TestOwnUnique(t *testing.T) {
	a, check := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"customers","kind":"text","label":"Code","unique":true}`)
	a.patch("customers/1", 200, `"cus_x_code":" A-1 "`)
	if v := a.one("customers/1")["cus_x_code"]; v != "A-1" {
		t.Fatal(v)
	}
	says(t, a.patch("customers/2", 422, `"cus_x_code":"A-1"`), "Code A-1 is already used by another customer")
	a.patch("customers/2", 200, `"cus_x_code":"a-1"`)
	// Nothing is no value, so many can have that.
	a.patch("customers/2", 200, `"cus_x_code":""`)
	a.patch("customers/3", 200, `"cus_x_code":null`)
	a.do("POST", "/api/customers/each", `{"rows":[{"id":2,"version":3},{"id":3,"version":1}],"values":{"cus_x_code":"B"}}`, 422)
	// Only what can differ gets it.
	a.own(422, `{"op":"add","resource":"customers","kind":"yesno","label":"Good","unique":true}`)
	a.own(422, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["A"],"unique":true}`)

	// Off, and on again only when every record differs.
	a.own(200, `{"op":"change","field":"cus_x_code","unique":false}`)
	a.patch("customers/2", 200, `"cus_x_code":"A-1"`)
	f := a.own(422, `{"op":"change","field":"cus_x_code","unique":true}`)
	says(t, f.Label, "have the same Code, A-1")
	a.patch("customers/2", 200, `"cus_x_code":"A-2"`)
	a.own(200, `{"op":"change","field":"cus_x_code","unique":true}`)
	a.patch("customers/2", 422, `"cus_x_code":"A-1"`)
	has(t, a.get("/api/own-fields?resource=customers"), `"unique":true`, "Different for every record")
	a.own(200, `{"op":"archive","field":"cus_x_code"}`)
	a.own(200, `{"op":"restore","field":"cus_x_code"}`)
	a.patch("customers/2", 422, `"cus_x_code":"A-1"`)

	// A link that is unique ties one record to one other.
	a.own(200, `{"op":"add","resource":"customers","kind":"link","label":"Guide","to":"users","unique":true}`)
	a.patch("customers/1", 200, `"cus_usr_x_guide_fk":2`)
	says(t, a.patch("customers/2", 422, `"cus_usr_x_guide_fk":2`), "guide is already used by another customer")
	a.own(200, `{"op":"add","resource":"customers","kind":"number","label":"Place","unique":true}`)
	a.patch("customers/1", 200, `"cus_x_place":0`)
	a.patch("customers/2", 422, `"cus_x_place":0`)
	check("/api/customers")
}

// Two servers that save the same value at the same moment keep one of them.
func TestOwnUniqueAtOnce(t *testing.T) {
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
	a.own(200, `{"op":"add","resource":"customers","kind":"text","label":"Code","unique":true}`)
	const tries = 8
	for round := range 5 {
		var work sync.WaitGroup
		for i := range tries {
			h := a.h
			if i%2 == 1 {
				h = b.h
			}
			work.Go(func() {
				// Whoever hears that the others were first tries again.
				for range 200 {
					r := httptest.NewRequest("POST", "http://localhost/api/customers", strings.NewReader(fmt.Sprintf(`{"cus_name":"New %d","cus_x_code":"R-%d"}`, i, round)))
					r.Header.Set("Authorization", "Bearer admin")
					r.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, r)
					if w.Code == 200 || w.Code == 422 {
						return
					}
					if w.Code != 409 && w.Code != 503 {
						t.Error(w.Code, w.Body)
						return
					}
				}
			})
		}
		work.Wait()
	}
	db, e := sql.Open("pgx", url)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var schema string
	if e = db.QueryRow("SELECT schemaname FROM pg_tables WHERE tablename='customer_cus' AND schemaname LIKE 'bk\\_%'").Scan(&schema); e != nil {
		t.Fatal(e)
	}
	var n, codes int
	if e = db.QueryRow(`SELECT count(cus_x_code),count(DISTINCT cus_x_code) FROM "`+schema+`".customer_cus`).Scan(&n, &codes); e != nil || n != 5 || codes != 5 {
		t.Fatal(n, codes, e)
	}
	// The table refuses it as well, whatever comes in another way.
	if _, e = db.Exec(`UPDATE "` + schema + `".customer_cus SET cus_x_code='R-1'`); e == nil {
		t.Fatal("no constraint")
	}
	a.own(200, `{"op":"change","field":"cus_x_code","unique":false}`)
	if _, e = db.Exec(`UPDATE "` + schema + `".customer_cus SET cus_x_code='R-1' WHERE cus_x_code='R-2'`); e != nil {
		t.Fatal("still a constraint:", e)
	}
}

func TestOwnNeeded(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Tier","choices":["Gold","Silver"]}`)
	old := a.made("customers", "cus", `{"cus_name":"Before","cus_x_tier":"Gold"}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"text","label":"Contact","needed":"when","when":[{"field":"cus_x_tier","op":"eq","values":["Gold"]}]}`)
	has(t, a.get("/api/own-fields?resource=customers"), "Needed when Tier is Gold")
	a.do("POST", "/api/customers", `{"cus_name":"One","cus_x_tier":"Silver"}`, 200)
	says(t, a.do("POST", "/api/customers", `{"cus_name":"Two","cus_x_tier":"Gold"}`, 422), "Fill in Contact. It is needed when Tier is Gold")
	id := a.made("customers", "cus", `{"cus_name":"Two","cus_x_tier":"Gold","cus_x_contact":"Ada"}`)
	at := fmt.Sprintf("customers/%d", id)
	a.patch(at, 422, `"cus_x_contact":null`)
	a.patch(at, 200, `"cus_x_contact":null,"cus_x_tier":"Silver"`)
	a.patch(at, 422, `"cus_x_tier":"Gold"`)
	a.patch(at, 200, `"cus_x_tier":"Gold","cus_x_contact":"Eve"`)
	// What lacked it before can still change in other ways.
	a.patch(fmt.Sprintf("customers/%d", old), 200, `"cus_name":"Still"`)

	// The form hears it while somebody fills it in.
	form := func(more string) string {
		return a.do("POST", "/query/rules", "_resource=customers&cus_name=X&"+more, 200)
	}
	has(t, form("cus_x_tier=Gold"), `"cus_x_contact":{"needed":true}`)
	has(t, form("cus_x_tier=Silver"), `"cus_x_contact":{"needed":false}`)
	has(t, a.do("POST", "/query/rules", fmt.Sprintf("_resource=customers&_id=%d&cus_x_contact=", old), 200), `"needed":false`)
	a.do("POST", "/query/rules", "_resource=customers&_id=999", 404)

	// Another name for the choice goes along, and the field cannot leave.
	a.own(200, `{"op":"change","field":"cus_x_tier","choices":[{"name":"Top","was":"Gold"},{"name":"Silver"}]}`)
	says(t, a.do("POST", "/api/customers", `{"cus_name":"Three","cus_x_tier":"Top"}`, 422), "when Tier is Top")
	says(t, a.own(422, `{"op":"archive","field":"cus_x_tier"}`).Label, "decides about Contact")
	a.own(200, `{"op":"change","field":"cus_x_contact","needed":""}`)
	a.do("POST", "/api/customers", `{"cus_name":"Three","cus_x_tier":"Top"}`, 200)
	a.own(200, `{"op":"archive","field":"cus_x_tier"}`)
	for _, body := range []string{
		`"needed":"when"`, `"needed":"often"`, `"when":[{"field":"cus_x_contact","op":"present"}]`, `"when":[{"field":"cus_nothing","op":"eq","values":["1"]}]`, `"when":[{"field":"cus_name","op":"gt"}]`, `"when":"x"`,
	} {
		a.own(422, `{"op":"change","field":"cus_x_contact",`+body+`}`)
	}
}

// A step in the work counts too, and so does what the lines add up to.
func TestOwnNeededOnDocuments(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Reason","when":[{"field":"buy_status","op":"eq","values":["Dropped"]}]}`)
	id := a.buy("Rope")
	at := fmt.Sprintf("buys/%d", id)
	drop := func(status int) string {
		return a.do("POST", "/api/actions/drop", fmt.Sprintf(`{"id":%d,"version":%v,"buy_day":"2026-07-02"}`, id, a.one(at)["buy_version"]), status)
	}
	says(t, drop(422), "Fill in Reason. It is needed when status is Dropped")
	if x := a.one(at); x["buy_status"] != "Asked" {
		t.Fatal(x)
	}
	a.patch(at, 200, `"buy_x_reason":"Too late"`)
	drop(200)
	// Somebody who may not fill it in is not asked.
	a.own(200, `{"op":"change","field":"buy_x_reason","guarded":true}`)
	id = a.buy("Saw")
	at = fmt.Sprintf("buys/%d", id)
	a.token = "clerk"
	drop(200)
	// Nor told about what they do not see.
	a.token = "admin"
	a.own(200, `{"op":"add","resource":"customers","kind":"yesno","label":"Risky","limited":true}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"yesno","label":"Risky","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"buys","kind":"text","label":"Note","when":[{"field":"buy_x_risky","op":"missing"}]}`)
	a.token = "clerk"
	text := a.do("POST", "/api/buys", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5}]}`, 422)
	says(t, text, "Fill in Note")
	if strings.Contains(text, "Risky") {
		t.Fatal(text)
	}
}

func TestOwnDepends(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"Country","choices":["Spain","France","Peru"]}`)
	a.own(200, `{"op":"add","resource":"customers","kind":"choice","label":"City","choices":["Madrid","Paris","Lyon"],"depends":"cus_x_country","allows":{"Spain":["Madrid"],"France":["Paris","Lyon"]}}`)
	give := func(status int, body string) string {
		t.Helper()
		return a.patch("customers/1", status, body)
	}
	says(t, give(422, `"cus_x_city":"Paris"`), "choose Country before City")
	give(200, `"cus_x_country":"France","cus_x_city":"Paris"`)
	says(t, give(422, `"cus_x_city":"Madrid"`), "City cannot be Madrid when Country is France")
	says(t, give(422, `"cus_x_country":"Spain"`), "City cannot be Paris when Country is Spain. Choose another City")
	// A value without a list goes with everything.
	give(200, `"cus_x_country":"Peru"`)
	give(200, `"cus_x_country":"Spain","cus_x_city":"Madrid"`)
	if html := a.do("POST", "/query/field", "resource=customers&id=1&field=cus_x_city", 200); strings.Contains(html, "Paris") || !strings.Contains(html, "Madrid") {
		t.Fatal(html)
	}
	if text := a.do("POST", "/query/choices", "resource=customers&field=cus_x_city&rows=1", 200); strings.Contains(text, "Paris") || !strings.Contains(text, "Madrid") {
		t.Fatal(text)
	}
	has(t, a.do("POST", "/query/rules", "_resource=customers&cus_x_country=France", 200), `"choices":["Paris","Lyon"]`, `"first":""`)
	has(t, a.do("POST", "/query/rules", "_resource=customers&cus_x_country=", 200), `"choices":[]`, `"first":"Country"`)

	// Names change on both sides, and what goes away leaves the lists.
	a.own(200, `{"op":"change","field":"cus_x_country","choices":[{"name":"Espana","was":"Spain"},{"name":"France"}]}`)
	a.own(200, `{"op":"change","field":"cus_x_city","choices":[{"name":"Madrid City","was":"Madrid"},{"name":"Paris"},{"name":"Lyon"},{"name":"Nice"}]}`)
	has(t, a.get("/api/own-fields?resource=customers"), `"allows":{"Espana":["Madrid City"],"France":["Paris","Lyon"]}`)
	if x := a.one("customers/1"); x["cus_x_country"] != "Espana" || x["cus_x_city"] != "Madrid City" {
		t.Fatal(x)
	}
	give(422, `"cus_x_city":"Lyon"`)
	a.own(422, `{"op":"archive","field":"cus_x_country"}`)
	for _, body := range []string{`"depends":"cus_name"`, `"depends":"cus_x_city"`, `"allows":{"Mars":["Paris"]}`, `"allows":{"France":["Rome"]}`} {
		a.own(422, `{"op":"change","field":"cus_x_city",`+body+`}`)
	}
	a.own(422, `{"op":"change","field":"cus_x_country","depends":"cus_x_city"}`)
	a.own(200, `{"op":"change","field":"cus_x_city","depends":""}`)
	give(200, `"cus_x_city":"Lyon"`)
	a.own(200, `{"op":"archive","field":"cus_x_country"}`)
}

func TestOwnBounds(t *testing.T) {
	a, _ := house(t, ownHouse()...)
	a.own(200, `{"op":"add","resource":"customers","kind":"number","label":"Score"}`)
	a.patch("customers/1", 200, `"cus_x_score":50`)
	a.own(200, `{"op":"change","field":"cus_x_score","lowest":0,"highest":"10"}`)
	has(t, a.get("/api/own-fields?resource=customers"), "From 0 to 10")
	a.patch("customers/1", 200, `"cus_name":"Harbor 2","cus_x_score":50`)
	says(t, a.patch("customers/1", 422, `"cus_x_score":11`), "Score can be 10 at most")
	says(t, a.patch("customers/1", 422, `"cus_x_score":-1`), "Score has to be at least 0")
	a.patch("customers/1", 200, `"cus_x_score":0`)
	a.own(422, `{"op":"change","field":"cus_x_score","lowest":20}`)
	a.own(422, `{"op":"change","field":"cus_x_score","lowest":"much"}`)
	a.own(200, `{"op":"change","field":"cus_x_score","lowest":"","highest":null}`)
	a.patch("customers/1", 200, `"cus_x_score":-5`)
}

// The lines of a document have fields of an administrator as well, with the
// same rules, and they go along to a document that is made out of it.
func TestOwnLines(t *testing.T) {
	a, check := house(t, ownHouse(
		`"Resources":["customers","buys","bills","goods"]`, `"Resources":["customers","buys","bills","goods","buy_lines","sale_lines"]`,
		`"Presentation":{`, `"Presentation":{"buy_lines":{"Columns":["byl_act_fk","byl_amount"]},`,
		`"Lifecycles":{`, `"Workflows":{"again":{"Resource":"buys","On":"approve","Steps":[{"Create":{"Create":"sales","Values":{"sal_cus_fk":1},"Lines":[{"Into":"sale_lines","Each":"buy_lines","Values":{"sln_god_fk":1,"sln_count":1,"sln_amount":"$byl_amount"}}]}}]}},"Lifecycles":{`)...)
	color := a.own(200, `{"op":"add","resource":"buy_lines","kind":"choice","label":"Color","choices":["Red","Blue"],"printed":true}`)
	if color.Field != "byl_x_color" {
		t.Fatal(color)
	}
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"text","label":"Engraving","needed":"when","when":[{"field":"byl_x_color","op":"eq","values":["Red"]}]}`)
	a.own(200, `{"op":"add","resource":"sale_lines","kind":"choice","label":"Color","choices":["Red","Blue"]}`)
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"formula","label":"Twice","formula":"[amount] × 2"}`)
	says(t, a.own(422, `{"op":"add","resource":"buy_lines","kind":"text","label":"Code","unique":true}`).Label, "no other line")

	// What only some roles see goes along to those roles at most.
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"number","label":"Margin","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"sale_lines","kind":"number","label":"Margin","limited":true,"seen":["clerk"]}`)
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"number","label":"Rebate","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"sale_lines","kind":"number","label":"Rebate","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"number","label":"Bonus","limited":true,"seen":["chief"]}`)
	a.own(200, `{"op":"add","resource":"sale_lines","kind":"number","label":"Bonus"}`)

	buy := func(status int, lines string) string {
		t.Helper()
		return a.do("POST", "/api/buys", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[`+lines+`]}`, status)
	}
	says(t, buy(422, `{"byl_act_fk":2,"byl_amount":5,"byl_x_color":"Red"}`), "Fill in Engraving")
	says(t, buy(422, `{"byl_act_fk":2,"byl_amount":5,"byl_x_color":"Green"}`), "on line 1: must be one of Red, Blue")
	id := a.made("buys", "buy", `{"buy_name":"Rope","buy_day":"2026-07-01","buy_lines":[{"byl_act_fk":2,"byl_amount":5,"byl_x_color":"Red","byl_x_engraving":"Ada","byl_x_margin":41,"byl_x_rebate":42,"byl_x_bonus":43},{"byl_act_fk":3,"byl_amount":7}]}`)
	text := a.get(fmt.Sprintf("/api/buy_lines?where=byl_buy_fk:eq:%d", id))
	has(t, text, `"byl_x_color":"Red"`, `"byl_x_engraving":"Ada"`, `"byl_x_twice":10`)
	has(t, a.do("POST", "/query/rules", "_resource=buys&buy_lines[0][byl_x_color]=Red&buy_lines[1][byl_x_color]=Blue", 200), `"buy_lines[0][byl_x_engraving]":{"needed":true}`, `"buy_lines[1][byl_x_engraving]":{"needed":false}`)

	a.do("POST", "/api/actions/approve", fmt.Sprintf(`{"id":%d,"version":1}`, id), 200)
	has(t, a.get("/api/sale_lines"), `"sln_x_color":"Red"`, `"sln_x_rebate":42`)
	without(t, a.get("/api/sale_lines"), ":41", ":43")

	file := a.get("/export/buys?_lines=buy_lines&where=buy_name:eq:Rope")
	has(t, file, "Number,Buy,act,amount,Color,Engraving,Twice,Margin,Rebate,Bonus\r\nBUY-1,Rope,Travel,5.00,Red,Ada,10.00,41,42,43\r\n", "BUY-1,Rope,Tools,7.00,,,14.00")
	a.do("GET", "/export/buys?_lines=sale_lines", "", 404)

	// Whoever may not see a field does not see it on a line either.
	a.own(200, `{"op":"change","field":"byl_x_engraving","limited":true}`)
	a.token = "clerk"
	without(t, a.get("/api/buy_lines"), "engraving", "Ada")
	has(t, a.get("/api/buy_lines"), "byl_x_color")
	a.token = "admin"
	a.own(200, `{"op":"add","resource":"buy_lines","kind":"text","label":"Remark","required":true,"also":["sale_lines"]}`)
	has(t, a.get("/api/own-fields?resource=sale_lines"), `"sln_x_remark"`, `"alike":["buy_lines"]`)
	a.own(422, `{"op":"add","resource":"buy_lines","kind":"text","label":"Color 2","also":["users"]}`)
	check("/api/buy_lines", "/api/sale_lines")
}
