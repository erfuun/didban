package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"didban/internal/agentapi"
)

// base is aligned to a 5-minute window.
var base = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)

func snapAt(at time.Time, cpu float64) agentapi.Snapshot {
	return agentapi.Snapshot{
		Time: at,
		Host: agentapi.HostStats{
			CPUPercent: cpu, Load1: cpu / 10, MemTotal: 1000, MemAvailable: 250,
			Disks: []agentapi.Disk{{Mount: "/", Total: 100, Used: 40}, {Mount: "/data", Total: 200, Used: 150}},
		},
		Containers: []agentapi.Container{
			{ID: "aaa", Name: "web", CPUPercent: cpu, MemBytes: 1000, RestartCount: 1, StatsAt: at},
			{ID: "bbb", Name: "fresh", CPUPercent: 99, StatsAt: time.Time{}},
		},
	}
}

func count(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSaveSnapshotDerivesValuesAndSkipsStatless(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.SaveSnapshot(ctx, "h1", snapAt(base, 50)); err != nil {
		t.Fatal(err)
	}
	pts, err := s.HostSeries(ctx, "h1", base.Add(-time.Minute), base.Add(time.Minute))
	if err != nil || len(pts) != 1 {
		t.Fatalf("pts=%v err=%v", pts, err)
	}
	if pts[0].MemUsedPercent != 75 || pts[0].DiskMaxPercent != 75 || pts[0].CPUPercent != 50 {
		t.Fatalf("derived values wrong: %+v", pts[0])
	}
	if n := count(t, s, "container_samples"); n != 1 {
		t.Fatalf("container samples = %d, want 1 (stat-less skipped)", n)
	}
}

func TestSaveSnapshotNoDisksGivesZeroDiskMax(t *testing.T) {
	s, _ := openTemp(t)
	sn := snapAt(base, 1)
	sn.Host.Disks = nil
	if err := s.SaveSnapshot(context.Background(), "h1", sn); err != nil {
		t.Fatal(err)
	}
	pts, _ := s.HostSeries(context.Background(), "h1", base.Add(-time.Minute), base.Add(time.Minute))
	if len(pts) != 1 || pts[0].DiskMaxPercent != 0 {
		t.Fatalf("%+v", pts)
	}
}

func TestContainerSeriesContinuesAcrossRedeploys(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	a := snapAt(base, 10)
	b := snapAt(base.Add(15*time.Second), 20)
	b.Containers[0].ID = "zzz" // recreated container, same name
	for _, sn := range []agentapi.Snapshot{a, b} {
		if err := s.SaveSnapshot(ctx, "h1", sn); err != nil {
			t.Fatal(err)
		}
	}
	pts, err := s.ContainerSeries(ctx, "h1", "web", base.Add(-time.Minute), base.Add(time.Minute))
	if err != nil || len(pts) != 2 || pts[0].CPUPercent != 10 || pts[1].CPUPercent != 20 || pts[0].MemBytes != 1000 || pts[0].RestartCount != 1 {
		t.Fatalf("pts=%+v err=%v", pts, err)
	}
}

func TestSeriesRejectsEmptyRange(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.HostSeries(ctx, "h", base, base); !errors.Is(err, ErrInvalid) {
		t.Fatalf("HostSeries: %v", err)
	}
	if _, err := s.ContainerSeries(ctx, "h", "c", base, base.Add(-time.Second)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("ContainerSeries: %v", err)
	}
}

func TestHostSeriesUsesRawWithin48h(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := s.SaveSnapshot(ctx, "h1", snapAt(base.Add(time.Duration(i)*15*time.Second), float64(i))); err != nil {
			t.Fatal(err)
		}
	}
	// A rollup row that must not appear in a raw-range query.
	if _, err := s.db.Exec(`INSERT INTO host_rollups VALUES ('h1', ?, 7,7,7,7,7,7,7,7)`, base.UnixNano()); err != nil {
		t.Fatal(err)
	}
	pts, err := s.HostSeries(ctx, "h1", base, base.Add(48*time.Hour))
	if err != nil || len(pts) != 3 || pts[0].CPUPercent != 0 || pts[2].CPUPercent != 2 {
		t.Fatalf("raw: pts=%+v err=%v", pts, err)
	}
	long, err := s.HostSeries(ctx, "h1", base, base.Add(48*time.Hour+time.Second))
	if err != nil || len(long) != 1 || long[0].CPUPercent != 7 {
		t.Fatalf("rollup: pts=%+v err=%v", long, err)
	}
}

func TestRollupAggregatesAndIsIdempotent(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	// Samples at 0, 15s ... 4m45s: cpu 0..19 -> avg 9.5.
	for i := 0; i < 20; i++ {
		if err := s.SaveSnapshot(ctx, "h1", snapAt(base.Add(time.Duration(i)*15*time.Second), float64(i))); err != nil {
			t.Fatal(err)
		}
	}
	// An incomplete window must not be aggregated.
	if err := s.SaveSnapshot(ctx, "h1", snapAt(base.Add(5*time.Minute+time.Second), 100)); err != nil {
		t.Fatal(err)
	}
	now := base.Add(5*time.Minute + 30*time.Second)
	for i := 0; i < 2; i++ {
		if err := s.Rollup(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, "host_rollups"); n != 1 {
		t.Fatalf("host rollups = %d, want 1", n)
	}
	if n := count(t, s, "container_rollups"); n != 1 {
		t.Fatalf("container rollups = %d, want 1", n)
	}
	var ts int64
	var avg, mx float64
	if err := s.db.QueryRow(`SELECT ts, avg_cpu, max_cpu FROM host_rollups`).Scan(&ts, &avg, &mx); err != nil {
		t.Fatal(err)
	}
	if ts != base.UnixNano() || avg != 9.5 || mx != 19 {
		t.Fatalf("rollup ts=%d avg=%v max=%v", ts, avg, mx)
	}
	pts, err := s.ContainerSeries(ctx, "h1", "web", base, base.Add(72*time.Hour))
	if err != nil || len(pts) != 1 || pts[0].CPUPercent != 9.5 || !pts[0].Time.Equal(base) {
		t.Fatalf("container rollup series: %+v err=%v", pts, err)
	}
}

func TestRollupCompletesWindowAfterItCloses(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if err := s.SaveSnapshot(ctx, "h1", snapAt(base.Add(5*time.Minute+time.Second), 10)); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(ctx, base.Add(5*time.Minute+30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, "host_rollups"); n != 0 {
		t.Fatalf("open window aggregated early: %d", n)
	}
	if err := s.SaveSnapshot(ctx, "h1", snapAt(base.Add(5*time.Minute+16*time.Second), 20)); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollup(ctx, base.Add(10*time.Minute+time.Second)); err != nil {
		t.Fatal(err)
	}
	var avg float64
	if err := s.db.QueryRow(`SELECT avg_cpu FROM host_rollups WHERE ts = ?`, base.Add(5*time.Minute).UnixNano()).Scan(&avg); err != nil || avg != 15 {
		t.Fatalf("avg=%v err=%v", avg, err)
	}
}

func TestRollupPrunesRawRollupsAndErrorHours(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := base.Add(100 * 24 * time.Hour)

	old := now.Add(-48*time.Hour - time.Minute)
	fresh := now.Add(-time.Minute)
	for _, at := range []time.Time{old, fresh} {
		if err := s.SaveSnapshot(ctx, "h1", snapAt(at, 1)); err != nil {
			t.Fatal(err)
		}
	}
	oldRoll := now.Add(-30*24*time.Hour - time.Hour).UnixNano()
	newRoll := now.Add(-29 * 24 * time.Hour).UnixNano()
	for _, ts := range []int64{oldRoll, newRoll} {
		if _, err := s.db.Exec(`INSERT INTO host_rollups VALUES ('h1', ?, 1,1,1,1,1,1,1,1)`, ts); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`INSERT INTO container_rollups VALUES ('h1', 'web', ?, 1,1,1,1,1)`, ts); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO error_groups (id, key, title, project, first_seen, last_seen, count, status, sample_host, sample_container, sample_time)
		VALUES (1, 'k', 't', 'p', 1, 1, 1, 'new', 'h', 'c', 1)`); err != nil {
		t.Fatal(err)
	}
	oldHour := now.Add(-30*24*time.Hour - time.Hour).Unix()
	newHour := now.Add(-29 * 24 * time.Hour).Unix()
	for _, h := range []int64{oldHour, newHour} {
		if _, err := s.db.Exec(`INSERT INTO error_group_hours VALUES (1, ?, 1)`, h); err != nil {
			t.Fatal(err)
		}
	}

	if err := s.Rollup(ctx, now); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{
		"host_samples":      1,
		"container_samples": 1,
		"error_group_hours": 1,
	} {
		if n := count(t, s, table); n != want {
			t.Errorf("%s rows = %d, want %d", table, n, want)
		}
	}
	// Rollup of the fresh raw sample is not complete yet, so only the seeded
	// recent row remains in each rollup table.
	for _, table := range []string{"host_rollups", "container_rollups"} {
		var ts int64
		if err := s.db.QueryRow(`SELECT ts FROM ` + table).Scan(&ts); err != nil || ts != newRoll {
			t.Errorf("%s: ts=%d err=%v, want only %d", table, ts, err, newRoll)
		}
	}
}
