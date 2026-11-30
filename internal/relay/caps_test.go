package relay

import "testing"

func TestAllowsCap(t *testing.T) {
	if !AllowsCap("", "laptop", CapShell) {
		t.Fatal("empty grants should allow everything")
	}
	raw := `{"laptop":["read","git"]}`
	if !AllowsCap(raw, "laptop", CapRead) {
		t.Fatal("read")
	}
	if AllowsCap(raw, "laptop", CapShell) {
		t.Fatal("shell should be denied")
	}
	if AllowsCap(raw, "other", CapRead) {
		t.Fatal("other machine")
	}
	if !AllowsCap(`{"*":["read"]}`, "work", CapRead) {
		t.Fatal("star grant")
	}
}
