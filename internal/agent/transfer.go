package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

var transferTTL = 15 * time.Minute

type transferFile struct {
	mu      sync.Mutex
	f       *os.File
	tmp     string
	path    string
	written int64
	updated time.Time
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
	e.reapStaleTransfers()

	e.mu.Lock()
	tf := e.transfers[w.TransferID]
	e.mu.Unlock()
	if tf == nil {
		if w.Offset != 0 {
			return errors.New("transfer is missing its first chunk")
		}
		if int64(len(w.Data)) > limits.MaxTransfer {
			return fmt.Errorf("transfer exceeds %d bytes", limits.MaxTransfer)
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
		if err := ctx.Err(); err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(resolved), ".fleet-transfer-*")
		if err != nil {
			return err
		}
		tf = &transferFile{f: tmp, tmp: tmp.Name(), path: resolved, updated: time.Now()}
		tf.mu.Lock()
		e.mu.Lock()
		if err := ctx.Err(); err != nil {
			e.mu.Unlock()
			tf.abortLocked()
			tf.mu.Unlock()
			return err
		}
		if _, exists := e.transfers[w.TransferID]; exists {
			e.mu.Unlock()
			tf.abortLocked()
			tf.mu.Unlock()
			return fmt.Errorf("transfer %s already exists", w.TransferID)
		}
		if e.transfers == nil {
			e.transfers = map[string]*transferFile{}
		}
		e.transfers[w.TransferID] = tf
		e.mu.Unlock()
	} else {
		tf.mu.Lock()
	}
	defer tf.mu.Unlock()

	if tf.f == nil {
		return errors.New("transfer was closed")
	}
	if w.Offset != tf.written {
		tf.abortLocked()
		e.deleteTransfer(w.TransferID, tf)
		return fmt.Errorf("unexpected offset %d", w.Offset)
	}
	if int64(len(w.Data)) > limits.MaxTransfer-tf.written {
		tf.abortLocked()
		e.deleteTransfer(w.TransferID, tf)
		return fmt.Errorf("transfer exceeds %d bytes", limits.MaxTransfer)
	}
	if len(w.Data) > 0 {
		if _, err := tf.f.Write(w.Data); err != nil {
			tf.abortLocked()
			e.deleteTransfer(w.TransferID, tf)
			return err
		}
		tf.written += int64(len(w.Data))
	}
	if !w.Final {
		tf.updated = time.Now()
		return nil
	}
	closeErr := tf.f.Close()
	tf.f = nil
	if closeErr != nil {
		_ = os.Remove(tf.tmp)
		e.deleteTransfer(w.TransferID, tf)
		return closeErr
	}
	if err := os.Rename(tf.tmp, tf.path); err != nil {
		_ = os.Remove(tf.tmp)
		e.deleteTransfer(w.TransferID, tf)
		return err
	}
	e.deleteTransfer(w.TransferID, tf)
	return nil
}

// AbortTransfers closes and removes every in-flight transfer temp file.
func (e *Executor) AbortTransfers() {
	e.mu.Lock()
	all := e.transfers
	e.transfers = nil
	e.mu.Unlock()
	for _, tf := range all {
		tf.abort()
	}
}

func (e *Executor) reapStaleTransfers() {
	if transferTTL <= 0 {
		return
	}
	now := time.Now()
	type entry struct {
		id string
		tf *transferFile
	}
	e.mu.Lock()
	if len(e.transfers) == 0 {
		e.mu.Unlock()
		return
	}
	snapshot := make([]entry, 0, len(e.transfers))
	for id, tf := range e.transfers {
		snapshot = append(snapshot, entry{id: id, tf: tf})
	}
	e.mu.Unlock()

	for _, item := range snapshot {
		item.tf.mu.Lock()
		if item.tf.f != nil && now.Sub(item.tf.updated) > transferTTL {
			item.tf.abortLocked()
			e.deleteTransfer(item.id, item.tf)
		}
		item.tf.mu.Unlock()
	}
}

func (e *Executor) deleteTransfer(id string, tf *transferFile) {
	e.mu.Lock()
	if e.transfers[id] == tf {
		delete(e.transfers, id)
	}
	e.mu.Unlock()
}

func (tf *transferFile) abort() {
	tf.mu.Lock()
	defer tf.mu.Unlock()
	tf.abortLocked()
}

func (tf *transferFile) abortLocked() {
	if tf.f == nil {
		return
	}
	_ = tf.f.Close()
	tf.f = nil
	_ = os.Remove(tf.tmp)
}
