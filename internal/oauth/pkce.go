// Package oauth is the relay's OAuth 2.1 helpers: PKCE S256 and redirect rules.
// It does not store tokens. The relay and the SQLite store call into it.
package oauth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"time"
)

const (
	// Scope is the only scope the relay grants. Machine access is chosen
	// on the approval page and stored on the token, not in the scope string.
	Scope = "fleet"

	AccessTTL   = time.Hour
	RefreshTTL  = 30 * 24 * time.Hour
	CodeTTL     = 10 * time.Minute
	PendingTTL  = 10 * time.Minute
	ApprovalTTL = 15 * time.Minute
)

// S256Challenge is the RFC 7636 S256 code challenge for verifier.
func S256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyS256 reports whether verifier produces challenge.
// The comparison does not stop at the first differing byte.
func VerifyS256(verifier, challenge string) bool {
	if !ValidVerifier(verifier) || challenge == "" {
		return false
	}
	got := S256Challenge(verifier)
	if len(got) != len(challenge) {
		subtle.ConstantTimeCompare([]byte(got), []byte(got))
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}

// ValidVerifier is the PKCE unreserved set, 43 to 128 characters.
func ValidVerifier(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '.' || r == '_' || r == '~':
		default:
			return false
		}
	}
	return true
}

// ValidChallenge is a base64url S256 challenge (43 characters, no padding).
func ValidChallenge(c string) bool {
	if len(c) != 43 {
		return false
	}
	for _, r := range c {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '-' || r == '_':
		default:
			return false
		}
	}
	return true
}

// ValidateRedirect accepts https URIs and http URIs whose host is loopback.
// Fragments and userinfo are rejected. The port of a loopback URI may vary
// later; see RedirectMatches.
func ValidateRedirect(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return errors.New("invalid redirect URI")
	}
	if u.Fragment != "" || u.User != nil {
		return errors.New("invalid redirect URI")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if !LoopbackHost(u.Hostname()) {
			return errors.New("http redirect URIs are only allowed for loopback")
		}
		return nil
	default:
		return errors.New("redirect URI scheme must be https or loopback http")
	}
}

// LoopbackHost reports whether host is a loopback name or address.
func LoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// RedirectMatches reports whether requested is one of the registered URIs.
// https URIs must match exactly. Loopback http URIs match when scheme, host,
// path, and query match, and the port may differ (RFC 8252).
func RedirectMatches(registered []string, requested string) bool {
	for _, reg := range registered {
		if reg == requested {
			return true
		}
		if loopbackPortAgnostic(reg, requested) {
			return true
		}
	}
	return false
}

func loopbackPortAgnostic(registered, requested string) bool {
	a, err1 := url.Parse(registered)
	b, err2 := url.Parse(requested)
	if err1 != nil || err2 != nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, "http") || !strings.EqualFold(b.Scheme, "http") {
		return false
	}
	if !LoopbackHost(a.Hostname()) || !LoopbackHost(b.Hostname()) {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	if a.EscapedPath() != b.EscapedPath() || a.RawQuery != b.RawQuery {
		return false
	}
	return true
}
