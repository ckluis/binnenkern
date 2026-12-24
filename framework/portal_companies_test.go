package binnenkern_test

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// One sign-in works for all the companies a customer deals with, and each of
// them shows its own records.
func TestPortalOfTwoCompanies(t *testing.T) {
	dir := dealing(t,
		`"IdentityResource":"users"`, `"IdentityResource":"users","Views":{"orders":{"all":[{"Field":"ord_id","Op":"gte","Values":["1"]}]}},"Portal":{"Title":"For customers","People":"persons","Address":"per_email","Party":"per_cus_fk","Records":[{"Resource":"orders","Party":"ord_cus_fk","Label":"Orders","One":"Order","Scope":"all","Fields":["ord_amount"]}],"Forms":{"order":{"Title":"Order","Button":"Send","Opens":"places","Values":{"plc_name":"{place}"},"Inputs":[{"Name":"place","Label":"Place"}]}}}`,
		`"customers","goods","lists","items"],"Own"`, `"customers","persons","goods","lists","items"],"Own"`,
		`{"route":"places"`, `{"route":"persons","table":"person_per","fields":[{"name":"per_id","label":"Id","type":"integer","description":"A field."},{"name":"per_version","label":"Version","type":"integer","description":"A field."},{"name":"per_name","label":"Name","type":"string","description":"A field."},{"name":"per_email","label":"Email","type":"string","description":"A field."},{"name":"per_cus_fk","label":"Customer","type":"integer","description":"A field."}]},{"route":"places"`)
	o := bk.Options{Dir: dir, DatabaseURL: os.Getenv("BK_COMPANIES_TEST_DATABASE"), Identities: []bk.Identity{{Login: "admin", User: 1, Role: "admin", Secret: "admin"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	} else {
		first := o
		first.InitDatabase = true
		x, e := bk.Open(first)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
	}
	a, _ := trade(t, o)
	a.do("POST", "/api/companies", `{"name":"Harbour North"}`, 200)
	const n = "/harbour-north"
	a.do("POST", "/api/customers", `{"cus_name":"Rival"}`, 200)
	a.do("POST", "/api/persons", `{"per_name":"Ann Bo","per_email":"ann@boston.example","per_cus_fk":1}`, 200)
	a.do("POST", n+"/api/orders", `{"ord_name":"North deal","ord_cus_fk":1,"ord_god_fk":1}`, 200)
	a.do("POST", n+"/api/orders", `{"ord_name":"Rival deal","ord_cus_fk":2,"ord_god_fk":1}`, 200)

	cookies := map[string]string{}
	ask := func(method, path string, form url.Values, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(form.Encode()))
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if path == "/outsiders" {
			r.Header.Set("Authorization", "Bearer admin")
		}
		for k, v := range cookies {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		for _, c := range w.Result().Cookies() {
			cookies[c.Name] = c.Value
		}
		if w.Code != code {
			t.Fatalf("%s %s: %d %q: %.500s", method, path, w.Code, w.Header().Get("Location"), w.Body.String())
		}
		return cmp.Or(w.Header().Get("Location"), w.Body.String())
	}
	link := regexp.MustCompile(`/portal/join\?key=([^"]+)"`).FindStringSubmatch(ask("POST", "/outsiders", url.Values{"person": {"1"}, "do": {"invite"}}, 200))
	if link == nil {
		t.Fatal("no link")
	}
	const words = "seven quiet lamps on the shore"
	ask("POST", "/portal/join", url.Values{"key": {link[1]}, "password": {words}}, 200)
	ask("GET", n+"/portal/orders", nil, 303)
	ask("POST", "/portal/login", url.Values{"login": {"ann@boston.example"}, "password": {words}}, 303)

	here, there := ask("GET", "/portal/orders", nil, 200), ask("GET", n+"/portal/orders", nil, 200)
	if !strings.Contains(here, "First") || strings.Contains(here, "deal") || !strings.Contains(here, `href="/harbour-north/portal/"`) {
		t.Fatal(here)
	}
	if !strings.Contains(there, "North deal") || strings.Contains(there, "First<") || strings.Contains(there, "Rival") || strings.Contains(there, `href="/portal/orders`) {
		t.Fatal(there)
	}
	ask("GET", n+"/portal/orders/1", nil, 200)
	ask("GET", n+"/portal/orders/2", nil, 404)
	ask("GET", "/portal/orders/2", nil, 404)
	ask("GET", n+"/portal/login", nil, 303)
	ask("GET", n+"/portal/form/order", nil, 200)
	ask("GET", n+"/portal/accounts.css", nil, 200)
	ask("GET", "/nowhere/portal/", nil, 401)
	for _, path := range []string{n + "/orders", n + "/api/orders", n + "/api/orders/2", "/api/orders"} {
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		for k, v := range cookies {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		w := httptest.NewRecorder()
		a.h.ServeHTTP(w, r)
		if w.Code < 400 && w.Code != 307 || strings.Contains(w.Body.String(), "deal") {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
	// The company that a customer looks at does not open with their sign-in,
	// and signing out holds everywhere.
	ask("POST", n+"/portal/login", url.Values{"do": {"leave"}}, 303)
	ask("GET", "/portal/orders", nil, 303)
}
