// Package calls passes sound and pictures on between the browsers of people in
// a call. Each browser has one connection with this server, sends its own sound
// and picture once, and gets those of the others.
//
// Pion does the connections and the encryption. Nothing outside this package
// knows about it: the rest of the framework uses framework.CallServer.
package calls

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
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
}

// Server holds the calls that go on.
type Server struct {
	api   *webrtc.API
	relay *relay
	close []func() error

	mu    sync.Mutex
	rooms map[string]*room
}

type room struct {
	seats []*seat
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
	s := &Server{rooms: map[string]*room{}}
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
	// Lost packets are asked for and sent again, and browsers hear how much of
	// what they send arrives, so that they send less over a slow line.
	i := &interceptor.Registry{}
	if e := errors.Join(webrtc.ConfigureNack(m, i), webrtc.ConfigureRTCPReports(i), webrtc.ConfigureTWCCSender(m, i)); e != nil {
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
	udp, x := ice.NewMultiUDPMuxFromPort(o.Port, ice.UDPMuxFromPortWithLoopback(), ice.UDPMuxFromPortWithReadBufferSize(4<<20), ice.UDPMuxFromPortWithWriteBufferSize(4<<20), ice.UDPMuxFromPortWithLogger(quiet.NewLogger("ice")))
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
	if !slices.Equal(sends, []string{"audio", "video", "video"}) || len(places) < 2 || len(places) > 2*bk.MostInCall || places[len(places)-1] != "video" {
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
		me.sources[k].pump(c, t)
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
	for _, x := range r.seats {
		me.hear(x)
		x.hear(me)
	}
	r.seats = append(r.seats, me)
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

// hear gives the streams of somebody else a place. The caller holds the server.
func (x *seat) hear(from *seat) {
	for k := range x.places {
		for _, p := range x.places[k] {
			if p.from == nil && bk.CallKind(k) != bk.CallScreen {
				p.from = from
				from.sources[k].feed(&p.slot)
				break
			}
		}
	}
}
func (x *seat) unhear(from *seat) {
	for k := range x.places {
		for _, p := range x.places[k] {
			if p.from == from {
				p.from = nil
				from.sources[k].starve(&p.slot)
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
	for _, x := range r.seats {
		for _, p := range x.places[bk.CallScreen] {
			if p.from != nil {
				p.from.sources[bk.CallScreen].starve(&p.slot)
				p.from = nil
			}
			if from != nil && from != x {
				p.from = from
				from.sources[bk.CallScreen].feed(&p.slot)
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
func (s *source) pump(c *webrtc.PeerConnection, t *webrtc.TrackRemote) {
	s.mu.Lock()
	if t.Kind() == webrtc.RTPCodecTypeVideo {
		s.ask = func() { _ = c.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(t.SSRC())}}) }
	}
	s.mu.Unlock()
	s.refresh()
	for {
		p, _, e := t.ReadRTP()
		if e != nil {
			return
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
