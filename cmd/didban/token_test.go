package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"didban/internal/hub/auth"
	"didban/internal/hub/store"
)

func TestTokenCLILifecycle(t *testing.T) {
	dir := t.TempDir()
	var out, errb bytes.Buffer

	if code := run([]string{"token", "create", "-data", dir, "-name", "claude"}, &out, &errb); code != 0 {
		t.Fatalf("create exit %d: %s", code, errb.String())
	}
	plain := strings.TrimSpace(out.String())
	hash, ok := auth.ParseBearerToken("Bearer " + plain)
	if !ok {
		t.Fatalf("created token %q is not a valid bearer token", plain)
	}

	// Duplicate name fails.
	out.Reset()
	errb.Reset()
	if code := run([]string{"token", "create", "-data", dir, "-name", "claude"}, &out, &errb); code != 1 {
		t.Fatalf("duplicate create exit %d, want 1", code)
	}

	// Token authenticates against the store.
	st, err := store.Open(store.DefaultPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	tok, err := st.TouchAPIToken(context.Background(), hash, time.Now().UTC())
	if err != nil || tok.Name != "claude" {
		t.Fatalf("touch: tok=%+v err=%v", tok, err)
	}
	_ = st.Close()

	// List shows the token.
	out.Reset()
	errb.Reset()
	if code := run([]string{"token", "list", "-data", dir}, &out, &errb); code != 0 {
		t.Fatalf("list exit %d: %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "claude") {
		t.Fatalf("list output missing claude: %q", out.String())
	}

	// Revoke removes it.
	out.Reset()
	errb.Reset()
	if code := run([]string{"token", "revoke", "-data", dir, "-name", "claude"}, &out, &errb); code != 0 {
		t.Fatalf("revoke exit %d: %s", code, errb.String())
	}
	if code := run([]string{"token", "revoke", "-data", dir, "-name", "claude"}, &out, &errb); code != 1 {
		t.Fatalf("second revoke exit %d, want 1", code)
	}
}

func TestTokenCLIUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"token"},
		{"token", "bogus"},
		{"token", "create"},
		{"token", "create", "-data", "x"},
		{"token", "list"},
		{"token", "revoke", "-data", "x"},
	} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}
