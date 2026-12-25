package calls

import (
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

// slot is a place in the connection of one person for what somebody else sends.
// All places are there from the start, so that nothing has to be agreed again
// when people come and go. To the browser it is one stream without a break:
// numbers and times go on when another person takes the place.
type slot struct {
	kind webrtc.RTPCodecType
	name string

	mu sync.Mutex
	// open is set when the connection is there. A picture that goes out before
	// is lost, and the ones after it would need it.
	open  bool
	out   webrtc.TrackLocalWriter
	ssrc  uint32
	codec uint8
	rate  uint32

	source *source
	// fresh is set until the first packet of a new source has gone out.
	fresh        bool
	started      bool
	number       uint16 // of the newest packet that went out
	stamp        uint32
	at           time.Time
	moveN, moveS uint32
	first        uint16 // of the source, older ones never go out
}

func (s *slot) ID() string                { return s.name }
func (s *slot) RID() string               { return "" }
func (s *slot) StreamID() string          { return s.name }
func (s *slot) Kind() webrtc.RTPCodecType { return s.kind }
func (s *slot) Unbind(webrtc.TrackLocalContext) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out = nil
	return nil
}
func (s *slot) Bind(c webrtc.TrackLocalContext) (webrtc.RTPCodecParameters, error) {
	for _, p := range c.CodecParameters() {
		if p.MimeType == mimeOf(s.kind) {
			s.mu.Lock()
			s.out, s.ssrc, s.codec, s.rate = c.WriteStream(), uint32(c.SSRC()), uint8(p.PayloadType), p.ClockRate
			from := s.source
			s.mu.Unlock()
			if from != nil {
				from.refresh()
			}
			return p, nil
		}
	}
	return webrtc.RTPCodecParameters{}, webrtc.ErrUnsupportedCodec
}

// play gives the place to another source, or to none.
func (s *slot) play(from *source) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.source != from {
		s.source, s.fresh = from, true
	}
}

// anew waits for a whole picture and asks for one, as soon as there is a
// connection.
func (s *slot) anew() {
	s.mu.Lock()
	s.fresh, s.open = true, true
	from := s.source
	s.mu.Unlock()
	if from != nil {
		from.refresh()
	}
}

// pass sends a packet on. A picture can only start with a whole one.
func (s *slot) pass(from *source, p *rtp.Packet, starts bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.out == nil || s.source != from || s.kind == webrtc.RTPCodecTypeVideo && !s.open {
		return
	}
	now := time.Now()
	if s.fresh {
		if s.kind == webrtc.RTPCodecTypeVideo && !starts {
			return
		}
		next, stamp := uint16(1), p.Timestamp
		if s.started {
			next = s.number + 1
			stamp = s.stamp + max(1, uint32(now.Sub(s.at).Seconds()*float64(s.rate)))
		}
		s.moveN, s.moveS = uint32(next-p.SequenceNumber), stamp-p.Timestamp
		s.first, s.fresh = p.SequenceNumber, false
		s.number, s.stamp, s.started = next-1, stamp, true
	}
	if int16(p.SequenceNumber-s.first) < 0 {
		return
	}
	h := rtp.Header{Version: 2, Marker: p.Marker, PayloadType: s.codec, SSRC: s.ssrc,
		SequenceNumber: p.SequenceNumber + uint16(s.moveN), Timestamp: p.Timestamp + s.moveS}
	if int16(h.SequenceNumber-s.number) > 0 {
		s.number, s.stamp, s.at = h.SequenceNumber, h.Timestamp, now
		// The start moves along, so that the numbers can go round.
		if p.SequenceNumber-s.first > 1<<14 {
			s.first = p.SequenceNumber - 1<<13
		}
	}
	// A browser that is gone is noticed by its connection.
	_, _ = s.out.WriteRTP(&h, p.Payload)
}

// startsPicture tells whether a VP8 packet begins a picture that needs no
// earlier one (RFC 7741).
func startsPicture(b []byte) bool {
	if len(b) < 1 {
		return false
	}
	begins := b[0]&0x10 != 0 && b[0]&0x07 == 0
	n := 1
	if b[0]&0x80 != 0 {
		if len(b) < 2 {
			return false
		}
		x := b[1]
		n++
		if x&0x80 != 0 {
			if len(b) <= n {
				return false
			}
			if b[n]&0x80 != 0 {
				n++
			}
			n++
		}
		if x&0x40 != 0 {
			n++
		}
		if x&0x30 != 0 {
			n++
		}
	}
	return begins && len(b) > n && b[n]&0x01 == 0
}
