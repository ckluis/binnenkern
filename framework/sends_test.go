package binnenkern

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// sender adds reports, dashboards and their schedules to the books.
func sender(t *testing.T, change func(own map[string]any)) string {
	t.Helper()
	return corresponding(t, func(app map[string]any, model *[]any) {
		decode := func(s string) (v any) {
			if e := json.Unmarshal([]byte(s), &v); e != nil {
				t.Fatal(e)
			}
			return v
		}
		table := func(route, p string, fields ...string) {
			text := fmt.Sprintf(`{"route":%q,"table":"kept_%s","fields":[`, route, p)
			for i, f := range append([]string{`id","type":"integer"`, `version","type":"integer"`}, fields...) {
				if i > 0 {
					text += ","
				}
				text += fmt.Sprintf(`{"description":"A field.","label":%q,"name":"%s_%s}`, strings.Split(f, `"`)[0], p, f)
			}
			*model = append(*model, decode(text+"]}"))
		}
		const maybe = `,"optional":true`
		for route, p := range map[string]string{"own_reports": "rep", "own_boards": "brd"} {
			table(route, p, `name","type":"string"`, `body","type":"string"`+maybe, `usr_fk","type":"integer"`, `shared","type":"string"`+maybe, `removed","type":"boolean","default":false`)
		}
		table("schedules", "sch", `usr_fk","type":"integer"`, `what","type":"string"`, `rule","type":"string"`, `next","type":"string"`+maybe, `last","type":"string"`+maybe, `detail","type":"string"`+maybe, `removed","type":"boolean","default":false`)
		shelf := func(route, p, body string) string {
			return fmt.Sprintf(`"Resource":%q,"Name":"%s_name",%q:"%s_body","Owner":"%s_usr_fk","Shared":"%s_shared","Removed":"%s_removed"`, route, p, body, p, p, p, p)
		}
		own := decode(`{` + shelf("own_reports", "rep", "Query") + `,"Page":"report","Ready":{"total":{"Name":"Orders <by> person","Query":"on=orders&by=sor_usr_fk&sum=sor_total:sum"},"names":{"Name":"By name","Query":"on=orders&by=sor_name&sum=sor_total:sum","Roles":["seller"]},"none":{"Name":"Shipped","Query":"on=orders&where=sor_status:eq:Shipped"},"bills":{"Name":"Invoices","Query":"on=invoices"}},
			"Boards":{` + shelf("own_boards", "brd", "Tiles") + `,"Page":"board","Ready":{"start":{"Name":"Start","Tiles":[{"report":"total","wide":2},{"report":"bills","wide":1},{"report":"none","wide":1}]}}},
			"Sends":{"Resource":"schedules","Owner":"sch_usr_fk","What":"sch_what","Rule":"sch_rule","Next":"sch_next","Last":"sch_last","Detail":"sch_detail","Removed":"sch_removed"}}`).(map[string]any)
		if change != nil {
			change(own)
		}
		app["OwnReports"], app["TimeZone"] = own, "America/New_York"
		policies := app["Policies"].(map[string]any)
		policies["seller"].(map[string]any)["Pages"] = []any{"orders", "report", "board"}
		*model = slices.Clip(*model)
	})
}

func TestScheduledReports(t *testing.T) {
	box := newPostbox(t)
	now := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC)
	dir := sender(t, nil)
	if e := os.MkdirAll(filepath.Join(dir, "pages", "invoices"), 0o755); e != nil {
		t.Fatal(e)
	}
	for name, text := range map[string]string{
		"invoices/index.html": `<main source="invoices" live>{{len .rows}}</main>`,
		"report.html":         `<main id="app" live>{{$p := ownReportPage}}{{with $p.Send}}{{range .New.People}}({{.Label}}){{end}}{{range .New.Roles}}<{{.Key}}>{{end}}{{end}}{{range $p.Sends}}[{{.ID}} {{.Name}} {{.When}} {{.Next}} {{.Mine}} {{.Gets}} {{.To}} {{.Detail}} sent {{.Sent}}]{{end}}</main>`,
		"board.html":          `<main id="app" live>{{$b := ownBoard}}{{$b.Board.Name}}{{with $b.Send}} can send{{end}}</main>`,
	} {
		if e := os.WriteFile(filepath.Join(dir, "pages", name), []byte(text), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	o := Options{Dir: dir, DatabaseURL: os.Getenv("BK_MAIL_TEST_DATABASE"), HoldSchedules: true, Address: "https://shop.example", Now: func() time.Time { return now }, Mailer: &Mailer{Server: box.address, Security: "none", From: "desk@shop.example"},
		Identities: []Identity{{Login: "ada@shop.example", User: 1, Role: "admin", Secret: "admin"}, {Login: "ben@shop.example", User: 2, Role: "seller", Secret: "ben"}, {Login: "books", User: 1, Role: "books", Secret: "books"}}}
	if o.DatabaseURL == "" {
		o.File = filepath.Join(t.TempDir(), "state.json")
	}
	d := startCorrespondence(t, o)
	d.a.stopMail()
	<-d.a.mailDone
	d.a.stopMail = nil
	d.post("admin", "/api/orders", `{"sor_name":"Ada's own","sor_date":"2026-01-09","sor_usr_fk":1,"order_lines":[{"sol_prd_fk":2,"sol_quantity":1,"sol_price":1234}]}`, 200)
	run := func(want int) {
		t.Helper()
		before := len(d.a.state.all("emails"))
		for more := true; more; {
			var e error
			if more, e = d.a.runSends(); e != nil {
				t.Fatal(e)
			}
		}
		if n := len(d.a.state.all("emails")) - before; n != want {
			t.Fatalf("%d emails, wanted %d: %v", n, want, d.a.state.all("schedules"))
		}
	}
	// leaves sends what waits, and gives the letters by address.
	leaves := func() map[string]string {
		t.Helper()
		box.Lock()
		box.letters, box.to = nil, nil
		box.Unlock()
		for sent := true; sent; {
			var e error
			if sent, e = d.a.mailNext(context.Background(), now); e != nil {
				t.Fatal(e)
			}
		}
		out := map[string]string{}
		for _, l := range box.letters {
			for _, who := range []string{"ada", "ben"} {
				if strings.Contains(strings.SplitN(l, "\r\n\r\n", 2)[0], who+"@shop.example") {
					b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(l)))
					out[who] += l + string(b)
				}
			}
		}
		return out
	}
	id := func(s string) string {
		var x Row
		if e := json.Unmarshal([]byte(s), &x); e != nil {
			t.Fatal(s)
		}
		return fmt.Sprint(num(x["id"]))
	}
	when := func(id string) string { return argString(d.a.state.find("schedules", parseID(id)), "next") }

	// Only what makes sense is kept.
	good := []string{"report", "total", "every", "week", "weekday", "monday", "at", "07:00", "to", "role:seller", "to", "1", "file", "yes"}
	for _, bad := range [][2]string{{"report", "gone"}, {"every", "hour"}, {"weekday", "noday"}, {"at", "25:00"}, {"to", "role:books"}, {"to", "99"}} {
		form := slices.Clone(good)
		form[slices.Index(form, bad[0])+1] = bad[1]
		d.form("admin", "/own-sends", 422, form...)
	}
	d.form("admin", "/own-sends", 422, good[:8]...)
	d.form("books", "/own-sends", 404, good...)
	all := id(d.form("admin", "/own-sends", 200, good...))
	// Seven in the morning stays seven when the clocks change on November 1.
	if when(all) != "2026-11-02T12:00:00Z" {
		t.Fatal(when(all))
	}
	d.form("admin", "/own-sends/"+all, 200, append([]string{"at", "07:00", "every", "day"}, good[8:]...)...)
	if when(all) != "2026-10-29T11:00:00Z" {
		t.Fatal(when(all))
	}
	run(0)

	// Each gets their own numbers, and what waits holds none.
	now = time.Date(2026, 10, 29, 11, 0, 1, 0, time.UTC)
	run(2)
	run(0)
	if when(all) != "2026-10-30T11:00:00Z" {
		t.Fatal(when(all))
	}
	for _, x := range d.a.state.all("emails") {
		lacks(t, fmt.Sprint(x), "1,234", "1234", "440")
		d.get("admin", "/api/emails/"+plain(x["id"]), 404)
	}
	got := leaves()
	holds(t, got["ada"], "$1,234.00", "$440.00", "Total: $1,674.00", "Orders &lt;by&gt; person", "Auto-Submitted: auto-generated", "https://shop.example/", "every day at 07:00", "Content-Type: text/csv")
	holds(t, got["ben"], "Total: $440.00", "Ada sends this")
	lacks(t, got["ben"], "1,234", "1,674", "Orders <by> person</")
	file := got["ben"][strings.Index(got["ben"], "Content-Type: text/csv"):]
	file = file[strings.Index(file, "\r\n\r\n")+4:]
	raw, e := base64.StdEncoding.DecodeString(strings.ReplaceAll(file[:strings.Index(file, "--")], "\r\n", ""))
	if e != nil || !strings.Contains(string(raw), ",440") || strings.Contains(string(raw), "1234") {
		t.Fatalf("%v %q", e, raw)
	}

	// Pages show a maker who gets it, and a receiver no other names.
	holds(t, d.get("admin", "/report", 200), "Every day at 07:00", "true true", "sent 2")
	page := d.get("ben", "/report", 200)
	holds(t, page, "Every day at 07:00", "false true []")
	lacks(t, page, "ada@", "ben@")
	holds(t, d.get("admin", "/report?report=total", 200), "(Ada (you))", "(Ben)", "&lt;seller>")
	holds(t, d.get("ben", "/board?board=start", 200), "can send")

	// A server that was off for days sends once.
	now = now.AddDate(0, 0, 5)
	run(2)
	run(0)
	// Rights that end before the email leaves count.
	d.a.opt.Identities[1].Secret, d.a.opt.Identities[1].Role = "gone", "books"
	got = leaves()
	if got["ben"] != "" || got["ada"] == "" {
		t.Fatal("somebody without rights got a report")
	}
	d.a.opt.Identities[1].Secret, d.a.opt.Identities[1].Role = "ben", "seller"

	// Whoever gets it can stop it, and nothing else.
	d.form("ben", "/own-sends/"+all, 403, good...)
	d.form("ben", "/own-sends/"+all, 403, "remove", "yes")
	d.form("ben", "/own-sends/"+all, 403, "now", "yes")
	d.form("ben", "/own-sends/"+all, 200, "stop", "yes")
	d.form("ben", "/own-sends/"+all, 404, "stop", "yes")
	d.form("admin", "/own-sends/"+all, 200, good...)
	now = now.AddDate(0, 0, 7)
	run(1)
	if got = leaves(); got["ben"] != "" || got["ada"] == "" {
		t.Fatal("it came back")
	}

	// One goes at once to whoever made it, and not twice.
	now = now.Add(2 * time.Minute)
	d.form("admin", "/own-sends/"+all, 200, "now", "yes")
	d.form("admin", "/own-sends/"+all, 422, "now", "yes")
	if got = leaves(); got["ada"] == "" {
		t.Fatal(got)
	}
	d.form("admin", "/own-sends/"+all, 200, "remove", "yes")
	d.form("admin", "/own-sends/"+all, 404, "remove", "yes")

	// A dashboard has only the reports that the receiver sees.
	board := id(d.form("ben", "/own-sends", 200, "board", "start", "every", "month", "monthday", "31", "at", "18:30", "to", "2"))
	if when(board) != "2026-11-30T23:30:00Z" {
		t.Fatal(when(board))
	}
	now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	run(1)
	got = leaves()
	holds(t, got["ben"], "Orders <by> person", "$440.00", "Shipped", "You made this: on the last day of the month at 18:30")
	lacks(t, got["ben"], "Invoices", "1,234")
	d.form("ben", "/own-sends/"+board, 200, "remove", "yes")

	// Nothing to show can mean no email, and one who cannot see it gets none.
	none := id(d.form("admin", "/own-sends", 200, "report", "none", "every", "day", "at", "09:00", "to", "1", "some", "yes"))
	bills := id(d.form("admin", "/own-sends", 200, "report", "bills", "every", "workday", "at", "09:00", "to", "1", "to", "2"))
	now = now.AddDate(0, 0, 1)
	run(2)
	if got = leaves(); strings.Contains(got["ada"], "Shipped") || !strings.Contains(got["ada"], "Invoices") || got["ben"] != "" {
		t.Fatal(got)
	}
	holds(t, argString(d.a.state.find("schedules", parseID(bills)), "detail"), "Ben cannot see what it counts")
	d.form("admin", "/own-sends/"+none, 200, "remove", "yes")
	d.form("admin", "/own-sends/"+bills, 200, "remove", "yes")

	// It stops with the report, and says so.
	own := id(d.form("admin", "/own-reports", 200, "name", "Mine", "query", url.Values{"on": {"orders"}, "sum": {"=[sor_total:sum]/[count]||Each"}}.Encode()))
	last := id(d.form("admin", "/own-sends", 200, "report", own, "every", "day", "at", "09:00", "to", "1", "to", "2"))
	now = now.AddDate(0, 0, 1)
	run(2)
	holds(t, leaves()["ben"], "Each: $146.67")
	d.form("admin", "/own-reports/"+own, 200, "remove", "yes")
	now = now.AddDate(0, 0, 1)
	run(0)
	holds(t, argString(d.a.state.find("schedules", parseID(last)), "detail"), "Stopped, because")
	if when(last) != "" {
		t.Fatal(when(last))
	}
	if x := d.a.as(Identity{User: 1, Role: "admin"}).unsentReports(); len(x) != 1 {
		t.Fatal(x)
	}
}

func TestReportSendDefinitions(t *testing.T) {
	for name, wrong := range map[string]string{"Owner": "sch_what", "Next": "sch_gone", "Removed": "sch_what"} {
		dir := sender(t, func(own map[string]any) { own["Sends"].(map[string]any)[name] = wrong })
		if a, e := Open(Options{Dir: dir, CheckOnly: true}); e == nil {
			a.Close()
			t.Errorf("%s was accepted as %s", wrong, name)
		}
	}
}
