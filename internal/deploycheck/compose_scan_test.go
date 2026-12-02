package deploycheck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var envRE = regexp.MustCompile(`\$\{[^}]*\}`)

// Keys whose spelling must be exact; a near-miss ("Ports") is rejected because
// compose may or may not honour it and this guard must not guess.
var guardedKeys = []string{"ports", "network_mode", "pid", "ipc", "extends"}

// checkCompose parses a compose file with a real YAML parser and enforces the
// exposure rules. It fails closed: anything it does not understand is an
// error. It returns the published ports per service (every service is present,
// possibly with none).
//
// wantIP is the literal host IP every published port must start with.
// allowVarPort permits a ${...} substitution in the host port (dev only).
func checkCompose(content, wantIP string, allowVarPort bool) (map[string][]string, error) {
	dec := yaml.NewDecoder(strings.NewReader(content))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple YAML documents are not supported")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("top level must be a mapping")
	}
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	walkRejectingIndirection(&doc, fail)

	ports := map[string][]string{}
	top := doc.Content[0]
	var services *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		key, val := top.Content[i], top.Content[i+1]
		switch {
		case key.Kind != yaml.ScalarNode:
			fail("line %d: top-level key must be a scalar", key.Line)
		case key.Value == "services":
			services = val
		case key.Value == "name" || key.Value == "volumes" || key.Value == "networks" || strings.HasPrefix(key.Value, "x-"):
		default:
			fail("line %d: top-level key %q is not allowed", key.Line, key.Value)
		}
	}
	if services == nil || services.Kind != yaml.MappingNode {
		fail("services must be a mapping")
		return ports, errors.Join(errs...)
	}
	for i := 0; i+1 < len(services.Content); i += 2 {
		name, svc := services.Content[i].Value, services.Content[i+1]
		ports[name] = nil
		if svc.Kind != yaml.MappingNode {
			fail("service %s must be a mapping", name)
			continue
		}
		for j := 0; j+1 < len(svc.Content); j += 2 {
			key, val := svc.Content[j], svc.Content[j+1]
			if key.Kind != yaml.ScalarNode {
				fail("service %s: key at line %d must be a scalar", name, key.Line)
				continue
			}
			for _, g := range guardedKeys {
				if key.Value != g && strings.EqualFold(key.Value, g) {
					fail("service %s: key %q must be spelled %q", name, key.Value, g)
				}
			}
			switch key.Value {
			case "extends":
				fail("service %s: extends hides settings from this check", name)
			case "network_mode", "pid", "ipc":
				if msg := namespaceProblem(val); msg != "" {
					fail("service %s: %s: %s", name, key.Value, msg)
				}
			case "ports":
				entries, err := portEntries(val)
				if err != nil {
					fail("service %s: ports: %v", name, err)
					continue
				}
				for _, e := range entries {
					if msg := checkBinding(e, wantIP, allowVarPort); msg != "" {
						fail("service %s: %s", name, msg)
					}
				}
				ports[name] = entries
			}
		}
	}
	return ports, errors.Join(errs...)
}

// walkRejectingIndirection rejects anchors, aliases and merge keys anywhere,
// since each can smuggle settings past a per-key check.
func walkRejectingIndirection(n *yaml.Node, fail func(string, ...any)) {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		fail("line %d: anchors and aliases are not supported", n.Line)
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if k := n.Content[i]; k.Tag == "!!merge" || k.Value == "<<" {
				fail("line %d: merge keys are not supported", k.Line)
			}
		}
	}
	for _, c := range n.Content {
		walkRejectingIndirection(c, fail)
	}
}

// namespaceProblem explains why a network_mode/pid/ipc value shares a host or
// other-container namespace, or may do so after interpolation.
func namespaceProblem(v *yaml.Node) string {
	if v.Kind != yaml.ScalarNode {
		return "must be a plain scalar"
	}
	val := strings.TrimSpace(v.Value)
	switch {
	case strings.Contains(val, "${") || strings.Contains(val, "$"):
		return "interpolation is not allowed"
	case val == "host":
		return "shares the host namespace"
	case strings.HasPrefix(val, "service:") || strings.HasPrefix(val, "container:"):
		return "shares another container's namespace"
	}
	return ""
}

// portEntries returns the scalar entries of a ports sequence (block or flow).
func portEntries(v *yaml.Node) ([]string, error) {
	if v.Kind != yaml.SequenceNode {
		return nil, errors.New("must be a list")
	}
	entries := make([]string, 0, len(v.Content))
	for _, e := range v.Content {
		if e.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("line %d: long-form entries are not supported; use IP:HOST:CONTAINER", e.Line)
		}
		entries = append(entries, e.Value)
	}
	return entries, nil
}

// checkBinding reports why a ports entry is not bound to the literal wantIP,
// or "". Accepted shape: IP:HOSTPORT:CONTAINERPORT, optionally with /proto.
func checkBinding(entry, wantIP string, allowVarPort bool) string {
	if !strings.HasPrefix(entry, wantIP+":") {
		return fmt.Sprintf("%q must start with literal host IP %s:", entry, wantIP)
	}
	rest := strings.TrimPrefix(entry, wantIP+":")
	if !allowVarPort && strings.Contains(rest, "$") {
		return fmt.Sprintf("%q: interpolation is not allowed", entry)
	}
	// A ${VAR:-default} substitution has colons of its own.
	if parts := strings.Split(envRE.ReplaceAllString(rest, "VAR"), ":"); len(parts) != 2 {
		return fmt.Sprintf("%q must be IP:HOST:CONTAINER", entry)
	}
	return ""
}

const header = "services:\n  hub:\n    image: a\n"

func TestCheckComposeAccepts(t *testing.T) {
	good := map[string]string{
		"block list":      header + "    ports:\n      - \"1.2.3.4:1:2\" # c\n",
		"same indent":     header + "    ports:\n    - 1.2.3.4:1:2\n  loki:\n    image: b\n",
		"flow list":       header + "    ports: [\"1.2.3.4:1:2\"]\n",
		"quoted key":      header + "    \"ports\":\n      - 1.2.3.4:1:2\n",
		"4 space file":    "services:\n    hub:\n        ports:\n            - 1.2.3.4:1:2\n",
		"proto":           header + "    ports:\n      - 1.2.3.4:1:2/udp\n",
		"bridge":          header + "    network_mode: bridge\n    ports:\n      - 1.2.3.4:1:2\n",
		"expose":          header + "    expose:\n      - \"3100\"\n    ports:\n      - 1.2.3.4:1:2\n",
		"extension keys":  "x-a: 1\nname: p\nservices:\n  hub:\n    ports:\n      - 1.2.3.4:1:2\nvolumes:\n  v:\nnetworks:\n  n:\n",
		"quoted services": "\"services\":\n  hub:\n    ports:\n      - 1.2.3.4:1:2\n",
	}
	for name, in := range good {
		if _, err := checkCompose(in, "1.2.3.4", false); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := checkCompose(header+"    ports:\n      - 1.2.3.4:${P:-1}:2\n", "1.2.3.4", true); err != nil {
		t.Errorf("dev variable port: %v", err)
	}
	ports, err := checkCompose(header+"  loki:\n    image: b\n", "1.2.3.4", false)
	if p, ok := ports["loki"]; err != nil || !ok || len(p) != 0 {
		t.Errorf("loki = %v present=%v err=%v", p, ok, err)
	}
}

func TestCheckComposeRejects(t *testing.T) {
	bad := map[string]string{
		"bare port":             header + "    ports:\n      - \"8443:8443\"\n",
		"wildcard":              header + "    ports:\n      - \"0.0.0.0:8443:8443\"\n",
		"other ip":              header + "    ports:\n      - \"127.0.0.1:8443:8443\"\n",
		"ip prefix only":        header + "    ports:\n      - \"1.2.3.45:8443:8443\"\n",
		"variable ip":           header + "    ports:\n      - \"${IP:-1.2.3.4}:8443:8443\"\n",
		"variable port in prod": header + "    ports:\n      - \"1.2.3.4:${P:-1}:2\"\n",
		"flow wildcard":         header + "    ports: [\"0.0.0.0:8443:8443\"]\n",
		"scalar ports":          header + "    ports: 8443:8443\n",
		"long form":             header + "    ports:\n      - target: 8443\n        published: 8443\n",
		"long form flow":        header + "    ports:\n      - {target: 8443}\n",
		"ipv6":                  header + "    ports:\n      - \"[::]:8443:8443\"\n",
		"quoted ports":          header + "    \"ports\":\n      - \"8443:8443\"\n",
		"single quoted ports":   header + "    'ports':\n      - \"8443:8443\"\n",
		"space before colon":    header + "    ports :\n      - \"8443:8443\"\n",
		"capital Ports":         header + "    Ports:\n      - \"1.2.3.4:1:2\"\n",
		"capital Network_mode":  header + "    Network_mode: host\n",
		"capital services":      "Services:\n  hub:\n    image: a\n",
		"unknown top level":     header + "configs:\n  c: {}\n",
		"no services":           "name: x\n",
		"flow service":          "services:\n  hub: {ports: [\"8443:8443\"]}\n",
		"flow services":         "services: {hub: {ports: [\"8443:8443\"]}}\n",
		"merge key":             "services:\n  hub:\n    <<: {image: a}\n",
		"anchor":                "x-a: &a\n  image: a\nservices:\n  hub:\n    image: a\n",
		"alias":                 "x-a: &a\n  ports: [\"8443:8443\"]\nservices:\n  hub: *a\n",
		"extends":               header + "    extends:\n      service: x\n",
		"include":               "include:\n  - other.yml\nservices:\n  hub:\n    image: a\n",
		"two documents":         header + "---\nservices:\n  x:\n    ports: [\"8443:8443\"]\n",
		"network host":          header + "    network_mode: host\n",
		"network host quoted":   header + "    \"network_mode\": host\n",
		"network spaced":        header + "    network_mode : host\n",
		"network interpolated":  header + "    network_mode: ${NM:-host}\n",
		"pid host":              header + "    pid: host\n",
		"pid interpolated":      header + "    pid: ${PIDV:-host}\n",
		"ipc host":              header + "    ipc: host\n",
		"ipc interpolated":      header + "    ipc: \"${IPCV:-host}\"\n",
		"network service":       header + "    network_mode: service:other\n",
		"network container":     header + "    network_mode: container:abc\n",
		"ipc container":         header + "    ipc: container:abc\n",
		"tab indent":            "services:\n  hub:\n\tports:\n",
	}
	for name, in := range bad {
		if _, err := checkCompose(in, "1.2.3.4", false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckComposeReportsAllProblems(t *testing.T) {
	_, err := checkCompose(header+"    network_mode: host\n    ports: [\"8443:8443\"]\n", "1.2.3.4", false)
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("network_mode")) || !bytes.Contains([]byte(err.Error()), []byte("8443:8443")) {
		t.Errorf("err = %v", err)
	}
}
