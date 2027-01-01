package calls

import (
	"cmp"
	"runtime"
	"slices"
	"time"

	"github.com/pion/rtp"

	bk "github.com/ckluis/binnenkern/framework"
)

const (
	// pausing is how long somebody has to be quiet before another person can
	// take the place of their sound.
	pausing = time.Second
	// again is how often somebody who speaks and has no place asks for one.
	again = 200 * time.Millisecond
	// leading is how many packets before the first loud one go along, so that a
	// word keeps its beginning: a tenth of a second.
	leading = 5
	// resends is how many packets of each place are kept to send them again. It
	// is a second of a screen, and more of a camera.
	resends = 256

	// A server carries this many packets a second for each processor, and never
	// more than mostLoad unless Options says so.
	loadEach = 40_000
	mostLoad = 120_000
)

// crowd tells whether only those who spoke last are heard.
func (r *room) crowd() bool { return len(r.seats) > bk.MostAllHeard }

// voices are the places with sound that are in use.
func (x *seat) voices() (n int) {
	for _, p := range x.places[bk.CallSound] {
		if p.from != nil {
			n++
		}
	}
	return
}
func (x *seat) has(from *seat, k bk.CallKind) bool {
	return slices.ContainsFunc(x.places[k], func(p *place) bool { return p.from == from })
}
func (p *place) give(from *seat, k bk.CallKind) {
	if p.from != nil {
		p.from.sources[k].starve(&p.slot)
	}
	if p.from = from; from != nil {
		from.sources[k].feed(&p.slot)
	}
}

// settle follows a call that grows past the number in which everybody is heard,
// or gets smaller again. The caller holds the server.
func (r *room) settle() {
	crowd := r.crowd()
	recent := slices.Clone(r.seats)
	slices.SortStableFunc(recent, func(a, b *seat) int { return cmp.Compare(b.heard(), a.heard()) })
	for _, me := range r.seats {
		me.crowd.Store(crowd)
		if crowd {
			n := 0
			for _, x := range recent {
				if me.has(x, bk.CallSound) {
					if n++; n > bk.MostHeard {
						me.unhearSound(x)
					}
				}
			}
		}
		for _, x := range recent {
			if x != me && !me.has(x, bk.CallSound) {
				me.hearSound(x, crowd)
			}
		}
	}
}
func (x *seat) unhearSound(from *seat) {
	for _, p := range x.places[bk.CallSound] {
		if p.from == from {
			p.give(nil, bk.CallSound)
		}
	}
}

// hearSound uses a place that is free.
func (x *seat) hearSound(from *seat, crowd bool) {
	if crowd && x.voices() >= bk.MostHeard {
		return
	}
	for _, p := range x.places[bk.CallSound] {
		if p.from == nil {
			p.give(from, bk.CallSound)
			return
		}
	}
}

// speaks gives somebody who begins to speak in a large call a place with
// everybody who has none for them. It happens with the first loud packet and
// returns the places that are new.
func (s *Server) speaks(name string, x *seat) (fed []*slot) {
	now := time.Now().UnixMilli()
	var tell []func()
	s.mu.Lock()
	r := s.rooms[name]
	if r == nil || !r.crowd() || !slices.Contains(r.seats, x) {
		s.mu.Unlock()
		return nil
	}
	for _, me := range r.seats {
		if me == x || me.has(x, bk.CallSound) {
			continue
		}
		var to *place
		full := me.voices() >= bk.MostHeard
		for _, p := range me.places[bk.CallSound] {
			if p.from == nil {
				if !full {
					to = p
					break
				}
			} else if to == nil || p.from.heard() < to.from.heard() {
				to = p
			}
		}
		if to == nil || to.from != nil && now-to.from.heard() < pausing.Milliseconds() {
			continue
		}
		to.give(x, bk.CallSound)
		fed, tell = append(fed, &to.slot), append(tell, me.changed)
	}
	s.mu.Unlock()
	// The browsers hear the sound already, and learn whose it is.
	go func() {
		for _, f := range tell {
			f()
		}
	}()
	return
}

// lead is the last moment of somebody's sound.
type lead struct {
	kept []*rtp.Packet
	last int64 // when it was loud, in milliseconds
	next int64 // when a place may be asked for again
}

// follow lets the sound of somebody in a large call take a place, and sends the
// moment before along.
func (l *lead) follow(s *source, me *seat, p *rtp.Packet, loud bool) {
	if !me.crowd.Load() {
		l.kept = l.kept[:0]
		return
	}
	now := time.Now().UnixMilli()
	if loud {
		if now >= l.next || now-l.last > again.Milliseconds() {
			l.next = now + again.Milliseconds()
			for _, x := range me.speaks() {
				for _, old := range l.kept {
					x.pass(s, old, false)
				}
			}
		}
		l.last = now
	}
	if len(l.kept) == leading {
		l.kept = slices.Delete(l.kept, 0, 1)
	}
	l.kept = append(l.kept, p)
}

// load is about what a room sends at most, as long as the same cameras are on:
// packets and kilobits a second. Of those who are still connecting as many have
// a camera as of the others, and the next one has.
func (r *room) load(more int, now time.Time) (packets, kilobits int) {
	// Nobody calls alone, so the second person is counted from the start.
	n, cameras, coming := max(2, len(r.seats)+more), 0, 0
	for _, x := range r.seats {
		if !x.live {
			coming++
		} else if x.films(now) {
			cameras++
		}
	}
	if live := len(r.seats) - coming; live > 0 {
		coming = (coming*cameras + live - 1) / live
	}
	cameras += coming + more
	heard := n - 1
	if n > bk.MostAllHeard {
		heard = bk.MostHeard
	}
	each, wide := 50, 350 // as fillLines in call.js sets it
	if n < 3 {
		each, wide = 170, 1600
	} else if n < 5 {
		each, wide = 90, 750
	}
	seen := min(cameras, n-1, bk.MostPictures)
	packets, kilobits = n*(heard*50+seen*each), n*(heard*50+seen*wide)
	if r.shared != nil {
		packets, kilobits = packets+n*240, kilobits+n*2100
	}
	return
}

// carries tells whether the server can take one more person into a room. The
// caller holds it.
func (s *Server) carries(into *room) bool {
	now := time.Now()
	packets, kilobits := into.load(1, now)
	for _, r := range s.rooms {
		if r != into {
			p, k := r.load(0, now)
			packets, kilobits = packets+p, kilobits+k
		}
	}
	return packets <= s.most && (s.line == 0 || kilobits <= s.line*1000)
}

func usualLoad() int { return min(loadEach*runtime.GOMAXPROCS(0), mostLoad) }
