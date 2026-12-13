package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const childEnv = "PEERCHAIN_DAEMON_CHILD"

func startupReporter(child bool) func(string) {
	if !child {
		return func(string) {}
	}
	var once sync.Once
	return func(state string) {
		once.Do(func() {
			fmt.Fprintln(os.Stdout, state)
			os.Stdout.Close()
		})
	}
}

// The child uses stdout only for its one-shot startup notification. Stderr
// goes to the log file and stdin is disconnected from the terminal.
func daemonStart(ctx context.Context, args []string, logFile *os.File) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(os.Environ(), childEnv+"=1")
	cmd.Stderr = logFile
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	cmd.Stdout = writer
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { reader.Close() })
	defer stop()
	line, err := bufio.NewReader(reader).ReadString('\n')
	state := strings.TrimSpace(line)
	if err != nil || (state != "ready" && state != "retrying") {
		cmd.Process.Kill()
		cmd.Wait()
		if ctx.Err() != nil {
			return fmt.Errorf("daemon startup: %w", ctx.Err())
		}
		if state == "" {
			state = "child exited before reporting status"
		}
		return fmt.Errorf("daemon startup failed: %s (log %s)", state, logFile.Name())
	}
	fmt.Printf("peerchain %s %s pid=%d log=%s\n", args[0], state, cmd.Process.Pid, logFile.Name())
	return cmd.Process.Release()
}
