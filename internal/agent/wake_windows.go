//go:build windows

package agent

import (
	"fmt"
	"runtime"
	"syscall"
)

func platformWaker() waker { return executionStateWaker{} }

// executionStateWaker calls SetThreadExecutionState on a locked OS thread
// so Windows does not sleep. The thread stays alive until stop clears it.
type executionStateWaker struct{}

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

func (executionStateWaker) start() (func(), error) {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel32.NewProc("SetThreadExecutionState")
	done := make(chan struct{})
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r, _, err := proc.Call(uintptr(esContinuous | esSystemRequired))
		if r == 0 {
			if err == nil {
				err = fmt.Errorf("SetThreadExecutionState failed")
			}
			ready <- err
			return
		}
		ready <- nil
		<-done
		_, _, _ = proc.Call(uintptr(esContinuous))
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return func() { close(done) }, nil
}
