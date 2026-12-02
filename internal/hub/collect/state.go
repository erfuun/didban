// Package collect polls agents and keeps live state and metrics history.
package collect

import (
	"maps"
	"sort"
	"sync"
	"time"

	"didban/internal/agentapi"
)

const maxLastError = 300

// HostState is the last known condition of one agent. Snapshot is immutable:
// it is copied on Set and never mutated afterwards, so readers may keep it.
type HostState struct {
	Name      string
	Reachable bool
	LastSeen  time.Time
	LastError string
	Snapshot  *agentapi.Snapshot
	// Checks are the agent's latest check results. Like Snapshot they are
	// immutable once set. ChecksAt is the hub time they were fetched at; each
	// result's AgeSec counts from then.
	Checks   []agentapi.CheckResult
	ChecksAt time.Time
	// Units are the host's systemd units; Postgres is its database, nil on a
	// host without one. Like Snapshot they are immutable once set. Both age
	// like checks do: UnitsAt and PostgresAt are the hub times they were fetched.
	Units      []agentapi.Unit
	UnitsAt    time.Time
	Postgres   *agentapi.Postgres
	PostgresAt time.Time
}

// State holds the live state of all hosts. The zero value is ready to use.
type State struct {
	mu    sync.RWMutex
	hosts map[string]HostState
}

// Register makes a host visible before its first poll (unreachable, no snapshot).
func (s *State) Register(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.hosts[host]; !ok {
		s.put(HostState{Name: host})
	}
}

// Set records a successful poll.
func (s *State) Set(host string, snap agentapi.Snapshot, at time.Time) {
	cp := snap
	cp.Containers = append([]agentapi.Container(nil), snap.Containers...)
	cp.Host.Disks = append([]agentapi.Disk(nil), snap.Host.Disks...)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	h.Name, h.Reachable, h.LastSeen, h.LastError, h.Snapshot = host, true, at, "", &cp
	s.put(h)
}

// SetChecks records the check results fetched from an agent. A failed fetch
// calls nothing: the old results stay and age out.
func (s *State) SetChecks(host string, results []agentapi.CheckResult, at time.Time) {
	cp := make([]agentapi.CheckResult, len(results))
	for i, r := range results {
		r.Metrics = maps.Clone(r.Metrics)
		cp[i] = r
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	h.Name, h.Checks, h.ChecksAt = host, cp, at
	s.put(h)
}

// SetUnits records the unit states fetched from an agent.
func (s *State) SetUnits(host string, units []agentapi.Unit, at time.Time) {
	cp := append([]agentapi.Unit(nil), units...)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	h.Name, h.Units, h.UnitsAt = host, cp, at
	s.put(h)
}

// SetPostgres records the database statistics fetched from an agent.
func (s *State) SetPostgres(host string, pg agentapi.Postgres, at time.Time) {
	cp := pg
	cp.Connections = maps.Clone(pg.Connections)
	cp.Databases = append([]agentapi.PGDatabase(nil), pg.Databases...)
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	h.Name, h.Postgres, h.PostgresAt = host, &cp, at
	s.put(h)
}

// Fail records a failed poll. The previous snapshot and LastSeen are kept.
func (s *State) Fail(host string, err error, _ time.Time) {
	msg := err.Error()
	if r := []rune(msg); len(r) > maxLastError {
		msg = string(r[:maxLastError])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.hosts[host]
	h.Name, h.Reachable, h.LastError = host, false, msg
	s.put(h)
}

// put requires s.mu to be held for writing.
func (s *State) put(h HostState) {
	if s.hosts == nil {
		s.hosts = map[string]HostState{}
	}
	s.hosts[h.Name] = h
}

// Hosts returns every known host sorted by name.
func (s *State) Hosts() []HostState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]HostState, 0, len(s.hosts))
	for _, h := range s.hosts {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
