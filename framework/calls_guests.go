package binnenkern

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Guests of a meeting come into its call with a link of their own, without a
// sign-in. The link is worked out from the meeting and the guest with the key
// of the server, so nothing has to be kept. It stops working when the guest is
// taken off the meeting, or the meeting is canceled.

const (
	guestsEarly = 15 * time.Minute // before the start
	guestsLate  = time.Hour        // after the end
	guestSeats  = 2                // devices with one link
)

// guestsAlone is how long guests stay without anybody who works here.
var guestsAlone = time.Minute

// guestsWait is how long a guest counts as waiting after their browser asked.
var guestsWait = 12 * time.Second

//go:embed portal_call.css
var portalCallCSS string

// The script of a call stands on some short names of the pages for people here.
const guestCallJS = `const one=(q,at=document)=>at.querySelector(q),all=(q,at=document)=>[...at.querySelectorAll(q)],service=x=>x` + "\n"

// guestCalls tells whether guests can be in calls here at all.
func (c *planner) guestCalls() bool {
	a := c.a.main()
	return c.online != "" && a.opt.Calls != nil && a.opt.Address != "" && a.lobby != nil
}

func (a *Engine) portalBase() string {
	if a.opt.Company != "" {
		return "/" + a.opt.Company + "/" + portalWord
	}
	return "/" + portalWord
}

// callPath is the page of one guest, or nothing when there is no call for them.
func (c *planner) callPath(m *meeting, guest Row) string {
	if !c.guestCalls() || m.row[c.online] != true || m.canceled() || num(guest["id"]) == 0 || guest[c.user] != nil {
		return ""
	}
	a := c.a.main()
	mark, e := a.guestMark(c, m, guest)
	if e != nil {
		log.Print("The link to a call could not be made: ", e)
		return ""
	}
	return fmt.Sprintf("%s/call/%d-%d-%s", a.portalBase(), m.id, num(guest["id"]), mark)
}
func (c *planner) callLink(m *meeting, guest Row) string {
	path := c.callPath(m, guest)
	if path == "" {
		return ""
	}
	return strings.TrimSuffix(c.a.main().opt.Address, "/") + path
}

func (a *Engine) guestMark(c *planner, m *meeting, guest Row) (string, error) {
	key, e := a.serviceKey(true)
	if e != nil {
		return "", e
	}
	sum := hmac.New(sha256.New, []byte(strings.TrimSpace(key)))
	fmt.Fprintf(sum, "call\x00%s\x00%d\x00%s", argString(m.row, c.uid), num(guest["id"]), strings.ToLower(argString(guest, c.address)))
	return hex.EncodeToString(sum.Sum(nil))[:40], nil
}

// guestCall is a call as one guest finds it: early, open or over.
type guestCall struct {
	occurrence
	guest Row
	about string
	phase string
}

// guestCall reads a link. It holds nothing, so the caller has the engine.
func (a *Engine) guestCall(token string) *guestCall {
	c := a.planner()
	parts := strings.Split(token, "-")
	if c == nil || !c.guestCalls() || len(parts) != 3 || len(parts[2]) != 40 {
		return nil
	}
	m := c.load(&a.state, parseID(parts[0]))
	if m == nil {
		return nil
	}
	at := slices.IndexFunc(m.people, func(p Row) bool { return strconv.Itoa(num(p["id"])) == parts[1] })
	if at < 0 || m.people[at][c.user] != nil || m.canceled() || m.row[c.online] != true {
		return nil
	}
	if mark, e := a.guestMark(c, m, m.people[at]); e != nil || !hmac.Equal([]byte(mark), []byte(parts[2])) {
		return nil
	}
	out := &guestCall{occurrence{m, m.start, m.start, m.end}, m.people[at], joinRecord(c.meetings.Route, m.id), "over"}
	now := a.now()
	if list := m.during(now.Add(-guestsLate), now.Add(guestsEarly), 100); len(list) > 0 {
		out.occurrence, out.phase = list[len(list)-1], "open"
		return out
	}
	if list := m.during(now, now.AddDate(1, 0, 0), 1); len(list) > 0 {
		out.occurrence, out.phase = list[0], "early"
	}
	// A call that takes longer, or began before, is not cut off.
	a.calling.mu.Lock()
	defer a.calling.mu.Unlock()
	if a.calling.on[out.about].hosted() {
		out.phase = "open"
	}
	return out
}

// guestLineHTTP is what the page of a guest talks to.
func (a *Engine) guestLineHTTP(w http.ResponseWriter, r *http.Request, token string) {
	may := func() (who talker, e error) {
		if x := a.nowWith(func() {
			g := a.guestCall(token)
			if g == nil || g.phase != "open" {
				e = missing
				return
			}
			who = talker{guest: num(g.guest["id"]), name: argString(g.guest, g.c.name)}
		}); x != nil {
			e = x
		}
		return
	}
	about, _, _ := strings.Cut(token, "-")
	c := a.config.Calendar
	if c == nil {
		http.NotFound(w, r)
		return
	}
	a.callLine(w, r, joinRecord(c.Meetings.Resource, parseID(about)), may)
}

// portalCallHTTP is the page of a call for a guest.
func (a *Engine) portalCallHTTP(w http.ResponseWriter, r *http.Request, c *Portal, token, base string, alone bool) {
	if r.Method == "POST" {
		w.Header().Set("Allow", "GET")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	release, e := a.acquire(!alone)
	if e != nil {
		a.portalStop(w, http.StatusServiceUnavailable, "This page does not answer now", "Try again in a moment.")
		return
	}
	p, data := textsOf(w), Row(nil)
	func() {
		defer release()
		g := a.guestCall(token)
		if g == nil {
			return
		}
		data = Row{"Title": asWritten(argString(g.row, g.c.title)), "Person": unnamed(argString(g.row, g.c.title), a.named(num(g.row[g.c.organizer]))), "Company": cmp.Or(a.companyName(), c.Title), "When": g.when(g.start, g.end, p), "Name": argString(g.guest, g.c.name), "Phase": g.phase,
			"Opens": g.start.Add(-guestsEarly).In(g.zone).Format("15:04"), "Line": base + "/call/" + token + "/line", "Places": MostAllHeard - 1, "Records": a.config.Calls.Recordings != nil}
		if g.phase == "early" {
			// The page looks again when it is time.
			wait := g.start.Add(-guestsEarly).Sub(a.now())
			w.Header().Set("Refresh", strconv.Itoa(int(min(max(wait, time.Second), time.Hour).Seconds())+1))
		}
	}()
	if data == nil {
		a.portalStop(w, http.StatusNotFound, "This link does not work any more", "The meeting is canceled, or you are not in it any more. Look for a newer email from us.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	data["App"], data["Style"], data["Base"], data["Lang"], data["Dir"] = c.Title, c.Style, base, p.code(), p.side()
	showPortal(w, http.StatusOK, "call", data)
}

func (x *callSeat) is(who talker) bool { return x.user == who.user && x.guest == who.guest }

// hosted tells whether somebody who works here is in the call.
func (l *liveCall) hosted() bool {
	if l != nil {
		for _, x := range l.seats {
			if x.guest == 0 {
				return true
			}
		}
	}
	return false
}

// lets says why a guest cannot come in.
func (l *liveCall) lets(who talker, seat string) error {
	if l == nil {
		return nil
	}
	if l.barred[who.guest] {
		return refused{forbidden, "This call is over for you"}
	}
	n := 0
	for id, x := range l.seats {
		if x.is(who) && id != seat {
			n++
		}
	}
	if n >= guestSeats {
		return fmt.Errorf("your link is in use on %d devices already", guestSeats)
	}
	return nil
}

// minds ends a call in which only guests are left, unless somebody who works
// here comes back soon. The caller holds the calls.
func (l *liveCall) minds(a *Engine, about string) {
	if l.hosted() || len(l.seats) == 0 {
		if l.alone != nil {
			l.alone.Stop()
			l.alone = nil
		}
		return
	}
	if l.alone != nil {
		return
	}
	l.alone = time.AfterFunc(guestsAlone, func() {
		c := &a.calling
		c.mu.Lock()
		if c.shut || c.on[about] != l || l.hosted() {
			c.mu.Unlock()
			return
		}
		ids := sortedKeys(l.seats)
		c.mu.Unlock()
		for _, id := range ids {
			a.leaveCall(about, id)
		}
	})
}

// waitsOutside tells whether a guest is there before anybody who works here.
func (a *Engine) waitsOutside(about string, who talker) bool {
	c := &a.calling
	c.mu.Lock()
	defer c.mu.Unlock()
	return who.guest > 0 && !c.on[about].hosted()
}

const betweenNames = "|"

// waiter is a guest outside. Their browser asks every few seconds whether
// somebody is there, and they are gone when it stops.
type waiter struct {
	name string
	gone *time.Timer
}

// knocks lets the company know that a guest waits.
func (a *Engine) knocks(about string, who talker, name string) {
	if a.announced.Load().Calls.Waiting == "" {
		return
	}
	if who.name != "" {
		name = who.name
	}
	if name = cut(cleanLine(strings.ReplaceAll(name, betweenNames, " ")), 80); name == "" {
		return
	}
	c := &a.calling
	c.mu.Lock()
	if x := c.wait[about][who.guest]; x != nil || c.shut {
		if x != nil {
			x.gone.Reset(guestsWait)
		}
		c.mu.Unlock()
		return
	}
	if c.wait == nil {
		c.wait = map[string]map[int]*waiter{}
	}
	if c.wait[about] == nil {
		c.wait[about] = map[int]*waiter{}
	}
	x := &waiter{name: name}
	x.gone = time.AfterFunc(guestsWait, func() {
		c.mu.Lock()
		here := c.wait[about][who.guest] == x
		if here {
			c.comesIn(about, who)
		}
		l := c.on[about]
		c.mu.Unlock()
		if here {
			a.keepLater(about, l)
		}
	})
	c.wait[about][who.guest] = x
	l := c.on[about]
	c.mu.Unlock()
	a.keepLater(about, l)
}

// comesIn ends the waiting of a guest. The caller holds the calls.
func (c *calling) comesIn(about string, who talker) {
	if x := c.wait[about][who.guest]; x != nil {
		x.gone.Stop()
		if delete(c.wait[about], who.guest); len(c.wait[about]) == 0 {
			delete(c.wait, about)
		}
	}
}

// outside are the names of those who wait. The caller holds the calls.
func (c *calling) outside(about string) string {
	names, waiting := []string{}, c.wait[about]
	for _, id := range slices.Sorted(maps.Keys(waiting)) {
		if len(names) < 8 {
			names = append(names, waiting[id].name)
		}
	}
	return strings.Join(names, betweenNames)
}

// hostOf is who planned the meeting.
func (a *Engine) hostOf(about string) int {
	if p := a.planner(); p != nil {
		if route, id := splitRecord(about); route == p.meetings.Route {
			if x := a.main().state.find(route, id); x != nil {
				return num(x[p.organizer])
			}
		}
	}
	return 0
}

// takeOut ends a call for a guest, on all their devices and until it is over.
func (a *Engine) takeOut(about, seat string) error {
	c := &a.calling
	c.mu.Lock()
	l := c.on[about]
	if l == nil || l.seats[seat] == nil || l.seats[seat].guest == 0 {
		c.mu.Unlock()
		return missing
	}
	guest, ids := l.seats[seat].guest, []string{}
	if l.barred == nil {
		l.barred = map[int]bool{}
	}
	l.barred[guest] = true
	for id, x := range l.seats {
		if x.guest == guest {
			ids = append(ids, id)
		}
	}
	c.mu.Unlock()
	for _, id := range ids {
		a.leaveCall(about, id)
	}
	return nil
}
