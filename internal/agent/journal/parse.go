package journal

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"didban/internal/agentapi"
)

const truncatedMarker = " … [truncated]"

// entry is the part of `journalctl -o json` that is read.
type entry struct {
	Message  json.RawMessage `json:"MESSAGE"`
	Priority json.RawMessage `json:"PRIORITY"`
	Realtime string          `json:"__REALTIME_TIMESTAMP"`
}

// parseEntry converts one JSON line. A line it cannot use returns false.
func parseEntry(line []byte) (agentapi.LogLine, bool) {
	var e entry
	if err := json.Unmarshal(line, &e); err != nil {
		return agentapi.LogLine{}, false
	}
	us, err := strconv.ParseInt(e.Realtime, 10, 64)
	if err != nil || us <= 0 {
		return agentapi.LogLine{}, false
	}
	l := agentapi.LogLine{Time: time.UnixMicro(us).UTC(), Stream: "stdout", Text: message(e.Message)}
	if len(l.Text) > agentapi.MaxLineText {
		l.Text = cutAtRune(l.Text, agentapi.MaxLineText-len(truncatedMarker)) + truncatedMarker
	}
	prio := priority(e.Priority)
	switch {
	case prio <= 3:
		l.Level, l.Stream = "error", "stderr"
	case prio == 4:
		l.Level = "warning"
	case prio <= 6:
		l.Level = "info"
	default:
		l.Level = "debug"
	}
	return l, true
}

// message reads MESSAGE, which journalctl prints as a string, or as an array of
// byte values when the text is not valid UTF-8.
func message(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var b []byte
	var nums []int
	if json.Unmarshal(raw, &nums) == nil {
		for _, n := range nums {
			b = append(b, byte(n))
		}
		return strings.ToValidUTF8(string(b), "�")
	}
	return ""
}

// priority reads PRIORITY, a string such as "3". An absent or odd value is
// "informational".
func priority(raw json.RawMessage) int {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 0 && n <= 7 {
			return n
		}
	}
	return 6
}

func cutAtRune(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// trimNL drops the line ending.
func trimNL(b []byte) []byte { return bytes.TrimRight(b, "\r\n") }
