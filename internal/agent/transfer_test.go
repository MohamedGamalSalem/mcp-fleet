package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/limits"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func listTransferTemps(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var temps []string
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".fleet-transfer-") {
			temps = append(temps, ent.Name())
		}
	}
	return temps
}

func TestWriteTransferMaxSizeAbortsAndCleansUp(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()

	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "big1",
		Path:       "out.bin",
		Offset:     0,
		Data:       []byte("abcd"),
	}); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	if got := listTransferTemps(t, root); len(got) != 1 {
		t.Fatalf("expected 1 temp file, got %v", got)
	}

	// Advance tf.written near MaxTransfer so the next small chunk overflows the cap.
	e.mu.Lock()
	tf := e.transfers["big1"]
	e.mu.Unlock()
	tf.mu.Lock()
	tf.written = limits.MaxTransfer - 4
	tf.mu.Unlock()

	err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "big1",
		Path:       "out.bin",
		Offset:     limits.MaxTransfer - 4,
		Data:       []byte("12345"),
		Final:      true,
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected max-size error, got %v", err)
	}
	if got := listTransferTemps(t, root); len(got) != 0 {
		t.Fatalf("temp file leaked after max-size abort: %v", got)
	}
	if _, statErr := os.Stat(filepath.Join(root, "out.bin")); !os.IsNotExist(statErr) {
		t.Fatalf("target file should not exist: %v", statErr)
	}
	e.mu.Lock()
	remaining := len(e.transfers)
	e.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 transfers in map, got %d", remaining)
	}
}

func TestAbortTransfersCleansUp(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()

	for _, id := range []string{"t1", "t2"} {
		if err := e.WriteTransfer(ctx, protocol.TransferWrite{
			TransferID: id,
			Path:       id + ".bin",
			Offset:     0,
			Data:       []byte("partial"),
		}); err != nil {
			t.Fatalf("start %s: %v", id, err)
		}
	}
	if got := listTransferTemps(t, root); len(got) != 2 {
		t.Fatalf("expected 2 temp files, got %v", got)
	}

	e.AbortTransfers()

	if got := listTransferTemps(t, root); len(got) != 0 {
		t.Fatalf("temp files leaked after AbortTransfers: %v", got)
	}
	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "t1",
		Path:       "t1.bin",
		Offset:     7,
		Data:       []byte("more"),
		Final:      true,
	}); err == nil {
		t.Fatal("expected error continuing aborted transfer")
	}
}

func TestReapStaleTransfers(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()

	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "stale",
		Path:       "stale.bin",
		Offset:     0,
		Data:       []byte("old"),
	}); err != nil {
		t.Fatalf("start stale: %v", err)
	}
	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "fresh",
		Path:       "fresh.bin",
		Offset:     0,
		Data:       []byte("hello "),
	}); err != nil {
		t.Fatalf("start fresh: %v", err)
	}

	e.mu.Lock()
	staleTF := e.transfers["stale"]
	e.mu.Unlock()
	staleTF.mu.Lock()
	staleTF.updated = time.Now().Add(-transferTTL - time.Minute)
	staleTF.mu.Unlock()

	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "fresh",
		Path:       "fresh.bin",
		Offset:     6,
		Data:       []byte("world"),
		Final:      true,
	}); err != nil {
		t.Fatalf("finish fresh: %v", err)
	}

	if got := listTransferTemps(t, root); len(got) != 0 {
		t.Fatalf("stale temp file was not reaped: %v", got)
	}
	body, err := os.ReadFile(filepath.Join(root, "fresh.bin"))
	if err != nil || string(body) != "hello world" {
		t.Fatalf("fresh.bin = %q, err = %v", string(body), err)
	}
	e.mu.Lock()
	_, staleStillPresent := e.transfers["stale"]
	e.mu.Unlock()
	if staleStillPresent {
		t.Fatal("stale transfer still in map")
	}
}

func TestWriteTransferConcurrentFramesSafe(t *testing.T) {
	root := t.TempDir()
	e := testExec(t, root)
	ctx := context.Background()

	if err := e.WriteTransfer(ctx, protocol.TransferWrite{
		TransferID: "race1",
		Path:       "race.bin",
		Offset:     0,
		Data:       []byte("init"),
	}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = e.WriteTransfer(ctx, protocol.TransferWrite{
				TransferID: "race1",
				Path:       "race.bin",
				Offset:     int64(i * 4),
				Data:       []byte("xxxx"),
				Final:      i == 7,
			})
		}(i)
	}
	wg.Wait()
	e.AbortTransfers()
	if got := listTransferTemps(t, root); len(got) != 0 {
		t.Fatalf("temp files leaked after concurrent frames: %v", got)
	}
}
