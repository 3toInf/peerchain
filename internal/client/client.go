package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/3toInf/peerchain/internal/auth"
	"github.com/3toInf/peerchain/internal/config"
	"github.com/3toInf/peerchain/internal/forward"
	"github.com/3toInf/peerchain/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

var rejected = errors.New("mapping rejected")

func Run(ctx context.Context, address string, keys auth.Keys, m config.Mappings) error {
	return RunWithStatus(ctx, address, keys, m, func(bool) {})
}

// RunWithStatus reports the outcome of the first connection attempt. A
// transient failure leaves the reconnect loop running in the background.
func RunWithStatus(ctx context.Context, address string, keys auth.Keys, m config.Mappings, status func(bool)) error {
	var once sync.Once
	report := func(ready bool) { once.Do(func() { status(ready) }) }
	cfg := &ssh.ClientConfig{
		User:            "peerchain",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(keys.Local)},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error { return keys.Verify(k) },
	}
	delay := time.Second
	for {
		ready, err := connect(ctx, address, cfg, m, report)
		if ctx.Err() != nil {
			return nil
		}
		// x/crypto/ssh reports exhausted client auth methods as an untyped error.
		if errors.Is(err, auth.ErrIdentity) || errors.Is(err, rejected) || strings.Contains(err.Error(), "unable to authenticate") {
			return err
		}
		report(false)
		if ready {
			delay = time.Second
		}
		slog.Warn("tunnel disconnected", "error", err, "retry", delay)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
		delay = min(2*delay, 30*time.Second)
	}
}

func connect(parent context.Context, address string, cfg *ssh.ClientConfig, m config.Mappings, report func(bool)) (bool, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	dialer := net.Dialer{Timeout: tunnel.Timeout}
	raw, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return false, err
	}
	defer tunnel.Guard(ctx, raw)()
	c, chans, reqs, err := ssh.NewClientConn(raw, address, cfg)
	if err != nil {
		return false, err
	}
	slog.Info("server authenticated", "address", address)
	tunnel.Watch(ctx, raw, c)
	go func() {
		for r := range reqs {
			r.Reply(tunnel.IsHeartbeat(r), nil)
		}
	}()
	var wg sync.WaitGroup
	wg.Go(func() {
		for ch := range chans {
			var msg tunnel.Incoming
			if ch.ChannelType() != tunnel.Channel || ssh.Unmarshal(ch.ExtraData(), &msg) != nil || msg.Address != tunnel.Bind || m[msg.Port] == "" {
				ch.Reject(ssh.Prohibited, "unknown mapping")
				continue
			}
			wg.Go(func() { serve(ctx, ch, m[msg.Port]) })
		}
	})
	defer func() {
		cancel()
		raw.Close()
		wg.Wait()
	}()

	var registered [][]byte
	for _, p := range slices.Sorted(maps.Keys(m)) {
		msg := ssh.Marshal(tunnel.Binding{Address: tunnel.Bind, Port: p})
		ok, _, err := c.SendRequest(tunnel.Register, true, msg)
		if err != nil {
			return false, err
		}
		if !ok {
			for _, b := range registered {
				c.SendRequest(tunnel.Cancel, true, b)
			}
			return false, fmt.Errorf("%w on port %d (check allow list and availability)", rejected, p)
		}
		registered = append(registered, msg)
		slog.Info("registered", "port", p, "target", m[p])
	}
	report(true)
	return true, c.Wait()
}

func serve(ctx context.Context, ch ssh.NewChannel, target string) {
	dialer := net.Dialer{Timeout: tunnel.Timeout}
	tcp, err := dialer.DialContext(ctx, "tcp4", target)
	if err != nil {
		slog.Warn("target unavailable", "target", target, "error", err)
		ch.Reject(ssh.ConnectionFailed, "target unavailable")
		return
	}
	defer tcp.Close()
	stream, reqs, err := ch.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	slog.Debug("forwarding", "target", target)
	forward.Bridge(ctx, tcp.(*net.TCPConn), stream)
}
