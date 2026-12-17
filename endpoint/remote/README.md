# Remote Endpoint

Remote Endpoint connects another Remote Endpoint via a network.Conn interface.

## Intents

Local Intent is registered only if LocalPeer path matches the prefix of the Route.

Remote Intent is only registered if RemotePeer path matches the prefix of the Route.

## Interests

Local Interest is registered only if RemotePeer path matches the prefix of the Route.

Remote Interest is registered only if LocalPeer path matches the prefix of the Route.

## Initialisation

An endpoint is initialised once, by its owner: the Router, or the Container that
`Add`s it. A second `Init` returns `errors.ErrAlreadyInitialized` and starts nothing; in
particular it never starts a second reader on the connection. `Container.Add` refuses an
endpoint that was initialised before with the same error: the container's callbacks are
what route the endpoint's intents and interests, so an endpoint it did not initialise
would be registered but never wired.

## Registration lifetime

Every intent and interest the endpoint registers at its peer carries a time to live
(TTL), one minute by default. The peer drops a registration it has heard nothing on for
that long: a message sent on the route also counts as hearing from it.

The endpoint keeps its own registrations alive: every TTL/2 it sends each live
registration again, with the same `Intent` or `Interest` message (`Register: true`), so
a route that carries no data does not expire. The peer takes a second `Register` for a
route it already holds as a renewal and only restarts that route's timer. A peer that
stops renewing, because its process died or the line went down without the connection
closing, still loses its routes one TTL later.

One goroutine per endpoint does this together with the ping (it is started even when
pinging is off); it adds no goroutine per route. A renewal pass allocates nothing of its
own. A registration that closes is removed from the renewals before its unregister is
sent.

## Messages

TBD

### Ping-Pong

A Ping-Pong is exchanged with a configured period. Each peer is sending Ping and Pong back.

TODO: Perhaps only exchange OWL messages and estimate TTL from that saving some traffic(Might have issues with patents).

## Basic protocol idea draft

Publish: broadcasts intent to publish data
Subscribe: broadcasts interest in data

At the beginning router tries to connect to peers

When a peer is connected:

- share peers
- share interests
- share intents

When a peer is disconnected:

- remove interests and intents

When router encounters Intent message:

- register intent

When router encounters Interest message:

- register interest

What to do if intent/interest exists locally and we receive one remotely?

- TBD

We have Interest and Intent match:

- register a link only if intent and interest source IDs do not match (allow only remote communication)
- if intent is local and interest remote -> send data to remote
- if intent is remote and interest is local -> receive data from remote
- if both are remote - ignore (relay not supported)

