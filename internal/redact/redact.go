// Package redact strips secrets and file bodies from values that are
// written to the audit log.
package redact

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxArgs  = 1024
	maxText  = 400
	maxValue = 180
)

// Keys whose values are file bodies, environment, or credentials.
var sensitiveKey = map[string]bool{
	"content":       true,
	"old_string":    true,
	"new_string":    true,
	"env":           true,
	"password":      true,
	"passwd":        true,
	"token":         true,
	"secret":        true,
	"authorization": true,
	"credential":    true,
	"client_secret": true,
	"refresh_token": true,
	"access_token":  true,
	"code":          true,
	"approval":      true,
	"data":          true,
	"text":          true,
}

var secretRE = regexp.MustCompile(`(?i)(?:bearer\s+\S+|flt_[A-Za-z0-9_-]{8,}|fmc_[A-Za-z0-9_-]{8,}|frt_[A-Za-z0-9_-]{8,}|fcs_[A-Za-z0-9_-]{8,}|(?:password|passwd|token|secret|api[_-]?key)\s*[=:]\s*\S+|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----)`)

// Args returns a JSON object safe to store. Sensitive fields are replaced
// wholesale. Remaining strings are scanned for secret shapes and clipped.
func Args(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return clip(Text(string(raw)), maxArgs)
	}
	b, err := json.Marshal(walk(v))
	if err != nil {
		return "[redacted]"
	}
	return clip(Text(string(b)), maxArgs)
}

// Text replaces secret-shaped substrings.
func Text(s string) string {
	if s == "" {
		return ""
	}
	return secretRE.ReplaceAllString(s, "[redacted]")
}

func walk(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			low := strings.ToLower(k)
			if sensitiveKey[low] {
				out[k] = "[redacted]"
				continue
			}
			if low == "url" {
				if s, ok := val.(string); ok {
					out[k] = clip(Text(redactURL(s)), maxValue)
					continue
				}
			}
			out[k] = walk(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = walk(val)
		}
		return out
	case string:
		return clip(Text(t), maxValue)
	default:
		return v
	}
}

func redactURL(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "[redacted]"
	}
	u.User = nil
	if u.RawQuery != "" {
		u.RawQuery = "[redacted]"
	}
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for count := 0; count < n && i < len(s); count++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i] + "...[truncated]"
}
