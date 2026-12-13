package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/ssh"
)

func create(path string, b []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(path)
	}
	return err
}

func Generate(prefix string) error {
	if prefix == "" {
		return errors.New("--output is required")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	block, err := ssh.MarshalPrivateKey(priv, "peerchain")
	if err != nil {
		return err
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		return err
	}
	if err = create(prefix+".key", pem.EncodeToMemory(block), 0600); err != nil {
		return err
	}
	if err = create(prefix+".pub", ssh.MarshalAuthorizedKey(k), 0644); err != nil {
		os.Remove(prefix + ".key")
		return err
	}
	return nil
}

type Keys struct {
	Local ssh.Signer
	Peer  ssh.PublicKey
}

func Load(private, public string) (Keys, error) {
	var k Keys
	f, err := os.Open(private)
	if err != nil {
		return k, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return k, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return k, fmt.Errorf("%s must be a private file (chmod 600)", private)
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return k, err
	}
	k.Local, err = ssh.ParsePrivateKey(b)
	if err != nil || k.Local.PublicKey().Type() != ssh.KeyAlgoED25519 {
		return k, errors.New("expected Ed25519 private key")
	}
	b, err = os.ReadFile(public)
	if err != nil {
		return k, err
	}
	peer, _, opts, rest, err := ssh.ParseAuthorizedKey(b)
	if err != nil || len(opts) > 0 || len(bytes.TrimSpace(rest)) > 0 || peer.Type() != ssh.KeyAlgoED25519 {
		return k, errors.New("expected one Ed25519 public key")
	}
	k.Peer = peer
	return k, nil
}

var ErrIdentity = errors.New("peer public key mismatch")

func (k Keys) Verify(peer ssh.PublicKey) error {
	if !bytes.Equal(peer.Marshal(), k.Peer.Marshal()) {
		return ErrIdentity
	}
	return nil
}
