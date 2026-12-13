package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/3toInf/peerchain/internal/config"
)

// Re-enter the real CLI for both the launcher and its detached child.
func TestMain(m *testing.M) {
	if os.Getenv("PEERCHAIN_TEST_CLI") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

func testCLI(t *testing.T, dir string, ok bool, args ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PEERCHAIN_TEST_CLI=1", "GORACE=atexit_sleep_ms=0")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if (err == nil) != ok || ctx.Err() != nil {
		t.Fatalf("%v: %v %s", args, err, out)
	}
	return string(out)
}

func startBackground(t *testing.T, dir, state string, args ...string) *os.Process {
	t.Helper()
	return checkBackground(t, testCLI(t, dir, true, args...), args[0], state)
}

func checkBackground(t *testing.T, out, role, state string) *os.Process {
	t.Helper()
	var pid int
	if _, err := fmt.Sscanf(out, "peerchain "+role+" "+state+" pid=%d", &pid); err != nil || pid <= 1 {
		t.Fatal(out)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proc.Signal(syscall.SIGTERM); proc.Release() })
	if session, err := syscall.Getpgid(pid); err != nil || session != pid {
		t.Fatalf("expected detached process group, got %d, %v", session, err)
	}
	return proc
}

func writeJSON(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigAndDaemon(t *testing.T) {
	dir := t.TempDir()
	conf := filepath.Join(dir, "conf")
	if err := os.Mkdir(conf, 0700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		testCLI(t, conf, true, "keygen", "--output", id)
	}
	target := echo(t)
	control := listen(t, "127.0.0.1:0")
	addr := control.Addr().String()
	mapped := listen(t, "0.0.0.0:0")
	port := uint32(mapped.Addr().(*net.TCPAddr).Port)
	writeJSON(t, filepath.Join(conf, "server.json"), fmt.Sprintf(`{
 "key":"b.key","authorized-key":"a.pub","listen":%q,"allow-ports":[%d]
 }`, addr, port))
	writeJSON(t, filepath.Join(conf, "client.json"), fmt.Sprintf(`{
 "key":"a.key","server-key":"b.pub","server":%q,"daemon":true,
 "forward":["%d:%s"],"log-file":"a.log"
 }`, addr, port, target))

	serverArgs := []string{"server", "--config", "conf/server.json", "--daemon"}
	if s := testCLI(t, dir, false, serverArgs...); !strings.Contains(s, "address already in use") {
		t.Fatal(s)
	}
	control.Close()
	startBackground(t, dir, "ready", serverArgs...)
	clientArgs := []string{"client", "--config", "conf/client.json"}
	// With the public port occupied, the launcher must surface registration failure.
	if s := testCLI(t, dir, false, clientArgs...); !strings.Contains(s, "mapping rejected") {
		t.Fatal(s)
	}
	mapped.Close()
	a := startBackground(t, dir, "ready", clientArgs...)
	c := eventuallyDial(t, port)
	io.WriteString(c, "detached")
	c.CloseWrite()
	if data, err := io.ReadAll(c); err != nil || string(data) != "detached" {
		t.Fatal(string(data), err)
	}
	for _, file := range []string{"peerchain-server.log", "conf/a.log"} {
		if b, err := os.ReadFile(filepath.Join(dir, file)); err != nil || !strings.Contains(string(b), "registered") {
			t.Fatalf("%s: %s %v", file, b, err)
		}
	}
	if err := a.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		ln, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", port))
		if err == nil {
			ln.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestConfigOverrides(t *testing.T) {
	dir := t.TempDir()
	testCLI(t, dir, true, "keygen", "--output", "a")
	path := filepath.Join(dir, "a.json")
	writeJSON(t, path, `{"daemon":true,"server":"invalid","forward":["1:127.0.0.1:1"],"key":"missing.key","server-key":"a.pub"}`)
	// The command line replaces the entire forward list and the key path.
	// A working parse reaches the retry loop against an offline server.
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	startBackground(t, dir, "retrying", "client", "--forward", "1:127.0.0.1:2", "--config", path, "--key", "a.key", "--server", addr)
	if out := testCLI(t, dir, false, "client", "--config", path, "--daemon=false"); !strings.Contains(out, "invalid address") || strings.Contains(out, "daemon startup") {
		t.Fatal(out)
	}
	if out := testCLI(t, dir, false, "server", "--config", path); !strings.Contains(out, "unsupported option") {
		t.Fatal(out)
	}
}

func TestDaemonSingleRead(t *testing.T) {
	dir := t.TempDir()
	testCLI(t, dir, true, "keygen", "--output", "id")
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "server", "--config", "/dev/stdin", "--listen", addr)
	cmd.Dir = dir
	// A legacy environment variable must not suppress detachment.
	cmd.Env = append(os.Environ(), "PEERCHAIN_TEST_CLI=1", "PEERCHAIN_DAEMON_CHILD=1", "GORACE=atexit_sleep_ms=0")
	cmd.Stdin = strings.NewReader(fmt.Sprintf(`{"daemon":true,"listen":"overridden","key":%q,"authorized-key":%q,"allow-ports":[8080]}`, filepath.Join(dir, "id.key"), filepath.Join(dir, "id.pub")))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	checkBackground(t, string(out), "server", "ready")
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestRejectMissingControlSocket(t *testing.T) {
	out := testCLI(t, t.TempDir(), false, childCommand)
	if !strings.Contains(out, "invalid daemon launcher") {
		t.Fatal(out)
	}
}

func TestDaemonStartupFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cmd     *exec.Cmd
		timeout time.Duration
	}{
		{"timeout", exec.Command("sleep", "10"), 100 * time.Millisecond},
		{"early exit", exec.Command("true"), 3 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), tc.timeout)
			defer cancel()
			_, err := launch(ctx, tc.cmd, config.Settings{})
			if err == nil {
				t.Fatal("unexpected success")
			}
			if tc.name == "timeout" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
			if tc.name == "early exit" && !strings.Contains(err.Error(), "child exited") {
				t.Fatal(err)
			}
			if tc.cmd.ProcessState == nil {
				t.Fatal("failed child was not reaped")
			}
		})
	}
}
