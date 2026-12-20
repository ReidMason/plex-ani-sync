// Package ids generates and hashes opaque random identifiers.
package ids

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

const randomLength = 32

// Random returns a URL-safe random identifier.
func Random() string {
	b := make([]byte, randomLength)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Hash returns the SHA-256 digest of id.
func Hash(id string) []byte {
	sum := sha256.Sum256([]byte(id))
	return sum[:]
}
