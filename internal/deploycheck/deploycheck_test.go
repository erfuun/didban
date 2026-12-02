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
