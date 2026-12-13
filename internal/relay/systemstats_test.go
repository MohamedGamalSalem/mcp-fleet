package relay

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	fleetauth "github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
)

type systemStatsTestCaller struct {
	closed bool
}

func (c *systemStatsTestCaller) Request(context.Context, string, any) (protocol.Message, error) {
	return protocol.Message{}, nil
}

func (c *systemStatsTestCaller) Close() {
	c.closed = true
}

func newSystemStatsTestServer(t *testing.T) (*Server, store.Machine, *systemStatsTestCaller, []byte) {
	t.Helper()
	const machineName = "stats-node"
	st, err := store.Open(filepath.Join(t.TempDir(), "fleet.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	credential, err := enrollSystemStatsTestMachine(st, machineName)
	if err != nil {
		t.Fatal(err)
	}
	machine, err := st.GetMachine(machineName)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(st, nil)
	caller := &systemStatsTestCaller{}
	if !srv.Hub.Add(machineName, caller) {
		t.Fatal("failed to register test caller")
	}
	return srv, machine, caller, fleetauth.HashSecret(credential)
}

func enrollSystemStatsTestMachine(st *store.Store, name string) (credential string, err error) {
	code, err := st.CreateEnrollment(name, time.Hour)
	if err != nil {
		return "", err
	}
	_, credential, err = st.Enroll(code, name, "stats-host", "linux", "amd64")
	return credential, err
}

func systemStatsListRows(t *testing.T, srv *Server, machines []string, capabilities string) []map[string]json.RawMessage {
	t.Helper()
	req := &mcp.CallToolRequest{}
	req.Extra = &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{
		"machines":     machines,
		"capabilities": capabilities,
	}}}
	res, _, err := srv.toolListMachines(context.Background(), req, struct{}{})
	if err != nil {
		t.Fatal(err)
	}
	if res == nil || len(res.Content) != 1 {
		t.Fatalf("content = %#v, want one text result", res)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content type = %T, want *mcp.TextContent", res.Content[0])
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text.Text), &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestHubSystemStatsOwnershipSnapshotAndDisconnect(t *testing.T) {
	hub := NewHub()
	owner := &systemStatsTestCaller{}
	other := &systemStatsTestCaller{}
	if !hub.Add("stats-node", owner) {
		t.Fatal("failed to add owner")
	}
	percent := 12.5
	stats := &protocol.SystemStats{
		CPUModel:   "Example CPU",
		CPUPercent: &percent,
		Disks:      []protocol.DiskStats{{Name: "/", Total: 100, Free: 25}},
	}
	if !hub.cacheSystemStats("mch_test", owner, make([]byte, 32), stats) {
		t.Fatal("failed to cache owner sample")
	}
	got, received := hub.SystemStats("mch_test")
	if got == nil || received.IsZero() {
		t.Fatalf("snapshot = (%#v, %v), want populated sample", got, received)
	}
	got.CPUModel = "mutated"
	*got.CPUPercent = 99
	got.Disks[0].Free = 0
	again, _ := hub.SystemStats("mch_test")
	if again.CPUModel != "Example CPU" || again.CPUPercent == nil || *again.CPUPercent != 12.5 || again.Disks[0].Free != 25 {
		t.Fatalf("cached sample was mutated through snapshot: %#v", again)
	}
	if hub.cacheSystemStats("mch_test", other, make([]byte, 32), &protocol.SystemStats{CPUModel: "wrong"}) {
		t.Fatal("unregistered caller replaced the owner sample")
	}
	hub.Remove("stats-node", owner)
	if got, received := hub.SystemStats("mch_test"); got != nil || !received.IsZero() {
		t.Fatalf("sample survived disconnect: (%#v, %v)", got, received)
	}
}

func TestHubSystemStatsReadGate(t *testing.T) {
	hub := NewHub()
	caller := &systemStatsTestCaller{}
	if !hub.Add("stats-node", caller) {
		t.Fatal("failed to add caller")
	}
	if !hub.cacheSystemStats("mch_test", caller, make([]byte, 32), &protocol.SystemStats{CPUModel: "Example CPU"}) {
		t.Fatal("failed to cache sample")
	}
	hub.valid = func(string, []byte) bool { return false }
	if got, received := hub.SystemStats("mch_test"); got != nil || !received.IsZero() {
		t.Fatalf("blocked sample returned: (%#v, %v)", got, received)
	}
}

func TestValidateSystemStats(t *testing.T) {
	zero := 0.0
	got := validateSystemStats(&protocol.SystemStats{
		CPUModel:        "  Example CPU  ",
		LogicalCPUs:     8,
		OSVersion:       "Example OS",
		CPUPercent:      &zero,
		MemoryTotal:     100,
		MemoryAvailable: 40,
		UptimeSeconds:   90,
		Disks: []protocol.DiskStats{
			{Name: "/", Total: 100, Free: 20},
			{Name: "c:", Total: 200, Free: 50},
			{Name: "/tmp", Total: 100, Free: 1},
			{Name: "/", Total: 50, Free: 1},
			{Name: "D:", Total: 0, Free: 0},
			{Name: "E:", Total: 100, Free: 101},
		},
	})
	if got == nil {
		t.Fatal("valid sample was dropped")
	}
	if got.CPUModel != "Example CPU" || got.LogicalCPUs != 8 || got.OSVersion != "Example OS" ||
		got.CPUPercent == nil || *got.CPUPercent != 0 || got.MemoryAvailable != 40 ||
		got.UptimeSeconds != 90 {
		t.Fatalf("validated sample = %#v", got)
	}
	if len(got.Disks) != 2 || got.Disks[0].Name != "/" || got.Disks[1].Name != "C:" {
		t.Fatalf("validated disks = %#v, want root and C:", got.Disks)
	}

	invalidAvailable := validateSystemStats(&protocol.SystemStats{
		CPUModel:        "cpu",
		MemoryTotal:     10,
		MemoryAvailable: 11,
	})
	if invalidAvailable == nil || invalidAvailable.MemoryAvailable != 0 {
		t.Fatalf("invalid available memory = %#v, want omitted value", invalidAvailable)
	}
	for _, percent := range []float64{-1, 101, math.NaN(), math.Inf(1)} {
		value := percent
		if got := validateSystemStats(&protocol.SystemStats{CPUPercent: &value}); got != nil {
			t.Fatalf("invalid CPU percent %v survived: %#v", percent, got)
		}
	}
	if got := validateSystemStats(&protocol.SystemStats{
		CPUModel:    strings.Repeat("x", maxSystemStatsText+1),
		LogicalCPUs: 1,
	}); got == nil || got.CPUModel != "" {
		t.Fatalf("oversized text = %#v, want other fields retained and text omitted", got)
	}
	if got := validateSystemStats(&protocol.SystemStats{
		CPUModel:    "bad\nmodel",
		LogicalCPUs: 1,
	}); got == nil || got.CPUModel != "" {
		t.Fatalf("control text = %#v, want text omitted", got)
	}

	disks := make([]protocol.DiskStats, maxSystemStatsDisks+1)
	for i := range disks {
		disks[i] = protocol.DiskStats{Name: "/", Total: 1, Free: 0}
	}
	if got := validateSystemStats(&protocol.SystemStats{Disks: disks}); got != nil {
		t.Fatalf("oversized disk list survived: %#v", got)
	}
	if got := validateSystemStats(&protocol.SystemStats{}); got != nil {
		t.Fatalf("empty sample = %#v, want nil", got)
	}
}

func TestListMachinesSystemStatsScopeAndFreshness(t *testing.T) {
	srv, machine, caller, credHash := newSystemStatsTestServer(t)
	percent := 12.5
	stats := &protocol.SystemStats{
		CPUModel:        "Example CPU",
		LogicalCPUs:     4,
		OSVersion:       "Example OS",
		CPUPercent:      &percent,
		MemoryTotal:     100,
		MemoryAvailable: 40,
		UptimeSeconds:   60,
		Disks:           []protocol.DiskStats{{Name: "/", Total: 200, Free: 50}},
	}
	if !srv.Hub.cacheSystemStats(machine.ID, caller, credHash, stats) {
		t.Fatal("failed to cache sample")
	}

	rows := systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`)
	if len(rows) != 1 || len(rows[0]["system"]) == 0 || len(rows[0]["system_updated_at"]) == 0 {
		t.Fatalf("read-capable row = %#v, want system and timestamp", rows)
	}
	var system protocol.SystemStats
	if err := json.Unmarshal(rows[0]["system"], &system); err != nil {
		t.Fatal(err)
	}
	if system.CPUModel != "Example CPU" || system.CPUPercent == nil || *system.CPUPercent != percent {
		t.Fatalf("system payload = %#v", system)
	}
	var updated time.Time
	if err := json.Unmarshal(rows[0]["system_updated_at"], &updated); err != nil {
		t.Fatal(err)
	}
	if updated.IsZero() || time.Since(updated) > systemStatsFreshFor {
		t.Fatalf("system timestamp = %v, want fresh", updated)
	}

	rows = systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["shell"]}`)
	if len(rows) != 1 || len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
		t.Fatalf("read-denied row = %#v, want machine without telemetry", rows)
	}

	rows = systemStatsListRows(t, srv, []string{"other-machine"}, `{"other-machine":["read"]}`)
	if len(rows) != 1 || string(rows[0]["name"]) != `"other-machine"` ||
		len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
		t.Fatalf("machine-denied rows = %#v, want offline other-machine without telemetry", rows)
	}

	srv.Hub.mu.Lock()
	sample := srv.Hub.systems[machine.ID]
	sample.received = time.Now().Add(-systemStatsFreshFor - time.Second)
	srv.Hub.systems[machine.ID] = sample
	srv.Hub.mu.Unlock()
	rows = systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`)
	if len(rows) != 1 || len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
		t.Fatalf("stale row = %#v, want telemetry omitted", rows)
	}

	if !srv.Hub.cacheSystemStats(machine.ID, caller, credHash, stats) {
		t.Fatal("failed to refresh sample")
	}
	if err := srv.Store.SetMachinePaused(machine.Name, true); err != nil {
		t.Fatal(err)
	}
	rows = systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`)
	if len(rows) != 1 || string(rows[0]["paused"]) != "true" ||
		len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
		t.Fatalf("paused row = %#v, want telemetry omitted", rows)
	}

	if err := srv.Store.SetMachinePaused(machine.Name, false); err != nil {
		t.Fatal(err)
	}
	if !srv.Hub.cacheSystemStats(machine.ID, caller, credHash, stats) {
		t.Fatal("failed to refresh unpaused sample")
	}
	srv.Hub.Remove(machine.Name, caller)
	rows = systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`)
	if len(rows) != 1 || string(rows[0]["online"]) != "false" ||
		len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
		t.Fatalf("offline row = %#v, want telemetry omitted", rows)
	}
}

func TestListMachinesSystemStatsCredentialRebinding(t *testing.T) {
	srv, machine, caller, oldCredHash := newSystemStatsTestServer(t)
	stats := func(model string) *protocol.SystemStats {
		return &protocol.SystemStats{CPUModel: model, LogicalCPUs: 4}
	}
	assertRows := func(wantModel string) {
		t.Helper()
		rows := systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`)
		if wantModel == "" {
			if len(rows) != 1 || len(rows[0]["system"]) != 0 || len(rows[0]["system_updated_at"]) != 0 {
				t.Fatalf("credential-denied row = %#v, want telemetry omitted", rows)
			}
			return
		}
		if len(rows) != 1 || len(rows[0]["system"]) == 0 || len(rows[0]["system_updated_at"]) == 0 {
			t.Fatalf("current credential row = %#v, want telemetry", rows)
		}
		var got protocol.SystemStats
		if err := json.Unmarshal(rows[0]["system"], &got); err != nil {
			t.Fatal(err)
		}
		if got.CPUModel != wantModel {
			t.Fatalf("CPUModel = %q, want %q", got.CPUModel, wantModel)
		}
	}

	if !srv.Hub.cacheSystemStats(machine.ID, caller, oldCredHash, stats("old")) {
		t.Fatal("failed to cache sample")
	}
	assertRows("old")
	if err := srv.Store.RevokeMachine(machine.Name); err != nil {
		t.Fatal(err)
	}
	if rows := systemStatsListRows(t, srv, []string{machine.Name}, `{"stats-node":["read"]}`); len(rows) != 0 {
		t.Fatalf("revoked machine still listed: %#v", rows)
	}

	credential, err := enrollSystemStatsTestMachine(srv.Store, machine.Name)
	if err != nil {
		t.Fatal(err)
	}
	assertRows("")
	if err := srv.Store.SetMachinePaused(machine.Name, true); err != nil {
		t.Fatal(err)
	}
	assertRows("")
	if err := srv.Store.SetMachinePaused(machine.Name, false); err != nil {
		t.Fatal(err)
	}
	assertRows("")

	if !srv.Hub.cacheSystemStats(machine.ID, caller, fleetauth.HashSecret(credential), stats("new")) {
		t.Fatal("failed to cache sample with re-enrollment credential")
	}
	assertRows("new")
}
