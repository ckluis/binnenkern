package binnenkern

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// A browser writes a recording as it goes, so its file says neither how long it
// is nor where a minute begins, and a player cannot jump in it. This writes the
// same sound and pictures anew with both (RFC 9559). Nothing is decoded.

const (
	webmHead     = 0x1A45DFA3
	webmSegment  = 0x18538067
	webmInfo     = 0x1549A966
	webmScale    = 0x2AD7B1
	webmTracks   = 0x1654AE6B
	webmTrack    = 0xAE
	webmNumber   = 0xD7
	webmKind     = 0x83
	webmCluster  = 0x1F43B675
	webmTime     = 0xE7
	webmSimple   = 0xA3
	webmGroup    = 0xA0
	webmBlock    = 0xA1
	webmEarlier  = 0xFB
	webmCues     = 0x1C53BB6B
	webmTags     = 0x1254C367
	webmSeek     = 0x114D9B74
	webmChapters = 0x1043A770
	webmAttached = 0x1941A469
)

var errWebm = errors.New("this is not a recording")

type webmCue struct {
	time  uint64
	track uint64
	part  int
}
type webm struct {
	in     io.ReaderAt
	size   int64
	head   [2]int64 // from and to in the source
	tracks [2]int64
	parts  [][2]int64 // what is in each cluster
	cues   []webmCue
	scale  uint64 // nanoseconds
	first  uint64
	last   uint64
	any    bool
}

// webmElement reads what an element is, how long its head is and how long what
// is in it is, or -1 when it does not say.
func webmElement(in io.ReaderAt, at, end int64) (id uint64, head, size int64, e error) {
	var b [12]byte
	n, e := in.ReadAt(b[:min(12, max(0, end-at))], at)
	if n < 2 {
		if e == nil {
			e = io.EOF
		}
		return 0, 0, 0, e
	}
	if e != nil && e != io.EOF {
		return 0, 0, 0, e
	}
	long := func(from int) (value uint64, length int) {
		length = 1
		for mark := byte(0x80); length <= 8 && b[from]&mark == 0; mark >>= 1 {
			length++
		}
		if length > 8 || from+length >= n+1 {
			return 0, 0
		}
		for i := range length {
			value = value<<8 | uint64(b[from+i])
		}
		return
	}
	id, i := long(0)
	if i == 0 || i > 4 || i >= n {
		return 0, 0, 0, errWebm
	}
	v, j := long(i)
	if j == 0 {
		return 0, 0, 0, io.EOF
	}
	v &= 1<<(7*j) - 1
	if v == 1<<(7*j)-1 {
		return id, int64(i + j), -1, nil
	}
	if v > math.MaxInt64/2 {
		return 0, 0, 0, errWebm
	}
	return id, int64(i + j), int64(v), nil
}
func (w *webm) number(at, size int64) (v uint64) {
	if size > 8 {
		return 0
	}
	b := make([]byte, size)
	if _, e := w.in.ReadAt(b, at); e != nil && e != io.EOF {
		return 0
	}
	for _, x := range b {
		v = v<<8 | uint64(x)
	}
	return
}

// readWebm looks through a recording. One that ends in the middle is good up to
// the last whole piece.
func readWebm(in io.ReaderAt, size int64) (*webm, error) {
	w := &webm{in: in, size: size, scale: 1e6}
	id, head, long, e := webmElement(in, 0, size)
	if e != nil || id != webmHead || long < 0 {
		return nil, errWebm
	}
	w.head = [2]int64{0, head + long}
	at := w.head[1]
	id, head, _, e = webmElement(in, at, size)
	if e != nil || id != webmSegment {
		return nil, errWebm
	}
	at += head
	pictures := uint64(0)
	for at < size {
		id, head, long, e = webmElement(in, at, size)
		if e != nil {
			break
		}
		from := at + head
		if id == webmCluster {
			end := size
			if long >= 0 {
				end = min(size, from+long)
			}
			if at, e = w.cluster(from, end, pictures); e != nil {
				return nil, e
			}
			if long >= 0 && at >= end {
				at = end
			}
			continue
		}
		if long < 0 || from+long > size {
			break
		}
		switch id {
		case webmInfo:
			w.inside(from, from+long, func(id uint64, at, size int64) {
				if id == webmScale {
					w.scale = max(1, w.number(at, size))
				}
			})
		case webmTracks:
			w.tracks = [2]int64{at, from + long}
			w.inside(from, from+long, func(id uint64, at, size int64) {
				if id != webmTrack {
					return
				}
				number, kind := uint64(0), uint64(0)
				w.inside(at, at+size, func(id uint64, at, size int64) {
					switch id {
					case webmNumber:
						number = w.number(at, size)
					case webmKind:
						kind = w.number(at, size)
					}
				})
				if kind == 1 && pictures == 0 {
					pictures = number
				}
			})
		}
		at = from + long
	}
	if w.tracks[1] == 0 || !w.any {
		return nil, errWebm
	}
	return w, nil
}

func (w *webm) inside(at, end int64, see func(id uint64, at, size int64)) {
	for at < end {
		id, head, size, e := webmElement(w.in, at, end)
		if e != nil || size < 0 || at+head+size > end {
			return
		}
		see(id, at+head, size)
		at += head + size
	}
}

// cluster notes the pieces of one part, and gives the place after it.
func (w *webm) cluster(at, end int64, pictures uint64) (int64, error) {
	from, time, noted, any := at, uint64(0), false, false
	for at < end {
		id, head, size, e := webmElement(w.in, at, end)
		if e == errWebm {
			return 0, e
		}
		if e != nil {
			if any {
				w.parts = append(w.parts, [2]int64{from, at})
			}
			return w.size, nil
		}
		stop := false
		switch id {
		case webmCluster, webmCues, webmTags, webmInfo, webmTracks, webmSeek, webmChapters, webmAttached:
			stop = true // The next part, when this one did not say how long it is.
		}
		if stop {
			break
		}
		if size < 0 {
			return 0, errWebm
		}
		if at+head+size > end {
			// The end of the file is missing.
			if any {
				w.parts = append(w.parts, [2]int64{from, at})
			}
			return w.size, nil
		}
		block, whole := int64(0), false
		switch id {
		case webmTime:
			time = w.number(at+head, size)
		case webmSimple:
			block = at + head
		case webmGroup:
			whole = true
			w.inside(at+head, at+head+size, func(id uint64, at, _ int64) {
				switch id {
				case webmBlock:
					block = at
				case webmEarlier:
					whole = false
				}
			})
		}
		if block > 0 {
			var b [12]byte
			if n, _ := w.in.ReadAt(b[:], block); n < 5 {
				return 0, errWebm
			}
			track, i := uint64(b[0]&0x7f), 1
			if b[0]&0x80 == 0 {
				track, i = uint64(b[0]&0x3f)<<8|uint64(b[1]), 2
			}
			now := int64(time) + int64(int16(binary.BigEndian.Uint16(b[i:])))
			when := uint64(max(0, now))
			if id == webmSimple {
				whole = b[i+2]&0x80 != 0
			}
			if !w.any || when < w.first {
				w.first = when
			}
			w.any, any, w.last = true, true, max(w.last, when)
			if !noted && (pictures == 0 || track == pictures && whole) {
				w.cues, noted = append(w.cues, webmCue{when, track, len(w.parts)}), true
			}
		}
		at += head + size
	}
	if any {
		w.parts = append(w.parts, [2]int64{from, at})
	}
	return at, nil
}

// seconds tells how long the recording is.
func (w *webm) seconds() float64 { return float64(w.last) * float64(w.scale) / 1e9 }

func webmPut(out []byte, id uint64, body []byte) []byte {
	out = webmOpen(out, id, int64(len(body)))
	return append(out, body...)
}

// webmOpen writes the head of an element, always with eight bytes for its size.
func webmOpen(out []byte, id uint64, size int64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], id)
	i := 0
	for b[i] == 0 {
		i++
	}
	out = append(out, b[i:]...)
	return binary.BigEndian.AppendUint64(out, 1<<56|uint64(size))
}
func webmNumberOf(v uint64) []byte { return binary.BigEndian.AppendUint64(nil, v) }

// writeTo writes the recording so that a player can jump in it.
func (w *webm) writeTo(out io.Writer) error {
	info := webmPut(nil, webmScale, webmNumberOf(w.scale))
	info = webmPut(info, 0x4489, binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(w.last))))
	info = webmPut(info, 0x4D80, []byte("Binnenkern"))
	info = webmPut(info, 0x5741, []byte("Binnenkern"))
	info = webmPut(nil, webmInfo, info)
	const clusterHead = 4 + 8
	start := func(places []int64) []byte {
		var list []byte
		for _, c := range w.cues {
			to := webmPut(nil, 0xF7, webmNumberOf(c.track))
			to = webmPut(to, 0xF1, webmNumberOf(uint64(places[c.part])))
			point := webmPut(nil, 0xB3, webmNumberOf(c.time))
			list = webmPut(list, 0xBB, webmPut(point, 0xB7, to))
		}
		if len(list) == 0 {
			return nil
		}
		return webmPut(nil, webmCues, list)
	}
	// All numbers are equally long, so the first try has the right length.
	places := make([]int64, len(w.parts))
	at := int64(len(info)) + w.tracks[1] - w.tracks[0] + int64(len(start(places)))
	for i, p := range w.parts {
		places[i] = at
		at += clusterHead + p[1] - p[0]
	}
	copyPart := func(p [2]int64) error {
		_, e := io.Copy(out, io.NewSectionReader(w.in, p[0], p[1]-p[0]))
		return e
	}
	if e := copyPart(w.head); e != nil {
		return e
	}
	if _, e := out.Write(append(webmOpen(nil, webmSegment, at), info...)); e != nil {
		return e
	}
	if e := copyPart(w.tracks); e != nil {
		return e
	}
	if _, e := out.Write(start(places)); e != nil {
		return e
	}
	for _, p := range w.parts {
		if _, e := out.Write(webmOpen(nil, webmCluster, p[1]-p[0])); e != nil {
			return e
		}
		if e := copyPart(p); e != nil {
			return e
		}
	}
	return nil
}
