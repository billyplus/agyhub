//go:build windows

package main

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

const attachParentProcess = ^uintptr(0)

var (
	kernel32DLL      = windows.NewLazySystemDLL("kernel32.dll")
	procGetConsole   = kernel32DLL.NewProc("GetConsoleWindow")
	procAttachCon    = kernel32DLL.NewProc("AttachConsole")
	procAllocConsole = kernel32DLL.NewProc("AllocConsole")
)

func hasConsoleWindow() bool {
	hwnd, _, _ := procGetConsole.Call()
	return hwnd != 0
}

func bindConsoleIO() {
	if out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
		h := windows.Handle(out.Fd())
		_ = windows.SetStdHandle(windows.STD_OUTPUT_HANDLE, h)
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, h)
		os.Stdout = out
		os.Stderr = out
		log.SetOutput(out)
	}
	if in, err := os.OpenFile("CONIN$", os.O_RDONLY, 0); err == nil {
		_ = windows.SetStdHandle(windows.STD_INPUT_HANDLE, windows.Handle(in.Fd()))
		os.Stdin = in
	}
}

// attachParentConsole attaches to the parent process console if one exists
// (e.g., when launched from cmd.exe or PowerShell), without creating a window.
func attachParentConsole() {
	if hasConsoleWindow() {
		return
	}
	if r, _, _ := procAttachCon.Call(attachParentProcess); r != 0 {
		bindConsoleIO()
	}
}

// ensureConsole attaches to the parent console or allocates a new console
// window so debug logs are visible when running with --console.
func ensureConsole() {
	if !hasConsoleWindow() {
		if r, _, _ := procAttachCon.Call(attachParentProcess); r == 0 {
			if r2, _, _ := procAllocConsole.Call(); r2 == 0 {
				return
			}
		}
	}
	bindConsoleIO()
}
