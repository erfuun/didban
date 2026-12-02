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

// Keys whose spelling must be exact; a near-miss ("Ports") is rejected because
// compose may or may not honour it and this guard must not guess.
var guardedKeys = []string{"ports", "network_mode", "pid", "ipc", "uts", "cgroup", "userns_mode", "networks", "extends"}

// namespaceKeys must never share the host (or another container) namespace.
var namespaceKeys = map[string]bool{"network_mode": true, "pid": true, "ipc": true, "uts": true, "cgroup": true, "userns_mode": true}

// Host port: digits, ${NAME} or ${NAME:-digits} (the last two dev only).
// Container port: digits with optional protocol. Unbraced $NAME never matches.
var (
	prodPortRE = regexp.MustCompile(`^\d+:\d+(/(tcp|udp))?$`)
	devPortRE  = regexp.MustCompile(`^(\d+|\$\{[A-Za-z_][A-Za-z0-9_]*\}|\$\{[A-Za-z_][A-Za-z0-9_]*:-\d+\}):\d+(/(tcp|udp))?$`)
)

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
	walkRejectingDuplicateKeys(&doc, fail)

	ports := map[string][]string{}
	top := doc.Content[0]
	var services *yaml.Node
	declared := map[string]bool{"default": true} // the implicit default network
	for i := 0; i+1 < len(top.Content); i += 2 {
		key, val := top.Content[i], top.Content[i+1]
		switch {
		case key.Kind != yaml.ScalarNode:
			fail("line %d: top-level key must be a scalar", key.Line)
		case key.Value == "services":
			services = val
		case key.Value == "networks":
			checkTopNetworks(val, declared, fail)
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
			if namespaceKeys[key.Value] {
				if msg := namespaceProblem(val); msg != "" {
					fail("service %s: %s: %s", name, key.Value, msg)
				}
				continue
			}
			switch key.Value {
			case "extends":
				fail("service %s: extends hides settings from this check", name)
			case "networks":
				checkServiceNetworks(name, val, declared, fail)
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

// walkRejectingDuplicateKeys rejects a key repeated within one mapping, since
// compose and this guard could disagree about which occurrence wins.
func walkRejectingDuplicateKeys(n *yaml.Node, fail func(string, ...any)) {
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if seen[k.Value] {
				fail("line %d: duplicate key %q", k.Line, k.Value)
			}
			seen[k.Value] = true
		}
	}
	for _, c := range n.Content {
		walkRejectingDuplicateKeys(c, fail)
	}
}

// checkTopNetworks accepts only plain bridge networks created by compose. An
// external or renamed network, or a non-bridge driver, could attach services to
// the host network without any per-service setting.
func checkTopNetworks(v *yaml.Node, declared map[string]bool, fail func(string, ...any)) {
	if v.Kind == yaml.ScalarNode && v.Tag == "!!null" {
		return
	}
	if v.Kind != yaml.MappingNode {
		fail("line %d: networks must be a mapping", v.Line)
		return
	}
	for i := 0; i+1 < len(v.Content); i += 2 {
		k, val := v.Content[i], v.Content[i+1]
		switch k.Value {
		case "host", "none", "bridge":
			fail("line %d: network named %q is not allowed", k.Line, k.Value)
			continue
		}
		declared[k.Value] = true
		if val.Kind == yaml.ScalarNode && val.Tag == "!!null" {
			continue
		}
		if val.Kind != yaml.MappingNode {
			fail("line %d: network %q must be a mapping", k.Line, k.Value)
			continue
		}
		for j := 0; j+1 < len(val.Content); j += 2 {
			pk, pv := val.Content[j], val.Content[j+1]
			switch pk.Value {
			case "external", "name":
				fail("line %d: network %q: %s is not allowed", pk.Line, k.Value, pk.Value)
			case "driver":
				if pv.Kind != yaml.ScalarNode || pv.Value != "bridge" {
					fail("line %d: network %q: driver must be bridge", pk.Line, k.Value)
				}
			}
		}
	}
}

// checkServiceNetworks allows only networks declared (and accepted) at the top
// level, or the implicit default.
func checkServiceNetworks(service string, v *yaml.Node, declared map[string]bool, fail func(string, ...any)) {
	var names []*yaml.Node
	switch v.Kind {
	case yaml.SequenceNode:
		names = v.Content
	case yaml.MappingNode:
		for i := 0; i < len(v.Content); i += 2 {
			names = append(names, v.Content[i])
		}
	default:
		fail("service %s: networks must be a list or a mapping", service)
		return
	}
	for _, n := range names {
		if n.Kind != yaml.ScalarNode || !declared[n.Value] {
			fail("line %d: service %s: network %q is not declared at the top level", n.Line, service, n.Value)
		}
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
	case strings.Contains(val, "$"):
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
	re := prodPortRE
	if allowVarPort {
		re = devPortRE
	}
	if !re.MatchString(strings.TrimPrefix(entry, wantIP+":")) {
		return fmt.Sprintf("%q must be IP:HOST:CONTAINER with a numeric port (dev: ${NAME} or ${NAME:-digits} for the host port)", entry)
	}
	return ""
}

// checkPublishRules enforces which services may publish: hub exactly one
// port, loki none, and both must be present.
func checkPublishRules(ports map[string][]string) []string {
	var problems []string
	if n := len(ports["hub"]); n != 1 {
		problems = append(problems, fmt.Sprintf("hub must publish exactly one port, got %d", n))
	}
	if p, ok := ports["loki"]; !ok || len(p) != 0 {
		problems = append(problems, fmt.Sprintf("loki must exist and publish no ports, got %v (present=%v)", p, ok))
	}
	return problems
}

const header = "services:\n  hub:\n    image: a\n"

func TestCheckComposeAccepts(t *testing.T) {
	good := map[string]string{
		"block list":       header + "    ports:\n      - \"1.2.3.4:1:2\" # c\n",
		"same indent":      header + "    ports:\n    - 1.2.3.4:1:2\n  loki:\n    image: b\n",
		"flow list":        header + "    ports: [\"1.2.3.4:1:2\"]\n",
		"quoted key":       header + "    \"ports\":\n      - 1.2.3.4:1:2\n",
		"4 space file":     "services:\n    hub:\n        ports:\n            - 1.2.3.4:1:2\n",
		"proto":            header + "    ports:\n      - 1.2.3.4:1:2/udp\n",
		"bridge":           header + "    network_mode: bridge\n    ports:\n      - 1.2.3.4:1:2\n",
		"expose":           header + "    expose:\n      - \"3100\"\n    ports:\n      - 1.2.3.4:1:2\n",
		"declared network": header + "    networks: [a]\n    ports:\n      - 1.2.3.4:1:2\nnetworks:\n  a:\n    driver: bridge\n  b:\n    internal: true\n",
		"default network":  header + "    networks:\n      default:\n    ports:\n      - 1.2.3.4:1:2\n",
		"extension keys":   "x-a: 1\nname: p\nservices:\n  hub:\n    ports:\n      - 1.2.3.4:1:2\nvolumes:\n  v:\nnetworks:\n  n:\n",
		"quoted services":  "\"services\":\n  hub:\n    ports:\n      - 1.2.3.4:1:2\n",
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
		"unbraced var port":     header + "    ports:\n      - 1.2.3.4:$P:2\n",
		"net external host":     header + "    networks: [h]\nnetworks:\n  h:\n    external: true\n    name: host\n",
		"default external":      header + "networks:\n  default:\n    external: true\n    name: host\n",
		"default named":         header + "networks:\n  default:\n    name: host\n",
		"net driver host":       header + "    networks: [h]\nnetworks:\n  h:\n    driver: host\n",
		"net driver overlay":    header + "networks:\n  h:\n    driver: overlay\n",
		"net external false":    header + "networks:\n  h:\n    external: false\n",
		"net named host":        header + "networks:\n  host: {}\n",
		"net named none":        header + "networks:\n  none: {}\n",
		"net named bridge":      header + "networks:\n  bridge: {}\n",
		"net not mapping":       header + "networks: [h]\n",
		"svc undeclared net":    header + "    networks: [host]\n",
		"svc undeclared map":    header + "    networks:\n      host:\n",
		"svc net with other":    header + "    networks: [a, b]\nnetworks:\n  a: {}\n",
		"uts host":              header + "    uts: host\n",
		"cgroup host":           header + "    cgroup: host\n",
		"userns host":           header + "    userns_mode: host\n",
		"uts interpolated":      header + "    uts: ${U:-host}\n",
		"duplicate ports key":   header + "    ports:\n      - 1.2.3.4:1:2\n    ports:\n      - 1.2.3.4:3:4\n",
		"duplicate service":     header + "  hub:\n    image: b\n",
		"duplicate top key":     header + "services:\n  x:\n    image: a\n",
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

func TestCheckPublishRules(t *testing.T) {
	cases := []struct {
		name  string
		ports map[string][]string
		ok    bool
	}{
		{"good", map[string][]string{"hub": {"a"}, "loki": nil}, true},
		{"loki publishes", map[string][]string{"hub": {"a"}, "loki": {"b"}}, false},
		{"loki missing", map[string][]string{"hub": {"a"}}, false},
		{"hub none", map[string][]string{"hub": nil, "loki": nil}, false},
		{"hub two", map[string][]string{"hub": {"a", "b"}, "loki": nil}, false},
		{"hub missing", map[string][]string{"loki": nil}, false},
	}
	for _, c := range cases {
		if got := len(checkPublishRules(c.ports)) == 0; got != c.ok {
			t.Errorf("%s: ok=%v, want %v", c.name, got, c.ok)
		}
	}
}
