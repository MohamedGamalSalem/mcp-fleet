//go:build windows

package pty

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	extendedStartupInfoPresent = 0x00080000
	createUnicodeEnvironment   = 0x00000400
	procThreadAttributePseudo  = 0x00020016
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
	hpc, err := createPseudoConsole(cols, rows, inRead, outWrite)
	syscall.CloseHandle(inRead)
	syscall.CloseHandle(outWrite)
	if err != nil {
		syscall.CloseHandle(inWrite)
		syscall.CloseHandle(outRead)
		return nil, err
	}
	proc, err := createWithConsole(cmd, hpc)
	if err != nil {
		closePseudoConsole(hpc)
		syscall.CloseHandle(inWrite)
		syscall.CloseHandle(outRead)
		return nil, err
	}
	return &Console{
		r: osFile(outRead),
		w: osFile(inWrite),
		wait: func() error {
			_, err := syscall.WaitForSingleObject(proc, syscall.INFINITE)
			closePseudoConsole(hpc)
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
	kernel := syscall.NewLazyDLL("kernel32.dll")
	proc := kernel.NewProc("CreatePseudoConsole")
	coord := uintptr(uint32(cols) | uint32(rows)<<16)
	var hpc syscall.Handle
	r, _, err := proc.Call(coord, uintptr(input), uintptr(output), 0, uintptr(unsafe.Pointer(&hpc)))
	if r != 0 {
		if err == nil || err == syscall.Errno(0) {
			err = fmt.Errorf("CreatePseudoConsole 0x%x", r)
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
	init := kernel.NewProc("InitializeProcThreadAttributeList")
	update := kernel.NewProc("UpdateProcThreadAttribute")
	del := kernel.NewProc("DeleteProcThreadAttributeList")
	create := kernel.NewProc("CreateProcessW")

	var size uintptr
	_, _, _ = init.Call(0, 1, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 {
		return 0, fmt.Errorf("InitializeProcThreadAttributeList returned no size")
	}
	list := make([]byte, size)
	r, _, err := init.Call(uintptr(unsafe.Pointer(&list[0])), 1, 0, uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return 0, fmt.Errorf("InitializeProcThreadAttributeList: %v", err)
	}
	defer del.Call(uintptr(unsafe.Pointer(&list[0])))
	r, _, err = update.Call(
		uintptr(unsafe.Pointer(&list[0])),
		0,
		procThreadAttributePseudo,
		uintptr(unsafe.Pointer(&hpc)),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if r == 0 {
		return 0, fmt.Errorf("UpdateProcThreadAttribute: %v", err)
	}

	line := cmd.Path
	if len(cmd.Args) > 0 {
		line = joinCommand(cmd.Args)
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
	si.cb = uint32(unsafe.Sizeof(si))
	si.lpAttributeList = uintptr(unsafe.Pointer(&list[0]))
	var pi syscall.ProcessInformation
	r, _, err = create.Call(
		0,
		uintptr(unsafe.Pointer(cmdLine)),
		0,
		0,
		1,
		uintptr(extendedStartupInfoPresent|createUnicodeEnvironment),
		uintptr(unsafe.Pointer(envBlock(cmd.Env))),
		uintptr(unsafe.Pointer(dir)),
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&pi)),
	)
	if r == 0 {
		return 0, fmt.Errorf("CreateProcessW: %v", err)
	}
	syscall.CloseHandle(pi.Thread)
	return pi.Process, nil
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

type startupInfoEx struct {
	cb              uint32
	_               uint32
	lpReserved      uintptr
	lpDesktop       uintptr
	lpTitle         uintptr
	dwX             uint32
	dwY             uint32
	dwXSize         uint32
	dwYSize         uint32
	dwXCountChars   uint32
	dwYCountChars   uint32
	dwFillAttribute uint32
	dwFlags         uint32
	wShowWindow     uint16
	cbReserved2     uint16
	lpReserved2     uintptr
	hStdInput       syscall.Handle
	hStdOutput      syscall.Handle
	hStdError       syscall.Handle
	lpAttributeList uintptr
}

func osFile(h syscall.Handle) *handleFile { return &handleFile{h: h} }

type handleFile struct{ h syscall.Handle }

func (f *handleFile) Read(p []byte) (int, error) {
	var n uint32
	err := syscall.ReadFile(f.h, p, &n, nil)
	return int(n), err
}

func (f *handleFile) Write(p []byte) (int, error) {
	var n uint32
	err := syscall.WriteFile(f.h, p, &n, nil)
	return int(n), err
}

func (f *handleFile) Close() error { return syscall.CloseHandle(f.h) }
