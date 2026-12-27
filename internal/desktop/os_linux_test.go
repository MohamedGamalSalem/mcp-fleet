package desktop

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxDesktopExec(t *testing.T) {
	for _, tc := range []struct{ dir, command string }{
		{"/home/My Files", `"/home/My Files/fleet-relay"`},
		{"/home/100% done", `/usr/bin/env -C "/home/100%% done" ./fleet-relay`},
		{"/home/folder=%U%f", `/usr/bin/env -C "/home/folder=%%U%%f" ./fleet-relay`},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			dir := t.TempDir()
			if err := shortcuts(tc.dir, dir); err != nil {
				t.Fatal(err)
			}
			for i, want := range []string{
				tc.command + " quickstart --open",
				strings.Replace(tc.command, "fleet-relay", "fleet-agent", 1) + " join",
				strings.Replace(tc.command, "fleet-relay", "fleet-agent", 1) + " dashboard",
			} {
				entry := read(t, filepath.Join(dir, shortcutNames[i]))
				if !strings.Contains(entry, "\nExec="+want+"\n") {
					t.Errorf("want Exec=%s in %q", want, entry)
				}
			}
		})
	}
	if err := shortcuts("/home/line\nbreak", t.TempDir()); err == nil {
		t.Fatal("accepted a control character in a desktop entry")
	}
}
