// Package deploycheck holds tests that guard the deployment files: they have
// no runtime code, only checks that must hold for every compose and unit file.
package deploycheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readDeploy(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The hub binds 0.0.0.0 inside its container, so the compose publish is the
// only host-level exposure control.
func TestComposePublishesOnlyOnExplicitHostIP(t *testing.T) {
	for file, wantIP := range map[string]string{
		"deploy/compose.yml":     "192.168.51.33",
		"deploy/dev/compose.yml": "127.0.0.1",
	} {
		cf, err := parseCompose(readDeploy(t, file))
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if len(cf.hostModes) > 0 {
			t.Errorf("%s: host namespace sharing: %v", file, cf.hostModes)
		}
		ports := cf.ports
		if len(ports["hub"]) == 0 {
			t.Errorf("%s: hub publishes nothing", file)
		}
		for service, entries := range ports {
			for _, e := range entries {
				if msg := checkBinding(e, wantIP); msg != "" {
					t.Errorf("%s: service %s: %s", file, service, msg)
				}
			}
		}
		if p, ok := ports["loki"]; !ok || len(p) != 0 {
			t.Errorf("%s: loki must exist and publish no ports, got %v (present=%v)", file, p, ok)
		}
	}
}

func TestAgentUnitHasNoRuntimeDirectory(t *testing.T) {
	unit := readDeploy(t, "deploy/didban-agent.service")
	for _, line := range strings.Split(unit, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") && strings.Contains(line, "RuntimeDirectory") {
			t.Error("RuntimeDirectory would be recreated on restart and orphan the hub bind mount")
		}
	}
	if !strings.Contains(readDeploy(t, "deploy/didban.tmpfiles.conf"), "d /run/didban 0750 didban didban -") {
		t.Error("tmpfiles must create /run/didban 0750 didban:didban")
	}
}
