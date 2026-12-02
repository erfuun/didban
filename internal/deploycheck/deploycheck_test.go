// Package deploycheck holds tests that guard the deployment files: they have
// no runtime code, only checks that must hold for every compose and unit file.
package deploycheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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
	for _, c := range []struct {
		file         string
		ip           string
		allowVarPort bool
	}{
		{"deploy/compose.yml", "192.168.51.33", false},
		{"deploy/dev/compose.yml", "127.0.0.1", true},
	} {
		ports, err := checkCompose(readDeploy(t, c.file), c.ip, c.allowVarPort)
		if err != nil {
			t.Errorf("%s: %v", c.file, err)
		}
		for _, problem := range checkPublishRules(ports) {
			t.Errorf("%s: %s", c.file, problem)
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

// Docker's json-file driver keeps container logs forever by default; every
// service must rotate them so a chatty container cannot fill the host disk.
func TestComposeServicesRotateLogs(t *testing.T) {
	for _, file := range []string{"deploy/compose.yml", "deploy/dev/compose.yml"} {
		var doc struct {
			Services map[string]struct {
				Logging struct {
					Driver  string            `yaml:"driver"`
					Options map[string]string `yaml:"options"`
				} `yaml:"logging"`
			} `yaml:"services"`
		}
		if err := yaml.Unmarshal([]byte(readDeploy(t, file)), &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for name, svc := range doc.Services {
			l := svc.Logging
			if l.Driver != "json-file" || l.Options["max-size"] != "10m" || l.Options["max-file"] != "3" {
				t.Errorf("%s: service %s logging = %+v, want json-file 10m x 3", file, name, l)
			}
		}
	}
}

// The production Loki config is installed under /etc/didban, so the running
// stack never depends on the checkout it was started from.
func TestProdLokiConfigComesFromEtc(t *testing.T) {
	compose := readDeploy(t, "deploy/compose.yml")
	if !strings.Contains(compose, "- /etc/didban/loki.yaml:/etc/loki/config.yaml:ro") || strings.Contains(compose, "./loki.yaml") {
		t.Error("deploy/compose.yml must mount /etc/didban/loki.yaml read-only, not ./loki.yaml")
	}
	if !strings.Contains(readDeploy(t, "docs/operations/install.md"), "deploy/loki.yaml /etc/didban/loki.yaml") {
		t.Error("install.md must install deploy/loki.yaml to /etc/didban/loki.yaml")
	}
}
