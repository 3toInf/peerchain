package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/3toInf/peerchain/internal/auth"
	"github.com/3toInf/peerchain/internal/client"
	"github.com/3toInf/peerchain/internal/config"
	"github.com/3toInf/peerchain/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "peerchain:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == childCommand {
		return daemonChild(ctx)
	}
	var o options
	if err := o.parse(args); err != nil {
		return err
	}
	if o.Role == "keygen" {
		return auth.Generate(o.output)
	}
	logFile := os.Stderr
	if o.logPath != "" {
		f, err := openLog(o.logPath, o.path, o.PrivateKey, o.PeerKey)
		if err != nil {
			return err
		}
		defer f.Close()
		logFile = f
	}
	if o.daemon {
		return daemonStart(ctx, o.Settings, logFile)
	}
	return serve(ctx, o.Settings, logFile, func(string) {})
}

func serve(ctx context.Context, s config.Settings, logFile *os.File, report func(string)) error {
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: s.Level})))
	keys, err := auth.Load(s.PrivateKey, s.PeerKey)
	if err != nil {
		return err
	}
	if s.Role == "client" {
		m, err := s.Mappings()
		if err != nil {
			return err
		}
		return client.RunWithStatus(ctx, s.Endpoint, keys, m, func(ready bool) {
			if ready {
				report("ready")
			} else {
				report("retrying")
			}
		})
	}
	allowed, err := config.Allowed(s.AllowPorts)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", s.Endpoint)
	if err != nil {
		return err
	}
	report("ready")
	return server.Serve(ctx, ln, keys, allowed)
}
