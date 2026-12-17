package sha1route

import (
	"encoding/hex"
	"testing"
)

// Reference vector of SHA-1 ("abc", FIPS 180-1).
func TestSumMatchesSHA1Vector(t *testing.T) {
	const want = "a9993e364706816aba3e25717850c26c9cd0d89d"
	if got := hex.EncodeToString(Hasher{}.Sum([]byte("abc"))); got != want {
		t.Errorf("Sum(abc) = %s, want %s", got, want)
	}
}
