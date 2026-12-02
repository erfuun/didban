// Package deploycheck holds tests that guard the deployment files: they have
// no runtime code, only checks that must hold for every compose and unit file.
package deploycheck

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// publishedPorts returns, per service, the entries of its "ports:" list in a
// compose file. It is a line scanner for the fixed two-space layout used in
// this repository, so no YAML dependency is needed.
func publishedPorts(content string) map[string][]string {
	ports := map[string][]string{}
	var service string
	inServices, inPorts := false, false
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		switch {
		case indent == 0:
			inServices = trimmed == "services:"
			service, inPorts = "", false
		case !inServices:
		case indent == 2 && strings.HasSuffix(trimmed, ":"):
			service, inPorts = strings.TrimSuffix(trimmed, ":"), false
			if _, ok := ports[service]; !ok {
				ports[service] = nil
			}
		case indent == 4:
			inPorts = trimmed == "ports:"
		case inPorts && strings.HasPrefix(trimmed, "- "):
			entry := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
			if i := strings.Index(entry, " #"); i >= 0 {
				entry = strings.TrimSpace(entry[:i])
			}
			ports[service] = append(ports[service], strings.Trim(entry, `"'`))
		}
	}
	return ports
}

var envRE = regexp.MustCompile(`\$\{[^}]*\}`)

// checkBinding reports why a ports entry is not bound to wantIP, or "".
// Accepted shape: IP:HOSTPORT:CONTAINERPORT, optionally followed by /proto.
func checkBinding(entry, wantIP string) string {
	// A ${VAR:-default} substitution contains colons of its own; the host IP
	// itself must still be literal, so only its other parts may be variables.
	parts := strings.Split(envRE.ReplaceAllString(entry, "VAR"), ":")
	if len(parts) != 3 {
		return fmt.Errorf("%q must be IP:HOST:CONTAINER", entry).Error()
	}
	if parts[0] != wantIP {
		return fmt.Errorf("%q must bind host IP %s", entry, wantIP).Error()
	}
	return ""
}

func TestCheckBindingRejectsUnboundPublishes(t *testing.T) {
	for _, bad := range []string{"8443:8443", "0.0.0.0:8443:8443", ":8443:8443", "127.0.0.1:8443:8443", "8443", "${IP:-127.0.0.1}:8443:8443"} {
		if checkBinding(bad, "192.168.51.33") == "" {
			t.Errorf("%q was accepted", bad)
		}
	}
	if msg := checkBinding("127.0.0.1:${PORT:-8443}:8443", "127.0.0.1"); msg != "" {
		t.Errorf("variable host port rejected: %s", msg)
	}
	if msg := checkBinding("192.168.51.33:8443:8443", "192.168.51.33"); msg != "" {
		t.Errorf("good entry rejected: %s", msg)
	}
}

func TestPublishedPortsScanner(t *testing.T) {
	got := publishedPorts("name: x\nservices:\n  hub:\n    image: a\n    ports:\n      - \"1.2.3.4:1:2\" # c\n  loki:\n    image: b\nvolumes:\n  v: {}\n")
	if len(got["hub"]) != 1 || got["hub"][0] != "1.2.3.4:1:2" {
		t.Errorf("hub ports = %v", got["hub"])
	}
	if p, ok := got["loki"]; !ok || len(p) != 0 {
		t.Errorf("loki = %v, %v", p, ok)
	}
}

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
		ports := publishedPorts(readDeploy(t, file))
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
