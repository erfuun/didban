package agentapi

import "strings"

// BackupUnitPrefixes start the names of the database host's backup units
// (spec §7.4). The agent matches them with a trailing "*"; the hub uses them
// to pick the backup panel's rows out of the unit list.
var BackupUnitPrefixes = []string{"afraz-pgbackrest-", "afraz-backup-"}

// IsBackupUnit reports whether name is one of the backup units.
func IsBackupUnit(name string) bool {
	for _, p := range BackupUnitPrefixes {
		if strings.HasPrefix(name, p) {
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
