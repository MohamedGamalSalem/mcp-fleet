package agent

import (
	"runtime"

	"golang.org/x/sys/unix"
)

// Apply no_new_privs only to the shell launcher and its descendants. Go
// retires the locked thread when this goroutine returns. Other tools keep
// their existing process settings.
func unprivilegedShell(start func() error) error {
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			result <- err
			return
		}
		result <- start()
	}()
	return <-result
}
