package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"didban/internal/hub/store"
)

func TestRequireBearer(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC)
	plain, hash, err := NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "dbn_") {
		t.Fatalf("token %q missing dbn_ prefix", plain)
	}
	if _, err := st.CreateAPIToken(context.Background(), "mcp-client", hash, now); err != nil {
		t.Fatal(err)
	}

	var gotName string
	h := RequireBearer(st, func() time.Time { return now.Add(time.Minute) })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok, ok := APITokenFrom(r.Context())
		if !ok {
			t.Error("missing token in context")
		}
		gotName = tok.Name
		w.WriteHeader(http.StatusOK)
	}))

	cases := []struct {
		name   string
		header string
		status int
	}{
		{"missing", "", http.StatusUnauthorized},
		{"wrong scheme", "Basic dXNlcjpwYXNz", http.StatusUnauthorized},
		{"malformed", "Bearer not-a-token", http.StatusUnauthorized},
		{"unknown", "Bearer dbn_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", http.StatusUnauthorized},
		{"valid", "Bearer " + plain, http.StatusOK},
		{"case insensitive scheme", "bearer " + plain, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("missing WWW-Authenticate header on 401")
			}
		})
	}
	if gotName != "mcp-client" {
		t.Fatalf("token name = %q, want mcp-client", gotName)
	}
}
