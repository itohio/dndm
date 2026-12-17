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
	// registrationTTL is the time to live a local registration asks the peer to give it:
	// the peer drops the route when it hears nothing on it for this long. The endpoint
	// keeps its registrations alive by re-sending them (see renewDivisor).
	registrationTTL = time.Minute

	// renewDivisor sets how often registrations are renewed: every registrationTTL /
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

// pass will re-send every registration once; it does nothing yet.
func (r *renewals) pass(ctx context.Context, conn network.Conn, log dndm.Logger) {}
