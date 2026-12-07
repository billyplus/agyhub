//go:build !windows

package supervisor

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
)

type managedProcess interface {
	PID() int
	Output() io.Reader
	Stop(done <-chan struct{}, timeout time.Duration) error
	Wait() error
	Close()
}

type unixPTYProcess struct {
	cmd  *exec.Cmd
	ptmx *os.File
}

func startManagedProcess(cmd *exec.Cmd) (managedProcess, error) {
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 160, Rows: 40})
	if err != nil {
		return nil, err
	}
	return &unixPTYProcess{cmd: cmd, ptmx: ptmx}, nil
}

func (p *unixPTYProcess) PID() int {
	if p.cmd != nil && p.cmd.Process != nil {
		return p.cmd.Process.Pid
	}
	return 0
}

func (p *unixPTYProcess) Output() io.Reader {
	return &ptyReader{f: p.ptmx}
}

func (p *unixPTYProcess) Stop(done <-chan struct{}, timeout time.Duration) error {
	if p.ptmx != nil {
		_, _ = p.ptmx.Write([]byte{0x03})
	}
	return gracefulStop(p.cmd, done, timeout)
}

func (p *unixPTYProcess) Wait() error {
	err := p.cmd.Wait()
	if p.ptmx != nil {
		_ = p.ptmx.Close()
	}
	return err
}

func (p *unixPTYProcess) Close() {
	if p.ptmx != nil {
		_ = p.ptmx.Close()
	}
}

// ptyReader translates Linux EIO on slave PTY close into io.EOF.
type ptyReader struct {
	f *os.File
}

func (r *ptyReader) Read(b []byte) (int, error) {
	n, err := r.f.Read(b)
	if err != nil && errors.Is(err, syscall.EIO) {
		return n, io.EOF
	}
	return n, err
}

func configureProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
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

	if err := syscall.Kill(-pid, syscall.SIGINT); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Signal(syscall.SIGINT)
	}

	select {
	case <-done:
		return nil
	case <-time.After(timeout):
	}

	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}

	select {
	case <-done:
		return nil
	case <-time.After(2 * time.Second):
	}

	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil
}
