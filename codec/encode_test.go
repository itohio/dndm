package codec

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"testing"

	"github.com/itohio/dndm"
	types "github.com/itohio/dndm/types/core"
	testtypes "github.com/itohio/dndm/types/test"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

// The wire must not move: the bytes AppendMessageTo writes for a fixed header and message
// are pinned, and EncodeMessage writes the same bytes AppendMessageTo does for the header
// it built (read back from the frame, since it stamps the time).
func TestEncodedBytesAreUnchanged(t *testing.T) {
	msg := &testtypes.Foo{Text: "hello"}
	hdr := &types.Header{Timestamp: 0x0102030405060708, Type: types.Type_MESSAGE, Route: "enc.path@Foo"}
	got, err := AppendMessageTo(nil, hdr, msg)
	require.NoError(t, err)
	// Computed by hand from the wire format, not by this package: magic, total size 39,
	// header size 24; header = timestamp (field 2), type MESSAGE (field 3), route (field 6);
	// message size 7; Foo{Text:"hello"}.
	const golden = "fadabeda000000290000001a10888e98a8c0e08081011801320c656e632e7061746840466f6f000000070a0568656c6c6f"
	require.Equal(t, golden, hex.EncodeToString(got))

	route, err := dndm.NewRoute("enc.path", &testtypes.Foo{})
	require.NoError(t, err)
	frame, err := EncodeMessage(msg, route)
	require.NoError(t, err)
	defer Release(frame)

	h := headerOf(t, frame)
	require.Equal(t, route.ID(), h.Route)
	require.Equal(t, types.Type_MESSAGE, h.Type)

	again, err := AppendMessageTo(nil, &types.Header{Timestamp: h.Timestamp, Type: h.Type, Route: h.Route}, msg)
	require.NoError(t, err)
	defer Release(again)
	require.True(t, bytes.Equal(again, frame), "EncodeMessage wrote different bytes than AppendMessageTo for the same header")
}

// headerOf reads the header out of a frame: magic, total size, header size, header, ...
func headerOf(t *testing.T, frame []byte) *types.Header {
	t.Helper()
	hSize := int(binary.BigEndian.Uint32(frame[8:12]))
	h := &types.Header{}
	require.NoError(t, proto.Unmarshal(frame[12:12+hSize], h))
	return h
}

// Many goroutines encode at once, as the stream's writers do. Each frame must carry its own
// goroutine's route: a header shared between them would show another goroutine's route, and
// -race would flag the write.
func TestEncodeMessageConcurrentFramesKeepTheirOwnRoute(t *testing.T) {
	msg := &testtypes.Foo{Text: "x"}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		path := "enc.g" + string(rune('a'+g))
		route, err := dndm.NewRoute(path, &testtypes.Foo{})
		require.NoError(t, err)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				frame, err := EncodeMessage(msg, route)
				if err != nil {
					t.Error(err)
					return
				}
				var h types.Header
				hSize := int(binary.BigEndian.Uint32(frame[8:12]))
				if err := proto.Unmarshal(frame[12:12+hSize], &h); err != nil || h.Route != route.ID() {
					t.Errorf("frame carries route %q, want %q (err %v)", h.Route, route.ID(), err)
				}
				Release(frame)
			}
		}()
	}
	wg.Wait()
}
