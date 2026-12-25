package binnenkern

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// exchange stands in for the server that passes sound on.
type exchange struct {
	mu    sync.Mutex
	seats map[string]string
}

func (x *exchange) Enter(_ context.Context, room, seat, _ string, _ func()) (string, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.seats[seat] = room
	return "answer", nil
}
func (x *exchange) Leave(_, seat string) { x.mu.Lock(); delete(x.seats, seat); x.mu.Unlock() }
func (x *exchange) Share(_, _ string)    {}
func (x *exchange) Seats(_, _ string) ([]CallSeat, map[string]CallPlace) {
	return nil, map[string]CallPlace{}
}
func (x *exchange) Close() error { return nil }

// TestGuestsInCalls lets people from outside into the call of a meeting.
func TestGuestsInCalls(t *testing.T) {
	alone := guestsAlone
	wait := guestsWait
	t.Cleanup(func() { guestsAlone, guestsWait = alone, wait })
	field := func(name, kind, more string) string {
		return fmt.Sprintf(`{"name":%q,"label":%q,"type":%q,"description":"A field."%s}`, name, label(name[4:]), kind, more)
	}
	calls := `{"route":"calls","table":"call_cal","fields":[` + strings.Join([]string{field("cal_id", "integer", ""), field("cal_version", "integer", ""), field("cal_about", "string", `,"any":true`), field("cal_usr_fk", "integer", ""), field("cal_at", "string", ""), field("cal_ended", "string", `,"optional":true`), field("cal_people", "string", `,"optional":true`), field("cal_going", "boolean", ""), field("cal_waiting", "string", `,"optional":true`)}, ",") + `]}`
	board := &exchange{seats: map[string]string{}}
	c := newAgendaWith(t, board, `{"route":"offers"`, calls+`,{"route":"offers"`,
		field("mee_free", "boolean", `,"default":false`), field("mee_free", "boolean", `,"default":false`)+","+field("mee_online", "boolean", `,"default":false`),
		field("bkp_active", "boolean", `,"default":true`), field("bkp_active", "boolean", `,"default":true`)+","+field("bkp_online", "boolean", `,"default":false`),
		`"Canceled":"mee_canceled"}`, `"Canceled":"mee_canceled","Online":"mee_online"}`, `"Active":"bkp_active"`, `"Active":"bkp_active","Online":"bkp_online"`,
		`"Calendar":{"Meetings"`, `"Calls":{"Resource":"calls","About":"cal_about","By":"cal_usr_fk","At":"cal_at","Ended":"cal_ended","People":"cal_people","Going":"cal_going","Waiting":"cal_waiting","On":["meetings"]},"Calendar":{"Meetings"`)
	link := regexp.MustCompile(`http://localhost(/portal/call/[0-9]+-[0-9]+-[0-9a-f]{40})`)
	// mailed is the link in the email to an address, which its calendar has too.
	mailed := func(address string) string {
		t.Helper()
		raw := c.mails()[address]
		b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(raw)))
		found := link.FindStringSubmatch(string(b))
		if found == nil {
			t.Fatal("no link in ", string(b))
		}
		holds(t, unfolded(calendarIn(t, raw)), "\r\nURL:"+found[0]+"\r\n", "\r\nLOCATION:"+found[0], "Join the call: "+found[0])
		return found[1]
	}
	call := func(path, who string, want int, body string) Row {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost"+path, strings.NewReader(strings.ReplaceAll(body, "'", `"`)))
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		c.a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", who, body, w.Code, w.Body)
		}
		out := Row{"text": w.Body.String()}
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	// hears gives the first state that a browser gets.
	hears := func(path, who, seat string) string {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer stop()
		r := httptest.NewRequestWithContext(ctx, "GET", "http://localhost"+path+"&seat="+seat, nil)
		if who != "" {
			r.Header.Set("Authorization", "Bearer "+who)
		}
		w := httptest.NewRecorder()
		c.a.Handler().ServeHTTP(w, r)
		return fmt.Sprint(w.Code, w.Body)
	}

	// Without the tick, a guest gets no link.
	plain := c.do("ben", 200, `{'do':'plan','title':'Visit','start':'2026-12-22T14:00','minutes':30,'people':[{'address':'max@bolt.example','name':'Max Ohm'}]}`)
	lacks(t, c.mails()["max@bolt.example"], "/portal/call/")
	id := num(plain["id"])
	c.do("ben", 200, fmt.Sprintf(`{'do':'change','id':%d,'online':true}`, id))
	max := mailed("max@bolt.example")
	here, line := "/api/call?about="+url.QueryEscape(joinRecord("meetings", id)), max+"/line?about=guest"
	g := c.guest("198.51.100.1")

	// A day before, the page says when. Nobody comes in.
	early := g.get(max, 200)
	holds(t, early.body, "Visit", "Ben", "opens at 13:45", "14:00 to 14:30")
	lacks(t, early.body, "data-call-do")
	if early.h.Get("Refresh") == "" {
		t.Error("the page does not look again")
	}
	call(line, "", 404, `{'do':'ways'}`)
	// Another guest, meeting or letter in the link leads nowhere.
	for _, bad := range []string{max[:len(max)-1] + "x", strings.Replace(max, "/call/", "/call/1", 1), "/portal/call/1-1", "/portal/call/", max + "/more"} {
		g.get(bad, 404)
	}
	call(strings.Replace(line, "-", "-9", 1), "", 404, `{'do':'ways'}`)

	c.later(time.Date(2026, 12, 22, 12, 50, 0, 0, time.UTC).Sub(c.now))
	page := g.get(max, 200).body
	holds(t, page, `data-call-line="`+max+`/line"`, `value="Max Ohm"`, "readonly", "Nobody from")
	// The guest waits until somebody from here is there.
	if call(line, "", 200, `{'do':'ways'}`)["wait"] != true || call(line, "", 200, `{'do':'enter','offer':'x'}`)["wait"] != true || len(board.seats) != 0 {
		t.Fatal("a guest is in alone")
	}
	// Those in the meeting see who waits, until the guest gives up.
	waits := func(want string) {
		t.Helper()
		got := ""
		for range 200 {
			c.a.nowWith(func() {
				got = ""
				for _, x := range c.a.as(Identity{User: 2, Role: "helper"}).callsNow() {
					got += fmt.Sprint(x["waiting"], x["going"], len(x["people"].([]Row)))
				}
			})
			if got == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("waiting: %s, not %s", got, want)
	}
	waits("[Max Ohm] false 0")
	call(line, "", 200, `{'do':'ways','name':'Boss'}`)
	c.a.nowWith(func() {
		if x := c.a.as(Identity{User: 4, Role: "helper"}).callsNow(); len(x) > 0 {
			t.Error("tells somebody who is not in the meeting", x)
		}
	})
	c.a.calling.mu.Lock()
	guestsWait = 50 * time.Millisecond
	c.a.calling.mu.Unlock()
	call(line, "", 200, `{'do':'ways'}`)
	waits("")
	guestsWait = wait
	call(line, "", 200, `{'do':'ways'}`)
	waits("[Max Ohm] false 0")
	ben, _ := call(here, "ben", 200, `{'do':'enter','offer':'x'}`)["seat"].(string)
	waits("[Max Ohm] true 1")
	if call(line, "", 200, `{'do':'ways'}`)["wait"] != nil {
		t.Fatal("still waits")
	}
	in, _ := call(line, "", 200, `{'do':'enter','offer':'x','name':'Somebody else','mic':true}`)["seat"].(string)
	if in == "" || ben == "" {
		t.Fatal("not in")
	}
	waits("[] true 1")
	holds(t, hears(here, "ben", ben), `"guest":true`, `"name":"Max Ohm"`, `"name":"Ben"`, `"id":2`, `"alone":false`)
	seen := hears(line, "", in)
	holds(t, seen, `"name":"Ben"`, `"guest":false`)
	lacks(t, seen, `"id":2`)
	// The list of those in the call has only people from here.
	for _, x := range c.a.state.all("calls") {
		if x["going"] == true && x["people"] != "2" {
			t.Error(x)
		}
	}

	// Guests act for themselves alone, on two devices at most.
	call(line, "", 404, fmt.Sprintf(`{'do':'say','seat':%q,'mic':true}`, ben))
	call(line, "", 403, fmt.Sprintf(`{'do':'out','seat':%q}`, ben))
	call(line, "", 403, fmt.Sprintf(`{'do':'enter','offer':'x','seat':%q}`, ben))
	call(line, "", 200, fmt.Sprintf(`{'do':'leave','seat':%q}`, ben))
	holds(t, hears(line, "", ben), "204")
	call(line, "", 200, `{'do':'enter','offer':'x'}`)
	holds(t, call(line, "", 422, `{'do':'enter','offer':'x'}`)["text"].(string), "2 devices")
	if len(board.seats) != 3 {
		t.Fatal(board.seats)
	}
	// A link is no sign-in for anything else.
	call(here, "", 403, `{'do':'ways'}`)

	// Somebody from here takes the guest out, on both devices, until it is over.
	call(here, "ben", 404, fmt.Sprintf(`{'do':'out','seat':%q}`, ben))
	call(here, "ben", 200, fmt.Sprintf(`{'do':'out','seat':%q}`, in))
	if len(board.seats) != 1 {
		t.Fatal(board.seats)
	}
	holds(t, call(line, "", 403, `{'do':'enter','offer':'x'}`)["text"].(string), "over for you")
	call(here, "ben", 200, fmt.Sprintf(`{'do':'leave','seat':%q}`, ben))

	// Guests who are left alone go after a while, and stay when somebody is back.
	guestsAlone = 300 * time.Millisecond
	ben, _ = call(here, "ben", 200, `{'do':'enter','offer':'x'}`)["seat"].(string)
	in, _ = call(line, "", 200, `{'do':'enter','offer':'x'}`)["seat"].(string)
	call(here, "ben", 200, fmt.Sprintf(`{'do':'leave','seat':%q}`, ben))
	holds(t, hears(line, "", in), `"alone":true`)
	ben, _ = call(here, "ben", 200, `{'do':'enter','offer':'x'}`)["seat"].(string)
	time.Sleep(500 * time.Millisecond)
	holds(t, hears(line, "", in), `"alone":false`)
	call(here, "ben", 200, fmt.Sprintf(`{'do':'leave','seat':%q}`, ben))
	for range 200 {
		board.mu.Lock()
		n := len(board.seats)
		board.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(board.seats) != 0 {
		t.Fatal("guests stay alone")
	}

	// A guest who is taken off the meeting, or a meeting that is canceled, has
	// no call any more. Afterwards the page says that it has been.
	c.do("ben", 200, fmt.Sprintf(`{'do':'change','id':%d,'people':[{'address':'zoe@acme.example'}]}`, id))
	sent := c.mails()
	lacks(t, sent["max@bolt.example"], "/portal/call/")
	b, _ := io.ReadAll(quotedprintable.NewReader(strings.NewReader(sent["zoe@acme.example"])))
	zoe := link.FindStringSubmatch(string(b))[1]
	holds(t, g.get(max, 404).body, "does not work any more")
	call(line, "", 404, `{'do':'ways'}`)
	// Without a name in the meeting, the guest writes one.
	lacks(t, g.get(zoe, 200).body, "readonly")
	ben, _ = call(here, "ben", 200, `{'do':'enter','offer':'x'}`)["seat"].(string)
	call(zoe+"/line", "", 422, `{'do':'enter','offer':'x','name':'  '}`)
	in, _ = call(zoe+"/line", "", 200, `{'do':'enter','offer':'x','name':'Zoe'}`)["seat"].(string)
	holds(t, hears(here, "ben", ben), `"name":"Zoe"`)
	// It takes longer than planned, and nobody is cut off.
	c.later(3 * time.Hour)
	call(zoe+"/line", "", 200, `{'do':'ways'}`)
	call(here, "ben", 200, fmt.Sprintf(`{'do':'leave','seat':%q}`, ben))
	call(zoe+"/line", "", 404, `{'do':'ways'}`)
	holds(t, g.get(zoe, 200).body, "This meeting has been")
	c.do("ben", 200, fmt.Sprintf(`{'do':'cancel','id':%d}`, id))
	g.get(zoe, 404)
	lacks(t, c.mails()["zoe@acme.example"], "/portal/call/")

	// A booking page can take calls.
	c.d.post("ben", "/api/booking_pages", `{"bkp_usr_fk":2,"bkp_word":"ben-call","bkp_name":"A call","bkp_length":30,"bkp_ahead":10,"bkp_online":true,"booking_hours":[{"bkh_day":"Tuesday","bkh_from":"09:00","bkh_to":"12:00"}]}`, 200)
	const at = "2026-12-29T08:00:00Z"
	body := g.get("/portal/meet/ben-call?zone=Europe/Berlin&at="+at, 200).body
	holds(t, body, "Video call")
	key := regexp.MustCompile(`name="form" value="([^"]+)"`).FindStringSubmatch(body)[1]
	c.later(time.Minute)
	g.want(g.do("POST", "/portal/meet/ben-call", twos([]string{"form", key, "at", at, "name", "Ann Lee", "address", "ann@acme.example", "zone", "Europe/Berlin"})), "booking", 303)
	b, _ = io.ReadAll(quotedprintable.NewReader(strings.NewReader(c.mails()["ann@acme.example"])))
	secret := string(regexp.MustCompile(`confirm\?key=(\S+)`).FindSubmatch(b)[1])
	held := g.want(g.do("POST", "/portal/meet/ben-call/confirm", twos([]string{"key", secret})), "confirming", 200).body
	ann := mailed("ann@acme.example")
	holds(t, held, `href="`+ann+`"`)
	holds(t, g.get(ann, 200).body, "opens at 08:45")
}
