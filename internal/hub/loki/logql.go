package loki

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"didban/internal/logs"
)

// ErrInvalidQuery is wrapped by every rejection of a LogQuery.
var ErrInvalidQuery = errors.New("invalid log query")

const (
	defaultLimit = 500
	maxLimit     = 5000
	maxRange     = 168 * time.Hour
	maxTextRunes = 200
	maxServices  = 50
)

var labelValueRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,62}$`)

// LogQuery describes a log search. The browser never supplies LogQL; every
// field is validated before it reaches the query string.
type LogQuery struct {
	Host, Project, Container string
	Services                 []string
	Levels                   []string
	Text                     string
	Regex                    bool
	From, To                 time.Time
	Limit                    int
	Forward                  bool
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidQuery, fmt.Sprintf(format, args...))
}

func checkLabelValue(name, v string) error {
	if !labelValueRe.MatchString(v) {
		return invalid("%s has an unsupported value", name)
	}
	return nil
}

// effectiveLimit applies the default and the upper bound.
func effectiveLimit(n int) (int, error) {
	switch {
	case n == 0:
		return defaultLimit, nil
	case n < 0 || n > maxLimit:
		return 0, invalid("limit must be between 1 and %d", maxLimit)
	}
	return n, nil
}

// levelFilter returns the requested levels de-duplicated in severity order.
// "unknown" is deliberately not filterable.
func levelFilter(levels []string) ([]string, error) {
	want := map[string]bool{}
	for _, name := range levels {
		known := false
		for l := logs.Debug; l <= logs.Critical; l++ {
			if l.String() == name {
				known = true
				break
			}
		}
		if !known {
			return nil, invalid("unsupported level")
		}
		want[name] = true
	}
	var out []string
	for l := logs.Debug; l <= logs.Critical; l++ {
		if want[l.String()] {
			out = append(out, l.String())
		}
	}
	return out, nil
}

// BuildLogQL turns a LogQuery into a LogQL expression. All user-controlled
// text is emitted through strconv.Quote, whose escaping matches the string
// unquoting of Loki's lexer.
func BuildLogQL(q LogQuery) (string, error) {
	if q.Host == "" {
		return "", invalid("host is required")
	}
	if err := checkLabelValue("host", q.Host); err != nil {
		return "", err
	}
	if q.From.IsZero() || q.To.IsZero() {
		return "", invalid("from and to are required")
	}
	if d := q.To.Sub(q.From); d <= 0 || d > maxRange {
		return "", invalid("range must be positive and at most %s", maxRange)
	}
	if _, err := effectiveLimit(q.Limit); err != nil {
		return "", err
	}

	sel := []string{"host=" + strconv.Quote(q.Host)}
	if q.Project != "" {
		if err := checkLabelValue("project", q.Project); err != nil {
			return "", err
		}
		sel = append(sel, "project="+strconv.Quote(q.Project))
	}
	if q.Container != "" {
		if err := checkLabelValue("container", q.Container); err != nil {
			return "", err
		}
		sel = append(sel, "container="+strconv.Quote(q.Container))
	}
	if len(q.Services) > maxServices {
		return "", invalid("at most %d services", maxServices)
	}
	if len(q.Services) > 0 {
		seen := map[string]bool{}
		var parts []string
		for _, s := range q.Services {
			if err := checkLabelValue("service", s); err != nil {
				return "", err
			}
			if !seen[s] {
				seen[s] = true
				parts = append(parts, regexp.QuoteMeta(s))
			}
		}
		// QuoteMeta output contains backslashes; Quote escapes them again for
		// the LogQL string layer.
		sel = append(sel, "service=~"+strconv.Quote(strings.Join(parts, "|")))
	}
	expr := "{" + strings.Join(sel, ",") + "}"

	levels, err := levelFilter(q.Levels)
	if err != nil {
		return "", err
	}
	if len(levels) > 0 {
		expr += " | level=~" + strconv.Quote(strings.Join(levels, "|"))
	}

	if q.Text != "" {
		if !utf8.ValidString(q.Text) || strings.ContainsRune(q.Text, 0) {
			return "", invalid("text contains unsupported characters")
		}
		if utf8.RuneCountInString(q.Text) > maxTextRunes {
			return "", invalid("text is longer than %d characters", maxTextRunes)
		}
		op := "|="
		if q.Regex {
			if _, err := regexp.Compile(q.Text); err != nil {
				return "", invalid("text is not a valid regular expression")
			}
			op = "|~"
		}
		expr += " " + op + " " + strconv.Quote(q.Text)
	}
	return expr, nil
}

// sortResults orders results by time in the requested direction.
func sortResults(rs []Result, forward bool) {
	sort.SliceStable(rs, func(i, j int) bool {
		if forward {
			return rs[i].Time.Before(rs[j].Time)
		}
		return rs[i].Time.After(rs[j].Time)
	})
}
