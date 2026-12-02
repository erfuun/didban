package alert

import (
	"fmt"
	"strings"
	"time"

	"didban/internal/hub/telegram"
)

// item is one line of a message.
type item struct {
	title string
	link  string // a path on the hub
	sev   Severity
}

func (m item) line(base string) string {
	t := telegram.Escape(m.title)
	if base == "" || m.link == "" {
		return "• " + t
	}
	return fmt.Sprintf(`• <a href="%s">%s</a>`, telegram.Escape(strings.TrimRight(base, "/")+m.link), t)
}

// batch is everything one message reports.
type batch struct {
	fires, repeats, recoveries, events []item
}

func (b batch) empty() bool {
	return len(b.fires)+len(b.repeats)+len(b.recoveries)+len(b.events) == 0
}

// format builds the message. Alerts that fire at the same time share one
// message, and each line names what broke and links to the view of it. Log
// text never goes in: only titles and counts.
func (b batch) format(base string) string {
	var parts []string
	section := func(head string, items []item) {
		if len(items) == 0 {
			return
		}
		lines := make([]string, 0, len(items)+1)
		lines = append(lines, head)
		for _, it := range items {
			lines = append(lines, it.line(base))
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	section(fmt.Sprintf("%s <b>%s</b>", severityIcon(b.fires), plural(len(b.fires), "alert firing", "alerts firing")), b.fires)
	section("🆕 <b>New</b>", b.events)
	section("🔁 <b>Still firing</b>", b.repeats)
	section("✅ <b>Recovered</b>", b.recoveries)
	return strings.Join(parts, "\n\n")
}

// severityIcon is red when anything critical is in the list, else orange.
func severityIcon(items []item) string {
	for _, it := range items {
		if it.sev == Critical {
			return "🔴"
		}
	}
	return "🟠"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
