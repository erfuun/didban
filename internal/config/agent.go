package config

import "fmt"

// ServerPKI is the agent's server identity and the CA that signs the hub certificate.
type ServerPKI struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// Agent is the agent configuration.
type Agent struct {
	Name     string    `json:"name"`
	Listen   string    `json:"listen"`
	ProcRoot string    `json:"proc_root"`
	Docker   bool      `json:"docker"`
	TLS      ServerPKI `json:"tls"`
}

// LoadAgent reads, defaults and validates the agent configuration at path.
func LoadAgent(path string) (Agent, error) {
	var a Agent
	if err := decodeStrict(path, &a); err != nil {
		return Agent{}, err
	}
	if a.ProcRoot == "" {
		a.ProcRoot = "/proc"
	}
	if !agentNameRE.MatchString(a.Name) {
		return Agent{}, fmt.Errorf("agent config %s: name %q must match %s", path, a.Name, agentNameRE)
	}
	if err := requireAll(
		[2]string{"listen", a.Listen},
		[2]string{"tls.ca", a.TLS.CA},
		[2]string{"tls.cert", a.TLS.Cert},
		[2]string{"tls.key", a.TLS.Key},
	); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: %w", path, err)
	}
	if _, _, err := ParseAddress(a.Listen); err != nil {
		return Agent{}, fmt.Errorf("agent config %s: listen: %w", path, err)
	}
	return a, nil
}
