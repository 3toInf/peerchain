package config

import (
	"errors"
	"log/slog"
)

// Settings contains the effective service configuration after CLI overrides.
// Only paths to keys are included, never key material or the source JSON file.
type Settings struct {
	Role       string
	Endpoint   string
	PrivateKey string
	PeerKey    string
	Level      slog.Level
	AllowPorts string
	Forward    []string
}

func (s Settings) Validate() error {
	if s.Role != "server" && s.Role != "client" {
		return errors.New("expected server or client")
	}
	if err := Address(s.Endpoint, s.Role == "server"); err != nil {
		return err
	}
	if s.PrivateKey == "" || s.PeerKey == "" {
		return errors.New("local private key and peer public key required")
	}
	if s.Role == "server" {
		_, err := Allowed(s.AllowPorts)
		return err
	}
	_, err := s.Mappings()
	return err
}

func (s Settings) Mappings() (Mappings, error) {
	if len(s.Forward) == 0 {
		return nil, errors.New("--forward is required")
	}
	m := Mappings{}
	for _, rule := range s.Forward {
		if err := m.Add(rule); err != nil {
			return nil, err
		}
	}
	return m, nil
}
