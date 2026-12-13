package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestLogConflicts(t *testing.T) {
	dir := t.TempDir()
	testCLI(t, dir, true, "keygen", "--output", "id")
	cfg := filepath.Join(dir, "server.json")
	writeJSON(t, cfg, `{"key":"id.key","authorized-key":"id.pub","allow-ports":[8080],"listen":"127.0.0.1:7000"}`)
	// Hold the port so even a regression cannot leave a server running.
	ln := listen(t, "127.0.0.1:0")
	for _, name := range []string{"server.json", "id.key", "id.pub"} {
		source := filepath.Join(dir, name)
		before, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"direct", "symlink", "hardlink"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				path := source
				if mode != "direct" {
					path = source + "." + mode
					link := os.Link
					if mode == "symlink" {
						link = os.Symlink
					}
					if err := link(source, path); err != nil {
						t.Fatal(err)
					}
				}
				for _, daemon := range []string{"--daemon=false", "--daemon"} {
					out := testCLI(t, dir, false, "server", "--config", cfg, "--log-file", path, "--listen", ln.Addr().String(), daemon)
					if !strings.Contains(out, "log file conflicts") {
						t.Errorf("unexpected error: %s", out)
					}
					if after, err := os.ReadFile(source); err != nil || !bytes.Equal(before, after) {
						t.Fatal("input file changed", err)
					}
				}
			})
		}
	}
}

func TestSpecialLogFiles(t *testing.T) {
	dir := t.TempDir()
	testCLI(t, dir, true, "keygen", "--output", "id")
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"pipe", "/dev/null", "."} {
		t.Run(path, func(t *testing.T) {
			out := testCLI(t, dir, false, "server", "--daemon", "--key", "id.key", "--authorized-key", "id.pub", "--allow-ports", "8080", "--log-file", path)
			if !strings.Contains(out, "regular file") {
				t.Fatal(out)
			}
		})
	}
}
