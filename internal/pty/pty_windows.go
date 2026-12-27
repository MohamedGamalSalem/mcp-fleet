//go:build windows

package pty

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
	"syscall"
	"unsafe"
)

const (
	extendedStartupInfoPresent = 0x00080000
	createUnicodeEnvironment   = 0x00000400
	startfUseStdHandles        = 0x00000100
	procThreadAttributePseudo  = 0x00020016
	lmemFixed                  = 0x0000
)

func startCmd(cmd *exec.Cmd, cols, rows int) (*Console, error) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	if err := windows.NewLazySystemDLL("kernel32.dll").NewProc("CreatePseudoConsole").Find(); err != nil {
		return nil, err
	}
	inRead, inWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer inRead.Close()
	outRead, outWrite, err := os.Pipe()
	if err != nil {
		inWrite.Close()
		return nil, err
	}
	defer outWrite.Close()
	defer func() {
		if err != nil {
			inWrite.Close()
			outRead.Close()
		}
	}()
	var hpc windows.Handle
	coord := func(x, y int) windows.Coord { return windows.Coord{X: int16(x), Y: int16(y)} }
	err = windows.CreatePseudoConsole(coord(cols, rows), windows.Handle(inRead.Fd()), windows.Handle(outWrite.Fd()), 0, &hpc)
	if err != nil {
		return nil, err
	}
	// Assign before the shell runs. Stopping the console must also stop any
	// foreground program waiting on it, even when that program holds the pipe.
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		windows.ClosePseudoConsole(hpc)
		return nil, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	var proc syscall.Handle
	if err == nil {
		proc, err = createWithConsole(cmd, hpc, job)
	}
	if err != nil {
		windows.CloseHandle(job)
		windows.ClosePseudoConsole(hpc)
		return nil, err
	}
	return &Console{
		r: outRead, w: inWrite,
		wait: func() error {
			if _, err := syscall.WaitForSingleObject(proc, syscall.INFINITE); err != nil {
				return err
			}
			var status uint32
			if err := syscall.GetExitCodeProcess(proc, &status); err != nil {
				return err
			}
			if status != 0 {
				return exitStatus(status)
			}
			return nil
		},
		release: func() {
			windows.CloseHandle(job)
			syscall.CloseHandle(proc)
			windows.ClosePseudoConsole(hpc)
		},
		resize: func(x, y int) error { return windows.ResizePseudoConsole(hpc, coord(x, y)) },
		kill:   func() { _ = windows.TerminateJobObject(job, 1) },
	}, nil
}

func createWithConsole(cmd *exec.Cmd, hpc, job windows.Handle) (syscall.Handle, error) {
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
	si.Cb = uint32(unsafe.Sizeof(si))
	si.attr = alloc
	// Without this, cmd.exe keeps the parent's stdout and echo never reaches the pseudoconsole.
	si.Flags = startfUseStdHandles
	si.StdInput = 0
	si.StdOutput = 0
	si.StdErr = 0
	var app *uint16
	if filepath.IsAbs(cmd.Path) {
		app, err = syscall.UTF16PtrFromString(cmd.Path)
		if err != nil {
			return 0, err
		}
	}
	var pi syscall.ProcessInformation
	err = syscall.CreateProcess(
		app,
		cmdLine,
		nil,
		nil,
		false,
		extendedStartupInfoPresent|createUnicodeEnvironment|windows.CREATE_SUSPENDED,
		envBlock(cmd.Env),
		dir,
		&si.StartupInfo,
		&pi,
	)
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(pi.Thread)
	if err = windows.AssignProcessToJobObject(job, windows.Handle(pi.Process)); err == nil {
		_, err = windows.ResumeThread(windows.Handle(pi.Thread))
	}
	if err != nil {
		_ = syscall.TerminateProcess(pi.Process, 1)
		syscall.CloseHandle(pi.Process)
		return 0, err
	}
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
