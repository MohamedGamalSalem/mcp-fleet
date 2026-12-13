package agent

import (
	"bytes"
	"testing"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func TestByteBufWraparound(t *testing.T) {
	b := &byteBuf{}
	aChunk := bytes.Repeat([]byte("a"), 200<<10)
	bChunk := bytes.Repeat([]byte("b"), 100<<10)
	cChunk := bytes.Repeat([]byte("c"), 100<<10)
	b.append(aChunk)
	b.append(bChunk)
	b.append(cChunk)

	total := len(aChunk) + len(bChunk) + len(cChunk)
	wantBase := total - sessionBuffer
	if b.base != wantBase || len(b.buf) != sessionBuffer {
		t.Fatalf("base=%d len=%d, want base=%d len=%d", b.base, len(b.buf), wantBase, sessionBuffer)
	}

	// Reading from offset 0 clamps to b.base and pages through the entire retained window.
	var collected []byte
	offset := 0
	for {
		data, next := b.read(offset, sessionRead)
		collected = append(collected, data...)
		if next == offset {
			break
		}
		offset = next
	}
	if offset != total {
		t.Fatalf("final next offset = %d, want %d", offset, total)
	}
	want := make([]byte, 0, sessionBuffer)
	want = append(want, aChunk[wantBase:]...)
	want = append(want, bChunk...)
	want = append(want, cChunk...)
	if !bytes.Equal(collected, want) {
		t.Fatalf("collected bytes mismatch (len=%d, want=%d)", len(collected), len(want))
	}
}

func TestSessionsSnapshot(t *testing.T) {
	if snap := (*Sessions)(nil).Snapshot(); snap != nil {
		t.Fatalf("nil Sessions.Snapshot() = %v, want nil", snap)
	}

	s := NewSessions()
	zero := 0
	s.all["s1"] = &session{id: "s1", status: "running"}
	s.all["s2"] = &session{id: "s2", status: "exited", exit: &zero}
	s.all["s3"] = &session{id: "s3", status: "failed", errMsg: "exit status 1"}

	snap := s.Snapshot()
	if len(snap) != 3 {
		t.Fatalf("got %d events, want 3", len(snap))
	}
	byID := make(map[string]protocol.SessionEvent, len(snap))
	for _, ev := range snap {
		byID[ev.ID] = ev
	}
	if byID["s1"].Status != "running" || byID["s1"].ExitCode != nil {
		t.Fatalf("s1 = %+v", byID["s1"])
	}
	if byID["s2"].Status != "exited" || byID["s2"].ExitCode == nil || *byID["s2"].ExitCode != 0 {
		t.Fatalf("s2 = %+v", byID["s2"])
	}
	if byID["s3"].Status != "failed" || byID["s3"].Error != "exit status 1" {
		t.Fatalf("s3 = %+v", byID["s3"])
	}
}
