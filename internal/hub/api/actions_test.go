package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/hub/actions"
	"didban/internal/hub/store"
)

type fakeActionSvc struct {
	catalog []actions.HostActions
	start   func(host, id, actor string) (store.ActionRun, error)
	got     [][3]string
}

func (f *fakeActionSvc) Catalog(_ context.Context, hosts []string) []actions.HostActions {
	_ = hosts
	return f.catalog
}

func (f *fakeActionSvc) Start(_ context.Context, host, id, actor string) (store.ActionRun, error) {
	f.got = append(f.got, [3]string{host, id, actor})
	return f.start(host, id, actor)
}

var webAction = agentapi.Action{ID: "afraz-restart-web", Label: "Restart web", Project: "afraz-prod", Service: "web",
	Kind: agentapi.ActionRestart, Confirm: "Restart afraz-prod/web."}

func actionEnv(t *testing.T, svc *fakeActionSvc) *env {
	t.Helper()
	e := newEnv(t, func(c *Config) { c.Actions = svc })
	e.state.Register("risweb")
	return e
}

func okStart(host, id, actor string) (store.ActionRun, error) {
	return store.ActionRun{ID: 7, Host: host, ActionID: id, Label: "Restart web", Project: "afraz-prod", Service: "web",
		Kind: "restart", Actor: actor, State: store.RunRunning, StartedAt: time.Now().UTC()}, nil
}

func TestActionsListShapesAndHistory(t *testing.T) {
	svc := &fakeActionSvc{catalog: []actions.HostActions{
		{Host: "risweb", Available: true, Actions: []agentapi.Action{webAction, {ID: "afraz-search-reindex", Label: "Reindex", Project: "afraz-prod", Service: "web", Kind: agentapi.ActionExec, Command: "python manage.py search_reindex", Confirm: "Run it."}}},
		{Host: "risdb"}, // up, no actions: not shown
		{Host: "other", Err: errors.New("connection refused")},
	}}
	e := actionEnv(t, svc)
	ctx := context.Background()
	id, _ := e.store.CreateActionRun(ctx, store.ActionRun{Host: "risweb", ActionID: "afraz-search-reindex", Label: "Reindex", Project: "afraz-prod",
		Service: "web", Kind: "exec", Actor: "admin", AgentRun: "a1", StartedAt: e.now})
	done, _ := e.store.GetActionRun(ctx, id)
	done.State, done.Output, done.FinishedAt = store.RunOK, "SECRET-OUTPUT", e.now.Add(4*time.Second)
	_ = e.store.UpdateActionRun(ctx, done)
	rid, _ := e.store.CreateActionRun(ctx, store.ActionRun{Host: "risweb", ActionID: "afraz-restart-web", Label: "Restart web", Project: "afraz-prod",
		Service: "web", Kind: "restart", Actor: "admin", AgentRun: "a2", StartedAt: e.now.Add(time.Minute)})

	raw, _ := io.ReadAll(e.get("/api/actions").Body)
	if strings.Contains(string(raw), "SECRET-OUTPUT") {
		t.Errorf("the list carries run output: %s", raw)
	}
	var r ActionsResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Hosts) != 2 || r.Hosts[0].Host != "risweb" || !r.Hosts[0].Reachable || len(r.Hosts[0].Actions) != 2 {
		t.Fatalf("hosts = %+v", r.Hosts)
	}
	if h := r.Hosts[1]; h.Host != "other" || h.Reachable || h.Actions == nil || len(h.Actions) != 0 {
		t.Errorf("unreachable host = %+v", h)
	}
	web, reindex := r.Hosts[0].Actions[0], r.Hosts[0].Actions[1]
	if !web.Running || web.RunID != rid || web.Last == nil || web.Last.State != store.RunRunning || web.Last.FinishedAt != nil {
		t.Errorf("web = %+v", web)
	}
	if reindex.Running || reindex.Last == nil || reindex.Last.State != store.RunOK || reindex.Last.FinishedAt == nil || reindex.Command != "python manage.py search_reindex" {
		t.Errorf("reindex = %+v", reindex)
	}
	if len(r.Runs) != 2 || r.Runs[0].ID != rid || r.Runs[0].Output != "" {
		t.Errorf("runs = %+v", r.Runs)
	}
}

func TestActionsListWithoutServiceIsEmptyArrays(t *testing.T) {
	e := newEnv(t)
	raw, _ := io.ReadAll(e.get("/api/actions").Body)
	if strings.TrimSpace(string(raw)) != `{"hosts":[],"runs":[]}` {
		t.Errorf("body = %s", raw)
	}
	if resp := e.do("POST", "/api/actions/risweb/afraz-restart-web/run", ""); resp.StatusCode != http.StatusNotFound {
		t.Errorf("start without a service = %d", resp.StatusCode)
	}
}

func TestActionStartPassesOnlyHostIDAndActor(t *testing.T) {
	svc := &fakeActionSvc{start: okStart}
	e := actionEnv(t, svc)
	resp := e.do("POST", "/api/actions/risweb/afraz-restart-web/run", "")
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var v RunView
	_ = json.NewDecoder(resp.Body).Decode(&v)
	if v.ID != 7 || v.Actor != "admin" || v.State != store.RunRunning || v.Output != "" {
		t.Errorf("view = %+v", v)
	}
	if len(svc.got) != 1 || svc.got[0] != [3]string{"risweb", "afraz-restart-web", "admin"} {
		t.Errorf("service got %v", svc.got)
	}
}

func TestActionStartNeedsLoginAndCSRFAndPOST(t *testing.T) {
	svc := &fakeActionSvc{start: okStart}
	e := actionEnv(t, svc)
	const p = "/api/actions/risweb/afraz-restart-web/run"
	if got := e.do("POST", p, "", noAuth).StatusCode; got != http.StatusUnauthorized {
		t.Errorf("no session = %d", got)
	}
	if got := e.do("POST", p, "", noCSRF).StatusCode; got != http.StatusForbidden {
		t.Errorf("no CSRF = %d", got)
	}
	if got := e.get(p).StatusCode; got != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d", got)
	}
	if got := e.do("PUT", p, "").StatusCode; got != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d", got)
	}
	if len(svc.got) != 0 {
		t.Errorf("something started: %v", svc.got)
	}
	for _, path := range []string{"/api/actions", "/api/actions/runs/1"} {
		if got := e.do("GET", path, "", noAuth).StatusCode; got != http.StatusUnauthorized {
			t.Errorf("GET %s without a session = %d", path, got)
		}
	}
}

func TestActionStartErrorMapping(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want int
		code string
	}{
		"unknown action": {actions.ErrUnknown, 404, "not_found"},
		"unknown host":   {actions.ErrUnknownHost, 404, "not_found"},
		"busy":           {actions.ErrBusy, 409, "busy"},
		"agent down":     {errors.Join(actions.ErrUnavailable, errors.New("dial tcp 10.0.0.1: secret detail")), 502, "agent_unavailable"},
		"other":          {errors.New("db exploded: secret detail"), 500, "internal"},
	} {
		svc := &fakeActionSvc{start: func(string, string, string) (store.ActionRun, error) { return store.ActionRun{}, c.err }}
		e := actionEnv(t, svc)
		resp := e.do("POST", "/api/actions/risweb/x/run", "")
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != c.want || !strings.Contains(string(body), `"`+c.code+`"`) || strings.Contains(string(body), "secret detail") {
			t.Errorf("%s: %d %s", name, resp.StatusCode, body)
		}
	}
}

func TestActionRunDetailCarriesOutput(t *testing.T) {
	e := actionEnv(t, &fakeActionSvc{})
	ctx := context.Background()
	id, _ := e.store.CreateActionRun(ctx, store.ActionRun{Host: "risweb", ActionID: "a", Label: "A", Project: "p", Service: "s", Kind: "exec",
		Actor: "admin", AgentRun: "r", StartedAt: e.now})
	r, _ := e.store.GetActionRun(ctx, id)
	r.State, r.ExitCode, r.Output, r.FinishedAt = store.RunFailed, 2, "line 1\nline 2\n", e.now.Add(time.Second)
	_ = e.store.UpdateActionRun(ctx, r)
	var v RunView
	resp := e.get("/api/actions/runs/1")
	_ = json.NewDecoder(resp.Body).Decode(&v)
	if resp.StatusCode != 200 || v.Output != "line 1\nline 2\n" || v.State != store.RunFailed || v.ExitCode != 2 || v.FinishedAt == nil {
		t.Errorf("detail = %d %+v", resp.StatusCode, v)
	}
	for _, p := range []string{"/api/actions/runs/99", "/api/actions/runs/0", "/api/actions/runs/x"} {
		if got := e.get(p).StatusCode; got != http.StatusNotFound {
			t.Errorf("%s = %d", p, got)
		}
	}
}
