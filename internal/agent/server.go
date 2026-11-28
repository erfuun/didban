// Package agent serves the read-only agent API that the hub polls over mTLS.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"sync"
	"time"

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

type server struct {
	name   string
	docker DockerSource

	// host.Reader keeps CPU deltas between calls, so reads are serialized.
	hostMu sync.Mutex
	host   HostReader
}

// NewServer returns the agent API handler. Only GET is routed; the mux answers
// other methods with 405. The agent has no write or exec endpoints.
func NewServer(name string, hostR HostReader, dockerSrc DockerSource) http.Handler {
	s := &server{name: name, host: hostR, docker: dockerSrc}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", s.info)
	mux.HandleFunc("GET /v1/snapshot", s.snapshot)
	mux.HandleFunc("GET /v1/streams", s.streams)
	mux.HandleFunc("GET /v1/logs", s.logs)
	return mux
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
	writeJSON(w, agentapi.Info{Name: s.name, Version: agentapi.Version, Capabilities: caps})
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

func (s *server) streams(w http.ResponseWriter, r *http.Request) {
	out := []agentapi.Stream{}
	if s.docker != nil {
		var err error
		if out, err = s.docker.Streams(r.Context()); err != nil {
			fail(w, "list streams", err)
			return
		}
		if out == nil {
			out = []agentapi.Stream{}
		}
	}
	writeJSON(w, out)
}

func (s *server) logs(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		http.Error(w, "unknown stream", http.StatusNotFound)
		return
	}
	since, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("since"))
	if err != nil {
		http.Error(w, "since must be an RFC 3339 timestamp", http.StatusBadRequest)
		return
	}
	// Only names from the current stream list ever reach the Docker API.
	id := r.URL.Query().Get("stream")
	known, err := s.docker.Streams(r.Context())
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
	lines, errs := s.docker.Logs(ctx, id, since, true)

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
	if network == "unix" {
		if err := os.Remove(addr); err != nil && !errors.Is(err, os.ErrNotExist) {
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
