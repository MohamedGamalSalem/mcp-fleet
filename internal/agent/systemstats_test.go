package agent

import "testing"

func TestSystemCPUPercent(t *testing.T) {
	sampler := new(systemSampler)
	if got := sampler.cpuPercent(cpuCounters{idle: 40, total: 100}); got != nil {
		t.Fatalf("first sample = %v, want nil", *got)
	}
	if got := sampler.cpuPercent(cpuCounters{idle: 60, total: 140}); got == nil {
		t.Fatal("busy sample = nil, want 50")
	} else if *got != 50 {
		t.Fatalf("busy sample = %v, want 50", *got)
	}
	if got := sampler.cpuPercent(cpuCounters{idle: 70, total: 180}); got == nil {
		t.Fatal("next busy sample = nil, want 75")
	} else if *got != 75 {
		t.Fatalf("next busy sample = %v, want 75", *got)
	}
}
