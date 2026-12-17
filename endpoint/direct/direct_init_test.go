package direct_test

import (
	"context"
	"testing"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/endpoint/direct"
	"github.com/itohio/dndm/errors"
	"github.com/stretchr/testify/require"
)

func nopIntent(dndm.Intent, dndm.Endpoint) error     { return nil }
func nopInterest(dndm.Interest, dndm.Endpoint) error { return nil }

func TestEndpoint_SecondInitFails(t *testing.T) {
	ep := direct.New(1)
	defer ep.Close()
	require.NoError(t, ep.Init(context.Background(), dndm.NopLogger(), nopIntent, nopInterest))
	require.ErrorIs(t, ep.Init(context.Background(), dndm.NopLogger(), nopIntent, nopInterest), errors.ErrAlreadyInitialized)
}

// A Container initialises the endpoints it adds, because its own callbacks are what route
// the endpoint's intents and interests. An endpoint that was initialised already would
// never call them, so Add refuses it instead of skipping Init and leaving it unwired;
// nothing is registered.
func TestContainer_AddRefusesAnInitialisedEndpoint(t *testing.T) {
	ctx := context.Background()
	c := dndm.NewContainer("c", 1)
	defer c.Close()
	require.NoError(t, c.Init(ctx, dndm.NopLogger(), nopIntent, nopInterest))

	ep := direct.New(1)
	defer ep.Close()
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(), nopIntent, nopInterest))

	require.ErrorIs(t, c.Add(ep), errors.ErrAlreadyInitialized)
	require.Empty(t, c.Endpoint(func(dndm.Endpoint) bool { return true }), "a refused endpoint was registered")
}
