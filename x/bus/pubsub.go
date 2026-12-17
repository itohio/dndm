package bus

import (
	"github.com/itohio/dndm"
	"google.golang.org/protobuf/proto"
)

// PubSub is everything x/bus asks of the thing it publishes and subscribes on:
// the two calls of *dndm.Router. It is declared here, by its consumer, so a
// caller with no Router (an edge node, a test fake) can use x/bus too.
//
// *dndm.Router satisfies it unchanged. *remote.Endpoint does not: it takes a
// dndm.Route, not a path and a message, and is not meant to be passed here.
type PubSub interface {
	Publish(path string, msg proto.Message, opt ...dndm.PubOpt) (dndm.Intent, error)
	Subscribe(path string, msg proto.Message, opt ...dndm.SubOpt) (dndm.Interest, error)
}

var _ PubSub = (*dndm.Router)(nil)
