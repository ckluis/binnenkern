package binnenkern

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const calendarConfig = `"Calendar":{"Meetings":{"Resource":"meetings","Title":"mee_name","Start":"mee_start","End":"mee_end","Zone":"mee_zone","Whole":"mee_whole","Place":"mee_place","Text":"mee_text","About":"mee_about","Organizer":"mee_usr_fk","Private":"mee_private","Free":"mee_free","Repeat":"mee_repeat","Last":"mee_last","Uid":"mee_uid","Sequence":"mee_sequence","Canceled":"mee_canceled"},
	"People":{"Resource":"meeting_people","Meeting":"mep_mee_fk","User":"mep_usr_fk","Contact":"mep_psn_fk","Address":"mep_address","Name":"mep_name","Answer":"mep_answer","For":"mep_for"},
	"Changes":{"Resource":"meeting_changes","Meeting":"mec_mee_fk","Was":"mec_was","Start":"mec_start","End":"mec_end","Skipped":"mec_skipped","Person":"mec_mep_fk","Answer":"mec_answer"},
	"Feeds":{"Resource":"feeds","Person":"fed_usr_fk","Hash":"fed_hash","At":"fed_at"},
	"Booking":{"Resource":"booking_pages","Person":"bkp_usr_fk","Word":"bkp_word","Title":"bkp_name","Text":"bkp_text","Place":"bkp_place","Zone":"bkp_zone","Length":"bkp_length","Buffer":"bkp_buffer","Notice":"bkp_notice","Ahead":"bkp_ahead","Active":"bkp_active","Hours":{"Resource":"booking_hours","Day":"bkh_day","From":"bkh_from","To":"bkh_to"},"Hourly":10},
	"Outside":{"Resource":"calendars_elsewhere","Person":"cel_usr_fk","Name":"cel_name","Address":"cel_address","At":"cel_at","Problem":"cel_problem","Events":{"Resource":"events_elsewhere","Calendar":"eel_cel_fk","Key":"eel_key","Title":"eel_title","Place":"eel_place","Start":"eel_start","End":"eel_end","Zone":"eel_zone","Whole":"eel_whole","Free":"eel_free","Repeat":"eel_repeat","Last":"eel_last","Skip":"eel_skip"}},
	"Email":"eml_calendar","Hours":"sta_tms_fk","Usual":1,"Address":"sta_email","Away":"leave","Remind":15,"Page":"calendar"},`

// calendarApp adds a calendar to the application with customers. Helpers read
// tickets and clerks do not, and a guard has no calendar at all.
func calendarApp(t *testing.T, change ...string) string {
	t.Helper()
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	table := func(route, table, prefix string, fields ...string) string {
		return fmt.Sprintf(`{"route":%q,"table":%q,"fields":[%s]}`, route, table, strings.Join(append([]string{field(prefix+"_id", "integer", ""), field(prefix+"_version", "integer", "")}, fields...), ","))
	}
	const optional, derived, no, own = `,"optional":true`, `,"derived":true`, `,"default":false`, `,"privacy":{"class":"personal","subject":"contact","purpose":"help"}`
	const answers = `,"enum":["Open","Yes","No","Maybe"]`
	tables := strings.Join([]string{
		table("meetings", "meeting_mee", "mee", field("mee_name", "string", `,"limit":200`), field("mee_start", "string", ""), field("mee_end", "string", ""), field("mee_zone", "string", optional), field("mee_whole", "boolean", no), field("mee_place", "string", optional), field("mee_text", "string", optional+`,"limit":4000`), field("mee_about", "string", `,"any":true`+optional), field("mee_usr_fk", "integer", optional), field("mee_private", "boolean", no), field("mee_free", "boolean", no),
			field("mee_repeat", "string", optional), field("mee_last", "string", optional+derived), field("mee_uid", "string", optional+derived), field("mee_sequence", "integer", derived+`,"default":0`), field("mee_canceled", "boolean", derived+no)),
		table("meeting_people", "meeting_person_mep", "mep", field("mep_mee_fk", "integer", ""), field("mep_position", "integer", ""), field("mep_usr_fk", "integer", optional), field("mep_psn_fk", "integer", optional), field("mep_address", "string", optional+own), field("mep_name", "string", optional+own), field("mep_answer", "string", derived+answers+`,"default":"Open"`), field("mep_for", "string", optional+derived)),
		table("meeting_changes", "meeting_change_mec", "mec", field("mec_mee_fk", "integer", ""), field("mec_was", "string", ""), field("mec_start", "string", optional), field("mec_end", "string", optional), field("mec_skipped", "boolean", no), field("mec_mep_fk", "integer", optional+`,"cleared":true`), field("mec_answer", "string", optional+answers)),
		table("feeds", "feed_fed", "fed", field("fed_usr_fk", "integer", `,"unique":true`), field("fed_hash", "string", optional), field("fed_at", "string", "")),
		table("calendars_elsewhere", "calendar_elsewhere_cel", "cel", field("cel_usr_fk", "integer", ""), field("cel_name", "string", `,"limit":80`), field("cel_address", "string", `,"limit":4000`), field("cel_at", "string", optional), field("cel_problem", "string", optional+`,"limit":300`)),
		table("events_elsewhere", "event_elsewhere_eel", "eel", field("eel_cel_fk", "integer", ""), field("eel_key", "string", ""), field("eel_title", "string", `,"limit":200`), field("eel_place", "string", optional+`,"limit":200`), field("eel_start", "string", ""), field("eel_end", "string", ""), field("eel_zone", "string", optional), field("eel_whole", "boolean", no), field("eel_free", "boolean", no), field("eel_repeat", "string", optional), field("eel_last", "string", optional), field("eel_skip", "string", optional+`,"limit":4000`)),
		table("booking_pages", "booking_page_bkp", "bkp", field("bkp_usr_fk", "integer", ""), field("bkp_word", "string", `,"unique":true`), field("bkp_name", "string", ""), field("bkp_text", "string", optional), field("bkp_place", "string", optional), field("bkp_zone", "string", optional), field("bkp_length", "integer", `,"default":30`), field("bkp_buffer", "integer", `,"default":0`), field("bkp_notice", "integer", `,"default":0`), field("bkp_ahead", "integer", `,"default":14`), field("bkp_active", "boolean", `,"default":true`)),
		table("booking_hours", "booking_hour_bkh", "bkh", field("bkh_bkp_fk", "integer", ""), field("bkh_position", "integer", ""), field("bkh_day", "string", `,"enum":["Monday","Tuesday","Wednesday","Thursday","Friday","Saturday","Sunday"]`), field("bkh_from", "string", ""), field("bkh_to", "string", "")),
		table("staff", "staff_sta", "sta", field("sta_name", "string", ""), field("sta_usr_fk", "integer", `,"unique":true`+optional), field("sta_sta_boss_fk", "integer", `,"ref":"staff","key":"boss"`+optional), field("sta_tms_fk", "integer", optional), field("sta_email", "string", optional)),
		table("leave", "leave_lea", "lea", field("lea_sta_fk", "integer", ""), field("lea_from", "date", ""), field("lea_until", "date", ""), field("lea_late", "boolean", no), field("lea_early", "boolean", no), field("lea_tms_fk", "integer", `,"from":"lea_sta_fk.sta_tms_fk"`+derived+optional), field("lea_days", "number", `,"minimum":0`+derived+optional), field("lea_status", "string", `,"enum":["Asked","Approved"],"default":"Asked"`), field("lea_why", "string", optional)),
	}, ",")
	dir := portalApp(t, append([]string{
		`{"route":"offers"`, tables + `,{"route":"offers"`,
		`"eml_then","label":"Then","type":"string","description":"A field.","optional":true}`, `"eml_then","label":"Then","type":"string","description":"A field.","optional":true},` + field("eml_calendar", "string", optional+own+`,"limit":60000`),
		`"Schedules":{"Page"`, calendarConfig + `"People":{"Resource":"staff","User":"sta_usr_fk","Manager":"sta_sta_boss_fk"},"Ranges":{"leave":{"Label":"Leave","Person":"lea_sta_fk","From":"lea_from","Until":"lea_until","Days":"lea_days","Calendar":"lea_tms_fk","HalfFirst":"lea_late","HalfLast":"lea_early","Open":"counted","Public":"approved"}},"Schedules":{"Page"`,
		`"Lines":{`, `"Lines":{"meeting_people":{"Parent":"meetings","Link":"mep_mee_fk","Position":"mep_position"},"booking_hours":{"Parent":"booking_pages","Link":"bkh_bkp_fk","Position":"bkh_position"},`,
		`"Views":{`, `"Views":{"leave":{"counted":[{"Field":"lea_status","Op":"eq","Values":["Asked","Approved"]}],"approved":[{"Field":"lea_status","Op":"eq","Values":["Approved"]}]},`,
		`"Policies":{"helper":{"Shared":[`, `"Policies":{"clerk":{"Shared":["users","shops","persons"],"Owner":{"meetings":"mee_usr_fk","booking_pages":"bkp_usr_fk"},"Create":["meetings"],"Edit":["meetings"],"Pages":["meetings","calendar"]},"guard":{"Shared":["users","shops","persons"],"Pages":["calendar"]},
			"helper":{"Owner":{"meetings":"mee_usr_fk","booking_pages":"bkp_usr_fk"},"Shared":[`,
		`"Create":["tickets"],"Edit":["tickets"]`, `"Create":["tickets","meetings","booking_pages"],"Edit":["tickets","meetings","booking_pages"]`,
		`"Pages":["tickets"]}}`, `"Pages":["tickets","meetings","calendar"]}}`,
	}, change...)...)
	seed, _ := os.ReadFile(filepath.Join(dir, "seed.json"))
	text := strings.Replace(string(seed), `{"id":2,"version":1,"name":"Ben"}`, `{"id":2,"version":1,"name":"Ben"},{"id":3,"version":1,"name":"Cleo"},{"id":4,"version":1,"name":"Dan"},{"id":5,"version":1,"name":"Gus"}`, 1)
	text = strings.Replace(text, `"times":[`, `"staff":[{"id":1,"version":1,"name":"Ada","usr_fk":1,"tms_fk":1},{"id":2,"version":1,"name":"Ben","usr_fk":2,"tms_fk":1,"email":"ben@shop.example"},{"id":3,"version":1,"name":"Dan","usr_fk":4,"tms_fk":1}],
		"leave":[{"id":1,"version":1,"sta_fk":3,"from":"2026-12-23","until":"2026-12-23","late":false,"early":false,"status":"Approved","days":1,"why":"Knee surgery"},{"id":2,"version":1,"sta_fk":3,"from":"2026-12-24","until":"2026-12-24","late":false,"early":false,"status":"Asked","days":1}],"times":[`, 1)
	for name, page := range map[string]string{
		"seed.json":                 text,
		"pages/meetings/[id].html":  `{{$m := meeting .id (query "was")}}<main>{{with $m}}{{.title}} {{.when}} {{.count}}{{range .people}} [{{.name}} {{.answer}}]{{end}}{{end}}</main>`,
		"pages/meetings/index.html": `{{$n := new_meeting (query "about")}}<main>{{with $n}}{{.date}} {{.from}} to {{.lastDate}} {{.until}}{{with .about}} about {{.title}}{{end}}{{range .people}} [{{.name}}{{if .on}} on{{end}}]{{end}}{{end}}</main>`,
		"pages/calendar.html":       `{{$c := calendar (query "view") (query "date") (query "people")}}<main>{{$c.title}}{{range $c.days}}{{range .items}} [{{.title}} {{.time}} {{.from}}+{{.long}} {{.lane}}/{{.lanes}}]{{end}}{{range .whole}} ({{.title}}){{end}}{{range .away}} &lt;{{.text}}&gt;{{end}}{{end}}</main>`,
	} {
		path := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if e := os.WriteFile(path, []byte(page), 0o600); e != nil {
			t.Fatal(e)
		}
	}
	return dir
}

type agenda struct {
	*customers
	box string
}

func newAgenda(t *testing.T, change ...string) *agenda { return newAgendaWith(t, nil, change...) }
func newAgendaWith(t *testing.T, server CallServer, change ...string) *agenda {
	t.Helper()
	box := t.TempDir()
	hold := mailHold
	mailHold = 0
	t.Cleanup(func() { mailHold = hold })
	p := &porch{t: t, now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	who := func(login string, user int, role string) Identity {
		return Identity{Login: login, User: user, Role: role, Secret: login, Purposes: []string{"help"}}
	}
	p.o = Options{Dir: calendarApp(t, change...), DatabaseURL: os.Getenv("BK_CALENDAR_TEST_DATABASE"), HoldSchedules: true, FileDirectory: t.TempDir(), Address: "http://localhost", Now: p.clock, Calls: server, Mailer: &Mailer{Folder: box, From: "help@shop.example", Incoming: helpSecret},
		Identities: []Identity{who("boss", 1, "admin"), who("ben", 2, "helper"), who("cleo", 3, "clerk"), who("dan", 4, "helper"), who("gus", 5, "guard")}}
	if p.o.DatabaseURL == "" {
		p.o.File = filepath.Join(t.TempDir(), "state.json")
	}
	p.start(true)
	t.Cleanup(func() { p.a.Close() })
	return &agenda{&customers{p, desk{t, p.a}}, box}
}

func (c *agenda) do(who string, want int, body string) Row {
	c.t.Helper()
	out := Row{}
	text := c.d.post(who, "/api/calendar", strings.ReplaceAll(body, "'", `"`), want)
	if want == 200 {
		if e := json.Unmarshal([]byte(text), &out); e != nil {
			c.t.Fatal(e)
		}
		return out
	}
	return Row{"error": text}
}
func (c *agenda) undo(who string, said Row) Row {
	c.t.Helper()
	b, _ := json.Marshal(said["undo"])
	return c.do(who, 200, string(b))
}

// seen lists what a calendar shows, as titles and times.
func (c *agenda) seen(who, query string) []string {
	c.t.Helper()
	var x struct {
		Days []struct {
			Date         string
			Items, Whole []struct {
				Title, Time, Answer string
				Busy                bool
			}
		}
	}
	if e := json.Unmarshal([]byte(c.d.get(who, "/api/calendar?"+query, 200)), &x); e != nil {
		c.t.Fatal(e)
	}
	out := []string{}
	for _, day := range x.Days {
		for _, y := range append(day.Whole, day.Items...) {
			out = append(out, strings.Join(strings.Fields(day.Date+" "+y.Time+" "+y.Title), " "))
		}
	}
	return out
}
func (c *agenda) sees(who, query string, want ...string) {
	c.t.Helper()
	if got := c.seen(who, query); !slices.Equal(got, want) {
		c.t.Fatalf("%s sees %q, wanted %q", who, got, want)
	}
}

// mails gives the emails that went out since the last time, by address.
func (c *agenda) mails() map[string]string {
	c.t.Helper()
	c.deliver()
	out := map[string]string{}
	files, _ := filepath.Glob(filepath.Join(c.box, "*"))
	slices.Sort(files)
	for _, name := range files {
		b, _ := os.ReadFile(name)
		os.Remove(name)
		text := string(b)
		to := regexp.MustCompile(`(?m)^To: .*?([^\s<>]+@[^\s<>]+)>?\r?$`).FindStringSubmatch(text)
		if to == nil {
			c.t.Fatal(text)
		}
		out[to[1]] += text
	}
	return out
}

// calendarIn decodes the calendar in an email.
func calendarIn(t *testing.T, raw string) string {
	t.Helper()
	_, after, ok := strings.Cut(raw, "Content-Type: text/calendar")
	if !ok {
		t.Fatal("no calendar in", raw)
	}
	_, after, _ = strings.Cut(after, "\r\n\r\n")
	after, _, _ = strings.Cut(after, "\r\n--")
	b, e := base64.StdEncoding.DecodeString(strings.ReplaceAll(after, "\r\n", ""))
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

func (c *agenda) receive(raw string, want int) string {
	c.t.Helper()
	body := []byte(strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\n", "\r\n"))
	stamp, sign := Sign(helpSecret, body, time.Now())
	r := httptest.NewRequest("POST", "http://localhost"+receivePath, bytes.NewReader(body))
	r.Header.Set("X-BK-Time", stamp)
	r.Header.Set("X-BK-Signature", sign)
	w := httptest.NewRecorder()
	c.a.Handler().ServeHTTP(w, r)
	if w.Code != want {
		c.t.Fatalf("%d, wanted %d: %s", w.Code, want, w.Body.String())
	}
	return w.Body.String()
}

var replies int

// answer is what a mail program sends when a guest answers.
func (c *agenda) answer(from, attendee, state, ics string, more ...string) string {
	replies++
	lines := []string{"BEGIN:VCALENDAR", "PRODID:-//Test//EN", "VERSION:2.0", "METHOD:REPLY", "BEGIN:VEVENT", "UID:" + icsValue(ics, "UID"), "SEQUENCE:" + icsValue(ics, "SEQUENCE"), "DTSTAMP:20261221T090000Z"}
	lines = append(append(lines, more...), "ATTENDEE;PARTSTAT="+state+";CN=\"Zoe; Ash\":MAILTO:"+attendee, "END:VEVENT", "END:VCALENDAR")
	return fmt.Sprintf("From: Zoe Ash <%s>\nTo: help@shop.example\nDate: %s\nSubject: Answer\nMessage-ID: <reply%d@acme.example>\nMIME-Version: 1.0\nContent-Type: multipart/alternative; boundary=x\n\n--x\nContent-Type: text/plain\n\nAnswered.\n--x\nContent-Type: text/calendar; method=REPLY; charset=UTF-8\n\n%s\n--x--\n", from, c.clock().Format(time.RFC1123Z), replies, strings.Join(lines, "\n"))
}

func TestRecurrence(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	york, _ := time.LoadLocation("America/New_York")
	at := func(zone *time.Location, v string) time.Time {
		x, e := time.ParseInLocation("2006-01-02 15:04", v, zone)
		if e != nil {
			t.Fatal(e)
		}
		return x.UTC()
	}
	list := func(zone *time.Location, first, rule, from string, most int) string {
		r, e := readRepeat(rule)
		if e != nil {
			t.Fatal(rule, e)
		}
		start := at(zone, first)
		r.settle(start.In(zone))
		out := []string{}
		for x := range r.starts(start, zone, at(zone, from)) {
			if x.Before(at(zone, from)) {
				continue
			}
			if out = append(out, x.In(zone).Format("01-02 15:04")); len(out) == most {
				break
			}
		}
		return strings.Join(out, ", ")
	}
	for _, x := range []struct {
		zone                    *time.Location
		first, rule, from, want string
	}{
		{berlin, "2026-10-23 09:00", "FREQ=DAILY", "2026-10-24 00:00", "10-24 09:00, 10-25 09:00, 10-26 09:00"},
		{york, "2026-03-05 09:30", "FREQ=WEEKLY", "2026-03-01 00:00", "03-05 09:30, 03-12 09:30, 03-19 09:30"},
		{berlin, "2026-12-21 09:00", "FREQ=WEEKLY;BYDAY=MO,WE", "2026-12-22 00:00", "12-23 09:00, 12-28 09:00, 12-30 09:00"},
		{berlin, "2026-12-21 09:00", "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,FR", "2026-12-21 00:00", "12-21 09:00, 12-25 09:00, 01-04 09:00"},
		{berlin, "2026-01-31 09:00", "FREQ=MONTHLY", "2026-01-01 00:00", "01-31 09:00, 03-31 09:00, 05-31 09:00"},
		{berlin, "2026-01-31 09:00", "FREQ=MONTHLY;BYMONTHDAY=-1", "2026-02-01 00:00", "02-28 09:00, 03-31 09:00, 04-30 09:00"},
		{berlin, "2026-12-08 09:00", "FREQ=MONTHLY;BYDAY=2TU", "2026-12-01 00:00", "12-08 09:00, 01-12 09:00, 02-09 09:00"},
		{berlin, "2026-11-27 09:00", "FREQ=MONTHLY;BYDAY=-1FR", "2026-12-01 00:00", "12-25 09:00, 01-29 09:00, 02-26 09:00"},
		{berlin, "2024-02-29 09:00", "FREQ=YEARLY", "2024-01-01 00:00", "02-29 09:00, 02-29 09:00, 02-29 09:00"},
		{berlin, "2026-12-21 09:00", "FREQ=DAILY;COUNT=2", "2026-01-01 00:00", "12-21 09:00, 12-22 09:00"},
		{berlin, "2026-12-21 09:00", "FREQ=DAILY;UNTIL=20261222", "2026-01-01 00:00", "12-21 09:00, 12-22 09:00"},
		// The hour that is skipped in spring moves the meeting on that day alone.
		{berlin, "2027-03-27 02:30", "FREQ=DAILY", "2027-03-27 00:00", "03-27 02:30, 03-28 03:30, 03-29 02:30"},
		// In autumn it happens twice, and the meeting takes the first one.
		{berlin, "2026-10-24 02:30", "FREQ=DAILY", "2026-10-24 00:00", "10-24 02:30, 10-25 02:30, 10-26 02:30"},
	} {
		if got := list(x.zone, x.first, x.rule, x.from, 3); got != x.want {
			t.Errorf("%s from %s: %s, wanted %s", x.rule, x.first, got, x.want)
		}
	}
	if x := wallTime(berlin, 2026, 10, 25, 2, 30, 0); x.UTC().Hour() != 0 {
		t.Error("the second of two:", x.UTC())
	}
	for _, rule := range []string{"", "FREQ=HOURLY", "FREQ=DAILY;INTERVAL=0", "FREQ=DAILY;INTERVAL=-1", "FREQ=DAILY;INTERVAL=99999999999", "FREQ=DAILY;COUNT=0", "FREQ=DAILY;COUNT=5;UNTIL=20270101", "FREQ=DAILY;UNTIL=20271301", "FREQ=WEEKLY;BYDAY=XX", "FREQ=WEEKLY;BYDAY=1MO", "FREQ=MONTHLY;BYDAY=6MO", "FREQ=MONTHLY;BYMONTHDAY=32", "FREQ=DAILY;FREQ=DAILY", "FREQ=DAILY;BYSECOND=1", "FREQ=DAILY\r\nX:1", "INTERVAL=2", strings.Repeat("FREQ=DAILY;", 1000)} {
		if _, e := readRepeat(rule); e == nil {
			t.Errorf("%.40q is accepted", rule)
		}
	}
	// A rule from long ago starts near the day it is asked for.
	began := time.Now()
	if got := list(berlin, "1970-01-01 09:00", "FREQ=DAILY", "2199-06-01 00:00", 1); got != "06-01 09:00" || time.Since(began) > time.Second {
		t.Error(got, time.Since(began))
	}
	// One without any day comes to an end.
	r, _ := readRepeat("FREQ=YEARLY;INTERVAL=1")
	start := at(berlin, "2024-02-29 09:00")
	r.settle(start)
	n := 0
	for range r.starts(start, berlin, start) {
		if n++; n > 100000 {
			t.Fatal("without an end")
		}
	}
}

func TestCalendarFiles(t *testing.T) {
	var w icsWriter
	w.line("SUMMARY:" + icsText("Zoë, lunch; \\ bring\r\nBEGIN:VEVENT "+strings.Repeat("ü", 90)))
	for _, line := range strings.SplitAfter(strings.TrimSuffix(w.String(), "\r\n"), "\r\n") {
		if len(strings.TrimSuffix(line, "\r\n")) > 75 || !strings.HasPrefix(line, "SUMMARY") && line[0] != ' ' || strings.ContainsRune(line, '\uFFFD') {
			t.Errorf("%d %q", len(line), line)
		}
	}
	holds(t, unfolded(w.String()), `SUMMARY:Zoë\, lunch\; \\ bring\nBEGIN:VEVENT ü`)
	if s := icsName("Zoe\"\r\nATTENDEE:x^ \x00"); strings.ContainsAny(s[1:len(s)-1], "\"\r\n\x00") {
		t.Errorf("%q", s)
	}
	for _, raw := range []string{"", "BEGIN:VCALENDAR", "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\n" + strings.Repeat("X:1\r\n", 100000), "BEGIN:VCALENDAR\r\n" + strings.Repeat("BEGIN:VEVENT\r\n", 5000), "\x00\xff\r\n:::\r\n;;=\":\r\n"} {
		readIcs([]byte(raw)) // it does not fall over
	}
	x, ok := readIcsLine(`ATTENDEE;CN="Ash: Zoe;";PARTSTAT=ACCEPTED:mailto:zoe@acme.example`)
	if !ok || x.value != "mailto:zoe@acme.example" || x.with["PARTSTAT"] != "ACCEPTED" {
		t.Error(ok, x)
	}
}

func TestMeetings(t *testing.T) {
	c := newAgenda(t)
	// Times are in the zone of the application, and people are colleagues.
	said := c.do("ben", 200, `{"do":"plan","title":"Weekly","start":"2026-12-21T14:00","minutes":30,"repeat":"FREQ=WEEKLY;BYDAY=MO,WE","people":[3,4]}`)
	id := num(said["id"])
	x := c.a.state.find("meetings", id)
	if x["start"] != "2026-12-21T13:00:00Z" || x["end"] != "2026-12-21T13:30:00Z" || num(x["usr_fk"]) != 2 || x["zone"] != "Europe/Berlin" || len(argString(x, "uid")) != 32 || c.a.state.size("meeting_people") != 2 {
		t.Fatal(x)
	}
	c.sees("ben", "date=2026-12-21", "2026-12-21 14:00 to 14:30 Weekly", "2026-12-23 14:00 to 14:30 Weekly")
	c.sees("cleo", "date=2026-12-21", "2026-12-21 14:00 to 14:30 Weekly", "2026-12-23 14:00 to 14:30 Weekly")
	// Summer time does not move it.
	c.sees("ben", "date=2027-03-29&view=day", "2027-03-29 14:00 to 14:30 Weekly")
	c.sees("ben", "date=2027-03-29&view=day&zone=UTC", "2027-03-29 12:00 to 12:30 Weekly")

	one := func(do, was, more string) string {
		return fmt.Sprintf(`{"do":%q,"id":%d,"was":%q,"scope":"one"%s}`, do, id, was, more)
	}
	// One day moves out of its week, and comes back.
	moved := c.do("ben", 200, one("move", "2026-12-23T13:00:00Z", `,"start":"2026-12-29T10:00"`))
	c.sees("ben", "date=2026-12-21", "2026-12-21 14:00 to 14:30 Weekly")
	c.sees("ben", "date=2026-12-28", "2026-12-28 14:00 to 14:30 Weekly", "2026-12-29 10:00 to 10:30 Weekly", "2026-12-30 14:00 to 14:30 Weekly")
	again := c.do("ben", 200, one("move", "2026-12-23T13:00:00Z", `,"start":"2026-12-29T11:00"`))
	c.undo("ben", again)
	c.sees("ben", "view=day&date=2026-12-29", "2026-12-29 10:00 to 10:30 Weekly")
	c.undo("ben", moved)
	c.sees("ben", "view=day&date=2026-12-29")
	skipped := c.do("ben", 200, one("cancel", "2026-12-23T13:00:00Z", ""))
	c.sees("ben", "date=2026-12-21", "2026-12-21 14:00 to 14:30 Weekly")
	c.do("ben", 422, one("move", "2026-12-23T13:00:00Z", `,"start":"2026-12-29T10:00"`))
	c.do("ben", 422, one("move", "2026-12-22T13:00:00Z", `,"start":"2026-12-29T10:00"`))
	c.do("ben", 422, one("change", "2026-12-28T13:00:00Z", `,"title":"Another"`))
	c.undo("ben", skipped)
	c.sees("ben", "date=2026-12-21", "2026-12-21 14:00 to 14:30 Weekly", "2026-12-23 14:00 to 14:30 Weekly")

	// Everything moves by a day, and a day that was moved stays moved.
	c.do("ben", 200, one("cancel", "2026-12-28T13:00:00Z", ""))
	all := c.do("ben", 200, fmt.Sprintf(`{"do":"move","id":%d,"was":"2026-12-23T13:00:00Z","scope":"all","start":"2026-12-24T15:00"}`, id))
	c.sees("ben", "date=2026-12-21", "2026-12-22 15:00 to 15:30 Weekly", "2026-12-24 15:00 to 15:30 Weekly")
	c.sees("ben", "date=2026-12-28", "2026-12-31 15:00 to 15:30 Weekly")
	c.undo("ben", all)
	c.sees("ben", "date=2026-12-28", "2026-12-30 14:00 to 14:30 Weekly")

	// From a day on, there is a series of its own.
	next := c.do("ben", 200, fmt.Sprintf(`{"do":"change","id":%d,"was":"2027-01-06T13:00:00Z","scope":"following","title":"Later"}`, id))
	if num(next["id"]) == id {
		t.Fatal(next)
	}
	c.sees("ben", "date=2027-01-04", "2027-01-04 14:00 to 14:30 Weekly", "2027-01-06 14:00 to 14:30 Later")
	c.sees("dan", "date=2027-01-11", "2027-01-11 14:00 to 14:30 Later", "2027-01-13 14:00 to 14:30 Later")

	// Whole days are days wherever somebody looks from.
	c.do("ben", 200, `{"do":"plan","title":"Fair","start":"2027-02-01","end":"2027-02-02","whole":true}`)
	c.sees("ben", "date=2027-02-01&zone=Pacific/Auckland", "2027-02-01 Fair", "2027-02-02 Fair", "2027-02-02 02:00 to 02:30 Later", "2027-02-04 02:00 to 02:30 Later")

	for _, body := range []string{`{"do":"plan","title":"x"}`, `{"do":"plan","title":"x","start":"2026-12-21T10:00","end":"2026-12-21T09:00"}`, `{"do":"plan","title":"x","start":"2026-12-21T10:00","end":"2027-03-21T09:00"}`, `{"do":"plan","title":"x","start":"tomorrow","minutes":5}`, `{"do":"plan","title":"x","start":"0001-01-01T00:00","minutes":5}`,
		`{"do":"plan","title":"x","start":"2026-12-21T10:00","minutes":5,"zone":"../../etc/passwd"}`, `{"do":"plan","title":"x","start":"2026-12-21T10:00","minutes":5,"organizer":1}`, `{"do":"plan","title":"x","start":"2026-12-21T10:00","minutes":5,"repeat":"FREQ=SECONDLY"}`, `{"do":"plan","title":"x","start":"2026-12-21T10:00","minutes":5,"people":["a@b.example, c@d.example"]}`,
		`{"do":"plan","title":{"a":1},"start":"2026-12-21T10:00","minutes":5}`, `{"do":"drop","id":1}`, `[]`} {
		if s := c.d.post("ben", "/api/calendar", body, map[bool]int{true: 400, false: 422}[body == "[]"]); s == "" {
			t.Error(body)
		}
	}
	for _, q := range []string{"date=x", "view=year", "people=99,x,-1", "date=9999-01-01", "zone=Local"} {
		c.d.get("ben", "/api/calendar?"+q, 200)
	}
	// The generic way of saving keeps the same rules.
	c.d.post("ben", "/api/meetings", `{"mee_name":"Plain","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-05-03T09:00:00Z"}`, 200)
	c.sees("ben", "view=day&date=2027-05-03", "2027-05-03 10:00 to 11:00 Plain", "2027-05-03 14:00 to 14:30 Later")
	c.d.post("ben", "/api/meetings", `{"mee_name":"Plain","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-05-03T09:00:00Z","mee_usr_fk":3}`, 403)
	c.d.post("ben", "/api/meetings", `{"mee_name":"Plain","mee_start":"noon","mee_end":"2027-05-03T09:00:00Z"}`, 422)
	c.d.post("ben", "/api/meetings", `{"mee_name":"Plain","mee_start":"2027-05-03T08:00:00Z","mee_end":"2027-05-03T09:00:00Z","mee_canceled":true}`, 422)
}

func TestWhoReadsMeetings(t *testing.T) {
	c := newAgenda(t)
	c.d.post("ben", "/api/tickets", `{"tic_name":"Lamp","tic_shp_fk":1}`, 200)
	plan := func(title, hour, more string) int {
		t.Helper()
		return num(c.do("ben", 200, fmt.Sprintf(`{"do":"plan","title":%q,"start":"2026-12-22T%s:00","minutes":60%s}`, title, hour, more))["id"])
	}
	alone := plan("Alone", "09", "")
	lamp := plan("Lamp", "10", `,"about":"tickets/1"`)
	shop := plan("Shop", "11", `,"about":"shops/1"`)
	secret := plan("Secret", "12", `,"about":"shops/1","private":true`)
	plan("Birthday", "13", `,"free":true,"private":true`)
	hidden := []string{"Alone", "Lamp", "Shop", "Secret", "Birthday"}
	day := func(titles ...string) (out []string) {
		for i, title := range titles {
			out = append(out, fmt.Sprintf("2026-12-22 %02d:00 to %02d:00 %s", 9+i, 10+i, title))
		}
		return out
	}
	c.sees("ben", "view=day&date=2026-12-22", day(hidden...)...)
	c.sees("dan", "view=day&date=2026-12-22&people=2", day("Busy", "Lamp", "Shop", "Busy", "Busy")...)
	c.sees("cleo", "view=day&date=2026-12-22&people=2", day("Busy", "Busy", "Shop", "Busy", "Busy")...)
	c.sees("boss", "view=day&date=2026-12-22&people=2", day("Alone", "Lamp", "Shop", "Busy", "Busy")...)
	c.d.get("gus", "/api/meetings", 404)
	for _, who := range []string{"dan", "cleo", "boss", "gus"} {
		body := c.d.get(who, "/api/calendar?view=day&date=2026-12-22&people=2", 200)
		lacks(t, body, "Secret", "Birthday")
		c.d.get(who, fmt.Sprintf("/api/calendar/meeting?id=%d", secret), 404)
		c.do(who, map[bool]int{true: 403, false: 404}[who == "gus"], fmt.Sprintf(`{"do":"cancel","id":%d}`, secret))
	}
	// Every other way to the same records follows the same rule.
	for who, want := range map[string][]int{"ben": {200, 200, 200, 200}, "dan": {404, 200, 200, 404}, "cleo": {404, 404, 200, 404}} {
		for i, id := range []int{alone, lamp, shop, secret} {
			c.d.get(who, fmt.Sprintf("/api/meetings/%d", id), want[i])
		}
		list := c.d.get(who, "/api/meetings", 200)
		for i, title := range []string{"Alone", "\"Lamp", "Shop", "Secret"} {
			if strings.Contains(list, title) != (want[i] == 200) {
				t.Errorf("%s and %s: %s", who, title, list)
			}
		}
	}
	lacks(t, c.d.get("boss", "/api/meetings", 404), "Secret")
	lacks(t, c.d.get("boss", "/api/meeting_people", 404), "mep_")
	// A colleague in it reads it, and cannot change it.
	c.do("ben", 200, fmt.Sprintf(`{"do":"change","id":%d,"people":[3]}`, secret))
	holds(t, c.d.get("cleo", fmt.Sprintf("/api/calendar/meeting?id=%d", secret), 200), "Secret")
	c.do("cleo", 403, fmt.Sprintf(`{"do":"move","id":%d,"start":"2026-12-22T15:00"}`, secret))
	c.d.send("cleo", "PATCH", fmt.Sprintf("/api/meetings/%d", secret), "application/json", strings.NewReader(fmt.Sprintf(`{"mee_name":"Mine","mee_version":%v}`, c.a.state.find("meetings", secret)["version"])), 403)
	c.do("cleo", 422, `{"do":"plan","title":"x","start":"2026-12-22T10:00","minutes":5,"about":"tickets/1"}`)
	c.do("dan", 403, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"Yes"}`, shop))
	c.do("dan", 404, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"Yes"}`, secret))

	// Away shows without the reason, and only when it was approved.
	body := c.d.get("cleo", "/api/calendar?date=2026-12-21&people=4", 200)
	holds(t, body, "Dan is away")
	lacks(t, body, "Knee")
	if strings.Count(body, "Dan is away") != 1 {
		t.Error("a request shows")
	}
	holds(t, c.d.get("ben", fmt.Sprintf("/meetings/%d", lamp), 200), "Lamp Tuesday 22 December 2026, 10:00 to 11:00")
	holds(t, c.d.get("ben", "/calendar?view=day&date=2026-12-22", 200), "[Alone 09:00 to 10:00 36+4 0/1]")
}

func TestAnswersAndFreeTimes(t *testing.T) {
	c := newAgenda(t)
	id := num(c.do("ben", 200, `{"do":"plan","title":"Plan","start":"2026-12-22T10:00","minutes":60,"people":[3,4]}`)["id"])
	holds(t, c.d.get("cleo", "/api/inbox", 200), "Ben invites you", `"answers":true`)
	c.do("cleo", 200, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"Yes"}`, id))
	lacks(t, c.d.get("cleo", "/api/inbox", 200), "invites you")
	c.do("dan", 200, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"No"}`, id))
	c.sees("dan", "view=day&date=2026-12-22", "2026-12-22 10:00 to 11:00 Plan")
	c.sees("ben", "view=day&date=2026-12-22&people=4")
	holds(t, c.d.get("ben", "/api/inbox", 200), "Dan does not come")
	c.do("ben", 422, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"No"}`, id))

	free := func(who, q string) string { t.Helper(); return c.d.get(who, "/api/calendar/free?"+q, 200) }
	// Dan said no, so ten o'clock is free for him, and not for Cleo.
	holds(t, free("ben", "people=1,4&minutes=60&from=2026-12-22&days=1"), `"start":"2026-12-22T08:00:00Z"`)
	body := free("boss", "people=2,3&minutes=60&from=2026-12-22&days=1")
	lacks(t, body, `"start":"2026-12-22T09:00:00Z"`, `"start":"2026-12-22T09:30:00Z"`, "Plan")
	holds(t, body, `"start":"2026-12-22T08:00:00Z"`, `"start":"2026-12-22T10:00:00Z"`)
	// He is away on Wednesday, and the shop is closed on Friday.
	holds(t, free("ben", "people=4&minutes=30&from=2026-12-23&days=1"), `"times":[]`)
	holds(t, free("ben", "people=2&minutes=30&from=2026-12-25&days=3"), `"times":[]`)
	// Mondays have a lunch break.
	lacks(t, free("ben", "people=2&minutes=60&from=2026-12-28&days=1"), `"from":"12:`, `"from":"11:30"`)
	c.d.get("ben", "/api/calendar/free?people=99", 422)
	c.d.get("ben", "/api/calendar/free?people=2&days=4000", 422)
	c.d.get("ben", "/api/calendar/free?people=2&minutes=1", 422)

	// Another time asks again. Going back brings the answers back.
	moved := c.do("ben", 200, fmt.Sprintf(`{"do":"move","id":%d,"start":"2026-12-22T14:00"}`, id))
	holds(t, c.d.get("cleo", "/api/inbox", 200), "Ben invites you")
	c.undo("ben", moved)
	lacks(t, c.d.get("cleo", "/api/inbox", 200), "invites you")

	// The inbox reminds a quarter of an hour before.
	c.later(23*time.Hour + 40*time.Minute)
	lacks(t, c.d.get("cleo", "/api/inbox", 200), "Starts at")
	c.later(10 * time.Minute)
	holds(t, c.d.get("cleo", "/api/inbox", 200), "Starts at 10:00")
	lacks(t, c.d.get("dan", "/api/inbox", 200), "Starts at")
	c.do("ben", 200, fmt.Sprintf(`{"do":"cancel","id":%d}`, id))
	holds(t, c.d.get("cleo", "/api/inbox", 200), "Ben called it off")
	lacks(t, c.d.get("dan", "/api/inbox", 200), "called it off")

	// A series has an answer, and a day of it can have another.
	id = num(c.do("ben", 200, `{"do":"plan","title":"Daily","start":"2027-01-04T10:00","minutes":15,"repeat":"FREQ=DAILY;COUNT=5","people":[3]}`)["id"])
	c.do("cleo", 200, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"Yes"}`, id))
	off := c.do("cleo", 200, fmt.Sprintf(`{"do":"answer","id":%d,"answer":"No","scope":"one","was":"2027-01-05T09:00:00Z"}`, id))
	if got := c.seen("ben", "date=2027-01-04&people=3"); len(got) != 4 {
		t.Fatal(got)
	}
	c.undo("cleo", off)
	if got := c.seen("ben", "date=2027-01-04&people=3"); len(got) != 5 {
		t.Fatal(got)
	}
}

func TestInvitations(t *testing.T) {
	c := newAgenda(t)
	id := num(c.do("ben", 200, `{"do":"plan","title":"Visit; bring, \\ papers","start":"2027-01-12T10:00","minutes":60,"place":"Room 1","text":"See you.\r\nATTENDEE:mailto:evil@x.example","people":[{"contact":1},"Max Ohm <max@bolt.example>","ben@shop.example",4]}`)["id"])
	if c.a.state.size("meeting_people") != 3 {
		t.Fatal("people:", c.a.state.size("meeting_people"))
	}
	sent := c.mails()
	if len(sent) != 2 {
		t.Fatal(sent)
	}
	ics := calendarIn(t, sent["zoe@acme.example"])
	plain := unfolded(ics)
	holds(t, plain, "METHOD:REQUEST\r\n", "DTSTART:20270112T090000Z", `SUMMARY:Visit\; bring\, \\ papers`, `DESCRIPTION:See you.\nATTENDEE:mailto:evil@x.example`, "SEQUENCE:0", ":mailto:zoe@acme.example", `ORGANIZER;CN="Ben":mailto:help@shop.example`)
	lacks(t, plain, "\r\nATTENDEE:mailto:evil", "max@bolt.example", "dan")
	for _, line := range strings.Split(ics, "\r\n") {
		if len(line) > 75 {
			t.Errorf("a line of %d: %s", len(line), line)
		}
	}
	holds(t, sent["zoe@acme.example"], "Subject: Invitation:", "multipart/alternative")
	guest := func(name string) string {
		for _, x := range c.a.state.where("meeting_people", "mee_fk", float64(id)) {
			if strings.EqualFold(argString(x, "address"), name) {
				return c.a.planner().load(&c.a.state, id).answerOf(x, time.Time{})
			}
		}
		return "gone"
	}
	is := func(name, want string) {
		t.Helper()
		if got := guest(name); got != want {
			t.Fatalf("%s: %s, not %s", name, got, want)
		}
	}

	// Only the address that was invited answers.
	c.receive(c.answer("max@bolt.example", "zoe@acme.example", "ACCEPTED", ics), 200)
	is("zoe@acme.example", "Open")
	c.receive(c.answer("eve@x.example", "eve@x.example", "ACCEPTED", ics), 200)
	is("zoe@acme.example", "Open")
	c.receive(strings.Replace(c.answer("zoe@acme.example", "zoe@acme.example", "ACCEPTED", ics), icsValue(ics, "UID"), "ffffffffffffffffffffffffffffffff", 1), 200)
	is("zoe@acme.example", "Open")
	before := c.a.state.size("tickets")
	holds(t, c.receive(c.answer("Zoe@Acme.example", "ZOE@acme.example", "ACCEPTED", ics, `COMMENT:I bring cake\, too`), 200), `"answer":"Yes"`)
	is("zoe@acme.example", "Yes")
	if c.a.state.size("tickets") != before {
		t.Fatal("an answer opened a question")
	}
	if x := c.a.state.find("emails", c.a.state.size("emails")); x["status"] != mailReceived || !strings.Contains(argString(x, "body"), "I bring cake, too") || num(x["usr_fk"]) != 2 {
		t.Fatal(x)
	}
	c.later(time.Minute)
	c.receive(c.answer("zoe@acme.example", "zoe@acme.example", "TENTATIVE", ics), 200)
	is("zoe@acme.example", "Maybe")

	// Only what matters to guests goes out, once, with a higher number.
	c.mails()
	c.do("ben", 200, fmt.Sprintf(`{"do":"change","id":%d,"private":true}`, id))
	if x := c.mails(); len(x) != 0 {
		t.Fatal(x)
	}
	c.do("ben", 200, fmt.Sprintf(`{"do":"move","id":%d,"start":"2027-01-13T10:00"}`, id))
	is("zoe@acme.example", "Open")
	sent = c.mails()
	later := calendarIn(t, sent["zoe@acme.example"])
	if len(sent) != 2 || icsValue(later, "SEQUENCE") == "0" || icsValue(later, "UID") != icsValue(ics, "UID") {
		t.Fatal(sent)
	}
	// An answer to the old time counts for nothing.
	holds(t, c.receive(c.answer("zoe@acme.example", "zoe@acme.example", "ACCEPTED", ics), 200), "the meeting changed since")
	is("zoe@acme.example", "Open")
	c.receive(c.answer("zoe@acme.example", "zoe@acme.example", "DECLINED", later), 200)
	is("zoe@acme.example", "No")
	holds(t, c.d.get("ben", "/api/inbox", 200), "Zoe Ash does not come")

	// Moving there and back before the email leaves tells nobody.
	mailHold = 10 * time.Second
	c.undo("ben", c.do("ben", 200, fmt.Sprintf(`{"do":"move","id":%d,"start":"2027-01-14T10:00"}`, id)))
	c.later(time.Minute)
	if x := c.mails(); len(x) != 0 {
		t.Fatal(x)
	}
	mailHold = 0
	// Whoever leaves is told, and the others are not.
	c.do("ben", 200, fmt.Sprintf(`{"do":"change","id":%d,"people":[{"contact":1}]}`, id))
	if sent = c.mails(); len(sent) != 1 {
		t.Fatal(sent)
	}
	holds(t, unfolded(calendarIn(t, sent["max@bolt.example"])), "METHOD:CANCEL", "STATUS:CANCELLED")
	c.do("ben", 200, fmt.Sprintf(`{"do":"cancel","id":%d}`, id))
	if sent = c.mails(); len(sent) != 1 {
		t.Fatal(sent)
	}
	holds(t, unfolded(calendarIn(t, sent["zoe@acme.example"])), "METHOD:CANCEL")

	// A series with a day off, and an answer to one day.
	id = num(c.do("ben", 200, `{"do":"plan","title":"Call","start":"2027-01-18T10:00","minutes":30,"repeat":"FREQ=WEEKLY;COUNT=4","people":["zoe@acme.example"]}`)["id"])
	c.do("ben", 200, fmt.Sprintf(`{"do":"cancel","id":%d,"scope":"one","was":"2027-01-25T09:00:00Z"}`, id))
	c.do("ben", 200, fmt.Sprintf(`{"do":"move","id":%d,"scope":"one","was":"2027-02-01T09:00:00Z","start":"2027-02-02T11:00"}`, id))
	last := ""
	for _, x := range c.a.state.where("emails", "status", mailQueued) {
		last = argString(x, "calendar")
	}
	holds(t, unfolded(last), "RRULE:FREQ=WEEKLY", "BEGIN:VTIMEZONE\r\nTZID:Europe/Berlin", "EXDATE;TZID=Europe/Berlin:20270125T100000", "RECURRENCE-ID;TZID=Europe/Berlin:20270201T100000", "DTSTART;TZID=Europe/Berlin:20270202T110000")
	sent = c.mails()
	if strings.Count(sent["zoe@acme.example"], "Subject: ") != 1 {
		t.Fatal("more than one email for three changes at once")
	}
	ics = calendarIn(t, sent["zoe@acme.example"])
	c.receive(c.answer("zoe@acme.example", "zoe@acme.example", "ACCEPTED", ics), 200)
	c.receive(c.answer("zoe@acme.example", "zoe@acme.example", "DECLINED", ics, "RECURRENCE-ID:20270208T090000Z"), 200)
	is("zoe@acme.example", "Yes")
	holds(t, c.d.get("ben", fmt.Sprintf("/api/calendar/meeting?id=%d&was=%s", id, url.QueryEscape("2027-02-08T09:00:00Z")), 200), `"answer":"No"`)
}

func TestFeeds(t *testing.T) {
	c := newAgenda(t)
	c.do("ben", 200, `{"do":"plan","title":"Mine","start":"2027-01-12T10:00","minutes":60,"private":true,"people":["max@bolt.example"]}`)
	c.do("dan", 200, `{"do":"plan","title":"Of Dan","start":"2027-01-12T10:00","minutes":60}`)
	feed := func(who, do string) string {
		t.Helper()
		var x Row
		json.Unmarshal([]byte(c.d.post(who, "/api/calendar/feed", `{"do":"`+do+`"}`, 200)), &x)
		return argString(x, "path")
	}
	path := feed("ben", "new")
	read := func(path string, want int, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "http://localhost"+path, nil)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		c.a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w
	}
	w := read(path, 200)
	holds(t, w.Body.String(), "SUMMARY:Mine", "METHOD:PUBLISH")
	lacks(t, w.Body.String(), "Of Dan", "max@")
	c.later(time.Minute)
	read(path, 304, "If-None-Match", w.Header().Get("ETag"))
	secret := strings.TrimSuffix(strings.TrimPrefix(path, feedPath), ".ics")
	b, _ := json.Marshal(c.a.state)
	if len(secret) != 43 || bytes.Contains(b, []byte(secret)) {
		t.Fatal("the secret is stored")
	}
	lacks(t, c.d.get("ben", "/api/calendar?date=2027-01-11", 200), secret)
	read(strings.TrimSuffix(path, ".ics"), 404)
	read(feedPath+strings.Repeat("a", 43)+".ics", 404)
	read(feedPath+"../../state.ics", 404)
	next := feed("ben", "new")
	read(path, 404)
	read(next, 200)
	feed("ben", "off")
	read(next, 404)
	c.d.get("boss", "/api/feeds", 404)
	c.d.get("ben", "/api/feeds", 404)
	c.d.post("gus", "/api/calendar/feed", `{"do":"new"}`, 403)
	// It ends with the right to come in.
	path = feed("dan", "new")
	read(path, 200)
	c.a.opt.Identities = c.a.opt.Identities[:3]
	read(path, 404)
}

func TestBooking(t *testing.T) {
	c := newAgenda(t)
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"ben-call","bkp_name":"A call","bkp_length":30,"bkp_buffer":15,"bkp_notice":2,"bkp_ahead":10,"booking_hours":[{"bkh_day":"Tuesday","bkh_from":"09:00","bkh_to":"12:00"},{"bkh_day":"Friday","bkh_from":"09:00","bkh_to":"12:00"}]}`, 200)
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"Ben Call","bkp_name":"x"}`, 422)
	// Nobody opens the calendar of a colleague to the world.
	c.d.post("dan", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"of-ben","bkp_name":"x"}`, 403)
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"ben-2","bkp_name":"x","bkp_length":0}`, 422)
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"ben-2","bkp_name":"x","booking_hours":[{"bkh_day":"Monday","bkh_from":"12:00","bkh_to":"09:00"}]}`, 422)
	c.do("ben", 200, `{"do":"plan","title":"Dentist","start":"2026-12-22T10:00","minutes":30,"place":"Clinic"}`)
	g := c.guest("198.51.100.1")
	body := g.get("/portal/meet/ben-call?zone=Europe/Berlin", 200).body
	times := func(body string) (out []string) {
		for _, x := range regexp.MustCompile(`#who"[^>]*>([^<]+)<`).FindAllStringSubmatch(body, -1) {
			out = append(out, x[1])
		}
		return out
	}
	// The buffer keeps a quarter of an hour around the dentist free, and
	// Christmas is closed.
	if got := strings.Join(times(body), " "); got != "09:00 11:00 11:30" {
		t.Fatal(got)
	}
	lacks(t, body, "Dentist", "Clinic", "usy")
	if got := strings.Join(times(g.get("/portal/meet/ben-call?zone=America/New_York", 200).body), " "); got != "03:00 05:00 05:30" {
		t.Fatal(got)
	}
	g.get("/portal/meet/nobody", 404)
	g.get("/portal/meet/ben-call?zone=../../x&from=99999-01-01&at=<script>", 200)

	stamp := regexp.MustCompile(`name="form" value="([^"]+)"`)
	const nine, eleven = "2026-12-22T08:00:00Z", "2026-12-22T10:00:00Z"
	open := func(g *guest, at string) string {
		t.Helper()
		key := stamp.FindStringSubmatch(g.get("/portal/meet/ben-call?zone=Europe/Berlin&at="+at, 200).body)
		if key == nil {
			t.Fatal("no form")
		}
		return key[1]
	}
	take := func(g *guest, key, at string, code int, more ...string) heard {
		t.Helper()
		form := twos([]string{"form", key, "at", at, "name", "Max Ohm", "address", "max@bolt.example", "note", "About the <b>lamp</b>", "zone", "America/New_York"})
		for i := 0; i < len(more); i += 2 {
			form.Set(more[i], more[i+1])
		}
		return g.want(g.do("POST", "/portal/meet/ben-call", form), "booking", code)
	}
	key := open(g, nine)
	take(g, key, nine, 422) // too quick
	c.later(time.Minute)
	take(g, key, nine, 422, "website", "x")
	take(g, key, nine, 422, "name", "See https://spam.example")
	take(g, key, nine, 422, "address", "a@b.example,c@d.example")
	take(g, key, "2026-12-22T09:00:00Z", 422)
	take(g, key, "2026-12-22T08:07:00Z", 422)
	take(g, key, "2026-12-25T08:00:00Z", 422)
	if c.a.state.size("meetings") != 1 {
		t.Fatal("booked")
	}
	x := take(g, key, nine, 303)
	holds(t, g.get(x.to, 200).body, "Almost done", "Tuesday 22 December 2026, 03:00")
	take(g, key, nine, 303) // sent twice
	// Nothing is in the calendar before the address answers.
	if c.a.state.size("meetings") != 1 {
		t.Fatal("booked without an answer")
	}
	links := func() (out map[string]string) {
		out = map[string]string{}
		for to, raw := range c.mails() {
			b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(raw)))
			if m := regexp.MustCompile(`http://localhost(/portal/meet/\S+)`).FindSubmatch(b); m != nil {
				out[to] = string(m[1])
				lacks(t, string(b), "lamp", "Max Ohm")
			}
		}
		return out
	}
	confirm := func(g *guest, link string, code int) string {
		t.Helper()
		holds(t, g.get(link, 200).body, "Confirm this time")
		at, key, _ := strings.Cut(link, "?key=")
		return g.want(g.do("POST", at, url.Values{"key": {key}}), "confirming", code).body
	}
	all := links()
	link := all["max@bolt.example"]
	if len(all) != 1 || link == "" {
		t.Fatal(all)
	}
	g.get(strings.Replace(link, "ben-call", "ben-two", 1), 404)
	g.get("/portal/meet/ben-call/confirm?key=x", 404)
	holds(t, confirm(g, link, 200), "this time is yours", "Tuesday 22 December 2026, 03:00")
	holds(t, g.get(link, 200).body, "This time is yours")
	if c.a.state.size("meetings") != 2 {
		t.Fatal("not booked once")
	}
	sent := c.mails()
	holds(t, unfolded(calendarIn(t, sent["max@bolt.example"])), "SUMMARY:A call with Max Ohm", "PARTSTAT=ACCEPTED")
	lacks(t, sent["max@bolt.example"], "lamp")
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 09:00 to 09:30 A call with Max Ohm", "2026-12-22 10:00 to 10:30 Dentist")
	h := c.guest("198.51.100.2")
	late := open(h, nine)
	c.later(time.Minute)
	holds(t, take(h, late, nine, 422, "address", "zoe@acme.example").body, "Somebody else has just taken this time")

	// Many at once: one gets it.
	c.mails()
	keys := make([]string, 4)
	people := make([]*guest, len(keys))
	for i := range keys {
		people[i] = c.guest(fmt.Sprintf("198.51.100.%d", 20+i))
		keys[i] = open(people[i], eleven)
	}
	c.later(time.Minute)
	var wait sync.WaitGroup
	codes := make([]int, len(keys))
	for i := range keys {
		wait.Add(1)
		go func() {
			defer wait.Done()
			codes[i] = people[i].do("POST", "/portal/meet/ben-call", twos([]string{"form", keys[i], "at", eleven, "name", "Guest", "address", fmt.Sprintf("guest%d@x.example", i)})).code
		}()
	}
	wait.Wait()
	all = links()
	if !slices.Equal(codes, []int{303, 303, 303, 303}) || len(all) != 4 || c.a.state.size("meetings") != 2 {
		t.Fatal(codes, all)
	}
	for i := range keys {
		wait.Add(1)
		go func() {
			defer wait.Done()
			at, key, _ := strings.Cut(all[fmt.Sprintf("guest%d@x.example", i)], "?key=")
			codes[i] = people[i].do("POST", at, url.Values{"key": {key}}).code
		}()
	}
	wait.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{200, 422, 422, 422}) || c.a.state.size("meetings") != 3 {
		t.Fatal(codes, c.a.state.size("meetings"))
	}
	// Once all together took a few in an hour, the page asks for some work.
	last := c.guest("198.51.100.77")
	key = open(last, "2026-12-29T08:00:00Z")
	c.later(time.Minute)
	busy := take(last, key, "2026-12-29T08:00:00Z", 422).body
	holds(t, busy, `value="`+key+`"`, "data-go", "Many people", `value="Max Ohm"`)
	take(last, key, "2026-12-29T08:00:00Z", 422, "work", "1")
	bits, n := parseID(regexp.MustCompile(`data-work="(\d+)"`).FindStringSubmatch(busy)[1]), 0
	for workDone(key, fmt.Sprint(n)) < bits {
		n++
	}
	take(last, key, "2026-12-29T08:00:00Z", 303, "work", fmt.Sprint(n))
	link = links()["max@bolt.example"]
	g.get(link, 200)
	c.later(2 * time.Hour)
	g.get(link, 404)
	for i, code := range []int{303, 429} {
		at := []string{"2026-12-29T09:00:00Z", "2026-12-29T10:00:00Z"}[i]
		key = open(last, at)
		c.later(time.Minute)
		take(last, key, at, code)
		c.later(2 * time.Hour)
	}

	// A page that is closed is not there.
	page := c.a.state.find("booking_pages", 1)
	c.d.send("ben", "PATCH", "/api/booking_pages/1", "application/json", strings.NewReader(fmt.Sprintf(`{"bkp_active":false,"bkp_version":%v}`, page["version"])), 200)
	g.get("/portal/meet/ben-call", 404)
}

// TestBookingChanges follows the link in the email after the time was taken.
func TestBookingChanges(t *testing.T) {
	c := newAgenda(t)
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"ben-call","bkp_name":"A call","bkp_length":30,"bkp_buffer":15,"bkp_notice":2,"bkp_ahead":10,"booking_hours":[{"bkh_day":"Tuesday","bkh_from":"09:00","bkh_to":"12:00"}]}`, 200)
	g := c.guest("198.51.100.1")
	stamp := regexp.MustCompile(`name="form" value="([^"]+)"`)
	const page, nine, eleven = "/portal/meet/ben-call", "2026-12-22T08:00:00Z", "2026-12-22T10:00:00Z"
	// book takes a time and returns the secret of its link.
	book := func(at, address string) string {
		t.Helper()
		key := stamp.FindStringSubmatch(g.get(page+"?zone=Europe/Berlin&at="+at, 200).body)[1]
		c.later(time.Minute)
		g.want(g.do("POST", page, twos([]string{"form", key, "at", at, "name", "Max Ohm", "address", address, "zone", "Europe/Berlin"})), "booking", 303)
		b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(c.mails()[address])))
		holds(t, string(b), "With the same link you can choose another time later, or cancel")
		secret := regexp.MustCompile(`confirm\?key=(\S+)`).FindSubmatch(b)
		return string(secret[1])
	}
	do := func(code int, pairs ...string) string {
		t.Helper()
		return g.want(g.do("POST", page+"/confirm", twos(pairs)), "changing", code).body
	}
	key := book(nine, "max@bolt.example")
	look := func(more string) string { t.Helper(); return g.get(page+"/confirm?key="+key+more, 200).body }
	// Nothing moves before the address answered.
	do(200, "key", key)
	c.mails()
	holds(t, look(""), "Tuesday 22 December 2026, 09:00 to 09:30", "Choose another time", "Cancel it")
	list := look("&do=move")
	holds(t, list, "Now: Tuesday 22 December 2026, 09:00", ">10:00<", ">09:30<", "do=move")
	lacks(t, list, ">09:00<")
	holds(t, look("&do=move&at="+eleven), "Move it to this time", "11:00 to 11:30")
	do(404, "key", "x", "do", "move", "at", eleven)
	do(422, "key", key, "do", "move", "at", "2026-12-22T10:07:00Z")
	c.do("ben", 200, `{"do":"plan","title":"Dentist","start":"2026-12-22T10:00","minutes":30}`)
	holds(t, do(422, "key", key, "do", "move", "at", "2026-12-22T09:00:00Z"), "Somebody else has just taken", "Now: Tuesday")
	holds(t, do(200, "key", key, "do", "move", "at", eleven), "another time now", "11:00 to 11:30")
	do(200, "key", key, "do", "move", "at", eleven) // sent twice
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 10:00 to 10:30 Dentist", "2026-12-22 11:00 to 11:30 A call with Max Ohm")
	sent := unfolded(calendarIn(t, c.mails()["max@bolt.example"]))
	holds(t, sent, "PARTSTAT=ACCEPTED", "DTSTART:20261222T100000Z")
	told := func(want string) {
		t.Helper()
		for _, x := range c.a.state.all("emails") {
			if strings.Contains(fmt.Sprint(x), want) && strings.Contains(fmt.Sprint(x), "max@bolt.example") {
				return
			}
		}
		t.Fatal("ben does not hear: ", want)
	}
	told("I moved this meeting from Tuesday 22 December 2026, 09:00 to 09:30")

	// Ben invites somebody else too. The guest stays the same, and canceling
	// only keeps the guest away.
	id := c.a.state.size("meetings") - 1
	c.do("ben", 200, fmt.Sprintf(`{"do":"change","id":%d,"title":"Secret plan","people":[{"address":"max@bolt.example","name":"Max Ohm"},{"address":"lee@bolt.example","name":"Lee"},{"user":4}]}`, id))
	body := look("")
	holds(t, body, "A call", "11:00 to 11:30", "Cancel it")
	lacks(t, body, "Secret")
	holds(t, do(200, "key", key, "do", "cancel", "note", "I am ill"), "is canceled", "Choose a new time")
	told("I am ill")
	if c.a.state.find("meetings", id)["mee_canceled"] == true {
		t.Fatal("canceled for everybody")
	}
	for _, x := range c.a.planner().load(&c.a.state, id).people {
		if (x["answer"] == answerNo) != (x["address"] == "max@bolt.example") {
			t.Error("who comes and who does not:", x)
		}
	}
	holds(t, look(""), "does not take place")
	holds(t, do(422, "key", key, "do", "move", "at", nine), "cannot move here")

	// Alone with Ben, the meeting is off and the time is free again.
	key = book(nine, "zoe@acme.example")
	do(200, "key", key)
	do(200, "key", key, "do", "cancel")
	do(200, "key", key, "do", "cancel")
	holds(t, g.get(page+"?zone=Europe/Berlin", 200).body, ">09:00<")

	// With the page closed, the guest can still cancel. Afterwards it has been.
	key = book(nine, "ann@acme.example")
	do(200, "key", key)
	x := c.a.state.find("booking_pages", 1)
	c.d.send("ben", "PATCH", "/api/booking_pages/1", "application/json", strings.NewReader(fmt.Sprintf(`{"bkp_active":false,"bkp_version":%v}`, x["version"])), 200)
	body = look("")
	holds(t, body, "Cancel it")
	lacks(t, body, "Choose another time")
	c.later(30 * 24 * time.Hour)
	holds(t, look(""), "This meeting has been")
	do(200, "key", key, "do", "cancel")
}

// TestOutsideCalendar shows a calendar from another server.
func TestOutsideCalendar(t *testing.T) {
	c := newAgenda(t)
	// The test reads by itself, when it wants to.
	c.a.outsideRead.close()
	text, status, asked, tagged := "", 200, 0, 0
	event := func(lines ...string) string {
		return "BEGIN:VEVENT\r\n" + strings.Join(lines, "\r\n") + "\r\nEND:VEVENT\r\n"
	}
	wrap := func(events ...string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nX-WR-TIMEZONE:Europe/Berlin\r\n" + strings.Join(events, "") + "END:VCALENDAR\r\n"
	}
	var mu sync.Mutex // several calendars are read at once
	there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked++
		switch r.URL.Path {
		case "/moved.ics":
			http.Redirect(w, r, "/secret.ics", 302)
			return
		case "/inside.ics":
			http.Redirect(w, r, "https://10.0.0.1/x.ics", 302)
			return
		case "/round.ics":
			http.Redirect(w, r, "/round.ics", 302)
			return
		case "/page":
			io.WriteString(w, "<html>Sign in</html>")
			return
		}
		tag := `"` + tokenHash(text)[:8] + `"`
		if r.Header.Get("If-None-Match") == tag {
			tagged++
			w.WriteHeader(304)
			return
		}
		w.Header().Set("ETag", tag)
		w.WriteHeader(status)
		io.WriteString(w, text)
	}))
	defer there.Close()
	at, _ := url.Parse(there.URL)
	add := func(who string, code int, address string) string {
		t.Helper()
		return c.d.post(who, "/api/calendar/outside", fmt.Sprintf(`{"do":"add","name":"Private","address":%q}`, address), code)
	}
	read := func() {
		t.Helper()
		c.later(2 * time.Hour)
		if e := c.a.readOutsideCalendars(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	holds(t, add("ben", 422, there.URL+"/secret.ics"), "whole address")
	for _, address := range []string{"https://127.0.0.1/x.ics", "https://[::1]/x.ics", "https://192.168.1.4/x.ics", "https://printer.local/x.ics", "https://169.254.169.254/latest", "webcal://localhost/x.ics"} {
		holds(t, add("ben", 422, address), "inside the network")
	}
	add("ben", 422, "file:///etc/passwd")
	add("gus", 403, "https://calendar.example.com/x.ics")
	c.a.opt.InsideServices = []string{at.Host}

	text = wrap(
		event("UID:one@x", "DTSTART;TZID=W. Europe Standard Time:20261222T140000", "DTEND;TZID=W. Europe Standard Time:20261222T150000", "SUMMARY:Pick up Mia\\, school", "LOCATION:Main street"),
		event("UID:two@x", "DTSTART;VALUE=DATE:20261223", "SUMMARY:Birthday", "TRANSP:TRANSPARENT"),
		event("UID:run@x", "DTSTART;TZID=Europe/Berlin:20261201T080000", "DURATION:PT45M", "SUMMARY:Run", "RRULE:FREQ=WEEKLY;WKST=MO;BYDAY=TU,TH;UNTIL=20270128T225959Z", "EXDATE;TZID=Europe/Berlin:20261224T080000"),
		event("UID:run@x", "RECURRENCE-ID;TZID=Europe/Berlin:20261229T080000", "DTSTART;TZID=Europe/Berlin:20261229T170000", "DURATION:PT45M", "SUMMARY:Run late"),
		event("UID:off@x", "DTSTART:20261222T160000Z", "DTEND:20261222T170000Z", "SUMMARY:Called off", "STATUS:CANCELLED"),
		event("UID:old@x", "DTSTART:20200101T160000Z", "DTEND:20200101T170000Z", "SUMMARY:Long ago"))
	add("ben", 200, there.URL+"/secret.ics")
	holds(t, add("ben", 422, there.URL+"/secret.ics"), "already")
	holds(t, c.d.get("ben", "/api/calendar/outside", 200), `"reading":true`, "Private")
	raw := fmt.Sprint(c.a.state.all("calendars_elsewhere"))
	lacks(t, raw, "secret.ics", at.Host)
	read()
	holds(t, c.d.get("ben", "/api/calendar/outside", 200), `"reading":false`, `"problem":""`)
	lacks(t, c.d.get("ben", "/api/calendar/outside", 200), "secret.ics")
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 08:00 to 08:45 Run", "2026-12-22 14:00 to 15:00 Pick up Mia, school")
	c.sees("ben", "view=day&date=2026-12-24")
	c.sees("ben", "view=day&date=2026-12-29", "2026-12-29 17:00 to 17:45 Run late")
	c.sees("ben", "view=day&date=2027-01-28", "2027-01-28 08:00 to 08:45 Run")
	c.sees("ben", "view=day&date=2027-02-02")
	holds(t, c.d.get("ben", "/api/calendar?view=day&date=2026-12-23", 200), "Birthday")
	// Others see that the time is taken, also an administrator.
	for _, who := range []string{"dan", "boss"} {
		body := c.d.get(who, "/api/calendar?view=day&date=2026-12-22&people=2", 200)
		holds(t, body, `"title":"Busy"`)
		lacks(t, body, "Mia", "Main street", "Private")
	}
	lacks(t, c.d.get("cleo", "/api/calendar/outside", 200), "Private")
	free := c.d.get("dan", "/api/calendar/free?people=2&minutes=60&from=2026-12-22&days=1", 200)
	lacks(t, free, "2026-12-22T13:00:00Z", "2026-12-22T07:00:00Z")

	// Nothing is written while nothing changes, and only the change after that.
	before, n := c.a.state.Revision, tagged
	read()
	if c.a.state.Revision != before || tagged != n+1 {
		t.Fatal("wrote again", tagged)
	}
	rows := c.a.state.size("events_elsewhere")
	text = strings.Replace(text, "20261222T140000", "20261222T143000", 1)
	read()
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 08:00 to 08:45 Run", "2026-12-22 14:30 to 15:00 Pick up Mia, school")
	if c.a.state.size("events_elsewhere") != rows {
		t.Fatal("not the same events")
	}
	// A problem is told, and what was known stays.
	status, text = 404, "gone"
	read()
	holds(t, c.d.get("ben", "/api/calendar/outside", 200), "Copy it again")
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 08:00 to 08:45 Run", "2026-12-22 14:30 to 15:00 Pick up Mia, school")
	status, text = 200, wrap()
	read()
	holds(t, c.d.get("ben", "/api/calendar/outside", 200), `"problem":""`)
	if c.a.state.size("events_elsewhere") != 0 {
		t.Fatal("old events stay")
	}

	// A meeting of our own that comes back from there shows once.
	c.do("ben", 200, `{"do":"plan","title":"Ours","start":"2026-12-22T10:00","minutes":30}`)
	uid := argString(c.a.state.all("meetings")[c.a.state.size("meetings")-1], "uid")
	text = wrap(event("UID:"+uid, "DTSTART:20261222T090000Z", "DTEND:20261222T093000Z", "SUMMARY:Ours"))
	read()
	c.sees("ben", "view=day&date=2026-12-22", "2026-12-22 10:00 to 10:30 Ours")

	add("ben", 200, there.URL+"/moved.ics")
	add("ben", 200, there.URL+"/inside.ics")
	add("ben", 200, there.URL+"/round.ics")
	add("ben", 200, there.URL+"/page")
	holds(t, add("ben", 422, there.URL+"/six.ics"), "up to 5")
	read()
	body := c.d.get("ben", "/api/calendar/outside", 200)
	holds(t, body, "inside the network", "does not answer", "There is no calendar at this address")
	c.d.post("dan", "/api/calendar/outside", `{"do":"remove","id":1}`, 404)
	for i := range 5 {
		c.d.post("ben", "/api/calendar/outside", fmt.Sprintf(`{"do":"remove","id":%d}`, i+1), 200)
	}
	if c.a.state.size("events_elsewhere")+c.a.state.size("calendars_elsewhere") != 0 {
		t.Fatal("something stays")
	}
}

func TestPlainRule(t *testing.T) {
	zone, _ := time.LoadLocation("Europe/Berlin")
	start := time.Date(2026, 12, 8, 9, 0, 0, 0, zone) // the second Tuesday
	for rule, want := range map[string]string{
		"FREQ=DAILY;INTERVAL=1":               "FREQ=DAILY",
		"FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR":     "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
		"FREQ=MONTHLY;BYDAY=TU;BYSETPOS=2":    "FREQ=MONTHLY;BYDAY=2TU",
		"FREQ=MONTHLY;BYDAY=+2TU":             "FREQ=MONTHLY;BYDAY=2TU",
		"FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=8": "FREQ=YEARLY",
		"FREQ=WEEKLY;UNTIL=20261222T070000Z":  "FREQ=WEEKLY;UNTIL=20261221",
		"FREQ=WEEKLY;UNTIL=20261222T080000Z":  "FREQ=WEEKLY;UNTIL=20261222",
		"FREQ=HOURLY":                         "",
		"FREQ=MONTHLY;BYDAY=MO,TU;BYSETPOS=1": "",
		"FREQ=YEARLY;BYMONTH=6;BYDAY=1MO":     "",
		"FREQ=WEEKLY;COUNT=100000;BYDAY=TU":   "FREQ=WEEKLY;BYDAY=TU",
	} {
		if got := plainRule(rule, start); got != want {
			t.Errorf("%s: %q", rule, got)
		}
	}
}

func TestCalendarTools(t *testing.T) {
	c := newAgenda(t)
	call := func(who, name string, in string, want string) string {
		t.Helper()
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, name, in)
		s, _ := c.d.send(who, "POST", "/mcp", "application/json", strings.NewReader(body), 200)
		if !strings.Contains(s, want) {
			t.Fatalf("%s %s: %s", name, in, s)
		}
		return s
	}
	list := func(who string) string {
		s, _ := c.d.send(who, "POST", "/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), 200)
		return s
	}
	holds(t, list("ben"), `"plan_meeting"`, `"find_free_time"`, `"move_meeting"`, `"calendar"`)
	lacks(t, list("gus"), `"plan_meeting"`, `"find_free_time"`)
	call("ben", "find_free_time", `{"people":[2,3],"minutes":60,"from":"2026-12-22","days":1}`, "2026-12-22T08:00:00Z")
	call("ben", "plan_meeting", `{"title":"By an agent","start":"2026-12-22T09:00","minutes":60,"private":true,"people":[{"user":4}]}`, "Planned")
	call("dan", "calendar", `{"view":"day","date":"2026-12-22"}`, "By an agent")
	lacks(t, call("cleo", "calendar", `{"view":"day","date":"2026-12-22","people":[2]}`, "Busy"), "By an agent")
	call("cleo", "get_meeting", `{"id":1}`, "rror")
	call("dan", "move_meeting", `{"id":1,"start":"2026-12-22T11:00"}`, "rganizer")
	call("ben", "move_meeting", `{"id":1,"start":"2026-12-22T11:00"}`, "Moved")
	call("dan", "answer_meeting", `{"id":1,"answer":"Yes"}`, "You come")
	call("ben", "get_meeting", `{"id":1}`, "2 coming")
	call("ben", "cancel_meeting", `{"id":1}`, "Canceled")
	call("gus", "plan_meeting", `{"title":"x","start":"2026-12-22T09:00","minutes":60}`, "rror")
	call("ben", "calendar", `{"people":["x",{}],"view":3}`, "")
}

func TestCalendarIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Away":"leave"`, `"Away":"tickets"`, "days away"},
		{`"Title":"mee_name"`, `"Title":"mee_whole"`, "invalid field"},
		{`"Hours":"sta_tms_fk"`, `"Hours":"sta_name"`, "invalid field"},
		{`"Email":"eml_calendar"`, `"Email":"eml_subject"`, "optional personal text"},
		{`"Remind":15`, `"Remind":-1`, "a day before"},
		{`"Resource":"feeds","Person":"fed_usr_fk"`, `"Resource":"feeds","Person":"fed_at"`, "invalid field"},
		{`"Length":"bkp_length"`, `"Length":"bkp_name"`, "invalid field"},
		{`"mep_mee_fk","Position"`, `"mep_usr_fk","Position"`, ""},
	} {
		a, e := Open(Options{Dir: calendarApp(t, x[0], x[1]), CheckOnly: true})
		if e == nil {
			a.Close()
			t.Errorf("%s is accepted", x[1])
		} else if !strings.Contains(e.Error(), x[2]) {
			t.Errorf("%s: %v", x[1], e)
		}
	}
}

// TestManyMeetings fills a database with BK_MANY meetings of 400 people over
// four years, and logs how long the calendar takes.
func TestManyMeetings(t *testing.T) {
	if os.Getenv("BK_CALENDAR_TEST_DATABASE") == "" {
		t.Skip("set BK_CALENDAR_TEST_DATABASE to an empty database")
	}
	most := 21000
	if n := parseID(os.Getenv("BK_MANY")); n > 0 {
		most = n
	}
	c := newAgenda(t)
	ns := c.a.db.schema
	run := func(text string, args ...any) {
		t.Helper()
		if _, e := c.a.db.Exec(text, args...); e != nil {
			t.Fatal(e)
		}
	}
	run("INSERT INTO " + ns + `user_usr(usr_id,usr_version,usr_name) SELECT n,1,'Person '||n FROM generate_series(6,400) n`)
	// Every fiftieth is a series that goes on, and every third is about a shop.
	run("INSERT INTO "+ns+`meeting_mee(mee_id,mee_version,mee_name,mee_start,mee_end,mee_zone,mee_whole,mee_usr_fk,mee_private,mee_free,mee_repeat,mee_last,mee_uid,mee_sequence,mee_canceled,mee_about)
		SELECT n,1,'Meeting '||n,to_char(t,'YYYY-MM-DD"T"HH24:MI:SS"Z"'),to_char(t+interval '30 minutes','YYYY-MM-DD"T"HH24:MI:SS"Z"'),'Europe/Berlin',false,n%400+1,n%7=0,false,CASE WHEN n%50=0 THEN 'FREQ=WEEKLY;COUNT=20' END,CASE WHEN n%50=0 THEN to_char(t+interval '134 days','YYYY-MM-DD"T"HH24:MI:SS"Z"') END,md5(n::text),0,false,CASE WHEN n%3=0 THEN 'shops/1' END
		FROM (SELECT n,timestamp '2025-01-06 07:00'+(n*7919%1040)*interval '1 day'+(n*31%20)*interval '30 minutes' t FROM generate_series(1,$1::int) n) x`, most)
	run("INSERT INTO "+ns+`meeting_person_mep(mep_id,mep_version,mep_mee_fk,mep_position,mep_usr_fk,mep_answer) SELECT 2*n+k,1,n,k+1,(n*13+k*17)%400+1,'Open' FROM generate_series(1,$1::int) n,generate_series(0,1) k WHERE (n*13+k*17)%400<>n%400`, most)
	run("ANALYZE")
	c.a.Close()
	whole := map[string]bool{}
	c.o.WholeReads = func(route, who string) { whole[route] = true }
	began := time.Now()
	c.start(false)
	c.d.a = c.a
	t.Logf("%d meetings, opened in %v", most, time.Since(began).Round(time.Millisecond))
	if c.a.state.far("meetings") == nil && most > 20000 {
		t.Fatal("the meetings are in memory")
	}
	measure := func(what string, work func()) {
		t.Helper()
		work()
		clear(whole)
		var spent []time.Duration
		for range 7 {
			began := time.Now()
			work()
			spent = append(spent, time.Since(began))
		}
		slices.Sort(spent)
		t.Logf("%-34s %v", what, spent[3].Round(100*time.Microsecond))
		if spent[3] > 5*time.Second || whole["meetings"] || whole["meeting_people"] || whole["meeting_changes"] {
			t.Errorf("%s: %v, read whole %v", what, spent[3], whole)
		}
	}
	get := func(who, path string) func() { return func() { c.d.get(who, path, 200) } }
	measure("a week", get("ben", "/api/calendar?date=2026-12-21"))
	measure("a month of eight people", get("ben", "/api/calendar?view=month&date=2026-12-21&people=2,3,4,5,6,7,8,9"))
	measure("a free time for eight people", get("ben", "/api/calendar/free?people=2,3,4,5,6,7,8,9&minutes=60&days=14"))
	measure("the inbox", get("ben", "/api/inbox"))
	measure("the list with rights", get("cleo", "/api/meetings?limit=50"))
	v := func() *view { return &view{a: c.a.as(c.o.Identities[1]), args: url.Values{}} }
	measure("today", func() {
		if _, e := v().agenda(""); e != nil {
			t.Fatal(e)
		}
	})
	measure("the meetings about a customer", func() {
		if x, e := v().meetingsOf("shops", 1); e != nil || len(x["past"].([]Row)) == 0 {
			t.Fatal(x, e)
		}
	})
	n := 0
	measure("planning one", func() {
		n++
		c.do("ben", 200, fmt.Sprintf(`{"do":"plan","title":"New","start":"2027-03-%02dT10:00","minutes":30,"people":[3,"max@bolt.example"]}`, n))
	})
	c.sees("ben", "view=day&date=2027-03-01", c.seen("ben", "view=day&date=2027-03-01")...)
	if !strings.Contains(strings.Join(c.seen("ben", "view=day&date=2027-03-01"), ","), "New") {
		t.Fatal("a new meeting is missing")
	}
	// A meeting that is about to be saved counts in the same transaction.
	release, e := c.a.acquire(false)
	if e != nil {
		t.Fatal(e)
	}
	defer release()
	s := c.a.state.clone()
	c.a.actor = Identity{User: 2, Role: "admin"}
	id, e := c.a.planner().plan(&s, Row{"title": "Draft", "start": "2027-04-01T10:00", "minutes": 30.0})
	if e != nil {
		t.Fatal(e)
	}
	list, e := c.a.planner().between(&s, time.Date(2027, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 4, 2, 0, 0, 0, 0, time.UTC), []int{2})
	if e != nil || !slices.ContainsFunc(list, func(m *meeting) bool { return m.id == id }) {
		t.Fatal(e, len(list))
	}
}

// A form starts at a free time with the people it is likely about, and works
// without a script.
func TestNewMeeting(t *testing.T) {
	c := newAgenda(t)
	page := func(query string) string { return c.d.get("ben", "/app/meetings"+query, 200) }
	holds(t, page(""), "2026-12-21 10:00 to 2026-12-21 10:30")
	c.do("ben", 200, `{"do":"plan","title":"Call","start":"2026-12-21T10:15","minutes":60}`)
	holds(t, page(""), "2026-12-21 11:30 to")
	holds(t, page("?date=2026-12-23&about=shops/1"), "2026-12-23 09:00 to", "about Acme", "[")
	lacks(t, page("?date=2026-12-23&about=shops/1"), " on]")
	holds(t, page("?about=persons/1"), " on]")
	for _, odd := range []string{"shops/999", "offers/1", "x", "../1", "shops/-1", "%3Cscript%3E"} {
		lacks(t, page("?about="+odd), "about ", "[", "<script")
	}
	for _, day := range []string{"2020-01-01", "9999-12-31", "0000-00-00", "tomorrow"} {
		holds(t, page("?date="+day), "2026-12-21 11:30 to")
	}

	for want, form := range map[string]url.Values{
		"":                           {"every": {""}, "weekday": {"MO"}},
		"FREQ=DAILY;INTERVAL=3":      {"every": {"DAILY"}, "interval": {"3"}, "weekday": {"MO"}},
		"FREQ=WEEKLY;BYDAY=MO,WE":    {"every": {"WEEKLY"}, "interval": {"1"}, "weekday": {"MO", "WE"}, "monthly": {"BYDAY=2TU"}},
		"FREQ=MONTHLY;BYDAY=2TU":     {"every": {"MONTHLY"}, "monthly": {"BYDAY=2TU"}},
		"FREQ=YEARLY;UNTIL=20300105": {"every": {"YEARLY"}, "ends": {"2030-01-05"}, "times": {"4"}},
		"FREQ=WEEKLY;COUNT=4":        {"every": {"WEEKLY"}, "times": {"4"}},
	} {
		if got := formRule(form); got != want {
			t.Fatal(got, want)
		}
	}
	in, e := calendarForm(url.Values{"do": {"plan"}, "title": {"Demo"}, "date": {"2027-01-05"}, "from": {"10:00"}, "until": {"11:00"}, "every": {"WEEKLY"}, "times": {"3"}, "people": {"1", "x"}, "contacts": {"1"}, "addresses": {"", "Max Ohm <max@bolt.example>"}})
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(in)
	id := num(c.do("ben", 200, string(b))["id"])
	c.sees("ben", "view=month&date=2027-01-05", "2027-01-05 10:00 to 11:00 Demo", "2027-01-12 10:00 to 11:00 Demo", "2027-01-19 10:00 to 11:00 Demo")
	holds(t, c.d.get("ben", fmt.Sprintf("/api/calendar/meeting?id=%d", id), 200), "max@bolt.example", `"every":"WEEKLY"`, `"times":3`)
	if _, e := calendarForm(url.Values{"do": {"plan"}, "id": {"1 or 1"}}); e == nil {
		t.Fatal("a number")
	}
	if _, e := calendarForm(url.Values{"date": {"2027-01-05"}, "addresses": {"a@b.example\r\nBcc: x@y.example"}}); e == nil {
		t.Fatal("two lines")
	}
}
