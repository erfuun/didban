//go:build nojournal

package journal

import "errors"

// Available reports whether this binary can run journalctl.
const Available = false

// ErrUnavailable is returned by New in this build.
var ErrUnavailable = errors.New("this agent was built with the nojournal tag: journald access is not compiled in")

func defaultRunner() (runFunc, error) { return nil, ErrUnavailable }
