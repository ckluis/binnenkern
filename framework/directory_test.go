package binnenkern

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// registrar is the directory of a company, as a program that writes here.
type registrar struct {
	t   *testing.T
	p   *porch
	key string
}

var directoryKeyShown = regexp.MustCompile(`value="(bks_[A-Za-z0-9_-]+)"`)

func (p *porch) registrar(boss *guest, form ...string) *registrar {
	p.t.Helper()
	if len(form) == 0 {
		form = []string{"do", "start", "role", "rep"}
	}
	out := boss.post("/app/access/directory", 200, append(form, "old", testWords)...)
	m := directoryKeyShown.FindStringSubmatch(out.body)
	if m == nil {
		p.t.Fatal("no key: ", said(out.body))
	}
	return &registrar{p.t, p, m[1]}
}
func (c *registrar) do(method, path, body string) (int, Row) {
	c.t.Helper()
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "10.9.9.9")
	r.Header.Set("Content-Type", "application/scim+json")
	if c.key != "" {
		r.Header.Set("Authorization", "Bearer "+c.key)
	}
	w := httptest.NewRecorder()
	c.p.a.Handler().ServeHTTP(w, r)
	out := Row{}
	if w.Body.Len() > 0 {
		if e := json.Unmarshal(w.Body.Bytes(), &out); e != nil {
			c.t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if w.Header().Get("Content-Type") != "application/scim+json; charset=utf-8" {
			c.t.Fatal(w.Header())
		}
	}
	return w.Code, out
}
func (c *registrar) want(code int, method, path, body string) Row {
	c.t.Helper()
	got, out := c.do(method, "/app/scim/v2/"+path, body)
	if got != code {
		c.t.Fatalf("%s %s: %d, wanted %d: %v", method, path, got, code, out)
	}
	return out
}
func (c *registrar) add(user, name, external string) string {
	c.t.Helper()
	return c.want(201, "POST", "Users", fmt.Sprintf(`{"schemas":["%sUser"],"userName":%q,"externalId":%q,"displayName":%q,"active":true,"title":"kept elsewhere","emails":[{"value":%q,"primary":true}]}`, scimSchema, user, external, name, user))["id"].(string)
}
func (c *registrar) patch(code int, path string, ops string) Row {
	c.t.Helper()
	return c.want(code, "PATCH", path, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[`+ops+`]}`)
}
func (c *registrar) stands(id string) *account {
	c.t.Helper()
	if _, e := c.p.a.door.look(c.t.Context(), ""); e != nil {
		c.t.Fatal(e)
	}
	x := c.p.a.door.find(func(x *account) bool { return x.ID == parseID(id) })
	if x == nil {
		c.t.Fatal("nobody with number ", id)
	}
	return x
}

func TestDirectory(t *testing.T) {
	x := newSAML(t)
	p := samlPorch(t, x, nil)
	boss := p.boss()
	x.connect(boss)
	page := boss.get("/app/access?tab=directory", 200).body
	holds(t, page, "Connect your directory")
	lacks(t, page, `value="admin"`)
	for _, bad := range [][]string{{"do", "start", "role", "rep", "old", "wrong"}, {"do", "start", "role", "admin", "old", testWords}, {"do", "start", "old", testWords}, {"do", "renew", "old", testWords}} {
		boss.post("/app/access/directory", 200, bad...)
		if p.a.door.listed() != nil {
			t.Fatal("connected by ", bad)
		}
	}
	if code, _ := (&registrar{t, p, "bks_x"}).do("GET", "/app/scim/v2/Users", ""); code != 401 {
		t.Fatal("open before it is connected: ", code)
	}
	c := p.registrar(boss)
	holds(t, boss.get("/app/access?tab=directory", 200).body, "http://localhost/app/scim/v2")
	lacks(t, boss.get("/app/access?tab=directory", 200).body, c.key)
	for _, path := range []string{"ServiceProviderConfig", "ResourceTypes", "ResourceTypes/User", "Schemas", "Schemas/" + scimSchema + "User"} {
		c.want(200, "GET", path, "")
	}

	// Somebody new is in the list, and comes in through the company.
	id := c.add("Maya@Example.com", "Maya de Vries", "m1")
	got := c.want(200, "GET", "Users/"+id, "")
	if got["userName"] != "Maya@Example.com" || got["active"] != true || got["externalId"] != "m1" || got["displayName"] != "Maya de Vries" {
		t.Fatal(got)
	}
	me := c.stands(id)
	if me.Login != "maya@example.com" || me.Role != "rep" || p.a.userName(me.User) != "Maya de Vries" || me.User == 1 {
		t.Fatalf("%+v", me)
	}
	holds(t, boss.get("/app/access", 200).body, "Not signed in yet")
	// Before the first sign-in there is nothing to withdraw, only to stop.
	lacks(t, boss.get("/app/access?person="+id, 200).body, "Withdraw the invitation")
	boss.says(boss.post("/app/access", 200, "do", "withdraw", "person", id), "Stop the access instead")
	boss.post("/app/access", 200, "do", "stop", "person", id)
	if out := c.patch(200, "Users/"+id, `{"op":"replace","value":{"active":true}}`); out["active"] != false {
		t.Fatal(out)
	}
	boss.post("/app/access", 200, "do", "back", "person", id)
	x.subject, x.email = "s-maya", "maya@example.com"
	maya := p.guest("10.0.0.2")
	x.enter(maya, 303, nil)
	maya.get("/app/opportunities", 200)

	// It finds people in the ways that directories use.
	for filter, n := range map[string]int{`userName eq "MAYA@example.com"`: 1, `externalId eq "m1"`: 1, `emails[type eq "work"].value eq "maya@example.com"`: 1, `userName eq "nobody"`: 0, `externalId eq ""`: 0, scimSchema + `User:userName eq "maya@example.com"`: 1, "": 2} {
		if out := c.want(200, "GET", "Users?filter="+url.QueryEscape(filter), ""); out["totalResults"] != float64(n) {
			t.Fatal(filter, out)
		}
	}
	c.want(400, "GET", "Users?filter="+url.QueryEscape(`password eq "x"`), "")
	c.want(400, "GET", "Users?filter="+url.QueryEscape(`userName eq "a" or userName eq "b"`), "")
	if out := c.want(200, "GET", "Users?startIndex=2&count=1", ""); len(out["Resources"].([]any)) != 1 || out["totalResults"] != 2.0 {
		t.Fatal(out)
	}

	// A change of the name and the address. The session ends with the address.
	c.patch(200, "Users/"+id, `{"op":"Replace","path":"displayName","value":"Maya Jansen"},{"op":"Add","path":"title","value":"Boss"}`)
	if me = c.stands(id); me.Name != "Maya Jansen" || p.a.userName(me.User) != "Maya Jansen" {
		t.Fatal(me.Name, p.a.userName(me.User))
	}
	maya.get("/app/opportunities", 200)
	c.patch(200, "Users/"+id, `{"op":"replace","value":{"userName":"maya.jansen@example.com","name":{"givenName":"Maya","familyName":"J."}}}`)
	if me = c.stands(id); me.Login != "maya.jansen@example.com" || me.Name != "Maya J." {
		t.Fatalf("%+v", me)
	}
	maya.get("/app/opportunities", 303)
	x.enter(maya, 303, nil)

	// Whoever leaves is out at once, and comes back as the same person.
	c.patch(200, "Users/"+id, `{"op":"Replace","path":"active","value":"False"}`)
	maya.get("/app/opportunities", 303)
	maya.says(x.enter(maya, 422, nil), "Your access was stopped")
	c.want(200, "PUT", "Users/"+id, `{"userName":"maya.jansen@example.com","externalId":"m1","displayName":"Maya Jansen","active":true}`)
	x.enter(maya, 303, nil)

	// Whom an administrator stopped stays out.
	boss.post("/app/access", 200, "do", "stop", "person", id)
	if out := c.patch(200, "Users/"+id, `{"op":"replace","value":{"active":true}}`); out["active"] != false {
		t.Fatal(out)
	}
	c.patch(200, "Users/"+id, `{"op":"replace","value":{"active":false}}`)
	c.patch(200, "Users/"+id, `{"op":"replace","value":{"active":true}}`)
	x.enter(maya, 422, nil)
	boss.post("/app/access", 200, "do", "back", "person", id)
	x.enter(maya, 303, nil)

	// Somebody who is removed is gone for the directory, and not here.
	c.want(204, "DELETE", "Users/"+id, "")
	c.want(404, "GET", "Users/"+id, "")
	c.want(404, "DELETE", "Users/"+id, "")
	c.want(404, "PATCH", "Users/"+id, `{"Operations":[{"op":"replace","value":{"active":true}}]}`)
	if out := c.want(200, "GET", "Users", ""); out["totalResults"] != 1.0 {
		t.Fatal(out)
	}
	maya.get("/app/opportunities", 303)
	if me = c.stands(id); !me.Stopped || p.a.userName(me.User) == "" {
		t.Fatalf("%+v", me)
	}
	// An address that goes to somebody else does not bring what was there.
	c.want(409, "POST", "Users", `{"userName":"maya.jansen@example.com","externalId":"other","displayName":"Another Maya"}`)
	c.want(409, "POST", "Users", `{"userName":"maya.jansen@example.com","displayName":"Another Maya"}`)
	if again := c.add("maya.jansen@example.com", "Maya Jansen", "m1"); again != id {
		t.Fatal(again, id)
	}
	x.subject = "s-somebody"
	x.email = "maya.jansen@example.com"
	maya.says(x.enter(maya, 422, nil), "knows somebody else")
	x.subject = "s-maya"
	x.enter(maya, 303, nil)

	// What cannot be is refused with a reason, and leaves nothing behind.
	users := len(p.a.state.all(p.a.config.IdentityResource))
	for body, code := range map[string]int{`{}`: 400, `[]`: 400, `{"userName":""}`: 400, `{"userName":5}`: 400, `{"userName":"a b c"}`: 400, `{"userName":"boss@example.com"}`: 409, `{"userName":"MAYA.jansen@example.com","externalId":"m1"}`: 409, `{"userName":"x@example.com","active":"maybe"}`: 400, `{"userName":"` + strings.Repeat("x", 300) + `"}`: 400} {
		c.want(code, "POST", "Users", body)
	}
	if n := len(p.a.state.all(p.a.config.IdentityResource)); n != users {
		t.Fatal("somebody stayed behind")
	}
	for _, ops := range []string{``, `{"op":"move","path":"active"}`, `{"op":"remove","path":"userName"}`, `{"op":"remove","path":"active"}`, `{"op":"replace","value":"x"}`, `{"op":"replace","path":"userName","value":""}`} {
		c.patch(400, "Users/"+id, ops)
	}
	c.want(405, "POST", "Users/"+id, `{}`)
	c.want(405, "DELETE", "Users", "")
	c.want(404, "GET", "Users/99999", "")
	c.want(404, "GET", "Bulk", "")
	c.want(405, "POST", "Bulk", `{}`)

	// The log says who did it.
	log := boss.get("/app/access?tab=log", 200).body
	for _, s := range []string{"Connected the directory", "Added by the directory as Seller", "Address changed by the directory, was maya@example.com", "Access stopped by the directory", "Let back in by the directory", "Removed by the directory", "Came back from the directory"} {
		holds(t, log, s)
	}

	// A person whose login is another word than the address is found by both.
	two := c.want(201, "POST", "Users", `{"userName":"rosa@corp.example","externalId":"r1","name":{"givenName":"Rosa","familyName":"Bakker"},"emails":[{"value":"rosa.bakker@example.com","type":"work"}]}`)["id"].(string)
	x.subject, x.email = "s-rosa", "Rosa.Bakker@example.com"
	x.enter(p.guest("10.0.0.3"), 303, nil)
	if y := c.stands(two); y.Login != "rosa@corp.example" || y.Provider != "saml "+x.entity+" s-rosa" || y.Name != "Rosa Bakker" {
		t.Fatalf("%+v", y)
	}

	// A new key ends the older one, and without a directory there is none.
	old := *c
	c = p.registrar(boss, "do", "renew")
	old.want(401, "GET", "Users", "")
	c.want(200, "GET", "Users", "")
	p.a.Close()
	p.start(false)
	c.want(200, "GET", "Users/"+two, "")
	boss.post("/app/access/directory", 303, "do", "end", "old", testWords)
	c.want(401, "GET", "Users", "")
	x.enter(p.guest("10.0.0.3"), 303, nil)
}

// Groups decide which role somebody has.
func TestDirectoryGroups(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	c := p.registrar(boss)
	one, two := c.add("one@example.com", "One", "1"), c.add("two@example.com", "Two", "2")
	other := ""
	for role := range p.a.config.Policies {
		if role != "rep" && other == "" {
			other = role
		}
	}
	group := func(name string, ids ...string) string {
		var members []string
		for _, id := range ids {
			members = append(members, fmt.Sprintf(`{"value":%q}`, id))
		}
		return c.want(201, "POST", "Groups", fmt.Sprintf(`{"displayName":%q,"externalId":"x","members":[%s]}`, name, strings.Join(members, ",")))["id"].(string)
	}
	bosses := "1" // The first account is the administrator.
	buyers, sellers := group("Buyers", one, bosses, "9999", "x"), group("Sellers")
	c.want(409, "POST", "Groups", `{"displayName":"buyers"}`)
	c.want(400, "POST", "Groups", `{}`)
	if c.stands(one).Role != "rep" {
		t.Fatal("a group decided before anybody said so")
	}
	save := func(more ...string) {
		t.Helper()
		if out := boss.do("POST", "/app/access/directory", twos(append([]string{"do", "save", "role", "rep", "old", testWords}, more...))); out.code != 303 {
			t.Fatal(said(out.body))
		}
	}
	boss.says(boss.post("/app/access/directory", 200, "do", "save", "role", "rep", "role_"+buyers, "admin", "old", testWords), "Choose a role")
	save("role_"+buyers, other, "role_"+sellers, "rep")
	if c.stands(one).Role != other || c.stands(two).Role != "rep" || c.stands(bosses).Role != "admin" {
		t.Fatal(c.stands(one).Role, c.stands(two).Role, c.stands(bosses).Role)
	}
	holds(t, boss.get("/app/access?person="+one, 200).body, "A group of the directory decides this role")
	holds(t, boss.get("/app/access?tab=directory", 200).body, "Buyers")
	c.patch(200, "Groups/"+buyers, fmt.Sprintf(`{"op":"Add","path":"members","value":[{"value":%q}]}`, two))
	if c.stands(two).Role != other {
		t.Fatal(c.stands(two).Role)
	}
	// In both, the first one counts.
	c.patch(200, "Groups/"+sellers, fmt.Sprintf(`{"op":"add","path":"members","value":[{"value":%q}]}`, two))
	if c.stands(two).Role != other {
		t.Fatal(c.stands(two).Role)
	}
	save("role_"+buyers, other, "role_"+sellers, "rep", "order_"+buyers, "2", "order_"+sellers, "1")
	if c.stands(two).Role != "rep" || c.stands(one).Role != other {
		t.Fatal(c.stands(two).Role)
	}
	if out := c.want(200, "GET", "Groups/"+buyers, ""); len(out["members"].([]any)) != 3 {
		t.Fatal(out)
	}
	if out := c.want(200, "GET", "Groups?excludedAttributes=members&filter="+url.QueryEscape(`displayName eq "buyers"`), ""); out["totalResults"] != 1.0 || strings.Contains(fmt.Sprint(out), "members") {
		t.Fatal(out)
	}
	if out := c.want(200, "GET", "Users/"+two, ""); len(out["groups"].([]any)) != 2 {
		t.Fatal(out)
	}
	c.patch(200, "Groups/"+buyers, fmt.Sprintf(`{"op":"remove","path":"members[value eq \"%s\"]"}`, one))
	if c.stands(one).Role != "rep" {
		t.Fatal("kept the role without the group")
	}
	c.want(200, "PUT", "Groups/"+buyers, fmt.Sprintf(`{"displayName":"Purchasing","members":[{"value":%q}]}`, one))
	if c.stands(one).Role != other {
		t.Fatal(c.stands(one).Role)
	}
	c.want(204, "DELETE", "Users/"+one, "")
	if out := c.want(200, "GET", "Groups/"+buyers, ""); len(out["members"].([]any)) != 0 || out["displayName"] != "Purchasing" {
		t.Fatal(out)
	}
	// Nobody who came back has the role of before.
	if c.add("one@example.com", "One", "1") != one || c.stands(one).Role != "rep" {
		t.Fatal(c.stands(one).Role)
	}
	c.want(204, "DELETE", "Groups/"+buyers, "")
	c.want(404, "GET", "Groups/"+buyers, "")
	c.want(404, "PATCH", "Groups/"+buyers, `{"Operations":[{"op":"replace","path":"displayName","value":"x"}]}`)
}

// Whoever has the key of the directory gets no further than the list of people.
func TestDirectoryLimits(t *testing.T) {
	p := newPorch(t, nil)
	boss := p.boss()
	c := p.registrar(boss)
	const admin = "1"
	if c.stands(admin).Role != "admin" {
		t.Fatal("this is not the administrator")
	}

	// The last administrator stays, and keeps the address.
	c.patch(403, "Users/"+admin, `{"op":"replace","path":"active","value":false}`)
	c.patch(200, "Users/"+admin, `{"op":"replace","path":"userName","value":"thief@example.com"}`)
	c.want(403, "DELETE", "Users/"+admin, "")
	c.want(403, "PUT", "Users/"+admin, `{"userName":"boss@example.com","active":false}`)
	boss.get("/app/access", 200)
	c.patch(200, "Users/"+admin, `{"op":"replace","path":"emails[type eq \"work\"].value","value":"thief@example.com"}`)
	if x := c.stands(admin); x.Login != "boss@example.com" || listedAt(p.a.door.list(), "thief@example.com") != nil {
		t.Fatal("an administrator got another address")
	}
	// With a second one, one of them may leave.
	p.person(boss, "ann@example.com", "2", "admin")
	ann := p.id("ann@example.com")
	c.patch(200, "Users/"+ann, `{"op":"replace","path":"active","value":false}`)
	c.patch(403, "Users/"+admin, `{"op":"replace","path":"active","value":false}`)
	c.patch(200, "Users/"+ann, `{"op":"add","path":"externalId","value":"a"}`)
	c.want(204, "DELETE", "Users/"+ann, "")
	c.want(403, "POST", "Users", `{"userName":"ann@example.com","externalId":"a"}`)

	// The key opens nothing else, and no other key opens this.
	robot := p.guest("10.0.0.9")
	robot.header = map[string]string{"Authorization": "Bearer " + c.key, "Accept": "application/json", "Sec-Fetch-Mode": "", "Sec-Fetch-Site": ""}
	for _, path := range []string{"/api/accounts", "/app/access", "/app/", "/app/my_access", "/api/scim/v2/Users", "/scim/v2/Users"} {
		if out := robot.do("GET", path, nil); out.code == 200 || strings.Contains(out.body, "boss@example.com") {
			t.Fatal(path, out.code)
		}
	}
	m := keyShown.FindStringSubmatch(boss.post("/app/access?tab=keys", 200, "do", "key", "login", "robot", "role", "rep", "user", "1", "days", "30").body)
	for _, key := range []string{"", "x", "bks_", m[1], c.key + "x", strings.ToUpper(c.key)} {
		(&registrar{t, p, key}).want(401, "GET", "Users", "")
		(&registrar{t, p, key}).want(401, "POST", "Users", `{"userName":"a@example.com"}`)
	}
	if out := boss.do("GET", "/app/scim/v2/Users", nil); out.code != 401 {
		t.Fatal("a browser reads this: ", out.code)
	}
	// Keys of programs are not people.
	all := fmt.Sprint(c.want(200, "GET", "Users", ""))
	lacks(t, all, "robot")
	c.want(404, "DELETE", "Users/"+p.id("robot"), "")
	c.want(409, "POST", "Users", `{"userName":"robot"}`)
	for _, x := range p.a.door.list() {
		if x.Secret != "" && strings.Contains(all, x.Secret) {
			t.Fatal("it reads the hash of a password")
		}
	}

	// Only an administrator connects it, with the password.
	p.person(boss, "maya@example.com", "3", "rep")
	maya := p.signed("10.0.0.2", "maya@example.com", testWords)
	if out := maya.do("POST", "/app/access/directory", twos([]string{"do", "end", "old", testWords})); out.code < 400 {
		t.Fatal(out.code)
	}
	boss.says(boss.post("/app/access/directory", 200, "do", "end", "old", otherWords), "not right")
	// A second one would shut the first one out.
	boss.says(boss.post("/app/access/directory", 200, "do", "start", "role", "rep", "old", testWords), "There is a directory already")
	// Nobody gets a role that does not exist, and an administrator is not made
	// a stranger to the provider by their own hand.
	boss.says(boss.post("/app/access", 200, "do", "role", "person", p.id("maya@example.com"), "role", "king"), "Choose a role")
	if x := c.stands(p.id("maya@example.com")); x.Role != "rep" {
		t.Fatal("maya is now ", x.Role)
	}
	boss.says(boss.post("/app/access", 200, "do", "forget", "person", admin), "Another administrator has to do this")
	c.want(200, "GET", "Users", "")

	// A new address does not carry the password reset of the older one along.
	id := p.id("maya@example.com")
	link := boss.link(boss.post("/app/access", 200, "do", "link", "person", id))
	c.patch(200, "Users/"+id, `{"op":"replace","path":"userName","value":"maya2@example.com"}`)
	maya.get("/app/opportunities", 303)
	p.guest("10.0.0.2").get(link, 410)
	p.signed("10.0.0.2", "maya2@example.com", testWords)
	if !slices.ContainsFunc(p.a.door.list(), func(x *account) bool { return x.Login == "maya2@example.com" && x.Role == "rep" }) {
		t.Fatal("no maya2")
	}
}

// A database from before gets what the directory needs.
func TestDirectoryUpgrade(t *testing.T) {
	if os.Getenv("BK_ACCOUNTS_TEST_DATABASE") == "" {
		t.Skip("a file has no columns")
	}
	p := newPorch(t, nil)
	p.boss()
	if _, e := p.a.db.Exec("ALTER TABLE " + p.a.db.schema + "access_control DROP COLUMN directory"); e != nil {
		t.Fatal(e)
	}
	p.a.Close()
	p.start(false)
	p.registrar(p.signed("10.0.0.1", "boss@example.com", testWords)).add("maya@example.com", "Maya", "1")
}
