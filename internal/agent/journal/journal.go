// Package journal serves systemd units' journal entries as log streams. It
// reads them by running journalctl with an argument list built here: only a
// unit name that the agent itself discovered, a timestamp it formats and fixed
// flags ever reach the command line. The spawning code is compiled out by the
// nojournal build tag.
package journal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"didban/internal/agentapi"
)

// StreamPrefix starts the ID of every journald stream. Docker container names
// cannot contain a colon, so the prefix never collides with one.
const StreamPrefix = "unit:"

// unitRE is the shape of a unit name this package will hand to journalctl:
// it starts with an alphanumeric (never a dash, so it cannot look like an
// option) and is a service unit.
var unitRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:-]{0,120}\.service$`)

// Lister lists the units whose logs are offered.
type Lister interface {
	Units(ctx context.Context) ([]agentapi.Unit, error)
}

// Source offers one log stream per service unit.
type Source struct {
	Units Lister
	// Bin is the journalctl binary; empty means "journalctl".
	Bin string
	run runFunc
}

// New returns a Source, or an error in a nojournal build.
func New(units Lister) (*Source, error) {
	run, err := defaultRunner()
	if err != nil {
		return nil, err
	}
	return &Source{Units: units, run: run}, nil
}

// Owns reports whether id is a journald stream.
func Owns(id string) bool { return strings.HasPrefix(id, StreamPrefix) }

// Streams lists the service units as streams. They are always "running": a
// unit that is inactive between timer runs still has entries to collect.
func (s *Source) Streams(ctx context.Context) ([]agentapi.Stream, error) {
	units, err := s.Units.Units(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.Stream, 0, len(units))
	for _, u := range units {
		if u.Kind != "service" || !unitRE.MatchString(u.Name) {
			continue
		}
		label := Label(u.Name)
		out = append(out, agentapi.Stream{
			ID: StreamPrefix + u.Name, Service: label, Container: label,
			Running: true, Source: "journald", Unit: u.Name,
		})
	}
	return out, nil
}

// Label turns a unit name into a value the hub accepts as a log label:
// lower case, no ".service", and only letters, digits, "_", "." and "-".
func Label(unit string) string {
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

// args builds the journalctl argument list. Every value is attached to its
// flag with "=", so none can be read as a separate option.
func args(unit string, since time.Time, follow bool) []string {
	a := []string{
		"--no-pager", "--quiet", "--output=json",
		// Asks journalctl to leave out the other user fields (command lines,
		// paths, environment). It still prints its own bookkeeping fields, so
		// the parser is what limits what leaves the host: it reads only the
		// timestamp, MESSAGE and PRIORITY.
		"--output-fields=MESSAGE,PRIORITY",
		"--unit=" + unit,
		"--since=" + since.UTC().Format("2006-01-02 15:04:05.000000") + " UTC",
	}
	if follow {
		a = append(a, "--follow")
	}
	return a
}

// ErrBadStream is returned for a stream ID that is not a valid journald stream.
var ErrBadStream = errors.New("not a journald stream")

// Logs streams the unit's entries from since (inclusive). Both channels are
// closed when the stream ends; the error channel then holds at most one error.
func (s *Source) Logs(ctx context.Context, id string, since time.Time, follow bool) (<-chan agentapi.LogLine, <-chan error) {
	lines := make(chan agentapi.LogLine, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(errs)
		defer close(lines)
		unit := strings.TrimPrefix(id, StreamPrefix)
		if !Owns(id) || !unitRE.MatchString(unit) {
			errs <- ErrBadStream
			return
		}
		bin := s.Bin
		if bin == "" {
			bin = "journalctl"
		}
		if err := s.run(ctx, bin, args(unit, since, follow), lines); err != nil && ctx.Err() == nil {
			errs <- fmt.Errorf("journalctl: %w", err)
		}
	}()
	return lines, errs
}

type runFunc func(ctx context.Context, bin string, args []string, out chan<- agentapi.LogLine) error
