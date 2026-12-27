package protocol

import "github.com/MohamedGamalSalem/mcp-fleet/internal/limits"

// TerminalRequest is private to one authenticated relay-agent connection.
// It is never a ToolCall. There is no command, environment or path parameter.
type TerminalRequest struct {
	ID     string `json:"id"`
	Op     string `json:"op"`
	Offset int    `json:"offset,omitempty"`
	Seq    uint64 `json:"seq,omitempty"`
	Data   []byte `json:"data,omitempty"`
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
}

func (q TerminalRequest) Valid() bool {
	if q.ID == "" || len(q.ID) > 128 || q.Offset < 0 || len(q.Data) > limits.TerminalInput {
		return false
	}
	size := q.Cols >= 1 && q.Cols <= 500 && q.Rows >= 1 && q.Rows <= 200
	empty := q.Cols == 0 && q.Rows == 0
	switch q.Op {
	case "open":
		return size && len(q.Data) == 0 && q.Seq == 0 && q.Offset == 0
	case "poll":
		return (size || empty) && (len(q.Data) > 0) == (q.Seq > 0)
	case "stop":
		return empty && len(q.Data) == 0 && q.Seq == 0 && q.Offset == 0
	}
	return false
}

// Byte slices cross JSON as base64 so polling boundaries need not be rune
// boundaries. The browser streams them into the terminal's UTF-8 decoder.
type TerminalReply struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	Status   string `json:"status,omitempty"`
	Data     []byte `json:"data,omitempty"`
	Next     int    `json:"next"`
	ExitCode *int   `json:"exitCode,omitempty"`
}
