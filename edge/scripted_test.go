package edge_test

import (
	"bytes"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/codec"
	"github.com/itohio/dndm/edge"
	"github.com/itohio/dndm/errors"
	types "github.com/itohio/dndm/types/core"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// scripted is an edge's link with the test playing the host: frames the test writes with
// host arrive at the edge, and every frame the edge writes is reported on wrote and then
// dropped. While stall is set, the edge's writes wait for release.
type scripted struct {
	r       *io.PipeReader
	in      *io.PipeWriter
	wrote   chan struct{}
	stall   atomic.Bool
	release chan struct{}
}

func newScripted(t *testing.T) *scripted {
	t.Helper()
	r, w := io.Pipe()
	s := &scripted{r: r, in: w, wrote: make(chan struct{}, 64), release: make(chan struct{})}
	t.Cleanup(func() {
		close(s.release)
		w.Close()
	})
	return s
}

func (s *scripted) Read(p []byte) (int, error) { return s.r.Read(p) }

func (s *scripted) Write(p []byte) (int, error) {
	if s.stall.Load() {
		<-s.release
	}
	s.wrote <- struct{}{}
	return len(p), nil
}

func (s *scripted) Close() error { return s.r.Close() }

// host writes one frame to the edge; it returns once the edge has read it.
func (s *scripted) host(t *testing.T, frame []byte) {
	t.Helper()
	if _, err := s.in.Write(frame); err != nil {
		t.Fatal(err)
	}
}

// drain forgets the writes reported so far.
func (s *scripted) drain() {
	for {
		select {
		case <-s.wrote:
		default:
			return
		}
	}
}

// frame encodes msg on route, as the host's stream would.
func frame(t *testing.T, msg proto.Message, route dndm.Route) []byte {
	t.Helper()
	buf, err := codec.EncodeMessage(msg, route)
	require.NoError(t, err)
	f := bytes.Clone(buf)
	codec.Release(buf)
	return f
}

// hostSubscribes registers, as the host would, an interest in the edge's route.
func hostSubscribes(t *testing.T, s *scripted, route dndm.Route) {
	t.Helper()
	s.host(t, frame(t, &types.Interest{Route: route.ID(), Register: true}, route))
}

// hostPublishes registers, as the host would, an intent on the edge's route.
func hostPublishes(t *testing.T, s *scripted, route dndm.Route) {
	t.Helper()
	s.host(t, frame(t, &types.Intent{Route: route.ID(), Register: true}, route))
}

// A stalled link must not stall the arm: once the queue to the link is full, Send drops
// the message and returns ErrTooFast at once.
func TestSendNeverWaitsForAStalledLink(t *testing.T) {
	link := newScripted(t)
	n := edge.New(link, "arm")
	defer n.Close()
	state, err := edge.Publish[*testtypes.Foo](n, statePath)
	require.NoError(t, err)
	hostSubscribes(t, link, errors.Must(dndm.NewRoute(statePath, &testtypes.Foo{})))
	msg := &testtypes.Foo{Text: "x"}
	require.Eventually(t, func() bool { return state.Send(msg) == nil }, wait, time.Millisecond)

	link.stall.Store(true)
	done := make(chan error, 1)
	go func() {
		for range 1000 {
			if err := state.Send(msg); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	select {
	case err := <-done:
		require.ErrorIs(t, err, edge.ErrTooFast)
	case <-time.After(wait):
		t.Fatal("Send blocked on a stalled link")
	}
}
