// Package logs turns raw container log lines into classified, multi-line
// events. It is pure parsing: no I/O and no query language of any kind.
package logs

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Level is a normalised log severity.
type Level int

const (
	Unknown Level = iota
	Debug
	Info
	Warning
	Error
	Critical
)

var levelNames = [...]string{"unknown", "debug", "info", "warning", "error", "critical"}

func (l Level) String() string {
	if l < 0 || int(l) >= len(levelNames) {
		return levelNames[0]
	}
	return levelNames[l]
}

// IsError reports whether the level is Error or Critical.
func (l Level) IsError() bool { return l == Error || l == Critical }

// ParseLevel maps a Python-style level name (any case) to a Level.
func ParseLevel(s string) (Level, bool) {
	switch strings.ToLower(s) {
	case "debug":
		return Debug, true
	case "info":
		return Info, true
	case "warning":
		return Warning, true
	case "error":
		return Error, true
	case "critical":
		return Critical, true
	}
	return Unknown, false
}

// Format identifies which known log layout a start line matched.
type Format int

const (
	FormatNone Format = iota
	FormatDjango
	FormatGunicorn
	FormatCelery
	FormatAccess
	FormatNginxError
)

// acceptsContinuation reports whether unmatched lines belong to an open
// event of this format (Python tracebacks); access and nginx lines are single.
func (f Format) acceptsContinuation() bool {
	return f == FormatDjango || f == FormatGunicorn || f == FormatCelery
}

// Event is one logical log entry, possibly spanning several physical lines.
type Event struct {
	Time      time.Time // Docker timestamp of the first line
	Stream    string
	Lines     []string
	Level     Level
	Format    Format
	Truncated bool
}

// Text joins the event lines with newlines.
func (e Event) Text() string { return strings.Join(e.Lines, "\n") }

// Start patterns, anchored; the first match wins (see StartFields).
var (
	djangoRE     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2},\d{3} (DEBUG|INFO|WARNING|ERROR|CRITICAL) (\S+) (.*)$`)
	gunicornRE   = regexp.MustCompile(`^\[\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} [+-]\d{4}\] \[\d+\] \[(DEBUG|INFO|WARNING|ERROR|CRITICAL)\] (.*)$`)
	celeryRE     = regexp.MustCompile(`^\[\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2},\d{3}: (DEBUG|INFO|WARNING|ERROR|CRITICAL)/([^\]]+)\] (.*)$`)
	accessRE     = regexp.MustCompile(`^\S+ \S+ \S+ \[[^\]]+\] "((\S+) (\S+)[^"]*)" (\d{3}) `)
	nginxErrorRE = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} \[(debug|info|notice|warn|error|crit|alert|emerg)\] (.*)$`)
)

func nginxLevel(s string) Level {
	switch s {
	case "warn":
		return Warning
	case "error":
		return Error
	case "crit", "alert", "emerg":
		return Critical
	}
	return Info
}

func accessLevel(status int) Level {
	if status >= 500 {
		return Error
	}
	return Info
}

// StartFields classifies a start line and extracts its parts. logger is the
// Django logger name or the Celery process name (empty otherwise); message is
// the text after the header, or the request line for access logs.
func StartFields(text string) (f Format, lvl Level, logger, message string, ok bool) {
	if m := djangoRE.FindStringSubmatch(text); m != nil {
		lvl, _ = ParseLevel(m[1])
		return FormatDjango, lvl, m[2], m[3], true
	}
	if m := gunicornRE.FindStringSubmatch(text); m != nil {
		lvl, _ = ParseLevel(m[1])
		return FormatGunicorn, lvl, "", m[2], true
	}
	if m := celeryRE.FindStringSubmatch(text); m != nil {
		lvl, _ = ParseLevel(m[1])
		return FormatCelery, lvl, m[2], m[3], true
	}
	if m := accessRE.FindStringSubmatch(text); m != nil {
		status, _ := strconv.Atoi(m[4])
		return FormatAccess, accessLevel(status), "", m[1], true
	}
	if m := nginxErrorRE.FindStringSubmatch(text); m != nil {
		return FormatNginxError, nginxLevel(m[1]), "", m[2], true
	}
	return FormatNone, Unknown, "", "", false
}

// Classify returns the format and level of a line and whether it starts an event.
func Classify(text string) (Format, Level, bool) {
	f, l, _, _, ok := StartFields(text)
	return f, l, ok
}

// ParseAccess extracts method, path and status from an access-log line.
func ParseAccess(text string) (method, path string, status int, ok bool) {
	m := accessRE.FindStringSubmatch(text)
	if m == nil {
		return "", "", 0, false
	}
	status, _ = strconv.Atoi(m[4])
	return m[2], m[3], status, true
}

var formatNames = [...]string{"none", "django", "gunicorn", "celery", "access", "nginx-error"}

func (f Format) String() string {
	if f < 0 || int(f) >= len(formatNames) {
		return formatNames[0]
	}
	return formatNames[f]
}
