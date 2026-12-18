package remote

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network/stream"
	"github.com/stretchr/testify/require"
)

// newUninitialised returns an endpoint that has not been initialised and the writer that feeds its reads. The endpoint's reader ends only
// when that writer is closed, so a test that Closes the endpoint closes the writer first: Close waits for the reader.
func newUninitialised(t *testing.T, ctx context.Context) (*Endpoint, *io.PipeWriter) {
	t.Helper()
	local := errors.Must(dndm.NewPeer("stream", "local", "", nil))
	peer := errors.Must(dndm.NewPeer("stream", "peer", "", nil))
	in, feed := io.Pipe()
	t.Cleanup(func() { feed.Close() })
	return New(local, stream.New(ctx, local, peer, pipeRW{Reader: in, Writer: io.Discard}, nil), 1, time.Second, 0), feed
}

// A new endpoint asks for DefaultRegistrationTTL; SetTTL before Init changes it.
func TestSetTTLBeforeInit(t *testing.T) {
	ep, _ := newUninitialised(t, t.Context())
	require.Equal(t, DefaultRegistrationTTL, ep.ttl)
	require.NoError(t, ep.SetTTL(200*time.Millisecond))
	require.Equal(t, 200*time.Millisecond, ep.ttl)
}

// The renewal timer is started by Init with the TTL of that moment, so a later SetTTL
// cannot take effect: it is refused and changes nothing.
func TestSetTTLAfterInitIsRefused(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ep, feed := newUninitialised(t, ctx)
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(),
		func(dndm.Intent, dndm.Endpoint) error { return nil },
		func(dndm.Interest, dndm.Endpoint) error { return nil },
	))
	defer func() {
		feed.Close() // the reader ends here; Close waits for it
		ep.Close()
	}()
	require.ErrorIs(t, ep.SetTTL(time.Second), errors.ErrAlreadyInitialized)
	require.Equal(t, DefaultRegistrationTTL, ep.ttl)
}

// A peer reads a TTL of 1 ms or less as "no expiry", and a TTL under 2 ns would stop the
// renewal ticker from starting: such values are refused.
func TestSetTTLRefusesTooShort(t *testing.T) {
	ep, _ := newUninitialised(t, t.Context())
	for _, ttl := range []time.Duration{-time.Second, 0, 1, time.Millisecond} {
		require.ErrorIs(t, ep.SetTTL(ttl), errors.ErrBadArgument, "ttl %v", ttl)
	}
	require.Equal(t, DefaultRegistrationTTL, ep.ttl)
}
