package deploycheck

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// composeFile is what the guard extracts from a compose file.
type composeFile struct {
	ports     map[string][]string // service -> entries of its "ports:" list
	hostModes []string            // "service key" for network_mode/pid/ipc set to host
}

var envRE = regexp.MustCompile(`\$\{[^}]*\}`)

// stripComment removes a trailing " # ..." comment that is outside quotes.
func stripComment(line string) string {
	var quote rune
	for i, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#' && (i == 0 || line[i-1] == ' '):
			return strings.TrimRight(line[:i], " ")
		}
	}
	return line
}

// parseCompose is a strict line scanner for the fixed layout used in this
// repository (2-space indent, block lists). It has no YAML dependency and, by
// design, returns an error for anything it does not understand, so an
// unusual spelling can never silently hide a published port.
func parseCompose(content string) (composeFile, error) {
	cf := composeFile{ports: map[string][]string{}}
	var service string
	inServices, inPorts := false, false
	for n, raw := range strings.Split(content, "\n") {
		where := fmt.Sprintf("line %d", n+1)
		line := strings.TrimRight(stripComment(strings.TrimRight(raw, " \t\r")), " ")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.ContainsRune(line[:len(line)-len(strings.TrimLeft(line, " \t"))], '\t') {
			return cf, fmt.Errorf("%s: tab indentation is not supported", where)
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		text := strings.TrimSpace(line)
		if strings.Contains(text, "<<:") || strings.HasPrefix(text, "extends:") || strings.HasPrefix(text, "include:") {
			return cf, fmt.Errorf("%s: %q hides settings from this check", where, text)
		}
		if indent%2 != 0 {
			return cf, fmt.Errorf("%s: odd indentation (%d)", where, indent)
		}
		if indent == 0 {
			inPorts = false
			service = ""
			if text == "services:" {
				inServices = true
				continue
			}
			if strings.HasPrefix(text, "services:") {
				return cf, fmt.Errorf("%s: services must be a plain block mapping", where)
			}
			inServices = false
			continue
		}
		if !inServices {
			continue
		}
		key, value, _ := strings.Cut(text, ":")
		value = strings.TrimSpace(value)
		isList := strings.HasPrefix(text, "- ") || text == "-"

		// A list at the same indent as "ports:" or deeper belongs to it.
		if inPorts && isList && indent >= 4 {
			entry := strings.Trim(strings.TrimSpace(strings.TrimPrefix(text, "-")), `"'`)
			switch {
			case entry == "" || strings.HasPrefix(entry, "target:") || strings.HasPrefix(entry, "{") || strings.Contains(entry, ": "):
				return cf, fmt.Errorf("%s: long-form or nested port entry %q is not supported; use IP:HOST:CONTAINER", where, text)
			case strings.HasPrefix(entry, "["):
				return cf, fmt.Errorf("%s: IPv6 port entry %q is not supported", where, text)
			}
			cf.ports[service] = append(cf.ports[service], entry)
			continue
		}
		if inPorts && indent > 4 {
			return cf, fmt.Errorf("%s: unexpected content %q inside ports", where, text)
		}
		inPorts = false

		switch indent {
		case 2:
			if value != "" || key == "" || strings.HasPrefix(text, "-") {
				return cf, fmt.Errorf("%s: service %q must be a plain block mapping", where, text)
			}
			service = key
			if _, ok := cf.ports[service]; !ok {
				cf.ports[service] = nil
			}
		case 4:
			if service == "" {
				return cf, fmt.Errorf("%s: key %q outside a service (is the file indented by 2?)", where, text)
			}
			switch key {
			case "ports":
				if value != "" {
					return cf, fmt.Errorf("%s: ports must be a block list, got %q", where, text)
				}
				inPorts = true
			case "network_mode", "pid", "ipc":
				if strings.Trim(value, `"'`) == "host" {
					cf.hostModes = append(cf.hostModes, service+" "+key)
				}
			}
		default:
			if indent > 4 {
				if key == "ports" || key == "network_mode" || key == "pid" || key == "ipc" {
					return cf, fmt.Errorf("%s: %q must be a direct key of a service (indent 4)", where, key)
				}
				continue // nested content of another key
			}
			return cf, fmt.Errorf("%s: unsupported indentation %d under services", where, indent)
		}
	}
	return cf, nil
}

// checkBinding reports why a ports entry is not bound to wantIP, or "".
// Accepted shape: IP:HOSTPORT:CONTAINERPORT, optionally followed by /proto.
func checkBinding(entry, wantIP string) string {
	// A ${VAR:-default} substitution contains colons of its own; the host IP
	// itself must still be literal, so only its other parts may be variables.
	parts := strings.Split(envRE.ReplaceAllString(entry, "VAR"), ":")
	if len(parts) != 3 {
		return fmt.Sprintf("%q must be IP:HOST:CONTAINER", entry)
	}
	if parts[0] != wantIP {
		return fmt.Sprintf("%q must bind host IP %s", entry, wantIP)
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

const header = "services:\n  hub:\n    image: a\n"

func TestParseComposeAccepts(t *testing.T) {
	cases := map[string]struct {
		in   string
		want string // ports of hub joined by ","
	}{
		"block list":        {header + "    ports:\n      - \"1.2.3.4:1:2\" # c\n", "1.2.3.4:1:2"},
		"same-indent list":  {header + "    ports:\n    - 1.2.3.4:1:2\n    - '1.2.3.4:3:4'\n  loki:\n    image: b\n", "1.2.3.4:1:2,1.2.3.4:3:4"},
		"comment on keys":   {"services: # c\n  hub: # c\n    ports: # c\n      - 1.2.3.4:1:2\n", "1.2.3.4:1:2"},
		"hash in quotes":    {header + "    ports:\n      - \"1.2.3.4:1:2\"\n    command: [\"a # b\"]\n", "1.2.3.4:1:2"},
		"deeper other keys": {header + "    healthcheck:\n      test: [\"x\"]\n    ports:\n      - 1.2.3.4:1:2\n", "1.2.3.4:1:2"},
	}
	for name, c := range cases {
		cf, err := parseCompose(c.in)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := strings.Join(cf.ports["hub"], ","); got != c.want {
			t.Errorf("%s: hub ports = %q, want %q", name, got, c.want)
		}
	}
	cf, err := parseCompose(header + "  loki:\n    image: b\n")
	if p, ok := cf.ports["loki"]; err != nil || !ok || len(p) != 0 {
		t.Errorf("loki = %v present=%v err=%v", p, ok, err)
	}
}

func TestParseComposeRejectsWhatItCannotCheck(t *testing.T) {
	cases := map[string]string{
		"flow list":           header + "    ports: [\"0.0.0.0:8443:8443\"]\n",
		"flow with comment":   header + "    ports: [\"0.0.0.0:8443:8443\"] # x\n",
		"scalar ports":        header + "    ports: 8443:8443\n",
		"long form":           header + "    ports:\n      - target: 8443\n        published: 8443\n",
		"long form inline":    header + "    ports:\n      - {target: 8443}\n",
		"ipv6":                header + "    ports:\n      - \"[::]:8443:8443\"\n",
		"4-space file":        "services:\n    hub:\n        ports:\n            - 8443:8443\n",
		"3-space indent":      "services:\n  hub:\n   ports:\n      - 8443:8443\n",
		"ports too deep":      header + "      ports:\n        - 8443:8443\n",
		"flow service":        "services:\n  hub: {ports: [\"8443:8443\"]}\n",
		"flow services":       "services: {hub: {ports: [\"8443:8443\"]}}\n",
		"merge key":           "services:\n  hub:\n    <<: *base\n",
		"extends":             header + "    extends:\n      service: x\n",
		"tab indent":          "services:\n  hub:\n\tports:\n",
		"key outside service": "services:\n    image: a\n",
	}
	for name, in := range cases {
		if _, err := parseCompose(in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseComposeFlagsHostNamespaces(t *testing.T) {
	for _, key := range []string{"network_mode", "pid", "ipc"} {
		for _, v := range []string{"host", "\"host\"", "host # why"} {
			cf, err := parseCompose(header + "    " + key + ": " + v + "\n")
			if err != nil || len(cf.hostModes) != 1 {
				t.Errorf("%s: %s: hostModes=%v err=%v", key, v, cf.hostModes, err)
			}
		}
	}
	if cf, _ := parseCompose(header + "    network_mode: bridge\n"); len(cf.hostModes) != 0 {
		t.Error("bridge flagged as host")
	}
}
