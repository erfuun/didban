//go:build noexec

package dockerexec

import "testing"

func TestNoExecBuildCannotRun(t *testing.T) {
	if Available {
		t.Fatal("Available must be false")
	}
	if _, err := New(); err == nil {
		t.Fatal("New must fail in a noexec build")
	}
}
