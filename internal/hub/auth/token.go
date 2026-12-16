package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"didban/internal/hub/store"
)

const apiTokenPrefix = "dbn_"

// TokenStore is the subset of store.Store needed to authenticate bearer tokens.
type TokenStore interface {
	TouchAPIToken(ctx context.Context, tokenHash []byte, now time.Time) (store.APIToken, error)
}

type apiTokenKey struct{}

// APITokenFrom returns the API token that RequireBearer placed in ctx.
func APITokenFrom(ctx context.Context) (store.APIToken, bool) {
	t, ok := ctx.Value(apiTokenKey{}).(store.APIToken)
	return t, ok
}

// NewAPIToken generates a random bearer token with the "dbn_" prefix and
// returns the plaintext token (to show once) along with its SHA-256 hash.
func NewAPIToken() (plaintext string, hash []byte, err error) {
	raw, enc, err := randomB64()
	if err != nil {
		return "", nil, err
	}
	return apiTokenPrefix + enc, hashToken(raw), nil
}

// ParseBearerToken extracts a "Bearer dbn_..." token from an Authorization
// header and returns its SHA-256 hash.
func ParseBearerToken(header string) ([]byte, bool) {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return nil, false
	}
	tok := strings.TrimSpace(rest)
	enc, ok := strings.CutPrefix(tok, apiTokenPrefix)
	if !ok {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil || len(raw) != tokenBytes {
		return nil, false
	}
	return hashToken(raw), true
}

// RequireBearer admits only requests carrying a valid API bearer token.
func RequireBearer(ts TokenStore, now func() time.Time) func(http.Handler) http.Handler {
	if now == nil {
		now = time.Now
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h, ok := ParseBearerToken(r.Header.Get("Authorization"))
			if !ok {
				w.Header().Set("WWW-Authenticate", `Bearer realm="didban"`)
				writeError(w, http.StatusUnauthorized, "unauthenticated")
				return
			}
			tok, err := ts.TouchAPIToken(r.Context(), h, now())
			if errors.Is(err, store.ErrNotFound) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="didban"`)
				writeError(w, http.StatusUnauthorized, "unauthenticated")
				return
			}
			if err != nil {
				log.Printf("auth: touch api token: %v", err)
				writeError(w, http.StatusInternalServerError, "internal")
				return
			}
			ctx := context.WithValue(r.Context(), apiTokenKey{}, tok)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
