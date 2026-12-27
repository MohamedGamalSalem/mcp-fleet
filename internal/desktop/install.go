// Package desktop installs the two prebuilt Fleet programs for the current user.
// It does not install a service, touch app grants, or modify PATH.
package desktop

import (
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	lockName   = ".mcp-fleet-install"
	markerName = ".mcp-fleet-desktop"
	marker     = "mcp-fleet desktop v1\n"
)

type layout struct {
	apps string
	menu string
}

var programs = []string{"fleet-relay", "fleet-agent"}

// Install uses the two files next to the running executable. The desktop
// launchers already chose a single native architecture from the download.
func Install() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	source := filepath.Dir(exe)
	if err := verifyPair(source); err != nil {
		return "", fmt.Errorf("check the extracted Fleet folder: %w. Extract the entire download and try again", err)
	}
	dst, err := locations()
	if err != nil {
		return "", err
	}
	if err := install(source, dst); err != nil {
		return "", err
	}
	return dst.apps, nil
}

// Check for mixed architectures, commands or revisions before writing anything.
// A matching build record is not an authenticity check. Verify the archive too.
func verifyPair(dir string) error {
	var revision string
	for i, name := range programs {
		file := filepath.Join(dir, name+ext)
		info, err := os.Lstat(file)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s must be a regular file", name)
		}
		data, err := buildinfo.ReadFile(file)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		settings := map[string]string{}
		for _, s := range data.Settings {
			settings[s.Key] = s.Value
		}
		if data.Path != "github.com/MohamedGamalSalem/mcp-fleet/cmd/"+name ||
			settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
			return fmt.Errorf("%s does not match this system", name)
		}
		if i > 0 && settings["vcs.revision"] != revision {
			return errors.New("the programs are from different builds")
		}
		revision = settings["vcs.revision"]
	}
	return nil
}

func install(source string, dst layout) (err error) {
	for _, dir := range []string{dst.apps, dst.menu} {
		if !filepath.IsAbs(dir) {
			return fmt.Errorf("expected an absolute application directory, got %q", dir)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return fmt.Errorf("expected a local directory at %s", dir)
		}
	}
	work := filepath.Join(dst.apps, lockName)
	if err := os.Mkdir(work, 0700); err != nil {
		return fmt.Errorf("could not start the installation. Check for another installer: %w", err)
	}
	// Stage on the same filesystem as each target. The app menu may be on
	// another volume, e.g. the Windows roaming profile.
	defer func() {
		if !errors.Is(err, errRollback) {
			os.RemoveAll(work)
		}
	}()
	menu, err := os.MkdirTemp(dst.menu, ".fleet-shortcuts-")
	if err != nil {
		return err
	}
	defer func() {
		if !errors.Is(err, errRollback) {
			os.RemoveAll(menu)
		}
	}()

	stamp := filepath.Join(dst.apps, markerName)
	managed := false
	if info, e := os.Lstat(stamp); e == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unexpected installation marker at %s", stamp)
		}
		data, e := os.ReadFile(stamp)
		if e != nil || string(data) != marker {
			return fmt.Errorf("unrecognized installation in %s", dst.apps)
		}
		managed = true
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}

	var changes []change
	for _, name := range programs {
		file := name + ext
		src := filepath.Join(source, file)
		target := filepath.Join(work, file)
		if info, e := os.Lstat(src); e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("missing or invalid %s", src)
		}
		if err := copyProgram(src, target); err != nil {
			return err
		}
		changes = append(changes, change{src: target, dst: filepath.Join(dst.apps, file)})
	}
	if err := shortcuts(dst.apps, menu); err != nil {
		return fmt.Errorf("could not create app shortcuts: %w", err)
	}
	for _, name := range shortcutNames {
		changes = append(changes, change{src: filepath.Join(menu, name), dst: filepath.Join(dst.menu, name)})
	}
	if err := os.WriteFile(filepath.Join(work, markerName), []byte(marker), 0600); err != nil {
		return err
	}
	changes = append(changes, change{src: filepath.Join(work, markerName), dst: stamp})
	for _, c := range changes {
		if info, e := os.Lstat(c.src); e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("incomplete installation file %s", c.src)
		}
		if info, e := os.Lstat(c.dst); e == nil {
			if !managed || !info.Mode().IsRegular() {
				return fmt.Errorf("won't replace the existing item at %s. Move it first or use Start Fleet from the download", c.dst)
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
	}
	return publish(changes)
}

var errRollback = errors.New("could not restore all previous files. Keep the installation folders for recovery")

type change struct {
	src, dst string
	replaced bool
	applied  bool
}

// Replace only named files. If a move fails (e.g. an EXE is in use), roll
// back in reverse order. Never delete a backup we could not restore.
func publish(items []change) (err error) {
	defer func() {
		if err == nil {
			return
		}
		for i := len(items) - 1; i >= 0; i-- {
			c := items[i]
			if c.applied {
				if e := os.Rename(c.dst, c.src); e != nil {
					err = errors.Join(err, errRollback, e)
					continue
				}
			}
			if c.replaced {
				if e := os.Rename(c.src+".old", c.dst); e != nil {
					err = errors.Join(err, errRollback, e)
				}
			}
		}
	}()
	for i := range items {
		c := &items[i]
		e := os.Rename(c.dst, c.src+".old")
		if e == nil {
			c.replaced = true
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if e := os.Rename(c.src, c.dst); e != nil {
			return e
		}
		c.applied = true
	}
	return nil
}
