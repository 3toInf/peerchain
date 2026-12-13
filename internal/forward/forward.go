package forward

import (
	"context"
	"io"
	"log/slog"
	"sync"
)

type Stream interface {
	io.ReadWriteCloser
	CloseWrite() error
}

// Bridge preserves a half-close until the other direction also finishes.
func Bridge(ctx context.Context, a, b Stream) {
	closeBoth := sync.OnceFunc(func() { a.Close(); b.Close() })
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	defer closeBoth()
	done := make(chan error, 2)
	pump := func(dst, src Stream) {
		_, err := io.Copy(dst, src)
		if err == nil {
			err = dst.CloseWrite()
		}
		done <- err
	}
	go pump(a, b)
	go pump(b, a)
	for range 2 {
		if err := <-done; err != nil {
			slog.Debug("stream closed", "error", err)
			closeBoth()
		}
	}
}
