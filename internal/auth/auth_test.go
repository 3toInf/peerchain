package auth

import (
	"os"
	"testing"
)

func TestKeys(t *testing.T) {
	prefix := t.TempDir() + "/id"
	if err := Generate(prefix); err != nil {
		t.Fatal(err)
	}
	if Generate(prefix) == nil {
		t.Fatal("overwrote private key")
	}
	info, err := os.Stat(prefix + ".key")
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private file permissions")
	}
	k, err := Load(prefix+".key", prefix+".pub")
	if err != nil || k.Verify(k.Local.PublicKey()) != nil {
		t.Fatal("key pair failed", err)
	}
	if err = os.Chmod(prefix+".key", 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(prefix+".key", prefix+".pub"); err == nil {
		t.Fatal("loaded public private key")
	}
}
