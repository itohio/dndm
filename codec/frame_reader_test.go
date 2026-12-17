package codec

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readTexts reads every frame from src the way a stream does: a body that does not decode
// is handed back with Discard and reading carries on. It returns the Foo texts in order.
func readTexts(t testing.TB, fr *FrameReader, src io.Reader, interests map[string]dndm.Route) []string {
	t.Helper()
	var texts []string
	for i := 0; i < 1000; i++ {
		buf, _, err := fr.Next(src)
		if err == io.EOF {
			return texts
		}
		require.NoError(t, err, "the reader stopped after %v", texts)
		_, msg, err := DecodeMessage(buf, interests)
		if err != nil {
			require.ErrorIs(t, err, errors.ErrBadFrame)
			fr.Discard(buf)
			continue
		}
		texts = append(texts, msg.(interface{ GetText() string }).GetText())
		Release(buf)
	}
	t.Fatalf("no end of input after 1000 frames, got %v", texts)
	return nil
}

func newFR(t testing.TB) *FrameReader {
	fr, err := NewFrameReader(DefaultMaxFrameSize)
	require.NoError(t, err)
	return fr
}

// badInner is a frame whose preamble is valid but whose body is not: the header length
// points far past the end. A serial link flips such a frame with one corrupted byte.
func badInner() []byte {
	b := preamble(12)
	b = binary.BigEndian.AppendUint32(b, 0xFFFF)
	return append(b, make([]byte, 8)...)
}

// garbage that a UART produces, with the number of bytes a resynchronising reader must
// drop for it. None of it may contain a frame.
func garbageCases() map[string]struct {
	bytes   []byte
	dropped int
} {
	magic := binary.BigEndian.AppendUint32(nil, MagicNumber)
	huge := append(bytes.Clone(magic), 0xFF, 0xFF, 0xFF, 0xFF)
	return map[string]struct {
		bytes   []byte
		dropped int
	}{
		"noise":               {[]byte{1, 2, 3, 4, 5}, 5},
		"partial-magic":       {append(bytes.Clone(magic[:3]), 9, 9, 9, 9, 9, 9, 9, 9), 11},
		"bad-length-huge":     {append(bytes.Clone(huge), 7, 7, 7), 11},
		"bad-length-zero":     {append(bytes.Clone(magic), 0, 0, 0, 0, 7), 9},
		"bad-length-small":    {append(bytes.Clone(magic), 0, 0, 0, 3, 7), 9},
		"repeated-first-byte": {bytes.Repeat([]byte{magic[0]}, 20), 20},
		"magic-twice":         {append(bytes.Clone(magic), magic[:3]...), 7},
	}
}

func frames(t testing.TB) (a, b, c []byte, interests map[string]dndm.Route) {
	a, route := fooFrame(t, "A")
	b, _ = fooFrame(t, "B")
	c, _ = fooFrame(t, "C")
	return a, b, c, map[string]dndm.Route{route.ID(): route}
}

// T1: bad bytes between frames cost those bytes, not the stream.
func TestFrameReaderSkipsGarbageBetweenFrames(t *testing.T) {
	a, b, c, interests := frames(t)
	for name, g := range garbageCases() {
		in := bytes.Join([][]byte{a, g.bytes, b, c}, nil)
		readers := map[string]func() io.Reader{
			"whole":    func() io.Reader { return bytes.NewReader(in) },
			"one-byte": func() io.Reader { return iotest.OneByteReader(bytes.NewReader(in)) },
			"half":     func() io.Reader { return iotest.HalfReader(bytes.NewReader(in)) },
		}
		for rname, newReader := range readers {
			t.Run(name+"/"+rname, func(t *testing.T) {
				fr := newFR(t)
				assert.Equal(t, []string{"A", "B", "C"}, readTexts(t, fr, newReader(), interests))
				assert.Equal(t, uint64(g.dropped), fr.Skipped(), "dropped bytes")
				assert.NotZero(t, fr.Resyncs(), "resynchronisations")
			})
		}
	}
}

// T2: a preamble split across two Reads, at every offset, with garbage in front of it.
func TestFrameReaderPreambleSplitAcrossReads(t *testing.T) {
	a, b, c, interests := frames(t)
	in := bytes.Join([][]byte{a, {0xAA, 0xBB}, b, c}, nil)
	for k := 1; k < len(in); k++ {
		t.Run(fmt.Sprintf("split-%03d", k), func(t *testing.T) {
			fr := newFR(t)
			r := io.MultiReader(bytes.NewReader(in[:k]), bytes.NewReader(in[k:]))
			assert.Equal(t, []string{"A", "B", "C"}, readTexts(t, fr, r, interests))
			assert.Equal(t, uint64(2), fr.Skipped())
		})
	}
}

// T3: a frame that is valid until its body is decoded is dropped as a whole and the next
// frame is found.
func TestFrameReaderDropsUndecodableBody(t *testing.T) {
	a, b, c, interests := frames(t)
	bad := badInner()
	in := bytes.Join([][]byte{a, bad, b, c}, nil)
	for _, rname := range []string{"whole", "one-byte"} {
		t.Run(rname, func(t *testing.T) {
			var src io.Reader = bytes.NewReader(in)
			if rname == "one-byte" {
				src = iotest.OneByteReader(src)
			}
			fr := newFR(t)
			assert.Equal(t, []string{"A", "B", "C"}, readTexts(t, fr, src, interests))
			assert.Equal(t, uint64(len(bad)), fr.Skipped())
		})
	}
}

// T4: a length field corrupted to something in range swallows the frames behind it. The
// reader finds them inside the swallowed bytes, whether the body is complete or the
// stream ends inside it.
func TestFrameReaderRecoversFramesSwallowedByABadLength(t *testing.T) {
	a, b, c, interests := frames(t)
	for _, tc := range []struct {
		name     string
		declared int // bytes the bogus length claims beyond B and C
		actual   int // bytes that really follow C
	}{{"exact", 0, 0}, {"stream-ends-inside-body", 400, 0}, {"body-completes", 400, 400}} {
		t.Run(tc.name, func(t *testing.T) {
			bogus := preamble(uint32(len(b) + len(c) + tc.declared))
			in := bytes.Join([][]byte{a, bogus, b, c, make([]byte, tc.actual)}, nil)
			fr := newFR(t)
			assert.Equal(t, []string{"A", "B", "C"}, readTexts(t, fr, bytes.NewReader(in), interests))
			assert.Equal(t, uint64(len(bogus)+tc.actual), fr.Skipped())
		})
	}
}

// T5: input that ends inside a frame ends the stream cleanly, once, with the stub counted.
func TestFrameReaderTruncatedFrameAtEOF(t *testing.T) {
	a, b, _, interests := frames(t)
	for _, cut := range []int{1, 7, 8, 9, len(b) - 1} {
		t.Run(fmt.Sprintf("cut-%d", cut), func(t *testing.T) {
			fr := newFR(t)
			in := append(bytes.Clone(a), b[:cut]...)
			assert.Equal(t, []string{"A"}, readTexts(t, fr, bytes.NewReader(in), interests))
			assert.Equal(t, uint64(cut), fr.Skipped())
		})
	}
}

// T6: a read error keeps the bytes read so far; reading again continues the same frame.
func TestFrameReaderReadErrorKeepsPartialFrame(t *testing.T) {
	a, b, _, interests := frames(t)
	for _, cut := range []int{3, 8, 12, len(b) - 1} {
		t.Run(fmt.Sprintf("cut-%d", cut), func(t *testing.T) {
			fr := newFR(t)
			boom := io.ErrNoProgress
			first := io.MultiReader(bytes.NewReader(append(bytes.Clone(a), b[:cut]...)), iotest.ErrReader(boom))
			buf, _, err := fr.Next(first)
			require.NoError(t, err)
			Release(buf)
			_, _, err = fr.Next(first)
			require.ErrorIs(t, err, boom)
			assert.Equal(t, []string{"B"}, readTexts(t, fr, bytes.NewReader(b[cut:]), interests))
			assert.Zero(t, fr.Skipped(), "nothing was lost")
		})
	}
}

// T7: clean input costs the same as ReadMessageLimit: no extra allocation per frame.
func TestFrameReaderCleanInputAllocatesLikeReadMessage(t *testing.T) {
	a, _, _, _ := frames(t)
	stream := bytes.Repeat(a, 64)
	cp := useCountingPool(t)
	fr := newFR(t)
	r := bytes.NewReader(stream)
	for i := 0; i < 64; i++ {
		buf, _, err := fr.Next(r)
		require.NoError(t, err)
		Release(buf)
	}
	gets, puts := cp.balanced()
	assert.Equal(t, 64, gets, "one pooled buffer per frame")
	assert.Equal(t, gets, puts)
	assert.Zero(t, fr.Skipped())
}

func BenchmarkFrameReaderNext(b *testing.B) {
	a, _, _, _ := frames(b)
	stream := bytes.Repeat(a, 256)
	fr := newFR(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := bytes.NewReader(stream)
		for {
			buf, _, err := fr.Next(r)
			if err != nil {
				break
			}
			Release(buf)
		}
	}
}

func BenchmarkReadMessage(b *testing.B) {
	a, _, _, _ := frames(b)
	stream := bytes.Repeat(a, 256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := bytes.NewReader(stream)
		for {
			buf, _, err := ReadMessage(r)
			if err != nil {
				break
			}
			Release(buf)
		}
	}
}
