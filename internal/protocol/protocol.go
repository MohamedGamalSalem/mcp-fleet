// Package protocol is the WebSocket message vocabulary between fleet-relay
// and fleet-agent. Payloads are not persisted by the relay.
package protocol

import (
	"encoding/json"
	"errors"
)

const (
	TypeHello               = "hello"
	TypeWelcome             = "welcome"
	TypeHeartbeat           = "heartbeat"
	TypeToolCall            = "tool_call"
	TypeToolResult          = "tool_result"
	TypeJobStart            = "job_start"
	TypeJobStartResult      = "job_start_result"
	TypeJobStatus           = "job_status"
	TypeJobStatusResult     = "job_status_result"
	TypeJobLogs             = "job_logs"
	TypeJobLogsResult       = "job_logs_result"
	TypeJobCancel           = "job_cancel"
	TypeJobCancelResult     = "job_cancel_result"
	TypeJobEvent            = "job_event"
	TypeTransferStat        = "transfer_stat"
	TypeTransferStatResult  = "transfer_stat_result"
	TypeTransferRead        = "transfer_read"
	TypeTransferReadResult  = "transfer_read_result"
	TypeTransferWrite       = "transfer_write"
	TypeTransferWriteResult = "transfer_write_result"
	TypeOwnerTerminal       = "owner_terminal"
	TypeSessionStart        = "session_start"
	TypeSessionStartResult  = "session_start_result"
	TypeSessionWrite        = "session_write"
	TypeSessionWriteResult  = "session_write_result"
	TypeSessionRead         = "session_read"
	TypeSessionReadResult   = "session_read_result"
	TypeSessionList         = "session_list"
	TypeSessionListResult   = "session_list_result"
	TypeSessionKill         = "session_kill"
	TypeSessionKillResult   = "session_kill_result"
	TypeSessionEvent        = "session_event"
)

// TransferModeRelay streams file bytes through the relay, one chunk at a time.
// The relay does not write those bytes to disk.
//
// TransferModeP2P is reserved. A later version can negotiate a direct path
// (same LAN, or a hole-punched connection) by exchanging this mode and
// endpoints. The relay would then stay on the signaling path and would not
// see file bytes. Callers pass the mode on the MCP tool; v0.1 accepts only
// TransferModeRelay.
const (
	TransferModeRelay = "relay"
	TransferModeP2P   = "p2p"
)

// Message is one WebSocket text frame.
// A request has an ID and Reply false. The matching response reuses the ID
// and sets Reply. Notifications omit ID.
type Message struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Reply   bool            `json:"reply,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// Hello is the first request an agent sends after the socket is up.
type Hello struct {
	Name              string `json:"name"`
	Version           string `json:"version"`
	OS                string `json:"os"`
	Arch              string `json:"arch"`
	Hostname          string `json:"hostname"`
	ReadOnly          bool   `json:"read_only,omitempty"`
	DashboardTerminal bool   `json:"dashboard_terminal,omitempty"`
}

// Welcome is the relay's reply to Hello.
type Welcome struct {
	DashboardTerminal bool   `json:"dashboard_terminal,omitempty"`
	OK                bool   `json:"ok"`
	Error             string `json:"error,omitempty"`
	HeartbeatInterval int    `json:"heartbeat_interval_sec"`
}

// Heartbeat is a notification. Agent heartbeats may include bounded system data.
type Heartbeat struct {
	Unix   int64        `json:"unix"`
	System *SystemStats `json:"system,omitempty"`
}

// SystemStats is bounded, non-identifying host telemetry reported by an agent.
type SystemStats struct {
	CPUModel        string      `json:"cpu_model,omitempty"`
	LogicalCPUs     int         `json:"logical_cpus,omitempty"`
	OSVersion       string      `json:"os_version,omitempty"`
	CPUPercent      *float64    `json:"cpu_percent,omitempty"`
	MemoryTotal     uint64      `json:"memory_total,omitempty"`
	MemoryAvailable uint64      `json:"memory_available,omitempty"`
	UptimeSeconds   uint64      `json:"uptime_seconds,omitempty"`
	Disks           []DiskStats `json:"disks,omitempty"`
}

// DiskStats reports one filesystem using a root label rather than a path.
type DiskStats struct {
	Name  string `json:"name"`
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}

// ToolCall asks the agent to run one local tool.
type ToolCall struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

// ToolResult is the agent reply. Content and Image are dropped by the relay
// after the MCP response is written.
type ToolResult struct {
	OK        bool   `json:"ok"`
	Content   string `json:"content,omitempty"`
	Image     []byte `json:"image,omitempty"`
	ImageMIME string `json:"image_mime,omitempty"`
	Error     string `json:"error,omitempty"`
}

// JobStart starts a command that survives MCP client disconnects.
// The process lives on the agent. The relay stores only metadata.
type JobStart struct {
	ID         string            `json:"id"`
	Command    string            `json:"command"`
	Cwd        string            `json:"cwd,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
}

// JobRef names a job.
type JobRef struct {
	ID string `json:"id"`
}

// JobLogsQuery pages through the agent's ring buffer.
// Offset is the first log sequence to return (0 starts at the oldest retained line).
type JobLogsQuery struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Limit  int    `json:"limit"`
}

// LogLine is one retained job output line.
type LogLine struct {
	Seq    int64  `json:"seq"`
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

// JobView is status metadata. It deliberately has no log body.
type JobView struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	ID       string `json:"id"`
	Command  string `json:"command,omitempty"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

// JobLogs is a page of the agent-side ring buffer.
type JobLogs struct {
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
	ID      string    `json:"id"`
	Lines   []LogLine `json:"lines"`
	NextSeq int64     `json:"next_seq"`
}

// JobEvent is a notification the agent sends when a job changes state.
// It carries status only, never stdout or stderr.
type JobEvent struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
}

// TransferStat asks the source machine for the size of a file.
type TransferStat struct {
	Path string `json:"path"`
	Mode string `json:"mode,omitempty"`
}

// TransferStatResult is the source reply.
type TransferStatResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Size  int64  `json:"size"`
	Mode  string `json:"mode"`
}

// TransferRead reads one chunk. Offset and Length address the file directly
// so the relay does not need a transfer session on the source.
type TransferRead struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset"`
	Length int    `json:"length"`
}

// TransferReadResult holds one chunk. Data is empty at EOF.
type TransferReadResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Data  []byte `json:"data,omitempty"`
	EOF   bool   `json:"eof"`
}

// TransferWrite writes one chunk to a temp file on the destination.
// The destination renames that temp file into Path when Final is set.
type TransferWrite struct {
	TransferID string `json:"transfer_id"`
	Path       string `json:"path"`
	Offset     int64  `json:"offset"`
	Data       []byte `json:"data,omitempty"`
	Final      bool   `json:"final"`
	Size       int64  `json:"size"`
}

// SessionStart opens an interactive terminal. The process lives on the agent.
type SessionStart struct {
	ID      string            `json:"id"`
	Command string            `json:"command"`
	Cwd     string            `json:"cwd,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cols    int               `json:"cols,omitempty"`
	Rows    int               `json:"rows,omitempty"`
}

// SessionWrite is bytes for the terminal input.
type SessionWrite struct {
	ID   string `json:"id"`
	Data string `json:"data"`
}

// SessionRead asks for output at an absolute byte offset.
type SessionRead struct {
	ID     string `json:"id"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit,omitempty"`
}

// SessionOutput is one page of terminal output. The relay does not store it.
type SessionOutput struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	ID         string `json:"id"`
	Data       string `json:"data,omitempty"`
	NextOffset int    `json:"next_offset"`
	Status     string `json:"status,omitempty"`
}

// SessionView is metadata for one terminal. It has no output.
type SessionView struct {
	OK       bool   `json:"ok"`
	Error    string `json:"error,omitempty"`
	ID       string `json:"id"`
	Command  string `json:"command,omitempty"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

// SessionList is the agent's current terminals.
type SessionList struct {
	OK       bool          `json:"ok"`
	Error    string        `json:"error,omitempty"`
	Sessions []SessionView `json:"sessions"`
}

// SessionEvent reports a terminal status change. It carries no output.
type SessionEvent struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Ack is a generic success or failure reply.
type Ack struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Encode marshals v. A marshal failure becomes an error ack so a bad payload
// cannot panic a connection loop.
func Encode(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(Ack{OK: false, Error: "encode payload"})
	}
	return b
}

// Decode unmarshals raw into v. An empty payload leaves v unchanged.
func Decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

// Failed reports the error field of a reply payload.
// Every request reply in this package includes an "ok" boolean.
func Failed(payload json.RawMessage) error {
	if len(payload) == 0 {
		return nil
	}
	var a Ack
	if err := json.Unmarshal(payload, &a); err != nil {
		return err
	}
	if a.OK {
		return nil
	}
	if a.Error == "" {
		return errors.New("remote call failed")
	}
	return errors.New(a.Error)
}
