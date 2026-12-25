package binnenkern

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"
)

func bytesOf(n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(i * 7 / 3)
	}
	return out
}

// A sealed file is read from any place, and says so when somebody changed it.
func TestSealed(t *testing.T) {
	a := &Engine{opt: Options{Dir: t.TempDir()}}
	for _, size := range []int{1, sealedBlock - 1, sealedBlock, sealedBlock + 1, 3*sealedBlock + 77} {
		raw := bytesOf(size)
		w, name, key, e := a.createSealed()
		if e != nil {
			t.Fatal(e)
		}
		for rest := raw; len(rest) > 0; {
			n := min(100_001, len(rest))
			if _, e := w.Write(rest[:n]); e != nil {
				t.Fatal(e)
			}
			rest = rest[n:]
		}
		if e := w.Close(); e != nil {
			t.Fatal(e)
		}
		r, e := a.openSealed(name, key)
		if e != nil {
			t.Fatal(e)
		}
		got, e := io.ReadAll(io.NewSectionReader(r, 0, r.size))
		if e != nil || !bytes.Equal(got, raw) {
			t.Fatal(size, "came back as", len(got), e)
		}
		some := make([]byte, min(size, 9))
		if _, e := r.ReadAt(some, int64(size-len(some))); e != nil || !bytes.Equal(some, raw[size-len(some):]) {
			t.Error(size, "differs at its end", e)
		}
		if n, e := r.ReadAt(make([]byte, 5), int64(size)); n != 0 || e != io.EOF {
			t.Error("there is more after the end", n, e)
		}
		r.Close()
		path, _ := a.blobPath(name)
		file, _ := os.ReadFile(path)
		if size > 100 && bytes.Contains(file, raw[:50]) {
			t.Error("the file is not encrypted")
		}
		file[len(file)/2] ^= 1
		os.WriteFile(path, file, 0o600)
		r, _ = a.openSealed(name, key)
		if _, e := io.ReadAll(io.NewSectionReader(r, 0, r.size)); e == nil {
			t.Error("a changed file is accepted")
		}
		r.Close()
	}
}

// liveWebm is a recording as a browser writes it: nothing says how long it is.
func liveWebm(pictures bool, clusters int) []byte {
	open := func(id uint64) []byte {
		x := webmOpen(nil, id, 0)
		return append(x[:len(x)-8], 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff)
	}
	out := webmPut(nil, webmHead, webmPut(nil, 0x4282, []byte("webm")))
	out = append(out, open(webmSegment)...)
	out = webmPut(out, webmInfo, webmPut(nil, webmScale, webmNumberOf(1e6)))
	tracks := webmPut(nil, webmTrack, webmPut(webmPut(nil, webmNumber, []byte{1}), webmKind, []byte{2}))
	if pictures {
		tracks = webmPut(tracks, webmTrack, webmPut(webmPut(nil, webmNumber, []byte{2}), webmKind, []byte{1}))
	}
	out = webmPut(out, webmTracks, tracks)
	for i := range clusters {
		out = append(out, open(webmCluster)...)
		out = webmPut(out, webmTime, webmNumberOf(uint64(i*4000)))
		for j := range 4 {
			out = webmPut(out, webmSimple, append([]byte{0x81, byte(j * 1000 >> 8), byte(j * 1000 & 255), 0x80}, bytesOf(300)...))
			if pictures {
				key := byte(0)
				if j == 1 {
					key = 0x80
				}
				out = webmPut(out, webmSimple, append([]byte{0x82, byte(j * 1000 >> 8), byte(j * 1000 & 255), key}, bytesOf(900)...))
			}
		}
	}
	return out
}

func TestWebm(t *testing.T) {
	for _, pictures := range []bool{true, false} {
		raw := liveWebm(pictures, 5)
		w, e := readWebm(bytes.NewReader(raw), int64(len(raw)))
		if e != nil {
			t.Fatal(e)
		}
		if w.seconds() != 19 || len(w.parts) != 5 || len(w.cues) != 5 {
			t.Fatal(w.seconds(), len(w.parts), len(w.cues))
		}
		var out bytes.Buffer
		if e := w.writeTo(&out); e != nil {
			t.Fatal(e)
		}
		done := out.Bytes()
		again, e := readWebm(bytes.NewReader(done), int64(len(done)))
		if e != nil || again.seconds() != 19 || len(again.parts) != 5 {
			t.Fatal("the new file is not right", e)
		}
		// Each mark has to point at the head of its part, counted from the start
		// of what is in the segment.
		_, head, size, e := webmElement(bytes.NewReader(done), again.head[1], int64(len(done)))
		start := again.head[1] + head
		if e != nil || start+size != int64(len(done)) {
			t.Fatal("the segment has the wrong length", start, size, len(done), e)
		}
		marks := 0
		again.inside(start, int64(len(done)), func(id uint64, at, size int64) {
			if id != webmCues {
				return
			}
			again.inside(at, at+size, func(_ uint64, at, size int64) {
				again.inside(at, at+size, func(id uint64, at, size int64) {
					if id != 0xB7 {
						return
					}
					again.inside(at, at+size, func(id uint64, at, size int64) {
						if id == 0xF1 {
							if x, _, _, _ := webmElement(bytes.NewReader(done), start+int64(again.number(at, size)), int64(len(done))); x != webmCluster {
								t.Errorf("a mark points at %x", x)
							}
							marks++
						}
					})
				})
			})
		})
		if marks != 5 {
			t.Error(marks, "marks")
		}
		if want := uint64(1000); pictures && w.cues[0].time != want {
			t.Error("a mark is not at a whole picture", w.cues[0].time)
		}
		// Whatever is missing at the end, the rest can be played.
		for cut := len(raw) - 1; cut > 0; cut -= 13 {
			w, e := readWebm(bytes.NewReader(raw[:cut]), int64(cut))
			if e != nil {
				if !errors.Is(e, errWebm) {
					t.Fatal(cut, e)
				}
				continue
			}
			if e := w.writeTo(io.Discard); e != nil {
				t.Fatal(cut, e)
			}
		}
	}
	for _, raw := range [][]byte{nil, []byte("GIF89a"), bytesOf(5000), liveWebm(true, 0)} {
		if _, e := readWebm(bytes.NewReader(raw), int64(len(raw))); !errors.Is(e, errWebm) {
			t.Error("this is a recording:", len(raw), e)
		}
	}
}

func FuzzWebm(f *testing.F) {
	f.Add(liveWebm(true, 2))
	f.Add(liveWebm(false, 1))
	f.Fuzz(func(t *testing.T, raw []byte) {
		w, e := readWebm(bytes.NewReader(raw), int64(len(raw)))
		if e == nil {
			var out bytes.Buffer
			if e := w.writeTo(&out); e != nil {
				t.Fatal(e)
			}
		}
	})
}
