package binnenkern

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// badges adds licences to the shop, and shifts that ask for one.
func badges() []string {
	f := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	const optional, derived = `,"optional":true`, `,"derived":true,"optional":true`
	return []string{
		`{"route":"teams"`, `{"route":"licences","table":"licence_lic","fields":[` + strings.Join([]string{f("lic_id", "integer", ""), f("lic_version", "integer", ""), f("lic_name", "string", ""), f("lic_months", "integer", optional), f("lic_warn", "integer", `,"default":30`)}, ",") + `]},` +
			`{"route":"badges","table":"badge_bad","fields":[` + strings.Join([]string{f("bad_id", "integer", ""), f("bad_version", "integer", ""), f("bad_sta_fk", "integer", ""), f("bad_usr_fk", "integer", `,"follows":"bad_sta_fk.sta_usr_fk"`+derived), f("bad_lic_fk", "integer", ""),
			f("bad_from", "date", ""), f("bad_until", "date", optional), f("bad_remind", "date", derived), f("bad_newest", "boolean", `,"default":false,"derived":true`), f("bad_status", "string", `,"enum":["Valid","Withdrawn"],"default":"Valid"`)}, ",") + `]},{"route":"teams"`,
		`{"name":"shi_note"`, f("shi_lic_fk", "integer", optional) + `,{"name":"shi_note"`,
		`"Stretches":{`, `"Proofs":{"badges":{"Label":"Licence","Holder":"bad_sta_fk","Person":"bad_usr_fk","Kind":"bad_lic_fk","From":"bad_from","Until":"bad_until","Months":"lic_months","Remind":"bad_remind","Days":"lic_warn","Open":"good","Newest":"bad_newest",
			"Asks":{"shifts":{"Person":"shi_usr_fk","Day":"shi_date","Kind":"shi_lic_fk","Open":"open"}}}},"Stretches":{`,
		`"Shared":["teams",`, `"Shared":["licences","teams",`,
		`"Views":{"clock":{`, `"Views":{"badges":{"good":[{"Field":"bad_status","Op":"eq","Values":["Valid"]}],"now":[{"Field":"bad_until","Op":"gte","Values":["today"]}]},"clock":{`,
	}
}

func TestProofsAreChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Label":"Licence"`, `"Label":""`, "a label"},
		{`"Person":"bad_usr_fk"`, `"Person":"bad_sta_fk"`, "a holder and a user"},
		{`"Kind":"bad_lic_fk"`, `"Kind":"bad_from"`, "a kind"},
		{`"Until":"bad_until"`, `"Until":"bad_from"`, "a last day that can be left open"},
		{`"Months":"lic_months"`, `"Months":"lic_name"`, "months on the kind"},
		{`"Days":"lic_warn"`, `"Days":"lic_name"`, "a derived day to remind"},
		{`"Open":"good"`, `"Open":"now"`, "does not change with the day"},
		{`"Newest":"bad_newest"`, `"Newest":"bad_status"`, "yes or no for the newest"},
		{`"Kind":"shi_lic_fk"`, `"Kind":"shi_tem_fk"`, "an optional kind"},
	} {
		a, e := Open(Options{Dir: rosterApp(t, append(badges(), x[0], x[1])...), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s was accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// Set BK_PEOPLE_TEST_DATABASE to repeat it on PostgreSQL.
func TestProofs(t *testing.T) {
	d, now := openRoster(t, "Europe/Berlin", badges()...)
	is := func(route string, id int, key string, want any) {
		t.Helper()
		if got := d.a.state.find(route, id)[key]; got != want {
			t.Fatalf("%s %d: %s is %v, wanted %v", route, id, key, got, want)
		}
	}
	version := func(route string, id int) any { return d.a.state.find(route, id)["version"] }
	patch := func(who, route string, id int, prefix, more string, want int) string {
		t.Helper()
		out, _ := d.send(who, "PATCH", fmt.Sprintf("/api/%s/%d", route, id), "application/json", strings.NewReader(fmt.Sprintf(`{"%s_version":%v,%s}`, prefix, version(route, id), more)), want)
		return out
	}
	shift := func(who string, person any, day string, licence, want int) string {
		t.Helper()
		who_, _ := json.Marshal(person)
		return d.post(who, "/api/shifts", fmt.Sprintf(`{"shi_tem_fk":1,"shi_usr_fk":%s,"shi_date":%q,"shi_from":"09:00","shi_to":"17:00","shi_lic_fk":%d}`, who_, day, licence), want)
	}
	d.post("bo", "/api/licences", `{"lic_name":"Forklift","lic_months":12}`, 200)
	d.post("bo", "/api/licences", `{"lic_name":"Keys"}`, 200)
	badge := func(staff, licence int, more string, want int) string {
		t.Helper()
		return d.post("bo", "/api/badges", fmt.Sprintf(`{"bad_sta_fk":%d,"bad_lic_fk":%d%s}`, staff, licence, more), want)
	}

	// The last day comes from the kind, unless somebody gives another one.
	badge(13, 1, `,"bad_from":"2026-01-31"`, 200)
	is("badges", 1, "until", "2027-01-31")
	is("badges", 1, "remind", "2027-01-01")
	is("badges", 1, "newest", true)
	is("badges", 1, "bad_usr_fk", nil)
	patch("bo", "badges", 1, "bad", `"bad_from":"2026-01-15"`, 200)
	is("badges", 1, "until", "2027-01-15")
	patch("bo", "badges", 1, "bad", `"bad_until":"2027-01-12"`, 200)
	is("badges", 1, "remind", "2026-12-13")
	patch("bo", "badges", 1, "bad", `"bad_from":"2026-01-16"`, 200)
	is("badges", 1, "until", "2027-01-12")
	holds(t, badge(13, 1, `,"bad_from":"2027-02-01","bad_until":"2027-01-01"`, 422), "is before")
	badge(13, 2, `,"bad_from":"2026-01-31"`, 200)
	is("badges", 2, "until", nil)
	is("badges", 2, "remind", nil)

	// It counts through its last day, and only for whom it is.
	shift("lea", 3, "2027-01-12", 1, 200)
	holds(t, shift("lea", 3, "2027-01-13", 1, 422), "Tim has no valid licence for Forklift on Jan 13, 2027")
	holds(t, shift("lea", 4, "2027-01-12", 1, 422), "Una has no valid licence for Forklift")
	shift("lea", 3, "2030-01-14", 2, 200)
	shift("lea", nil, "2027-01-13", 1, 200)
	holds(t, patch("lea", "shifts", 3, "shi", `"shi_usr_fk":3`, 422), "no valid licence")
	holds(t, patch("lea", "shifts", 1, "shi", `"shi_date":"2027-01-14"`, 422), "no valid licence")
	patch("lea", "shifts", 1, "shi", `"shi_note":"Bring gloves"`, 200)

	// A renewal takes over, and the older one no longer asks for anything.
	badge(13, 1, `,"bad_from":"2027-01-10"`, 200)
	is("badges", 3, "newest", true)
	is("badges", 1, "newest", false)
	is("badges", 2, "newest", true)
	patch("lea", "shifts", 3, "shi", `"shi_usr_fk":3`, 200)
	patch("bo", "badges", 3, "bad", `"bad_status":"Withdrawn"`, 200)
	is("badges", 3, "newest", false)
	is("badges", 1, "newest", true)

	// What is planned already stays, and says what is missing to whoever plans
	// and to the person. A copy of the week leaves the place free.
	for who, want := range map[string]string{"lea": "Forklift", "una": ""} {
		for _, id := range d.a.opt.Identities {
			if id.Login != who {
				continue
			}
			if got := (&view{a: d.a.as(id)}).proofMissing("shifts", 3); got != want {
				t.Errorf("%s reads that %q is missing, wanted %q", who, got, want)
			}
		}
	}
	lead, e := d.a.roster("shifts", 1, "2027-01-11")
	if e != nil {
		t.Fatal(e)
	}
	marks := 0
	for _, who := range lead["people"].([]Row) {
		for _, day := range who["days"].([]Row) {
			for _, x := range day["shifts"].([]Row) {
				if x["lacks"] == "Forklift" {
					marks++
				}
			}
		}
	}
	if marks != 1 {
		t.Errorf("%d shifts are marked, wanted 1", marks)
	}
	later := time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	now.Store(&later)
	out, _ := d.send("lea", "POST", "/api/roster/shifts", "application/x-www-form-urlencoded", strings.NewReader("team=1&start=2027-01-11&do=copy&weeks=1"), 200)
	holds(t, out, `"free":2`, `"made":2`)

	// A colleague who offers a shift hears that it cannot be, and not why.
	patch("lea", "shifts", 1, "shi", `"shi_note":"Again"`, 200)
	d.post("lea", "/api/actions/share", fmt.Sprintf(`{"id":1,"version":%v}`, version("shifts", 1)), 200)
	said := d.post("tim", "/api/swaps", `{"swa_shi_fk":1,"swa_usr_from_fk":3,"swa_usr_to_fk":4}`, 422)
	holds(t, said, "Una cannot take this shift")
	if strings.Contains(said, "Forklift") {
		t.Errorf("tim reads what una lacks: %s", said)
	}
}
