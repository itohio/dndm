package dndm

import (
	"context"
	"testing"
	"time"

	"github.com/itohio/dndm/errors"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func linkedIntent(t *testing.T, size int) (*LocalIntent, chan proto.Message) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	route, err := NewRoute("try.path", &testtypes.Foo{})
	require.NoError(t, err)
	in := NewIntent(ctx, route, 1)
	c := make(chan proto.Message, size)
	in.Link(c)
	return in, c
}

// TrySend delivers when there is room, reports "not sent, no error" when the channel is
// full, and never waits.
func TestTrySendDeliversOrReportsFull(t *testing.T) {
	in, c := linkedIntent(t, 1)

	sent, err := in.TrySend(&testtypes.Foo{Text: "a"})
	require.NoError(t, err)
	require.True(t, sent)

	start := time.Now()
	sent, err = in.TrySend(&testtypes.Foo{Text: "b"})
	require.NoError(t, err)
	require.False(t, sent, "the channel is full: not sent")
	require.Less(t, time.Since(start), 50*time.Millisecond, "TrySend waited")
	require.Len(t, c, 1)
	require.Equal(t, "a", (<-c).(*testtypes.Foo).Text)
}

// TrySend keeps Send's errors: no link, wrong type, closed intent.
func TestTrySendErrors(t *testing.T) {
	in, _ := linkedIntent(t, 1)

	_, err := in.TrySend(&testtypes.Bar{})
	require.ErrorIs(t, err, errors.ErrInvalidType)

	in.Link(nil)
	_, err = in.TrySend(&testtypes.Foo{})
	require.ErrorIs(t, err, errors.ErrNoInterest)

	in2, _ := linkedIntent(t, 1)
	require.NoError(t, in2.Close())
	sent, err := in2.TrySend(&testtypes.Foo{})
	require.Error(t, err)
	require.False(t, sent)
}

func TestTrySendAllocatesNothing(t *testing.T) {
	in, c := linkedIntent(t, 1)
	msg := &testtypes.Foo{Text: "x"}
	allocs := testing.AllocsPerRun(200, func() {
		if sent, err := in.TrySend(msg); !sent || err != nil {
			t.Fatal(sent, err)
		}
		<-c
	})
	require.Zero(t, allocs)
}

// IntentByID finds an intent by the ID string a frame header carries, parsing nothing, and
// finds hashed routes too, whose bare ID RouteFromString rejects.
func TestLinkerIntentByID(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := NewLinker(ctx, NopLogger(), 4,
		func(Intent) error { return nil }, func(Interest) error { return nil }, nil)

	plain, err := NewRoute("by.id", &testtypes.Foo{})
	require.NoError(t, err)
	hashed, err := hashedRoute("by", "by.id.hashed")
	require.NoError(t, err)
	pi, err := l.AddIntent(plain)
	require.NoError(t, err)
	hi, err := l.AddIntent(hashed)
	require.NoError(t, err)

	got, ok := l.IntentByID(plain.ID())
	require.True(t, ok)
	require.Same(t, pi, got)
	got, ok = l.IntentByID(hashed.ID())
	require.True(t, ok, "the hashed route's bare ID was not found")
	require.Same(t, hi, got)

	_, ok = l.IntentByID("no.such@id")
	require.False(t, ok)
}
