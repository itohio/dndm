package stream

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"testing"
	"testing/iotest"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/codec"
	"github.com/itohio/dndm/errors"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fooBytes(t testing.TB, text string) ([]byte, dndm.Route) {
	route, err := dndm.NewRoute("resync", &testtypes.Foo{})
	require.NoError(t, err)
	buf, err := codec.EncodeMessage(&testtypes.Foo{Text: text}, route)
	require.NoError(t, err)
	out := bytes.Clone(buf)
	codec.Release(buf)
	return out, route
}

func peers() (dndm.Peer, dndm.Peer) {
	return errors.Must(dndm.NewPeer("", "", "", nil)), errors.Must(dndm.NewPeer("", "", "", nil))
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// readAllTexts reads until the stream reports the end of input and fails if it reports
// anything else.
func readAllTexts(t *testing.T, read func() (dndm.Route, string, error)) []string {
	t.Helper()
	var texts []string
	for i := 0; i < 100; i++ {
		_, text, err := read()
		if err == io.EOF {
			return texts
		}
		require.NoError(t, err, "the stream stopped after %v", texts)
		texts = append(texts, text)
	}
	t.Fatalf("no end of input, got %v", texts)
	return nil
}

// A serial line flips bytes. The stream keeps reading: the bad bytes are counted and the
// frames after them are delivered (a bad byte used to close the stream).
func TestStream_ReadResyncsAfterBadBytes(t *testing.T) {
	a, route := fooBytes(t, "A")
	b, _ := fooBytes(t, "B")
	c, _ := fooBytes(t, "C")
	magic := binary.BigEndian.AppendUint32(nil, codec.MagicNumber)
	bad := append(bytes.Clone(magic), 0xFF, 0xFF, 0xFF, 0xFF, 1, 2, 3) // good magic, bad length, noise
	in := bytes.Join([][]byte{a, bad, b, magic[:3], c}, nil)

	for name, wrap := range map[string]func(io.Reader) io.Reader{
		"whole":    func(r io.Reader) io.Reader { return r },
		"one-byte": iotest.OneByteReader,
	} {
		t.Run(name, func(t *testing.T) {
			lp, rp := peers()
			s := NewIO(context.Background(), lp, rp, wrap(bytes.NewReader(in)), nopWriter{}, nil)
			defer s.Close()
			s.AddRoute(route)
			texts := readAllTexts(t, func() (dndm.Route, string, error) {
				_, msg, err := s.Read(context.Background())
				if err != nil {
					return nil, "", err
				}
				return route, msg.(*testtypes.Foo).Text, nil
			})
			assert.Equal(t, []string{"A", "B", "C"}, texts)
			assert.Equal(t, uint64(len(bad)+len(magic[:3])), s.Skipped())
			assert.False(t, s.closed.Load(), "the stream must stay open")
		})
	}
}

// The same over StreamContext, whose reads go through a request loop.
func TestStreamContext_ReadResyncsAfterBadBytes(t *testing.T) {
	a, route := fooBytes(t, "A")
	b, _ := fooBytes(t, "B")
	in := bytes.Join([][]byte{a, {9, 9, 9}, b}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lp, rp := peers()
	s := NewWithContext(ctx, lp, rp, struct {
		io.Reader
		io.Writer
	}{iotest.OneByteReader(bytes.NewReader(in)), nopWriter{}}, nil)
	defer s.Close()
	s.AddRoute(route)

	var texts []string
	for len(texts) < 2 {
		_, msg, err := s.Read(ctx)
		require.NoError(t, err, "after %v", texts)
		texts = append(texts, msg.(*testtypes.Foo).Text)
	}
	assert.Equal(t, []string{"A", "B"}, texts)
	assert.Equal(t, uint64(3), s.Skipped())
}
