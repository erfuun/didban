package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"didban/internal/agentapi"
)

// The integration tests need a PostgreSQL 16 with a unix socket in
// DIDBAN_TEST_PGDIR, a superuser "postgres" without a password and a role
// "didban" that is a member of pg_monitor. They skip without it.
func testDir(t *testing.T) string {
	t.Helper()
	d := os.Getenv("DIDBAN_TEST_PGDIR")
	if d == "" {
		t.Skip("DIDBAN_TEST_PGDIR is not set")
	}
	return d
}

func admin(t *testing.T, dir string) *pgx.Conn {
	t.Helper()
	cc, _ := pgx.ParseConfig("")
	cc.Host, cc.User, cc.Database, cc.Port = dir, "postgres", "afraz", 5432
	cc.TLSConfig, cc.Fallbacks = nil, nil
	c, err := pgx.ConnectConfig(context.Background(), cc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// requireQuiet skips a test that reads "the longest" anything when other
// sessions exist, because it would be reading theirs.
func requireQuiet(t *testing.T, a *pgx.Conn) {
	t.Helper()
	var n int
	if err := a.QueryRow(context.Background(),
		`SELECT count(*)::int FROM pg_stat_activity WHERE backend_type = 'client backend' AND pid <> pg_backend_pid()`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n > 0 {
		t.Skipf("the test server has %d other client sessions; this test needs an idle server", n)
	}
}

func TestCollectSeesRealActivity(t *testing.T) {
	dir := testDir(t)
	ctx := context.Background()
	a := admin(t, dir)
	requireQuiet(t, a)
	if _, err := a.Exec(ctx, `DROP TABLE IF EXISTS didban_t; CREATE TABLE didban_t (id int PRIMARY KEY, secret text); INSERT INTO didban_t VALUES (1, 'x')`); err != nil {
		t.Fatal(err)
	}

	// Session 1: idle in transaction, holding a row lock.
	s1 := admin(t, dir)
	if _, err := s1.Exec(ctx, `BEGIN; UPDATE didban_t SET secret = 'y' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	// Session 2: blocks on that row, so it is active with a waiting lock.
	s2 := admin(t, dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = s2.Exec(ctx, `/* long secret literal: hunter2 */ UPDATE didban_t SET secret = 'z' WHERE id = 1`)
	}()
	defer func() { _, _ = s1.Exec(ctx, `ROLLBACK`); <-done }()
	time.Sleep(1200 * time.Millisecond)

	got := Collect(ctx, Config{SocketDir: dir, User: "didban", Database: "postgres"}, time.Now())
	if !got.Up || got.Error != "" {
		t.Fatalf("not up: %+v", got)
	}
	if !strings.HasPrefix(got.Version, "16") || got.MaxConnections < 10 {
		t.Errorf("version %q, max %d", got.Version, got.MaxConnections)
	}
	if got.IdleInTransaction < 1 || got.Connections["idle in transaction"] < 1 {
		t.Errorf("idle in transaction not seen: %+v", got.Connections)
	}
	if got.WaitingLocks < 1 {
		t.Errorf("waiting locks = %d", got.WaitingLocks)
	}
	if got.LongestQuery == nil || got.LongestQuery.DurationSec < 0.5 || got.LongestQuery.Database != "afraz" ||
		!strings.Contains(got.LongestQuery.Query, "UPDATE didban_t") {
		t.Errorf("longest query = %+v", got.LongestQuery)
	}
	if got.LongestXact == nil || got.LongestXact.DurationSec < 0.5 {
		t.Errorf("longest xact = %+v", got.LongestXact)
	}
	var afraz *agentapi.PGDatabase
	for i, d := range got.Databases {
		if d.Name == "template0" || d.Name == "template1" {
			t.Errorf("template database listed: %s", d.Name)
		}
		if d.Name == "afraz" {
			afraz = &got.Databases[i]
		}
	}
	if afraz == nil || afraz.SizeBytes <= 0 || afraz.CacheHitRatio < 0 || afraz.CacheHitRatio > 1 {
		t.Errorf("afraz = %+v", afraz)
	}
	// The collector's own session must not count itself.
	if got.Connections["active"] > 1 {
		t.Errorf("active = %d", got.Connections["active"])
	}
}

func TestCollectTruncatesQueryText(t *testing.T) {
	dir := testDir(t)
	ctx := context.Background()
	check := admin(t, dir)
	requireQuiet(t, check)
	_ = check.Close(ctx)
	s := admin(t, dir)
	if _, err := s.Exec(ctx, `BEGIN`); err != nil {
		t.Fatal(err)
	}
	long := "SELECT '" + strings.Repeat("é", 500) + "'"
	if _, err := s.Exec(ctx, long); err != nil {
		t.Fatal(err)
	}
	got := Collect(ctx, Config{SocketDir: dir, User: "didban", Database: "postgres"}, time.Now())
	if got.LongestXact == nil {
		t.Fatalf("no transaction: %+v", got)
	}
	if n := len([]rune(got.LongestXact.Query)); n > agentapi.MaxQueryText {
		t.Errorf("query has %d characters", n)
	}
}

func TestCollectReportsDownWithoutLeakingDetail(t *testing.T) {
	got := Collect(context.Background(), Config{SocketDir: t.TempDir(), User: "didban", Database: "postgres"}, time.Now())
	if got.Up || got.Error == "" || len(got.Error) > maxErrText {
		t.Fatalf("down result = %+v", got)
	}
	if got.Connections == nil || got.Databases == nil {
		t.Error("maps and lists must encode as {} and []")
	}
}

func TestCollectorServesLatest(t *testing.T) {
	c := &Collector{Config: Config{SocketDir: t.TempDir(), User: "didban", Database: "postgres"}, Interval: time.Hour}
	if _, ok := c.Postgres(); ok {
		t.Fatal("result before the first run")
	}
	ctx, cancel := context.WithCancel(context.Background())
	go c.Run(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if p, ok := c.Postgres(); ok {
			if p.Up {
				t.Fatalf("socket dir is empty, cannot be up: %+v", p)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no result")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
}

func TestCollectCannotWrite(t *testing.T) {
	dir := testDir(t)
	if _, err := admin(t, dir).Exec(context.Background(),
		`CREATE TABLE IF NOT EXISTS didban_t (id int PRIMARY KEY, secret text)`); err != nil {
		t.Fatal(err)
	}
	// The table is in database afraz, so connect there to prove the role is
	// denied rather than the table being absent.
	cc, err := (Config{SocketDir: dir, User: "didban", Database: "afraz"}).connConfig()
	if err != nil {
		t.Fatal(err)
	}
	c, err := pgx.ConnectConfig(context.Background(), cc)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(context.Background(), `CREATE TABLE should_not_exist (x int)`); err == nil {
		t.Fatal("the collector connection must be read-only")
	}
	_, err = c.Exec(context.Background(), `SELECT secret FROM didban_t`)
	if err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("the monitoring role must not read table data, got %v", err)
	}
}

func TestPing(t *testing.T) {
	dir := testDir(t)
	if err := Ping(context.Background(), Config{SocketDir: dir, User: "didban", Database: "postgres"}); err != nil {
		t.Errorf("ping a running server: %v", err)
	}
	err := Ping(context.Background(), Config{SocketDir: t.TempDir(), User: "didban", Database: "postgres"})
	if err == nil || len(err.Error()) > maxErrText {
		t.Errorf("ping with no server: %v", err)
	}
	if err := Ping(context.Background(), Config{SocketDir: dir, User: "nobody_here", Database: "postgres"}); err == nil {
		t.Error("an unknown role must fail")
	}
}
