package binnenkern_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	bk "github.com/ckluis/binnenkern/framework"
)

// capture is a small app where an inquiry becomes a job, with the customer and
// the person it needs.
func capture(t *testing.T, change func(app string) string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, strings.ReplaceAll(strings.TrimSuffix(name[4:], "_fk"), "_", " "), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		fields = append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...)
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(fields, ","))
	}
	maybe := `,"optional":true`
	private := maybe + `,"privacy":{"class":"personal","subject":"customer","purpose":"work"}`
	model := "[" + strings.Join([]string{
		table("users", "user_usr", "usr", field("usr_name", "string", "")),
		table("customers", "customer_cus", "cus", field("cus_name", "string", ""), field("cus_city", "string", maybe)),
		table("people", "person_per", "per", field("per_name", "string", private), field("per_email", "string", private), field("per_cus_fk", "integer", "")),
		table("inquiries", "inquiry_inq", "inq", field("inq_name", "string", ""), field("inq_city", "string", maybe), field("inq_person", "string", private), field("inq_email", "string", private), field("inq_usr_fk", "integer", `,"default":"$me"`)),
		table("jobs", "job_job", "job", field("job_name", "string", ""), field("job_cus_fk", "integer", ""), field("job_per_fk", "integer", maybe), field("job_inq_fk", "integer", maybe+`,"unique":true`),
			field("job_stage", "string", `,"enum":["open","lost"],"default":"open"`), field("job_reason", "string", maybe), field("job_lost", "string", maybe+`,"managed":true`)),
	}, ",") + "]"
	app := `{"name":"Capture","home":"/inquiries","IdentityResource":"users","DefaultUser":1,
	"Transitions":[{"Resource":"jobs","Key":"stage","Value":"lost","Stamp":"lost","Require":"reason","Clears":["reason"]}],
	"Actions":{"convert":{"Description":"Turn an inquiry into a job.","Resource":"inquiries","Inputs":["job_name","job_cus_fk"],"Optional":["job_cus_fk"],"Creates":{"Create":"jobs","Values":{"job_inq_fk":"$inq_id"},"First":[
		{"Create":"customers","Fills":"job_cus_fk","Same":["cus_name"],"Values":{"cus_name":"$inq_name","cus_city":"$inq_city"}},
		{"Create":"people","Fills":"job_per_fk","If":"$inq_person","Same":["per_cus_fk","per_email"],"Values":{"per_name":"$inq_person","per_email":"$inq_email","per_cus_fk":"$new.customers"}}]}}},
	"Policies":{"clerk":{"Shared":["users","customers","people","inquiries","jobs"],"Actions":["convert"],"Reports":[],"Create":["inquiries","jobs"],"Edit":["inquiries","jobs"]}}}`
	seed := `{"users":[{"id":1,"version":1,"name":"Ada"},{"id":2,"version":1,"name":"Ben"}],"customers":[{"id":1,"version":1,"name":"Acme, Inc."}],"people":[{"id":1,"version":1,"name":"Kim","email":"kim@acme.example","cus_fk":1}],
	"inquiries":[{"id":1,"version":1,"name":"ACME Inc","person":"Kim","email":"KIM@acme.example","usr_fk":1},{"id":2,"version":1,"name":"Bolt","city":"Bonn","person":"Lee","email":"lee@bolt.example","usr_fk":1},{"id":3,"version":1,"name":"Bolt","usr_fk":1},{"id":4,"version":1,"name":"acme","usr_fk":1}],"jobs":[]}`
	if change != nil {
		app = change(app)
	}
	dir := t.TempDir()
	page := `<main id="app" live>{{range rows "inquiries"}}{{.inq_id}}:{{range alike "customers" "cus_name" .inq_name}}{{.cus_name}}{{end}};{{end}} {{moment "2026-01-05T08:30:00Z"}}</main>`
	if e := os.MkdirAll(filepath.Join(dir, "pages"), 0o755); e != nil {
		t.Fatal(e)
	}
	for name, text := range map[string]string{"registry.json": model, "app.json": app, "seed.json": seed, "pages/same.html": page} {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

// Set BK_CAPTURE_TEST_DATABASE to repeat the same steps on PostgreSQL.
func TestCapture(t *testing.T) {
	o := bk.Options{Dir: capture(t, nil), DatabaseURL: os.Getenv("BK_CAPTURE_TEST_DATABASE")}
	if o.DatabaseURL != "" {
		o.InitDatabase = true
		x, e := bk.Open(o)
		if e != nil {
			t.Fatal(e)
		}
		x.Close()
		o.InitDatabase = false
	}
	o.Identities = []bk.Identity{{Login: "ben", User: 2, Role: "clerk", Secret: "ben"}, {Login: "admin", User: 1, Role: "admin", Purposes: []string{"work"}, Secret: "admin"}}
	a := open(t, o)
	a.token = "admin"

	// Names are alike without case, punctuation and legal forms.
	has(t, a.get("/same"), "1:Acme, Inc.;2:;3:;4:Acme, Inc.;", "08:30")

	// Both exist already: the job refers to them.
	a.token = "ben"
	a.do("POST", "/api/actions/convert", `{"id":1,"version":1,"job_name":"Desks"}`, 200)
	a.token = "admin"
	has(t, a.get("/api/jobs/1"), `"job_cus_fk":1`, `"job_per_fk":1`, `"job_inq_fk":1`)
	// Neither exists: both are made, and a private value stays private.
	a.do("POST", "/api/actions/convert", `{"id":2,"version":1,"job_name":"Chairs"}`, 200)
	has(t, a.get("/api/jobs/2"), `"job_cus_fk":2`, `"job_per_fk":2`)
	has(t, a.get("/api/customers/2"), `"cus_name":"Bolt"`, `"cus_city":"Bonn"`)
	has(t, a.get("/api/people/2"), "lee@bolt.example", `"per_cus_fk":2`)
	a.token = "ben"
	without(t, a.get("/api/people/2"), "lee@bolt.example")
	// The same company again, without a person, and one that somebody chose.
	a.do("POST", "/api/actions/convert", `{"id":3,"version":1,"job_name":"Lamps"}`, 200)
	has(t, a.get("/api/jobs/3"), `"job_cus_fk":2`, `"job_per_fk":null`)
	a.do("POST", "/api/actions/convert", `{"id":4,"version":1,"job_name":"Rugs","job_cus_fk":9}`, 403)
	a.do("POST", "/api/actions/convert", `{"id":4,"version":1,"job_name":"Rugs","job_cus_fk":1}`, 200)
	has(t, a.get("/api/jobs/4"), `"job_cus_fk":1`)
	without(t, a.get("/api/customers"), `"cus_id":3`)

	// A new record belongs to whoever adds it.
	has(t, a.do("POST", "/api/inquiries", `{"inq_name":"Cord"}`, 200), `"inq_usr_fk":2`)

	// Leaving a value clears its reason together with its time.
	has(t, a.do("PATCH", "/api/jobs/4", `{"job_version":1,"job_stage":"lost"}`, 422), "enter reason first")
	without(t, a.do("PATCH", "/api/jobs/4", `{"job_version":1,"job_stage":"lost","job_reason":"Price"}`, 200), `"job_lost":null`)
	has(t, a.do("PATCH", "/api/jobs/4", `{"job_version":2,"job_stage":"open"}`, 200), `"job_lost":null`, `"job_reason":null`)
}

func TestCaptureDefinitions(t *testing.T) {
	for name, swap := range map[string][2]string{
		"fills another record":  {`"Fills":"job_cus_fk"`, `"Fills":"job_per_fk"`},
		"same without a value":  {`"Same":["cus_name"]`, `"Same":["cus_city","cus_name","cus_id"]`},
		"fixed twice":           {`"Values":{"job_inq_fk":"$inq_id"}`, `"Values":{"job_inq_fk":"$inq_id","job_cus_fk":"$inq_id"}`},
		"clears what it needs":  {`"Clears":["reason"]`, `"Clears":["name"]`},
		"private into the open": {`"cus_city":"$inq_city"`, `"cus_city":"$inq_email"`},
	} {
		dir := capture(t, func(app string) string {
			if !strings.Contains(app, swap[0]) {
				t.Fatal(name)
			}
			return strings.Replace(app, swap[0], swap[1], 1)
		})
		if a, e := bk.Open(bk.Options{Dir: dir}); e == nil {
			a.Close()
			t.Errorf("%s was accepted", name)
		}
	}
}
