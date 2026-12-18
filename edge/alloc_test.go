//go:build !race

package edge_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/codec"
	"github.com/itohio/dndm/edge"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network/stream"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
)

// Not built under -race: the race detector makes sync.Pool drop items at random, so the
// pooled frame buffers are sometimes allocated afresh and the counts are not stable.

// Sending a state is the arm's hot path. Out.Send and the write that follows on the
// edge's forwarder may cost no more than encoding the frame, which costs nothing.
func TestSendAllocatesNoMoreThanEncoding(t *testing.T) {
	link := newScripted(t)
	n := edge.New(link, "arm")
	defer n.Close()
	state, err := edge.Publish[*testtypes.Foo](n, statePath)
	require.NoError(t, err)
	plain := errors.Must(dndm.NewRoute(statePath, &testtypes.Foo{}))
	var route dndm.Route = plain
	hostSubscribes(t, link, route)
	link.drain()
	msg := &testtypes.Foo{Text: "joint angles"}
	require.Eventually(t, func() bool { return state.Send(msg) == nil }, wait, time.Millisecond)
	<-link.wrote

	send := func() {
		if err := state.Send(msg); err != nil {
			t.Fatal(err)
		}
		<-link.wrote // the forwarder has written the frame
	}
	for range 8 { // warm the buffer pools
		send()
	}
	sendAllocs := testing.AllocsPerRun(200, send)
	encodeAllocs := testing.AllocsPerRun(200, func() {
		buf, err := codec.EncodeMessage(msg, route)
		if err != nil {
			t.Fatal(err)
		}
		codec.Release(buf)
	})
	t.Logf("allocations per state sent: %.1f (encoding alone: %.1f)", sendAllocs, encodeAllocs)
	require.LessOrEqual(t, sendAllocs, encodeAllocs)
}

// Receiving a target, from the bytes on the link to the message on In.C, may cost no
// more than the stream's own read and decode: the edge adds nothing.
func TestReceiveAllocatesNoMoreThanTheStreamRead(t *testing.T) {
	link := newScripted(t)
	n := edge.New(link, "arm")
	defer n.Close()
	target, err := edge.Subscribe[*testtypes.Bar](n, targetPath)
	require.NoError(t, err)
	plain := errors.Must(dndm.NewRoute(targetPath, &testtypes.Bar{}))
	var route dndm.Route = plain
	hostPublishes(t, link, route)
	msg := &testtypes.Bar{A: 1, B: 2}

	// Each frame is encoded afresh, as a host does, so its timestamp moves on.
	receive := func() {
		buf, err := codec.EncodeMessage(msg, route)
		if err != nil {
			t.Fatal(err)
		}
		link.host(t, buf)
		codec.Release(buf)
		select {
		case <-target.C():
		case <-time.After(wait):
			t.Fatal("the edge received nothing")
		}
	}
	for range 8 { // the first frame links the route; the rest warm the pools
		receive()
	}
	recvAllocs := testing.AllocsPerRun(200, receive)
	readAllocs := streamReadAllocs(t, msg, route)
	t.Logf("allocations per target received: %.1f (stream read alone, encode included: %.1f)", recvAllocs, readAllocs)
	require.LessOrEqual(t, recvAllocs, readAllocs)
}

// streamReadAllocs measures a plain stream reading and decoding frames of msg, with the
// encoding of each frame included, as in the edge's measurement.
func streamReadAllocs(t *testing.T, msg *testtypes.Bar, route dndm.Route) float64 {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var src bytes.Buffer
	peer := errors.Must(dndm.NewPeer("", "", "", nil))
	s := stream.New(ctx, peer, peer, &src, nil)
	s.AddRoute(route)
	read := func() {
		buf, err := codec.EncodeMessage(msg, route)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(buf)
		codec.Release(buf)
		if _, _, err := s.Read(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for range 8 {
		read()
	}
	return testing.AllocsPerRun(200, read)
}
