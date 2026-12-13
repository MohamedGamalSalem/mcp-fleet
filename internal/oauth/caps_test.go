package oauth

import "testing"

func TestKnownAndDefaultCaps(t *testing.T) {
	for _, cap := range []string{CapRead, CapWrite, CapShell, CapGit, CapTransfer} {
		if !KnownCap(cap) {
			t.Fatalf("KnownCap(%q) = false", cap)
		}
		if !DefaultCheckedCap(cap) {
			t.Fatalf("DefaultCheckedCap(%q) = false, want true", cap)
		}
	}
	for _, cap := range []string{CapBrowser, CapComputer} {
		if !KnownCap(cap) {
			t.Fatalf("KnownCap(%q) = false", cap)
		}
		if DefaultCheckedCap(cap) {
			t.Fatalf("DefaultCheckedCap(%q) = true, want false", cap)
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
