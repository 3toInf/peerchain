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
		slog.Error("peerchain", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	const usage = "usage: peerchain {keygen|server|client} [flags]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	cmd := args[0]
	f := flag.NewFlagSet("peerchain "+cmd, flag.ContinueOnError)
	var private, public, address, ports, output string
	var level slog.Level
	f.TextVar(&level, "log-level", slog.LevelInfo, "debug, info, warn or error")
	m := config.Mappings{}
	switch cmd {
	case "keygen":
		f.StringVar(&output, "output", "", "output prefix for .key and .pub")
	case "server":
		f.StringVar(&address, "listen", "0.0.0.0:7000", "SSH listen address")
		f.StringVar(&public, "authorized-key", "", "client public key")
		f.StringVar(&ports, "allow-ports", "", "comma-separated public TCP ports")
	case "client":
		f.StringVar(&address, "server", "", "server host:port")
		f.StringVar(&public, "server-key", "", "pinned server public key")
		f.Func("forward", "PORT:IPv4:PORT (repeatable)", m.Add)
	case "-h", "--help":
		fmt.Println(usage)
		return nil
	default:
		return errors.New(usage)
	}
	if cmd != "keygen" {
		f.StringVar(&private, "key", "", "local private key")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	if cmd == "keygen" {
		return auth.Generate(output)
	}
	if err := config.Address(address, cmd == "server"); err != nil {
		return err
	}
	if private == "" || public == "" {
		return errors.New("local private key and peer public key required")
	}
	keys, err := auth.Load(private, public)
	if err != nil {
		return err
	}
	if cmd == "client" {
		if len(m) == 0 {
			return errors.New("--forward is required")
		}
		return client.Run(ctx, address, keys, m)
	}
	allowed, err := config.Allowed(ports)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	return server.Serve(ctx, ln, keys, allowed)
}
