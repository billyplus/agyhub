package supervisor

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agyhub/internal/protocol"
)

func TestParserAndRedaction(t *testing.T) {
	lines := []string{
		"\x1b[32m  Antigravity server is running.\x1b[0m",
		"  Server version:  2.38.0",
		"  CLI version:  1.5.25",
		"  ➜  Open in your browser:  http://localhost:18318/#t=44baac022062a1eeefb690659f20c50c",
	}

	var srvVer, cliVer, token string
	for _, raw := range lines {
		p := ParseLine(raw)
		if p.ServerVersion != "" {
			srvVer = p.ServerVersion
		}
		if p.CLIVersion != "" {
			cliVer = p.CLIVersion
		}
		if p.HubToken != "" {
			token = p.HubToken
		}
	}

	if srvVer != "2.38.0" {
		t.Fatalf("expected serverVersion 2.38.0, got %q", srvVer)
	}
	if cliVer != "1.5.25" {
		t.Fatalf("expected cliVersion 1.5.25, got %q", cliVer)
	}
	if token != "44baac022062a1eeefb690659f20c50c" {
		t.Fatalf("unexpected token %q", token)
	}

	sanitized := SanitizeLine(lines[3])
	if strings.Contains(sanitized, token) {
		t.Fatalf("sanitized line leaked token: %s", sanitized)
	}
	if !strings.Contains(sanitized, "#t=********") {
		t.Fatalf("expected redacted placeholder, got %s", sanitized)
	}
}

func TestRingBufferWrapAndSnapshot(t *testing.T) {
	rb := NewRingBuffer(3)
	for i := 1; i <= 5; i++ {
		rb.Append("stdout", fmt.Sprintf("line-%d", i))
	}
	all := rb.Snapshot(0)
	if len(all) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(all))
	}
	if all[0].Seq != 3 || all[0].Line != "line-3" || all[2].Seq != 5 || all[2].Line != "line-5" {
		t.Fatalf("unexpected ring buffer entries: %+v", all)
	}
	lastTwo := rb.Snapshot(2)
	if len(lastTwo) != 2 || lastTwo[0].Line != "line-4" || lastTwo[1].Line != "line-5" {
		t.Fatalf("unexpected Snapshot(2): %+v", lastTwo)
	}
}

// TestHelperProcess acts as a fake `agy` binary when invoked by Supervisor tests.
func TestHelperProcess(t *testing.T) {
	if len(os.Args) < 3 {
		return
	}
	sepIdx := -1
	for i, a := range os.Args {
		if a == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx == -1 || sepIdx+1 >= len(os.Args) {
		return
	}
	args := os.Args[sepIdx+1:]
	switch args[0] {
	case "--version":
		if _, err := os.Stat(filepath.Join(os.TempDir(), "agyhub-test-updated")); err == nil {
			fmt.Println("1.6.0")
		} else {
			fmt.Println("1.5.25")
		}
		os.Exit(0)
	case "update":
		fmt.Println("Checking for updates...")
		_ = os.WriteFile(filepath.Join(os.TempDir(), "agyhub-test-updated"), []byte("1.6.0"), 0o600)
		fmt.Println("Updated agy to 1.6.0")
		os.Exit(0)
	case "--hub":
		if os.Getenv("AGY_ENABLE_HUB") != "1" {
			fmt.Fprintln(os.Stderr, "AGY_ENABLE_HUB was not set to 1")
			os.Exit(2)
		}
		crashMarker := filepath.Join(os.TempDir(), "agyhub-test-crash-once")
		if _, err := os.Stat(crashMarker); err == nil {
			_ = os.Remove(crashMarker)
			fmt.Fprintln(os.Stderr, "simulated first-boot crash")
			os.Exit(1)
		}

		cliVer := "1.5.25"
		if _, err := os.Stat(filepath.Join(os.TempDir(), "agyhub-test-updated")); err == nil {
			cliVer = "1.6.0"
		}

		fmt.Println("Antigravity server is running.")
		fmt.Println("  Server version:  2.38.0")
		fmt.Printf("  CLI version:  %s\n", cliVer)
		fmt.Println("  ➜  Open in your browser:  http://localhost:18318/#t=deadbeefcafebabe1234567890abcdef")
		fmt.Println("  Press Ctrl-C to stop the server.")

		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt)
		select {
		case <-sigCh:
			os.Exit(0)
		case <-time.After(15 * time.Second):
			os.Exit(0)
		}
	}
}

func fakeCommandBuilder(bin string, args ...string) *exec.Cmd {
	fullArgs := append([]string{"-test.run=^TestHelperProcess$", "--"}, args...)
	return exec.Command(bin, fullArgs...)
}

func TestSupervisorStartStopUpdateAndLogs(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	updatedMarker := filepath.Join(os.TempDir(), "agyhub-test-updated")
	_ = os.Remove(updatedMarker)
	t.Cleanup(func() { _ = os.Remove(updatedMarker) })

	var mu sync.Mutex
	var states []protocol.HubStatus
	sup := New(Options{
		AgyPath:      exe,
		HubPort:      18318,
		StopTimeout:  1500 * time.Millisecond,
		BuildCommand: fakeCommandBuilder,
		OnStateChange: func(s StateSnapshot) {
			mu.Lock()
			states = append(states, s.Status)
			mu.Unlock()
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer stopCancel()
		_ = sup.Stop(stopCtx)
	}()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		snap := sup.Snapshot()
		if snap.Status == protocol.StatusRunning && snap.HubToken == "deadbeefcafebabe1234567890abcdef" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	snap := sup.Snapshot()
	if snap.Status != protocol.StatusRunning {
		t.Fatalf("expected StatusRunning, got %s (err=%s) logs=%+v", snap.Status, snap.LastError, sup.Logs(100))
	}
	if snap.ServerVersion != "2.38.0" || snap.CLIVersion != "1.5.25" {
		t.Fatalf("unexpected versions: server=%q cli=%q", snap.ServerVersion, snap.CLIVersion)
	}
	if snap.HubToken != "deadbeefcafebabe1234567890abcdef" {
		t.Fatalf("unexpected hub token %q", snap.HubToken)
	}

	// Ensure logs masked the token.
	for _, entry := range sup.Logs(100) {
		if strings.Contains(entry.Line, snap.HubToken) {
			t.Fatalf("raw hub token leaked in log entry: %s", entry.Line)
		}
	}

	// Run Update while running: should stop, run `update`, refresh CLI version, and restart.
	if err := sup.Update(ctx); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s := sup.Snapshot()
		if s.Status == protocol.StatusRunning && s.CLIVersion == "1.6.0" && s.HubToken != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	snap = sup.Snapshot()
	if snap.Status != protocol.StatusRunning || snap.CLIVersion != "1.6.0" {
		t.Fatalf("expected running at CLI v1.6.0 after update, got status=%s cli=%q", snap.Status, snap.CLIVersion)
	}

	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	snap = sup.Snapshot()
	if snap.Status != protocol.StatusStopped || snap.HubToken != "" {
		t.Fatalf("expected stopped with cleared token, got status=%s token=%q", snap.Status, snap.HubToken)
	}
}

func TestSupervisorAutoRestartOnCrash(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	crashMarker := filepath.Join(os.TempDir(), "agyhub-test-crash-once")
	if err := os.WriteFile(crashMarker, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(crashMarker) })

	sup := New(Options{
		AgyPath:      exe,
		HubPort:      18318,
		AutoRestart:  true,
		StopTimeout:  1500 * time.Millisecond,
		BuildCommand: fakeCommandBuilder,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Start may return early or report immediate crash; either way AutoRestart must recover.
	_ = sup.Start(ctx)

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		snap := sup.Snapshot()
		if snap.Status == protocol.StatusRunning && snap.HubToken != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	snap := sup.Snapshot()
	if snap.Status != protocol.StatusRunning {
		t.Fatalf("expected auto-restart to recover to running, got %s (%s)", snap.Status, snap.LastError)
	}

	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

func TestRealAgyHubOptIn(t *testing.T) {
	if os.Getenv("AGYHUB_REAL_AGY_TEST") != "1" {
		t.Skip("set AGYHUB_REAL_AGY_TEST=1 to run against local agy binary")
	}
	sup := New(Options{
		HubPort:     18329,
		StopTimeout: 5 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer stopCancel()
		_ = sup.Stop(stopCtx)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		s := sup.Snapshot()
		if s.Status == protocol.StatusRunning && s.HubToken != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}

	snap := sup.Snapshot()
	t.Logf("Real agy snapshot: status=%s server=%s cli=%s hasToken=%v",
		snap.Status, snap.ServerVersion, snap.CLIVersion, snap.HubToken != "")
	for _, entry := range sup.Logs(100) {
		t.Logf("LOG [%s]: %s", entry.Stream, entry.Line)
	}
	if snap.Status != protocol.StatusRunning || snap.HubToken == "" {
		t.Fatalf("expected real agy running with token, got status=%s err=%s", snap.Status, snap.LastError)
	}
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

func TestReadStreamChunkedTokenRedaction(t *testing.T) {
	sup := New(Options{})
	sup.runID = 1
	pr, pw := io.Pipe()

	done := make(chan struct{})
	go func() {
		sup.readStream(1, "stdout", pr)
		close(done)
	}()

	// Write the prefix and first half of the #t= token, then wait past the 50ms timer
	// to verify readStream holds incomplete #t= tokens rather than flushing partial hex.
	_, _ = io.WriteString(pw, "  ➜  Open in your browser:  http://localhost:18318/#t=deadbeef")
	time.Sleep(90 * time.Millisecond)
	_, _ = io.WriteString(pw, "cafebabe1234567890abcdef\n")
	_ = pw.Close()

	<-done

	snap := sup.Snapshot()
	const fullToken = "deadbeefcafebabe1234567890abcdef"
	if snap.HubToken != fullToken {
		t.Fatalf("expected full chunked HubToken %q, got %q", fullToken, snap.HubToken)
	}
	for _, entry := range sup.Logs(10) {
		if strings.Contains(entry.Line, "deadbeef") || strings.Contains(entry.Line, "cafebabe") {
			t.Fatalf("partial hub token leaked into logs: %s", entry.Line)
		}
	}
}
