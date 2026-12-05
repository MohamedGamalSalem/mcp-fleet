//go:build !tray

package main

import (
	"fmt"
	"os"
)

func main() {
	handled, err := dispatch(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !handled {
		fmt.Fprintln(os.Stderr, "this build has no menu-bar app. On macOS, Windows, or Linux, rebuild with CGO_ENABLED=1 and -tags tray. Linux also needs GTK and libayatana-appindicator. The status, keep-awake, and service commands work in this build.")
		os.Exit(1)
	}
}
