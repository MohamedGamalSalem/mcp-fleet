//go:build linux

package agent

import (
	"context"
	"io"
	"os"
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
		s.setStatic(linuxCPUModel(), linuxOSVersion())
	}
	if s.cpuModel == "" {
		cmd := exec.CommandContext(ctx, "/usr/bin/lscpu")
		cmd.Env = []string{"LC_ALL=C"}
		cmd.WaitDelay = time.Second
		if out, err := cmd.Output(); err == nil && ctx.Err() == nil {
			for line := range strings.Lines(string(out)) {
				if model, ok := strings.CutPrefix(strings.TrimSpace(line), "Model name:"); ok {
					s.setStatic(model, "")
					break
				}
			}
		}
	}
	stats := s.baseStats()

	if current, ok := linuxCPUCounter(); ok {
		stats.CPUPercent = s.cpuPercent(current)
	}
	if total, available, ok := linuxMemory(); ok {
		stats.MemoryTotal, stats.MemoryAvailable = total, available
	}
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err == nil && info.Uptime > 0 {
		stats.UptimeSeconds = uint64(info.Uptime)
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

func linuxCPUModel() string {
	data, err := readSystemFile("/proc/cpuinfo", 128<<10)
	if err != nil {
		return ""
	}
	var hardware, processor string
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "model name", "cpu model":
			if value != "" {
				return value
			}
		case "hardware":
			hardware = value
		case "processor":
			if processor == "" && value != "" && (value[0] < '0' || value[0] > '9') {
				processor = value
			}
		}
	}
	if hardware != "" {
		return hardware
	}
	return processor
}

func linuxOSVersion() string {
	var data []byte
	for _, name := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if body, err := readSystemFile(name, 16<<10); err == nil {
			data = body
			break
		}
	}
	values := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = linuxQuotedValue(value)
		}
	}
	if pretty := values["PRETTY_NAME"]; pretty != "" {
		return pretty
	}
	return strings.TrimSpace(values["NAME"] + " " + values["VERSION_ID"])
}

func linuxQuotedValue(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '"' {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}
	if len(value) >= 2 && value[0] == '\'' && value[len(value)-1] == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

func linuxMemory() (total, available uint64, ok bool) {
	data, err := readSystemFile("/proc/meminfo", 64<<10)
	if err != nil {
		return 0, 0, false
	}
	values := make(map[string]uint64)
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) == 0 || (len(fields) > 1 && fields[1] != "kB") {
			continue
		}
		n, err := strconv.ParseUint(fields[0], 10, 64)
		if err == nil {
			values[key] = n
		}
	}
	totalKB, totalOK := values["MemTotal"]
	availableKB, availableOK := values["MemAvailable"]
	if !totalOK || !availableOK || totalKB == 0 {
		return 0, 0, false
	}
	total, available = totalKB*1024, availableKB*1024
	if available > total {
		available = total
	}
	return total, available, true
}

func linuxCPUCounter() (cpuCounters, bool) {
	data, err := readSystemFile("/proc/stat", 64<<10)
	if err != nil {
		return cpuCounters{}, false
	}
	line, _, _ := strings.Cut(string(data), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuCounters{}, false
	}
	var counters cpuCounters
	for index, value := range fields[1:] {
		if index >= 8 {
			break
		}
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			continue
		}
		counters.total += n
		if index == 3 || index == 4 {
			counters.idle += n
		}
	}
	return counters, counters.total > 0
}

func readSystemFile(name string, limit int64) ([]byte, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, limit))
}
