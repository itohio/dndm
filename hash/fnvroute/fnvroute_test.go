package fnvroute

import (
	"encoding/hex"
	"testing"
)

// Reference vectors of FNV-1a 64 (draft-eastlake-fnv, "a" and "foobar").
func TestSumMatchesFNV1a64Vectors(t *testing.T) {
	for in, want := range map[string]string{
		"":       "cbf29ce484222325",
		"a":      "af63dc4c8601ec8c",
		"foobar": "85944171f73967e8",
	} {
		if got := hex.EncodeToString(Hasher{}.Sum([]byte(in))); got != want {
			t.Errorf("Sum(%q) = %s, want %s", in, got, want)
		}
	}
}
