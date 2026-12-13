package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"

	"github.com/3toInf/peerchain/internal/config"
)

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

type options struct {
	config.Settings
	path, logPath, output string
	daemon                bool
}

func (o *options) parse(args []string) error {
	const usage = "usage: peerchain {keygen|server|client} [flags]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	cmd := args[0]
	f := flag.NewFlagSet("peerchain "+cmd, flag.ContinueOnError)
	o.Role = cmd
	f.TextVar(&o.Level, "log-level", slog.LevelInfo, "debug, info, warn or error")

	switch cmd {
	case "keygen":
		f.StringVar(&o.output, "output", "", "output prefix for .key and .pub")
	case "server":
		f.StringVar(&o.Endpoint, "listen", "0.0.0.0:7000", "SSH listen address")
		f.StringVar(&o.PeerKey, "authorized-key", "", "client public key")
		f.StringVar(&o.AllowPorts, "allow-ports", "", "comma-separated public TCP ports")
	case "client":
		f.StringVar(&o.Endpoint, "server", "", "server host:port")
		f.StringVar(&o.PeerKey, "server-key", "", "pinned server public key")
		f.Func("forward", "PORT:IPv4:PORT (repeatable)", func(rule string) error {
			o.Forward = append(o.Forward, rule)
			return nil
		})
	case "-h", "--help":
		fmt.Println(usage)
		return flag.ErrHelp
	default:
		return errors.New(usage)
	}
	if cmd != "keygen" {
		f.Func("config", "JSON configuration file", func(value string) error {
			if value == "" {
				return errors.New("empty configuration path")
			}
			o.path = value
			return nil
		})
		f.BoolVar(&o.daemon, "daemon", false, "detach and print the background PID")
		f.StringVar(&o.logPath, "log-file", "", "append logs to a file (daemon default: peerchain-"+cmd+".log)")
		f.StringVar(&o.PrivateKey, "key", "", "local private key")
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if o.path != "" {
		if err := applyConfig(f, o.path); err != nil {
			return err
		}
	}
	if o.daemon && o.logPath == "" {
		o.logPath = "peerchain-" + cmd + ".log"
	}
	if cmd == "keygen" {
		return nil
	}
	return o.Validate()
}
