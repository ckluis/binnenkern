package binnenkern

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// A long file is sealed in blocks, so that it can grow, and be read from any
// place, without having all of it in memory. A block knows its file and its
// number, so blocks cannot change places.

const (
	sealedBlock = 256 << 10
	sealedMore  = 12 + 16 // the nonce and the tag of a block
)

type sealedWriter struct {
	f    *os.File
	box  cipher.AEAD
	name string
	buf  []byte
	n    int
	size int64
}

func sealedName(name string, n int) []byte { return fmt.Appendf(nil, "%s\x00%d", name, n) }

// createSealed makes a new file beside the contents of other files.
func (a *Engine) createSealed() (w *sealedWriter, name, key string, e error) {
	id, secret := make([]byte, 16), make([]byte, 32)
	rand.Read(id)
	rand.Read(secret)
	name, key = hex.EncodeToString(id), base64.StdEncoding.EncodeToString(secret)
	path, e := a.blobPath(name)
	if e != nil {
		return nil, "", "", e
	}
	box, e := sealer(key)
	if e != nil {
		return nil, "", "", e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return nil, "", "", fmt.Errorf("the directory for files cannot be written")
	}
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, "", "", fmt.Errorf("the file could not be stored")
	}
	return &sealedWriter{f: f, box: box, name: name}, name, key, nil
}

func (w *sealedWriter) block(raw []byte) error {
	_, e := w.f.Write(w.box.Seal(nil, nil, raw, sealedName(w.name, w.n)))
	w.n++
	return e
}
func (w *sealedWriter) Write(p []byte) (int, error) {
	w.size += int64(len(p))
	w.buf = append(w.buf, p...)
	at := 0
	for ; len(w.buf)-at >= sealedBlock; at += sealedBlock {
		if e := w.block(w.buf[at : at+sealedBlock]); e != nil {
			return 0, e
		}
	}
	w.buf = append(w.buf[:0], w.buf[at:]...)
	return len(p), nil
}

// Close writes the last block, which is shorter than the others.
func (w *sealedWriter) Close() (e error) {
	if len(w.buf) > 0 {
		e = w.block(w.buf)
	}
	return errors.Join(e, w.f.Sync(), w.f.Close())
}

type sealedReader struct {
	f    *os.File
	box  cipher.AEAD
	name string
	size int64
	at   int64 // the block in open, or -1
	open []byte
}

func (a *Engine) openSealed(name, key string) (*sealedReader, error) {
	path, e := a.blobPath(name)
	if e != nil {
		return nil, e
	}
	box, e := sealer(key)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, fmt.Errorf("the contents of this file are missing")
	}
	info, e := f.Stat()
	if e != nil {
		f.Close()
		return nil, e
	}
	const whole = sealedBlock + sealedMore
	size := info.Size() / whole * sealedBlock
	// Less than a nonce and a tag is what a server left that stopped.
	if rest := info.Size() % whole; rest > sealedMore {
		size += rest - sealedMore
	}
	return &sealedReader{f: f, box: box, name: name, size: size, at: -1}, nil
}
func (r *sealedReader) Close() error { return r.f.Close() }

// ReadAt is for one reader at a time.
func (r *sealedReader) ReadAt(p []byte, off int64) (n int, e error) {
	for n < len(p) {
		if off >= r.size {
			return n, io.EOF
		}
		if at := off / sealedBlock; at != r.at {
			long := min(sealedBlock, r.size-at*sealedBlock) + sealedMore
			raw := make([]byte, long)
			if _, e := r.f.ReadAt(raw, at*(sealedBlock+sealedMore)); e != nil {
				return n, fmt.Errorf("the contents of this file are damaged")
			}
			open, e := r.box.Open(raw[:0:0], nil, raw, sealedName(r.name, int(at)))
			if e != nil {
				return n, fmt.Errorf("the contents of this file are damaged")
			}
			r.at, r.open = at, open
		}
		k := copy(p[n:], r.open[off%sealedBlock:])
		n += k
		off += int64(k)
	}
	return n, nil
}
