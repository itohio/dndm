package remote

import (
	"context"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	typesCore "github.com/itohio/dndm/types/core"
	types "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// receiver is an Endpoint with one local intent (what a peer's registration creates)
// linked to a channel of the given size, and the header a data frame for it carries.
func receiver(t *testing.T, size int) (*Endpoint, *typesCore.Header, chan proto.Message) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	ep, _ := newPipedEndpoint(t, ctx)
	t.Cleanup(func() { ep.Close() })

	route, err := dndm.NewRoute("recv.path", &types.Foo{})
	require.NoError(t, err)
	intent, err := ep.linker.AddIntent(route)
	require.NoError(t, err)
	c := make(chan proto.Message, size)
	intent.(dndm.IntentInternal).Link(c)
	return ep, &typesCore.Header{Route: route.ID(), Type: typesCore.Type_MESSAGE}, c
}

// handleMsg runs once per received data frame. It must find the route without parsing
// its string and must not build a timeout context when the local channel has room: each
// of those allocates, on a path a microcontroller runs for every message.
func TestHandleMsgAllocatesNothingWhenTheChannelHasRoom(t *testing.T) {
	ep, hdr, c := receiver(t, 1)
	msg := &types.Foo{Text: "x"}

	allocs := testing.AllocsPerRun(200, func() {
		if err := ep.handleMsg(hdr, msg); err != nil {
			t.Fatal(err)
		}
		<-c
	})
	t.Logf("allocs per received message: %v", allocs)
	require.Zero(t, allocs, "handleMsg allocated on the room-in-the-channel path")
}

// A message for a route whose local channel is full is not dropped: handleMsg waits for
// room, up to the endpoint's timeout, and fails with the context's error if none comes.
func TestHandleMsgOnAFullChannelWaitsThenTimesOut(t *testing.T) {
	ep, hdr, c := receiver(t, 1)
	ep.timeout = 100 * time.Millisecond
	c <- &types.Foo{Text: "fills the channel"}

	start := time.Now()
	err := ep.handleMsg(hdr, &types.Foo{Text: "waits"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.GreaterOrEqual(t, time.Since(start), 90*time.Millisecond, "gave up before the timeout")
	require.Len(t, c, 1, "the waiting message was delivered over a full channel")
}

// ...and is delivered if room appears while it waits.
func TestHandleMsgOnAFullChannelDeliversWhenRoomAppears(t *testing.T) {
	ep, hdr, c := receiver(t, 1)
	ep.timeout = 2 * time.Second
	c <- &types.Foo{Text: "first"}
	go func() {
		time.Sleep(50 * time.Millisecond)
		<-c
	}()

	require.NoError(t, ep.handleMsg(hdr, &types.Foo{Text: "second"}))
	got := <-c
	require.Equal(t, "second", got.(*types.Foo).Text)
}

// Unknown routes and unlinked intents keep their errors.
func TestHandleMsgErrors(t *testing.T) {
	ep, hdr, c := receiver(t, 1)
	unknown := &typesCore.Header{Route: "no.such@route", Type: typesCore.Type_MESSAGE}
	require.ErrorIs(t, ep.handleMsg(unknown, &types.Foo{}), errors.ErrNoIntent)

	route, err := dndm.RouteFromString(hdr.Route)
	require.NoError(t, err)
	it, ok := ep.linker.Intent(route)
	require.True(t, ok)
	it.(dndm.IntentInternal).Link(nil)
	require.ErrorIs(t, ep.handleMsg(hdr, &types.Foo{}), errors.ErrNoInterest)
	require.Empty(t, c)
}

// The intents a peer's registration creates embed LocalIntent, so handleMsg can try
// them without waiting.
var _ dndm.TrySender = (*RemoteIntent)(nil)
