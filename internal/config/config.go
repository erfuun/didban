// Package config loads and validates the JSON configuration files of the hub and the agent.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"
)

// Duration is a time.Duration that is written as a string such as "1h" in JSON.
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string such as \"1h\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

var agentNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ParseAddress splits "unix:/abs/path" or "tcp:host:port" into a network and an address
// suitable for net.Dial and net.Listen.
func ParseAddress(s string) (network, addr string, err error) {
	network, addr, ok := strings.Cut(s, ":")
	if !ok {
		return "", "", fmt.Errorf("address %q must look like unix:/abs/path or tcp:host:port", s)
	}
	switch network {
	case "unix":
		// Not filepath.IsAbs: the agent socket path is a Linux path even when validated on Windows.
		if !strings.HasPrefix(addr, "/") {
			return "", "", fmt.Errorf("unix address %q must be an absolute path", addr)
		}
	case "tcp":
		host, port, err := net.SplitHostPort(addr)
		if err != nil || host == "" || port == "" {
			return "", "", fmt.Errorf("tcp address %q must be host:port", addr)
		}
	default:
		return "", "", fmt.Errorf("unsupported address scheme %q", network)
	}
	return network, addr, nil
}

// decodeStrict reads a JSON file and rejects unknown fields.
func decodeStrict(path string, v any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if dec.More() {
		return fmt.Errorf("parse %s: unexpected data after top-level value", path)
	}
	return nil
}

// requireAll returns an error naming the first empty field, in order.
func requireAll(fields ...[2]string) error {
	for _, f := range fields {
		if f[1] == "" {
			return errors.New(f[0] + " is required")
		}
	}
	return nil
}
