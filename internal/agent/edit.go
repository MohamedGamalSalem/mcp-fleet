package agent

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// EditExact replaces the single occurrence of old with new.
// It fails when old is empty, missing, or appears more than once.
func EditExact(path, old, new string) error {
	if old == "" {
		return errors.New("old_string is empty")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content := string(b)
	count := strings.Count(content, old)
	switch {
	case count == 0:
		return errors.New("old_string not found")
	case count > 1:
		return fmt.Errorf("old_string matched %d times", count)
	}
	updated := strings.Replace(content, old, new, 1)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(updated), info.Mode().Perm())
}
