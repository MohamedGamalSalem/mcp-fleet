//go:build linux

package desktop

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const ext = ""

var shortcutNames = []string{"mcp-fleet-start.desktop", "mcp-fleet-join.desktop", "mcp-fleet-dashboard.desktop"}

func locations() (layout, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return layout{}, err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return layout{apps: filepath.Join(data, "mcp-fleet", "desktop"), menu: filepath.Join(data, "applications")}, nil
}

func copyProgram(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func shortcuts(apps, stage string) error {
	if strings.IndexFunc(apps, unicode.IsControl) >= 0 {
		return fmt.Errorf("application directory contains a control character")
	}
	// Desktop Entry strings are unescaped before Exec's quoted arguments
	// are parsed. A literal percent must survive field-code expansion too.
	q := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "\x60", "\\\\\x60", `$`, `\\$`, "%", "%%")
	for i, entry := range []struct{ name, bin, args string }{
		{"Start Fleet", "fleet-relay", "quickstart --open"},
		{"Join Fleet", "fleet-agent", "join"},
		{"Fleet Dashboard", "fleet-agent", "dashboard"},
	} {
		command := `"` + q.Replace(filepath.Join(apps, entry.bin)) + `"`
		// GIO checks the first word as an executable path before expanding
		// %% field codes. Keep the directory in a separate argument in this
		// case. -C consumes the whole path, including any '=' characters.
		if strings.Contains(apps, "%") {
			command = `/usr/bin/env -C "` + q.Replace(apps) + `" ./` + entry.bin
		}
		body := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Exec=%s %s
Icon=utilities-terminal
Terminal=true
Categories=Utility;
`, entry.name, command, entry.args)
		if err := os.WriteFile(filepath.Join(stage, shortcutNames[i]), []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}
