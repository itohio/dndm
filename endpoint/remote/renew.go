package remote

import (
	"context"
	"sync"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/network"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultRegistrationTTL is the time to live a local registration asks the peer to
	// give it, unless SetTTL changes it: the peer drops the route when it hears nothing on
	// it for this long. The endpoint keeps its registrations alive by re-sending them (see
	// renewDivisor).
	DefaultRegistrationTTL = time.Minute

	// renewDivisor sets how often registrations are renewed: every registration TTL /
	// renewDivisor. With 2 a registration is sent twice per TTL, so one renewal that is
	// lost or late still leaves a second one before the peer expires the route. A peer
	// that is gone stops renewing, so its routes still expire after one TTL.
	renewDivisor = 2
)

// registration is a Register message the peer must keep hearing, for one route.
type registration struct {
	route dndm.Route
	msg   proto.Message
}

// renewals holds the live local registrations of one endpoint, keyed by kind and route,
// and re-sends them. The zero value is ready to use.
type renewals struct {
	mu    sync.Mutex
	regs  map[string]registration
	batch []registration // scratch for pass; used by one goroutine only
}

// add starts renewing a registration. msg is shared and never modified.
func (r *renewals) add(key string, route dndm.Route, msg proto.Message) {
	r.mu.Lock()
	if r.regs == nil {
		r.regs = make(map[string]registration)
	}
	r.regs[key] = registration{route: route, msg: msg}
	r.mu.Unlock()
}

// remove stops renewing a registration; removing an unknown key is a no-op.
func (r *renewals) remove(key string) {
	r.mu.Lock()
	delete(r.regs, key)
	r.mu.Unlock()
}

// pass re-sends every registration once. It copies the registrations under the lock and
// writes outside it, so a slow write never blocks add or remove; a registration removed
// meanwhile may still be sent once more, and the peer drops it after its TTL. After the
// first pass it allocates nothing itself. Only one goroutine may call pass.
func (r *renewals) pass(ctx context.Context, conn network.Conn, log dndm.Logger) {
	r.mu.Lock()
	r.batch = r.batch[:0]
	for _, g := range r.regs {
		r.batch = append(r.batch, g)
	}
	r.mu.Unlock()

	for i := range r.batch {
		if ctx.Err() != nil {
			break
		}
		g := r.batch[i]
		if err := conn.Write(ctx, g.route, g.msg); err != nil {
			log.Warn("renew registration", "route", g.route, "err", err)
		}
	}
	clear(r.batch) // do not keep closed routes alive through the scratch slice
}
