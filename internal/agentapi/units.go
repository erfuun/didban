package agentapi

import (
	"path"
	"strings"
)

// MatchUnitPatterns reports whether name matches any systemd-style glob pattern.
func MatchUnitPatterns(name string, patterns []string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

// UnitLabel turns a service unit name into the value used as its log label:
// lower case, no ".service", and only letters, digits, "_", "." and "-", at
// most 63 characters. The agent labels journald streams with it and the hub
// uses it to find a unit's logs.
func UnitLabel(unit string) string {
	s := strings.ToLower(strings.TrimSuffix(unit, ".service"))
	b := []byte(s)
	for i, c := range b {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.' || c == '-') {
			b[i] = '-'
		}
	}
	s = string(b)
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}
