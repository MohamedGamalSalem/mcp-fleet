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

func TestArgsRedactsTextAndURL(t *testing.T) {
	raw := []byte(`{
		"machine":"laptop",
		"action":"fill",
		"text":"my-typed-secret-123",
		"url":"https://alice:s3cr3t@app.example.com:8443/login/cb?token=abc&session=xyz#access_token=tok"
	}`)
	got := Args(raw)
	for _, leaked := range []string{"my-typed-secret-123", "alice", "s3cr3t", "token=abc", "session=xyz", "access_token=tok"} {
		if contains(got, leaked) {
			t.Fatalf("leaked %q in %s", leaked, got)
		}
	}
	for _, want := range []string{`"text":"[redacted]"`, `https://app.example.com:8443/login/cb?[redacted]`} {
		if !contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}

	clean := Args([]byte(`{"url":"https://app.example.com/dashboard"}`))
	if !contains(clean, `"url":"https://app.example.com/dashboard"`) {
		t.Fatalf("clean url altered: %s", clean)
	}

	bad := Args([]byte(`{"url":"http://user:pass@[::1"}`))
	if contains(bad, "pass") || !contains(bad, `"url":"[redacted]"`) {
		t.Fatalf("malformed url not redacted: %s", bad)
	}

	opaque := Args([]byte(`{"url":"https:alice:SuperSecret99@app.example?k=1"}`))
	if contains(opaque, "SuperSecret99") || !contains(opaque, `"url":"[redacted]"`) {
		t.Fatalf("opaque url not redacted: %s", opaque)
	}

	dataURL := Args([]byte(`{"url":"data:text/plain,SuperSecret99"}`))
	if contains(dataURL, "SuperSecret99") || !contains(dataURL, `"url":"[redacted]"`) {
		t.Fatalf("data url not redacted: %s", dataURL)
	}

	spaced := Args([]byte(`{"url":" https://alice:SuperSecret99@app.example/login?k=1"}`))
	if contains(spaced, "SuperSecret99") || contains(spaced, "alice") || !contains(spaced, `https://app.example/login?[redacted]`) {
		t.Fatalf("leading-space url not redacted: %s", spaced)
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
