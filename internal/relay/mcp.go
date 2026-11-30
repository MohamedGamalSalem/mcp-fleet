package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

func (s *Server) registerTools() {
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_machines",
		Description: "List machines this token may use, and whether each one is connected.",
	}, s.toolListMachines)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "run_command",
		Description: "Run a shell command on a machine. cwd must be inside the agent's allowed roots. The command itself is a shell string and is not sandboxed beyond that. Output is not stored on the relay.",
	}, s.toolRunCommand)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "read_file",
		Description: "Read a text file on a machine. offset is a 1-based line number. limit is a line count.",
	}, s.toolReadFile)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "write_file",
		Description: "Write a text file on a machine, replacing the file. Path must sit inside an allowed root and must not match the denylist.",
	}, s.toolWriteFile)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "edit_file",
		Description: "Replace one exact occurrence of old_string with new_string in a file on a machine. Fails if old_string is missing or appears more than once.",
	}, s.toolEditFile)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "list_dir",
		Description: "List one directory on a machine.",
	}, s.toolListDir)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "search_files",
		Description: "Search file contents under a directory. Uses ripgrep when it is on PATH, otherwise a Go walk. pattern is a regular expression, passed as an argument, not a shell string.",
	}, s.toolSearch)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "git_status",
		Description: "Run git status in a directory on a machine.",
	}, s.toolGitStatus)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "git_diff",
		Description: "Run git diff in a directory on a machine. Set staged to diff the index.",
	}, s.toolGitDiff)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "transfer_file",
		Description: "Copy a file from one machine to another by streaming chunks through the relay. v0.1 supports mode=relay only. mode=p2p is reserved and rejected.",
	}, s.toolTransfer)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "start_job",
		Description: "Start a shell command on a machine and return immediately. The process keeps running after this chat disconnects. Logs stay on the machine; use job_logs to read them.",
	}, s.toolStartJob)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "job_status",
		Description: "Read status metadata for a job. The relay does not keep the job's output.",
	}, s.toolJobStatus)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "job_logs",
		Description: "Read a page of a job's output from the machine. offset is a log sequence number; pass next_seq back to read the following page.",
	}, s.toolJobLogs)
	mcp.AddTool(s.mcp, &mcp.Tool{
		Name:        "cancel_job",
		Description: "Stop a running job on the machine that owns it.",
	}, s.toolCancelJob)
}

type listOut struct {
	Name     string     `json:"name"`
	Online   bool       `json:"online"`
	OS       string     `json:"os,omitempty"`
	Arch     string     `json:"arch,omitempty"`
	Hostname string     `json:"hostname,omitempty"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
}

func (s *Server) toolListMachines(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	info := tokenInfo(ctx, req)
	if info == nil {
		return nil, nil, fmt.Errorf("unauthenticated")
	}
	allow, err := machineScope(info)
	if err != nil {
		return nil, nil, err
	}
	all, err := s.Store.ListMachines()
	if err != nil {
		return nil, nil, err
	}
	byName := map[string]store.Machine{}
	for _, m := range all {
		byName[m.Name] = m
	}
	var rows []listOut
	if Allows(allow, "*") {
		for _, m := range all {
			if m.RevokedAt != nil {
				continue
			}
			rows = append(rows, machineRow(s, m))
		}
	} else {
		for _, name := range allow {
			m, ok := byName[name]
			if !ok {
				rows = append(rows, listOut{Name: name, Online: false})
				continue
			}
			if m.RevokedAt != nil {
				continue
			}
			rows = append(rows, machineRow(s, m))
		}
	}
	if rows == nil {
		rows = []listOut{}
	}
	body, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func machineRow(s *Server, m store.Machine) listOut {
	return listOut{
		Name:     m.Name,
		Online:   s.Hub.Online(m.Name),
		OS:       m.OS,
		Arch:     m.Arch,
		Hostname: m.Hostname,
		LastSeen: m.LastSeen,
	}
}

type runIn struct {
	Machine    string            `json:"machine"`
	Command    string            `json:"command"`
	Cwd        string            `json:"cwd,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
}

func (s *Server) toolRunCommand(ctx context.Context, req *mcp.CallToolRequest, in runIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	wait := time.Duration(in.TimeoutSec) * time.Second
	if wait <= 0 {
		wait = limits.DefaultCommandTimeout
	}
	if wait > limits.MaxSyncCommandTimeout {
		wait = limits.MaxSyncCommandTimeout
	}
	args := map[string]any{"command": in.Command}
	if in.Cwd != "" {
		args["cwd"] = in.Cwd
	}
	if in.TimeoutSec > 0 {
		args["timeout_sec"] = in.TimeoutSec
	}
	if len(in.Env) > 0 {
		args["env"] = in.Env
	}
	return s.forwardText(ctx, in.Machine, "run_command", args, wait+20*time.Second)
}

type readIn struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Offset  int    `json:"offset,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

func (s *Server) toolReadFile(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"path": in.Path}
	if in.Offset > 0 {
		args["offset"] = in.Offset
	}
	if in.Limit > 0 {
		args["limit"] = in.Limit
	}
	return s.forwardText(ctx, in.Machine, "read_file", args, time.Minute)
}

type writeIn struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (s *Server) toolWriteFile(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	return s.forwardText(ctx, in.Machine, "write_file", map[string]any{
		"path":    in.Path,
		"content": in.Content,
	}, time.Minute)
}

type editIn struct {
	Machine   string `json:"machine"`
	Path      string `json:"path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

func (s *Server) toolEditFile(ctx context.Context, req *mcp.CallToolRequest, in editIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	return s.forwardText(ctx, in.Machine, "edit_file", map[string]any{
		"path":       in.Path,
		"old_string": in.OldString,
		"new_string": in.NewString,
	}, time.Minute)
}

type dirIn struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
}

func (s *Server) toolListDir(ctx context.Context, req *mcp.CallToolRequest, in dirIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	return s.forwardText(ctx, in.Machine, "list_dir", map[string]any{"path": in.Path}, time.Minute)
}

type searchIn struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Pattern string `json:"pattern"`
	Glob    string `json:"glob,omitempty"`
}

func (s *Server) toolSearch(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"path": in.Path, "pattern": in.Pattern}
	if in.Glob != "" {
		args["glob"] = in.Glob
	}
	return s.forwardText(ctx, in.Machine, "search_files", args, 2*time.Minute)
}

type gitIn struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Staged  bool   `json:"staged,omitempty"`
}

func (s *Server) toolGitStatus(ctx context.Context, req *mcp.CallToolRequest, in gitIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	return s.forwardText(ctx, in.Machine, "git_status", map[string]any{"path": in.Path}, time.Minute)
}

func (s *Server) toolGitDiff(ctx context.Context, req *mcp.CallToolRequest, in gitIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	return s.forwardText(ctx, in.Machine, "git_diff", map[string]any{
		"path":   in.Path,
		"staged": in.Staged,
	}, time.Minute)
}

type jobStartIn struct {
	Machine    string            `json:"machine"`
	Command    string            `json:"command"`
	Cwd        string            `json:"cwd,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	TimeoutSec int               `json:"timeout_sec,omitempty"`
}

func (s *Server) toolStartJob(ctx context.Context, req *mcp.CallToolRequest, in jobStartIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine); err != nil {
		return nil, nil, err
	}
	if err := s.ensureActive(in.Machine); err != nil {
		return nil, nil, err
	}
	id := store.NewID("job_")
	if err := s.Store.CreateJob(id, in.Machine, in.Command); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := s.Hub.Call(ctx, in.Machine, protocol.TypeJobStart, protocol.JobStart{
		ID:         id,
		Command:    in.Command,
		Cwd:        in.Cwd,
		Env:        in.Env,
		TimeoutSec: in.TimeoutSec,
	}, nil)
	if err != nil {
		_ = s.Store.UpdateJob(id, "failed", nil, err.Error())
		return nil, nil, err
	}
	body, _ := json.MarshalIndent(map[string]string{
		"job_id":  id,
		"machine": in.Machine,
		"status":  "running",
	}, "", "  ")
	return textResult(string(body))
}

type jobIn struct {
	JobID  string `json:"job_id"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

func (s *Server) toolJobStatus(ctx context.Context, req *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, any, error) {
	job, err := s.jobFor(ctx, req, in.JobID)
	if err != nil {
		return nil, nil, err
	}
	if s.Hub.Online(job.Machine) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var view protocol.JobView
		if err := s.Hub.Call(ctx, job.Machine, protocol.TypeJobStatus, protocol.JobRef{ID: job.ID}, &view); err == nil {
			_ = s.Store.UpdateJob(job.ID, view.Status, view.ExitCode, view.Error)
			job, _ = s.Store.GetJob(job.ID)
		}
	}
	body, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func (s *Server) toolJobLogs(ctx context.Context, req *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, any, error) {
	job, err := s.jobFor(ctx, req, in.JobID)
	if err != nil {
		return nil, nil, err
	}
	if !s.Hub.Online(job.Machine) {
		return nil, nil, fmt.Errorf("machine %q is offline; job logs are kept on the agent, not the relay", job.Machine)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var logs protocol.JobLogs
	if err := s.Hub.Call(ctx, job.Machine, protocol.TypeJobLogs, protocol.JobLogsQuery{
		ID:     job.ID,
		Offset: in.Offset,
		Limit:  in.Limit,
	}, &logs); err != nil {
		return nil, nil, err
	}
	body, err := json.MarshalIndent(logs, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func (s *Server) toolCancelJob(ctx context.Context, req *mcp.CallToolRequest, in jobIn) (*mcp.CallToolResult, any, error) {
	job, err := s.jobFor(ctx, req, in.JobID)
	if err != nil {
		return nil, nil, err
	}
	if !s.Hub.Online(job.Machine) {
		return nil, nil, fmt.Errorf("machine %q is offline", job.Machine)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.Hub.Call(ctx, job.Machine, protocol.TypeJobCancel, protocol.JobRef{ID: job.ID}, nil); err != nil {
		return nil, nil, err
	}
	_ = s.Store.UpdateJob(job.ID, "cancelled", nil, "")
	return textResult("cancelled " + job.ID)
}

func (s *Server) jobFor(ctx context.Context, req *mcp.CallToolRequest, id string) (store.Job, error) {
	if id == "" {
		return store.Job{}, fmt.Errorf("job_id is required")
	}
	job, err := s.Store.GetJob(id)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.authorize(ctx, req, job.Machine); err != nil {
		return store.Job{}, err
	}
	return job, nil
}

func (s *Server) forwardText(ctx context.Context, machine, tool string, args map[string]any, wait time.Duration) (*mcp.CallToolResult, any, error) {
	if err := s.ensureActive(machine); err != nil {
		return nil, nil, err
	}
	s.Log.Info("tool", "machine", machine, "name", tool)
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var res protocol.ToolResult
	if err := s.Hub.Call(ctx, machine, protocol.TypeToolCall, protocol.ToolCall{
		Name:      tool,
		Arguments: args,
	}, &res); err != nil {
		return nil, nil, err
	}
	return textResult(limits.Truncate(res.Content, limits.MaxToolOutput))
}

func textResult(s string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: s}},
	}, nil, nil
}
