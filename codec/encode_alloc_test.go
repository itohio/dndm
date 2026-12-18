//go:build !race

package codec

import (
	"testing"

	"github.com/itohio/dndm"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
)

// Not built under -race: the race detector makes sync.Pool drop items at random, so a
// pooled object is sometimes allocated afresh and the count is not stable.

// EncodeMessage runs once per message written. The frame buffer is pooled; the header it
// puts in front must not cost an allocation of its own either, on a path a microcontroller
// runs for every message.
func TestEncodeMessageAllocatesNothing(t *testing.T) {
	plain, err := dndm.NewRoute("enc.path", &testtypes.Foo{})
	require.NoError(t, err)
	var route dndm.Route = plain // boxed once here: the stream passes the route it already holds
	msg := &testtypes.Foo{Text: "x"}

	allocs := testing.AllocsPerRun(500, func() {
		buf, err := EncodeMessage(msg, route)
		if err != nil {
			t.Fatal(err)
		}
		Release(buf)
	})
	t.Logf("allocs per encoded frame: %v", allocs)
	require.Zero(t, allocs)
}
