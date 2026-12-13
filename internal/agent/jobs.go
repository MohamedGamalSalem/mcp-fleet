package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

// Jobs runs long-lived commands on this machine.
// Output stays in a ring buffer. The relay is told only the status.
type Jobs struct {
	// Docker is nil unless the operator turned the sandbox on.
	Docker *Docker

	mu    sync.Mutex
	all   map[string]*job
	order []string
	awake *awake
}

type job struct {
	id      string
	command string
	status  string
	exit    *int
	errMsg  string
	logs    *logBuf
	cancel  context.CancelFunc
	done    chan struct{}
	awake   bool
}

type logBuf struct {
	mu    sync.Mutex
	lines []protocol.LogLine
	next  int64
	bytes int
}

// NewJobs returns an empty job table.
func NewJobs() *Jobs {
	return &Jobs{all: map[string]*job{}, awake: &awake{}}
}

// Start launches spec. cwd and env are already resolved by the caller.
// onEvent may be nil. It is called without the job lock held.
func (j *Jobs) Start(spec protocol.JobStart, cwd string, env []string, onEvent func(protocol.JobEvent)) error {
	if spec.ID == "" {
		return fmt.Errorf("job id is required")
	}
	if err := CheckCommand(spec.Command); err != nil {
		return err
	}
	parent, cancel := context.WithCancel(context.Background())
	ctx := parent
	stop := func() {}
	if spec.TimeoutSec > 0 {
		d := time.Duration(spec.TimeoutSec) * time.Second
		if d > limits.MaxJobTimeout {
			d = limits.MaxJobTimeout
		}
		ctx, stop = context.WithTimeout(parent, d)
	}
	cmd, cleanup, err := startShell(spec.Command, cwd, env, j.Docker)
	if err != nil {
		stop()
		cancel()
		return err
	}
	jb := &job{
		id:      spec.ID,
		command: spec.Command,
		status:  "running",
		logs:    &logBuf{},
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	j.mu.Lock()
	if _, exists := j.all[spec.ID]; exists {
		j.mu.Unlock()
		cleanup()
		stop()
		cancel()
		return fmt.Errorf("job %s already exists", spec.ID)
	}
	j.all[spec.ID] = jb
	j.order = append(j.order, spec.ID)
	j.dropOldLocked()
	j.mu.Unlock()

	// Stdout is an in-process writer, not a StdoutPipe. Wait then blocks
	// until the copy finishes, so a fast command cannot exit before its
	// output is recorded. StdoutPipe's read end is closed inside Wait.
	stdout := &lineWriter{stream: "stdout", buf: jb.logs}
	stderr := &lineWriter{stream: "stderr", buf: jb.logs}
	cmd.Stdout = stdout
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		cleanup()
		stop()
		cancel()
		j.finish(jb, "failed", nil, err.Error(), onEvent)
		return err
	}
	jb.awake = true
	j.awake.enter()
	jb.logs.add("system", "started")
	go func() {
		defer cleanup()
		defer cancel()
		defer stop()
		waitc := make(chan error, 1)
		go func() { waitc <- cmd.Wait() }()
		var waitErr error
		select {
		case waitErr = <-waitc:
		case <-ctx.Done():
			killProcessGroup(cmd)
			waitErr = <-waitc
		}
		stdout.Flush()
		stderr.Flush()
		status := "completed"
		var code *int
		errMsg := ""
		switch {
		case errors.Is(parent.Err(), context.Canceled):
			status = "cancelled"
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			status = "failed"
			errMsg = "timeout"
		case waitErr != nil:
			status = "failed"
			var ee *exec.ExitError
			if errors.As(waitErr, &ee) {
				c := ee.ExitCode()
				code = &c
			} else {
				errMsg = waitErr.Error()
			}
		default:
			zero := 0
			code = &zero
		}
		j.finish(jb, status, code, errMsg, onEvent)
	}()
	return nil
}

func (j *Jobs) finish(jb *job, status string, code *int, errMsg string, onEvent func(protocol.JobEvent)) {
	j.mu.Lock()
	if jb.status != "running" {
		j.mu.Unlock()
		return
	}
	held := jb.awake
	jb.awake = false
	j.mu.Unlock()
	if held {
		j.awake.leave()
	}
	j.mu.Lock()
	jb.status = status
	jb.exit = code
	jb.errMsg = errMsg
	j.mu.Unlock()
	defer close(jb.done)
	jb.logs.add("system", status)
	if onEvent != nil {
		onEvent(protocol.JobEvent{ID: jb.id, Status: status, ExitCode: code, Error: errMsg})
	}
}

// Shutdown cancels every running job and waits for the process group to die
// and for the status callback to run. Call it before closing the relay socket
// so the final state is reported.
func (j *Jobs) Shutdown(timeout time.Duration) {
	if j == nil {
		return
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	j.mu.Lock()
	var running []*job
	for _, jb := range j.all {
		if jb.status == "running" {
			running = append(running, jb)
		}
	}
	j.mu.Unlock()
	for _, jb := range running {
		jb.cancel()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for _, jb := range running {
		select {
		case <-jb.done:
		case <-timer.C:
			return
		}
	}
}

func (j *Jobs) dropOldLocked() {
	const maxJobs = 50
	guard := 0
	for len(j.order) > maxJobs && guard <= len(j.order) {
		guard++
		id := j.order[0]
		j.order = j.order[1:]
		jb := j.all[id]
		if jb != nil && jb.status == "running" {
			j.order = append(j.order, id)
			continue
		}
		delete(j.all, id)
	}
}

// Cancel stops a job. It waits briefly for the process to exit.
func (j *Jobs) Cancel(id string) error {
	j.mu.Lock()
	jb := j.all[id]
	j.mu.Unlock()
	if jb == nil {
		return fmt.Errorf("unknown job %s", id)
	}
	jb.cancel()
	select {
	case <-jb.done:
	case <-time.After(5 * time.Second):
		return fmt.Errorf("job %s did not exit", id)
	}
	return nil
}

// Status returns metadata for id.
func (j *Jobs) Status(id string) (protocol.JobView, error) {
	j.mu.Lock()
	jb := j.all[id]
	j.mu.Unlock()
	if jb == nil {
		return protocol.JobView{ID: id, Error: "unknown job"}, fmt.Errorf("unknown job %s", id)
	}
	j.mu.Lock()
	view := protocol.JobView{
		OK:       true,
		ID:       jb.id,
		Command:  jb.command,
		Status:   jb.status,
		ExitCode: jb.exit,
		Error:    jb.errMsg,
	}
	j.mu.Unlock()
	return view, nil
}

// Logs returns a page of retained output.
func (j *Jobs) Logs(id string, offset int64, limit int) (protocol.JobLogs, error) {
	j.mu.Lock()
	jb := j.all[id]
	j.mu.Unlock()
	if jb == nil {
		return protocol.JobLogs{ID: id, Error: "unknown job"}, fmt.Errorf("unknown job %s", id)
	}
	lines, next := jb.logs.since(offset, limit)
	return protocol.JobLogs{OK: true, ID: id, Lines: lines, NextSeq: next}, nil
}

// Snapshot lists current jobs so a reconnected agent can refresh the relay.
func (j *Jobs) Snapshot() []protocol.JobEvent {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]protocol.JobEvent, 0, len(j.all))
	for _, jb := range j.all {
		out = append(out, protocol.JobEvent{
			ID:       jb.id,
			Status:   jb.status,
			ExitCode: jb.exit,
			Error:    jb.errMsg,
		})
	}
	return out
}

func (b *logBuf) add(stream, text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, protocol.LogLine{Seq: b.next, Stream: stream, Text: text})
	b.next++
	b.bytes += len(text)
	for len(b.lines) > 1 && (len(b.lines) > 2000 || b.bytes > limits.MaxToolOutput) {
		b.bytes -= len(b.lines[0].Text)
		b.lines[0] = protocol.LogLine{}
		b.lines = b.lines[1:]
	}
}

func (b *logBuf) since(offset int64, limit int) ([]protocol.LogLine, int64) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var lines []protocol.LogLine
	for _, ln := range b.lines {
		if ln.Seq < offset {
			continue
		}
		if len(lines) >= limit {
			break
		}
		lines = append(lines, ln)
	}
	if lines == nil {
		lines = []protocol.LogLine{}
	}
	next := b.next
	if len(lines) > 0 {
		next = lines[len(lines)-1].Seq + 1
	}
	return lines, next
}

// lineWriter splits process output into lines for the ring buffer.
// A trailing partial line is kept until Flush.
type lineWriter struct {
	stream  string
	buf     *logBuf
	mu      sync.Mutex
	partial []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial = append(w.partial, p...)
	start := 0
	for {
		i := bytes.IndexByte(w.partial[start:], '\n')
		if i < 0 {
			break
		}
		w.buf.add(w.stream, trimCR(w.partial[start:start+i]))
		start += i + 1
	}
	if start > 0 {
		n := copy(w.partial, w.partial[start:])
		w.partial = w.partial[:n]
	}
	for len(w.partial) > 1<<20 {
		w.buf.add(w.stream, string(w.partial[:1<<20]))
		n := copy(w.partial, w.partial[1<<20:])
		w.partial = w.partial[:n]
	}
	return len(p), nil
}

func (w *lineWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.partial) == 0 {
		return
	}
	w.buf.add(w.stream, trimCR(w.partial))
	w.partial = nil
}

func trimCR(b []byte) string {
	return string(bytes.TrimRight(b, "\r"))
}
