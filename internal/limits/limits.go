package limits

import (
	"time"
	"unicode/utf8"
)

const (
	// MaxToolOutput is the most command or file text a tool result may carry.
	// The relay keeps this only in the in-flight response buffer.
	MaxToolOutput = 256 << 10

	// MaxWrite is the largest write_file body accepted in one call.
	MaxWrite = 1 << 20

	// MaxImage is the largest raw image payload a tool result may carry.
	// Base64 expands this to ~2 MiB, leaving headroom under the 4 MiB WebSocket frame limit.
	MaxImage = 1536 << 10

	// MaxTransfer is the largest machine-to-machine copy in v0.1.
	// Bytes are streamed one chunk at a time and are not stored on the relay.
	MaxTransfer = 64 << 20

	// TransferChunk is the size of one relayed file chunk.
	TransferChunk = 256 << 10

	DefaultCommandTimeout = 60 * time.Second
	MaxSyncCommandTimeout = 10 * time.Minute
	MaxJobTimeout         = 24 * time.Hour

	TerminalInput      = 8 << 10
	TerminalRead       = 64 << 10
	TerminalLifetime   = 15 * time.Minute
	TerminalIdle       = 2 * time.Minute
	TerminalDisconnect = 20 * time.Second

	HeartbeatInterval = 15 * time.Second
	HeartbeatTimeout  = 45 * time.Second
)

// Truncate cuts s to at most n bytes on a UTF-8 boundary.
func Truncate(s string, n int) string {
	if n < 0 || len(s) <= n {
		return s
	}
	i := n
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i] + "\n...[truncated]"
}
