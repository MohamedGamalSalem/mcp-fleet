package relay

import "testing"

func TestAllows(t *testing.T) {
	if !Allows([]string{"mac-mini", "pc"}, "pc") {
		t.Fatal("expected pc to be allowed")
	}
	if Allows([]string{"mac-mini"}, "pc") {
		t.Fatal("pc should be outside the allow-list")
	}
	if !Allows([]string{"*"}, "anything") {
		t.Fatal("star should allow every machine")
	}
	if Allows(nil, "pc") {
		t.Fatal("empty scope should allow nothing")
	}
	if !Allows([]string{" mac-mini "}, "mac-mini") {
		t.Fatal("expected a trimmed machine name to match")
	}
}
