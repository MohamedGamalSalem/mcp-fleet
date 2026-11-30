// Package auth creates and checks fleet secrets.
// Tokens and machine credentials are stored only as SHA-256 hashes.
// Comparison of those hashes uses crypto/subtle.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
)

// HashSecret returns the SHA-256 of secret. Callers store the result, never secret.
func HashSecret(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	out := make([]byte, len(sum))
	copy(out, sum[:])
	return out
}

// SecretEqual reports whether a and b are identical without leaking the
// differing byte through a short-circuit compare. Length differs only for
// corrupt rows; hashes produced by HashSecret are always 32 bytes.
func SecretEqual(a, b []byte) bool {
	if len(a) != len(b) {
		subtle.ConstantTimeCompare(a, a)
		return false
	}
	return subtle.ConstantTimeCompare(a, b) == 1
}

// NewSecret returns a prefix+base64url token and the hash to store.
func NewSecret(prefix string) (raw string, hash []byte, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", nil, err
	}
	raw = prefix + base64.RawURLEncoding.EncodeToString(buf)
	return raw, HashSecret(raw), nil
}

// enrollmentAlphabet is Crockford-like base32 without characters that are
// easy to misread. Its length is 32, so a uniform byte maps onto it with no bias.
const enrollmentAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NewEnrollmentCode returns a one-time code formatted as XXXX-XXXX-XX
// and the hash of its normalized form.
func NewEnrollmentCode() (display string, hash []byte, err error) {
	raw := make([]byte, 10)
	buf := make([]byte, 16)
	filled := 0
	for filled < len(raw) {
		if _, err = rand.Read(buf); err != nil {
			return "", nil, err
		}
		for _, c := range buf {
			raw[filled] = enrollmentAlphabet[int(c)%len(enrollmentAlphabet)]
			filled++
			if filled == len(raw) {
				break
			}
		}
	}
	display = string(raw[:4]) + "-" + string(raw[4:8]) + "-" + string(raw[8:])
	return display, HashSecret(NormalizeCode(display)), nil
}

// NormalizeCode strips separators and uppercases an enrollment code.
func NormalizeCode(code string) string {
	var b strings.Builder
	b.Grow(len(code))
	for _, r := range code {
		switch r {
		case '-', ' ', '\t':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToUpper(b.String())
}

// ErrEmpty is returned when a secret is blank.
var ErrEmpty = errors.New("empty secret")
