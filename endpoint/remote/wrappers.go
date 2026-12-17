package remote

import (
	"context"
	"time"

	"github.com/itohio/dndm"
	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/network"
	types "github.com/itohio/dndm/types/core"
	"google.golang.org/protobuf/proto"
)

var (
	_ dndm.RemoteIntent   = (*RemoteIntent)(nil)
	_ dndm.RemoteInterest = (*RemoteInterest)(nil)
)

const DefaultTimeToLive = time.Hour * 24 * 30 * 365

type Watchdog struct {
	*time.Timer
	ttl time.Duration
}

func newWatchdog(ttlU uint64) *Watchdog {
	ttl := DefaultTimeToLive
	if ttlU > uint64(time.Millisecond) {
		ttl = time.Duration(ttlU)
	}
	return &Watchdog{
		Timer: time.NewTimer(ttl),
		ttl:   ttl,
	}
}

func (wd *Watchdog) Reset() {
	wd.Timer.Reset(wd.ttl)
}

type RemoteIntent struct {
	*dndm.LocalIntent
	log    dndm.Logger
	remote network.Conn
	cfg    *types.Intent
	wd     *Watchdog
}

type LocalIntent struct {
	*dndm.LocalIntent
	log    dndm.Logger
	remote network.Conn
	reg    *renewals
	key    string
}

// wrapLocalIntent registers the intent with the peer for ttl and has reg renew that
// registration until the intent closes.
func wrapLocalIntent(log dndm.Logger, remote network.Conn, reg *renewals, ttl time.Duration) dndm.IntentWrapperFunc {
	return func(ii dndm.IntentInternal) (dndm.IntentInternal, error) {
		li, ok := ii.(*dndm.LocalIntent)
		if !ok {
			return nil, errors.ErrLocalIntent
		}

		ret := &LocalIntent{
			LocalIntent: li,
			log:         log,
			remote:      remote,
			reg:         reg,
			key:         "intent:" + li.Route().ID(),
		}

		msg := &types.Intent{
			Route:    li.Route().ID(),
			Ttl:      uint64(ttl),
			Register: true,
		}
		ctx, cancel := context.WithTimeout(li.Ctx(), time.Second)
		err := remote.Write(ctx, li.Route(), msg)
		cancel()
		log.Info("LocalIntent", "send", "Intent.Register", "err", err)
		if err == nil {
			reg.add(ret.key, li.Route(), msg)
			li.OnClose(func() { reg.remove(ret.key) })
		}
		return ret, err
	}
}

func (i *LocalIntent) Close() error {
	i.reg.remove(i.key) // before the unregister, so a renewal cannot register it again
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	werr := i.remote.Write(ctx, i.LocalIntent.Route(), &types.Intent{
		Route:    i.LocalIntent.Route().ID(),
		Register: false,
	})
	cancel()
	i.log.Info("LocalIntent", "send", "Intent.Close", "err", werr)
	cerr := i.LocalIntent.Close()
	return errors.Join(werr, cerr)
}

func (i *LocalIntent) Send(ctx context.Context, msg proto.Message) error {
	return i.LocalIntent.Send(ctx, msg)
}
func (i *LocalIntent) Link(c chan<- proto.Message) {
	i.LocalIntent.Link(c)
}

// wrapRemoteIntent returns an intent wrapper that embeds remote
// wrap command and local intent into a RemoteIntent. It will start a watchdog timer
// that when expired will close the intent.
func wrapRemoteIntent(log dndm.Logger, remote network.Conn, ri *types.Intent) dndm.IntentWrapperFunc {
	return func(ii dndm.IntentInternal) (dndm.IntentInternal, error) {
		li, ok := ii.(*dndm.LocalIntent)
		if !ok {
			return nil, errors.ErrLocalIntent
		}

		ret := &RemoteIntent{
			LocalIntent: li,
			log:         log,
			remote:      remote,
			cfg:         ri,
			wd:          newWatchdog(ri.Ttl),
		}

		go func() {
			defer ret.Close()
			for {
				select {
				case <-li.Ctx().Done():
					return
				case <-ret.wd.C:
					log.Info("ttl reached", "ttl", ret.wd.ttl, "intent", li.Route())
					return
				}
			}
		}()

		return ret, nil
	}
}

func (i *RemoteIntent) Send(ctx context.Context, msg proto.Message) error {
	i.wd.Reset()
	return i.LocalIntent.Send(ctx, msg)
}

func (i *RemoteIntent) Close() error {
	i.log.Info("RemoteIntent close")
	i.wd.Reset()
	return i.LocalIntent.Close()
}

func (i *RemoteIntent) Link(c chan<- proto.Message) {
	i.wd.Reset()
	i.LocalIntent.Link(c)
}

// Peer returns the remote peer that published this intent; it makes RemoteIntent a dndm.RemoteIntent.
func (i *RemoteIntent) Peer() dndm.Peer {
	return i.remote.Remote()
}

type RemoteInterest struct {
	*dndm.LocalInterest
	log    dndm.Logger
	remote network.Conn
	cfg    *types.Interest
	wd     *Watchdog
}

type LocalInterest struct {
	*dndm.LocalInterest
	log    dndm.Logger
	remote network.Conn
	reg    *renewals
	key    string
}

// wrapLocalInterest registers the interest with the peer for ttl and has reg renew that
// registration until the interest closes.
func wrapLocalInterest(log dndm.Logger, remote network.Conn, reg *renewals, ttl time.Duration) dndm.InterestWrapperFunc {
	return func(ii dndm.InterestInternal) (dndm.InterestInternal, error) {
		li, ok := ii.(*dndm.LocalInterest)
		if !ok {
			return nil, errors.ErrLocalIntent
		}
		ret := &LocalInterest{
			LocalInterest: li,
			log:           log,
			remote:        remote,
			reg:           reg,
			key:           "interest:" + li.Route().ID(),
		}

		msg := &types.Interest{
			Route:    li.Route().ID(),
			Ttl:      uint64(ttl),
			Register: true,
		}
		ctx, cancel := context.WithTimeout(li.Ctx(), time.Second)
		err := remote.Write(ctx, li.Route(), msg)
		cancel()
		log.Info("LocalInterest", "send", "Intent.Register", "err", err)
		if err == nil {
			reg.add(ret.key, li.Route(), msg)
			li.OnClose(func() { reg.remove(ret.key) })
		}

		return ret, err
	}
}

func (i *LocalInterest) Close() error {
	i.reg.remove(i.key) // before the unregister, so a renewal cannot register it again
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	werr := i.remote.Write(ctx, i.LocalInterest.Route(), &types.Interest{
		Route:    i.LocalInterest.Route().ID(),
		Register: false,
	})
	cancel()
	i.log.Info("LocalInterest", "send", "Intent.Register", "err", werr)
	cerr := i.LocalInterest.Close()
	return errors.Join(werr, cerr)
}

func wrapRemoteInterest(log dndm.Logger, remote network.Conn, ri *types.Interest) dndm.InterestWrapperFunc {
	return func(ii dndm.InterestInternal) (dndm.InterestInternal, error) {
		li, ok := ii.(*dndm.LocalInterest)
		if !ok {
			return nil, errors.ErrLocalIntent
		}
		ret := &RemoteInterest{
			LocalInterest: li,
			log:           log,
			remote:        remote,
			cfg:           ri,
			wd:            newWatchdog(ri.Ttl),
		}

		go func() {
			defer li.Close()
			for {
				select {
				case <-li.Ctx().Done():
					return
				case <-ret.wd.C:
					log.Info("ttl reached", "ttl", ret.wd.ttl, "interest", li.Route())
					return
				case m, ok := <-li.C():
					if !ok || m == nil {
						// The interest closed: Close cancels the context, then closes C, and
						// select may pick the closed channel first. Never forward its zero
						// value (DND-008 G4).
						return
					}
					if err := remote.Write(li.Ctx(), li.Route(), m); err != nil {
						log.Error("remote interest write", "err", err, "route", li.Route())
					}
					ret.wd.Reset()
				}
			}
		}()

		return ret, nil
	}
}

func (i *RemoteInterest) Close() error {
	i.log.Info("RemoteInterest close")
	i.wd.Reset()
	return i.LocalInterest.Close()
}

// Peer returns the remote peer that registered this interest; it makes RemoteInterest a
// dndm.RemoteInterest. Its channel has one reader, the forwarder to that peer (DND-003).
func (i *RemoteInterest) Peer() dndm.Peer {
	return i.remote.Remote()
}
