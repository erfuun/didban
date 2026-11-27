// Package docker reads container status, stats and logs from the local Docker
// Engine. It never reads container environments.
package docker

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"didban/internal/agentapi"
)

const (
	maxParallelStats = 8
	statsCallTimeout = 15 * time.Second
)

type cachedStats struct {
	cpu      float64
	mem      uint64
	memLimit uint64
	at       time.Time
}

// Source serves container data from the Docker Engine.
type Source struct {
	api backend

	mu    sync.RWMutex
	stats map[string]cachedStats // keyed by 12-character container ID
}

// New connects to the Docker Engine described by the environment (default:
// the local socket) with API version negotiation.
func New() (*Source, error) {
	e, err := newEngine()
	if err != nil {
		return nil, err
	}
	return newSource(e), nil
}

func newSource(api backend) *Source {
	return &Source{api: api, stats: map[string]cachedStats{}}
}

// Containers lists all containers, stopped ones included, using list and
// inspect only. CPU and memory come from the stats cache, so a slow stats
// call never delays a snapshot.
func (s *Source) Containers(ctx context.Context) ([]agentapi.Container, error) {
	ids, err := s.api.listIDs(ctx, true)
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.Container, 0, len(ids))
	cache := s.cacheCopy() // never hold the lock across daemon calls
	for _, id := range ids {
		raw, err := s.api.inspectContainer(ctx, id)
		if errors.Is(err, errNotFound) {
			continue // removed between list and inspect
		}
		if err != nil {
			return nil, err
		}
		c := mapInspect(raw)
		if st, ok := cache[c.ID]; ok && c.State == "running" {
			c.CPUPercent, c.MemBytes, c.MemLimit, c.StatsAt = st.cpu, st.mem, st.memLimit, st.at
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (s *Source) cacheCopy() map[string]cachedStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]cachedStats, len(s.stats))
	for k, v := range s.stats {
		cp[k] = v
	}
	return cp
}

// Streams lists the log streams, one per container.
func (s *Source) Streams(ctx context.Context) ([]agentapi.Stream, error) {
	cs, err := s.Containers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]agentapi.Stream, 0, len(cs))
	for _, c := range cs {
		out = append(out, agentapi.Stream{
			ID:        c.Name,
			Project:   c.Project,
			Service:   c.Service,
			Container: c.Name,
			Running:   c.State == "running",
		})
	}
	return out, nil
}

// Logs streams a container's stdout and stderr with timestamps. Both channels
// are closed when the stream ends; the error channel then holds at most one
// error. With follow false the stream ends at the current end of the log.
func (s *Source) Logs(ctx context.Context, name string, since time.Time, follow bool) (<-chan agentapi.LogLine, <-chan error) {
	lines := make(chan agentapi.LogLine, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(errs)
		defer close(lines)
		rc, tty, err := s.api.containerLogs(ctx, name, since, follow)
		if err != nil {
			errs <- err
			return
		}
		defer rc.Close()
		if err := demuxLines(ctx, rc, tty, lines); err != nil && ctx.Err() == nil {
			errs <- err
		}
	}()
	return lines, errs
}

// RunStats samples stats for running containers every interval until ctx is
// done, taking the first sample immediately.
func (s *Source) RunStats(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.sampleOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Source) sampleOnce(ctx context.Context) {
	ids, err := s.api.listIDs(ctx, false)
	if err != nil {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxParallelStats)
	live := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		live[shortID(id)] = struct{}{}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.sampleContainer(ctx, id)
		}()
	}
	wg.Wait()

	// Drop entries for containers that stopped or were removed.
	s.mu.Lock()
	for id := range s.stats {
		if _, ok := live[id]; !ok {
			delete(s.stats, id)
		}
	}
	s.mu.Unlock()
}

func (s *Source) sampleContainer(ctx context.Context, id string) {
	cctx, cancel := context.WithTimeout(ctx, statsCallTimeout)
	defer cancel()
	st, err := s.api.containerStats(cctx, id)
	if err != nil {
		return // keep the previous sample; its StatsAt shows how stale it is
	}
	s.mu.Lock()
	s.stats[shortID(id)] = cachedStats{
		cpu:      cpuPercent(st),
		mem:      memBytes(st),
		memLimit: st.MemoryStats.Limit,
		at:       time.Now().UTC(),
	}
	s.mu.Unlock()
}

func shortID(id string) string {
	if len(id) > shortIDLen {
		return id[:shortIDLen]
	}
	return id
}
