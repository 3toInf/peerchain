package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/3toInf/peerchain/internal/config"
	"golang.org/x/sys/unix"
)

const childCommand = "__peerchain_daemon"

type startupResult struct {
	State string
	Error string
}

// The only extra file inherited by the child is a private, connected Unix
// socket. The parent sends the validated settings once and waits for a reply.
func daemonStart(ctx context.Context, s config.Settings, logFile *os.File) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, childCommand)
	cmd.Stderr = logFile
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	state, err := launch(ctx, cmd, s)
	if err != nil {
		return fmt.Errorf("daemon startup failed: %w (log %s)", err, logFile.Name())
	}
	fmt.Printf("peerchain %s %s pid=%d log=%s\n", s.Role, state, cmd.Process.Pid, logFile.Name())
	return cmd.Process.Release()
}

func launch(ctx context.Context, cmd *exec.Cmd, s config.Settings) (string, error) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return "", err
	}
	parent := os.NewFile(uintptr(pair[0]), "launcher")
	child := os.NewFile(uintptr(pair[1]), "daemon")
	conn, err := net.FileConn(parent)
	parent.Close()
	if err != nil {
		child.Close()
		return "", err
	}
	defer conn.Close()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{child}
	err = cmd.Start()
	child.Close()
	if err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var result startupResult
	if err = json.NewEncoder(conn).Encode(s); err == nil {
		err = json.NewDecoder(conn).Decode(&result)
	}
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case err != nil:
		err = fmt.Errorf("child exited before reporting status: %w", err)
	case result.Error != "":
		err = errors.New(result.Error)
	case result.State != "ready" && result.State != "retrying":
		err = errors.New("invalid startup response")
	default:
		return result.State, nil
	}
	cmd.Process.Kill()
	cmd.Wait()
	return "", err
}

func daemonChild(ctx context.Context) error {
	// exec.Cmd.ExtraFiles starts at descriptor 3. Check the socket creator
	// before accepting settings, even if the internal argument was supplied by hand.
	const fd = 3
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || int(peer.Pid) != os.Getppid() || peer.Uid != uint32(os.Geteuid()) {
		return errors.New("invalid daemon launcher")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	control := os.NewFile(fd, "daemon")
	defer control.Close()
	var once sync.Once
	reply := func(result startupResult) {
		once.Do(func() {
			if err := json.NewEncoder(control).Encode(result); err != nil {
				// Do not leave a service running if its launcher disappeared during startup.
				cancel()
			}
			control.Close()
		})
	}
	var s config.Settings
	err = json.NewDecoder(control).Decode(&s)
	if err == nil {
		err = s.Validate()
	}
	if err == nil {
		err = serve(ctx, s, os.Stderr, func(state string) { reply(startupResult{State: state}) })
	}
	if err != nil {
		reply(startupResult{Error: err.Error()})
	}
	return err
}
