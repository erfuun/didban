package store

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openTemp(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hub.db")
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func TestOpenIsIdempotent(t *testing.T) {
	s, path := openTemp(t)
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("expected at least one applied migration")
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer s2.Close()
	var n2 int
	if err := s2.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n2); err != nil {
		t.Fatal(err)
	}
	if n2 != n {
		t.Fatalf("migrations reapplied: %d then %d", n, n2)
	}
}

func TestPragmasApplyToEveryPooledConnection(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	var conns []interface{ Close() error }
	for i := 0; i < 3; i++ {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var fk int
		var mode string
		var busy int
		if err := c.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busy); err != nil {
			t.Fatal(err)
		}
		if fk != 1 || mode != "wal" || busy != 5000 {
			t.Fatalf("conn %d: foreign_keys=%d journal_mode=%q busy_timeout=%d", i, fk, mode, busy)
		}
	}
	for _, c := range conns {
		_ = c.Close()
	}
}

func TestAdminPasswordRoundTrip(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.AdminPasswordHash(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound before set, got %v", err)
	}
	if err := s.SetAdminPassword(ctx, "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAdminPassword(ctx, "hash2"); err != nil {
		t.Fatal(err)
	}
	got, err := s.AdminPasswordHash(ctx)
	if err != nil || got != "hash2" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSessionExpiresAfterIdle(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	const idle = 12 * time.Hour
	t0 := time.Unix(1_700_000_000, 123).UTC()
	tok := []byte("token-hash-1")
	if err := s.CreateSession(ctx, tok, "csrf-1", t0); err != nil {
		t.Fatal(err)
	}
	t1 := t0.Add(11 * time.Hour)
	sess, err := s.TouchSession(ctx, tok, t1, idle)
	if err != nil {
		t.Fatal(err)
	}
	if sess.CSRF != "csrf-1" || !sess.CreatedAt.Equal(t0) || !sess.LastSeen.Equal(t1) {
		t.Fatalf("unexpected session %+v", sess)
	}
	t2 := t1.Add(idle + time.Second)
	if _, err := s.TouchSession(ctx, tok, t2, idle); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("expired session row not deleted: %d rows", n)
	}
	if _, err := s.TouchSession(ctx, []byte("nope"), t2, idle); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session: want ErrNotFound, got %v", err)
	}
}

// SessionActive must never refresh last_seen, or a long-lived reader such as
// a live tail would keep an idle session alive forever.
func TestSessionActiveIsReadOnly(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	const idle = 12 * time.Hour
	t0 := time.Unix(1_700_000_000, 0).UTC()
	tok := []byte("token-hash-active")
	if err := s.CreateSession(ctx, tok, "csrf", t0); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at   time.Time
		tok  []byte
		want bool
	}{
		{t0.Add(11 * time.Hour), tok, true},
		{t0.Add(idle), tok, true},
		{t0.Add(idle + time.Second), tok, false}, // would be true had the 11h check touched it
		{t0, []byte("other"), false},
	} {
		got, err := s.SessionActive(ctx, c.tok, c.at, idle)
		if err != nil || got != c.want {
			t.Errorf("SessionActive(%s, %q) = %v, %v; want %v", c.at.Sub(t0), c.tok, got, err, c.want)
		}
	}
}

func TestDeleteSession(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Now().UTC()
	tok := []byte("t")
	if err := s.CreateSession(ctx, tok, "c", now); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchSession(ctx, tok, now, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestCursorRoundTripKeepsNanoseconds(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.Cursor(ctx, "h1", "docker"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	want := Cursor{
		Time:          time.Unix(1_700_000_000, 987_654_321).UTC(),
		SameTimeCount: 3,
		ConnectedAt:   time.Unix(1_700_000_100, 111_111_111).UTC(),
	}
	if err := s.SaveCursor(ctx, "h1", "docker", want); err != nil {
		t.Fatal(err)
	}
	want.SameTimeCount = 4
	if err := s.SaveCursor(ctx, "h1", "docker", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Cursor(ctx, "h1", "docker")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Time.Equal(want.Time) || got.SameTimeCount != 4 || !got.ConnectedAt.Equal(want.ConnectedAt) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	if got.Time.Nanosecond() != 987_654_321 {
		t.Fatalf("nanoseconds lost: %d", got.Time.Nanosecond())
	}
}

func TestOutagesFilteredByRange(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	base := time.Unix(1_700_000_000, 0).UTC()
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	for _, o := range []Outage{
		{"h1", "docker", at(0), at(10)},
		{"h1", "docker", at(20), at(30)},
		{"h1", "journal", at(40), at(50)},
		{"h2", "docker", at(20), at(30)},
	} {
		if err := s.AddOutage(ctx, o.Host, o.Stream, o.From, o.To); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Outages(ctx, "h1", at(5), at(45))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || !got[0].From.Equal(at(0)) || !got[1].From.Equal(at(20)) || got[2].Stream != "journal" {
		t.Fatalf("unexpected outages %+v", got)
	}
	// Touching only at the boundary does not overlap.
	got, err = s.Outages(ctx, "h1", at(10), at(20))
	if err != nil || len(got) != 0 {
		t.Fatalf("boundary: %+v, %v", got, err)
	}
}

func TestTouchAfterDeleteIsNotFound(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	tok := []byte("t")
	if err := s.CreateSession(ctx, tok, "c", now); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchSession(ctx, tok, now, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestTouchExactlyIdleIsValid(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	t0 := time.Unix(1_700_000_000, 0).UTC()
	tok := []byte("t")
	if err := s.CreateSession(ctx, tok, "c", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchSession(ctx, tok, t0.Add(time.Hour), time.Hour); err != nil {
		t.Fatalf("exactly idle must be valid: %v", err)
	}
}

func TestTouchNeverMovesLastSeenBackwards(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	t0 := time.Unix(1_700_000_000, 0).UTC()
	tok := []byte("t")
	if err := s.CreateSession(ctx, tok, "c", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TouchSession(ctx, tok, t0.Add(10*time.Minute), time.Hour); err != nil {
		t.Fatal(err)
	}
	sess, err := s.TouchSession(ctx, tok, t0.Add(5*time.Minute), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.LastSeen.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("last_seen moved backwards: %v", sess.LastSeen)
	}
}

func TestConcurrentTouchAndDelete(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	tok := []byte("t")
	if err := s.CreateSession(ctx, tok, "c", now); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = s.TouchSession(ctx, tok, now, time.Hour)
				}
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	if err := s.DeleteSession(ctx, tok); err != nil {
		t.Fatal(err)
	}
	// After DeleteSession returns, no touch may succeed.
	for i := 0; i < 50; i++ {
		if _, err := s.TouchSession(ctx, tok, now, time.Hour); !errors.Is(err, ErrNotFound) {
			t.Fatalf("touch after delete: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}

func TestCursorZeroConnectedAtRoundTrips(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.SaveCursor(ctx, "h", "s", Cursor{Time: time.Unix(5, 7).UTC()}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Cursor(ctx, "h", "s")
	if err != nil {
		t.Fatal(err)
	}
	if !got.ConnectedAt.IsZero() {
		t.Fatalf("want zero ConnectedAt, got %v", got.ConnectedAt)
	}
}

func TestDefaultPath(t *testing.T) {
	if got, want := DefaultPath("data"), filepath.Join("data", "didban.db"); got != want {
		t.Fatalf("DefaultPath = %q, want %q", got, want)
	}
}

// Changing the password signs every browser out: a stolen or forgotten
// session must not outlive the credential it was created with.
func TestSetAdminPasswordRevokesSessions(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	if err := s.SetAdminPassword(ctx, "hash1"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"a", "b"} {
		if err := s.CreateSession(ctx, []byte(tok), "c", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetAdminPassword(ctx, "hash2"); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"a", "b"} {
		if _, err := s.TouchSession(ctx, []byte(tok), now, time.Hour); !errors.Is(err, ErrNotFound) {
			t.Fatalf("session %s survived the password change: %v", tok, err)
		}
	}
	if got, err := s.AdminPasswordHash(ctx); err != nil || got != "hash2" {
		t.Fatalf("hash = %q, %v", got, err)
	}
}
