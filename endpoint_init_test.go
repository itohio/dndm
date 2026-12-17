package dndm

import (
	"context"
	"testing"

	"github.com/itohio/dndm/errors"
	"github.com/stretchr/testify/require"
)

func nopIntent(Intent, Endpoint) error     { return nil }
func nopInterest(Interest, Endpoint) error { return nil }

// An endpoint is initialised once: a second Init returns ErrAlreadyInitialized and
// leaves the first Init's callbacks and context in place.
func TestBaseEndpoint_SecondInitFails(t *testing.T) {
	first, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	ep := NewEndpointBase("once", 1)
	require.NoError(t, ep.Init(first, NopLogger(), nopIntent, nopInterest))

	err := ep.Init(context.Background(), NopLogger(),
		func(Intent, Endpoint) error { t.Fatal("second Init replaced the intent callback"); return nil },
		nopInterest)
	require.ErrorIs(t, err, errors.ErrAlreadyInitialized)

	cancelFirst()
	select {
	case <-ep.Ctx().Done():
	default:
		t.Fatal("the second Init replaced the endpoint's context")
	}
}

// A failed Init (bad argument) does not use up the one Init the endpoint has.
func TestBaseEndpoint_InitAfterBadArgumentSucceeds(t *testing.T) {
	ep := NewEndpointBase("once", 1)
	require.ErrorIs(t, ep.Init(context.Background(), nil, nopIntent, nopInterest), errors.ErrBadArgument)
	require.NoError(t, ep.Init(context.Background(), NopLogger(), nopIntent, nopInterest))
}

func TestContainer_SecondInitFails(t *testing.T) {
	c := NewContainer("once", 1)
	defer c.Close()
	require.NoError(t, c.Init(context.Background(), NopLogger(), nopIntent, nopInterest))
	require.ErrorIs(t, c.Init(context.Background(), NopLogger(), nopIntent, nopInterest), errors.ErrAlreadyInitialized)
}
