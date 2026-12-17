// Package fnvroute hashes route names with FNV-1a 64, an 8-byte hash that costs a
// few hundred bytes of flash where SHA-1 pulls in the crypto stack. It is not
// collision resistant: use it when route names are trusted and short ids matter.
// Both peers of a connection must use the same hasher, and the ids differ from
// sha1route's.
package fnvroute

import "hash/fnv"

// Hasher is a dndm.RouteHasher.
type Hasher struct{}

// Sum returns the 8-byte big-endian FNV-1a 64 digest of data.
func (Hasher) Sum(data []byte) []byte {
	h := fnv.New64a()
	h.Write(data)
	return h.Sum(nil)
}
