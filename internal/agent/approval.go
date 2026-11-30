package agent

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Request is one action waiting for a person at the machine.
type Request struct {
	ID     string
	Tool   string
	Detail string
}

// Approver decides whether a mutating action may run.
type Approver interface {
	Approve(ctx context.Context, req Request) error
}

// StdinApprover reads "approve <id>" or "deny <id>" lines from In.
// Concurrent requests are serialized so prompts do not interleave.
type StdinApprover struct {
	In  io.Reader
	Out io.Writer
	mu  sync.Mutex
}

// Approve blocks until the operator answers or ctx ends.
func (s *StdinApprover) Approve(ctx context.Context, req Request) error {
	if s.In == nil || s.Out == nil {
		return fmt.Errorf("approval required and no terminal is attached")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.Out, "approval required %s tool=%s\n%s\nType 'approve %s' or 'deny %s'\n", req.ID, req.Tool, req.Detail, req.ID, req.ID)
	lines := make(chan string, 1)
	errc := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(s.In)
		if !sc.Scan() {
			if err := sc.Err(); err != nil {
				errc <- err
				return
			}
			errc <- fmt.Errorf("approval input closed")
			return
		}
		lines <- sc.Text()
	}()
	select {
	case <-ctx.Done():
		return fmt.Errorf("approval timed out: %w", ctx.Err())
	case err := <-errc:
		return err
	case line := <-lines:
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "approve" && fields[1] == req.ID {
			return nil
		}
		return fmt.Errorf("denied")
	}
}
