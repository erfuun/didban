//go:build noexec

// Package dockerexec is the build with command execution compiled out: it
// contains no code that can start a process in a container.
package dockerexec

import (
	"context"
	"errors"
	"io"
)

// Available reports whether this binary can run commands in containers.
const Available = false

// ErrUnavailable is returned by every function of this build.
var ErrUnavailable = errors.New("this agent was built with the noexec tag: command execution is not compiled in")

// Runner has no methods that start anything.
type Runner struct{}

// New always fails.
func New() (*Runner, error) { return nil, ErrUnavailable }

// Run always fails.
func (*Runner) Run(context.Context, string, string, []string, int) (int, string, error) {
	return 0, "", ErrUnavailable
}

// Stream always fails.
func (*Runner) Stream(context.Context, string, string, []string, io.Writer) (int, error) {
	return 0, ErrUnavailable
}

// Restart always fails.
func (*Runner) Restart(context.Context, string, string) error { return ErrUnavailable }
