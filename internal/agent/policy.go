package agent

import (
	"fmt"
	"strings"
	"unicode"
)

// CheckCommand rejects a shell command whose executable is sudo or a
// power-off command. It looks at each shell segment, including the script
// passed to sh -c, bash -c, or cmd /C, and wrappers such as env and nice.
// A word that is only an argument, as in "echo sudo", is left alone.
func CheckCommand(command string) error {
	return checkCommand(command, 0)
}

func checkCommand(command string, depth int) error {
	if depth > 4 {
		return fmt.Errorf("command blocked by policy: nested shell")
	}
	for _, seg := range splitSegments(command) {
		if err := checkWords(shellWords(seg), depth); err != nil {
			return err
		}
	}
	return nil
}

func checkWords(words []string, depth int) error {
	words = skipAssignments(words)
	if len(words) == 0 {
		return nil
	}
	base := commandBase(words[0])
	switch base {
	case "sudo", "sudoedit", "doas", "pkexec", "shutdown", "reboot", "poweroff", "halt", "telinit", "stop-computer", "restart-computer":
		return fmt.Errorf("command blocked by policy: %s", base)
	case "systemctl":
		if hasPowerVerb(positional(words[1:], systemctlFlagArg)) {
			return fmt.Errorf("command blocked by policy: systemctl")
		}
	case "init":
		if hasInitLevel(positional(words[1:], nil)) {
			return fmt.Errorf("command blocked by policy: init")
		}
	case "sh", "bash", "dash", "zsh", "ksh", "ash", "powershell", "pwsh":
		if script, ok := dashC(words[1:]); ok {
			return checkCommand(script, depth+1)
		}
	case "cmd":
		if script, ok := cmdScript(words[1:]); ok {
			return checkCommand(script, depth+1)
		}
	case "busybox":
		rest := positional(words[1:], nil)
		if len(rest) == 0 {
			return nil
		}
		return checkWords(rest, depth+1)
	case "env", "command", "nice", "nohup", "time":
		rest := wrapperRest(base, words[1:])
		if len(rest) == 0 {
			return nil
		}
		return checkWords(rest, depth+1)
	}
	return nil
}

var systemctlFlagArg = map[string]bool{
	"-t": true, "--type": true,
	"-p": true, "--property": true,
	"-H": true, "--host": true,
	"-M": true, "--machine": true,
	"--job-mode": true,
	"--root":     true,
}

func hasPowerVerb(words []string) bool {
	for _, w := range words {
		switch strings.ToLower(w) {
		case "poweroff", "reboot", "halt", "suspend", "hibernate", "kexec", "emergency", "rescue",
			"poweroff.target", "reboot.target", "halt.target", "shutdown.target",
			"sleep.target", "hibernate.target", "hybrid-sleep.target", "suspend-then-hibernate.target":
			return true
		}
	}
	return false
}

func hasInitLevel(words []string) bool {
	for _, w := range words {
		if w == "0" || w == "6" {
			return true
		}
	}
	return false
}

func dashC(words []string) (string, bool) {
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w == "--" {
			break
		}
		if w == "-c" || w == "--command" {
			if i+1 < len(words) {
				return words[i+1], true
			}
			return "", false
		}
		if strings.HasPrefix(w, "--command=") {
			return strings.TrimPrefix(w, "--command="), true
		}
		if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.ContainsRune(w, 'c') {
			if i+1 < len(words) {
				return words[i+1], true
			}
		}
	}
	return "", false
}

func cmdScript(words []string) (string, bool) {
	for i := 0; i < len(words); i++ {
		if strings.EqualFold(words[i], "/c") || strings.EqualFold(words[i], "/k") {
			if i+1 < len(words) {
				return words[i+1], true
			}
		}
	}
	return "", false
}

func wrapperRest(name string, words []string) []string {
	takes := map[string]bool{}
	switch name {
	case "nice":
		takes["-n"] = true
		takes["--adjustment"] = true
	case "env":
		takes["-u"] = true
		takes["--unset"] = true
		takes["-C"] = true
		takes["--chdir"] = true
		takes["-S"] = true
		takes["--split-string"] = true
	case "time":
		takes["-o"] = true
		takes["--output"] = true
		takes["-f"] = true
		takes["--format"] = true
	}
	i := 0
	for i < len(words) {
		w := words[i]
		if isAssignment(w) {
			i++
			continue
		}
		if w == "--" {
			return words[i+1:]
		}
		if strings.HasPrefix(w, "-") && w != "-" {
			flag := w
			if eq := strings.IndexByte(w, '='); eq > 0 {
				i++
				continue
			}
			i++
			if takes[flag] && i < len(words) {
				i++
			}
			continue
		}
		break
	}
	return words[i:]
}

func positional(words []string, takes map[string]bool) []string {
	var out []string
	for i := 0; i < len(words); i++ {
		w := words[i]
		if isAssignment(w) {
			continue
		}
		if w == "--" {
			out = append(out, words[i+1:]...)
			break
		}
		if strings.HasPrefix(w, "-") && w != "-" {
			flag := w
			if eq := strings.IndexByte(w, '='); eq > 0 {
				continue
			}
			if takes[flag] {
				i++
			}
			continue
		}
		out = append(out, w)
	}
	return out
}

func skipAssignments(words []string) []string {
	i := 0
	for i < len(words) && isAssignment(words[i]) {
		i++
	}
	return words[i:]
}

func isAssignment(w string) bool {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return false
	}
	for j, r := range w[:i] {
		if j == 0 && !unicode.IsLetter(r) && r != '_' {
			return false
		}
		if j > 0 && !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
			return false
		}
	}
	return true
}

func commandBase(word string) string {
	base := word
	if i := strings.LastIndexAny(word, `/\`); i >= 0 {
		base = word[i+1:]
	}
	base = strings.ToLower(base)
	base = strings.TrimSuffix(base, ".exe")
	return base
}

func splitSegments(command string) []string {
	var segs []string
	var b strings.Builder
	flush := func() {
		s := strings.TrimSpace(b.String())
		if s != "" {
			segs = append(segs, s)
		}
		b.Reset()
	}
	inSingle, inDouble := false, false
	for i := 0; i < len(command); i++ {
		c := command[i]
		if c == '\\' && !inSingle && i+1 < len(command) {
			b.WriteByte(c)
			i++
			b.WriteByte(command[i])
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			b.WriteByte(c)
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			b.WriteByte(c)
			continue
		}
		if !inSingle && !inDouble && (c == '\n' || c == ';' || c == '|' || c == '&') {
			flush()
			continue
		}
		b.WriteByte(c)
	}
	flush()
	return segs
}

func shellWords(s string) []string {
	var words []string
	var b strings.Builder
	inSingle, inDouble := false, false
	flush := func() {
		if b.Len() > 0 {
			words = append(words, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' && !inSingle && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble && (c == ' ' || c == '\t') {
			flush()
			continue
		}
		b.WriteByte(c)
	}
	flush()
	return words
}
