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
	regs := map[string]func(name, desc string){
		"list_machines": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolListMachines)
		},
		"run_command": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolRunCommand)
		},
		"read_file": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolReadFile)
		},
		"write_file": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolWriteFile)
		},
		"edit_file": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolEditFile)
		},
		"list_dir": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolListDir)
		},
		"search_files": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolSearch)
		},
		"git_status": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolGitStatus)
		},
		"git_diff": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolGitDiff)
		},
		"transfer_file": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolTransfer)
		},
		"start_job": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolStartJob)
		},
		"job_status": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolJobStatus)
		},
		"job_logs": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolJobLogs)
		},
		"cancel_job": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolCancelJob)
		},
		"search_tools": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolSearchTools)
		},
		"start_session": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolStartSession)
		},
		"session_write": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolSessionWrite)
		},
		"session_read": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolSessionRead)
		},
		"list_sessions": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolListSessions)
		},
		"kill_session": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolKillSession)
		},
		"browser": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolBrowser)
		},
		"computer_screenshot": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolComputerScreenshot)
		},
		"computer_action": func(name, desc string) {
			mcp.AddTool(s.mcp, &mcp.Tool{Name: name, Description: desc}, s.toolComputerAction)
		},
	}
	for _, tool := range s.tools.offered() {
		reg, ok := regs[tool.Canonical]
		if !ok {
			panic("mcp tool " + tool.Canonical + " has no handler")
		}
		reg(tool.Name, tool.Description)
	}
}

type listOut struct {
	Name            string                `json:"name"`
	Online          bool                  `json:"online"`
	Paused          bool                  `json:"paused"`
	OS              string                `json:"os,omitempty"`
	Arch            string                `json:"arch,omitempty"`
	Version         string                `json:"version,omitempty"`
	Hostname        string                `json:"hostname,omitempty"`
	LastSeen        *time.Time            `json:"last_seen,omitempty"`
	System          *protocol.SystemStats `json:"system,omitempty"`
	SystemUpdatedAt *time.Time            `json:"system_updated_at,omitempty"`
}

const systemStatsFreshFor = 45 * time.Second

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
			rows = append(rows, s.machineRow(ctx, req, m))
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
			rows = append(rows, s.machineRow(ctx, req, m))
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

func (s *Server) machineRow(ctx context.Context, req *mcp.CallToolRequest, m store.Machine) listOut {
	online := s.Hub.Online(m.Name)
	row := listOut{
		Name:     m.Name,
		Online:   online,
		Paused:   m.PausedAt != nil,
		OS:       m.OS,
		Arch:     m.Arch,
		Version:  m.AgentVersion,
		Hostname: m.Hostname,
		LastSeen: m.LastSeen,
	}
	if !online || m.PausedAt != nil || m.RevokedAt != nil {
		return row
	}
	if err := s.authorize(ctx, req, m.Name, CapRead); err != nil {
		return row
	}
	stats, updated := s.Hub.SystemStats(m.ID)
	if stats == nil || updated.IsZero() || time.Since(updated) > systemStatsFreshFor {
		return row
	}
	updated = updated.UTC()
	row.System = stats
	row.SystemUpdatedAt = &updated
	return row
}

type runIn struct {
	Machine    string            `json:"machine" jsonschema:"machine name"`
	Command    string            `json:"command" jsonschema:"shell command"`
	Cwd        string            `json:"cwd,omitempty" jsonschema:"working directory inside an allowed root"`
	TimeoutSec int               `json:"timeout_sec,omitempty" jsonschema:"seconds, default 60, max 600"`
	Env        map[string]string `json:"env,omitempty" jsonschema:"environment variables merged over the agent environment"`
}

func (s *Server) toolRunCommand(ctx context.Context, req *mcp.CallToolRequest, in runIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapShell); err != nil {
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
	return s.forwardTool(ctx, in.Machine, "run_command", args, wait+20*time.Second)
}

type readIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"file path"`
	Offset  int    `json:"offset,omitempty" jsonschema:"1-based start line"`
	Limit   int    `json:"limit,omitempty" jsonschema:"max lines, default 2000"`
}

func (s *Server) toolReadFile(ctx context.Context, req *mcp.CallToolRequest, in readIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapRead); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"path": in.Path}
	if in.Offset > 0 {
		args["offset"] = in.Offset
	}
	if in.Limit > 0 {
		args["limit"] = in.Limit
	}
	return s.forwardTool(ctx, in.Machine, "read_file", args, time.Minute)
}

type writeIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"file path"`
	Content string `json:"content" jsonschema:"full new file contents"`
}

func (s *Server) toolWriteFile(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapWrite); err != nil {
		return nil, nil, err
	}
	return s.forwardTool(ctx, in.Machine, "write_file", map[string]any{
		"path":    in.Path,
		"content": in.Content,
	}, time.Minute)
}

type editIn struct {
	Machine   string `json:"machine" jsonschema:"machine name"`
	Path      string `json:"path" jsonschema:"file path"`
	OldString string `json:"old_string" jsonschema:"exact text to replace; must match once"`
	NewString string `json:"new_string" jsonschema:"replacement text"`
}

func (s *Server) toolEditFile(ctx context.Context, req *mcp.CallToolRequest, in editIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapWrite); err != nil {
		return nil, nil, err
	}
	return s.forwardTool(ctx, in.Machine, "edit_file", map[string]any{
		"path":       in.Path,
		"old_string": in.OldString,
		"new_string": in.NewString,
	}, time.Minute)
}

type dirIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"directory path"`
}

func (s *Server) toolListDir(ctx context.Context, req *mcp.CallToolRequest, in dirIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapRead); err != nil {
		return nil, nil, err
	}
	return s.forwardTool(ctx, in.Machine, "list_dir", map[string]any{"path": in.Path}, time.Minute)
}

type searchIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"directory to search"`
	Pattern string `json:"pattern" jsonschema:"regular expression"`
	Glob    string `json:"glob,omitempty" jsonschema:"file name pattern such as *.go"`
}

func (s *Server) toolSearch(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapRead); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"path": in.Path, "pattern": in.Pattern}
	if in.Glob != "" {
		args["glob"] = in.Glob
	}
	return s.forwardTool(ctx, in.Machine, "search_files", args, 2*time.Minute)
}

type gitPathIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"repository directory"`
}

type gitDiffIn struct {
	Machine string `json:"machine" jsonschema:"machine name"`
	Path    string `json:"path" jsonschema:"repository directory"`
	Staged  bool   `json:"staged,omitempty" jsonschema:"diff the index instead of the work tree"`
}

func (s *Server) toolGitStatus(ctx context.Context, req *mcp.CallToolRequest, in gitPathIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapGit); err != nil {
		return nil, nil, err
	}
	return s.forwardTool(ctx, in.Machine, "git_status", map[string]any{"path": in.Path}, time.Minute)
}

func (s *Server) toolGitDiff(ctx context.Context, req *mcp.CallToolRequest, in gitDiffIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapGit); err != nil {
		return nil, nil, err
	}
	return s.forwardTool(ctx, in.Machine, "git_diff", map[string]any{
		"path":   in.Path,
		"staged": in.Staged,
	}, time.Minute)
}

type jobStartIn struct {
	Machine    string            `json:"machine" jsonschema:"machine name"`
	Command    string            `json:"command" jsonschema:"shell command"`
	Cwd        string            `json:"cwd,omitempty" jsonschema:"working directory inside an allowed root"`
	Env        map[string]string `json:"env,omitempty" jsonschema:"environment variables merged over the agent environment"`
	TimeoutSec int               `json:"timeout_sec,omitempty" jsonschema:"seconds, 0 means no timeout, max 86400"`
}

func (s *Server) toolStartJob(ctx context.Context, req *mcp.CallToolRequest, in jobStartIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapShell); err != nil {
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

type jobIDIn struct {
	JobID string `json:"job_id" jsonschema:"job id returned by start_job"`
}

type jobLogsIn struct {
	JobID  string `json:"job_id" jsonschema:"job id returned by start_job"`
	Offset int64  `json:"offset,omitempty" jsonschema:"first log sequence to return"`
	Limit  int    `json:"limit,omitempty" jsonschema:"max lines, default 200"`
}

func (s *Server) toolJobStatus(ctx context.Context, req *mcp.CallToolRequest, in jobIDIn) (*mcp.CallToolResult, any, error) {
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

func (s *Server) toolJobLogs(ctx context.Context, req *mcp.CallToolRequest, in jobLogsIn) (*mcp.CallToolResult, any, error) {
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

func (s *Server) toolCancelJob(ctx context.Context, req *mcp.CallToolRequest, in jobIDIn) (*mcp.CallToolResult, any, error) {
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

type sessionStartIn struct {
	Machine string            `json:"machine" jsonschema:"machine name"`
	Command string            `json:"command" jsonschema:"shell command"`
	Cwd     string            `json:"cwd,omitempty" jsonschema:"working directory inside an allowed root"`
	Env     map[string]string `json:"env,omitempty" jsonschema:"environment variables merged over the agent environment"`
	Cols    int               `json:"cols,omitempty" jsonschema:"terminal columns, default 80"`
	Rows    int               `json:"rows,omitempty" jsonschema:"terminal rows, default 24"`
}

type sessionIDIn struct {
	SessionID string `json:"session_id" jsonschema:"session id returned by start_session"`
}

type sessionWriteIn struct {
	SessionID string `json:"session_id" jsonschema:"session id returned by start_session"`
	Data      string `json:"data" jsonschema:"bytes to write to the terminal input"`
}

type sessionReadIn struct {
	SessionID string `json:"session_id" jsonschema:"session id returned by start_session"`
	Offset    int    `json:"offset,omitempty" jsonschema:"absolute byte offset, 0 reads from the start of the retained buffer"`
	Limit     int    `json:"limit,omitempty" jsonschema:"max bytes, default and max 65536"`
}

type sessionListIn struct {
	Machine string `json:"machine,omitempty" jsonschema:"machine name; omit for every machine this token may use"`
}

func (s *Server) toolStartSession(ctx context.Context, req *mcp.CallToolRequest, in sessionStartIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapShell); err != nil {
		return nil, nil, err
	}
	if err := s.ensureActive(in.Machine); err != nil {
		return nil, nil, err
	}
	id := store.NewID("ses_")
	if err := s.Store.CreateSession(id, in.Machine, in.Command); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := s.Hub.Call(ctx, in.Machine, protocol.TypeSessionStart, protocol.SessionStart{
		ID: id, Command: in.Command, Cwd: in.Cwd, Env: in.Env, Cols: in.Cols, Rows: in.Rows,
	}, nil)
	if err != nil {
		_ = s.Store.UpdateSession(id, "failed", nil, err.Error())
		return nil, nil, err
	}
	body, _ := json.MarshalIndent(map[string]string{
		"session_id": id,
		"machine":    in.Machine,
		"status":     "running",
	}, "", "  ")
	return textResult(string(body))
}

func (s *Server) toolSessionWrite(ctx context.Context, req *mcp.CallToolRequest, in sessionWriteIn) (*mcp.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, req, in.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if !s.Hub.Online(sess.Machine) {
		return nil, nil, fmt.Errorf("machine %q is offline", sess.Machine)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.Hub.Call(ctx, sess.Machine, protocol.TypeSessionWrite, protocol.SessionWrite{ID: sess.ID, Data: in.Data}, nil); err != nil {
		return nil, nil, err
	}
	return textResult("wrote " + sess.ID)
}

func (s *Server) toolSessionRead(ctx context.Context, req *mcp.CallToolRequest, in sessionReadIn) (*mcp.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, req, in.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if !s.Hub.Online(sess.Machine) {
		return nil, nil, fmt.Errorf("machine %q is offline; terminal output is kept on the agent, not the relay", sess.Machine)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out protocol.SessionOutput
	if err := s.Hub.Call(ctx, sess.Machine, protocol.TypeSessionRead, protocol.SessionRead{
		ID: sess.ID, Offset: in.Offset, Limit: in.Limit,
	}, &out); err != nil {
		return nil, nil, err
	}
	if out.Status != "" && out.Status != sess.Status {
		_ = s.Store.UpdateSession(sess.ID, out.Status, nil, "")
	}
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func (s *Server) toolListSessions(ctx context.Context, req *mcp.CallToolRequest, in sessionListIn) (*mcp.CallToolResult, any, error) {
	if in.Machine != "" {
		if err := s.authorize(ctx, req, in.Machine, CapShell); err != nil {
			return nil, nil, err
		}
		if err := s.ensureActive(in.Machine); err != nil {
			return nil, nil, err
		}
	}
	rows, err := s.Store.ListSessions(in.Machine)
	if err != nil {
		return nil, nil, err
	}
	var visible []store.Session
	for _, row := range rows {
		if err := s.authorize(ctx, req, row.Machine, CapShell); err != nil {
			continue
		}
		visible = append(visible, row)
	}
	if visible == nil {
		visible = []store.Session{}
	}
	body, err := json.MarshalIndent(visible, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func (s *Server) toolKillSession(ctx context.Context, req *mcp.CallToolRequest, in sessionIDIn) (*mcp.CallToolResult, any, error) {
	sess, err := s.sessionFor(ctx, req, in.SessionID)
	if err != nil {
		return nil, nil, err
	}
	if !s.Hub.Online(sess.Machine) {
		return nil, nil, fmt.Errorf("machine %q is offline", sess.Machine)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.Hub.Call(ctx, sess.Machine, protocol.TypeSessionKill, protocol.JobRef{ID: sess.ID}, nil); err != nil {
		return nil, nil, err
	}
	_ = s.Store.UpdateSession(sess.ID, "killed", nil, "")
	return textResult("killed " + sess.ID)
}

func (s *Server) sessionFor(ctx context.Context, req *mcp.CallToolRequest, id string) (store.Session, error) {
	if id == "" {
		return store.Session{}, fmt.Errorf("session_id is required")
	}
	sess, err := s.Store.GetSession(id)
	if err != nil {
		return store.Session{}, err
	}
	if err := s.authorize(ctx, req, sess.Machine, CapShell); err != nil {
		return store.Session{}, err
	}
	if err := s.ensureActive(sess.Machine); err != nil {
		return store.Session{}, err
	}
	return sess, nil
}

func (s *Server) jobFor(ctx context.Context, req *mcp.CallToolRequest, id string) (store.Job, error) {
	if id == "" {
		return store.Job{}, fmt.Errorf("job_id is required")
	}
	job, err := s.Store.GetJob(id)
	if err != nil {
		return store.Job{}, err
	}
	if err := s.authorize(ctx, req, job.Machine, CapShell); err != nil {
		return store.Job{}, err
	}
	if err := s.ensureActive(job.Machine); err != nil {
		return store.Job{}, err
	}
	return job, nil
}

type browserIn struct {
	Machine  string `json:"machine" jsonschema:"machine name"`
	Action   string `json:"action" jsonschema:"goto, snapshot, screenshot, click, fill, press, back, reload, or close"`
	URL      string `json:"url,omitempty" jsonschema:"http or https URL for goto; must match browser_origins"`
	Selector string `json:"selector,omitempty" jsonschema:"CSS or Playwright selector for click or fill"`
	Text     string `json:"text,omitempty" jsonschema:"text to enter for fill"`
	Key      string `json:"key,omitempty" jsonschema:"key name for press, such as Enter or Escape"`
	FullPage bool   `json:"full_page,omitempty" jsonschema:"capture the full scrollable page for screenshot"`
}

type computerScreenshotIn struct {
	Machine  string `json:"machine" jsonschema:"machine name"`
	Display  int    `json:"display,omitempty" jsonschema:"display index, 0 for main display"`
	MaxWidth int    `json:"max_width,omitempty" jsonschema:"optional maximum image width in pixels"`
}

type computerActionIn struct {
	Machine   string   `json:"machine" jsonschema:"machine name"`
	Action    string   `json:"action" jsonschema:"click, double_click, right_click, move, drag, scroll, type, or key"`
	X         int      `json:"x,omitempty" jsonschema:"logical X coordinate"`
	Y         int      `json:"y,omitempty" jsonschema:"logical Y coordinate"`
	ToX       int      `json:"to_x,omitempty" jsonschema:"drag destination logical X coordinate"`
	ToY       int      `json:"to_y,omitempty" jsonschema:"drag destination logical Y coordinate"`
	DX        int      `json:"dx,omitempty" jsonschema:"horizontal scroll delta"`
	DY        int      `json:"dy,omitempty" jsonschema:"vertical scroll delta"`
	Text      string   `json:"text,omitempty" jsonschema:"text to type for action=type"`
	Key       string   `json:"key,omitempty" jsonschema:"key name for action=key, such as return, escape, tab, or a"`
	Modifiers []string `json:"modifiers,omitempty" jsonschema:"optional modifier keys: shift, ctrl, alt, cmd/meta"`
}

func (s *Server) toolBrowser(ctx context.Context, req *mcp.CallToolRequest, in browserIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapBrowser); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"action": in.Action}
	if in.URL != "" {
		args["url"] = in.URL
	}
	if in.Selector != "" {
		args["selector"] = in.Selector
	}
	if in.Text != "" {
		args["text"] = in.Text
	}
	if in.Key != "" {
		args["key"] = in.Key
	}
	if in.FullPage {
		args["full_page"] = true
	}
	return s.forwardTool(ctx, in.Machine, "browser", args, 90*time.Second)
}

func (s *Server) toolComputerScreenshot(ctx context.Context, req *mcp.CallToolRequest, in computerScreenshotIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapComputer); err != nil {
		return nil, nil, err
	}
	args := map[string]any{}
	if in.Display != 0 {
		args["display"] = in.Display
	}
	if in.MaxWidth != 0 {
		args["max_width"] = in.MaxWidth
	}
	return s.forwardTool(ctx, in.Machine, "computer_screenshot", args, 90*time.Second)
}

func (s *Server) toolComputerAction(ctx context.Context, req *mcp.CallToolRequest, in computerActionIn) (*mcp.CallToolResult, any, error) {
	if err := s.authorize(ctx, req, in.Machine, CapComputer); err != nil {
		return nil, nil, err
	}
	args := map[string]any{"action": in.Action}
	if in.X != 0 {
		args["x"] = in.X
	}
	if in.Y != 0 {
		args["y"] = in.Y
	}
	if in.ToX != 0 {
		args["to_x"] = in.ToX
	}
	if in.ToY != 0 {
		args["to_y"] = in.ToY
	}
	if in.DX != 0 {
		args["dx"] = in.DX
	}
	if in.DY != 0 {
		args["dy"] = in.DY
	}
	if in.Text != "" {
		args["text"] = in.Text
	}
	if in.Key != "" {
		args["key"] = in.Key
	}
	if len(in.Modifiers) > 0 {
		args["modifiers"] = in.Modifiers
	}
	return s.forwardTool(ctx, in.Machine, "computer_action", args, 90*time.Second)
}

func (s *Server) forwardTool(ctx context.Context, machine, tool string, args map[string]any, wait time.Duration) (*mcp.CallToolResult, any, error) {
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
	if len(res.Image) == 0 {
		return textResult(limits.Truncate(res.Content, limits.MaxToolOutput))
	}
	if len(res.Image) > limits.MaxImage {
		return nil, nil, fmt.Errorf("image result exceeds limit (%d > %d bytes)", len(res.Image), limits.MaxImage)
	}
	if !allowedImageMIME(res.ImageMIME) {
		return nil, nil, fmt.Errorf("unsupported image media type %q", res.ImageMIME)
	}
	var content []mcp.Content
	if res.Content != "" {
		content = append(content, &mcp.TextContent{Text: limits.Truncate(res.Content, limits.MaxToolOutput)})
	}
	content = append(content, &mcp.ImageContent{
		Data:     res.Image,
		MIMEType: res.ImageMIME,
	})
	return &mcp.CallToolResult{Content: content}, nil, nil
}

func allowedImageMIME(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}

type searchToolsIn struct {
	Query string `json:"query,omitempty" jsonschema:"case-insensitive text matched against the tool name and description; empty lists every visible tool"`
}

func (s *Server) toolSearchTools(ctx context.Context, req *mcp.CallToolRequest, in searchToolsIn) (*mcp.CallToolResult, any, error) {
	if tokenInfo(ctx, req) == nil {
		return nil, nil, fmt.Errorf("unauthenticated")
	}
	s.Log.Info("tool", "name", s.tools.canonical("search_tools"))
	hits := s.tools.search(in.Query)
	if hits == nil {
		hits = []ToolHit{}
	}
	body, err := json.MarshalIndent(hits, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	return textResult(string(body))
}

func textResult(s string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: s}},
	}, nil, nil
}
