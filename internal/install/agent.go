package install

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"didban/internal/config"
)

// InstallAgent installs an agent from a bundle written by `install hub`.
func (s *Sys) InstallAgent(bundlePath string) error {
	if bundlePath == "" {
		return errors.New("-bundle is required")
	}
	if err := s.CheckRoot(); err != nil {
		return err
	}
	files, err := readBundle(bundlePath)
	if err != nil {
		return err
	}
	cfgJSON, ok := files["agent.json"]
	if !ok {
		return errors.New("the bundle has no agent.json")
	}
	var cfg struct {
		Name     string          `json:"name"`
		Postgres json.RawMessage `json:"postgres"`
		Units    []string        `json:"units"`
	}
	if err := json.Unmarshal(cfgJSON, &cfg); err != nil {
		return fmt.Errorf("bundle agent.json: %w", err)
	}
	isDB := len(cfg.Postgres) > 0 && string(cfg.Postgres) != "null"
	for _, n := range []string{"ca.crt", "agent-" + cfg.Name + ".crt", "agent-" + cfg.Name + ".key"} {
		if _, ok := files[n]; !ok {
			return fmt.Errorf("the bundle has no %s", n)
		}
	}

	if err := s.installBinary(); err != nil {
		return err
	}
	var extra []string
	if isDB {
		extra = []string{"systemd-journal"}
	}
	if err := s.ensureAccount(extra...); err != nil {
		return err
	}
	if err := s.mkdir(EtcDir, 0o750, "root", "didban"); err != nil {
		return err
	}
	if err := s.put(EtcDir+"/ca.crt", files["ca.crt"], 0o644, "root", "didban"); err != nil {
		return err
	}
	if err := s.put(EtcDir+"/agent-"+cfg.Name+".crt", files["agent-"+cfg.Name+".crt"], 0o644, "root", "didban"); err != nil {
		return err
	}
	if err := s.put(EtcDir+"/agent-"+cfg.Name+".key", files["agent-"+cfg.Name+".key"], 0o600, "didban", "didban"); err != nil {
		return err
	}
	if isDB {
		cfgJSON = s.detectPostgresUnit(cfgJSON, cfg.Units)
	}
	if err := s.put(EtcDir+"/agent.json", cfgJSON, 0o640, "root", "didban"); err != nil {
		return err
	}
	if s.Root == "" {
		if _, err := config.LoadAgent(s.path(EtcDir + "/agent.json")); err != nil {
			return err
		}
	}

	unitFile := "didban-agent.service"
	if isDB {
		unitFile = "didban-agent-risdb.service"
	}
	unit, err := readEmbedded(unitFile)
	if err != nil {
		return err
	}
	if isDB {
		if err := s.ensurePostgresRole(); err != nil {
			s.logf("WARNING  %v\n         Create the role by hand: sudo -u postgres psql -c \"CREATE ROLE didban LOGIN\" -c \"GRANT pg_monitor TO didban\"", err)
		}
	}
	if err := s.startAgentService(unit, nil); err != nil {
		return err
	}

	s.logf("\nDone. Allow the hub to reach the agent (only the hub):")
	hub := strings.TrimSpace(string(files["hub-ip"]))
	if hub == "" {
		hub = "HUB_IP"
	}
	s.logf("  sudo ufw allow from %s to any port %d proto tcp", hub, AgentPort)
	s.logf("The hub shows this host within a minute.")
	return nil
}

// ensurePostgresRole creates the monitoring role the agent connects as. It is
// idempotent and grants pg_monitor only: statistics, no table data.
func (s *Sys) ensurePostgresRole() error {
	psql := func(sql string) ([]byte, error) {
		return s.Run("runuser", "-u", "postgres", "--", "psql", "-tAc", sql)
	}
	out, err := psql("SELECT 1 FROM pg_roles WHERE rolname = 'didban'")
	if err != nil {
		return fmt.Errorf("could not query PostgreSQL as the postgres user: %w", err)
	}
	if strings.TrimSpace(string(out)) != "1" {
		if out, err := psql("CREATE ROLE didban LOGIN"); err != nil {
			return fmt.Errorf("CREATE ROLE didban: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	if out, err := psql("GRANT pg_monitor TO didban"); err != nil {
		return fmt.Errorf("GRANT pg_monitor: %w: %s", err, strings.TrimSpace(string(out)))
	}
	s.logf("ready    PostgreSQL role didban (pg_monitor)")
	return nil
}

// detectPostgresUnit rewrites the generic postgresql@*.service pattern to the
// unit this host actually has, such as postgresql@16-main.service. A pattern
// already works for the agent, so any failure leaves the config as it is.
func (s *Sys) detectPostgresUnit(cfgJSON []byte, units []string) []byte {
	out, err := s.Run("systemctl", "list-units", "--type=service", "--all", "--no-legend", "--plain", "postgresql*")
	if err != nil {
		return cfgJSON
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.HasPrefix(f[0], "postgresql@") {
			found = append(found, f[0])
		}
	}
	if len(found) == 0 {
		return cfgJSON
	}
	var m map[string]any
	if json.Unmarshal(cfgJSON, &m) != nil {
		return cfgJSON
	}
	var next []string
	for _, u := range units {
		if u == "postgresql@*.service" {
			next = append(next, found...)
		} else {
			next = append(next, u)
		}
	}
	m["units"] = next
	b, err := jsonBytes(m)
	if err != nil {
		return cfgJSON
	}
	return b
}
