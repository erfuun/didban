// Package agent serves the read-only agent API that the hub polls over mTLS.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"

	"didban/internal/agent/actions"
	"didban/internal/agent/journal"
	"didban/internal/agentapi"
	"didban/internal/config"
)

// HostReader reads host-level resource figures.
type HostReader interface {
	Read() (agentapi.HostStats, error)
}

// DockerSource is the container view of the host. A nil DockerSource means
// Docker is disabled for this agent.
type DockerSource interface {
	Containers(ctx context.Context) ([]agentapi.Container, error)
	Streams(ctx context.Context) ([]agentapi.Stream, error)
	Logs(ctx context.Context, name string, since time.Time, follow bool) (<-chan agentapi.LogLine, <-chan error)
}

// CheckSource holds the latest results of the compiled-in checks.
type CheckSource interface {
	Results() []agentapi.CheckResult
}

// UnitSource lists the configured systemd units. A nil UnitSource means the
// agent reports no units.
type UnitSource interface {
	Units(ctx context.Context) ([]agentapi.Unit, error)
}

// JournalSource serves the journald log streams of systemd units. Its stream
// IDs all start with journal.StreamPrefix.
type JournalSource interface {
	Streams(ctx context.Context) ([]agentapi.Stream, error)
	Logs(ctx context.Context, id string, since time.Time, follow bool) (<-chan agentapi.LogLine, <-chan error)
}

// PostgresSource holds the latest PostgreSQL statistics; false means none has
// been collected yet.
type PostgresSource interface {
	Postgres() (agentapi.Postgres, bool)
}

// ActionSource runs the compiled-in named actions. A nil ActionSource means
// the agent cannot change anything: there are no write routes at all.
type ActionSource interface {
	List() []agentapi.Action
	Start(id string) (agentapi.ActionRun, error)
	Get(run string) (agentapi.ActionRun, error)
}

type server struct {
	actions ActionSource
	journal JournalSource
	pg      PostgresSource
	units   UnitSource
	name    string
	docker  DockerSource
	checks  CheckSource // nil when no check capability is enabled

	// host.Reader keeps CPU deltas between calls, so reads are serialized.
	hostMu sync.Mutex
	host   HostReader
}

// NewServer returns the agent API handler. Only GET is routed; the mux answers
// other methods with 405. The agent has no write or exec endpoints.
// checkSrc may be nil: the endpoint then lists no checks.
func NewServer(name string, hostR HostReader, dockerSrc DockerSource, checkSrc ...CheckSource) http.Handler {
	return NewServerWith(Options{Name: name, Host: hostR, Docker: dockerSrc, Checks: first(checkSrc)})
}

func first(cs []CheckSource) CheckSource {
	if len(cs) > 0 {
		return cs[0]
	}
	return nil
}

// Options wires an agent server. Host is required; every other source may be nil.
type Options struct {
	Name   string
	Host   HostReader
	Docker DockerSource
	Checks CheckSource
	Units  UnitSource
	// Postgres is nil on hosts without a database.
	Postgres PostgresSource
	// Journal is nil unless journald logs are enabled.
	Journal JournalSource
	// Actions is nil unless named actions are enabled. It is the only thing
	// that adds a non-GET route.
	Actions ActionSource
}

// NewServerWith returns the agent API handler for opt.
func NewServerWith(opt Options) http.Handler {
	s := &server{name: opt.Name, host: opt.Host, docker: opt.Docker, checks: opt.Checks, units: opt.Units, pg: opt.Postgres, journal: opt.Journal, actions: opt.Actions}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/info", getOnly(s.info))
	mux.HandleFunc("/v1/snapshot", getOnly(s.snapshot))
	mux.HandleFunc("/v1/streams", getOnly(s.streams))
	mux.HandleFunc("/v1/logs", getOnly(s.logs))
	mux.HandleFunc("/v1/checks", getOnly(s.checkResults))
	mux.HandleFunc("/v1/units", getOnly(s.unitStates))
	mux.HandleFunc("/v1/postgres", getOnly(s.postgres))
	if s.actions != nil {
		mux.HandleFunc("/v1/actions", getOnly(s.actionList))
		mux.HandleFunc("/v1/actions/runs/{run}", getOnly(s.actionRun))
		mux.HandleFunc("POST /v1/actions/run/{id}", s.actionStart)
	}
	return mux
}

// getOnly rejects every method but GET. Method patterns on the mux would also
// match HEAD, which must not open a Docker log follow.
func getOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// fail logs the cause and sends a generic message so internals never reach the hub.
func fail(w http.ResponseWriter, what string, err error) {
	log.Printf("agent: %s: %v", what, err)
	http.Error(w, what+" failed", http.StatusInternalServerError)
}

func (s *server) info(w http.ResponseWriter, _ *http.Request) {
	caps := []string{"host"}
	if s.docker != nil {
		caps = append(caps, "docker")
	}
	if s.checks != nil {
		caps = append(caps, "checks")
	}
	if s.units != nil {
		caps = append(caps, "units")
	}
	if s.pg != nil {
		caps = append(caps, "postgres")
	}
	if s.journal != nil {
		caps = append(caps, "journal")
	}
	if s.actions != nil {
		caps = append(caps, "actions")
	}
	writeJSON(w, agentapi.Info{Name: s.name, Version: agentapi.Version, Capabilities: caps})
}

func (s *server) checkResults(w http.ResponseWriter, _ *http.Request) {
	out := []agentapi.CheckResult{}
	if s.checks != nil {
		if rs := s.checks.Results(); rs != nil {
			out = rs
		}
	}
	writeJSON(w, out)
}

func (s *server) unitStates(w http.ResponseWriter, r *http.Request) {
	out := []agentapi.Unit{}
	if s.units != nil {
		us, err := s.units.Units(r.Context())
		if err != nil {
			fail(w, "list units", err)
			return
		}
		if us != nil {
			out = us
		}
	}
	writeJSON(w, out)
}

func (s *server) actionList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, s.actions.List())
}

func (s *server) actionStart(w http.ResponseWriter, r *http.Request) {
	run, err := s.actions.Start(r.PathValue("id"))
	switch {
	case errors.Is(err, actions.ErrUnknown):
		http.Error(w, "unknown action", http.StatusNotFound)
	case errors.Is(err, actions.ErrBusy):
		http.Error(w, "the action is already running", http.StatusConflict)
	case err != nil:
		fail(w, "start action", err)
	default:
		log.Printf("agent: action %s started (run %s)", run.Action, run.Run)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(run)
	}
}

func (s *server) actionRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.actions.Get(r.PathValue("run"))
	if errors.Is(err, actions.ErrNoRun) {
		http.Error(w, "unknown run", http.StatusNotFound)
		return
	}
	if err != nil {
		fail(w, "read run", err)
		return
	}
	writeJSON(w, run)
}

func (s *server) postgres(w http.ResponseWriter, _ *http.Request) {
	if s.pg == nil {
		http.Error(w, "postgres is not configured", http.StatusNotFound)
		return
	}
	p, ok := s.pg.Postgres()
	if !ok {
		http.Error(w, "no postgres statistics yet", http.StatusServiceUnavailable)
		return
	}
	writeJSON(w, p)
}

func (s *server) snapshot(w http.ResponseWriter, r *http.Request) {
	s.hostMu.Lock()
	hs, err := s.host.Read()
	s.hostMu.Unlock()
	if err != nil {
		fail(w, "read host stats", err)
		return
	}
	containers := []agentapi.Container{}
	if s.docker != nil {
		if containers, err = s.docker.Containers(r.Context()); err != nil {
			fail(w, "list containers", err)
			return
		}
		if containers == nil {
			containers = []agentapi.Container{}
		}
	}
	writeJSON(w, agentapi.Snapshot{Time: time.Now().UTC(), Host: hs, Containers: containers})
}

// allStreams lists the Docker and journald streams. A failure in one source
// fails the listing: a partial list would make the hub think streams ended.
func (s *server) allStreams(ctx context.Context) ([]agentapi.Stream, error) {
	out := []agentapi.Stream{}
	if s.docker != nil {
		ds, err := s.docker.Streams(ctx)
		if err != nil {
			return nil, err
		}
		for _, st := range ds {
			if st.Source == "" {
				st.Source = "docker"
			}
			out = append(out, st)
		}
	}
	if s.journal != nil {
		js, err := s.journal.Streams(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, js...)
	}
	return out, nil
}

func (s *server) streams(w http.ResponseWriter, r *http.Request) {
	out, err := s.allStreams(r.Context())
	if err != nil {
		fail(w, "list streams", err)
		return
	}
	writeJSON(w, out)
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil && s.journal == nil {
		http.Error(w, "unknown stream", http.StatusNotFound)
		return
	}
	since, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("since"))
	if err != nil {
		http.Error(w, "since must be an RFC 3339 timestamp", http.StatusBadRequest)
		return
	}
	// Only names from the current stream list ever reach Docker or journalctl.
	id := r.URL.Query().Get("stream")
	known, err := s.allStreams(r.Context())
	if err != nil {
		fail(w, "list streams", err)
		return
	}
	found := false
	for _, st := range known {
		if st.ID == id {
			found = true
			break
		}
	}
	if !found {
		http.Error(w, "unknown stream", http.StatusNotFound)
		return
	}

	// Cancelling on return stops the Logs goroutine, which would otherwise
	// block on a consumer that is gone.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	var lines <-chan agentapi.LogLine
	var errs <-chan error
	if journal.Owns(id) {
		lines, errs = s.journal.Logs(ctx, id, since, true)
	} else {
		lines, errs = s.docker.Logs(ctx, id, since, true)
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	enc := json.NewEncoder(w) // appends exactly one newline per value
	for line := range lines {
		if err := enc.Encode(line); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if err := <-errs; err != nil {
		log.Printf("agent: log stream %q: %v", id, err)
	}
}

// Listen opens the agent listener. A unix socket is replaced if stale and, on
// Linux, restricted to owner and group (0660).
func Listen(address string) (net.Listener, error) {
	network, addr, err := config.ParseAddress(address)
	if err != nil {
		return nil, err
	}
	return listen(network, addr)
}

// listen is split from Listen so tests can use native paths, which
// ParseAddress rejects on Windows.
func listen(network, addr string) (net.Listener, error) {
	if network == "unix" {
		if err := removeStaleSocket(addr); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen(network, addr)
	if err != nil {
		return nil, err
	}
	if network == "unix" && runtime.GOOS == "linux" {
		if err := os.Chmod(addr, 0o660); err != nil {
			ln.Close()
			return nil, err
		}
	}
	return ln, nil
}

// removeStaleSocket deletes a leftover unix socket. Anything else at the path
// is left alone, and so is a socket that still answers: the agent may run as
// root, so a mistyped path must not destroy files or steal a live listener.
func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("listen path %s exists and is not a socket", path)
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return fmt.Errorf("listen path %s is served by a running process", path)
	}
	return os.Remove(path)
}
