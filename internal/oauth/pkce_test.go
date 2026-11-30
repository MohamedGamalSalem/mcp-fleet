package oauth

import (
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"
)

func TestS256RoundTrip(t *testing.T) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(buf)
	challenge := S256Challenge(verifier)
	if !VerifyS256(verifier, challenge) {
		t.Fatal("verifier did not match its challenge")
	}
	if VerifyS256(verifier+"x", challenge) {
		t.Fatal("tampered verifier matched")
	}
	if VerifyS256("short", challenge) {
		t.Fatal("short verifier matched")
	}
}

func TestValidVerifier(t *testing.T) {
	good := strings.Repeat("a", 43)
	if !ValidVerifier(good) {
		t.Fatal("43 unreserved characters should be valid")
	}
	if ValidVerifier(good + " ") {
		t.Fatal("space should be rejected")
	}
	if ValidChallenge(S256Challenge(good)) == false {
		t.Fatal("challenge encoding")
	}
	if ValidChallenge(good + "!") {
		t.Fatal("bad challenge character")
	}
}

func TestRedirectRules(t *testing.T) {
	if err := ValidateRedirect("https://claude.ai/api/mcp/auth_callback"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRedirect("http://127.0.0.1:8787/callback"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRedirect("http://localhost/callback"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRedirect("http://[::1]:9/callback"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateRedirect("http://example.com/cb"); err == nil {
		t.Fatal("public http was accepted")
	}
	if err := ValidateRedirect("https://example.com/cb#x"); err == nil {
		t.Fatal("fragment was accepted")
	}
	registered := []string{"http://127.0.0.1:1111/callback", "https://example.com/cb"}
	if !RedirectMatches(registered, "http://127.0.0.1:2222/callback") {
		t.Fatal("loopback port change should match")
	}
	if RedirectMatches(registered, "http://localhost:2222/callback") {
		t.Fatal("localhost is not 127.0.0.1")
	}
	if !RedirectMatches(registered, "https://example.com/cb") {
		t.Fatal("exact https should match")
	}
	if RedirectMatches(registered, "https://example.com/cb/") {
		t.Fatal("https path must be exact")
	}
	if RedirectMatches(registered, "http://127.0.0.1:2222/other") {
		t.Fatal("loopback path must match")
	}
}
