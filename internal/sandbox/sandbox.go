// Package sandbox confines file tools to configured directory roots.
package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Policy is the set of directories a machine agent may touch, plus name
// patterns that are refused anywhere under those roots.
type Policy struct {
	Roots    []string
	Denylist []string
}

// DefaultDenylist is always applied unless the operator opts out.
// Patterns are matched against each path component with filepath.Match.
func DefaultDenylist() []string {
	return []string{
		".ssh",
		".gnupg",
		".aws",
		"id_rsa",
		"id_ed25519",
		"id_ecdsa",
		"*.pem",
		"*.key",
	}
}

// WithDefaults returns a copy that also denies DefaultDenylist entries.
func (p Policy) WithDefaults() Policy {
	merged := make([]string, 0, len(DefaultDenylist())+len(p.Denylist))
	merged = append(merged, DefaultDenylist()...)
	merged = append(merged, p.Denylist...)
	p.Denylist = merged
	return p
}

// Resolve turns path into a cleaned absolute path inside a root.
// Relative paths are joined to the first root. Symlinks are resolved and the
// target must still sit inside a root. Missing parents are resolved as far as
// they exist so a new file cannot be planted outside a root through "..".
func (p Policy) Resolve(path string) (string, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return "", fmt.Errorf("path contains a NUL byte")
	}
	if len(p.Roots) == 0 {
		return "", fmt.Errorf("no allowed roots configured")
	}
	if path == "" {
		return "", fmt.Errorf("path is empty")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(p.Roots[0], path)
	}
	path = filepath.Clean(path)
	resolved, err := resolveExisting(path)
	if err != nil {
		return "", err
	}
	if !p.inside(resolved) {
		return "", fmt.Errorf("path is outside allowed roots")
	}
	if p.denied(resolved) {
		return "", fmt.Errorf("path is denied")
	}
	return resolved, nil
}

func (p Policy) inside(path string) bool {
	for _, root := range p.Roots {
		root = filepath.Clean(root)
		rel, err := filepath.Rel(root, path)
		if err != nil {
			continue
		}
		if rel == "." {
			return true
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		// filepath.Rel on Windows can return a path that still starts with the
		// volume when the roots differ. Reject anything that is not a descent.
		if filepath.IsAbs(rel) {
			continue
		}
		return true
	}
	return false
}

func (p Policy) denied(path string) bool {
	relParts := strings.Split(path, string(filepath.Separator))
	for _, part := range relParts {
		if part == "" {
			continue
		}
		for _, pat := range p.Denylist {
			ok, err := filepath.Match(pat, part)
			if err == nil && ok {
				return true
			}
		}
	}
	return false
}

// resolveExisting returns the EvalSymlinks form of path.
// If the final component does not exist, the nearest existing parent is
// resolved and the missing suffix is joined back on.
func resolveExisting(path string) (string, error) {
	path = filepath.Clean(path)
	if _, err := os.Lstat(path); err == nil {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", err
		}
		return filepath.Clean(resolved), nil
	} else if !os.IsNotExist(err) {
		return "", err
	}

	var missing []string
	cur := path
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("cannot resolve %s", path)
		}
		missing = append([]string{filepath.Base(cur)}, missing...)
		info, err := os.Lstat(parent)
		if err == nil {
			if !info.IsDir() {
				return "", fmt.Errorf("parent is not a directory")
			}
			resolved, err := filepath.EvalSymlinks(parent)
			if err != nil {
				return "", err
			}
			parts := append([]string{filepath.Clean(resolved)}, missing...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		cur = parent
	}
}
