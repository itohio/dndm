package remote

import (
	"context"
	"io"
	"runtime"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network/stream"
	"github.com/stretchr/testify/require"
)

// A second Init must return ErrAlreadyInitialized and start no second reader: the
// endpoint's goroutines (message handler and timer) stay what the first Init started.
// Two readers on one connection would each take part of every frame.
func TestEndpoint_SecondInitFailsAndStartsNoReader(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ep, _ := newPipedEndpoint(t, ctx)
	t.Cleanup(func() { ep.Close() })

	// The first Init's goroutines are running; take the count once it is stable.
	var before int
	require.Eventually(t, func() bool {
		n := runtime.NumGoroutine()
		stable := n == before
		before = n
		return stable
	}, 2*time.Second, 20*time.Millisecond)

	err := ep.Init(ctx, dndm.NopLogger(),
		func(dndm.Intent, dndm.Endpoint) error { return nil },
		func(dndm.Interest, dndm.Endpoint) error { return nil })
	require.ErrorIs(t, err, errors.ErrAlreadyInitialized)

	require.Eventually(t, func() bool { return runtime.NumGoroutine() <= before },
		time.Second, 10*time.Millisecond, "the second Init started goroutines (a second reader)")
}

// Init on an endpoint whose connection is already closed still counts as the one Init.
func TestEndpoint_SecondInitFailsOnAClosedConn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	local, err := dndm.NewPeer("stream", "local", "", nil)
	require.NoError(t, err)
	peer, err := dndm.NewPeer("stream", "peer", "", nil)
	require.NoError(t, err)
	in, out := io.Pipe()
	conn := stream.NewWithContext(ctx, local, peer, pipeRW{Reader: in, Writer: out}, nil)
	require.NoError(t, conn.Close())
	ep := New(local, conn, 1, time.Second, 0)
	nop := func(dndm.Intent, dndm.Endpoint) error { return nil }
	nopI := func(dndm.Interest, dndm.Endpoint) error { return nil }
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(), nop, nopI))
	require.ErrorIs(t, ep.Init(ctx, dndm.NopLogger(), nop, nopI), errors.ErrAlreadyInitialized)
	require.NoError(t, ep.Close())
}
