package remote

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/network/stream"
	types "github.com/itohio/dndm/types/core"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
)

// testTTL is the registration time to live of the endpoints under test: short, so a
// test idles past it in about half a second instead of 75 s.
const testTTL = 200 * time.Millisecond

// newEndpointOn builds an initialised endpoint, with a registration TTL of ttl, over rw.
func newEndpointOn(t *testing.T, ctx context.Context, name string, rw io.ReadWriter, ttl time.Duration) *Endpoint {
	t.Helper()
	local, err := dndm.NewPeer("stream", name, "", nil)
	require.NoError(t, err)
	peer, err := dndm.NewPeer("stream", name+"-peer", "", nil)
	require.NoError(t, err)
	ep := New(local, stream.NewWithContext(ctx, local, peer, rw, nil), 1, time.Second, 0)
	ep.ttl = ttl
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(),
		func(dndm.Intent, dndm.Endpoint) error { return nil },
		func(dndm.Interest, dndm.Endpoint) error { return nil },
	))
	return ep
}

// newPair returns two endpoints joined by an in-memory line, both with the registration
// TTL ttl.
func newPair(t *testing.T, ctx context.Context, ttl time.Duration) (a, b *Endpoint) {
	t.Helper()
	aIn, bOut := io.Pipe()
	bIn, aOut := io.Pipe()
	t.Cleanup(func() {
		aIn.Close()
		bIn.Close()
		aOut.Close()
		bOut.Close()
	})
	a = newEndpointOn(t, ctx, "a", pipeRW{Reader: aIn, Writer: aOut}, ttl)
	b = newEndpointOn(t, ctx, "b", pipeRW{Reader: bIn, Writer: bOut}, ttl)
	t.Cleanup(func() {
		a.Close()
		b.Close()
	})
	return a, b
}

func fooRoute(t *testing.T) dndm.Route {
	t.Helper()
	route, err := dndm.NewRoute("ttl", &testtypes.Foo{})
	require.NoError(t, err)
	return route
}

// sendUntilDelivered sends msg on intent until a send is accepted (the registrations
// have crossed the line and linked the route) or the deadline passes.
func sendUntilDelivered(t *testing.T, intent dndm.Intent, msg *testtypes.Foo, deadline time.Duration) error {
	t.Helper()
	end := time.Now().Add(deadline)
	var err error
	for time.Now().Before(end) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		err = intent.Send(ctx, msg)
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return err
}

func receive(t *testing.T, interest dndm.Interest, deadline time.Duration) *testtypes.Foo {
	t.Helper()
	select {
	case m := <-interest.C():
		foo, ok := m.(*testtypes.Foo)
		require.True(t, ok, "unexpected message type %T", m)
		return foo
	case <-time.After(deadline):
		return nil
	}
}

// An idle route outlives its registration TTL: both sides register once and then say
// nothing for three TTLs; a message sent after that still arrives. Without renewal the
// peer drops the route after one TTL and the send fails with "no interest".
func TestIdleRouteSurvivesItsTTL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pub, sub := newPair(t, ctx, testTTL)
	route := fooRoute(t)

	intent, err := pub.Publish(route)
	require.NoError(t, err)
	interest, err := sub.Subscribe(route)
	require.NoError(t, err)

	require.NoError(t, sendUntilDelivered(t, intent, &testtypes.Foo{Text: "first"}, 2*time.Second), "route never came up")
	got := receive(t, interest, time.Second)
	require.NotNil(t, got, "first message lost")
	require.Equal(t, "first", got.Text)

	time.Sleep(3 * testTTL) // idle: no data, only the endpoints' own renewals

	require.NoError(t, sendUntilDelivered(t, intent, &testtypes.Foo{Text: "after idle"}, 2*time.Second), "route expired while idle")
	got = receive(t, interest, time.Second)
	require.NotNil(t, got, "message after idle lost")
	require.Equal(t, "after idle", got.Text)
}

// A peer that stops renewing still expires: its registration is dropped within its TTL
// plus a margin. The peer here is a bare stream that registers once and goes silent, as
// a peer whose process died with the line still up.
func TestDeadPeerRegistrationExpires(t *testing.T) {
	route := fooRoute(t)
	cases := map[string]struct {
		present func(*Endpoint) bool
	}{
		"intent": {
			present: func(e *Endpoint) bool { _, ok := e.linker.Intent(route); return ok },
		},
		"interest": {
			present: func(e *Endpoint) bool { _, ok := e.linker.Interest(route); return ok },
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()

			in, peerOut := io.Pipe()
			peerIn, out := io.Pipe()
			t.Cleanup(func() {
				in.Close()
				peerOut.Close()
				peerIn.Close()
				out.Close()
			})
			go io.Copy(io.Discard, peerIn) //nolint:errcheck // whatever the endpoint writes
			ep := newEndpointOn(t, ctx, "b", pipeRW{Reader: in, Writer: out}, testTTL)
			t.Cleanup(func() { ep.Close() })

			local, err := dndm.NewPeer("stream", "dead", "", nil)
			require.NoError(t, err)
			remotePeer, err := dndm.NewPeer("stream", "b", "", nil)
			require.NoError(t, err)
			raw := stream.NewWithContext(ctx, local, remotePeer, pipeRW{Reader: peerIn, Writer: peerOut}, nil)
			t.Cleanup(func() { raw.Close() })

			if name == "intent" {
				require.NoError(t, raw.Write(ctx, route, &types.Intent{Route: route.ID(), Ttl: uint64(testTTL), Register: true}))
			} else {
				require.NoError(t, raw.Write(ctx, route, &types.Interest{Route: route.ID(), Ttl: uint64(testTTL), Register: true}))
			}
			registered := time.Now()

			require.Eventually(t, func() bool { return c.present(ep) }, 2*time.Second, 5*time.Millisecond, "registration never arrived")
			require.Eventually(t, func() bool { return !c.present(ep) }, testTTL+time.Second, 5*time.Millisecond, "dead peer's registration did not expire")
			require.GreaterOrEqual(t, time.Since(registered), testTTL/2, "expired long before its TTL")
		})
	}
}

// The renewal pass re-sends every registration and allocates nothing itself (the write
// is the connection's; here it is a no-op).
func TestRenewalPassAllocatesNothing(t *testing.T) {
	var r renewals
	conn := &writeRecorder{}
	const n = 64
	for i := range n {
		route, err := dndm.NewRoute("alloc"+string(rune('a'+i%26))+string(rune('a'+i/26)), &testtypes.Foo{})
		require.NoError(t, err)
		r.add("intent:"+route.ID(), route, &types.Intent{Route: route.ID(), Register: true})
	}

	r.pass(context.Background(), conn, dndm.NopLogger()) // sizes the scratch slice
	require.EqualValues(t, n, conn.writes.Load(), "the pass must re-send every registration")

	allocs := testing.AllocsPerRun(100, func() { r.pass(context.Background(), conn, dndm.NopLogger()) })
	require.Zero(t, allocs, "allocations per renewal pass")
}

// A closed route is not renewed again: a renewal after the unregister would register
// the route at the peer once more.
func TestClosedRegistrationIsNotRenewed(t *testing.T) {
	var r renewals
	conn := &writeRecorder{}
	route := fooRoute(t)

	intent, err := wrapLocalIntent(dndm.NopLogger(), conn, &r, testTTL)(dndm.NewIntent(context.Background(), route, 1))
	require.NoError(t, err)
	interest, err := wrapLocalInterest(dndm.NopLogger(), conn, &r, testTTL)(dndm.NewInterest(context.Background(), route, 1))
	require.NoError(t, err)

	conn.writes.Store(0)
	r.pass(context.Background(), conn, dndm.NopLogger())
	require.EqualValues(t, 2, conn.writes.Load(), "both live registrations are renewed")

	require.NoError(t, intent.Close())
	require.NoError(t, interest.Close())
	conn.writes.Store(0)
	r.pass(context.Background(), conn, dndm.NopLogger())
	require.Zero(t, conn.writes.Load(), "a closed registration was renewed")
}
