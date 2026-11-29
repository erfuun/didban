package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"

	"didban/internal/hub/store"
)

// Require admits only requests with a live session. Requests other than GET and
// HEAD must also carry the session's CSRF token in X-CSRF-Token.
func (m *Manager) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, ok := tokenFromRequest(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		sess, err := m.Store.TouchSession(r.Context(), h, m.Now(), m.Idle)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthenticated")
			return
		}
		if err != nil {
			log.Printf("auth: touch session: %v", err)
			writeError(w, http.StatusInternalServerError, "internal")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// An empty stored token must never match an empty header.
			if sess.CSRF == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(sess.CSRF)) != 1 {
				writeError(w, http.StatusForbidden, "csrf")
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, sess)
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, tokenKey{}, h)))
	})
}

// SecurityHeaders sets the browser hardening headers on every response.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}
