package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/3toInf/peerchain/internal/auth"
	"github.com/3toInf/peerchain/internal/client"
	"github.com/3toInf/peerchain/internal/config"
	"github.com/3toInf/peerchain/internal/server"
	"golang.org/x/crypto/ssh"
)

func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

func public(p uint32) string { return fmt.Sprintf("127.0.0.1:%d", p) }

type fixture struct {
	a, b    auth.Keys
	ports   []uint32
	allowed map[uint32]bool
	addr    string
	stop    func()
}

func setup(t *testing.T, n int) *fixture {
	t.Helper()
	dir := t.TempDir()
	for _, s := range []string{"/a", "/b"} {
		if err := run(t.Context(), []string{"keygen", "--output", dir + s}); err != nil {
			t.Fatal(err)
		}
	}
	a, err := auth.Load(dir+"/a.key", dir+"/b.pub")
	if err != nil {
		t.Fatal(err)
	}
	b, err := auth.Load(dir+"/b.key", dir+"/a.pub")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{a: a, b: b, allowed: map[uint32]bool{}, addr: "127.0.0.1:0"}
	for range n {
		ln := listen(t, "0.0.0.0:0")
		defer ln.Close()
		p := uint32(ln.Addr().(*net.TCPAddr).Port)
		f.ports = append(f.ports, p)
	}
	slices.Sort(f.ports)
	for _, p := range f.ports[:n-1] {
		f.allowed[p] = true
	}
	f.start(t)
	return f
}

func (f *fixture) start(t *testing.T) {
	ln := listen(t, f.addr)
	f.addr = ln.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, ln, f.b, f.allowed) }()
	f.stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("server did not stop")
		}
	})
	t.Cleanup(f.stop)
}

func (f *fixture) connect(t *testing.T, m config.Mappings) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx, f.addr, f.a, m) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Fatal("client did not stop")
		}
	})
}

func eventuallyDial(t *testing.T, p uint32) *net.TCPConn {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for {
		c, err := net.DialTimeout("tcp4", public(p), time.Second)
		if err == nil {
			c.SetDeadline(time.Now().Add(10 * time.Second))
			t.Cleanup(func() { c.Close() })
			return c.(*net.TCPConn)
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func echo(t *testing.T) string {
	ln := listen(t, "127.0.0.1:0")
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(12 * time.Second))
				b, err := io.ReadAll(c)
				if err == nil {
					c.Write(b)
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestForwardAndRestart(t *testing.T) {
	target := echo(t)
	f := setup(t, 3)
	p, q := f.ports[0], f.ports[1]
	f.connect(t, config.Mappings{p: target, q: public(f.ports[2])})
	// The target on q is down. The other mapping must stay usable.
	bad := eventuallyDial(t, q)
	if _, err := bad.Read(make([]byte, 1)); err == nil {
		t.Fatal("unexpected target response")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal(err)
	}
	var conns []*net.TCPConn
	for range 100 {
		conns = append(conns, eventuallyDial(t, p))
	}
	var wg sync.WaitGroup
	for i, c := range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b := bytes.Repeat([]byte{byte(i), 0, 255, 13, 10}, 16384)
			if _, err := c.Write(b); err != nil {
				t.Error(err)
				return
			}
			if err := c.CloseWrite(); err != nil {
				t.Error(err)
				return
			}
			got, err := io.ReadAll(c)
			if err != nil || !bytes.Equal(got, b) {
				t.Errorf("stream %d got %d bytes, %v", i, len(got), err)
			}
		}()
	}
	wg.Wait()
	idle := eventuallyDial(t, p)
	f.stop()
	if _, err := idle.Read(make([]byte, 1)); err == nil {
		t.Fatal("idle stream still open")
	}
	listen(t, "0.0.0.0:"+fmt.Sprint(p)).Close()
	f.start(t)
	c := eventuallyDial(t, p)
	req := "GET / HTTP/1.1\r\nHost: example.org\r\nX-Test:  a  b\r\n\r\n"
	io.WriteString(c, req)
	c.CloseWrite()
	b, err := io.ReadAll(c)
	if err != nil || string(b) != req {
		t.Fatal("restart or byte preservation", err)
	}
}

func TestHTTPAndTLS(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "original.test" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("modified request")
		}
		io.WriteString(w, "ok")
	})
	plain := httptest.NewServer(handler)
	defer plain.Close()
	secure := httptest.NewTLSServer(handler)
	defer secure.Close()
	f := setup(t, 3)
	p, q := f.ports[0], f.ports[1]
	f.connect(t, config.Mappings{p: plain.Listener.Addr().String(), q: secure.Listener.Addr().String()})
	eventuallyDial(t, q).Close()
	for url, h := range map[string]*http.Client{"http://" + public(p): plain.Client(), "https://" + public(q): secure.Client()} {
		h.Timeout = 4 * time.Second
		req, _ := http.NewRequest("GET", url, nil)
		req.Host = "original.test"
		res, err := h.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(b) != "ok" {
			t.Fatal(err, string(b))
		}
		if strings.HasPrefix(url, "https") && (res.TLS == nil || !res.TLS.PeerCertificates[0].Equal(secure.Certificate())) {
			t.Fatal("certificate changed")
		}
	}
}

func TestDenied(t *testing.T) {
	f := setup(t, 2)
	p, q := f.ports[0], f.ports[1]
	m := config.Mappings{p: "127.0.0.1:1", q: "127.0.0.1:2"}
	for _, k := range []auth.Keys{{Local: f.a.Local, Peer: f.a.Local.PublicKey()}, {Local: f.b.Local, Peer: f.a.Peer}, f.a} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		err := client.Run(ctx, f.addr, k, m)
		cancel()
		if err == nil {
			t.Fatal("expected permanent refusal")
		}
	}
	listen(t, fmt.Sprintf("0.0.0.0:%d", p)).Close()
}

func TestNoSessions(t *testing.T) {
	f := setup(t, 2)
	c, err := ssh.Dial("tcp", f.addr, &ssh.ClientConfig{User: "test", Auth: []ssh.AuthMethod{ssh.PublicKeys(f.a.Local)}, HostKeyCallback: ssh.FixedHostKey(f.a.Peer), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.NewSession(); err == nil {
		t.Fatal("session allowed")
	}
	if _, err := c.Dial("tcp", "127.0.0.1:80"); err == nil {
		t.Fatal("direct TCP allowed")
	}
}

// A fixed RFC 6455 handshake and masked "Hello" frame exercise HTTP Upgrade
// and bidirectional frames without a WebSocket dependency.
func TestWebSocket(t *testing.T) {
	const handshake = "GET /chat HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n"
	const response = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n"
	const frame = "\x81\x85\x37\xfa\x21\x3d\x7f\x9f\x4d\x51\x58"
	ln := listen(t, "127.0.0.1:0")
	f := setup(t, 2)
	f.connect(t, config.Mappings{f.ports[0]: ln.Addr().String()})
	c := eventuallyDial(t, f.ports[0])
	ln.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	other, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetDeadline(time.Now().Add(5 * time.Second))
	send := func(from, to net.Conn, s string) {
		t.Helper()
		if _, err := io.WriteString(from, s); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, len(s))
		if _, err := io.ReadFull(to, b); err != nil || string(b) != s {
			t.Fatal("frame mismatch", err)
		}
	}
	send(c, other, handshake)
	send(other, c, response)
	if os.Getenv("PEERCHAIN_LONG_TEST") == "1" {
		deadline := time.Now().Add(80 * time.Second)
		c.SetDeadline(deadline)
		other.SetDeadline(deadline)
		send(c, other, frame)
		send(other, c, "\x81\x05Hello")
		time.Sleep(65 * time.Second)
	}
	for range 5 {
		send(c, other, frame)
		send(other, c, "\x81\x05Hello")
	}
}

// Break the transport without stopping either peer. The same client process
// must establish a fresh tunnel and re-register both public ports.
func TestTransportLoss(t *testing.T) {
	first, second := echo(t), echo(t)
	f := setup(t, 3)
	relay := listen(t, "127.0.0.1:0")
	backend := f.addr
	f.addr = relay.Addr().String()
	p, q := f.ports[0], f.ports[1]
	f.connect(t, config.Mappings{p: first, q: second})
	accept := func() net.Conn {
		relay.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
		down, err := relay.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { down.Close() })
		up, err := net.DialTimeout("tcp", backend, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { up.Close() })
		go func() { io.Copy(up, down); up.Close() }()
		go func() { io.Copy(down, up); down.Close() }()
		return down
	}
	link := accept()
	eventuallyDial(t, q)
	link.Close()
	accept()
	for _, port := range []uint32{p, q} {
		c := eventuallyDial(t, port)
		io.WriteString(c, "restored")
		c.CloseWrite()
		b, err := io.ReadAll(c)
		if err != nil || string(b) != "restored" {
			t.Fatal(port, string(b), err)
		}
	}
}
