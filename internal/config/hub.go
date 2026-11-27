package config

import (
	"fmt"
	"time"
)

// CertPair is a server certificate and its private key.
type CertPair struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// ClientPKI is the hub's client identity and the CA that signs agent certificates.
type ClientPKI struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// AgentRef names an agent the hub polls and where to reach it.
type AgentRef struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// AppLabel maps a Compose project to a display label.
type AppLabel struct {
	Project string `json:"project"`
	Label   string `json:"label"`
}

// Hub is the hub configuration.
type Hub struct {
	Listen          string     `json:"listen"`
	DataDir         string     `json:"data_dir"`
	LokiURL         string     `json:"loki_url"`
	WebTLS          CertPair   `json:"web_tls"`
	PKI             ClientPKI  `json:"pki"`
	Agents          []AgentRef `json:"agents"`
	Apps            []AppLabel `json:"apps"`
	AppRoots        []string   `json:"app_roots"`
	GroupAccess500  []string   `json:"group_access_500"`
	InitialBackfill Duration   `json:"initial_backfill"`
}

// LoadHub reads, defaults and validates the hub configuration at path.
func LoadHub(path string) (Hub, error) {
	var h Hub
	if err := decodeStrict(path, &h); err != nil {
		return Hub{}, err
	}
	if h.AppRoots == nil {
		h.AppRoots = []string{"/app/"}
	}
	if h.GroupAccess500 == nil {
		h.GroupAccess500 = []string{"scholaratlas-prod"}
	}
	if h.InitialBackfill == 0 {
		h.InitialBackfill = Duration(time.Hour)
	}
	if err := h.validate(); err != nil {
		return Hub{}, fmt.Errorf("hub config %s: %w", path, err)
	}
	return h, nil
}

func (h Hub) validate() error {
	if err := requireAll(
		[2]string{"listen", h.Listen},
		[2]string{"data_dir", h.DataDir},
		[2]string{"loki_url", h.LokiURL},
		[2]string{"web_tls.cert", h.WebTLS.Cert},
		[2]string{"web_tls.key", h.WebTLS.Key},
		[2]string{"pki.ca", h.PKI.CA},
		[2]string{"pki.cert", h.PKI.Cert},
		[2]string{"pki.key", h.PKI.Key},
	); err != nil {
		return err
	}
	seen := make(map[string]bool, len(h.Agents))
	for i, a := range h.Agents {
		if !agentNameRE.MatchString(a.Name) {
			return fmt.Errorf("agents[%d].name %q must match %s", i, a.Name, agentNameRE)
		}
		if seen[a.Name] {
			return fmt.Errorf("agents[%d].name %q is a duplicate", i, a.Name)
		}
		seen[a.Name] = true
		if _, _, err := ParseAddress(a.Address); err != nil {
			return fmt.Errorf("agents[%d].address: %w", i, err)
		}
	}
	return nil
}
