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
		".env",
		".env.*",
		"id_rsa",
		"id_ed25519",
		"id_ecdsa",
		"id_dsa",
		"agent.json",
		"agent.json.status",
		"*.p12",
		"*.pfx",
		"*.jks",
		"*.pem",
		"*.key",
		"*.ppk",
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
	roots, err := canonicalRoots(p.Roots)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(roots[0], path)
	}
	path = filepath.Clean(path)
	resolved, err := resolveExisting(path)
	if err != nil {
		return "", err
	}
	if !inside(roots, resolved) {
		return "", fmt.Errorf("path is outside allowed roots")
	}
	if p.denied(resolved) {
		return "", fmt.Errorf("path is denied")
	}
	return resolved, nil
}

// canonicalRoots resolves symlinks in each root. macOS temp dirs live under
// /var, which is a symlink to /private/var, and Windows temp dirs are often
// reached through an 8.3 short name. The path under test is resolved the
// same way, so the root has to be too or a path inside the root looks outside.
func canonicalRoots(roots []string) ([]string, error) {
	out := make([]string, len(roots))
	for i, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			return nil, err
		}
		abs = filepath.Clean(abs)
		if _, err := os.Lstat(abs); err == nil {
			resolved, err := filepath.EvalSymlinks(abs)
			if err != nil {
				return nil, err
			}
			abs = filepath.Clean(resolved)
		}
		out[i] = abs
	}
	return out, nil
}

func inside(roots []string, path string) bool {
	for _, root := range roots {
		if within(root, path) {
			return true
		}
	}
	return false
}

func within(root, path string) bool {
	root = strings.TrimRight(filepath.Clean(root), string(filepath.Separator))
	path = filepath.Clean(path)
	if equalPath(path, root) {
		return true
	}
	prefix := root + string(filepath.Separator)
	if len(path) <= len(prefix) {
		return false
	}
	return equalPath(path[:len(prefix)], prefix)
}

func equalPath(a, b string) bool {
	if a == b {
		return true
	}
	// Windows paths are case-insensitive. Unix paths are not.
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return false
}

func (p Policy) denied(path string) bool {
	relParts := strings.Split(path, string(filepath.Separator))
	for _, part := range relParts {
		if part == "" {
			continue
		}
		folded := strings.ToLower(part)
		for _, pat := range p.Denylist {
			ok, err := filepath.Match(pat, part)
			if err == nil && ok {
				return true
			}
			ok, err = filepath.Match(strings.ToLower(pat), folded)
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
		// Stat follows a symlink, so a root that is itself a link to a
		// directory still counts as a directory. Lstat would not.
		info, err := os.Stat(parent)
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
