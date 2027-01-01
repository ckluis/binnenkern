package calls

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	bk "github.com/ckluis/binnenkern/framework"
)

func freePort(t *testing.T) int {
	l, e := net.Listen("tcp", ":0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
func serving(t *testing.T) *Server {
	s, e := Listen(Options{Port: freePort(t)})
	for range 5 {
		if e == nil {
			break
		}
		// Another program took the port meanwhile.
		s, e = Listen(Options{Port: freePort(t)})
	}
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// browser is a person in a call. It sends its letter as sound and pictures.
type browser struct {
	t      *testing.T
	s      *Server
	id     string
	c      *webrtc.PeerConnection
	tracks [3]*webrtc.TrackLocalStaticRTP
	news   atomic.Int32
	asked  atomic.Int32
	mu     sync.Mutex
	got    map[string][]*rtp.Packet // by the name of the place
	stop   chan struct{}
	loud   atomic.Bool
	drones atomic.Bool
	dark   atomic.Bool // the camera is off
	with   webrtc.Configuration
}

func (b *browser) offer(places int) string {
	m := &webrtc.MediaEngine{}
	if e := errors.Join(m.RegisterDefaultCodecs(), m.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: levels}, webrtc.RTPCodecTypeAudio)); e != nil {
		b.t.Fatal(e)
	}
	i := &interceptor.Registry{}
	webrtc.RegisterDefaultInterceptors(m, i)
	c, e := webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(i)).NewPeerConnection(b.with)
	if e != nil {
		b.t.Fatal(e)
	}
	b.c, b.got, b.stop = c, map[string][]*rtp.Packet{}, make(chan struct{})
	for k, mime := range []string{webrtc.MimeTypeOpus, webrtc.MimeTypeVP8, webrtc.MimeTypeVP8} {
		x, _ := webrtc.NewTrackLocalStaticRTP(webrtc.RTPCodecCapability{MimeType: mime}, fmt.Sprint(k), b.id)
		b.tracks[k] = x
		t, e := c.AddTransceiverFromTrack(x, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
		if e != nil {
			b.t.Fatal(e)
		}
		go func() {
			for {
				list, _, e := t.Sender().ReadRTCP()
				if e != nil {
					return
				}
				for _, x := range list {
					if _, ok := x.(*rtcp.PictureLossIndication); ok {
						b.asked.Add(1)
					}
				}
			}
		}()
	}
	for range places {
		c.AddTransceiverFromKind(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
		c.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	}
	c.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly})
	c.OnTrack(func(x *webrtc.TrackRemote, r *webrtc.RTPReceiver) {
		mid := ""
		for _, t := range c.GetTransceivers() {
			if t.Receiver() == r {
				mid = t.Mid()
			}
		}
		for {
			p, _, e := x.ReadRTP()
			if e != nil {
				return
			}
			b.mu.Lock()
			b.got[mid] = append(b.got[mid], p)
			b.mu.Unlock()
		}
	})
	o, e := c.CreateOffer(nil)
	if e != nil {
		b.t.Fatal(e)
	}
	if e = c.SetLocalDescription(o); e != nil {
		b.t.Fatal(e)
	}
	return o.SDP
}

// enter joins and sends until the browser goes.
func enter(t *testing.T, s *Server, id string, first uint16, with ...webrtc.Configuration) *browser {
	t.Helper()
	b := &browser{t: t, s: s, id: id}
	if len(with) > 0 {
		b.with = with[0]
	}
	b.enter(3, first)
	return b
}
func (b *browser) enter(places int, first uint16) {
	t, s, id := b.t, b.s, b.id
	t.Helper()
	answer, e := s.Enter(context.Background(), "room", id, b.offer(places), func() { b.news.Add(1) })
	if e != nil {
		t.Fatal(e)
	}
	if e = b.c.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(b.away)
	level := b.level()
	go func() {
		n, answered, word := first, int32(0), 0
		for {
			select {
			case <-b.stop:
				return
			case <-time.After(5 * time.Millisecond):
			}
			n++
			sound := &rtp.Packet{Header: rtp.Header{Version: 2, SequenceNumber: n, Timestamp: uint32(n) * 960}, Payload: []byte(id + " sound")}
			if sound.SetExtension(level, []byte{127}); b.loud.Load() {
				sound.SetExtension(level, []byte{0x80 | 20})
				// Whoever speaks has the smallest pauses, and a machine has none.
				if n%100 == 0 && !b.drones.Load() {
					sound.SetExtension(level, []byte{127})
				}
				sound.Payload = fmt.Appendf(nil, "%s word %d", id, word)
				word++
			} else {
				word = 0
			}
			b.tracks[0].WriteRTP(sound)
			if b.dark.Load() {
				continue
			}
			// A whole picture comes only when somebody asks for it.
			whole := byte(1)
			if x := b.asked.Load(); x != answered {
				whole, answered = 0, x
			}
			for k := 1; k < 3; k++ {
				b.tracks[k].WriteRTP(&rtp.Packet{Header: rtp.Header{Version: 2, Marker: true, SequenceNumber: n, Timestamp: uint32(n) * 3000}, Payload: append([]byte{0x10, whole}, fmt.Sprintf("%s %d", id, k)...)})
			}
		}
	}()
}

// level is where the sound says how loud it is, and says writes one that does.
func (b *browser) level() uint8 {
	for _, x := range b.c.GetTransceivers()[0].Sender().GetParameters().HeaderExtensions {
		if x.URI == levels {
			return uint8(x.ID)
		}
	}
	b.t.Fatal("the server does not want to know how loud it is")
	return 0
}
func (b *browser) away() {
	select {
	case <-b.stop:
	default:
		close(b.stop)
		b.c.Close()
	}
}

// hears waits until a place that belongs to somebody brings what they send.
func (b *browser) hears(from string, k bk.CallKind) string {
	b.t.Helper()
	want := from + " sound"
	if k > 0 {
		want = fmt.Sprintf("%s %d", from, k)
	}
	mid := ""
	for range 1000 {
		_, places := b.s.Seats("room", b.id)
		for m, p := range places {
			if p.Seat == from && p.Kind == k {
				mid = m
			}
		}
		b.mu.Lock()
		if list := b.got[mid]; len(list) > 0 {
			last := string(list[len(list)-1].Payload)
			if k > 0 {
				last = last[2:]
			}
			if last == want {
				b.mu.Unlock()
				return mid
			}
		}
		b.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	b.t.Fatalf("%s does not get %q at %q", b.id, want, mid)
	return ""
}
func (b *browser) packets(mid string) []*rtp.Packet {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]*rtp.Packet{}, b.got[mid]...)
}

func TestCall(t *testing.T) {
	s := serving(t)
	a, b := enter(t, s, "a", 100), enter(t, s, "b", 65000)
	a.hears("b", bk.CallSound)
	sound, seen := b.hears("a", bk.CallSound), b.hears("a", bk.CallCamera)
	c := enter(t, s, "c", 5)
	for _, from := range []string{"a", "b"} {
		c.hears(from, bk.CallSound)
		c.hears(from, bk.CallCamera)
	}
	b.hears("c", bk.CallCamera)

	// Pictures begin with a whole one.
	if p := b.packets(seen); p[0].Payload[1]&1 != 0 {
		t.Error("the first picture needs an earlier one")
	}

	// A screen goes to all others, and only while it is shared.
	if _, places := s.Seats("room", "b"); len(places) != 4 {
		t.Error("places", places)
	}
	s.Share("room", "a")
	b.hears("a", bk.CallScreen)
	c.hears("a", bk.CallScreen)
	if _, places := s.Seats("room", "a"); len(places) != 4 {
		t.Error("a sees the own screen", places)
	}
	s.Share("room", "")
	if _, places := s.Seats("room", "b"); len(places) != 4 {
		t.Error("the screen stays", places)
	}

	// Whoever comes next takes the place, and the stream goes on.
	before := map[string]int{sound: len(b.packets(sound)), seen: len(b.packets(seen))}
	s.Leave("room", "a")
	a.away()
	d := enter(t, s, "d", 30000)
	if at := b.hears("d", bk.CallSound); at != sound {
		t.Errorf("d has the place %s and not %s", at, sound)
	}
	b.hears("d", bk.CallCamera)
	for _, mid := range []string{sound, seen} {
		list := b.packets(mid)
		if len(list) <= before[mid] {
			t.Fatal("nothing new arrived")
		}
		for i := 1; i < len(list); i++ {
			step, time := int16(list[i].SequenceNumber-list[i-1].SequenceNumber), int32(list[i].Timestamp-list[i-1].Timestamp)
			if step < 0 || step > 50 || time < 0 || list[i].SSRC != list[0].SSRC {
				t.Fatalf("packet %d of %s jumps by %d and %d", i, mid, step, time)
			}
		}
	}
	if seats, _ := s.Seats("room", "b"); len(seats) != 3 {
		t.Error(seats)
	}
	if b.news.Load() < 3 {
		t.Error("b heard about", b.news.Load(), "changes")
	}
	d.hears("c", bk.CallCamera)

	// The same seat with a new connection, as after a reload.
	c2 := enter(t, s, "c", 900)
	c2.hears("d", bk.CallSound)
	b.hears("c", bk.CallSound)
	if seats, _ := s.Seats("room", "b"); len(seats) != 3 {
		t.Error(seats)
	}
	for _, id := range []string{"b", "c", "d"} {
		s.Leave("room", id)
	}
	if len(s.rooms) != 0 {
		t.Error("the room stays")
	}
}

// More people than there are places for pictures: everybody who speaks is seen,
// and nobody else moves.
func TestCallWithMany(t *testing.T) {
	s := serving(t)
	all := map[string]*browser{}
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		all[id] = enter(t, s, id, uint16(i*1000)) // each has three places
	}
	sees := func(id string) (out []string) {
		_, places := s.Seats("room", id)
		for _, p := range places {
			if p.Kind == bk.CallCamera {
				out = append(out, p.Seat)
			}
		}
		slices.Sort(out)
		return
	}
	a := all["a"]
	for _, id := range []string{"b", "c", "d"} {
		a.hears(id, bk.CallCamera)
	}
	time.Sleep(3 * choosing)
	if x := sees("a"); !slices.Equal(x, []string{"b", "c", "d"}) {
		t.Fatal("a sees", x)
	}
	news := a.news.Load()
	all["e"].loud.Store(true)
	at := a.hears("e", bk.CallCamera)
	if p := a.packets(at); len(p) == 0 || a.news.Load() == news {
		t.Error("the browser is not told whose picture it is")
	}
	// Whoever speaks at the same time does not push the other one out.
	before := sees("a")
	for _, id := range before {
		all[id].loud.Store(true)
	}
	time.Sleep(4 * choosing)
	news = a.news.Load()
	time.Sleep(staying + 3*choosing)
	if x := sees("a"); !slices.Equal(x, before) || a.news.Load() != news {
		t.Error("the pictures jump about", before, x)
	}
	// A camera that goes off makes room for one that is on.
	hidden := ""
	for _, id := range []string{"b", "c", "d", "e"} {
		if !slices.Contains(before, id) {
			hidden = id
		}
	}
	all[before[0]].dark.Store(true)
	a.hears(hidden, bk.CallCamera)
	if x := sees("a"); slices.Contains(x, before[0]) || len(x) != 3 {
		t.Error("a sees", x)
	}
}

// A connection over TCP works where UDP does not.
func TestCallOverTCP(t *testing.T) {
	s := serving(t)
	e := webrtc.SettingEngine{}
	e.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeTCP4})
	c, x := webrtc.NewAPI(webrtc.WithSettingEngine(e)).NewPeerConnection(webrtc.Configuration{})
	if x != nil {
		t.Fatal(x)
	}
	defer c.Close()
	add := func(kind webrtc.RTPCodecType, way webrtc.RTPTransceiverDirection) {
		if _, e := c.AddTransceiverFromKind(kind, webrtc.RTPTransceiverInit{Direction: way}); e != nil {
			t.Fatal(e)
		}
	}
	add(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverDirectionSendonly)
	add(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverDirectionSendonly)
	add(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverDirectionSendonly)
	add(webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverDirectionRecvonly)
	add(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverDirectionRecvonly)
	add(webrtc.RTPCodecTypeVideo, webrtc.RTPTransceiverDirectionRecvonly)
	o, _ := c.CreateOffer(nil)
	c.SetLocalDescription(o)
	answer, x := s.Enter(context.Background(), "room", "a", o.SDP, func() {})
	if x != nil {
		t.Fatal(x)
	}
	c.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer})
	for range 1000 {
		if seats, _ := s.Seats("room", "a"); len(seats) == 1 && seats[0].Live {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no connection")
}

func TestCallRefuses(t *testing.T) {
	s := serving(t)
	b := &browser{t: t, id: "x"}
	good := b.offer(1)
	defer b.away()
	for _, offer := range []string{"", "v=0", "m=application 9 x\r\na=sendonly\r\n", good[:len(good)/2]} {
		if _, e := s.Enter(context.Background(), "room", "x", offer, func() {}); e == nil {
			t.Errorf("%.40q is taken", offer)
		}
	}
	for i := range bk.MostInCall {
		if _, e := s.Enter(context.Background(), "room", fmt.Sprint(i), good, func() {}); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := s.Enter(context.Background(), "room", "x", good, func() {}); !errors.Is(e, bk.ErrCallFull) {
		t.Error("one too many:", e)
	}
	// Another room has nothing to do with it.
	if _, e := s.Enter(context.Background(), "other", "x", good, func() {}); e != nil {
		t.Error(e)
	}
	if seats, places := s.Seats("other", "x"); len(seats) != 1 || len(places) != 0 {
		t.Error(seats, places)
	}
	if _, e := Listen(Options{Port: freePort(t), Address: []string{"calls.example.com"}}); e == nil {
		t.Error("a name is no address")
	}
}

func TestStartsPicture(t *testing.T) {
	for _, x := range []struct {
		b    []byte
		want bool
	}{{nil, false}, {[]byte{0x10}, false}, {[]byte{0x10, 0}, true}, {[]byte{0x10, 1}, false}, {[]byte{0x00, 0}, false}, {[]byte{0x11, 0}, false},
		{[]byte{0x90, 0x80, 0x81, 0x22, 0}, true}, {[]byte{0x90, 0x80, 0x81, 0x22, 1}, false}, {[]byte{0x90, 0x80, 0x01, 0}, true}, {[]byte{0x90, 0xe0, 0x81, 0x22, 5, 0x20, 0}, true}, {[]byte{0x90, 0x80, 0x81}, false}, {[]byte{0x90}, false}} {
		if got := startsPicture(x.b); got != x.want {
			t.Errorf("% x: %v", x.b, got)
		}
	}
}
