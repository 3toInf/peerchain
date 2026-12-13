package config

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// FileValues translates JSON into the same values as the CLI. Each field
// replaces a whole option, including the list of repeated --forward flags.
func FileValues(path string) (map[string][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values, err := decode(f, filepath.Dir(path))
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return values, nil
}

func decode(r io.Reader, dir string) (map[string][]string, error) {
	d := json.NewDecoder(r)
	first, err := d.Token()
	if err != nil {
		return nil, err
	}
	if first != json.Delim('{') {
		return nil, fmt.Errorf("expected a JSON object")
	}
	values := make(map[string][]string)
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		name := token.(string)
		if _, exists := values[name]; exists {
			return nil, fmt.Errorf("duplicate field %q", name)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		v, err := option(name, raw, dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		values[name] = v
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected content after JSON object")
	}
	return values, nil
}

func option(name string, raw json.RawMessage, dir string) ([]string, error) {
	if string(raw) == "null" {
		return nil, fmt.Errorf("null is not allowed")
	}
	switch name {
	case "forward":
		var rules []string
		if err := json.Unmarshal(raw, &rules); err != nil {
			return nil, err
		}
		return rules, nil
	case "allow-ports":
		var ports []int
		if err := json.Unmarshal(raw, &ports); err != nil {
			return nil, err
		}
		parts := make([]string, len(ports))
		for i, p := range ports {
			parts[i] = strconv.Itoa(p)
		}
		return []string{strings.Join(parts, ",")}, nil
	case "daemon":
		var enabled bool
		if err := json.Unmarshal(raw, &enabled); err != nil {
			return nil, err
		}
		return []string{strconv.FormatBool(enabled)}, nil
	case "listen", "server", "log-level", "log-file", "key", "authorized-key", "server-key":
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		switch name {
		case "key", "authorized-key", "server-key", "log-file":
			if s != "" && !filepath.IsAbs(s) {
				s = filepath.Join(dir, s)
			}
		}
		return []string{s}, nil
	default:
		return nil, fmt.Errorf("unknown option")
	}
}
