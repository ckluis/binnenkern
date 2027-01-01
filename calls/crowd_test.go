package calls

import (
	"context"
	"errors"
	"fmt"
	"net"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	bk "github.com/ckluis/binnenkern/framework"
)

// heardBy tells whose sound has a place with somebody.
func heardBy(s *Server, id string) (out []string) {
	_, places := s.Seats("room", id)
	for _, p := range places {
		if p.Kind == bk.CallSound {
			out = append(out, p.Seat)
		}
	}
	slices.Sort(out)
	return
}
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("it never happens that ", what)
}

// A call grows past the number in which everybody is heard, and gets smaller
// again.
func TestCallGrowsIntoACrowd(t *testing.T) {
	s := serving(t)
	in := []*browser{}
	come := func() *browser {
		b := &browser{t: t, s: s, id: fmt.Sprintf("p%02d", len(in))}
		b.dark.Store(true)
		b.enter(bk.MostAllHeard-1, uint16(len(in)*3000))
		in = append(in, b)
		return b
	}
	for range bk.MostAllHeard {
		come()
	}
	a := in[0]
	if x := heardBy(s, "p00"); len(x) != bk.MostAllHeard-1 {
		t.Fatal("not everybody is heard:", x)
	}
	// Six people speak, one after the other.
	six := []string{"p03", "p05", "p07", "p09", "p11", "p13"}
	for _, x := range in {
		if slices.Contains(six, x.id) {
			x.loud.Store(true)
		}
	}
	until(t, "six people speak", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		n := 0
		for _, x := range s.rooms["room"].seats {
			if x.heard() > 0 {
				n++
			}
		}
		return n == 6
	})
	_, before := s.Seats("room", "p00")
	late := come()
	// Those who speak keep their places, so nothing has to begin anew.
	if x := heardBy(s, "p00"); !slices.Equal(x, six) {
		t.Fatal("after the seventeenth one p00 hears", x)
	}
	_, after := s.Seats("room", "p00")
	for mid, p := range after {
		if before[mid] != p {
			t.Error("the place", mid, "changed from", before[mid], "to", p)
		}
	}
	if x := heardBy(s, late.id); !slices.Equal(x, six) {
		t.Error("whoever came last hears", x)
	}
	if x := heardBy(s, "p03"); len(x) != 6 || slices.Contains(x, "p03") {
		t.Error("whoever speaks hears", x)
	}

	// A seventh one at the same time has to wait, and nobody is cut off.
	seven := in[1]
	seven.loud.Store(true)
	time.Sleep(pausing + 200*time.Millisecond)
	if x := heardBy(s, "p00"); !slices.Equal(x, six) {
		t.Error("somebody who speaks lost their place:", x)
	}
	// When one of them pauses, the seventh one is heard without asking anew.
	in[3].loud.Store(false)
	until(t, "the seventh one is heard", func() bool { return slices.Contains(heardBy(s, "p00"), "p01") })
	if slices.Contains(heardBy(s, "p00"), "p03") {
		t.Error("the wrong one went")
	}

	// Six machines that hum do not keep a person out.
	for _, x := range in {
		x.loud.Store(false)
	}
	for _, x := range in[8:14] {
		x.drones.Store(true)
		x.loud.Store(true)
	}
	time.Sleep(2*listening*20*time.Millisecond + pausing)
	in[6].loud.Store(true)
	until(t, "a person is heard beside machines", func() bool { return slices.Contains(heardBy(s, "p00"), "p06") })

	// Whoever begins after a pause is heard from the first packet, and a moment
	// before it.
	for _, x := range in {
		x.loud.Store(false)
	}
	time.Sleep(pausing + 200*time.Millisecond)
	next := in[15]
	if slices.Contains(heardBy(s, "p00"), next.id) {
		t.Fatal("the next one has a place already")
	}
	news := a.news.Load()
	next.loud.Store(true)
	until(t, "the next one is heard", func() bool { return slices.Contains(heardBy(s, "p00"), next.id) })
	until(t, "the browser is told", func() bool { return a.news.Load() > news })
	mid := ""
	_, places := s.Seats("room", "p00")
	for m, p := range places {
		if p.Seat == next.id && p.Kind == bk.CallSound {
			mid = m
		}
	}
	words := func() (lead int, out []string) {
		for _, p := range a.packets(mid) {
			text := string(p.Payload)
			if text == next.id+" sound" {
				lead++
			} else if strings.HasPrefix(text, next.id+" word ") {
				out = append(out, strings.TrimPrefix(text, next.id+" word "))
			}
		}
		return
	}
	until(t, "words arrive", func() bool { _, x := words(); return len(x) > 20 })
	lead, got := words()
	if lead != leading {
		t.Error("before the first word came", lead, "packets")
	}
	for i := range 20 {
		if got[i] != fmt.Sprint(i) {
			t.Fatalf("word %d is %s", i, got[i])
		}
	}
	list := a.packets(mid)
	for i := 1; i < len(list); i++ {
		if step, time := int16(list[i].SequenceNumber-list[i-1].SequenceNumber), int32(list[i].Timestamp-list[i-1].Timestamp); step != 1 || time <= 0 {
			t.Fatalf("packet %d jumps by %d and %d", i, step, time)
		}
	}

	// With sixteen again, everybody is heard.
	s.Leave("room", late.id)
	late.away()
	if x := heardBy(s, "p00"); len(x) != bk.MostAllHeard-1 {
		t.Error("not everybody is heard again:", x)
	}
	a.hears("p08", bk.CallSound)
}

// A server that has enough to do takes nobody else, and whoever is in stays.
func TestCallsHaveRoom(t *testing.T) {
	for _, o := range []Options{{Load: 7000}, {Line: 30}} {
		s := serving(t)
		if o.Load > 0 {
			s.most = o.Load
		}
		s.line = o.Line
		b := &browser{t: t, id: "x"}
		good := b.offer(1)
		n := 0
		for ; ; n++ {
			_, e := s.Enter(context.Background(), "room", fmt.Sprint(n), good, func() {})
			if errors.Is(e, bk.ErrCallsBusy) {
				break
			}
			if e != nil || n > 20 {
				t.Fatal(n, e)
			}
		}
		if n < 6 || n > 10 {
			t.Errorf("%+v: %d people fit", o, n)
		}
		if _, e := s.Enter(context.Background(), "other", "y", good, func() {}); !errors.Is(e, bk.ErrCallsBusy) {
			t.Error("a new call begins:", e)
		}
		if _, there := s.rooms["other"]; there {
			t.Error("an empty room stays")
		}
		// Whoever comes back after a lost line is not one more.
		if _, e := s.Enter(context.Background(), "room", "0", good, func() {}); e != nil {
			t.Error(e)
		}
		if seats, _ := s.Seats("room", ""); len(seats) != n {
			t.Error(len(seats), "seats")
		}
		s.Share("room", "0")
		if p, _ := s.rooms["room"].load(0, time.Now()); p < n*240 {
			t.Error("a screen counts for nothing:", p)
		}
		s.Leave("room", "0")
		if s.rooms["room"].shared != nil {
			t.Error("a screen stays when its person left")
		}
		b.away()
	}
}

func TestPortHasLanes(t *testing.T) {
	n, e := newLanes()
	if e != nil {
		t.Fatal(e)
	}
	c, e := n.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	p := c.(*port)
	if want := min(mostLanes, runtime.GOMAXPROCS(0)); runtime.GOOS != "windows" && len(p.out) != want {
		t.Error(len(p.out), "lanes, not", want)
	}
	for range 8 {
		other, e := net.DialUDP("udp4", nil, c.LocalAddr().(*net.UDPAddr))
		if e != nil {
			t.Fatal(e)
		}
		defer other.Close()
		other.Write([]byte("here"))
		b := make([]byte, 9)
		k, from, e := p.ReadFromUDPAddrPort(b)
		if e != nil || string(b[:k]) != "here" {
			t.Fatal(string(b[:k]), e)
		}
		if _, e = p.WriteToAddrPort([]byte("there"), from); e != nil {
			t.Fatal(e)
		}
		if _, e = p.WriteTo([]byte("again"), net.UDPAddrFromAddrPort(from)); e != nil {
			t.Fatal(e)
		}
		for _, want := range []string{"there", "again"} {
			other.SetReadDeadline(time.Now().Add(5 * time.Second))
			if k, e = other.Read(b); e != nil || string(b[:k]) != want {
				t.Fatal(string(b[:k]), e)
			}
		}
	}
	if e := p.Close(); e != nil {
		t.Error(e)
	}
}

// A screen that is shared goes on when somebody comes.
func TestScreenGoesOn(t *testing.T) {
	s := serving(t)
	a, b := enter(t, s, "a", 100), enter(t, s, "b", 200)
	s.Share("room", "a")
	b.hears("a", bk.CallScreen)
	a.hears("b", bk.CallCamera)
	s.mu.Lock()
	to := s.rooms["room"].seats[1].places[bk.CallScreen][0]
	s.mu.Unlock()
	to.mu.Lock()
	before := to.moveN
	to.mu.Unlock()
	c := enter(t, s, "c", 300)
	s.Share("room", "a")
	c.hears("a", bk.CallScreen)
	to.mu.Lock()
	defer to.mu.Unlock()
	if to.fresh || to.moveN != before {
		t.Error("the screen begins anew for b")
	}
}

// What a call weighs follows the cameras that are on.
func TestLoadFollowsCameras(t *testing.T) {
	now := time.Now()
	room := func(n, live, films int) *room {
		r := &room{}
		for i := range n {
			x := &seat{live: i < live}
			for k := range x.sources {
				x.sources[k] = &source{}
			}
			if i < films {
				x.sources[bk.CallCamera].came.Store(now.UnixMilli())
			}
			r.seats = append(r.seats, x)
		}
		return r
	}
	for _, x := range []struct{ n, live, films, more, packets, kilobits int }{
		{16, 16, 16, 0, 16 * (15 + 7) * 50, 16 * (15*50 + 7*350)},
		{16, 16, 0, 0, 16 * 15 * 50, 16 * 15 * 50},
		{100, 100, 20, 0, 100 * (6 + 7) * 50, 100 * (6*50 + 7*350)},
		// Ninety are on their way, and nobody films: only the next one may.
		{99, 9, 0, 1, 100 * (6 + 1) * 50, 100 * (6*50 + 350)},
		// A third of those who are there film.
		{12, 6, 2, 0, 12 * (11 + 4) * 50, 12 * (11*50 + 4*350)},
		// Nobody is there yet, so everybody may.
		{5, 0, 0, 0, 5 * (4 + 4) * 50, 5 * (4*50 + 4*350)},
		{0, 0, 0, 1, 2 * (50 + 170), 2 * (50 + 1600)},
	} {
		p, k := room(x.n, x.live, x.films).load(x.more, now)
		if p != x.packets || k != x.kilobits {
			t.Errorf("%+v: %d packets, %d kilobits", x, p, k)
		}
	}
}

// A voice is told from noise, also when somebody speaks beside a machine.
func TestVoiceAboveNoise(t *testing.T) {
	s := &source{}
	say := func(level byte, packets int) (voices int) {
		for range packets {
			if s.hears([]byte{0x80 | level}) {
				voices++
			}
		}
		return
	}
	if n := say(25, 20); n != 20 {
		t.Error("whoever speaks with their first packet is not heard:", n)
	}
	if n := say(60, 200) + say(127, 200); n != 0 {
		t.Error("silence is a voice:", n)
	}
	// The first loud packet counts, and so does a long speech with small pauses.
	if n := say(25, 1); n != 1 {
		t.Error("the first packet of a word is not heard")
	}
	for range 20 {
		if n := say(25, 60); n != 60 {
			t.Fatal("somebody who speaks is taken for a machine:", n)
		}
		say(70, 2)
	}
	// A fan is heard at first, and then no more.
	say(35, 3*listening)
	if n := say(35, 200); n != 0 {
		t.Error("a fan is a voice:", n)
	}
	// Whoever speaks beside the fan is heard at once and for as long as they
	// speak, because the fan alone is heard between the words.
	for range 20 {
		if n := say(20, 60); n != 60 {
			t.Fatal("a voice beside a fan is not heard:", n)
		}
		if n := say(35, 3); n != 0 {
			t.Error("the fan is heard between words")
		}
	}
	// When the fan stops, a soft voice is heard again.
	say(80, 5)
	if n := say(40, 50); n != 50 {
		t.Error("a soft voice after the fan:", n)
	}
}
