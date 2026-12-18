package edge_test

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"runtime/pprof"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/edge"
	"github.com/itohio/dndm/endpoint/remote"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network/stream"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
)

// The edge's peer in these tests is today's host side, unchanged: a Router over a
// Container holding a remote endpoint on a context stream. The edge state route carries
// Foo (edge to host); the target route carries Bar (host to edge).
const (
	statePath  = "arm.state"
	targetPath = "arm.target"
	wait       = 5 * time.Second
)

// line is one end of an in-memory serial line.
type line struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (l line) Read(p []byte) (int, error)  { return l.r.Read(p) }
func (l line) Write(p []byte) (int, error) { return l.w.Write(p) }
func (l line) Close() error {
	l.r.Close()
	return l.w.Close()
}

func newLine() (host, device line) {
	hr, dw := io.Pipe()
	dr, hw := io.Pipe()
	return line{r: hr, w: hw}, line{r: dr, w: dw}
}

// newHost builds today's host side on rw. ttl 0 keeps the default registration TTL.
func newHost(t *testing.T, ctx context.Context, rw io.ReadWriter, ttl time.Duration) *dndm.Router {
	t.Helper()
	self := errors.Must(dndm.NewPeer("serial", "host", "", nil))
	peer := errors.Must(dndm.NewPeer("serial", "arm", "", nil))
	ep := remote.New(self, stream.NewWithContext(ctx, self, peer, rw, nil), 10, time.Second, 0)
	if ttl > 0 {
		ep.SetTTL(ttl)
	}
	container := dndm.NewContainer("host", 10)
	router, err := dndm.New(dndm.WithContext(ctx), dndm.WithQueueSize(10), dndm.WithEndpoint(container))
	require.NoError(t, err)
	require.NoError(t, container.Add(ep))
	t.Cleanup(func() { ep.Close() })
	return router
}

// pair is a host and an edge node joined by a line, with the edge's two routes and the
// host's matching subscription and publication.
type pair struct {
	ctx     context.Context
	cancel  context.CancelFunc
	hostRW  line
	node    *edge.Node
	state   *edge.Out[*testtypes.Foo]
	target  *edge.In[*testtypes.Bar]
	hostIn  dndm.Interest
	hostOut dndm.Intent
	run     chan error
}

// newPair builds the host and the edge; build, if not nil, constructs the node instead
// of edge.New (to label its goroutines). The node runs on its own goroutine.
func newPair(t *testing.T, ttl time.Duration, build func(func())) *pair {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hostRW, devRW := newLine()
	t.Cleanup(func() {
		hostRW.Close()
		devRW.Close()
	})
	router := newHost(t, ctx, hostRW, ttl)

	p := &pair{ctx: ctx, cancel: cancel, hostRW: hostRW, run: make(chan error, 1)}
	if build == nil {
		build = func(f func()) { f() }
	}
	build(func() {
		var opts []edge.Option
		if ttl > 0 {
			opts = append(opts, edge.WithTTL(ttl))
		}
		p.node = edge.New(devRW, "arm", opts...)
		var err error
		p.state, err = edge.Publish[*testtypes.Foo](p.node, statePath)
		require.NoError(t, err)
		p.target, err = edge.Subscribe[*testtypes.Bar](p.node, targetPath)
		require.NoError(t, err)
	})
	t.Cleanup(func() { p.node.Close() })
	go func() { p.run <- p.node.Run(ctx) }()

	var err error
	p.hostIn, err = router.Subscribe(statePath, &testtypes.Foo{})
	require.NoError(t, err)
	p.hostOut, err = router.Publish(targetPath, &testtypes.Bar{})
	require.NoError(t, err)
	return p
}

// edgeSendUntilLinked sends on the edge until the host's interest has crossed the line.
func (p *pair) edgeSendUntilLinked(t *testing.T, m *testtypes.Foo) {
	t.Helper()
	var err error
	require.Eventually(t, func() bool {
		err = p.state.Send(m)
		return err == nil
	}, wait, 5*time.Millisecond, "edge Send: %v", err)
}

// hostSendUntilLinked sends on the host until the edge's interest has crossed the line.
func (p *pair) hostSendUntilLinked(t *testing.T, m *testtypes.Bar) {
	t.Helper()
	var err error
	require.Eventually(t, func() bool {
		ctx, cancel := context.WithTimeout(p.ctx, 100*time.Millisecond)
		defer cancel()
		err = p.hostOut.Send(ctx, m)
		return err == nil
	}, wait, 5*time.Millisecond, "host Send: %v", err)
}

func (p *pair) hostReceive(t *testing.T) *testtypes.Foo {
	t.Helper()
	select {
	case m := <-p.hostIn.C():
		foo, ok := m.(*testtypes.Foo)
		require.True(t, ok, "host got %T", m)
		return foo
	case <-time.After(wait):
		t.Fatal("the host received nothing")
		return nil
	}
}

func (p *pair) edgeReceive(t *testing.T) *testtypes.Bar {
	t.Helper()
	select {
	case m := <-p.target.C():
		bar, ok := m.(*testtypes.Bar)
		require.True(t, ok, "edge got %T", m)
		return bar
	case <-time.After(wait):
		t.Fatal("the edge received nothing")
		return nil
	}
}

// A state the edge publishes reaches the host's subscriber, and targets the host sends
// reach the edge, through C and through Recv.
func TestStateReachesTheHostAndTargetsReachTheEdge(t *testing.T) {
	p := newPair(t, 0, nil)

	p.edgeSendUntilLinked(t, &testtypes.Foo{Text: "state 1"})
	require.Equal(t, "state 1", p.hostReceive(t).Text)

	p.hostSendUntilLinked(t, &testtypes.Bar{A: 7})
	require.EqualValues(t, 7, p.edgeReceive(t).A)

	require.NoError(t, p.hostOut.Send(p.ctx, &testtypes.Bar{A: 8}))
	ctx, cancel := context.WithTimeout(p.ctx, wait)
	defer cancel()
	bar, err := p.target.Recv(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 8, bar.A)

	// Run ends with its context and closes the node.
	p.cancel()
	select {
	case err := <-p.run:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(wait):
		t.Fatal("Run did not return after its context ended")
	}
}

// Before the host subscribes, Send drops the message and returns ErrNoInterest at once:
// the arm's control loop must never wait for a host.
func TestSendBeforeTheHostSubscribesReturnsErrNoInterestAtOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hostRW, devRW := newLine()
	defer hostRW.Close()
	newHost(t, ctx, hostRW, 0)
	n := edge.New(devRW, "arm")
	defer n.Close()
	state, err := edge.Publish[*testtypes.Foo](n, statePath)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() { done <- state.Send(&testtypes.Foo{Text: "nobody listens"}) }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, edge.ErrNoInterest)
	case <-time.After(time.Second):
		t.Fatal("Send blocked with no interest")
	}
}

// Registrations carry a TTL. With a short one, both directions must still work after the
// line was idle for several TTLs: the registrations are renewed.
func TestRoutesStillWorkAfterIdlingPastTheTTL(t *testing.T) {
	const ttl = 200 * time.Millisecond
	p := newPair(t, ttl, nil)
	p.edgeSendUntilLinked(t, &testtypes.Foo{Text: "before"})
	require.Equal(t, "before", p.hostReceive(t).Text)
	p.hostSendUntilLinked(t, &testtypes.Bar{A: 1})
	require.EqualValues(t, 1, p.edgeReceive(t).A)

	time.Sleep(5 * ttl)

	require.NoError(t, p.state.Send(&testtypes.Foo{Text: "after"}), "the host's interest expired")
	require.Equal(t, "after", p.hostReceive(t).Text)
	ctx, cancel := context.WithTimeout(p.ctx, time.Second)
	defer cancel()
	require.NoError(t, p.hostOut.Send(ctx, &testtypes.Bar{A: 2}), "the edge's interest expired")
	require.EqualValues(t, 2, p.edgeReceive(t).A)
}

// Run is the node's one wait: a second Run while one is running, and a Run after Close,
// return an error at once instead of waiting or panicking.
func TestSecondRunAndRunAfterCloseReturnErrors(t *testing.T) {
	p := newPair(t, 0, nil)
	p.edgeSendUntilLinked(t, &testtypes.Foo{Text: "up"})
	p.hostReceive(t)

	// Two Runs: whichever starts second returns ErrRunning at once.
	second := make(chan error, 1)
	go func() { second <- p.node.Run(p.ctx) }()
	running := p.run
	select {
	case err := <-second:
		require.ErrorIs(t, err, edge.ErrRunning)
	case err := <-p.run:
		require.ErrorIs(t, err, edge.ErrRunning)
		running = second
	case <-time.After(time.Second):
		t.Fatal("a second Run waited instead of returning an error")
	}

	require.NoError(t, p.node.Close())
	select {
	case err := <-running:
		require.ErrorIs(t, err, edge.ErrClosed)
	case <-time.After(wait):
		t.Fatal("Run did not return after Close")
	}
	done := make(chan error, 1)
	go func() { done <- p.node.Run(context.Background()) }()
	select {
	case err := <-done:
		require.ErrorIs(t, err, edge.ErrClosed)
	case <-time.After(time.Second):
		t.Fatal("Run after Close waited instead of returning an error")
	}
}

// When the line closes, Run returns, so the program can notice and reconnect.
func TestRunReturnsWhenTheLinkCloses(t *testing.T) {
	p := newPair(t, 0, nil)
	p.edgeSendUntilLinked(t, &testtypes.Foo{Text: "up"})
	p.hostReceive(t)

	p.hostRW.Close()
	select {
	case err := <-p.run:
		require.ErrorIs(t, err, edge.ErrClosed)
	case <-time.After(wait):
		t.Fatal("Run did not return after the link closed")
	}
}

// Every goroutine costs a 2 KiB stack on a microcontroller. The edge starts its reader
// and its renewal timer, plus one goroutine per route the host registers: a forwarder
// for each host interest and a TTL watchdog for each host intent. With the host
// subscribed to one route and publishing one, that is 4. Run is the caller's goroutine.
func TestEdgeGoroutines(t *testing.T) {
	label := pprof.Labels("side", "edge")
	p := newPair(t, 0, func(f func()) {
		pprof.Do(context.Background(), label, func(context.Context) { f() })
	})
	p.edgeSendUntilLinked(t, &testtypes.Foo{Text: "up"})
	p.hostReceive(t)
	p.hostSendUntilLinked(t, &testtypes.Bar{A: 1})
	p.edgeReceive(t)

	const want = 4
	var got int
	require.Eventually(t, func() bool {
		got = countLabelled(t, `"side":"edge"`)
		return got == want
	}, wait, 10*time.Millisecond, "edge goroutines: got %d, want %d", got, want)
	t.Logf("edge goroutines with the host subscribed to 1 route and publishing 1: %d", got)
}

// countLabelled counts the live goroutines whose pprof labels contain label.
func countLabelled(t *testing.T, label string) int {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, pprof.Lookup("goroutine").WriteTo(&buf, 1))
	// debug=1 groups goroutines by stack: "N @ pc pc ...", then "# labels: {...}".
	count, group := 0, 0
	sc := bufio.NewScanner(&buf)
	for sc.Scan() {
		s := sc.Text()
		if n, _, ok := strings.Cut(s, " @ "); ok {
			if v, err := strconv.Atoi(n); err == nil {
				group = v
			}
			continue
		}
		if strings.HasPrefix(s, "# labels:") && strings.Contains(s, label) {
			count += group
		}
	}
	require.NoError(t, sc.Err())
	return count
}

// tripwire is a link that must never be touched: with WithConn the node talks over the conn it was given, and New's link argument is not used.
type tripwire struct{ t *testing.T }

func (w tripwire) Read([]byte) (int, error) {
	w.t.Error("the link was read although WithConn was given")
	return 0, io.EOF
}
func (w tripwire) Write([]byte) (int, error) {
	w.t.Error("the link was written although WithConn was given")
	return 0, io.EOF
}

// WithConn makes the node use the conn it is given: a state the node publishes reaches the host over that conn, and the link argument of New is never read or written.
func TestWithConnReplacesTheLink(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hostRW, devRW := newLine()
	t.Cleanup(func() {
		hostRW.Close()
		devRW.Close()
	})
	router := newHost(t, ctx, hostRW, 0)
	local := errors.Must(dndm.NewPeer("", "", "arm", nil))
	conn := stream.NewWithContext(ctx, local, errors.Must(dndm.NewPeer("", "", "", nil)), devRW, nil)

	node := edge.New(tripwire{t}, "arm", edge.WithConn(conn))
	t.Cleanup(func() { node.Close() })
	out, err := edge.Publish[*testtypes.Foo](node, statePath)
	require.NoError(t, err)
	in, err := router.Subscribe(statePath, &testtypes.Foo{})
	require.NoError(t, err)

	require.Eventually(t, func() bool { return out.Send(&testtypes.Foo{Text: "over the conn"}) == nil }, wait, 5*time.Millisecond)
	select {
	case m := <-in.C():
		require.Equal(t, "over the conn", m.(*testtypes.Foo).Text)
	case <-time.After(wait):
		t.Fatal("the host received nothing over the given conn")
	}
}
