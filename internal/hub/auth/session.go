package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"math"
	"mime"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"didban/internal/hub/store"
)

const (
	cookieName    = "didban_session"
	adminUsername = "admin"
	tokenBytes    = 32
	maxLoginBody  = 4 << 10
)

// SessionStore is the subset of store.Store the auth layer needs.
type SessionStore interface {
	AdminPasswordHash(ctx context.Context) (string, error)
	// SetAdminPassword stores a new hash and revokes every session.
	SetAdminPassword(ctx context.Context, hash string) error
	CreateSession(ctx context.Context, tokenHash []byte, csrf string, now time.Time) error
	TouchSession(ctx context.Context, tokenHash []byte, now time.Time, idle time.Duration) (store.Session, error)
	DeleteSession(ctx context.Context, tokenHash []byte) error
	SessionActive(ctx context.Context, tokenHash []byte, now time.Time, idle time.Duration) (bool, error)
}

// Manager serves the login endpoints and the session-checking middleware.
type Manager struct {
	Store   SessionStore
	Now     func() time.Time
	Idle    time.Duration
	Limiter *Limiter
}

// verifySlots caps concurrent password verifications.
var verifySlots = make(chan struct{}, 2)

type ctxKey struct{}

// tokenKey holds the session's token hash so long-lived handlers can re-check it.
type tokenKey struct{}

// SessionFrom returns the session that Require placed in the request context.
func SessionFrom(ctx context.Context) (store.Session, bool) {
	s, ok := ctx.Value(ctxKey{}).(store.Session)
	return s, ok
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func randomB64() (raw []byte, enc string, err error) {
	raw = make([]byte, tokenBytes)
	if _, err = rand.Read(raw); err != nil {
		return nil, "", err
	}
	return raw, base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(raw []byte) []byte {
	sum := sha256.Sum256(raw)
	return sum[:]
}

// tokenFromRequest decodes the session cookie into the stored token hash.
func tokenFromRequest(r *http.Request) ([]byte, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || len(raw) != tokenBytes {
		return nil, false
	}
	return hashToken(raw), true
}

func expireCookie(w http.ResponseWriter) {
	http.SetCookie(w, sessionCookie("", -1))
}

func sessionCookie(value string, maxAge int) *http.Cookie {
	// No Max-Age on login: a session cookie. The server enforces the idle timeout.
	return &http.Cookie{
		Name: cookieName, Value: value, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge,
	}
}

func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type loginBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// Login handles POST /api/login.
func (m *Manager) Login(w http.ResponseWriter, r *http.Request) {
	key := clientKey(r)
	// Cheap request validation first: malformed requests are not password guesses.
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return
	}
	var body loginBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	// Reserve counts this attempt atomically before any slow verification, so
	// concurrent guesses cannot all pass the check before the first failure lands.
	if ok, retry := m.Limiter.Reserve(key); !ok {
		secs := max(1, int(math.Ceil(retry.Seconds())))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}

	hash, err := m.Store.AdminPasswordHash(r.Context())
	switch {
	case errors.Is(err, store.ErrNotFound):
		hash = "" // unset: still do the work below, then reject
	case err != nil:
		log.Printf("auth: load admin hash: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	// Always run one verification and a constant-time username compare so that
	// response time reveals neither the username nor whether a password is set.
	userOK := subtle.ConstantTimeCompare([]byte(body.Username), []byte(adminUsername)) == 1
	verifyAgainst := hash
	if verifyAgainst == "" || !userOK {
		verifyAgainst = dummyHash
	}
	// Bound concurrent argon2 runs (64 MiB each) so a flood cannot exhaust memory.
	select {
	case verifySlots <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	passOK, verr := VerifyPassword(body.Password, verifyAgainst)
	<-verifySlots
	if verr != nil {
		log.Printf("auth: stored admin hash unusable: %v", verr)
	}
	if !userOK || hash == "" || verr != nil || !passOK {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}

	raw, token, err := randomB64()
	if err != nil {
		log.Printf("auth: generate token: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	_, csrf, err := randomB64()
	if err != nil {
		log.Printf("auth: generate csrf: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := m.Store.CreateSession(r.Context(), hashToken(raw), csrf, m.Now()); err != nil {
		log.Printf("auth: create session: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	m.Limiter.Clear(key)
	http.SetCookie(w, sessionCookie(token, 0))
	w.WriteHeader(http.StatusNoContent)
}

// Logout handles POST /api/logout. It is idempotent.
func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) {
	if h, ok := tokenFromRequest(r); ok {
		if err := m.Store.DeleteSession(r.Context(), h); err != nil {
			log.Printf("auth: delete session: %v", err)
		}
	}
	expireCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

// Me handles GET /api/me. It must be mounted behind Require.
func (m *Manager) Me(w http.ResponseWriter, r *http.Request) {
	s, ok := SessionFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"username": adminUsername, "csrf": s.CSRF})
}

// Active re-checks the session that Require admitted for ctx, without
// refreshing it. Long-lived responses such as live tails call it
// periodically and stop once the session is logged out or idle. A context
// that did not pass through Require is never active.
func (m *Manager) Active(ctx context.Context) (bool, error) {
	h, ok := ctx.Value(tokenKey{}).([]byte)
	if !ok {
		return false, nil
	}
	return m.Store.SessionActive(ctx, h, m.Now(), m.Idle)
}

// Limiter limits login attempts per key within a sliding window.
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu       sync.Mutex
	failures map[string][]time.Time
}

// NewLimiter allows at most max failures per key within window.
func NewLimiter(max int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: max, window: window, now: now, failures: map[string][]time.Time{}}
}

// recent drops expired failures for key; callers hold l.mu.
func (l *Limiter) recent(key string, now time.Time) []time.Time {
	ts := l.failures[key]
	i := 0
	for i < len(ts) && !ts[i].After(now.Add(-l.window)) {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.failures, key)
		return nil
	}
	l.failures[key] = ts
	return ts
}

// Allow reports whether key may attempt a login, or how long until it may.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.check(key, l.now())
}

// Reserve atomically checks the limit and, when allowed, records an attempt.
// A successful login calls Clear to forget the attempts.
func (l *Limiter) Reserve(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if ok, retry := l.check(key, now); !ok {
		return false, retry
	}
	l.record(key, now)
	return true, 0
}

// check reports whether key is under the limit; callers hold l.mu.
func (l *Limiter) check(key string, now time.Time) (bool, time.Duration) {
	ts := l.recent(key, now)
	if len(ts) < l.max {
		return true, 0
	}
	// Access returns once the attempt that put the count at the limit expires.
	return false, ts[len(ts)-l.max].Add(l.window).Sub(now)
}

// record adds an attempt and prunes expired entries of every key so the map stays bounded.
func (l *Limiter) record(key string, now time.Time) {
	for k := range l.failures {
		l.recent(k, now)
	}
	l.failures[key] = append(l.failures[key], now)
}

// Clear forgets key's failures, used after a successful login.
func (l *Limiter) Clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.failures)
}

type changePasswordBody struct {
	Current string `json:"current"`
	New     string `json:"new"`
}

// ChangePassword handles POST /api/settings/password for a logged-in admin.
// The current password must be given again: a stolen session alone cannot
// take the account. Guesses share the login limiter, with a key of their own
// so a lockout here does not lock the login page, and the new password
// revokes every session, this one included.
func (m *Manager) ChangePassword(w http.ResponseWriter, r *http.Request) {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return
	}
	var body changePasswordBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	key := "password:" + clientKey(r)
	if ok, retry := m.Limiter.Reserve(key); !ok {
		secs := max(1, int(math.Ceil(retry.Seconds())))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	hash, err := m.Store.AdminPasswordHash(r.Context())
	if err != nil {
		log.Printf("auth: load admin hash: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	select {
	case verifySlots <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	ok, verr := VerifyPassword(body.Current, hash)
	<-verifySlots
	if verr != nil {
		log.Printf("auth: stored admin hash unusable: %v", verr)
	}
	if verr != nil || !ok {
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if body.New == body.Current {
		writeError(w, http.StatusBadRequest, "password_unchanged")
		return
	}
	newHash, err := HashPassword(body.New)
	if errors.Is(err, ErrPasswordTooShort) {
		writeError(w, http.StatusBadRequest, "password_too_short")
		return
	}
	if err != nil {
		log.Printf("auth: hash password: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if err := m.Store.SetAdminPassword(r.Context(), newHash); err != nil {
		log.Printf("auth: set admin password: %v", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	m.Limiter.Clear(key)
	expireCookie(w)
	w.WriteHeader(http.StatusNoContent)
}
