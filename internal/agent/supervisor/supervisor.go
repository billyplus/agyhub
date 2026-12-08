package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"agyhub/internal/protocol"
)

// StateSnapshot represents a consistent point-in-time view of the supervised agy process.
type StateSnapshot struct {
	Status        protocol.HubStatus
	ServerVersion string
	CLIVersion    string
	HubToken      string
	HubPort       int
	WorkDir       string
	AutoStart     bool
	AutoRestart   bool
	StartedAt     *time.Time
	LastError     string
}

// CommandBuilder constructs an *exec.Cmd for starting agy or running subcommands.
// It can be overridden in unit tests to run a fake test process.
type CommandBuilder func(bin string, args ...string) *exec.Cmd

// Options configures a Supervisor instance.
type Options struct {
	AgyPath       string
	WorkDir       string
	HubPort       int
	AutoStart     bool
	AutoRestart   bool
	StopTimeout   time.Duration
	BuildCommand  CommandBuilder
	OnStateChange func(StateSnapshot)
	OnLog         func(protocol.LogEntry)
}

// Supervisor manages the lifecycle, logs, and updates of the local agy --hub process.
type Supervisor struct {
	opMu sync.Mutex // serializes Start, Stop, Restart, Update, UpdateConfig

	mu          sync.RWMutex
	agyPath     string
	workDir     string
	hubPort     int
	autoStart   bool
	autoRestart bool
	stopTimeout time.Duration
	buildCmd    CommandBuilder

	onStateChange func(StateSnapshot)
	onLog         func(protocol.LogEntry)

	ring *RingBuffer

	status        protocol.HubStatus
	serverVersion string
	cliVersion    string
	hubToken      string
	startedAt     *time.Time
	lastError     string

	runID           uint64
	proc            managedProcess
	doneCh          chan struct{}
	intentionalStop bool
	restartCancel   context.CancelFunc
}

// New creates a new Supervisor with the provided options.
func New(opts Options) *Supervisor {
	if opts.HubPort <= 0 {
		opts.HubPort = 18318
	}
	if opts.StopTimeout <= 0 {
		opts.StopTimeout = 5 * time.Second
	}
	if opts.BuildCommand == nil {
		opts.BuildCommand = exec.Command
	}
	return &Supervisor{
		agyPath:       strings.TrimSpace(opts.AgyPath),
		workDir:       strings.TrimSpace(opts.WorkDir),
		hubPort:       opts.HubPort,
		autoStart:     opts.AutoStart,
		autoRestart:   opts.AutoRestart,
		stopTimeout:   opts.StopTimeout,
		buildCmd:      opts.BuildCommand,
		onStateChange: opts.OnStateChange,
		onLog:         opts.OnLog,
		ring:          NewRingBuffer(defaultRingCapacity),
		status:        protocol.StatusStopped,
	}
}

// Snapshot returns a thread-safe copy of the current supervisor state.
func (s *Supervisor) Snapshot() StateSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshotLocked()
}

func (s *Supervisor) snapshotLocked() StateSnapshot {
	var startedCopy *time.Time
	if s.startedAt != nil {
		t := *s.startedAt
		startedCopy = &t
	}
	return StateSnapshot{
		Status:        s.status,
		ServerVersion: s.serverVersion,
		CLIVersion:    s.cliVersion,
		HubToken:      s.hubToken,
		HubPort:       s.hubPort,
		WorkDir:       s.workDir,
		AutoStart:     s.autoStart,
		AutoRestart:   s.autoRestart,
		StartedAt:     startedCopy,
		LastError:     s.lastError,
	}
}

// Logs returns up to limit recent sanitized log entries.
func (s *Supervisor) Logs(limit int) []protocol.LogEntry {
	return s.ring.Snapshot(limit)
}

// Start launches agy --hub --hub-port=<port> with AGY_ENABLE_HUB=1.
func (s *Supervisor) Start(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.startLocked(ctx)
}

func (s *Supervisor) startLocked(ctx context.Context) error {
	s.cancelPendingRestart()

	s.mu.Lock()
	if s.proc != nil && (s.status == protocol.StatusRunning || s.status == protocol.StatusStarting) {
		s.mu.Unlock()
		return nil
	}
	hubPort := s.hubPort
	workDir := s.workDir
	configuredPath := s.agyPath
	s.mu.Unlock()

	binPath, err := ResolveAgyPath(configuredPath)
	if err != nil {
		s.setErrorState(err.Error())
		return err
	}

	if workDir != "" {
		info, statErr := os.Stat(workDir)
		if statErr != nil || !info.IsDir() {
			msg := fmt.Sprintf("working directory does not exist: %s", workDir)
			s.setErrorState(msg)
			return errors.New(msg)
		}
	}

	cmd := s.buildCmd(binPath, "--hub", fmt.Sprintf("--hub-port=%d", hubPort))
	if workDir != "" {
		cmd.Dir = workDir
	}
	cmd.Env = withEnv(os.Environ(), "AGY_ENABLE_HUB", "1")

	proc, err := startManagedProcess(cmd)
	if err != nil {
		s.setErrorState(fmt.Sprintf("failed to start agy: %v", err))
		return err
	}

	now := time.Now().UTC()
	doneCh := make(chan struct{})

	s.mu.Lock()
	s.runID++
	runID := s.runID
	s.proc = proc
	s.doneCh = doneCh
	s.intentionalStop = false
	s.status = protocol.StatusStarting
	s.hubToken = ""
	s.lastError = ""
	s.startedAt = &now
	snap := s.snapshotLocked()
	s.mu.Unlock()

	s.emitSystemLog(fmt.Sprintf("[agyhub] starting %s --hub --hub-port=%d (pid=%d)", binPath, hubPort, proc.PID()))
	s.notifyState(snap)

	var pipeWG sync.WaitGroup
	pipeWG.Add(1)
	go func() {
		defer pipeWG.Done()
		s.readStream(runID, "stdout", proc.Output())
	}()

	go func() {
		waitErr := proc.Wait()
		pipeWG.Wait()
		proc.Close()
		close(doneCh)
		s.handleProcessExit(runID, waitErr)
	}()

	// Wait briefly to see if the process crashes immediately or becomes ready,
	// while still respecting ctx cancellation.
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-doneCh:
		s.mu.RLock()
		lastErr := s.lastError
		s.mu.RUnlock()
		if lastErr != "" {
			return errors.New(lastErr)
		}
		return errors.New("agy exited immediately after start")
	case <-time.After(150 * time.Millisecond):
		return nil
	}
}

// Stop gracefully shuts down agy --hub (SIGINT / CTRL_BREAK_EVENT with force-kill fallback).
func (s *Supervisor) Stop(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	return s.stopLocked(ctx)
}

func (s *Supervisor) stopLocked(ctx context.Context) error {
	s.cancelPendingRestart()

	s.mu.Lock()
	proc := s.proc
	doneCh := s.doneCh
	if proc == nil || doneCh == nil {
		s.status = protocol.StatusStopped
		s.hubToken = ""
		s.startedAt = nil
		snap := s.snapshotLocked()
		s.mu.Unlock()
		s.notifyState(snap)
		return nil
	}
	s.intentionalStop = true
	s.status = protocol.StatusStopping
	snap := s.snapshotLocked()
	timeout := s.stopTimeout
	s.mu.Unlock()

	s.emitSystemLog("[agyhub] stopping agy --hub gracefully...")
	s.notifyState(snap)

	if deadline, ok := ctx.Deadline(); ok {
		if rem := time.Until(deadline); rem > 0 && rem < timeout {
			timeout = rem
		}
	}

	_ = proc.Stop(doneCh, timeout)

	select {
	case <-doneCh:
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}

	s.mu.Lock()
	if s.proc == proc {
		s.proc = nil
		s.doneCh = nil
		s.status = protocol.StatusStopped
		s.hubToken = ""
		s.startedAt = nil
		s.lastError = ""
	}
	finalSnap := s.snapshotLocked()
	s.mu.Unlock()

	s.emitSystemLog("[agyhub] agy --hub stopped")
	s.notifyState(finalSnap)
	return nil
}

// Restart gracefully stops agy --hub and starts it again.
func (s *Supervisor) Restart(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := s.stopLocked(ctx); err != nil {
		return err
	}
	return s.startLocked(ctx)
}

// Update gracefully stops agy --hub if running, runs `agy update`, and restarts
// agy --hub if it had been running prior to the update.
func (s *Supervisor) Update(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.cancelPendingRestart()

	s.mu.RLock()
	wasRunning := s.proc != nil && (s.status == protocol.StatusRunning || s.status == protocol.StatusStarting)
	configuredPath := s.agyPath
	workDir := s.workDir
	s.mu.RUnlock()

	if wasRunning {
		if err := s.stopLocked(ctx); err != nil {
			return err
		}
	}

	binPath, err := ResolveAgyPath(configuredPath)
	if err != nil {
		s.setErrorState(err.Error())
		return err
	}

	s.mu.Lock()
	s.status = protocol.StatusUpdating
	s.lastError = ""
	snap := s.snapshotLocked()
	s.mu.Unlock()
	s.notifyState(snap)
	s.emitSystemLog("[agyhub] running agy update...")

	updateCmd := s.buildCmd(binPath, "update")
	if workDir != "" {
		updateCmd.Dir = workDir
	}
	configureProc(updateCmd)

	stdout, err := updateCmd.StdoutPipe()
	if err != nil {
		s.setErrorState(err.Error())
		return err
	}
	stderr, err := updateCmd.StderrPipe()
	if err != nil {
		s.setErrorState(err.Error())
		return err
	}

	if err := updateCmd.Start(); err != nil {
		msg := fmt.Sprintf("failed to launch agy update: %v", err)
		s.setErrorState(msg)
		return errors.New(msg)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.readStream(0, "stdout", stdout)
	}()
	go func() {
		defer wg.Done()
		s.readStream(0, "stderr", stderr)
	}()

	done := make(chan error, 1)
	go func() {
		wg.Wait()
		done <- updateCmd.Wait()
	}()

	var updateErr error
	select {
	case updateErr = <-done:
	case <-ctx.Done():
		_ = gracefulStop(updateCmd, make(chan struct{}), 2*time.Second)
		updateErr = ctx.Err()
	}

	if updateErr != nil {
		msg := fmt.Sprintf("agy update failed: %v", updateErr)
		s.emitSystemLog("[agyhub] " + msg)
		s.setErrorState(msg)
		return errors.New(msg)
	}

	// Best-effort refresh of CLI version after update.
	if verOut, err := s.buildCmd(binPath, "--version").CombinedOutput(); err == nil {
		if ver := strings.TrimSpace(StripANSI(string(verOut))); ver != "" {
			s.mu.Lock()
			s.cliVersion = ver
			s.mu.Unlock()
		}
	}

	s.emitSystemLog("[agyhub] agy update completed")

	if wasRunning {
		return s.startLocked(ctx)
	}

	s.mu.Lock()
	s.status = protocol.StatusStopped
	snap = s.snapshotLocked()
	s.mu.Unlock()
	s.notifyState(snap)
	return nil
}

// UpdateConfig applies mutable settings to the supervisor.
func (s *Supervisor) UpdateConfig(patch protocol.NodeConfigPatch) StateSnapshot {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	s.mu.Lock()
	if patch.WorkDir != nil {
		s.workDir = strings.TrimSpace(*patch.WorkDir)
	}
	if patch.HubPort != nil && *patch.HubPort > 0 {
		s.hubPort = *patch.HubPort
	}
	if patch.AutoStart != nil {
		s.autoStart = *patch.AutoStart
	}
	if patch.AutoRestart != nil {
		s.autoRestart = *patch.AutoRestart
	}
	snap := s.snapshotLocked()
	s.mu.Unlock()

	s.notifyState(snap)
	return snap
}

func (s *Supervisor) readStream(runID uint64, stream string, r io.Reader) {
	chunkCh := make(chan string, 16)
	go func() {
		defer close(chunkCh)
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				chunkCh <- string(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	var pending string
	var holdStart time.Time
	timer := time.NewTimer(50 * time.Millisecond)
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	defer timer.Stop()
	timerActive := false

	resetTimer := func() {
		if !timer.Stop() && timerActive {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(50 * time.Millisecond)
		timerActive = true
	}

	stopTimer := func() {
		if !timer.Stop() && timerActive {
			select {
			case <-timer.C:
			default:
			}
		}
		timerActive = false
	}

	flushPending := func() {
		if pending == "" {
			return
		}
		s.processLine(runID, stream, pending)
		pending = ""
		holdStart = time.Time{}
	}

	for {
		select {
		case chunk, ok := <-chunkCh:
			if !ok {
				stopTimer()
				flushPending()
				return
			}
			pending += NormalizePTYLines(chunk)
			for {
				idx := strings.IndexByte(pending, '\n')
				if idx < 0 {
					break
				}
				line := pending[:idx]
				pending = pending[idx+1:]
				s.processLine(runID, stream, line)
				holdStart = time.Time{}
			}
			if pending != "" {
				if holdStart.IsZero() {
					holdStart = time.Now()
				}
				resetTimer()
			} else {
				holdStart = time.Time{}
				stopTimer()
			}

		case <-timer.C:
			timerActive = false
			if hasIncompleteTokenTail(pending) && !holdStart.IsZero() && time.Since(holdStart) < 500*time.Millisecond {
				resetTimer()
				continue
			}
			flushPending()
		}
	}
}

func hasIncompleteTokenTail(s string) bool {
	idx := strings.LastIndex(s, "#t=")
	if idx < 0 {
		return false
	}
	tail := s[idx+3:]
	for i := 0; i < len(tail); i++ {
		c := tail[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (s *Supervisor) processLine(runID uint64, stream, raw string) {
	var parsed ParsedOutput
	var knownToken string
	if runID != 0 {
		parsed = ParseLine(raw)
		clean := StripANSI(raw)
		isRunningBanner := strings.Contains(strings.ToLower(clean), "antigravity server is running")

		var changed bool
		var snap StateSnapshot
		s.mu.Lock()
		if s.runID == runID {
			if parsed.ServerVersion != "" && s.serverVersion != parsed.ServerVersion {
				s.serverVersion = parsed.ServerVersion
				changed = true
			}
			if parsed.CLIVersion != "" && s.cliVersion != parsed.CLIVersion {
				s.cliVersion = parsed.CLIVersion
				changed = true
			}
			if parsed.HubToken != "" {
				s.hubToken = parsed.HubToken
				if s.status == protocol.StatusStarting {
					s.status = protocol.StatusRunning
				}
				changed = true
			}
			if isRunningBanner && s.status == protocol.StatusStarting {
				s.status = protocol.StatusRunning
				changed = true
			}
			if changed {
				snap = s.snapshotLocked()
			}
		}
		knownToken = s.hubToken
		s.mu.Unlock()
		if changed {
			s.notifyState(snap)
		}
	} else {
		s.mu.RLock()
		knownToken = s.hubToken
		s.mu.RUnlock()
	}

	sanitized := SanitizeLine(raw)
	if len(parsed.HubToken) >= 8 {
		sanitized = strings.ReplaceAll(sanitized, parsed.HubToken, "********")
	}
	if len(knownToken) >= 8 {
		sanitized = strings.ReplaceAll(sanitized, knownToken, "********")
	}
	if strings.TrimSpace(sanitized) == "" {
		return
	}
	entry := s.ring.Append(stream, sanitized)
	if s.onLog != nil {
		s.onLog(entry)
	}
}

func (s *Supervisor) handleProcessExit(runID uint64, waitErr error) {
	s.mu.Lock()
	if s.runID != runID {
		s.mu.Unlock()
		return
	}
	intentional := s.intentionalStop
	autoRestart := s.autoRestart
	s.proc = nil
	s.doneCh = nil
	s.hubToken = ""
	s.startedAt = nil

	if intentional {
		s.status = protocol.StatusStopped
		s.lastError = ""
	} else {
		s.status = protocol.StatusError
		if waitErr != nil {
			s.lastError = fmt.Sprintf("agy exited unexpectedly: %v", waitErr)
		} else {
			s.lastError = "agy exited unexpectedly"
		}
	}
	snap := s.snapshotLocked()
	s.mu.Unlock()

	if !intentional {
		s.emitSystemLog("[agyhub] " + snap.LastError)
	}
	s.notifyState(snap)

	if !intentional && autoRestart {
		s.scheduleAutoRestart()
	}
}

func (s *Supervisor) scheduleAutoRestart() {
	s.mu.Lock()
	if s.restartCancel != nil {
		s.restartCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.restartCancel = cancel
	s.mu.Unlock()

	go func() {
		backoff := 2 * time.Second
		for {
			s.emitSystemLog(fmt.Sprintf("[agyhub] scheduling auto-restart in %s...", backoff))
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}

			err := s.Start(ctx)
			if err == nil || ctx.Err() != nil {
				return
			}
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}()
}

func (s *Supervisor) cancelPendingRestart() {
	s.mu.Lock()
	if s.restartCancel != nil {
		s.restartCancel()
		s.restartCancel = nil
	}
	s.mu.Unlock()
}

func (s *Supervisor) setErrorState(msg string) {
	s.mu.Lock()
	s.status = protocol.StatusError
	s.lastError = msg
	snap := s.snapshotLocked()
	s.mu.Unlock()
	s.emitSystemLog("[agyhub] error: " + msg)
	s.notifyState(snap)
}

func (s *Supervisor) emitSystemLog(line string) {
	entry := s.ring.Append("system", SanitizeLine(line))
	if s.onLog != nil {
		s.onLog(entry)
	}
}

func (s *Supervisor) notifyState(snap StateSnapshot) {
	if s.onStateChange != nil {
		s.onStateChange(snap)
	}
}

// ResolveAgyPath finds the agy binary from explicit config, PATH, or Windows default install dir.
func ResolveAgyPath(configured string) (string, error) {
	if configured != "" {
		if p, err := exec.LookPath(configured); err == nil {
			return p, nil
		}
		if _, err := os.Stat(configured); err == nil {
			return configured, nil
		}
		return "", fmt.Errorf("configured agy binary not found: %s", configured)
	}

	if p, err := exec.LookPath("agy"); err == nil {
		return p, nil
	}

	if runtime.GOOS == "windows" {
		if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
			candidate := filepath.Join(localAppData, "agy", "bin", "agy.exe")
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			}
		}
	}

	return "", errors.New("agy executable not found in PATH; set agent.agy_path or install Antigravity CLI")
}

func withEnv(environ []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		if strings.HasPrefix(strings.ToUpper(kv), strings.ToUpper(prefix)) {
			continue
		}
		out = append(out, kv)
	}
	out = append(out, prefix+value)
	return out
}

// FormatPort helper avoids unused strconv import warnings if refactored.
func FormatPort(port int) string {
	return strconv.Itoa(port)
}
