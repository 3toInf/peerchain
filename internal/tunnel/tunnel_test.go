package tunnel

import (
	"context"
	"golang.org/x/crypto/ssh"
	"net"
	"testing"
	"time"
)

type stalled struct {
	ssh.Conn
	stop chan struct{}
}

func (s stalled) SendRequest(string, bool, []byte) (bool, []byte, error) {
	<-s.stop
	return false, nil, net.ErrClosed
}

func TestWatchdog(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	stop := make(chan struct{})
	defer close(stop)
	go monitor(context.Background(), a, stalled{stop: stop}, 10*time.Millisecond)
	b.SetDeadline(time.Now().Add(time.Second))
	start := time.Now()
	_, err := b.Read(make([]byte, 1))
	if err == nil || time.Since(start) < 30*time.Millisecond || time.Since(start) > 900*time.Millisecond {
		t.Fatal("missed heartbeat timeout", err)
	}
}
