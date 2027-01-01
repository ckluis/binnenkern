// Package calls passes sound and pictures on between the browsers of people in
// a call. Each browser has one connection with this server, sends its own sound
// and picture once, and gets the sound of all others and the pictures of those
// who spoke last. In a large call only those who spoke last are heard as well.
//
// Pion does the connections and the encryption. Nothing outside this package
// knows about it: the rest of the framework uses framework.CallServer.
package calls

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/nack"
	"github.com/pion/logging"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"

	bk "github.com/ckluis/binnenkern/framework"
)

const (
	entering = 20 * time.Second // to get a connection, or to get it back
	// oftenest is how often one picture is asked for anew.
	oftenest = 500 * time.Millisecond
)

// Options say where browsers reach the server.
type Options struct {
	// Port is one number for UDP, and for TCP where UDP is blocked.
	Port int
	// Address is the public address, when this computer does not have it itself,
	// such as behind a router or in a container.
	Address []string
	// Relay is a second way for networks that let only websites through.
	Relay *Relay
	// Load is how many packets a second the server sends at most, over all
	// calls. Without it that depends on the number of processors. Whoever would
	// make it more cannot join, so that the others go on without trouble.
	Load int
	// Line is how many megabits a second the server may send, when its line to
	// the internet is the narrower part.
	Line int
}

// Server holds the calls that go on.
type Server struct {
	api   *webrtc.API
	relay *relay
	most  int // packets a second
	line  int // megabits a second, or 0
	close []func() error
	stop  chan struct{}

	mu    sync.Mutex
	rooms map[string]*room
}

type room struct {
	seats  []*seat
	shared *seat // who shows their screen
}

// seat is one browser in a call.
type seat struct {
	id      string
	c       *webrtc.PeerConnection
	changed func()
	live    bool
	lost    *time.Timer
	sources [3]*source // what this browser sends
	places  [3][]*place
	crowd   atomic.Bool    // only those who spoke last are heard
	speaks  func() []*slot // asks for a place with the others
}

// place is a slot with the name that the browser has for it.
type place struct {
	slot
	mid  string
	from *seat
}

// source is a stream that comes from a browser.
type source struct {
	kind bk.CallKind
	mu   sync.Mutex
	to   []*slot
	ask  func()
	last time.Time
	soon bool
	came atomic.Int64 // when the newest packet came, in milliseconds
	said atomic.Int64 // when somebody spoke last
	beat atomic.Int64 // when it was loud last, a cough included
	// Only the one who pumps knows these: how many packets were loud, and the
	// quietest one in this window and in the one before.
	loud   int
	calm   [2]byte
	window int
}

const (
	// levels is the part of a packet with sound that says how loud it is
	// (RFC 6464).
	levels = "urn:ietf:params:rtp-hdrext:ssrc-audio-level"
	// quietest is where speaking begins, in decibels below the loudest.
	quietest = 45
	// speaking is how many loud packets of 20 milliseconds are no cough.
	speaking = 12
	// listening is how many packets a window has in which the quietest one is
	// looked for: two seconds. Somebody who speaks has small pauses in that
	// time. A fan or a car has none, and a voice beside it has to be louder by
	// so many decibels.
	listening = 100
	above     = 8
	// choosing is how often the pictures are looked at, and staying is how much
	// later somebody else has to have spoken to take a place.
	choosing = 400 * time.Millisecond
	staying  = 2 * time.Second
)

// hears notes how loud a packet is, and tells whether it may be a voice. Noise
// that never stops is none, and a voice has to be louder than that.
func (s *source) hears(level []byte) (voice bool) {
	if len(level) == 0 {
		return
	}
	// Decibels below the loudest, so a large number is quiet.
	quiet := level[0] & 0x7f
	if s.calm == [2]byte{} {
		// Nobody knows yet how quiet it is there, so the first word counts.
		s.calm, s.window = [2]byte{0, 127}, listening
	}
	if s.calm[0] = max(s.calm[0], quiet); s.window == 0 {
		s.calm = [2]byte{quiet, s.calm[0]}
		s.window = listening
	}
	s.window--
	now := time.Now().UnixMilli()
	if quiet < quietest {
		s.loud = min(s.loud+1, 2*speaking)
		if noise := max(s.calm[0], s.calm[1]); noise >= quietest || quiet+above <= noise {
			voice = true
			s.beat.Store(now)
		}
	} else {
		s.loud = max(s.loud-1, 0)
	}
	if s.loud >= speaking {
		s.said.Store(now)
	}
	return
}
func (x *seat) spoke() int64 { return x.sources[bk.CallSound].said.Load() }
func (x *seat) heard() int64 { return x.sources[bk.CallSound].beat.Load() }

// films tells whether a camera is on. A browser without one sends nothing.
func (x *seat) films(now time.Time) bool {
	return now.UnixMilli()-x.sources[bk.CallCamera].came.Load() < 3000
}

// choose gives the places for pictures to those who spoke last, when there are
// more cameras than places. Nobody loses a place to somebody who does not
// speak, so pictures do not jump about. The caller holds the server.
func (r *room) choose(now time.Time) (tell []func()) {
	for _, me := range r.seats {
		places := me.places[bk.CallCamera]
		var out []*seat
		for _, x := range r.seats {
			if x != me && x.films(now) && !slices.ContainsFunc(places, func(p *place) bool { return p.from == x }) {
				out = append(out, x)
			}
		}
		slices.SortStableFunc(out, func(a, b *seat) int { return cmp.Compare(b.spoke(), a.spoke()) })
		changed := false
		for _, x := range out {
			var to *place
			for _, p := range places {
				if p.from == nil {
					to = p
					break
				}
				if !p.from.films(now) {
					to = p
				} else if to == nil || to.from.films(now) && p.from.spoke() < to.from.spoke() {
					to = p
				}
			}
			if to == nil {
				break
			}
			if to.from != nil {
				if to.from.films(now) && x.spoke()-to.from.spoke() < staying.Milliseconds() {
					break
				}
				to.from.sources[bk.CallCamera].starve(&to.slot)
			}
			to.from, changed = x, true
			x.sources[bk.CallCamera].feed(&to.slot)
		}
		if changed {
			tell = append(tell, me.changed)
		}
	}
	return
}
func (s *Server) keepChoosing() {
	tick := time.NewTicker(choosing)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			return
		case now := <-tick.C:
			var tell []func()
			s.mu.Lock()
			for _, r := range s.rooms {
				tell = append(tell, r.choose(now)...)
			}
			s.mu.Unlock()
			for _, f := range tell {
				f()
			}
		}
	}
}

// refresh asks the browser for a whole picture, at once or a moment later when
// it was just asked.
func (s *source) refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ask == nil || s.soon {
		return
	}
	wait := oftenest - time.Since(s.last)
	if wait <= 0 {
		s.last = time.Now()
		go s.ask()
		return
	}
	s.soon = true
	time.AfterFunc(wait, func() {
		s.mu.Lock()
		s.soon, s.last = false, time.Now()
		ask := s.ask
		s.mu.Unlock()
		ask()
	})
}
func (s *source) feed(to *slot) {
	s.mu.Lock()
	// The list is replaced and not changed, because packets go along it.
	s.to = append(slices.Clone(s.to), to)
	s.mu.Unlock()
	to.play(s)
	s.refresh()
}
func (s *source) starve(to *slot) {
	s.mu.Lock()
	s.to = slices.DeleteFunc(slices.Clone(s.to), func(x *slot) bool { return x == to })
	s.mu.Unlock()
	to.play(nil)
}

func mimeOf(kind webrtc.RTPCodecType) string {
	if kind == webrtc.RTPCodecTypeAudio {
		return webrtc.MimeTypeOpus
	}
	return webrtc.MimeTypeVP8
}

// Listen starts a server.
func Listen(o Options) (*Server, error) {
	s := &Server{rooms: map[string]*room{}, stop: make(chan struct{}), most: cmp.Or(o.Load, usualLoad()), line: o.Line}
	quiet := logging.NewDefaultLoggerFactory()
	quiet.DefaultLogLevel = logging.LogLevelDisabled
	m := &webrtc.MediaEngine{}
	video := []webrtc.RTCPFeedback{{Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}}
	for _, x := range []struct {
		kind  webrtc.RTPCodecType
		codec webrtc.RTPCodecParameters
	}{
		{webrtc.RTPCodecTypeAudio, webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2, SDPFmtpLine: "minptime=10;useinbandfec=1"}, PayloadType: 111}},
		{webrtc.RTPCodecTypeVideo, webrtc.RTPCodecParameters{RTPCodecCapability: webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: video}, PayloadType: 96}},
	} {
		if e := m.RegisterCodec(x.codec, x.kind); e != nil {
			return nil, e
		}
	}
	if e := m.RegisterHeaderExtension(webrtc.RTPHeaderExtensionCapability{URI: levels}, webrtc.RTPCodecTypeAudio, webrtc.RTPTransceiverDirectionRecvonly); e != nil {
		return nil, e
	}
	// Lost packets are asked for and sent again, and browsers hear how much of
	// what they send arrives, so that they send less over a slow line.
	i := &interceptor.Registry{}
	if e := errors.Join(webrtc.ConfigureNackWithOptions(m, i, nil, nack.ResponderSize(resends)), webrtc.ConfigureRTCPReports(i), webrtc.ConfigureTWCCSender(m, i)); e != nil {
		return nil, e
	}
	e := webrtc.SettingEngine{LoggerFactory: quiet}
	// The server has one known address, so it only waits for browsers.
	e.SetLite(true)
	e.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	e.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4, webrtc.NetworkTypeUDP6, webrtc.NetworkTypeTCP4, webrtc.NetworkTypeTCP6})
	e.SetIncludeLoopbackCandidate(true)
	e.SetICETimeouts(8*time.Second, entering, 2*time.Second)
	if len(o.Address) > 0 {
		for _, x := range o.Address {
			if net.ParseIP(x) == nil {
				return nil, fmt.Errorf("the address for calls has to be a number such as 203.0.113.7, not %q", x)
			}
		}
		if x := e.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{External: o.Address, AsCandidateType: webrtc.ICECandidateTypeHost}); x != nil {
			return nil, x
		}
	}
	wide, x := newLanes()
	if x != nil {
		return nil, x
	}
	udp, x := ice.NewMultiUDPMuxFromPort(o.Port, ice.UDPMuxFromPortWithNet(wide), ice.UDPMuxFromPortWithLoopback(), ice.UDPMuxFromPortWithReadBufferSize(4<<20), ice.UDPMuxFromPortWithWriteBufferSize(4<<20), ice.UDPMuxFromPortWithLogger(quiet.NewLogger("ice")))
	if x != nil {
		return nil, fmt.Errorf("calls cannot use port %d: %w", o.Port, x)
	}
	s.close = append(s.close, udp.Close)
	e.SetICEUDPMux(udp)
	tcp, x := net.Listen("tcp", fmt.Sprintf(":%d", o.Port))
	if x != nil {
		s.Close()
		return nil, fmt.Errorf("calls cannot use port %d: %w", o.Port, x)
	}
	mux := webrtc.NewICETCPMux(quiet.NewLogger("ice"), tcp, 64)
	s.close = append(s.close, mux.Close)
	e.SetICETCPMux(mux)
	if o.Relay != nil {
		if s.relay, x = o.Relay.start(o.Port, quiet); x != nil {
			s.Close()
			return nil, x
		}
		s.close = append(s.close, s.relay.server.Close)
	}
	s.api = webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(i), webrtc.WithSettingEngine(e))
	go s.keepChoosing()
	return s, nil
}

// Ways are the other ways to this server, with a password for one browser.
func (s *Server) Ways() []bk.CallWay {
	if s.relay == nil {
		return nil
	}
	return []bk.CallWay{s.relay.way()}
}

// Close ends all calls.
func (s *Server) Close() error {
	s.mu.Lock()
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	all := []*seat{}
	for _, r := range s.rooms {
		all = append(all, r.seats...)
	}
	s.rooms = map[string]*room{}
	s.mu.Unlock()
	for _, x := range all {
		x.gone()
	}
	var out error
	for _, f := range s.close {
		out = errors.Join(out, f())
	}
	return out
}

func (x *seat) gone() {
	if x.lost != nil {
		x.lost.Stop()
	}
	_ = x.c.Close()
}

var errOffer = errors.New("this browser cannot take part in calls")

// wanted reads which streams a browser sends and has places for. The first
// sound and the first two pictures that it sends are its microphone, camera and
// screen. Of the places for pictures the last one is for a screen.
func wanted(offer string) (sends []string, places []string, e error) {
	kind, way := "", ""
	flush := func() {
		if kind != "" {
			if way == "sendonly" {
				sends = append(sends, kind)
			} else if way == "recvonly" {
				places = append(places, kind)
			}
		}
		way = ""
	}
	for line := range strings.Lines(offer) {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "m="); ok {
			flush()
			kind, _, _ = strings.Cut(rest, " ")
			if kind != "audio" && kind != "video" {
				return nil, nil, errOffer
			}
		} else if line == "a=sendonly" || line == "a=recvonly" {
			way = line[2:]
		}
	}
	flush()
	if !slices.Equal(sends, []string{"audio", "video", "video"}) || len(places) < 2 || len(places) > 2*bk.MostAllHeard || places[len(places)-1] != "video" {
		return nil, nil, errOffer
	}
	return sends, places, nil
}

// Enter connects a browser. A seat that is there already gets a new connection.
func (s *Server) Enter(ctx context.Context, name, id, offer string, changed func()) (string, error) {
	_, kinds, e := wanted(offer)
	if e != nil {
		return "", e
	}
	c, e := s.api.NewPeerConnection(webrtc.Configuration{})
	if e != nil {
		return "", e
	}
	me := &seat{id: id, c: c, changed: changed}
	fail := func(e error) (string, error) {
		_ = c.Close()
		return "", e
	}
	for i, kind := range kinds {
		p := &place{slot: slot{kind: webrtc.NewRTPCodecType(kind), name: fmt.Sprintf("place-%d", i)}}
		t, e := c.AddTransceiverFromTrack(p, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
		if e != nil {
			return fail(e)
		}
		k := bk.CallSound
		if kind == "video" {
			if k = bk.CallCamera; i == len(kinds)-1 {
				k = bk.CallScreen
			}
		}
		me.places[k] = append(me.places[k], p)
		// Reading keeps the repeating of lost packets going as well.
		go func() {
			for {
				list, _, e := t.Sender().ReadRTCP()
				if e != nil {
					return
				}
				for _, x := range list {
					switch x.(type) {
					case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
						p.mu.Lock()
						from := p.source
						p.mu.Unlock()
						if from != nil {
							from.refresh()
						}
					}
				}
			}
		}()
	}
	me.speaks = func() []*slot { return s.speaks(name, me) }
	for k := range me.sources {
		me.sources[k] = &source{kind: bk.CallKind(k)}
	}
	c.OnTrack(func(t *webrtc.TrackRemote, r *webrtc.RTPReceiver) {
		// The order in the offer says what it is.
		k, n := bk.CallSound, 0
		for _, x := range c.GetTransceivers() {
			if x.Direction() != webrtc.RTPTransceiverDirectionRecvonly || x.Kind() != t.Kind() {
				continue
			}
			if x.Receiver() == r {
				break
			}
			n++
		}
		if t.Kind() == webrtc.RTPCodecTypeVideo {
			k = bk.CallCamera + bk.CallKind(min(n, 1))
		}
		level := uint8(0)
		for _, x := range r.GetParameters().HeaderExtensions {
			if x.URI == levels {
				level = uint8(x.ID)
			}
		}
		me.sources[k].pump(me, t, level)
	})
	c.OnConnectionStateChange(func(now webrtc.PeerConnectionState) { s.moved(name, me, now) })
	if e := c.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); e != nil {
		return fail(errOffer)
	}
	answer, e := c.CreateAnswer(nil)
	if e != nil {
		return fail(errOffer)
	}
	ready := webrtc.GatheringCompletePromise(c)
	if e = c.SetLocalDescription(answer); e != nil {
		return fail(errOffer)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		return fail(ctx.Err())
	case <-time.After(5 * time.Second):
		return fail(errors.New("the server for calls does not know its own address"))
	}
	for _, t := range c.GetTransceivers() {
		if x := t.Sender(); x != nil {
			if p, ok := x.Track().(*place); ok {
				p.mid = t.Mid()
			}
		}
	}
	s.mu.Lock()
	r := s.rooms[name]
	if r == nil {
		r = &room{}
		s.rooms[name] = r
	}
	old := r.leave(id)
	if len(r.seats) >= bk.MostInCall {
		s.mu.Unlock()
		return fail(bk.ErrCallFull)
	}
	// Whoever comes back was counted before.
	if old == nil && !s.carries(r) {
		if len(r.seats) == 0 {
			delete(s.rooms, name)
		}
		s.mu.Unlock()
		return fail(bk.ErrCallsBusy)
	}
	for _, x := range r.seats {
		me.hear(x)
		x.hear(me)
	}
	r.seats = append(r.seats, me)
	r.settle()
	me.lost = time.AfterFunc(entering, func() { s.drop(name, me) })
	tell := r.others(nil)
	s.mu.Unlock()
	if old != nil {
		old.gone()
	}
	for _, f := range tell {
		f()
	}
	return c.LocalDescription().SDP, nil
}

// hear gives the picture of somebody else a place. The caller holds the server.
func (x *seat) hear(from *seat) {
	for _, p := range x.places[bk.CallCamera] {
		if p.from == nil {
			p.give(from, bk.CallCamera)
			break
		}
	}
}
func (x *seat) unhear(from *seat) {
	for k := range x.places {
		for _, p := range x.places[k] {
			if p.from == from {
				p.give(nil, bk.CallKind(k))
			}
		}
	}
}

// leave takes a seat out of a room. The caller holds the server.
func (r *room) leave(id string) *seat {
	i := slices.IndexFunc(r.seats, func(x *seat) bool { return x.id == id })
	if i < 0 {
		return nil
	}
	old := r.seats[i]
	r.seats = slices.Delete(r.seats, i, i+1)
	for _, x := range r.seats {
		x.unhear(old)
		old.unhear(x)
	}
	if r.shared == old {
		r.shared = nil
	}
	r.settle()
	return old
}
func (r *room) others(but *seat) (out []func()) {
	for _, x := range r.seats {
		if x != but {
			out = append(out, x.changed)
		}
	}
	return out
}

// Share shows the screen of a seat to everybody else, or no screen.
func (s *Server) Share(name, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.rooms[name]
	if r == nil {
		return
	}
	var from *seat
	for _, x := range r.seats {
		if x.id == id {
			from = x
		}
	}
	r.shared = from
	for _, x := range r.seats {
		for _, p := range x.places[bk.CallScreen] {
			to := from
			if x == from {
				to = nil
			}
			// Whoever sees the screen already goes on without a break.
			if p.from != to {
				p.give(to, bk.CallScreen)
			}
		}
	}
}

// Leave ends the connection of a seat.
func (s *Server) Leave(name, id string) {
	s.mu.Lock()
	r := s.rooms[name]
	if r == nil {
		s.mu.Unlock()
		return
	}
	old := r.leave(id)
	tell := r.others(nil)
	if len(r.seats) == 0 {
		delete(s.rooms, name)
	}
	s.mu.Unlock()
	if old == nil {
		return
	}
	old.gone()
	old.changed()
	for _, f := range tell {
		f()
	}
}

// drop is Leave for a connection that did not come, or not come back.
func (s *Server) drop(name string, x *seat) {
	s.mu.Lock()
	r := s.rooms[name]
	here := r != nil && slices.Contains(r.seats, x)
	s.mu.Unlock()
	if here {
		s.Leave(name, x.id)
	}
}

func (s *Server) moved(name string, x *seat, now webrtc.PeerConnectionState) {
	switch now {
	case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
		go s.drop(name, x)
	case webrtc.PeerConnectionStateConnected, webrtc.PeerConnectionStateDisconnected:
		s.mu.Lock()
		x.live = now == webrtc.PeerConnectionStateConnected
		if x.live {
			// What was sent on before did not arrive, so pictures start anew.
			for _, p := range slices.Concat(x.places[bk.CallCamera], x.places[bk.CallScreen]) {
				p.anew()
			}
		}
		if x.lost != nil {
			if x.live {
				x.lost.Stop()
			} else {
				x.lost.Reset(entering)
			}
		}
		s.mu.Unlock()
		x.changed()
	}
}

// Seats tells who is in a room, and what each place of one seat holds.
func (s *Server) Seats(name, id string) (seats []bk.CallSeat, places map[string]bk.CallPlace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	places = map[string]bk.CallPlace{}
	r := s.rooms[name]
	if r == nil {
		return
	}
	for _, x := range r.seats {
		seats = append(seats, bk.CallSeat{ID: x.id, Live: x.live})
		if x.id != id {
			continue
		}
		for k := range x.places {
			for _, p := range x.places[k] {
				if p.from != nil {
					places[p.mid] = bk.CallPlace{Seat: p.from.id, Kind: bk.CallKind(k)}
				}
			}
		}
	}
	return
}

// pump passes on what a browser sends, until it stops.
func (s *source) pump(me *seat, t *webrtc.TrackRemote, level uint8) {
	s.mu.Lock()
	if t.Kind() == webrtc.RTPCodecTypeVideo {
		s.ask = func() { _ = me.c.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(t.SSRC())}}) }
	}
	s.mu.Unlock()
	s.refresh()
	before := lead{}
	for {
		p, _, e := t.ReadRTP()
		if e != nil {
			return
		}
		s.came.Store(time.Now().UnixMilli())
		if s.kind == bk.CallSound {
			// A browser that does not say how loud it is counts when it sends more
			// than silence.
			loud := level == 0 && len(p.Payload) > 20
			if level > 0 {
				loud = s.hears(p.GetExtension(level))
			} else if loud {
				s.beat.Store(time.Now().UnixMilli())
			}
			before.follow(s, me, p, loud)
		}
		starts := t.Kind() == webrtc.RTPCodecTypeVideo && startsPicture(p.Payload)
		s.mu.Lock()
		to := s.to
		s.mu.Unlock()
		for _, x := range to {
			x.pass(s, p, starts)
		}
	}
}
