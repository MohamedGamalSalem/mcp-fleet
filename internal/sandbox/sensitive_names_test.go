package sandbox

import "testing"

func TestDeniedSensitiveNamesAllCase(t *testing.T) {
	root := t.TempDir()
	pol := Policy{Roots: []string{root}}.WithDefaults()
	for _, name := range []string{
		"Agent.JSON",
		"agent.JSON.Status",
		"ID_DSA",
		"client.P12",
		"client.PFX",
		"keystore.JKS",
		"client.PPK",
		".ENV",
		".Env.local",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pol.Resolve(name); err == nil {
				t.Fatalf("denylist allowed %s", name)
			}
		})
	}
}

func TestCustomDenylistIsCaseFolded(t *testing.T) {
	root := t.TempDir()
	pol := Policy{Roots: []string{root}, Denylist: []string{"*.Keystore"}}.WithDefaults()
	if _, err := pol.Resolve("client.KEYSTORE"); err == nil {
		t.Fatal("custom denylist ignored a case variant")
	}
	if _, err := pol.Resolve("notes.txt"); err != nil {
		t.Fatalf("custom denylist denied an unrelated file: %v", err)
	}
	for _, name := range []string{"README.md", ".github/workflows/ci.yml"} {
		if _, err := pol.Resolve(name); err != nil {
			t.Fatalf("custom denylist denied harmless %s: %v", name, err)
		}
	}
}

func TestCustomCharacterClassAndFoldedDefaults(t *testing.T) {
	root := t.TempDir()
	pol := Policy{Roots: []string{root}, Denylist: []string{"secret[A-z]*"}}.WithDefaults()
	for _, name := range []string{"secret_notes", "Agent.JSON", "Agent.JSON.Status"} {
		if _, err := pol.Resolve(name); err == nil {
			t.Fatalf("denylist allowed %s", name)
		}
	}
	if _, err := pol.Resolve("README.md"); err != nil {
		t.Fatalf("denylist denied ordinary README.md: %v", err)
	}
}
