package bus

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/itohio/dndm"
	types "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// loopback is a PubSub that is not a *dndm.Router: it has no endpoints, no
// context and no routing, only the two calls x/bus needs. It delivers every
// published message to every subscriber of the same path, in memory.
type loopback struct {
	mu        sync.Mutex
	subs      map[string][]*loopInterest
	published []string
	sub       []string
}

func newLoopback() *loopback { return &loopback{subs: map[string][]*loopInterest{}} }

func (l *loopback) Publish(path string, msg proto.Message, _ ...dndm.PubOpt) (dndm.Intent, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.published = append(l.published, path)
	in := &loopIntent{l: l, path: path, interest: make(chan dndm.Route, 1)}
	in.interest <- nil // a subscriber is always there: the first Send must not block
	return in, nil
}

func (l *loopback) Subscribe(path string, msg proto.Message, _ ...dndm.SubOpt) (dndm.Interest, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sub = append(l.sub, path)
	i := &loopInterest{path: path, c: make(chan proto.Message, 4)}
	l.subs[path] = append(l.subs[path], i)
	return i, nil
}

type loopIntent struct {
	l        *loopback
	path     string
	interest chan dndm.Route
}

func (i *loopIntent) Close() error                { return nil }
func (i *loopIntent) OnClose(func()) dndm.Intent  { return i }
func (i *loopIntent) Route() dndm.Route           { return nil }
func (i *loopIntent) Interest() <-chan dndm.Route { return i.interest }
func (i *loopIntent) Send(_ context.Context, m proto.Message) error {
	i.l.mu.Lock()
	subs := append([]*loopInterest(nil), i.l.subs[i.path]...)
	i.l.mu.Unlock()
	for _, s := range subs {
		s.c <- m
	}
	return nil
}

type loopInterest struct {
	path string
	c    chan proto.Message
}

func (i *loopInterest) Close() error                 { return nil }
func (i *loopInterest) OnClose(func()) dndm.Interest { return i }
func (i *loopInterest) Route() dndm.Route            { return nil }
func (i *loopInterest) C() <-chan proto.Message      { return i.c }

// TestBusNeedsOnlyPublishAndSubscribe pins that x/bus depends on a narrow
// PubSub, not on *dndm.Router: a producer and a consumer built on a fake that
// has nothing but Publish and Subscribe deliver a message end to end.
func TestBusNeedsOnlyPublishAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fake := newLoopback()

	consumer, err := NewConsumer[*types.Foo](ctx, fake, "narrow.path")
	require.NoError(t, err)
	producer, err := NewProducer[*types.Foo](ctx, fake, "narrow.path")
	require.NoError(t, err)

	require.NoError(t, producer.Send(ctx, &types.Foo{Text: "hello"}))
	got, err := consumer.Receive(ctx)
	require.NoError(t, err)
	require.Equal(t, "hello", got.Text)
}

// TestModuleCallerServiceTakeAPubSub pins the same for the other constructors:
// each one asks its PubSub for the paths it was given, and nothing else.
func TestModuleCallerServiceTakeAPubSub(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	fake := newLoopback()

	m := NewModule(ctx, fake)
	_, err := AddInput[*types.Foo](m, "mod.in")
	require.NoError(t, err)
	_, err = AddOutput[*types.Foo](m, "mod.out")
	require.NoError(t, err)

	_, err = NewCaller[*types.Foo, *types.Foo](ctx, fake, "call.req", "call.resp")
	require.NoError(t, err)
	_, err = NewService[*types.Foo, *types.Foo](ctx, fake, "svc.req", "svc.resp")
	require.NoError(t, err)

	require.ElementsMatch(t, []string{"mod.out", "call.req", "svc.resp"}, fake.published)
	require.ElementsMatch(t, []string{"mod.in", "call.resp", "svc.req"}, fake.sub)
}

// TestRouterIsAPubSub pins that the real Router still satisfies the interface,
// so every existing caller that passes a *dndm.Router compiles unchanged.
func TestRouterIsAPubSub(t *testing.T) {
	var _ PubSub = (*dndm.Router)(nil)
}
