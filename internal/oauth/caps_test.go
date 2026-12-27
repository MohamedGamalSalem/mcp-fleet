package oauth

import "testing"

func TestKnownAndDefaultCaps(t *testing.T) {
	for _, cap := range KnownCaps {
		if !KnownCap(cap) {
			t.Fatalf("KnownCap(%q) = false", cap)
		}
		if DefaultCheckedCap(cap) != (cap == CapRead) {
			t.Fatalf("only read should start checked, got unexpected default for %q", cap)
		}
	}
	if KnownCap("unknown") || DefaultCheckedCap("unknown") {
		t.Fatal("unknown cap accepted")
	}

	machine, caps, err := ParseGrantSpec("laptop=read,browser,computer")
	if err != nil {
		t.Fatal(err)
	}
	if machine != "laptop" || len(caps) != 3 || caps[1] != CapBrowser || caps[2] != CapComputer {
		t.Fatalf("got machine=%q caps=%v", machine, caps)
	}
}
