package store

import (
	"crypto/rand"
	"encoding/hex"
)

// NewID returns a random id with prefix. It panics if the system CSPRNG fails.
func NewID(prefix string) string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return prefix + hex.EncodeToString(buf)
}
