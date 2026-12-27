package agent

import (
	"os/exec"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/pty"
)

const (
	sessionBuffer = 256 << 10
	sessionRead   = 64 << 10
)

// Sessions are interactive terminals on this machine.
// Output stays here. The relay stores only metadata.
type Sessions struct {
	mu    sync.Mutex
	all   map[string]*session
	order []string
}

type session struct {
	id      string
	command string
	con     *pty.Console
	buf     *byteBuf
	status  string
	exit    *int
	errMsg  string
	done    chan struct{}
}

// NewSessions returns an empty session table.
func NewSessions() *Sessions {
	return &Sessions{all: map[string]*session{}}
}

// Start opens a terminal and runs spec.Command in it.
func (s *Sessions) Start(spec protocol.SessionStart, cwd string, env []string, onEvent func(protocol.SessionEvent)) error {
	return s.start(spec, cwd, env, onEvent, shellCommand(spec.Command))
}

func (s *Sessions) start(spec protocol.SessionStart, cwd string, env []string, onEvent func(protocol.SessionEvent), cmd *exec.Cmd) error {
	if spec.ID == "" {
		return errString("session id is required")
	}
	if spec.Command == "" {
		return errString("command is required")
	}
	cols, rows := spec.Cols, spec.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	if cols > 500 {
		cols = 500
	}
	if rows > 200 {
		rows = 200
	}
	cmd.Dir = cwd
	cmd.Env = env
	con, err := pty.Start(cmd, cols, rows)
	if err != nil {
		return err
	}
	sess := &session{
		id:      spec.ID,
		command: spec.Command,
		con:     con,
		buf:     &byteBuf{},
		status:  "running",
		done:    make(chan struct{}),
	}
	s.mu.Lock()
	if _, exists := s.all[spec.ID]; exists {
		s.mu.Unlock()
		con.Close()
		return errString("session " + spec.ID + " already exists")
	}
	s.all[spec.ID] = sess
	s.order = append(s.order, spec.ID)
	s.dropOldLocked()
	s.mu.Unlock()
	go s.pump(sess, onEvent)
	return nil
}

func (s *Sessions) pump(sess *session, onEvent func(protocol.SessionEvent)) {
	readDone := make(chan struct{})
	go func() {
		tmp := make([]byte, 4096)
		for {
			n, err := sess.con.Read(tmp)
			if n > 0 {
				sess.buf.append(tmp[:n])
			}
			if err != nil {
				break
			}
		}
		close(readDone)
	}()
	waitErr := sess.con.Wait()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
	}
	// Close after the reader has had a chance to drain. Closing first drops
	// bytes still sitting in the ConPTY pipe.
	_ = sess.con.Close()
	select {
	case <-readDone:
	case <-time.After(time.Second):
	}
	status := "exited"
	var code *int
	errMsg := ""
	if waitErr != nil {
		status = "failed"
		actual := pty.ExitCode(waitErr)
		if actual >= 0 {
			code = &actual
		}
		errMsg = waitErr.Error()
	} else {
		zero := 0
		code = &zero
	}
	s.finish(sess, status, code, errMsg, onEvent)
}

func (s *Sessions) finish(sess *session, status string, code *int, errMsg string, onEvent func(protocol.SessionEvent)) {
	s.mu.Lock()
	if sess.status != "running" {
		s.mu.Unlock()
		return
	}
	sess.status = status
	sess.exit = code
	sess.errMsg = errMsg
	s.mu.Unlock()
	defer close(sess.done)
	if onEvent != nil {
		onEvent(protocol.SessionEvent{ID: sess.id, Status: status, ExitCode: code, Error: errMsg})
	}
}

// Write copies data to the terminal input.
func (s *Sessions) Write(id, data string) error {
	sess, err := s.running(id)
	if err != nil {
		return err
	}
	_, err = sess.con.Write([]byte(data))
	return err
}

// Read returns output starting at the absolute byte offset.
func (s *Sessions) Read(id string, offset int, limit int) (protocol.SessionOutput, error) {
	s.mu.Lock()
	sess := s.all[id]
	status := ""
	if sess != nil {
		status = sess.status
	}
	s.mu.Unlock()
	if sess == nil {
		return protocol.SessionOutput{}, errString("unknown session " + id)
	}
	if limit <= 0 || limit > sessionRead {
		limit = sessionRead
	}
	data, next := sess.buf.read(offset, limit)
	return protocol.SessionOutput{
		OK:         true,
		ID:         id,
		Data:       string(data),
		NextOffset: next,
		Status:     status,
	}, nil
}

// List returns the sessions on this machine.
func (s *Sessions) List() []protocol.SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.SessionView, 0, len(s.order))
	for _, id := range s.order {
		sess := s.all[id]
		if sess == nil {
			continue
		}
		out = append(out, protocol.SessionView{
			OK: true, ID: sess.id, Command: sess.command, Status: sess.status, ExitCode: sess.exit,
		})
	}
	return out
}

// Snapshot lists current sessions so a reconnected agent can refresh the relay.
func (s *Sessions) Snapshot() []protocol.SessionEvent {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]protocol.SessionEvent, 0, len(s.all))
	for _, sess := range s.all {
		out = append(out, protocol.SessionEvent{
			ID:       sess.id,
			Status:   sess.status,
			ExitCode: sess.exit,
			Error:    sess.errMsg,
		})
	}
	return out
}

// Kill stops one session.
func (s *Sessions) Kill(id string) error {
	sess, err := s.running(id)
	if err != nil {
		return err
	}
	sess.con.Kill()
	select {
	case <-sess.done:
	case <-time.After(3 * time.Second):
	}
	return nil
}

// Shutdown stops every running session.
func (s *Sessions) Shutdown(timeout time.Duration) {
	if s == nil {
		return
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	s.mu.Lock()
	var running []*session
	for _, sess := range s.all {
		if sess.status == "running" {
			running = append(running, sess)
		}
	}
	s.mu.Unlock()
	for _, sess := range running {
		sess.con.Kill()
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for _, sess := range running {
		select {
		case <-sess.done:
		case <-timer.C:
			return
		}
	}
}

func (s *Sessions) running(id string) (*session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.all[id]
	if sess == nil {
		return nil, errString("unknown session " + id)
	}
	if sess.status != "running" {
		return nil, errString("session " + id + " is " + sess.status)
	}
	return sess, nil
}

func (s *Sessions) dropOldLocked() {
	const maxSessions = 30
	guard := 0
	for len(s.order) > maxSessions && guard <= len(s.order) {
		guard++
		id := s.order[0]
		s.order = s.order[1:]
		sess := s.all[id]
		if sess != nil && sess.status == "running" {
			s.order = append(s.order, id)
			continue
		}
		delete(s.all, id)
	}
}

func errString(s string) error { return &sessionError{s} }

type sessionError struct{ s string }

func (e *sessionError) Error() string { return e.s }

type byteBuf struct {
	mu   sync.Mutex
	buf  []byte
	base int
}

func (b *byteBuf) append(p []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if len(b.buf) > sessionBuffer {
		drop := len(b.buf) - sessionBuffer
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:sessionBuffer]
		b.base += drop
	}
}

func (b *byteBuf) read(offset, limit int) ([]byte, int) {
	data, next := b.raw(offset, limit)
	return validUTF8(data), next
}

func (b *byteBuf) raw(offset, limit int) ([]byte, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if offset < b.base {
		offset = b.base
	}
	start := offset - b.base
	if start > len(b.buf) {
		start = len(b.buf)
	}
	end := len(b.buf)
	if start+limit < end {
		end = start + limit
	}
	out := append([]byte(nil), b.buf[start:end]...)
	return out, b.base + end
}

func validUTF8(b []byte) []byte {
	if utf8.Valid(b) {
		return b
	}
	dst := make([]byte, 0, len(b))
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size == 1 {
			dst = append(dst, '?')
		} else {
			dst = append(dst, b[:size]...)
		}
		b = b[size:]
	}
	return dst
}
