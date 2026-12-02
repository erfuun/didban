package config

import (
	"fmt"
	"net/url"
	"regexp"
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
	// PublicURL is where the UI is reached, such as https://192.168.51.33:8443.
	// Links in Telegram messages point there. Without it, messages carry no links.
	PublicURL string `json:"public_url"`
	// Timezone is the IANA zone the daily summary time is read in (default UTC).
	Timezone string `json:"timezone"`
	// HeartbeatAt is the time of day of the daily summary, HH:MM (default 08:00).
	HeartbeatAt string `json:"heartbeat_at"`
}

var heartbeatAtRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Location returns the zone the daily summary time is read in.
func (h Hub) Location() *time.Location {
	loc, err := time.LoadLocation(h.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// HeartbeatOffset is the time of day of the daily summary.
func (h Hub) HeartbeatOffset() time.Duration {
	var hh, mm int
	if _, err := fmt.Sscanf(h.HeartbeatAt, "%d:%d", &hh, &mm); err != nil {
		return 8 * time.Hour
	}
	return time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute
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
	if h.Timezone == "" {
		h.Timezone = "UTC"
	}
	if h.HeartbeatAt == "" {
		h.HeartbeatAt = "08:00"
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
	if h.PublicURL != "" {
		u, err := url.Parse(h.PublicURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("public_url %q must look like https://host:port", h.PublicURL)
		}
	}
	if _, err := time.LoadLocation(h.Timezone); err != nil {
		return fmt.Errorf("timezone %q is not a known IANA zone", h.Timezone)
	}
	if !heartbeatAtRE.MatchString(h.HeartbeatAt) {
		return fmt.Errorf("heartbeat_at %q must be HH:MM, such as 08:00", h.HeartbeatAt)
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
