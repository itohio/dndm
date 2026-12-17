// Package sha1route hashes route names with SHA-1. It produces the ids dndm has
// always used for hashed routes, so peers built before the hasher became pluggable
// keep matching. It is the only package that imports crypto/sha1; a program that
// does not hash routes, or hashes them another way, does not link it.
package sha1route

import "crypto/sha1"

// Hasher is a dndm.RouteHasher. Both peers of a connection must use the same one.
type Hasher struct{}

// Sum returns the 20-byte SHA-1 digest of data.
func (Hasher) Sum(data []byte) []byte {
	h := sha1.Sum(data)
	return h[:]
}
