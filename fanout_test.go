package dndm

import (
	"context"
	stderrors "errors"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/itohio/dndm/errors"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// fakeIntent is the smallest Intent a FanOutIntent can hold: it runs send for each Send.
type fakeIntent struct {
	route    Route
	interest chan Route
	send     func(ctx context.Context, msg proto.Message) error
}

func newFakeIntent(route Route, send func(context.Context, proto.Message) error) *fakeIntent {
	return &fakeIntent{route: route, interest: make(chan Route), send: send}
}

func (f *fakeIntent) Close() error           { return nil }
func (f *fakeIntent) OnClose(func()) Intent  { return f }
func (f *fakeIntent) Route() Route           { return f.route }
func (f *fakeIntent) Interest() <-chan Route { return f.interest }
func (f *fakeIntent) Send(ctx context.Context, m proto.Message) error {
	return f.send(ctx, m)
}

func fanOutOf(t *testing.T, intents ...Intent) (*FanOutIntent, Route) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	f, err := NewFanOutIntent(ctx, route, 1, intents...)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	return f, route
}

// Send on a fan-out of one intent is that intent's Send: it must not start a goroutine,
// a WaitGroup and an error slice to get there. The goroutine count is read from inside
// the intent's Send, which runs on a goroutine of its own today and on the caller's
// after the change.
// stableGoroutines returns the goroutine count once two readings 20 ms apart agree. It does
// not use testify's Eventually, whose own goroutines would be in the count.
func stableGoroutines(t *testing.T) int {
	t.Helper()
	prev := -1
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		n := runtime.NumGoroutine()
		if n == prev {
			return n
		}
		prev = n
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the goroutine count never settled")
	return 0
}

func TestFanOutSendWithOneIntentStartsNoGoroutine(t *testing.T) {
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	var inside int
	one := newFakeIntent(route, func(context.Context, proto.Message) error {
		inside = runtime.NumGoroutine()
		return nil
	})
	f, _ := fanOutOf(t, one)

	before := stableGoroutines(t)
	require.NoError(t, f.Send(context.Background(), &testtypes.Foo{Text: "x"}))
	require.Equal(t, before, inside, "Send ran the intent on a goroutine of its own")
}

func TestFanOutSendWithOneIntentAllocatesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	local := NewIntent(ctx, route, 1)
	c := make(chan proto.Message, 1)
	local.Link(c)
	f, err := NewFanOutIntent(ctx, route, 1, local)
	require.NoError(t, err)
	defer f.Close()

	msg := &testtypes.Foo{Text: "x"}
	bg := context.Background()
	allocs := testing.AllocsPerRun(200, func() {
		if err := f.Send(bg, msg); err != nil {
			t.Fatal(err)
		}
		<-c
	})
	t.Logf("allocs per Send with one intent: %v", allocs)
	require.Zero(t, allocs)
}

// With two or more intents every one receives the message and the errors come back joined,
// with ErrNoInterest hidden unless nobody was interested. These hold before and after.
func TestFanOutSendWithManyIntentsReachesAllAndJoinsErrors(t *testing.T) {
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	var mu sync.Mutex
	got := map[string]int{}
	boom := stderrors.New("boom")
	mk := func(name string, result error) *fakeIntent {
		return newFakeIntent(route, func(_ context.Context, m proto.Message) error {
			mu.Lock()
			got[name]++
			mu.Unlock()
			return result
		})
	}

	f, _ := fanOutOf(t, mk("a", nil), mk("b", boom), mk("c", errors.ErrNoInterest))
	err = f.Send(context.Background(), &testtypes.Foo{})
	require.ErrorIs(t, err, boom)
	require.NotErrorIs(t, err, errors.ErrNoInterest, "an intent without interest is not an error while another one is interested")
	require.Equal(t, map[string]int{"a": 1, "b": 1, "c": 1}, got)

	f2, _ := fanOutOf(t, mk("d", errors.ErrNoInterest), mk("e", errors.ErrNoInterest))
	require.ErrorIs(t, f2.Send(context.Background(), &testtypes.Foo{}), errors.ErrNoInterest)
}

// The error semantics of the one-intent path equal the many-intent path's: an error is
// returned as errors.Join would return it, and ErrNoInterest alone is ErrNoInterest.
func TestFanOutSendWithOneIntentKeepsErrorSemantics(t *testing.T) {
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	boom := stderrors.New("boom")

	f, _ := fanOutOf(t, newFakeIntent(route, func(context.Context, proto.Message) error { return boom }))
	err = f.Send(context.Background(), &testtypes.Foo{})
	require.ErrorIs(t, err, boom)
	require.Equal(t, errors.Join(boom).Error(), err.Error())

	f, _ = fanOutOf(t, newFakeIntent(route, func(context.Context, proto.Message) error { return errors.ErrNoInterest }))
	require.Equal(t, errors.ErrNoInterest, f.Send(context.Background(), &testtypes.Foo{}))

	f, _ = fanOutOf(t)
	require.Equal(t, errors.ErrNoInterest, f.Send(context.Background(), &testtypes.Foo{}), "no intents at all")

	f, _ = fanOutOf(t, newFakeIntent(route, func(context.Context, proto.Message) error { return nil }))
	require.Equal(t, errors.ErrInvalidType, f.Send(context.Background(), &testtypes.Bar{}))
}

// Cancellation behaves the same in both paths: the context Send was given reaches the
// intent, and Send returns what the intent returns for it, after the intent returns.
func TestFanOutSendPassesTheContextToTheIntents(t *testing.T) {
	route, err := NewRoute("fan.path", &testtypes.Foo{})
	require.NoError(t, err)
	for _, n := range []int{1, 2} {
		started := make(chan struct{}, n)
		intents := make([]Intent, n)
		for k := range intents {
			intents[k] = newFakeIntent(route, func(ctx context.Context, _ proto.Message) error {
				started <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			})
		}
		f, _ := fanOutOf(t, intents...)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- f.Send(ctx, &testtypes.Foo{}) }()
		for k := 0; k < n; k++ {
			<-started
		}
		cancel()
		select {
		case err := <-done:
			require.ErrorIs(t, err, context.Canceled, "%d intent(s)", n)
		case <-time.After(2 * time.Second):
			t.Fatalf("%d intent(s): Send did not return after its context was cancelled", n)
		}
	}
}
