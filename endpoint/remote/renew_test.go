package remote

import (
	"context"
	"fmt"
	"io"
	"sync/atomic"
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
	return newEndpointCounting(t, ctx, name, rw, ttl, nil, nil)
}

// newEndpointCounting is newEndpointOn whose add callbacks also count: adds is called
// for every intent and interest the endpoint adds, remote ones included.
func newEndpointCounting(t *testing.T, ctx context.Context, name string, rw io.ReadWriter, ttl time.Duration, intents, interests *atomic.Int32) *Endpoint {
	t.Helper()
	local, err := dndm.NewPeer("stream", name, "", nil)
	require.NoError(t, err)
	peer, err := dndm.NewPeer("stream", name+"-peer", "", nil)
	require.NoError(t, err)
	ep := New(local, stream.NewWithContext(ctx, local, peer, rw, nil), 1, time.Second, 0)
	ep.ttl = ttl
	require.NoError(t, ep.Init(ctx, dndm.NopLogger(),
		func(dndm.Intent, dndm.Endpoint) error {
			if intents != nil {
				intents.Add(1)
			}
			return nil
		},
		func(dndm.Interest, dndm.Endpoint) error {
			if interests != nil {
				interests.Add(1)
			}
			return nil
		},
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

// A renewal is not a new registration. The peer holds one RemoteIntent and one
// RemoteInterest for the route across several TTLs: each is added exactly once, the
// object stays the same, and its watchdog never fires. If the peer did not restart the
// route's watchdog on a repeated Register, the watchdog would drop the route every TTL
// and the next renewal would register it anew (the route flaps), which this catches
// through the add count and the object identity.
func TestRenewalKeepsTheSameRouteWithoutFlapping(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	route := fooRoute(t)

	// pub registers an intent and sub an interest on the route, in both directions:
	// each side's peer ends up holding a remote registration of the other's.
	var pubSeen, subSeen [2]atomic.Int32 // [0] intents, [1] interests added at that endpoint
	aIn, bOut := io.Pipe()
	bIn, aOut := io.Pipe()
	t.Cleanup(func() {
		aIn.Close()
		bIn.Close()
		aOut.Close()
		bOut.Close()
	})
	pub := newEndpointCounting(t, ctx, "a", pipeRW{Reader: aIn, Writer: aOut}, testTTL, &pubSeen[0], &pubSeen[1])
	sub := newEndpointCounting(t, ctx, "b", pipeRW{Reader: bIn, Writer: bOut}, testTTL, &subSeen[0], &subSeen[1])
	t.Cleanup(func() {
		pub.Close()
		sub.Close()
	})

	_, err := pub.Publish(route)
	require.NoError(t, err)
	_, err = sub.Subscribe(route)
	require.NoError(t, err)

	// Wait until each side holds the other's registration.
	var remoteIntent dndm.Intent
	var remoteInterest dndm.Interest
	require.Eventually(t, func() bool {
		i, ok1 := sub.linker.Intent(route)
		j, ok2 := pub.linker.Interest(route)
		remoteIntent, remoteInterest = i, j
		_, isRI := i.(*RemoteIntent)
		_, isRJ := j.(*RemoteInterest)
		return ok1 && ok2 && isRI && isRJ
	}, 2*time.Second, 5*time.Millisecond, "the registrations never crossed")
	// A remote registration is added through the linker callback and once more through
	// OnAdd*, so what is counted is "adds so far"; renewals must not add more.
	intentAdds, interestAdds := subSeen[0].Load(), pubSeen[1].Load()

	time.Sleep(4 * testTTL)

	i, ok := sub.linker.Intent(route)
	require.True(t, ok, "the peer lost the intent while it was renewed")
	require.Same(t, remoteIntent, i, "the peer replaced the intent: the route flapped")
	j, ok := pub.linker.Interest(route)
	require.True(t, ok, "the peer lost the interest while it was renewed")
	require.Same(t, remoteInterest, j, "the peer replaced the interest: the route flapped")
	require.Equal(t, intentAdds, subSeen[0].Load(), "a renewal added the remote intent again")
	require.Equal(t, interestAdds, pubSeen[1].Load(), "a renewal added the remote interest again")
	select {
	case <-remoteIntent.(*RemoteIntent).Ctx().Done():
		t.Fatal("the remote intent's context ended: its watchdog fired")
	default:
	}
}

// The endpoint renews at least twice per TTL: a renewal that is late or lost still leaves
// another before the peer expires the route. A bare peer reads the registrations an
// endpoint writes and the gaps between them are measured; renewing once per TTL leaves
// no margin and gaps of a full TTL.
func TestRenewalsComeAtLeastTwicePerTTL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	route := fooRoute(t)

	in, peerOut := io.Pipe()
	peerIn, out := io.Pipe()
	t.Cleanup(func() {
		in.Close()
		peerOut.Close()
		peerIn.Close()
		out.Close()
	})
	ep := newEndpointOn(t, ctx, "a", pipeRW{Reader: in, Writer: out}, testTTL)
	t.Cleanup(func() { ep.Close() })
	local, err := dndm.NewPeer("stream", "peer", "", nil)
	require.NoError(t, err)
	remotePeer, err := dndm.NewPeer("stream", "a", "", nil)
	require.NoError(t, err)
	raw := stream.NewWithContext(ctx, local, remotePeer, pipeRW{Reader: peerIn, Writer: peerOut}, nil)
	t.Cleanup(func() { raw.Close() })

	// The peer reads from the start: the pipe is synchronous, so the registration's own
	// write waits for a reader.
	type frame struct {
		at  time.Time
		reg *types.Intent
		err error
	}
	frames := make(chan frame, 16)
	go func() {
		for {
			hdr, msg, err := raw.Read(ctx)
			f := frame{at: time.Now(), err: err}
			if err == nil {
				in, ok := msg.(*types.Intent)
				if !ok {
					f.err = fmt.Errorf("unexpected frame %v", hdr.Type)
				}
				f.reg = in
			}
			frames <- f
			if f.err != nil {
				return
			}
		}
	}()

	_, err = ep.Publish(route)
	require.NoError(t, err)

	// The first frame is the registration; the next ones are renewals. Take enough of
	// them to cover two TTLs.
	const want = 6
	times := make([]time.Time, 0, want)
	for len(times) < want {
		select {
		case f := <-frames:
			require.NoError(t, f.err)
			require.True(t, f.reg.Register)
			require.Equal(t, uint64(testTTL), f.reg.Ttl, "a renewal must carry the same TTL")
			times = append(times, f.at)
		case <-time.After(3 * testTTL):
			t.Fatalf("no renewal within three TTLs (after %d frames)", len(times))
		}
	}
	for i := 1; i < len(times); i++ {
		gap := times[i].Sub(times[i-1])
		require.Less(t, gap, testTTL*9/10, "gap %d between registrations is %v: fewer than two per TTL (%v)", i, gap, testTTL)
	}
}
