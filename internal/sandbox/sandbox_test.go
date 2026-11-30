package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveInsideRoot(t *testing.T) {
	root := t.TempDir()
	p := Policy{Roots: []string{root}}
	got, err := p.Resolve(filepath.Join(root, "a", "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got != canonical(t, filepath.Join(root, "a", "b.txt")) {
		t.Fatalf("got %s", got)
	}
	rel, err := p.Resolve("notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if rel != canonical(t, filepath.Join(root, "notes.txt")) {
		t.Fatalf("relative resolved to %s", rel)
	}
}

// canonical is the path Resolve returns: symlinks and 8.3 names expanded.
func canonical(t *testing.T, path string) string {
	t.Helper()
	path = filepath.Clean(path)
	var missing []string
	cur := path
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				t.Fatal(err)
			}
			return filepath.Clean(filepath.Join(append([]string{resolved}, missing...)...))
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			t.Fatalf("cannot resolve %s", path)
		}
		missing = append([]string{filepath.Base(cur)}, missing...)
		cur = parent
	}
}

func TestRejectTraversal(t *testing.T) {
	root := t.TempDir()
	p := Policy{Roots: []string{root}}
	outside := filepath.Join(root, "..", "outside.txt")
	if _, err := p.Resolve(outside); err == nil {
		t.Fatal("traversal was accepted")
	}
	nested := filepath.Join(root, "sub", "..", "..", "etc", "passwd")
	if _, err := p.Resolve(nested); err == nil {
		t.Fatal("nested traversal was accepted")
	}
}

func TestRejectSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlink not permitted: %v", err)
	}
	p := Policy{Roots: []string{root}}
	if _, err := p.Resolve(filepath.Join(link, "secret")); err == nil {
		t.Fatal("symlink escape was accepted")
	}
	// A symlink that stays inside the root is allowed.
	target := filepath.Join(root, "real.txt")
	if err := os.WriteFile(target, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(root, "alias.txt")
	if err := os.Symlink(target, inner); err != nil {
		t.Fatal(err)
	}
	got, err := p.Resolve(inner)
	if err != nil {
		t.Fatal(err)
	}
	if got != canonical(t, target) {
		t.Fatalf("got %s", got)
	}
}

func TestDenylist(t *testing.T) {
	root := t.TempDir()
	p := Policy{Roots: []string{root}}.WithDefaults()
	if _, err := p.Resolve(filepath.Join(root, ".ssh", "id_rsa")); err == nil {
		t.Fatal("denylist allowed .ssh")
	}
	if _, err := p.Resolve(filepath.Join(root, "keys", "server.pem")); err == nil {
		t.Fatal("denylist allowed a pem file")
	}
	if _, err := p.Resolve(filepath.Join(root, "src", "main.go")); err != nil {
		t.Fatal(err)
	}
}

func TestResolveThroughSymlinkedRoot(t *testing.T) {
	real := t.TempDir()
	parent := t.TempDir()
	link := filepath.Join(parent, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink not permitted: %v", err)
	}
	p := Policy{Roots: []string{link}}
	got, err := p.Resolve(filepath.Join(link, "a", "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(canon, "a", "b.txt")
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestSiblingPrefixIsNotInside(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "proj")
	evil := filepath.Join(parent, "proj-evil")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	p := Policy{Roots: []string{root}}
	if _, err := p.Resolve(filepath.Join(evil, "x")); err == nil {
		t.Fatal("sibling directory with a shared prefix was accepted")
	}
}
