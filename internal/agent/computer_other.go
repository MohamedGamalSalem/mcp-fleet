//go:build !darwin && !windows

package agent

import (
	"context"
	"errors"
)

var errComputerUnsupported = errors.New("computer use is supported on macOS and Windows")

func platformScreenshot(_ context.Context, _ ComputerScreenshotRequest) (screenCapture, error) {
	return screenCapture{}, errComputerUnsupported
}

func platformAction(_ context.Context, _ ComputerActionRequest) error {
	return errComputerUnsupported
}
