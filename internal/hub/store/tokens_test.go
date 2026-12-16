package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAPITokensLifecycle(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	hash := []byte("0123456789abcdef0123456789abcdef")

	if _, err := st.CreateAPIToken(ctx, "  ", hash, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank name err = %v, want ErrInvalid", err)
	}
	if _, err := st.CreateAPIToken(ctx, "agent", nil, t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty hash err = %v, want ErrInvalid", err)
	}

	tok, err := st.CreateAPIToken(ctx, "claude", hash, t0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tok.Name != "claude" || !tok.CreatedAt.Equal(t0) || !tok.LastUsed.IsZero() {
		t.Fatalf("unexpected token: %+v", tok)
	}

	if _, err := st.CreateAPIToken(ctx, "claude", []byte("fedcba9876543210fedcba9876543210"), t0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate name err = %v, want ErrInvalid", err)
	}

	t1 := t0.Add(5 * time.Minute)
	touched, err := st.TouchAPIToken(ctx, hash, t1)
	if err != nil {
		t.Fatalf("touch: %v", err)
	}
	if touched.Name != "claude" || !touched.LastUsed.Equal(t1) {
		t.Fatalf("touched = %+v", touched)
	}

	if _, err := st.TouchAPIToken(ctx, []byte("unknown"), t1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown hash err = %v, want ErrNotFound", err)
	}

	list, err := st.ListAPITokens(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Name != "claude" || !list[0].LastUsed.Equal(t1) {
		t.Fatalf("list = %+v", list)
	}

	if err := st.DeleteAPIToken(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing err = %v, want ErrNotFound", err)
	}
	if err := st.DeleteAPIToken(ctx, "claude"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := st.TouchAPIToken(ctx, hash, t1.Add(time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("touch after delete err = %v, want ErrNotFound", err)
	}
}
