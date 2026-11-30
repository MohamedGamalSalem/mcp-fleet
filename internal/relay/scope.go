package relay

import "strings"

// Allows reports whether a token scoped to allow may use machine.
// "*" allows every machine. Comparison is case-sensitive and ignores
// surrounding whitespace that survived token creation.
func Allows(allow []string, machine string) bool {
	for _, item := range allow {
		item = strings.TrimSpace(item)
		if item == "*" || item == machine {
			return true
		}
	}
	return false
}
