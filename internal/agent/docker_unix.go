//go:build unix

package agent

import (
	"fmt"
	"os"
)

func dockerSupported() bool { return true }

func dockerUser() (string, bool) {
	return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), true
}
