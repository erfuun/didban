package docker

import (
	"context"
	"io"
	"testing"
	"time"
)

type fakeBackend struct {
	ids     []string
	inspect map[string]inspectJSON
	stats   func(ctx context.Context, id string) (statsJSON, error)
}

func (f *fakeBackend) listIDs(context.Context, bool) ([]string, error) { return f.ids, nil }

func (f *fakeBackend) inspectContainer(_ context.Context, id string) (inspectJSON, error) {
	return f.inspect[id], nil
}

func (f *fakeBackend) containerStats(ctx context.Context, id string) (statsJSON, error) {
	return f.stats(ctx, id)
}

func (f *fakeBackend) containerLogs(context.Context, string, time.Time, bool) (io.ReadCloser, bool, error) {
	return nil, false, io.EOF
}

func newFakeSource(stats func(context.Context, string) (statsJSON, error)) *Source {
	raw := inspectJSON{ID: "0123456789abcdef0123", Name: "/web"}
	raw.State.Status = "running"
	return newSource(&fakeBackend{
		ids:     []string{raw.ID},
		inspect: map[string]inspectJSON{raw.ID: raw},
		stats:   stats,
	})
}

func TestSnapshotDoesNotWaitForSlowStats(t *testing.T) {
	src := newFakeSource(func(ctx context.Context, _ string) (statsJSON, error) {
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
		}
		return statsJSON{}, ctx.Err()
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go src.RunStats(ctx, 15*time.Second)
	time.Sleep(50 * time.Millisecond) // let the sampler block inside stats

	start := time.Now()
	cs, err := src.Containers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("Containers took %v with a blocked sampler", d)
	}
	if len(cs) != 1 || !cs[0].StatsAt.IsZero() {
		t.Fatalf("expected one container without stats, got %+v", cs)
	}
}

func TestContainersUseCachedStats(t *testing.T) {
	src := newFakeSource(func(context.Context, string) (statsJSON, error) {
		var s statsJSON
		s.MemoryStats.Usage = 1000
		s.MemoryStats.Limit = 4000
		return s, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go src.RunStats(ctx, time.Hour)

	deadline := time.Now().Add(2 * time.Second)
	for {
		cs, err := src.Containers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !cs[0].StatsAt.IsZero() {
			if cs[0].MemBytes != 1000 || cs[0].MemLimit != 4000 {
				t.Fatalf("cached stats = %+v", cs[0])
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("stats never cached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
