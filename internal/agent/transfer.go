package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

type transferFile struct {
	f       *os.File
	tmp     string
	path    string
	written int64
}

// StatTransfer reports the size of a file that may be copied.
func (e *Executor) StatTransfer(path, mode string) (protocol.TransferStatResult, error) {
	if mode == "" {
		mode = protocol.TransferModeRelay
	}
	if mode != protocol.TransferModeRelay {
		return protocol.TransferStatResult{Error: "unsupported transfer mode"}, fmt.Errorf("unsupported transfer mode %q", mode)
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return protocol.TransferStatResult{Error: err.Error()}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return protocol.TransferStatResult{Error: err.Error()}, err
	}
	if info.IsDir() {
		err := errors.New("path is a directory")
		return protocol.TransferStatResult{Error: err.Error()}, err
	}
	if info.Size() > limits.MaxTransfer {
		err := fmt.Errorf("file exceeds %d bytes", limits.MaxTransfer)
		return protocol.TransferStatResult{Error: err.Error()}, err
	}
	return protocol.TransferStatResult{OK: true, Size: info.Size(), Mode: mode}, nil
}

// ReadTransfer reads one chunk. The relay holds the chunk only while forwarding it.
func (e *Executor) ReadTransfer(path string, offset int64, length int) (protocol.TransferReadResult, error) {
	if length <= 0 || length > limits.TransferChunk {
		length = limits.TransferChunk
	}
	resolved, err := e.Policy.Resolve(path)
	if err != nil {
		return protocol.TransferReadResult{Error: err.Error()}, err
	}
	f, err := os.Open(resolved)
	if err != nil {
		return protocol.TransferReadResult{Error: err.Error()}, err
	}
	defer f.Close()
	buf := make([]byte, length)
	n, err := f.ReadAt(buf, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return protocol.TransferReadResult{Error: err.Error()}, err
	}
	return protocol.TransferReadResult{OK: true, Data: buf[:n], EOF: n < length}, nil
}

// WriteTransfer writes one chunk into a temp file and renames it into place
// when Final is set. The first chunk is the approval point.
func (e *Executor) WriteTransfer(ctx context.Context, w protocol.TransferWrite) error {
	if w.TransferID == "" {
		return errors.New("transfer_id is required")
	}
	e.mu.Lock()
	tf := e.transfers[w.TransferID]
	e.mu.Unlock()
	if tf == nil {
		if w.Offset != 0 {
			return errors.New("transfer is missing its first chunk")
		}
		if err := e.gate(ctx, "transfer_file", w.Path); err != nil {
			return err
		}
		resolved, err := e.Policy.Resolve(w.Path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(resolved), 0o755); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(resolved), ".fleet-transfer-*")
		if err != nil {
			return err
		}
		tf = &transferFile{f: tmp, tmp: tmp.Name(), path: resolved}
		e.mu.Lock()
		if e.transfers == nil {
			e.transfers = map[string]*transferFile{}
		}
		e.transfers[w.TransferID] = tf
		e.mu.Unlock()
	}
	if w.Offset != tf.written {
		e.abortTransfer(w.TransferID)
		return fmt.Errorf("unexpected offset %d", w.Offset)
	}
	if len(w.Data) > 0 {
		if _, err := tf.f.Write(w.Data); err != nil {
			e.abortTransfer(w.TransferID)
			return err
		}
		tf.written += int64(len(w.Data))
	}
	if !w.Final {
		return nil
	}
	if err := tf.f.Close(); err != nil {
		e.abortTransfer(w.TransferID)
		return err
	}
	if err := os.Rename(tf.tmp, tf.path); err != nil {
		os.Remove(tf.tmp)
		e.dropTransfer(w.TransferID)
		return err
	}
	e.dropTransfer(w.TransferID)
	return nil
}

func (e *Executor) abortTransfer(id string) {
	e.mu.Lock()
	tf := e.transfers[id]
	delete(e.transfers, id)
	e.mu.Unlock()
	if tf == nil {
		return
	}
	_ = tf.f.Close()
	_ = os.Remove(tf.tmp)
}

func (e *Executor) dropTransfer(id string) {
	e.mu.Lock()
	delete(e.transfers, id)
	e.mu.Unlock()
}
