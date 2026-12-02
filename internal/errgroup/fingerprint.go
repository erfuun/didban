// Package errgroup derives stable fingerprints for error events so that
// repeated occurrences of the same failure collapse into one group.
package errgroup

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"didban/internal/logs"
)

const (
	maxTitleRunes   = 200
	maxMessageRunes = 120
	truncatedSuffix = " … [truncated]" // appended by the assembler to over-long lines
	tracebackHeader = "Traceback (most recent call last):"
)

// Fingerprint identifies a group of equivalent error events.
type Fingerprint struct {
	Key   string // first 16 hex characters of SHA-1 over the key input
	Title string // human-readable, at most 200 runes
}

// Options tunes grouping per deployment.
type Options struct {
	AppRoots       []string // filesystem prefixes that mark application code in tracebacks
	GroupAccess500 []string // projects whose plain HTTP 500 access lines are grouped
}

var (
	frameRE = regexp.MustCompile(`^\s+File "([^"]+)", line \d+, in (\S+)`)
	excRE   = regexp.MustCompile(`^([A-Za-z_][\w.]*)(?::\s?(.*))?$`)

	uuidRE   = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	quotedRE = regexp.MustCompile(`'[^']*'|"[^"]*"`)
	hexRE    = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	numberRE = regexp.MustCompile(`\b\d+\b`)

	// nginxPrefixRE is the "pid#tid: *connection " prefix of nginx error
	// messages; the connection part is absent outside requests.
	nginxPrefixRE = regexp.MustCompile(`^\d+#\d+: (?:\*\d+ )?`)
)

// NormalizeMessage replaces volatile values (ids, quoted strings, numbers)
// with placeholders so equivalent messages compare equal.
func NormalizeMessage(s string) string {
	s = uuidRE.ReplaceAllString(s, "<uuid>")
	s = quotedRE.ReplaceAllString(s, "<s>")
	s = hexRE.ReplaceAllString(s, "<hex>")
	return numberRE.ReplaceAllString(s, "<n>")
}

// NormalizePath drops the query string and normalises each path segment.
func NormalizePath(p string) string {
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = NormalizeMessage(s)
	}
	return strings.Join(segs, "/")
}

// Compute fingerprints an error event. It returns false for non-error events
// and for plain HTTP 500 access lines of projects not in GroupAccess500.
func Compute(project string, ev logs.Event, opt Options) (Fingerprint, bool) {
	if !ev.Level.IsError() || len(ev.Lines) == 0 {
		return Fingerprint{}, false
	}
	text := ev.Text()

	if strings.Contains(text, tracebackHeader) {
		if fp, ok := tracebackFingerprint(project, ev.Lines, opt.AppRoots); ok {
			return fp, true
		}
	}
	format, _, logger, msg, parsed := logs.StartFields(ev.Lines[0])
	if !parsed {
		msg = ev.Lines[0]
	}
	if format == logs.FormatNginxError {
		msg = nginxPrefixRE.ReplaceAllString(msg, "")
	}
	if strings.Contains(msg, "WORKER TIMEOUT") {
		return build(project+"|worker-timeout", "Gunicorn worker timeout"), true
	}
	if ev.Format == logs.FormatAccess {
		if method, path, status, ok := logs.ParseAccess(ev.Lines[0]); ok && status >= 500 {
			if status == 500 && !contains(opt.GroupAccess500, project) {
				return Fingerprint{}, false
			}
			np := NormalizePath(path)
			return build(fmt.Sprintf("%s|http|%d|%s|%s", project, status, method, np),
				fmt.Sprintf("HTTP %d %s %s", status, method, np)), true
		}
	}
	// Celery process names (ForkPoolWorker-N) vary per worker, so they must not
	// split a group.
	source := logger
	if source == "" || ev.Format == logs.FormatCelery {
		source = ev.Format.String()
	}
	norm := NormalizeMessage(msg)
	return build(project+"|msg|"+source+"|"+norm, norm), true
}

func build(keyInput, title string) Fingerprint {
	sum := sha1.Sum([]byte(keyInput))
	return Fingerprint{Key: hex.EncodeToString(sum[:])[:16], Title: truncateRunes(title, maxTitleRunes)}
}

type frame struct{ path, fn string }

// tracebackFingerprint uses the last traceback block of the event. It returns
// false when no frame or exception line can be recovered.
func tracebackFingerprint(project string, lines []string, roots []string) (Fingerprint, bool) {
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == tracebackHeader {
			start = i
		}
	}
	if start < 0 {
		return Fingerprint{}, false
	}
	var frames []frame
	lastFrame := -1
	for i := start + 1; i < len(lines); i++ {
		if m := frameRE.FindStringSubmatch(lines[i]); m != nil {
			frames = append(frames, frame{m[1], m[2]})
			lastFrame = i
		}
	}
	if len(frames) == 0 {
		return Fingerprint{}, false
	}
	excType, excMsg, ok := exceptionLine(lines[lastFrame+1:])
	if !ok {
		return Fingerprint{}, false
	}

	module, fn := pickFrame(frames, roots)
	keyInput := fmt.Sprintf("%s|py|%s|%s:%s", project, excType, module, fn)
	where := fmt.Sprintf("(%s:%s)", module, fn)
	title := excType
	if msg := truncateRunes(excMsg, maxMessageRunes); msg != "" {
		title += ": " + msg
	}
	return build(keyInput, title+" "+where), true
}

// exceptionLine returns the first non-indented line after the final frame,
// skipping the assembler's truncation marker. Later non-indented lines belong
// to a multi-line message (for example a database DETAIL line).
func exceptionLine(lines []string) (typ, msg string, ok bool) {
	for _, l := range lines {
		if strings.TrimSpace(l) == "" || l[0] == ' ' || l[0] == '\t' || isTruncationMarker(l) {
			continue
		}
		m := excRE.FindStringSubmatch(l)
		if m == nil {
			return "", "", false
		}
		return m[1], strings.TrimSuffix(m[2], truncatedSuffix), true
	}
	return "", "", false
}

func isTruncationMarker(l string) bool {
	return strings.HasPrefix(l, "…") && strings.HasSuffix(l, "more lines truncated")
}

// pickFrame selects the innermost application frame, or the innermost frame
// overall when none belongs to application code.
func pickFrame(frames []frame, roots []string) (module, fn string) {
	for i := len(frames) - 1; i >= 0; i-- {
		f := frames[i]
		if strings.Contains(f.path, "/site-packages/") || strings.Contains(f.path, "/.venv/") {
			continue
		}
		for _, root := range roots {
			if rel, ok := trimRoot(f.path, root); ok {
				return moduleName(rel), f.fn
			}
		}
	}
	f := frames[len(frames)-1]
	p := f.path
	if i := strings.LastIndex(p, "/site-packages/"); i >= 0 {
		p = p[i+len("/site-packages/"):]
	}
	return moduleName(p), f.fn
}

// trimRoot strips root from path only at a path boundary, with or without a
// trailing slash on root.
func trimRoot(path, root string) (string, bool) {
	root = strings.TrimRight(root, "/")
	if root == "" || !strings.HasPrefix(path, root+"/") {
		return "", false
	}
	return path[len(root)+1:], true
}

func moduleName(p string) string {
	p = strings.TrimSuffix(p, ".py")
	return strings.TrimLeft(strings.ReplaceAll(p, "/", "."), ".")
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
