package edge

import (
	"context"
	"io"
	"sync/atomic"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/endpoint/remote"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network"
	"github.com/itohio/dndm/network/stream"
	"google.golang.org/protobuf/proto"
)

var (
	// ErrNoInterest is returned by Out.Send while the host has no interest in the route:
	// the message is dropped. It is dndm's errors.ErrNoInterest.
	ErrNoInterest = errors.ErrNoInterest
	// ErrTooFast is returned by Out.Send when the link has not yet written the messages
	// queued before: the message is dropped. It is dndm's errors.ErrTooFast.
	ErrTooFast = errors.ErrTooFast
	// ErrClosed is returned by Run and In.Recv once the node is closed or its link has
	// failed. It is dndm's errors.ErrClosed.
	ErrClosed = errors.ErrClosed
	// ErrRunning is returned by Run while another Run of the same node is running.
	ErrRunning = errors.New("edge: node already running")
)

const (
	// queueSize is the capacity of each route's channel.
	queueSize = 8
	// recvWait is how long the link reader waits for room on a full In before it drops
	// the message; the reader serves every route, so it must not wait long.
	recvWait = 100 * time.Millisecond
)

// Node is one device's connection to a dndm host over one link.
type Node struct {
	ep      *remote.Endpoint
	running atomic.Bool
}

type options struct {
	conn network.Conn
	ttl  time.Duration
}

// Option configures New.
type Option func(*options)

// WithConn makes the node use conn instead of a plain stream over its link; the link
// argument of New is then not used.
func WithConn(conn network.Conn) Option {
	return func(o *options) { o.conn = conn }
}

// WithTTL sets the time to live of the node's registrations
// (remote.DefaultRegistrationTTL by default). The node renews them every ttl/2; the host
// drops them one ttl after the node is gone. A ttl of 1 ms or less is ignored.
func WithTTL(ttl time.Duration) Option {
	return func(o *options) { o.ttl = ttl }
}

// New connects a node named self over link and starts reading it: the link reader
// goroutine runs from here on, because Publish and Subscribe need the initialised
// endpoint. Run only waits. link is any io.ReadWriter; if it is also an io.Closer, Close
// closes it, otherwise Close waits until a pending Read on it returns.
func New(link io.ReadWriter, self string, opts ...Option) *Node {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	ctx := context.Background()
	local := errors.Must(dndm.NewPeer("", "", self, nil))
	if o.conn == nil {
		o.conn = stream.New(ctx, local, errors.Must(dndm.NewPeer("", "", "", nil)), link, nil)
	}
	ep := remote.New(local, o.conn, queueSize, recvWait, 0)
	if o.ttl > 0 {
		_ = ep.SetTTL(o.ttl) // before Init; a ttl of 1 ms or less keeps the default
	}
	// A new endpoint with a logger and both callbacks always initialises.
	_ = ep.Init(ctx, dndm.NopLogger(), addNothing[dndm.Intent], addNothing[dndm.Interest])
	return &Node{ep: ep}
}

// addNothing is the endpoint's callback for routes the host registers: the node keeps
// no table of its own.
func addNothing[T any](T, dndm.Endpoint) error { return nil }

// Run blocks until ctx ends, then closes the node and returns ctx's error; or until the
// node is closed or its link fails, and returns ErrClosed. It starts no goroutine: the
// link reader started with New. A Run after Close returns ErrClosed at once, and a Run
// while another Run is running returns ErrRunning at once.
func (n *Node) Run(ctx context.Context) error {
	if n.ep.Ctx().Err() != nil {
		return ErrClosed
	}
	if !n.running.CompareAndSwap(false, true) {
		return ErrRunning
	}
	defer n.running.Store(false)
	select {
	case <-ctx.Done():
		n.Close()
		return ctx.Err()
	case <-n.ep.Ctx().Done():
		return ErrClosed
	}
}

// Close closes the link and the routes and waits for the link reader to stop.
func (n *Node) Close() error {
	return n.ep.Close()
}

// Out is a route the node sends on.
type Out[T proto.Message] struct {
	intent dndm.TrySender
}

// Publish registers a route the node sends messages of type T on.
func Publish[T proto.Message](n *Node, path string) (*Out[T], error) {
	var zero T
	route, err := dndm.NewRoute(path, zero)
	if err != nil {
		return nil, err
	}
	intent, err := n.ep.Publish(route)
	if err != nil {
		return nil, err
	}
	return &Out[T]{intent: intent.(dndm.TrySender)}, nil
}

// Send queues m for the link and returns at once; it starts no goroutine and allocates
// nothing. It returns ErrNoInterest while the host has not subscribed and ErrTooFast
// while the link is behind; either way m is dropped. m must not change after Send.
func (o *Out[T]) Send(m T) error {
	sent, err := o.intent.TrySend(m)
	if err != nil {
		return err
	}
	if !sent {
		return ErrTooFast
	}
	return nil
}

// In is a route the node receives on.
type In[T proto.Message] struct {
	interest dndm.Interest
}

// Subscribe registers a route the node receives messages of type T on.
func Subscribe[T proto.Message](n *Node, path string) (*In[T], error) {
	var zero T
	route, err := dndm.NewRoute(path, zero)
	if err != nil {
		return nil, err
	}
	interest, err := n.ep.Subscribe(route)
	if err != nil {
		return nil, err
	}
	return &In[T]{interest: interest}, nil
}

// C is the route's channel, for a select. Every message on it is a T (assert it); it is
// closed when the node closes. Messages are read-only. A typed channel would cost a
// converter goroutine per route, so C carries proto.Message; Recv is the typed path.
func (i *In[T]) C() <-chan proto.Message {
	return i.interest.C()
}

// Recv waits for the next message, until ctx ends. It returns ErrClosed once the node
// is closed. The message is read-only.
func (i *In[T]) Recv(ctx context.Context) (T, error) {
	var zero T
	select {
	case m, ok := <-i.interest.C():
		if !ok {
			return zero, ErrClosed
		}
		return m.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}
