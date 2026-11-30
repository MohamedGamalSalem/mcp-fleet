package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditExact(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("alpha beta alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := EditExact(path, "beta", "gamma"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "alpha gamma alpha" {
		t.Fatalf("got %q", got)
	}
	if err := EditExact(path, "missing", "x"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing: %v", err)
	}
	if err := EditExact(path, "alpha", "A"); err == nil || !strings.Contains(err.Error(), "2") {
		t.Fatalf("ambiguous: %v", err)
	}
	if err := EditExact(path, "", "x"); err == nil {
		t.Fatal("empty old_string was accepted")
	}
}
