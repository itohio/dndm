package codec

import (
	"io"
	"sync/atomic"

	"fmt"
	"github.com/itohio/dndm/errors"
)

// FrameReader reads frames from a byte stream and, unlike ReadMessageLimit, survives
// bad bytes. This is the stub the tests are written against: it still fails on the first
// bad byte.
type FrameReader struct {
	max     int
	skipped atomic.Uint64
	resyncs atomic.Uint64
}

// NewFrameReader returns a FrameReader for bodies of at most maxBody bytes.
func NewFrameReader(maxBody int) (*FrameReader, error) {
	if maxBody < minFrameBody {
		return nil, fmt.Errorf("%w: frame body cap %d below %d", errors.ErrBadArgument, maxBody, minFrameBody)
	}
	return &FrameReader{max: maxBody}, nil
}

// Next returns the body of the next frame and its receive time.
func (r *FrameReader) Next(src io.Reader) ([]byte, uint64, error) {
	return ReadMessageLimit(src, r.max)
}

// Discard gives back a body that Next returned and the caller could not decode.
func (r *FrameReader) Discard(body []byte) { Release(body) }

// Skipped is the number of bytes dropped while resynchronising.
func (r *FrameReader) Skipped() uint64 { return r.skipped.Load() }

// Resyncs is the number of times the reader had to resynchronise.
func (r *FrameReader) Resyncs() uint64 { return r.resyncs.Load() }
