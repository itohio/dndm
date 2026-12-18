package stream

import (
	"context"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
)

// stuckLink is a link whose writes never return, like a serial port with flow control
// held off; it is not an io.Closer, so Close cannot unblock it. A write is reported on
// wrote.
type stuckLink struct{ wrote chan struct{} }

func (l *stuckLink) Read([]byte) (int, error) { select {} }
func (l *stuckLink) Write([]byte) (int, error) {
	close(l.wrote)
	select {}
}

// A closed stream must not write to its link: a closing endpoint withdraws its
// registrations after closing the stream, and on a stuck link those writes would hang
// the endpoint's Close for ever.
func TestStream_WriteAfterCloseDoesNotTouchTheLink(t *testing.T) {
	peer := errors.Must(dndm.NewPeer("", "", "", nil))
	link := &stuckLink{wrote: make(chan struct{})}
	s := New(context.Background(), peer, peer, link, nil)
	require.NoError(t, s.Close())

	route := errors.Must(dndm.NewRoute("closed", &testtypes.Foo{}))
	done := make(chan error, 1)
	go func() { done <- s.Write(context.Background(), route, &testtypes.Foo{}) }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, errors.ErrClosed)
	case <-link.wrote:
		t.Fatal("a closed stream wrote to its link")
	case <-time.After(2 * time.Second):
		t.Fatal("Write on a closed stream did not return")
	}
}
