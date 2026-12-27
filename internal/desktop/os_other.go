//go:build !linux && !darwin && !windows

package desktop

import "errors"

const ext = ""

var shortcutNames []string
var unsupported = errors.New("desktop installation requires macOS, Windows, or Linux")

func locations() (layout, error)       { return layout{}, unsupported }
func copyProgram(string, string) error { return unsupported }
func shortcuts(string, string) error   { return unsupported }
