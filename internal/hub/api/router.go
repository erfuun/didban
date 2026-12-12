// Package api serves the hub's browser-facing HTTP API and the web UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"didban/internal/config"
	"didban/internal/hub/alert"
	"didban/internal/hub/auth"
	"didban/internal/hub/collect"
	"didban/internal/hub/live"
	"didban/internal/hub/loki"
	"didban/internal/hub/settings"
	"didban/internal/hub/store"
	"didban/internal/hub/telegram"
)

const (
	sessionIdle   = 12 * time.Hour
	loginFailures = 5
	loginWindow   = 15 * time.Minute

	defaultPing = 15 * time.Second
	// maxStreams bounds concurrent live tails. There is one admin, but every
	// open tab holds a stream.
	maxStreams = 8
)

// Store is the persistence the API reads and writes.
type Store interface {
	ListErrors(ctx context.Context, f store.ErrorFilter) ([]store.ErrorGroup, error)
	GetError(ctx context.Context, id int64) (store.ErrorGroup, error)
	SetErrorStatus(ctx context.Context, id int64, st store.GroupStatus) error
	ErrorHourly(ctx context.Context, ids []int64, now time.Time) (map[int64][24]int, error)
	HostSeries(ctx context.Context, host string, from, to time.Time) ([]store.HostPoint, error)
	CheckPerformance(ctx context.Context, from, to time.Time, buckets int) ([]store.CheckPerf, error)
	ContainerSeries(ctx context.Context, host, container string, from, to time.Time) ([]store.ContainerPoint, error)
	Outages(ctx context.Context, host string, from, to time.Time) ([]store.Outage, error)
	ListAlertRecords(ctx context.Context, limit int) ([]store.AlertRecord, error)
	ListMutes(ctx context.Context, now time.Time) ([]store.Mute, error)
	SaveMute(ctx context.Context, m store.Mute) error
	DeleteMute(ctx context.Context, kind store.MuteKind, target string) error
	ListActionRuns(ctx context.Context, limit int) ([]store.ActionRun, error)
	GetActionRun(ctx context.Context, id int64) (store.ActionRun, error)
}

// AlertSource lists the alerts that are firing; *alert.Engine is one.
type AlertSource interface {
	Snapshot(ctx context.Context) []alert.Firing
}

// SettingsService reads and writes what the Settings page edits;
// *settings.Service is one. Nothing it returns contains a secret.
type SettingsService interface {
	Telegram(ctx context.Context) (settings.Telegram, error)
	SaveTelegram(ctx context.Context, up settings.TelegramUpdate) error
	Test(ctx context.Context) telegram.TestResult
	Thresholds(ctx context.Context) alert.Thresholds
	SaveThresholds(ctx context.Context, th alert.Thresholds) error
}

// HostLister returns the live state of every host; *collect.State is one.
type HostLister interface {
	Hosts() []collect.HostState
}

// LogQuerier runs validated log searches; *loki.Querier is one.
type LogQuerier interface {
	Query(ctx context.Context, q loki.LogQuery) ([]loki.Result, error)
}

// Config wires the API. Every field except PingEvery and Log is required.
type Config struct {
	Store Store
	Hosts HostLister
	Logs  LogQuerier
	// Alerts and Settings serve the Alerts and Settings pages.
	Alerts   AlertSource
	Settings SettingsService
	// Actions serves the Actions page; nil when no agent offers actions.
	Actions ActionService
	// PublicURL is the hub config's public_url; the Settings page says whether
	// messages carry links.
	PublicURL string
	Live      *live.Fanout[collect.LogEvent]
	// Auth serves browser session login and middleware.
	Auth *auth.Manager
	// Tokens authenticates bearer tokens for the /mcp endpoint. When nil, /mcp is disabled.
	Tokens auth.TokenStore
	// Version is reported in the MCP server's implementation metadata.
	Version string
	Apps      []config.AppLabel // display order and labels of known projects
	UI        fs.FS             // the built web UI, rooted at its index.html
	Now       func() time.Time
	Log       *slog.Logger

	PingEvery time.Duration // SSE keep-alive interval; default 15s
}

// NewAuthManager returns the session manager with the production limits:
// a 12 h idle timeout and 5 failed logins per client IP per 15 minutes.
func NewAuthManager(s auth.SessionStore, now func() time.Time) *auth.Manager {
	return &auth.Manager{
		Store:   s,
		Now:     now,
		Idle:    sessionIdle,
		Limiter: auth.NewLimiter(loginFailures, loginWindow, now),
	}
}

type server struct {
	Config
	streams chan struct{} // one slot per open live tail
}

// New returns the hub handler: the JSON API under /api/ and the UI elsewhere,
// all behind the security headers.
func New(c Config) http.Handler {
	if c.PingEvery <= 0 {
		c.PingEvery = defaultPing
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	s := &server{Config: c, streams: make(chan struct{}, maxStreams)}

	api := http.NewServeMux()
	api.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	api.HandleFunc("POST /api/login", c.Auth.Login)

	protected := func(pattern string, h http.HandlerFunc) {
		api.Handle(pattern, c.Auth.Require(h))
	}
	protected("POST /api/logout", c.Auth.Logout)
	protected("GET /api/me", c.Auth.Me)
	protected("GET /api/overview", s.overview)
	protected("GET /api/apps/{project}", s.appDetail)
	protected("GET /api/apps/{project}/{service}", s.serviceDetail)
	protected("GET /api/hosts/{host}", s.hostDetail)
	protected("GET /api/performance", s.performance)
	protected("GET /api/database", s.database)
	protected("GET /api/logs", s.logs)
	protected("GET /api/logs/context", s.logContext)
	protected("GET /api/live/logs", s.liveLogs)
	protected("GET /api/errors", s.errorList)
	protected("GET /api/errors/{id}", s.errorDetail)
	protected("POST /api/errors/{id}/status", s.errorStatus)
	protected("GET /api/alerts", s.alertsList)
	protected("POST /api/alerts/mute", s.muteSet)
	protected("POST /api/alerts/unmute", s.muteClear)
	protected("GET /api/actions", s.actionsList)
	protected("GET /api/actions/runs/{id}", s.actionRun)
	protected("POST /api/actions/{host}/{id}/run", s.actionStart)
	protected("GET /api/settings", s.settingsGet)
	protected("PUT /api/settings/telegram", s.telegramPut)
	protected("POST /api/settings/telegram/test", s.telegramTest)
	protected("PUT /api/settings/thresholds", s.thresholdsPut)
	protected("POST /api/settings/password", c.Auth.ChangePassword)

	apiH, ui := apiDispatch(api), newStatic(c.UI)
	var mcpH http.Handler
	if c.Tokens != nil {
		mcpH = auth.RequireBearer(c.Tokens, c.Now)(s.mcpHandler())
	}
	return auth.SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The decision uses the cleaned path so that "//api/x", "/./api/x",
		// "/api" or "//mcp" can never be answered with the SPA index.
		clean := path.Clean("/" + r.URL.Path)
		switch {
		case clean == "/api" || strings.HasPrefix(clean, "/api/"):
			if clean != r.URL.Path {
				writeError(w, http.StatusNotFound, "not_found")
				return
			}
			apiH.ServeHTTP(w, r)
		case clean == "/mcp" && mcpH != nil:
			if clean != r.URL.Path {
				writeError(w, http.StatusNotFound, "not_found")
				return
			}
			mcpH.ServeHTTP(w, r)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			ui.ServeHTTP(w, r)
		default:
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}))
}

// apiDispatch answers unmatched API requests with JSON instead of the mux's
// plain-text errors, keeping 405 (with Allow) apart from 404. It must never
// fall through to the UI: an unknown API path is not a page.
func apiDispatch(api *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, pattern := api.Handler(r)
		if pattern != "" {
			// ServeHTTP, not h: only the mux fills in the path values.
			api.ServeHTTP(w, r)
			return
		}
		probe := &statusProbe{header: http.Header{}}
		h.ServeHTTP(probe, r)
		if probe.status == http.StatusMethodNotAllowed {
			if allow := probe.header.Get("Allow"); allow != "" {
				w.Header().Set("Allow", allow)
			}
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		writeError(w, http.StatusNotFound, "not_found")
	})
}

// statusProbe records the status and headers of the mux's fallback handler
// and discards its body.
type statusProbe struct {
	header http.Header
	status int
}

func (p *statusProbe) Header() http.Header { return p.header }

func (p *statusProbe) Write(b []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}
	return len(b), nil
}

func (p *statusProbe) WriteHeader(code int) {
	if p.status == 0 {
		p.status = code
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func isInvalid(err error) bool { return errors.Is(err, settings.ErrInvalid) }

// writeInvalid answers a rejected setting with a message the page can show.
func writeInvalid(w http.ResponseWriter, err error) {
	msg := strings.TrimPrefix(err.Error(), settings.ErrInvalid.Error()+": ")
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid", "message": msg})
}

// readJSON decodes a small JSON request body into v, strictly. It answers the
// error itself and reports false when the request is unusable.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	// A second Decode must hit EOF: dec.More alone accepts a stray "}" or "]".
	var extra json.RawMessage
	if err := dec.Decode(v); err != nil || dec.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

// internalError logs err without request contents and answers a generic 500.
func (s *server) internalError(w http.ResponseWriter, r *http.Request, what string, err error) {
	if r.Context().Err() == nil {
		s.Log.Error("api: "+what, "route", r.Pattern, "err", err)
	}
	writeError(w, http.StatusInternalServerError, "internal")
}

// pathID parses the {id} path value; anything that is not a positive integer
// is answered as an unknown resource.
func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}
