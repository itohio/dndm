package codec

import (
	"encoding/binary"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/itohio/dndm/errors"
)

// preambleSize is the part of the preamble the reader needs before it knows a body's
// length: the magic number and the body length.
const preambleSize = 4 + 4

// magicBytes is MagicNumber as it appears on the wire.
var magicBytes = binary.BigEndian.AppendUint32(nil, MagicNumber)

// FrameReader reads frames from a byte stream and survives bad bytes, which
// ReadMessageLimit does not: a bad magic, a body length outside the limits, input that
// ends inside a frame, or (through Discard) a body the caller cannot decode. It drops
// the bytes up to the next place a preamble could start and goes on, so one flipped byte
// on a UART costs that frame, not the connection.
//
// The format has no delimiter, so resynchronising is a search for the magic number. It
// can mistake bytes inside a frame body for a frame start; the decode of such a false
// frame fails and the search goes on from the byte after it, so the cost is bounded by
// the bytes read and no byte is looked at more than a few times.
//
// Bytes the reader has read but not yet used (after a resynchronisation, or after a read
// error in the middle of a frame) are kept in the reader and used before src is read
// again, so a FrameReader belongs to one stream and src may differ between calls. It is
// not safe for concurrent use.
//
// Clean input costs one pooled buffer per frame, as in ReadMessageLimit. Searching costs
// no allocation per byte; a resynchronisation that must join pushed-back bytes with
// others takes one pooled buffer.
type FrameReader struct {
	max int

	// Pushed-back bytes, used before src: buf[lo:hi]. A pooled buf goes back to the pool
	// when it is used up.
	buf    []byte
	lo, hi int
	pooled bool
	small  [preambleSize]byte // backs buf for a few pushed-back bytes

	pre [preambleSize]byte // preamble of the frame Next returned last

	skipped atomic.Uint64
	resyncs atomic.Uint64
}

// NewFrameReader returns a FrameReader that accepts bodies of at most maxBody bytes. A
// maxBody below the smallest valid body (8) returns errors.ErrBadArgument.
func NewFrameReader(maxBody int) (*FrameReader, error) {
	if maxBody < minFrameBody {
		return nil, fmt.Errorf("%w: frame body cap %d below %d", errors.ErrBadArgument, maxBody, minFrameBody)
	}
	return &FrameReader{max: maxBody}, nil
}

// Skipped is the number of bytes dropped while resynchronising: noise between frames, and
// frames that did not decode. A frame cut short by the end of input counts too.
func (r *FrameReader) Skipped() uint64 { return r.skipped.Load() }

// Resyncs is the number of times the reader had to search for a preamble.
func (r *FrameReader) Resyncs() uint64 { return r.resyncs.Load() }

// Next returns the body of the next frame (header length, header, message length,
// message) in a pooled buffer that the caller must Release or Discard, and the local
// receive time in Unix nanoseconds.
//
// Bad bytes before or inside a frame are dropped and counted; they are not errors. Input
// that ends, cleanly or inside a frame, returns io.EOF (the cut frame is counted). Any
// other error comes from src: the bytes read so far are kept, so calling Next again
// continues the same frame.
func (r *FrameReader) Next(src io.Reader) ([]byte, uint64, error) {
	for {
		var w [preambleSize]byte
		n, err := r.fill(src, w[:])
		if err != nil {
			if isEnd(err) {
				if n > 0 {
					r.drop(n)
				}
				return nil, 0, io.EOF
			}
			r.pushFront(w[:n], nil, nil, 0)
			return nil, 0, err
		}
		now := uint64(time.Now().UnixNano())
		size := uint64(binary.BigEndian.Uint32(w[4:]))
		if binary.BigEndian.Uint32(w[:]) != MagicNumber || size < minFrameBody || size > uint64(r.max) {
			r.resync(w, nil, nil)
			continue
		}
		body := buffers.Get(int(size))
		n, err = r.fill(src, body)
		switch {
		case err == nil:
			r.pre = w
			return body, now, nil
		case isEnd(err):
			r.resync(w, body[:n], body)
		default:
			r.pushFront(w[:], body[:n], nil, 0)
			buffers.Put(body)
			return nil, 0, err
		}
	}
}

// Discard gives back a body that Next returned and the caller could not decode (the
// error wraps errors.ErrBadFrame). The frame is dropped and counted, and reading goes on
// from the first place a preamble could start after the frame's first byte, which may be
// inside this body. Discard releases body.
func (r *FrameReader) Discard(body []byte) {
	r.resync(r.pre, body, body)
}

// fill reads len(p) bytes, from the pushed-back bytes first. A short read returns the
// bytes it got and an error: io.EOF or io.ErrUnexpectedEOF at the end of input.
func (r *FrameReader) fill(src io.Reader, p []byte) (int, error) {
	n := copy(p, r.buf[r.lo:r.hi])
	r.lo += n
	r.release()
	if n == len(p) {
		return n, nil
	}
	m, err := io.ReadFull(src, p[n:])
	return n + m, err
}

// release gives a used-up pushed-back buffer back to the pool.
func (r *FrameReader) release() {
	if r.lo < r.hi {
		return
	}
	if r.pooled {
		buffers.Put(r.buf)
	}
	r.buf, r.lo, r.hi, r.pooled = nil, 0, 0, false
}

func isEnd(err error) bool { return err == io.EOF || err == io.ErrUnexpectedEOF }

func (r *FrameReader) drop(n int) {
	r.skipped.Add(uint64(n))
	r.resyncs.Add(1)
}

// resync drops the frame that began with preamble w, whose body so far is tail (a
// suffix of owner, a pooled buffer, or nil), and pushes back what may start a frame:
// the first place after w's first byte where the magic number, or a prefix of it at the
// end of the bytes, could begin. It takes ownership of owner.
func (r *FrameReader) resync(w [preambleSize]byte, tail, owner []byte) {
	var lead []byte
	var lo int
	if j := candidate(w[:], 1); j < len(w) {
		lead = w[j:]
		r.drop(j)
	} else {
		lo = candidate(tail, 0)
		r.drop(len(w) + lo)
		tail = tail[lo:]
	}
	r.pushFront(lead, tail, owner, lo)
}

// candidate returns the first index at or after from where b could start the magic
// number (all of it, or the part of it that b has), or len(b) if there is none.
func candidate(b []byte, from int) int {
	for i := from; i < len(b); i++ {
		k := min(len(b)-i, len(magicBytes))
		if string(b[i:i+k]) == string(magicBytes[:k]) {
			return i
		}
	}
	return len(b)
}

// pushFront puts lead, then tail, in front of the pushed-back bytes. With a non-nil
// owner, a pooled buffer the reader now owns, tail is owner[lo:lo+len(tail)] and is kept
// in place; with a nil owner, tail is copied.
func (r *FrameReader) pushFront(lead, tail, owner []byte, lo int) {
	old := r.buf[r.lo:r.hi]
	switch {
	case len(tail) == 0:
		if owner != nil {
			buffers.Put(owner)
		}
		switch {
		case len(lead) == 0:
		case len(old) == 0:
			r.release()
			r.buf, r.lo, r.hi = r.small[:], 0, copy(r.small[:], lead)
		case r.lo >= len(lead):
			r.lo -= len(lead)
			copy(r.buf[r.lo:], lead)
		default:
			r.join(lead, nil, old)
		}
	case len(lead) == 0 && len(old) == 0 && owner != nil:
		r.release()
		r.buf, r.lo, r.hi, r.pooled = owner, lo, lo+len(tail), true
	default:
		r.join(lead, tail, old)
		if owner != nil {
			buffers.Put(owner)
		}
	}
}

// join makes lead+tail+old the pushed-back bytes in one pooled buffer.
func (r *FrameReader) join(lead, tail, old []byte) {
	nb := buffers.Get(len(lead) + len(tail) + len(old))
	n := copy(nb, lead)
	n += copy(nb[n:], tail)
	copy(nb[n:], old)
	r.release()
	r.buf, r.lo, r.hi, r.pooled = nb, 0, len(nb), true
}
