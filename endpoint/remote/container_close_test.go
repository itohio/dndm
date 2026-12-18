package remote

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/network/stream"
	"github.com/stretchr/testify/require"
)

// closeDeadline is how long the endpoint may take to notice the line went down, and
// then to Close. Both are immediate when correct; on the bug Close never returns, and
// the test fails at this deadline instead of hanging.
const closeDeadline = 2 * time.Second

// DND-019 for an endpoint inside a Container, as a host holds it: when the line goes
// down, the endpoint shuts down on its message handler, and the Container's close
// callback runs there too. That callback must not wait for the handler, so the handler
// exits and a later Close returns.
func TestEndpointInAContainer_CloseAfterTheLineGoesDownReturns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	local, err := dndm.NewPeer("stream", "local", "", nil)
	require.NoError(t, err)
	peer, err := dndm.NewPeer("stream", "peer", "", nil)
	require.NoError(t, err)
	in, feed := io.Pipe()
	defer feed.Close()
	ep := New(local, stream.NewWithContext(ctx, local, peer, pipeRW{Reader: in, Writer: io.Discard}, nil), 1, time.Second, 0)

	container := dndm.NewContainer("host", 1)
	require.NoError(t, container.Init(ctx, dndm.NopLogger(),
		func(dndm.Intent, dndm.Endpoint) error { return nil },
		func(dndm.Interest, dndm.Endpoint) error { return nil },
	))
	require.NoError(t, container.Add(ep))

	feed.Close() // the peer hangs up: the handler reads EOF
	select {
	case <-ep.Ctx().Done():
	case <-time.After(closeDeadline):
		t.Fatal("endpoint did not close after the line went down")
	}

	closed := make(chan struct{})
	go func() {
		ep.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(closeDeadline):
		t.Fatal("Close hung: the Container's close callback waits for the message handler it runs on")
	}
}
