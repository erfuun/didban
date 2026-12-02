package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"didban/internal/hub/auth"
	"didban/internal/hub/store"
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

func TestUserSetPasswordStoresVerifiableHash(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	code := runUser([]string{"set-password", "-data", dir}, strings.NewReader("a long enough pass\r\n"), &out, &errb)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	st, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hash, err := st.AdminPasswordHash(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := auth.VerifyPassword("a long enough pass", hash); err != nil || !ok {
		t.Fatalf("stored hash does not verify: ok=%v err=%v", ok, err)
	}
	if strings.Contains(out.String()+errb.String(), "a long enough pass") {
		t.Fatal("password echoed")
	}
}

func TestUserSetPasswordRejectsShortAndUsage(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := runUser([]string{"set-password", "-data", dir}, strings.NewReader("short\n"), &out, &errb); code != 1 {
		t.Fatalf("short password exit %d, want 1", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "didban.db")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("database must not be created for a rejected password: %v", err)
	}
	if code := runUser([]string{"set-password"}, strings.NewReader(""), &out, &errb); code != 2 {
		t.Fatalf("missing -data exit %d, want 2", code)
	}
	if code := runUser(nil, strings.NewReader(""), &out, &errb); code != 2 {
		t.Fatalf("no subcommand exit %d, want 2", code)
	}
}

func TestKeysAddAgentCommand(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer
	if code := cmdKeys([]string{"init", "-out", dir, "-hub-ip", "192.168.51.33", "-agent", "risweb"}, &out, &errb); code != 0 {
		t.Fatalf("init: %d %s", code, errb.String())
	}
	out.Reset()
	if code := cmdKeys([]string{"add-agent", "-dir", dir, "-agent", "risdb=10.0.200.42"}, &out, &errb); code != 0 {
		t.Fatalf("add-agent: %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "agent-risdb.crt") {
		t.Errorf("out = %q", out.String())
	}
	for _, f := range []string{"agent-risdb.crt", "agent-risdb.key"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	errb.Reset()
	if code := cmdKeys([]string{"add-agent", "-dir", dir, "-agent", "risdb"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "refusing to overwrite") {
		t.Errorf("repeat: %d %q", code, errb.String())
	}
	for _, args := range [][]string{
		{"add-agent"}, {"add-agent", "-dir", dir}, {"add-agent", "-agent", "x"},
		{"add-agent", "-dir", dir, "-agent", "a", "-agent", "b"}, {"add-agent", "-dir", dir, "-agent", "x=nope"},
	} {
		if code := cmdKeys(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
