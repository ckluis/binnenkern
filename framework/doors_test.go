package binnenkern

import (
	"context"
	"strings"
	"testing"
	"time"
)

func doorApp(change ...string) []string {
	return append([]string{
		`"staff":{"paid":`, `"staff":{"clocked":[{"Field":"sta_usr_fk","Op":"present"}],"paid":`,
		`"Refusal":"Say when you stopped."`, `"Refusal":"Say when you stopped.","Door":{"Title":"Clock","People":"staff","User":"sta_usr_fk","Scope":"clocked","In":"begin","Out":"end","Runs":"running","Keepers":["personnel"]}`,
	}, change...)
}

func TestDoorIsChecked(t *testing.T) {
	for _, x := range [][3]string{
		{`"Title":"Clock"`, `"Title":""`, "needs a title"},
		{`"User":"sta_usr_fk","Scope"`, `"User":"sta_name","Scope"`, "a link from staff to a user"},
		{`"Scope":"clocked","In"`, `"Scope":"none","In"`, "views of people"},
		{`"In":"begin"`, `"In":"end"`, "an action to start"},
		{`"Keepers":["personnel"]}`, `"Keepers":["nobody"]}`, "unknown role nobody"},
	} {
		if _, e := Open(Options{Dir: rosterApp(t, doorApp(x[0], x[1])...)}); e == nil || !strings.Contains(e.Error(), x[2]) {
			t.Fatalf("%s: %v, wanted %q", x[1], e, x[2])
		}
	}
}

func TestDoorCodes(t *testing.T) {
	for code, fine := range map[string]bool{"": false, "12345": false, "1234567": false, "12345a": false, "123456": false, "654321": false, "000000": false, "121212": false, "427427": false, "804715": true, "100200": true} {
		if (weakCode(code) == nil) != fine {
			t.Fatalf("%q: %v", code, weakCode(code))
		}
	}
	for range 200 {
		if code := newCode(); weakCode(code) != nil {
			t.Fatal(code)
		}
	}
	now := time.Date(2027, 1, 4, 8, 0, 0, 0, time.UTC)
	b := &book{store: &accountFile{}, version: -1, now: func() time.Time { return now }}
	ctx, device := context.Background(), &account{ID: 7, Name: "Gate"}
	if e := b.setCode(ctx, 3, "804715", visitor{}, "Set"); e != nil {
		t.Fatal(e)
	}
	says := func(user int, code, want string) {
		t.Helper()
		e := b.codeFits(ctx, device, user, code)
		if got := ""; e != nil {
			got = e.Error()
			if want == "" || !strings.Contains(got, want) {
				t.Fatalf("%s: %q, wanted %q", code, got, want)
			}
		} else if want != "" {
			t.Fatalf("%s fits, wanted %q", code, want)
		}
	}
	says(3, "804715", "")
	says(4, "804715", "not right")
	// Five tries, then a wait, also for the right code. In the end a code stops.
	for wrong := 0; wrong < codeEnds; {
		for range codeTries {
			want := "not right"
			if wrong++; wrong >= codeEnds {
				want = "no longer works"
			}
			says(3, "111112", want)
		}
		says(3, "804715", "Too many attempts")
		now = now.Add(tryWindow + time.Second)
	}
	says(3, "804715", "no longer works")
	if e := b.setCode(ctx, 3, "315926", visitor{}, "Set"); e != nil {
		t.Fatal(e)
	}
	says(3, "315926", "")
	says(3, "804715", "not right")
	for want, nonce := range map[bool]string{true: strings.Repeat("a", 24), false: "short"} {
		if first, e := b.once(ctx, nonce); e != nil || first != want {
			t.Fatal(nonce, first, e)
		}
	}
	if first, _ := b.once(ctx, strings.Repeat("a", 24)); first {
		t.Fatal("a page works twice")
	}
}
