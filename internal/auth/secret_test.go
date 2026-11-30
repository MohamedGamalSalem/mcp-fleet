package auth

import (
	"bytes"
	"testing"
)

func TestHashIsNotPlaintext(t *testing.T) {
	const secret = "flt_example-token-value"
	sum := HashSecret(secret)
	if bytes.Equal(sum, []byte(secret)) {
		t.Fatal("hash equals the plaintext secret")
	}
	if len(sum) != 32 {
		t.Fatalf("hash length %d", len(sum))
	}
	if !SecretEqual(sum, HashSecret(secret)) {
		t.Fatal("equal hashes did not compare equal")
	}
	if SecretEqual(sum, HashSecret("flt_other")) {
		t.Fatal("different secrets compared equal")
	}
}

func TestSecretEqualLengthMismatch(t *testing.T) {
	if SecretEqual([]byte("short"), HashSecret("x")) {
		t.Fatal("different lengths compared equal")
	}
	if SecretEqual(nil, []byte{1}) {
		t.Fatal("nil compared equal to a hash")
	}
}

func TestNewSecretPrefixAndUnique(t *testing.T) {
	a, ah, err := NewSecret("flt_")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := NewSecret("flt_")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two secrets collided")
	}
	if len(a) < 10 || a[:4] != "flt_" {
		t.Fatalf("secret %q missing prefix", a)
	}
	if !SecretEqual(ah, HashSecret(a)) {
		t.Fatal("returned hash does not match the raw secret")
	}
}

func TestEnrollmentCodeNormalize(t *testing.T) {
	display, sum, err := NewEnrollmentCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(display) != 12 { // XXXX-XXXX-XX
		t.Fatalf("display %q", display)
	}
	norm := NormalizeCode(display)
	if len(norm) != 10 {
		t.Fatalf("normalized %q", norm)
	}
	if !SecretEqual(sum, HashSecret(norm)) {
		t.Fatal("code hash does not match the normalized code")
	}
	if NormalizeCode(" abcd-efgh-jk ") != "ABCDEFGHJK" {
		t.Fatalf("normalize: %q", NormalizeCode(" abcd-efgh-jk "))
	}
}
