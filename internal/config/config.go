package config

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

func Port(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("invalid port %q", s)
	}
	return uint32(n), nil
}

func Address(s string, server bool) error {
	host, p, err := net.SplitHostPort(s)
	if err != nil || (!server && host == "") || strings.ContainsAny(host, " \t/") {
		return fmt.Errorf("invalid address %q", s)
	}
	_, err = Port(p)
	return err
}

func Allowed(s string) (map[uint32]bool, error) {
	ports := map[uint32]bool{}
	for _, v := range strings.Split(s, ",") {
		p, err := Port(v)
		if err != nil {
			return nil, err
		}
		if ports[p] {
			return nil, fmt.Errorf("duplicate port %d", p)
		}
		ports[p] = true
	}
	return ports, nil
}

type Mappings map[uint32]string

func (m Mappings) Add(s string) error {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return fmt.Errorf("expected PORT:IPv4:PORT, got %q", s)
	}
	p, err := Port(parts[0])
	if err != nil {
		return err
	}
	if _, exists := m[p]; exists {
		return fmt.Errorf("duplicate port %d", p)
	}
	ip, err := netip.ParseAddr(parts[1])
	if err != nil || !ip.Is4() || !ip.IsLoopback() {
		return fmt.Errorf("expected IPv4 loopback, got %q", parts[1])
	}
	target, err := Port(parts[2])
	if err != nil {
		return err
	}
	m[p] = fmt.Sprintf("%s:%d", ip, target)
	return nil
}
