//go:build windows

package agent

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/protocol"
)

var (
	systemKernel32             = windows.NewLazySystemDLL("kernel32.dll")
	systemGlobalMemoryStatusEx = systemKernel32.NewProc("GlobalMemoryStatusEx")
	systemGetSystemTimes       = systemKernel32.NewProc("GetSystemTimes")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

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
		s.setStatic(windowsCPUModel(), windowsOSVersion())
	}
	stats := s.baseStats()

	if current, ok := windowsCPUCounter(); ok {
		stats.CPUPercent = s.cpuPercent(current)
	}
	if total, available, ok := windowsMemory(); ok {
		stats.MemoryTotal, stats.MemoryAvailable = total, available
	}
	stats.UptimeSeconds = uint64(windows.DurationSinceBoot() / time.Second)
	stats.Disks = windowsFixedDisks(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return &stats
}

func windowsRegistryString(path, name string) string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	if err != nil {
		return ""
	}
	return value
}

func windowsCPUModel() string {
	return windowsRegistryString(
		`HARDWARE\DESCRIPTION\System\CentralProcessor\0`,
		"ProcessorNameString",
	)
}

func windowsOSVersion() string {
	const path = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	const workstation = 1 // VER_NT_WORKSTATION
	product := windowsRegistryString(path, "ProductName")
	v := windows.RtlGetVersion()
	edition, legacyName := strings.CutPrefix(product, "Windows 10 ")
	if legacyName && v.ProductType == workstation && v.MajorVersion == 10 && v.BuildNumber >= 22000 {
		product = "Windows 11 " + edition
	}
	display := windowsRegistryString(path, "DisplayVersion")
	build := windowsRegistryString(path, "CurrentBuildNumber")

	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err == nil {
		if update, _, valueErr := key.GetIntegerValue("UBR"); valueErr == nil && build != "" {
			build += "." + strconv.FormatUint(update, 10)
		}
		key.Close()
	}
	parts := make([]string, 0, 3)
	if product != "" {
		parts = append(parts, product)
	}
	if display != "" {
		parts = append(parts, display)
	}
	if build != "" {
		parts = append(parts, "build "+build)
	}
	return strings.Join(parts, " ")
}

func windowsMemory() (total, available uint64, ok bool) {
	var status memoryStatusEx
	status.Length = uint32(unsafe.Sizeof(status))
	result, _, _ := systemGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&status)))
	if result == 0 || status.TotalPhys == 0 {
		return 0, 0, false
	}
	if status.AvailPhys > status.TotalPhys {
		status.AvailPhys = status.TotalPhys
	}
	return status.TotalPhys, status.AvailPhys, true
}

func windowsCPUCounter() (cpuCounters, bool) {
	var idle, kernel, user windows.Filetime
	result, _, _ := systemGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idle)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if result == 0 {
		return cpuCounters{}, false
	}
	idleTicks := uint64(idle.HighDateTime)<<32 | uint64(idle.LowDateTime)
	kernelTicks := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)
	userTicks := uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
	return cpuCounters{idle: idleTicks, total: kernelTicks + userTicks}, true
}

func windowsFixedDisks(ctx context.Context) []protocol.DiskStats {
	drives, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var disks []protocol.DiskStats
	for letter := 'A'; letter <= 'Z'; letter++ {
		if ctx.Err() != nil {
			return nil
		}
		if drives&(1<<(letter-'A')) == 0 {
			continue
		}
		name := string(letter) + ":"
		root, err := windows.UTF16PtrFromString(name + `\`)
		if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
			continue
		}
		var free, total uint64
		if err := windows.GetDiskFreeSpaceEx(root, &free, &total, nil); err != nil || total == 0 {
			continue
		}
		disks = append(disks, protocol.DiskStats{Name: name, Total: total, Free: min(free, total)})
	}
	return disks
}
