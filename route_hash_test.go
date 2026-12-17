package dndm

import (
	"testing"

	"github.com/itohio/dndm/errors"
	"github.com/itohio/dndm/hash/fnvroute"
	"github.com/itohio/dndm/hash/sha1route"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hashedRoute is the one place the tests build a hashed route, so the hasher the
// route is built with is chosen in a single line.
func hashedRoute(prefix, path string) (HashedRoute, error) {
	return NewHashedRoute(sha1route.Hasher{}, prefix, path, &testtypes.Foo{})
}

// TestHashedRouteGoldenIDs pins the ids the sha1 hashed route has always produced.
// Peers that hash with sha1 must keep matching ids, so these values were computed
// before the hasher became pluggable (dndm 8febd1a3) and must never change.
func TestHashedRouteGoldenIDs(t *testing.T) {
	for _, c := range []struct{ prefix, path, id string }{
		{"example", "example.path", "m1F+jLCmA+RQL1TkllbKW4cFj8I"},
		{"a", "a", "O+dlql2b2oXGNkUt+ytHeJVCoSo"},
		{"robot", "robot/arm/joint1/state", "fBUp8TTNasCvz1a/NaOLchllVDE"},
		{"sensor.imu", "sensor.imu.left", "TSjOiURiJhK1bibPA5cN6+FHl/E"},
		{"x", "xé/世界", "RoY6HKKNfpIpwtnHOWhCGNG64jY"},
	} {
		r, err := hashedRoute(c.prefix, c.path)
		require.NoError(t, err, c.path)
		assert.Equal(t, c.id, r.ID(), c.path)
		assert.Equal(t, c.prefix+"#"+c.id, r.String(), c.path)
	}
}

// TestHashedRouteBareIDFailsRouteFromString records a finding: the remote endpoint
// puts Route().ID() on the wire (endpoint/remote/wrappers.go:70, 83, 183, 197) and
// the receiver parses it with RouteFromString (endpoint/remote/messages.go:214).
// For a hashed route ID() is the bare hash, which has neither '@' nor '#', so it is
// refused; only String() (prefix#hash) round-trips. Fixing it is not part of making
// the hasher pluggable.
func TestHashedRouteBareIDFailsRouteFromString(t *testing.T) {
	r, err := hashedRoute("example", "example.path")
	require.NoError(t, err)

	_, err = RouteFromString(r.ID())
	assert.ErrorIs(t, err, errors.ErrInvalidRoute, "the bare id, as sent on the wire, is refused")

	back, err := RouteFromString(r.String())
	require.NoError(t, err)
	assert.Equal(t, r.ID(), back.ID(), "prefix#hash round-trips")
}

func TestNewHashedRouteNeedsAHasher(t *testing.T) {
	_, err := NewHashedRoute(nil, "example", "example.path", &testtypes.Foo{})
	assert.ErrorIs(t, err, errors.ErrBadArgument)
}

// TestHashersGiveDifferentIDs documents why both peers must share a hasher: the
// same route name hashes to different wire ids.
func TestHashersGiveDifferentIDs(t *testing.T) {
	a, err := NewHashedRoute(sha1route.Hasher{}, "example", "example.path", &testtypes.Foo{})
	require.NoError(t, err)
	b, err := NewHashedRoute(fnvroute.Hasher{}, "example", "example.path", &testtypes.Foo{})
	require.NoError(t, err)
	assert.NotEqual(t, a.ID(), b.ID())
	assert.Len(t, b.ID(), 11, "8 bytes, unpadded base64")
}
