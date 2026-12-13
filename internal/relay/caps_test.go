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
	if !AllowsCap("", "laptop", CapBrowser) || !AllowsCap("", "laptop", CapComputer) {
		t.Fatal("empty grants should allow browser and computer")
	}
	if AllowsCap(raw, "laptop", CapBrowser) || AllowsCap(raw, "laptop", CapComputer) {
		t.Fatal("browser and computer should be denied when not granted")
	}
	uiRaw := `{"laptop":["browser","computer"]}`
	if !AllowsCap(uiRaw, "laptop", CapBrowser) || !AllowsCap(uiRaw, "laptop", CapComputer) {
		t.Fatal("explicit browser and computer grants should be allowed")
	}
	if AllowsCap(uiRaw, "laptop", CapRead) {
		t.Fatal("ungranted read should be denied")
	}
}
