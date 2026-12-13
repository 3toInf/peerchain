package server

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"

	"github.com/3toInf/peerchain/internal/auth"
	"github.com/3toInf/peerchain/internal/forward"
	"github.com/3toInf/peerchain/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

func Serve(ctx context.Context, ln net.Listener, keys auth.Keys, allowed map[uint32]bool) error {
	cfg := &ssh.ServerConfig{MaxAuthTries: 2, PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		return nil, keys.Verify(k)
	}}
	cfg.AddHostKey(keys.Local)
	var wg sync.WaitGroup
	var active sync.Mutex
	ctx, cancel := context.WithCancel(ctx)
	defer wg.Wait()
	defer cancel()
	context.AfterFunc(ctx, func() { ln.Close() })
	slog.Info("listening", "address", ln.Addr())
	for {
		raw, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Go(func() {
			defer tunnel.Guard(ctx, raw)()
			c, chans, reqs, err := ssh.NewServerConn(raw, cfg)
			if err != nil {
				slog.Warn("SSH handshake failed", "remote", raw.RemoteAddr())
				return
			}
			if !active.TryLock() {
				slog.Warn("already connected")
				return
			}
			defer active.Unlock()
			slog.Info("client authenticated", "remote", raw.RemoteAddr())
			session(ctx, raw, c, chans, reqs, allowed)
			slog.Info("client disconnected")
		})
	}
}

type sessionState struct {
	ctx       context.Context
	conn      ssh.Conn
	allowed   map[uint32]bool
	listeners map[uint32]net.Listener
	wg        sync.WaitGroup
}

func session(parent context.Context, raw net.Conn, c ssh.Conn, chans <-chan ssh.NewChannel, reqs <-chan *ssh.Request, allowed map[uint32]bool) {
	ctx, cancel := context.WithCancel(parent)
	tunnel.Watch(ctx, raw, c)
	s := sessionState{ctx: ctx, conn: c, allowed: allowed, listeners: make(map[uint32]net.Listener)}
	defer func() {
		cancel()
		raw.Close()
		for p := range s.listeners {
			s.release(p)
		}
		s.wg.Wait()
	}()
	for {
		select {
		case ch, ok := <-chans:
			if !ok {
				return
			}
			ch.Reject(ssh.Prohibited, "forwarding only")
		case r, ok := <-reqs:
			if !ok {
				return
			}
			accepted := tunnel.IsHeartbeat(r) || s.handle(r)
			if err := r.Reply(accepted, nil); err != nil {
				return
			}
		}
	}
}

func (s *sessionState) release(p uint32) {
	s.listeners[p].Close()
	delete(s.listeners, p)
	slog.Info("released", "port", p)
}

// Only the session request loop owns the listener map.
func (s *sessionState) handle(r *ssh.Request) bool {
	if r.Type != tunnel.Register && r.Type != tunnel.Cancel {
		return false
	}
	var b tunnel.Binding
	if ssh.Unmarshal(r.Payload, &b) != nil || b.Address != tunnel.Bind || !s.allowed[b.Port] {
		slog.Warn("mapping denied", "port", b.Port)
		return false
	}
	exists := s.listeners[b.Port] != nil
	if r.Type == tunnel.Cancel {
		if exists {
			s.release(b.Port)
		}
		return exists
	}
	if exists {
		return false
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("%s:%d", b.Address, b.Port))
	if err != nil {
		slog.Warn("bind failed", "port", b.Port, "error", err)
		return false
	}
	s.listeners[b.Port] = ln
	slog.Info("registered", "port", b.Port)
	s.wg.Go(func() { servePort(s.ctx, ln, s.conn, b, &s.wg) })
	return true
}

func servePort(ctx context.Context, ln net.Listener, c ssh.Conn, b tunnel.Binding, wg *sync.WaitGroup) {
	for {
		tcp, err := ln.Accept()
		if err != nil {
			return
		}
		wg.Go(func() {
			defer tcp.Close()
			remote := tcp.RemoteAddr().(*net.TCPAddr)
			msg := tunnel.Incoming{Address: b.Address, Port: b.Port, Origin: remote.IP.String(), OriginPort: uint32(remote.Port)}
			ch, reqs, err := c.OpenChannel(tunnel.Channel, ssh.Marshal(msg))
			if err != nil {
				slog.Warn("channel unavailable", "port", b.Port)
				return
			}
			go ssh.DiscardRequests(reqs)
			slog.Debug("forwarding", "port", b.Port, "remote", remote)
			forward.Bridge(ctx, tcp.(*net.TCPConn), ch)
		})
	}
}
