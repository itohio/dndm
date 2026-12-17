package mesh

import (
	"context"
	"runtime"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	"github.com/stretchr/testify/require"
)

// Handshaker: a second Init returns the sentinel instead of panicking, and starts no
// second reader.
func TestHandshaker_SecondInitFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	h := newIdleHandshaker(t, ctx) // has been through its one Init
	t.Cleanup(func() { h.Close() })

	var before int
	require.Eventually(t, func() bool {
		n := runtime.NumGoroutine()
		stable := n == before
		before = n
		return stable
	}, 2*time.Second, 20*time.Millisecond)

	var err error
	require.NotPanics(t, func() { err = h.Init(ctx, dndm.NopLogger(), noIntent, noInterest) })
	require.ErrorIs(t, err, errors.ErrAlreadyInitialized)
	require.Eventually(t, func() bool { return runtime.NumGoroutine() <= before },
		time.Second, 10*time.Millisecond, "the second Init started goroutines (a second reader)")
}

// Mesh endpoint: a second Init starts no second set of dialers and no second address
// book monitor.
func TestMeshEndpoint_SecondInitFailsAndStartsNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	self, err := dndm.NewPeer("tcp", "127.0.0.1:1", "m", nil)
	require.NoError(t, err)
	ep, err := New(self, 1, 1, time.Second, 0, nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { ep.Close() })
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(), noIntent, noInterest))

	var before int
	require.Eventually(t, func() bool {
		n := runtime.NumGoroutine()
		stable := n == before
		before = n
		return stable
	}, 2*time.Second, 20*time.Millisecond)

	require.ErrorIs(t, ep.Init(ctx, dndm.NopLogger(), noIntent, noInterest), errors.ErrAlreadyInitialized)
	require.Eventually(t, func() bool { return runtime.NumGoroutine() <= before },
		time.Second, 10*time.Millisecond, "the second Init started goroutines")
}
