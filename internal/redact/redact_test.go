package redact

import "testing"

func TestArgsDropsBodiesAndSecrets(t *testing.T) {
	raw := []byte(`{
		"machine":"laptop",
		"path":"/tmp/note.txt",
		"content":"alpha beta flt_abcdefghijklmnopqrst",
		"old_string":"beta",
		"command":"echo password=hunter2 && echo flt_zzzzzzzzzzzz",
		"env":{"TOKEN":"fmc_abcdefghijklmnop"}
	}`)
	got := Args(raw)
	for _, secret := range []string{"alpha beta", "flt_", "hunter2", "fmc_", "TOKEN"} {
		if contains(got, secret) {
			t.Fatalf("stored %q in %s", secret, got)
		}
	}
	if !contains(got, "laptop") || !contains(got, "/tmp/note.txt") || !contains(got, "[redacted]") {
		t.Fatalf("lost the safe fields: %s", got)
	}
}

func TestTextLeavesOrdinaryCommands(t *testing.T) {
	got := Text("echo fleet-e2e-marker")
	if got != "echo fleet-e2e-marker" {
		t.Fatalf("got %q", got)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
