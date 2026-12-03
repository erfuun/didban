package api

import (
	"context"
	"errors"
	"net/http"

	"didban/internal/hub/actions"
	"didban/internal/hub/store"
)

// ActionService lists and starts named actions; *actions.Service is one.
type ActionService interface {
	Catalog(ctx context.Context, hosts []string) []actions.HostActions
	Start(ctx context.Context, host, id, actor string) (store.ActionRun, error)
}

const actionHistory = 50

func runView(r store.ActionRun, withOutput bool) RunView {
	v := RunView{
		ID: r.ID, Host: r.Host, Action: r.ActionID, Label: r.Label, Project: r.Project, Service: r.Service,
		Kind: r.Kind, Actor: r.Actor, State: r.State, ExitCode: r.ExitCode, Error: r.Error, StartedAt: r.StartedAt,
	}
	if !r.FinishedAt.IsZero() {
		f := r.FinishedAt
		v.FinishedAt = &f
	}
	if withOutput {
		v.Output = r.Output
	}
	return v
}

func (s *server) actionsList(w http.ResponseWriter, r *http.Request) {
	out := ActionsResult{Hosts: []HostActionsView{}, Runs: []RunView{}}
	if s.Actions == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	runs, err := s.Store.ListActionRuns(r.Context(), actionHistory)
	if err != nil {
		s.internalError(w, r, "list action runs", err)
		return
	}
	type key struct{ host, id string }
	last, running := map[key]store.ActionRun{}, map[key]int64{}
	for _, run := range runs { // newest first
		k := key{run.Host, run.ActionID}
		if _, ok := last[k]; !ok {
			last[k] = run
		}
		if _, ok := running[k]; !ok && run.State == store.RunRunning {
			running[k] = run.ID
		}
		out.Runs = append(out.Runs, runView(run, false))
	}
	var names []string
	for _, h := range s.Hosts.Hosts() {
		names = append(names, h.Name)
	}
	for _, h := range s.Actions.Catalog(r.Context(), names) {
		if !h.Available && h.Err == nil {
			continue // a host without actions has nothing to show
		}
		hv := HostActionsView{Host: h.Host, Reachable: h.Err == nil, Actions: []ActionView{}}
		for _, a := range h.Actions {
			k := key{h.Host, a.ID}
			av := ActionView{
				ID: a.ID, Label: a.Label, Project: a.Project, Service: a.Service, Kind: a.Kind,
				Command: a.Command, Confirm: a.Confirm, Running: a.Running != "" || running[k] != 0, RunID: running[k],
			}
			if l, ok := last[k]; ok {
				lv := runView(l, false)
				av.Last = &lv
			}
			hv.Actions = append(hv.Actions, av)
		}
		out.Hosts = append(out.Hosts, hv)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) actionRun(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	run, err := s.Store.GetActionRun(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if err != nil {
		s.internalError(w, r, "read action run", err)
		return
	}
	writeJSON(w, http.StatusOK, runView(run, true))
}

// actionStart starts one action. The request carries no body: the host and the
// action id in the path are all the hub passes on, and the agent only runs an
// id from its own compiled-in list. CSRF is enforced by the session middleware.
func (s *server) actionStart(w http.ResponseWriter, r *http.Request) {
	if s.Actions == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	run, err := s.Actions.Start(r.Context(), r.PathValue("host"), r.PathValue("id"), actions.Actor)
	switch {
	case errors.Is(err, actions.ErrUnknownHost), errors.Is(err, actions.ErrUnknown):
		writeError(w, http.StatusNotFound, "not_found")
	case errors.Is(err, actions.ErrBusy):
		writeError(w, http.StatusConflict, "busy")
	case errors.Is(err, actions.ErrUnavailable):
		s.Log.Warn("api: action not started", "host", r.PathValue("host"), "action", r.PathValue("id"), "err", err)
		writeError(w, http.StatusBadGateway, "agent_unavailable")
	case err != nil:
		s.internalError(w, r, "start action", err)
	default:
		writeJSON(w, http.StatusAccepted, runView(run, false))
	}
}
