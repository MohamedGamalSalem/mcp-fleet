//go:build windows

package pty

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

const (
	extendedStartupInfoPresent = 0x00080000
	createUnicodeEnvironment   = 0x00000400
	detachedProcess            = 0x00000008
	procThreadAttributePseudo  = 0x00020016
	handleFlagInherit          = 0x00000001
	lmemFixed                  = 0x0000
)

func startCmd(cmd *exec.Cmd, cols, rows int) (*Console, error) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	inRead, inWrite, err := pipe()
	if err != nil {
		return nil, err
	}
	outRead, outWrite, err := pipe()
	if err != nil {
		syscall.CloseHandle(inRead)
		syscall.CloseHandle(inWrite)
		return nil, err
	}
	// The ends we keep must not be inherited, or the child holds them open.
	_ = syscall.SetHandleInformation(inWrite, handleFlagInherit, 0)
	_ = syscall.SetHandleInformation(outRead, handleFlagInherit, 0)

	hpc, err := createPseudoConsole(cols, rows, inRead, outWrite)
	if err != nil {
		syscall.CloseHandle(inRead)
		syscall.CloseHandle(inWrite)
		syscall.CloseHandle(outRead)
		syscall.CloseHandle(outWrite)
		return nil, err
	}
	proc, err := createWithConsole(cmd, hpc)
	if err != nil {
		closePseudoConsole(hpc)
		syscall.CloseHandle(inRead)
		syscall.CloseHandle(inWrite)
		syscall.CloseHandle(outRead)
		syscall.CloseHandle(outWrite)
		return nil, err
	}
	// ConPTY duplicated these. Close them so the process exit can surface as EOF.
	syscall.CloseHandle(inRead)
	syscall.CloseHandle(outWrite)
	in := &handleFile{h: inWrite}
	out := &handleFile{h: outRead}
	return &Console{
		r: out,
		w: in,
		wait: func() error {
			_, err := syscall.WaitForSingleObject(proc, syscall.INFINITE)
			// cmd.exe flushes the last write after the process handle is signaled.
			// Closing the pseudoconsole before that drops the command's own output.
			time.Sleep(300 * time.Millisecond)
			closePseudoConsole(hpc)
			syscall.CloseHandle(proc)
			return err
		},
		kill: func() {
			_ = syscall.TerminateProcess(proc, 1)
		},
	}, nil
}

func pipe() (r, w syscall.Handle, err error) {
	var sa syscall.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.InheritHandle = 1
	err = syscall.CreatePipe(&r, &w, &sa, 0)
	return r, w, err
}

func createPseudoConsole(cols, rows int, input, output syscall.Handle) (syscall.Handle, error) {
	proc := syscall.NewLazyDLL("kernel32.dll").NewProc("CreatePseudoConsole")
	coord := uint32(uint16(cols)) | uint32(uint16(rows))<<16
	var hpc syscall.Handle
	hr, _, err := proc.Call(uintptr(coord), uintptr(input), uintptr(output), 0, uintptr(unsafe.Pointer(&hpc)))
	if hr != 0 {
		if err == nil || err == syscall.Errno(0) {
			return 0, fmt.Errorf("CreatePseudoConsole 0x%x", hr)
		}
		return 0, err
	}
	return hpc, nil
}

func closePseudoConsole(h syscall.Handle) {
	if h == 0 {
		return
	}
	syscall.NewLazyDLL("kernel32.dll").NewProc("ClosePseudoConsole").Call(uintptr(h))
}

func createWithConsole(cmd *exec.Cmd, hpc syscall.Handle) (syscall.Handle, error) {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	initList := kernel.NewProc("InitializeProcThreadAttributeList")
	update := kernel.NewProc("UpdateProcThreadAttribute")
	del := kernel.NewProc("DeleteProcThreadAttributeList")
	localAlloc := kernel.NewProc("LocalAlloc")
	localFree := kernel.NewProc("LocalFree")

	var size uintptr
	initList.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return 0, fmt.Errorf("InitializeProcThreadAttributeList returned no size")
	}
	alloc, _, err := localAlloc.Call(lmemFixed, size)
	if alloc == 0 {
		return 0, fmt.Errorf("LocalAlloc: %v", err)
	}
	defer localFree.Call(alloc)
	r, _, err := initList.Call(alloc, 1, 0, uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return 0, fmt.Errorf("InitializeProcThreadAttributeList: %v", err)
	}
	defer del.Call(alloc)
	// lpValue is the HPCON itself. The API copies sizeof(HPCON) bytes from that address.
	r, _, err = update.Call(alloc, 0, procThreadAttributePseudo, uintptr(hpc), unsafe.Sizeof(hpc), 0, 0)
	if r == 0 {
		return 0, fmt.Errorf("UpdateProcThreadAttribute: %v", err)
	}

	line := joinCommand(cmd.Args)
	if line == "" {
		line = cmd.Path
	}
	cmdLine, err := syscall.UTF16PtrFromString(line)
	if err != nil {
		return 0, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		dir, err = syscall.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return 0, err
		}
	}
	si := startupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(syscall.StartupInfo{}) + unsafe.Sizeof(uintptr(0)))
	si.attr = alloc
	var pi syscall.ProcessInformation
	err = syscall.CreateProcess(
		nil,
		cmdLine,
		nil,
		nil,
		false,
		extendedStartupInfoPresent|createUnicodeEnvironment|detachedProcess,
		envBlock(cmd.Env),
		dir,
		&si.StartupInfo,
		&pi,
	)
	if err != nil {
		return 0, err
	}
	syscall.CloseHandle(pi.Thread)
	return pi.Process, nil
}

type startupInfoEx struct {
	syscall.StartupInfo
	attr uintptr
}

func joinCommand(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		if a == "" || containsSpace(a) {
			out += `"` + a + `"`
		} else {
			out += a
		}
	}
	return out
}

func envBlock(env []string) *uint16 {
	if len(env) == 0 {
		return nil
	}
	var b []uint16
	for _, e := range env {
		u, err := syscall.UTF16FromString(e)
		if err != nil {
			continue
		}
		b = append(b, u...)
	}
	b = append(b, 0)
	return &b[0]
}

func containsSpace(s string) bool {
	for _, r := range s {
		if r == ' ' || r == '\t' {
			return true
		}
	}
	return false
}

type handleFile struct{ h syscall.Handle }

func (f *handleFile) Read(p []byte) (int, error) {
	if f == nil || f.h == 0 {
		return 0, syscall.EINVAL
	}
	var n uint32
	err := syscall.ReadFile(f.h, p, &n, nil)
	if err != nil && n == 0 {
		return 0, err
	}
	return int(n), nil
}

func (f *handleFile) Write(p []byte) (int, error) {
	if f == nil || f.h == 0 {
		return 0, syscall.EINVAL
	}
	var n uint32
	err := syscall.WriteFile(f.h, p, &n, nil)
	return int(n), err
}

func (f *handleFile) Close() error {
	if f == nil || f.h == 0 {
		return nil
	}
	f.cancel()
	h := f.h
	f.h = 0
	return syscall.CloseHandle(h)
}

func (f *handleFile) cancel() {
	if f == nil || f.h == 0 {
		return
	}
	syscall.NewLazyDLL("kernel32.dll").NewProc("CancelIoEx").Call(uintptr(f.h), 0)
}
