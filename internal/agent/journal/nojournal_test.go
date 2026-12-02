//go:build nojournal

package journal

import "testing"

func TestNoJournalBuildCannotRun(t *testing.T) {
	if Available {
		t.Fatal("Available must be false")
	}
	if _, err := New(nil); err == nil {
		t.Fatal("New must fail in a nojournal build")
	}
}
