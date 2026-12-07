//go:build windows

package supervisor

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type managedProcess interface {
	PID() int
	Output() io.Reader
	Stop(done <-chan struct{}, timeout time.Duration) error
	Wait() error
	Close()
}

type windowsPTYProcess struct {
	pid        int
	procHandle windows.Handle
	threadH    windows.Handle
	jobHandle  windows.Handle
	hPC        windows.Handle
	inWrite    *os.File
	outRead    *os.File
	closeOnce  sync.Once
}

func startManagedProcess(cmd *exec.Cmd) (managedProcess, error) {
	var inRead, inWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("create conpty input pipe: %w", err)
	}
	var outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		return nil, fmt.Errorf("create conpty output pipe: %w", err)
	}

	var hPC windows.Handle
	size := windows.Coord{X: 160, Y: 40}
	if err := windows.CreatePseudoConsole(size, inRead, outWrite, 0, &hPC); err != nil {
		_ = windows.CloseHandle(inRead)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		_ = windows.CloseHandle(outWrite)
		return nil, fmt.Errorf("create pseudo console: %w", err)
	}

	// Child-side pipe ends are duplicated into conhost by CreatePseudoConsole.
	_ = windows.CloseHandle(inRead)
	_ = windows.CloseHandle(outWrite)

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		windows.ClosePseudoConsole(hPC)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("init proc thread attr list: %w", err)
	}
	defer attrList.Delete()

	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE expects the HPCON value directly.
	if err := updatePseudoConsoleAttr(attrList, hPC); err != nil {
		windows.ClosePseudoConsole(hPC)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("set pseudoconsole attr: %w", err)
	}

	cmdLine := buildWindowsCmdLine(cmd)
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		windows.ClosePseudoConsole(hPC)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, err
	}

	var dirPtr *uint16
	if cmd.Dir != "" {
		dirPtr, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			windows.ClosePseudoConsole(hPC)
			_ = windows.CloseHandle(inWrite)
			_ = windows.CloseHandle(outRead)
			return nil, err
		}
	}

	envPtr, err := createWindowsEnvBlock(cmd.Env)
	if err != nil {
		windows.ClosePseudoConsole(hPC)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, err
	}

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput = windows.InvalidHandle
	si.StdOutput = windows.InvalidHandle
	si.StdErr = windows.InvalidHandle
	si.ProcThreadAttributeList = attrList.List()

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	err = windows.CreateProcess(
		nil,
		cmdLinePtr,
		nil,
		nil,
		false,
		flags,
		envPtr,
		dirPtr,
		&si.StartupInfo,
		&pi,
	)
	if err != nil {
		windows.ClosePseudoConsole(hPC)
		_ = windows.CloseHandle(inWrite)
		_ = windows.CloseHandle(outRead)
		return nil, fmt.Errorf("create process under conpty: %w", err)
	}

	jobHandle := attachJobToHandle(pi.Process)

	return &windowsPTYProcess{
		pid:        int(pi.ProcessId),
		procHandle: pi.Process,
		threadH:    pi.Thread,
		jobHandle:  jobHandle,
		hPC:        hPC,
		inWrite:    os.NewFile(uintptr(inWrite), "conpty-in"),
		outRead:    os.NewFile(uintptr(outRead), "conpty-out"),
	}, nil
}

var procUpdateProcThreadAttribute = syscall.NewLazyDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")

func updatePseudoConsoleAttr(attrList *windows.ProcThreadAttributeListContainer, hPC windows.Handle) error {
	r1, _, e1 := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		uintptr(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE),
		uintptr(hPC),
		unsafe.Sizeof(hPC),
		0,
		0,
	)
	if r1 == 0 {
		if e1 != nil && e1 != syscall.Errno(0) {
			return e1
		}
		return syscall.EINVAL
	}
	return nil
}

func (p *windowsPTYProcess) PID() int {
	return p.pid
}

func (p *windowsPTYProcess) Output() io.Reader {
	return p.outRead
}

func (p *windowsPTYProcess) Stop(done <-chan struct{}, timeout time.Duration) error {
	// Write Ctrl-C (ETX = 0x03) to the ConPTY input pipe so agy receives a real
	// console interrupt and cleans up its hub_<port>.json discovery file.
	if p.inWrite != nil {
		_, _ = p.inWrite.Write([]byte{0x03})
	}

	select {
	case <-done:
		return nil
	case <-time.After(timeout):
	}

	// Fallback: terminate the entire process tree.
	_ = exec.Command("taskkill", "/PID", strconv.Itoa(p.pid), "/T", "/F").Run()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = windows.TerminateProcess(p.procHandle, 1)
	}
	return nil
}

func (p *windowsPTYProcess) Wait() error {
	_, err := windows.WaitForSingleObject(p.procHandle, windows.INFINITE)
	var exitCode uint32
	_ = windows.GetExitCodeProcess(p.procHandle, &exitCode)

	// Close the pseudo console only after the target process has exited so all
	// buffered output is flushed and outRead receives EOF cleanly.
	p.closePTYHandles()

	if err != nil {
		return err
	}
	if exitCode != 0 {
		return fmt.Errorf("exit status %d", exitCode)
	}
	return nil
}

func (p *windowsPTYProcess) closePTYHandles() {
	p.closeOnce.Do(func() {
		if p.inWrite != nil {
			_ = p.inWrite.Close()
		}
		if p.hPC != 0 {
			windows.ClosePseudoConsole(p.hPC)
			p.hPC = 0
		}
	})
}

func (p *windowsPTYProcess) Close() {
	p.closePTYHandles()
	if p.outRead != nil {
		_ = p.outRead.Close()
	}
	if p.jobHandle != 0 {
		_ = windows.CloseHandle(p.jobHandle)
		p.jobHandle = 0
	}
	if p.threadH != 0 {
		_ = windows.CloseHandle(p.threadH)
		p.threadH = 0
	}
	if p.procHandle != 0 {
		_ = windows.CloseHandle(p.procHandle)
		p.procHandle = 0
	}
}

func attachJobToHandle(procHandle windows.Handle) windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

func buildWindowsCmdLine(cmd *exec.Cmd) string {
	args := cmd.Args
	if len(args) == 0 {
		args = []string{cmd.Path}
	}
	return windows.ComposeCommandLine(args)
}

func createWindowsEnvBlock(env []string) (*uint16, error) {
	if len(env) == 0 {
		return nil, nil
	}
	var total int
	utf16Entries := make([][]uint16, 0, len(env))
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			continue
		}
		u, err := windows.UTF16FromString(kv)
		if err != nil {
			return nil, err
		}
		utf16Entries = append(utf16Entries, u)
		total += len(u)
	}
	block := make([]uint16, 0, total+1)
	for _, u := range utf16Entries {
		block = append(block, u...)
	}
	block = append(block, 0)
	return &block[0], nil
}

func configureProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
}

func gracefulStop(cmd *exec.Cmd, done <-chan struct{}, timeout time.Duration) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return nil
	}
	_ = windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
	select {
	case <-done:
		return nil
	case <-time.After(timeout):
	}
	_ = exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
	}
	return nil
}
