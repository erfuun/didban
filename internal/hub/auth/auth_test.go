package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/hub/store"
)

const testPassword = "correct horse battery"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type fixture struct {
	m   *Manager
	clk *clock
}

// newFixture builds a Manager on a real temp store, optionally with the admin password set.
func newFixture(t *testing.T, setPassword bool) *fixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if setPassword {
		h, err := HashPassword(testPassword)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetAdminPassword(context.Background(), h); err != nil {
			t.Fatal(err)
		}
	}
	clk := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	return &fixture{
		clk: clk,
		m: &Manager{
			Store:   st,
			Now:     clk.now,
			Idle:    12 * time.Hour,
			Limiter: NewLimiter(5, time.Minute, clk.now),
		},
	}
}

func loginReq(user, pw string) *http.Request {
	body := `{"username":"` + user + `","password":"` + pw + `"}`
	r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = "192.0.2.7:5555"
	return r
}

func (f *fixture) login(t *testing.T) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	f.m.Login(w, loginReq("admin", testPassword))
	if w.Code != http.StatusNoContent {
		t.Fatalf("login status %d: %s", w.Code, w.Body)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "didban_session" {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestHashAndVerify(t *testing.T) {
	enc, err := HashPassword(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected encoding %q", enc)
	}
	if ok, err := VerifyPassword(testPassword, enc); err != nil || !ok {
		t.Fatalf("round trip: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifyPassword("wrong password!!", enc); err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
}

func TestVerifyRejectsMalformedEncoding(t *testing.T) {
	for _, enc := range []string{
		"", "plain", "$argon2i$v=19$m=65536,t=3,p=2$AAAA$AAAA",
		"$argon2id$v=18$m=65536,t=3,p=2$AAAA$AAAA",
		"$argon2id$v=19$m=x,t=3,p=2$AAAA$AAAA",
		"$argon2id$v=19$m=65536,t=3,p=2$!!$AAAA",
		"$argon2id$v=19x$m=65536,t=3,p=2$UY9OMXaNXngFVtMm2y39FQ$5ZyJEn60bN8s+blE1ldxNxFoGui0JM8whYNQX9aJbNw",
		"$argon2id$v=19$m=65536,t=3,p=2junk$UY9OMXaNXngFVtMm2y39FQ$5ZyJEn60bN8s+blE1ldxNxFoGui0JM8whYNQX9aJbNw",
		"$argon2id$v=19$t=3,m=65536,p=2$UY9OMXaNXngFVtMm2y39FQ$5ZyJEn60bN8s+blE1ldxNxFoGui0JM8whYNQX9aJbNw",
		"$argon2id$v=19$m=65536,t=3,p=2$AAAA$5ZyJEn60bN8s+blE1ldxNxFoGui0JM8whYNQX9aJbNw",
		"$argon2id$v=19$m=65536,t=3,p=2$UY9OMXaNXngFVtMm2y39FQ$AAAA",
	} {
		if _, err := VerifyPassword("whatever-long-pw", enc); err == nil {
			t.Errorf("expected error for %q", enc)
		}
	}
}

func TestHashRejectsShortPassword(t *testing.T) {
	if _, err := HashPassword(strings.Repeat("a", 11)); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("want ErrPasswordTooShort, got %v", err)
	}
}

func TestLoginSetsStrictCookie(t *testing.T) {
	c := newFixture(t, true).login(t)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("bad cookie attributes: %+v", c)
	}
	if c.MaxAge != 0 || c.Value == "" {
		t.Fatalf("want session cookie with value, got %+v", c)
	}
}

func TestLoginRateLimitedAfterFiveFailures(t *testing.T) {
	f := newFixture(t, true)
	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		f.m.Login(w, loginReq("admin", "bad password!!"))
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_credentials") {
			t.Fatalf("attempt %d: %d %s", i, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	f.m.Login(w, loginReq("admin", testPassword))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt: want 429, got %d", w.Code)
	}
	if ra := w.Header().Get("Retry-After"); ra == "" || ra == "0" {
		t.Fatalf("Retry-After = %q", ra)
	}
	// Once the window passes, access is allowed again.
	f.clk.t = f.clk.t.Add(time.Minute + time.Second)
	w = httptest.NewRecorder()
	f.m.Login(w, loginReq("admin", testPassword))
	if w.Code != http.StatusNoContent {
		t.Fatalf("after window: want 204, got %d", w.Code)
	}
}

func TestLoginUnknownUsernameIs401AndRateLimited(t *testing.T) {
	f := newFixture(t, true)
	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		f.m.Login(w, loginReq("root", testPassword))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: want 401, got %d", i, w.Code)
		}
	}
	w := httptest.NewRecorder()
	f.m.Login(w, loginReq("root", testPassword))
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("want 429, got %d", w.Code)
	}
}

func TestLoginWithUnsetPasswordIs401(t *testing.T) {
	f := newFixture(t, false)
	w := httptest.NewRecorder()
	f.m.Login(w, loginReq("admin", testPassword))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid_credentials") {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
}

func TestLoginRejectsNonJSONContentType(t *testing.T) {
	f := newFixture(t, true)
	r := loginReq("admin", testPassword)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.m.Login(w, r)
	if w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("want 415, got %d", w.Code)
	}
}

func TestLoginRejectsUnknownFieldsAndOversizeBody(t *testing.T) {
	f := newFixture(t, true)
	r := httptest.NewRequest(http.MethodPost, "/api/login",
		strings.NewReader(`{"username":"admin","password":"x","extra":1}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.m.Login(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: want 400, got %d", w.Code)
	}
	big := `{"username":"admin","password":"` + strings.Repeat("a", 5000) + `"}`
	r = httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(big))
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	f.m.Login(w, r)
	if w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize: got %d", w.Code)
	}
}

var okHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
})

func TestRequireRejectsMissingSession(t *testing.T) {
	f := newFixture(t, true)
	malformed := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	malformed.AddCookie(&http.Cookie{Name: "didban_session", Value: "%%not-base64"})
	for _, r := range []*http.Request{
		httptest.NewRequest(http.MethodGet, "/api/x", nil),
		malformed,
	} {
		w := httptest.NewRecorder()
		f.m.Require(okHandler).ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "unauthenticated") {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
}

// sessionFor runs a request through Require and returns the session placed in its context.
func sessionFor(t *testing.T, f *fixture, cookie *http.Cookie) store.Session {
	t.Helper()
	var sess store.Session
	var ok bool
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(cookie)
	f.m.Require(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		sess, ok = SessionFrom(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), r)
	if !ok {
		t.Fatal("no session in context")
	}
	return sess
}

func TestRequireChecksCSRFOnPost(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	sess := sessionFor(t, f, cookie)
	if sess.CSRF == "" {
		t.Fatal("empty csrf")
	}

	post := func(header string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/x", nil)
		r.AddCookie(cookie)
		if header != "" {
			r.Header.Set("X-CSRF-Token", header)
		}
		f.m.Require(okHandler).ServeHTTP(w, r)
		return w.Code
	}
	if got := post(""); got != http.StatusForbidden {
		t.Fatalf("no header: want 403, got %d", got)
	}
	if got := post("wrong"); got != http.StatusForbidden {
		t.Fatalf("wrong header: want 403, got %d", got)
	}
	if got := post(sess.CSRF); got != http.StatusNoContent {
		t.Fatalf("valid header: want 204, got %d", got)
	}
}

func TestMeReturnsUsernameAndCSRF(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	r.AddCookie(cookie)
	f.m.Require(http.HandlerFunc(f.m.Me)).ServeHTTP(w, r)
	csrf := sessionFor(t, f, cookie).CSRF
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"username":"admin"`) ||
		!strings.Contains(w.Body.String(), `"csrf":"`+csrf+`"`) {
		t.Fatalf("me: %d %s", w.Code, w.Body)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("content type %q", ct)
	}
}

func TestMeWithoutSessionIs401(t *testing.T) {
	f := newFixture(t, true)
	w := httptest.NewRecorder()
	f.m.Me(w, httptest.NewRequest(http.MethodGet, "/api/me", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", w.Code)
	}
}

func TestSessionIdleExpiry(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	f.clk.t = f.clk.t.Add(12*time.Hour + time.Second)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r.AddCookie(cookie)
	f.m.Require(okHandler).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", w.Code)
	}
}

// requestCtx runs a request through Require and returns its handler context.
func requestCtx(t *testing.T, f *fixture, cookie *http.Cookie) context.Context {
	t.Helper()
	var ctx context.Context
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(cookie)
	f.m.Require(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		ctx = r.Context()
	})).ServeHTTP(httptest.NewRecorder(), r)
	if ctx == nil {
		t.Fatal("Require rejected the session")
	}
	return ctx
}

func TestActiveRechecksWithoutExtending(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	ctx := requestCtx(t, f, cookie)
	if ok, err := f.m.Active(ctx); !ok || err != nil {
		t.Fatalf("fresh session: %v, %v", ok, err)
	}
	f.clk.t = f.clk.t.Add(11 * time.Hour)
	if ok, err := f.m.Active(ctx); !ok || err != nil {
		t.Fatalf("after 11h: %v, %v", ok, err)
	}
	f.clk.t = f.clk.t.Add(time.Hour + time.Second) // 12h+1s after the last touch
	if ok, err := f.m.Active(ctx); ok || err != nil {
		t.Fatalf("idle session still active: %v, %v", ok, err)
	}
	if ok, _ := f.m.Active(context.Background()); ok {
		t.Fatal("a context without a session must not be active")
	}
}

func TestActiveEndsAtLogout(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	ctx := requestCtx(t, f, cookie)
	r := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	r.AddCookie(cookie)
	f.m.Logout(httptest.NewRecorder(), r)
	if ok, err := f.m.Active(ctx); ok || err != nil {
		t.Fatalf("after logout: %v, %v", ok, err)
	}
}

func TestLogoutDeletesSessionAndExpiresCookie(t *testing.T) {
	f := newFixture(t, true)
	cookie := f.login(t)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	r.AddCookie(cookie)
	f.m.Logout(w, r)
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout: %d", w.Code)
	}
	var expired bool
	for _, c := range w.Result().Cookies() {
		if c.Name == "didban_session" && c.MaxAge < 0 {
			expired = true
		}
	}
	if !expired {
		t.Fatal("cookie not expired")
	}
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/x", nil)
	r.AddCookie(cookie)
	f.m.Require(okHandler).ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: want 401, got %d", w.Code)
	}
	// Idempotent without a cookie.
	w = httptest.NewRecorder()
	f.m.Logout(w, httptest.NewRequest(http.MethodPost, "/api/logout", nil))
	if w.Code != http.StatusNoContent {
		t.Fatalf("logout without cookie: %d", w.Code)
	}
}

func TestLimiterPrunesAndSuccessClears(t *testing.T) {
	clk := &clock{t: time.Unix(1000, 0)}
	l := NewLimiter(2, time.Minute, clk.now)
	l.Reserve("a")
	l.Reserve("b")
	clk.t = clk.t.Add(2 * time.Minute)
	l.Reserve("c") // pruning drops the expired keys
	if n := l.size(); n != 1 {
		t.Fatalf("map size %d, want 1", n)
	}
	l.Reserve("c")
	if ok, retry := l.Allow("c"); ok || retry <= 0 {
		t.Fatalf("c should be blocked with a retry delay, got ok=%v retry=%v", ok, retry)
	}
	l.Clear("c")
	if ok, _ := l.Allow("c"); !ok {
		t.Fatal("c should be allowed after clear")
	}
}

func TestSecurityHeadersPresent(t *testing.T) {
	w := httptest.NewRecorder()
	SecurityHeaders(okHandler).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	want := map[string]string{
		"Content-Security-Policy":   "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'",
		"X-Content-Type-Options":    "nosniff",
		"Referrer-Policy":           "no-referrer",
		"X-Frame-Options":           "DENY",
		"Strict-Transport-Security": "max-age=31536000",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestDummyHashIsValid(t *testing.T) {
	if ok, err := VerifyPassword("x", dummyHash); err != nil || ok {
		t.Fatalf("dummy hash: ok=%v err=%v", ok, err)
	}
}

func TestRequireRejectsEmptyStoredCSRF(t *testing.T) {
	f := newFixture(t, true)
	raw, enc, err := randomB64()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.m.Store.CreateSession(context.Background(), hashToken(raw), "", f.clk.now()); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/api/x", nil)
	r.AddCookie(&http.Cookie{Name: "didban_session", Value: enc})
	w := httptest.NewRecorder()
	f.m.Require(okHandler).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", w.Code)
	}
}

func TestConcurrentBadLoginsAreLimited(t *testing.T) {
	f := newFixture(t, true)
	const n = 20
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			f.m.Login(w, loginReq("admin", "bad password!!"))
			codes[i] = w.Code
		}()
	}
	wg.Wait()
	var unauth, limited int
	for _, c := range codes {
		switch c {
		case http.StatusUnauthorized:
			unauth++
		case http.StatusTooManyRequests:
			limited++
		}
	}
	if unauth != 5 || limited != n-5 {
		t.Fatalf("got %d x 401, %d x 429; want 5 and %d", unauth, limited, n-5)
	}
}
