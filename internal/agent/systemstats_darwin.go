//go:build darwin

package agent

import (
	"context"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

func newSystemSampler() func(context.Context) *protocol.SystemStats {
	sampler := new(systemSampler)
	return sampler.sample
}

func (s *systemSampler) sample(parent context.Context) *protocol.SystemStats {
	ctx, cancel := systemStatsContext(parent)
	defer cancel()
	if ctx.Err() != nil {
		return nil
	}

	if s.cpuModel == "" || s.osVersion == "" {
		cpuModel, _ := unix.Sysctl("machdep.cpu.brand_string")
		osVersion, err := unix.Sysctl("kern.osproductversion")
		if err != nil {
			osVersion, _ = unix.Sysctl("kern.osrelease")
		}
		s.setStatic(cpuModel, osVersion)
	}
	stats := s.baseStats()

	stats.CPUPercent = s.darwinCPU(ctx, darwinCPU)
	if total, available, ok := darwinMemory(); ok {
		stats.MemoryTotal, stats.MemoryAvailable = total, available
	}
	if boot, err := unix.SysctlTimeval("kern.boottime"); err == nil && boot.Sec > 0 {
		if now := time.Now().Unix(); now > boot.Sec {
			stats.UptimeSeconds = uint64(now - boot.Sec)
		}
	}
	var disk unix.Statfs_t
	if err := unix.Statfs("/", &disk); err == nil && disk.Bsize > 0 {
		total := disk.Blocks * uint64(disk.Bsize)
		free := disk.Bavail * uint64(disk.Bsize)
		if free > total {
			free = total
		}
		stats.Disks = []protocol.DiskStats{{Name: "/", Total: total, Free: free}}
	}
	if ctx.Err() != nil {
		return nil
	}
	return &stats
}

func darwinUint(name string) (uint64, bool) {
	if value, err := unix.SysctlUint64(name); err == nil {
		return value, true
	}
	value, err := unix.SysctlUint32(name)
	return uint64(value), err == nil
}

func darwinMemory() (total, available uint64, ok bool) {
	total, ok = darwinUint("hw.memsize")
	pageSize, sizeOK := darwinUint("hw.pagesize")
	if !ok || !sizeOK || pageSize == 0 {
		return 0, 0, false
	}
	free, freeOK := darwinUint("vm.page_free_count")
	external, externalOK := darwinUint("vm.page_pageable_external_count")
	if !freeOK || !externalOK {
		return 0, 0, false
	}
	// Approximate available memory with free and pageable external pages.
	maxPages := total / pageSize
	if free > maxPages || external > maxPages-free {
		return total, total, true
	}
	return total, (free + external) * pageSize, true
}

func darwinCPU(ctx context.Context) *float64 {
	cmd := exec.CommandContext(ctx, "/usr/sbin/iostat", "-n", "0", "-c", "2", "-w", "1")
	cmd.Env = []string{"LC_ALL=C"}
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseDarwinCPU(out)
}

func parseDarwinCPU(out []byte) *float64 {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 4 {
		return nil
	}
	if strings.Join(strings.Fields(lines[1]), " ") != "us sy id 1m 5m 15m" {
		return nil
	}
	var idle float64
	for _, line := range lines[2:] {
		fields := strings.Fields(line)
		if len(fields) != 6 {
			return nil
		}
		for column, field := range fields {
			value, err := strconv.ParseFloat(field, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || (column < 3 && value > 100) {
				return nil
			}
			if column == 2 {
				idle = value
			}
		}
	}
	percent := 100 - idle
	return &percent
}
