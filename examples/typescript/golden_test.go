package typescript_test

import (
	"bytes"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/itohio/dndm/types/link"
	"github.com/itohio/dndm/types/p2p"
)

// The example exchanges protobuf payloads, not dndm's framing: the Go side decodes with
// proto.Unmarshal on the generated types (types/link.Hello, types/p2p.Addrbook), as dndm's codec
// does for the payload inside a frame. Go writes golden/*.go.bin, TypeScript writes
// golden/*.ts.bin; each side then reads the other's files and compares the decoded fields.

// The values both sides write and expect (src/main.ts holds the same). The 64-bit integers are
// above 2^53.
func wantHello() *link.Hello {
	return &link.Hello{
		Version:   2,
		Profile:   link.Profile_PROFILE_ZONE_PSK,
		Nonce:     []byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01, 0x02, 0x03},
		MaxFrame:  1024,
		MaxRoutes: 0, // a field at its zero value: not on the wire, read back as 0
		Session:   0xf000000000000001,
	}
}

func wantAddrbook() *p2p.Addrbook {
	return &p2p.Addrbook{Entries: []*p2p.AddrbookEntry{
		{
			Peer:              "tcp://10.0.0.7:7000",
			MaxAttempts:       5,
			DefaultBackoff:    1_000_000_000,
			MaxBackoff:        0xffffffffffffff00,
			BackoffMultiplier: 1.5,
			Attempts:          0, // zero value
			FailedAttempts:    2,
			LastSuccess:       1_766_000_000_000,
			Backoff:           2_000_000_000,
			Persistent:        true,
		},
		{Peer: "serial:///dev/ttyACM0"}, // everything else zero
	}}
}

// field compares one decoded field and says so, by name.
func field[T comparable](t *testing.T, from, name string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("FAIL go reads %s: %s = %v, want %v", from, name, got, want)
		return
	}
	t.Logf("ok   go reads %s: %s = %v", from, name, got)
}

func read(t *testing.T, name string, m proto.Message) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("golden", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(b, m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// checkFiles reads the files one side wrote and compares every decoded field.
func checkFiles(t *testing.T, from, helloFile, addrbookFile string) {
	t.Helper()
	var h link.Hello
	read(t, helloFile, &h)
	w := wantHello()
	field(t, from, "hello.version", h.Version, w.Version)
	field(t, from, "hello.profile", h.Profile, w.Profile)
	field(t, from, "hello.nonce", hex.EncodeToString(h.Nonce), hex.EncodeToString(w.Nonce))
	field(t, from, "hello.max_frame", h.MaxFrame, w.MaxFrame)
	field(t, from, "hello.max_routes", h.MaxRoutes, w.MaxRoutes)
	field(t, from, "hello.session", h.Session, w.Session)

	var a p2p.Addrbook
	read(t, addrbookFile, &a)
	wa := wantAddrbook()
	field(t, from, "addrbook.entries.length", len(a.Entries), len(wa.Entries))
	for i, we := range wa.Entries {
		if i >= len(a.Entries) {
			break
		}
		e, p := a.Entries[i], "addrbook.entries["+strconv.Itoa(i)+"]."
		field(t, from, p+"peer", e.Peer, we.Peer)
		field(t, from, p+"max_attempts", e.MaxAttempts, we.MaxAttempts)
		field(t, from, p+"default_backoff", e.DefaultBackoff, we.DefaultBackoff)
		field(t, from, p+"max_backoff", e.MaxBackoff, we.MaxBackoff)
		field(t, from, p+"backoff_multiplier", e.BackoffMultiplier, we.BackoffMultiplier)
		field(t, from, p+"attempts", e.Attempts, we.Attempts)
		field(t, from, p+"failed_attempts", e.FailedAttempts, we.FailedAttempts)
		field(t, from, p+"last_success", e.LastSuccess, we.LastSuccess)
		field(t, from, p+"backoff", e.Backoff, we.Backoff)
		field(t, from, p+"persistent", e.Persistent, we.Persistent)
	}
}

func writeGo(t *testing.T) {
	t.Helper()
	opts := proto.MarshalOptions{Deterministic: true}
	for name, m := range map[string]proto.Message{"hello.go.bin": wantHello(), "addrbook.go.bin": wantAddrbook()} {
		b, err := opts.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("golden", name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// Needs no node: Go reads the golden files that are checked in (what TypeScript wrote last time).
func TestGoReadsTheCheckedInTypeScriptFiles(t *testing.T) {
	checkFiles(t, "ts files", "hello.ts.bin", "addrbook.ts.bin")
}

// node returns the TypeScript runner, or fails (REQUIRE_TS=1, as CI sets) or skips the test.
func tsx(t *testing.T) string {
	t.Helper()
	bin := filepath.Join("node_modules", ".bin", "tsx")
	_, nodeErr := exec.LookPath("node")
	_, binErr := os.Stat(bin)
	if nodeErr == nil && binErr == nil {
		return bin
	}
	msg := "node and the example's packages (npm ci in examples/typescript) are needed"
	if os.Getenv("REQUIRE_TS") == "1" {
		t.Fatalf("REQUIRE_TS=1: %s (node: %v, %s: %v)", msg, nodeErr, bin, binErr)
	}
	t.Skip(msg + "; set REQUIRE_TS=1 to make this a failure")
	return ""
}

func run(t *testing.T, bin string, arg string) {
	t.Helper()
	cmd := exec.Command(bin, "src/main.ts", arg)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	t.Logf("tsx src/main.ts %s:\n%s", arg, out.String())
	if err != nil {
		t.Errorf("FAIL ts %s: %v", arg, err)
	}
}

// Go writes its files, TypeScript writes its own and reads Go's, then Go reads TypeScript's.
func TestGoAndTypeScriptReadEachOther(t *testing.T) {
	bin := tsx(t)
	writeGo(t)
	run(t, bin, "write")
	run(t, bin, "read")
	checkFiles(t, "ts files", "hello.ts.bin", "addrbook.ts.bin")
}
