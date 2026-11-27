package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if strings.TrimSpace(out.String()) != version {
		t.Errorf("out = %q", out.String())
	}
}

func TestRunUnknownCommandExits2(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errb.String(), "usage:") || out.Len() != 0 {
		t.Errorf("stdout=%q stderr=%q", out.String(), errb.String())
	}
}

func TestKeysInitCreatesFiles(t *testing.T) {
	dir := t.TempDir() + "/pki"
	var out, errb bytes.Buffer
	args := []string{"keys", "init", "-out", dir, "-hub-ip", "192.168.51.33", "-agent", "risweb", "-agent", "risdb=10.0.200.42"}
	if code := run(args, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if code := run(args, &out, &errb); code != 1 {
		t.Fatalf("second run exit %d, want 1 (no overwrite)", code)
	}
}

func TestKeysInitUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"keys"},
		{"keys", "bogus"},
		{"keys", "init"},
		{"keys", "init", "-out", "x", "-hub-ip", "nope"},
		{"keys", "init", "-out", "x", "-hub-ip", "192.168.51.33", "-agent", "a=notip"},
	} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
