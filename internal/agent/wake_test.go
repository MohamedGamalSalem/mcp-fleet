package agent

import (
	"context"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/sandbox"
)

type fakeWaker struct {
	mu     sync.Mutex
	holds  int
	starts int
}

func (f *fakeWaker) start() (func(), error) {
	f.mu.Lock()
	f.starts++
	f.holds++
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.holds--
		f.mu.Unlock()
	}, nil
}

func (f *fakeWaker) snapshot() (holds, starts int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.holds, f.starts
}

func TestKeepAwakeSpansOverlappingJobs(t *testing.T) {
	root := t.TempDir()
	jobs := NewJobs()
	fake := &fakeWaker{}
	jobs.awake.w = fake
	var notes []string
	jobs.awake.note = func(msg string) { notes = append(notes, msg) }

	long := "sleep 30"
	if runtime.GOOS == "windows" {
		long = "ping -n 30 127.0.0.1"
	}
	if err := jobs.Start(protocol.JobStart{ID: "a", Command: long}, root, os.Environ(), nil); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Start(protocol.JobStart{ID: "b", Command: long}, root, os.Environ(), nil); err != nil {
		t.Fatal(err)
	}
	holds, starts := fake.snapshot()
	if holds != 1 || starts != 1 {
		t.Fatalf("holds=%d starts=%d, want one lock for two jobs", holds, starts)
	}
	if err := jobs.Cancel("a"); err != nil {
		t.Fatal(err)
	}
	waitJob(t, jobs, "a")
	holds, starts = fake.snapshot()
	if holds != 1 || starts != 1 {
		t.Fatalf("after one cancel holds=%d starts=%d", holds, starts)
	}
	if err := jobs.Cancel("b"); err != nil {
		t.Fatal(err)
	}
	waitJob(t, jobs, "b")
	holds, _ = fake.snapshot()
	if holds != 0 {
		t.Fatalf("holds=%d after both jobs finished", holds)
	}
	if len(notes) != 2 || notes[0] != "keep-awake on" || notes[1] != "keep-awake off" {
		t.Fatalf("notes %v", notes)
	}
}

func TestRunCommandHoldsAndReleases(t *testing.T) {
	root := t.TempDir()
	fake := &fakeWaker{}
	e := &Executor{
		Policy: sandbox.Policy{Roots: []string{root}},
		Jobs:   NewJobs(),
		Awake:  &awake{w: fake},
	}
	out, err := e.runCommand(context.Background(), "echo awake-marker", root, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(out, "awake-marker") {
		t.Fatalf("output %q", out)
	}
	holds, starts := fake.snapshot()
	if holds != 0 || starts != 1 {
		t.Fatalf("holds=%d starts=%d", holds, starts)
	}
}

func TestKeepAwakeDisabledSkipsTheLock(t *testing.T) {
	off := false
	if (Config{KeepAwake: &off}).KeepAwakeEnabled() {
		t.Fatal("explicit false should disable")
	}
	if !(Config{}).KeepAwakeEnabled() {
		t.Fatal("omitted field should stay on")
	}
	root := t.TempDir()
	jobs := NewJobs()
	if err := jobs.Start(protocol.JobStart{ID: "c", Command: "echo hi"}, root, os.Environ(), nil); err != nil {
		t.Fatal(err)
	}
	waitJob(t, jobs, "c")
}

func waitJob(t *testing.T, jobs *Jobs, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		view, err := jobs.Status(id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Status != "running" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s still running", id)
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
