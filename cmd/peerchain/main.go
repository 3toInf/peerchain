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
	child := os.Getenv(childEnv) == "1"
	report := startupReporter(child)
	err := execute(ctx, args, child, report)
	if err != nil {
		report(err.Error())
	}
	return err
}

func applyConfig(f *flag.FlagSet, path string) error {
	values, err := config.FileValues(path)
	if err != nil {
		return err
	}
	explicit := map[string]bool{}
	f.Visit(func(option *flag.Flag) { explicit[option.Name] = true })
	for name, list := range values {
		if f.Lookup(name) == nil {
			return fmt.Errorf("%s: unsupported option %q for %s", path, name, f.Name())
		}
		if explicit[name] {
			continue
		}
		for _, value := range list {
			if err := f.Set(name, value); err != nil {
				return fmt.Errorf("%s: %s: %w", path, name, err)
			}
		}
	}
	return nil
}

func execute(ctx context.Context, args []string, child bool, report func(string)) error {
	const usage = "usage: peerchain {keygen|server|client} [flags]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	cmd := args[0]
	f := flag.NewFlagSet("peerchain "+cmd, flag.ContinueOnError)
	var private, public, address, ports, output string
	var level slog.Level
	var path, logPath string
	var daemon bool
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
		f.Func("config", "JSON configuration file", func(value string) error {
			if value == "" {
				return errors.New("empty configuration path")
			}
			path = value
			return nil
		})
		f.BoolVar(&daemon, "daemon", false, "detach and print the background PID")
		f.StringVar(&logPath, "log-file", "", "append logs to a file (daemon default: peerchain-"+cmd+".log)")
		f.StringVar(&private, "key", "", "local private key")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if path != "" {
		if err := applyConfig(f, path); err != nil {
			return err
		}
	}
	if daemon && logPath == "" {
		logPath = "peerchain-" + cmd + ".log"
	}
	logFile := os.Stderr
	if logPath != "" && !child {
		file, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer file.Close()
		logFile = file
	}
	if daemon && !child {
		return daemonStart(ctx, args, logFile)
	}
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: level})))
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
		return client.RunWithStatus(ctx, address, keys, m, func(ready bool) {
			if ready {
				report("ready")
			} else {
				report("retrying")
			}
		})
	}
	allowed, err := config.Allowed(ports)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	report("ready")
	return server.Serve(ctx, ln, keys, allowed)
}
