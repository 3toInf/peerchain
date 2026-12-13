// Package tunnel defines the RFC 4254 forwarding messages shared by both peers.
package tunnel

import (
	"context"
	"log/slog"
	"net"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	Timeout   = 10 * time.Second
	Register  = "tcpip-forward"
	Cancel    = "cancel-tcpip-forward"
	Channel   = "forwarded-tcpip"
	Bind      = "0.0.0.0"
	heartbeat = "keepalive@openssh.com"
)

type Binding struct {
	Address string
	Port    uint32
}

type Incoming struct {
	Address    string
	Port       uint32
	Origin     string
	OriginPort uint32
}

func IsHeartbeat(r *ssh.Request) bool { return r.Type == heartbeat }

// Guard covers the handshake as well as the established session. Closing the
// underlying socket also interrupts blocked SSH writes and global requests.
func Guard(ctx context.Context, raw net.Conn) func() {
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	raw.SetDeadline(time.Now().Add(Timeout))
	return func() { stop(); raw.Close() }
}

func Watch(ctx context.Context, raw net.Conn, c ssh.Conn) {
	raw.SetDeadline(time.Time{})
	go monitor(ctx, raw, c, 15*time.Second)
}

// Only one global request may be outstanding. Count missed intervals even
// when SendRequest itself is blocked behind another SSH operation.
func monitor(ctx context.Context, raw net.Conn, c ssh.Conn, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	reply := make(chan error, 1)
	pending := false
	missed := 0
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-reply:
			if err != nil {
				raw.Close()
				return
			}
			pending = false
			missed = 0
		case <-ticker.C:
			if pending {
				missed++
				if missed >= 3 {
					slog.Warn("heartbeat timeout")
					raw.Close()
					return
				}
				continue
			}
			pending = true
			go func() { _, _, err := c.SendRequest(heartbeat, true, nil); reply <- err }()
		}
	}
}
