package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
	"didban/internal/hub/alert"
	"didban/internal/hub/collect"
	"didban/internal/hub/settings"
	"didban/internal/hub/store"
)

const (
	// alertEvery is how often the alert rules look at live state; agents are
	// polled every 15 s, so this sees every new snapshot.
	alertEvery = 15 * time.Second
	// staleErrorAge is how old an error occurrence may be and still announce
	// a new error group: older ones come from a backfill or a replay after an
	// outage, and would flood the chat with news that is not new.
	staleErrorAge   = 10 * time.Minute
	settingsTimeout = 5 * time.Second
)

// alerting ties the alert engine to the hub's live state and storage.
type alerting struct {
	cfg      config.Hub
	engine   *alert.Engine
	eval     *alert.Evaluator
	settings *settings.Service
	state    *collect.State
	store    *store.Store
	log      *slog.Logger
}

func newAlerting(cfg config.Hub, st *store.Store, state *collect.State, log *slog.Logger) *alerting {
	svc := &settings.Service{KV: st}
	ev := alert.NewEvaluator()
	a := &alerting{cfg: cfg, eval: ev, settings: svc, state: state, store: st, log: log}
	a.engine = &alert.Engine{
		Store: st, Notify: svc, Eval: ev, BaseURL: cfg.PublicURL, Log: log,
		Thresholds: func() alert.Thresholds {
			ctx, cancel := context.WithTimeout(context.Background(), settingsTimeout)
			defer cancel()
			return svc.Thresholds(ctx)
		},
	}
	return a
}

func (a *alerting) appLabel(project string) string {
	for _, l := range a.cfg.Apps {
		if l.Project == project {
			return l.Label
		}
	}
	return project
}

func (a *alerting) input(now time.Time) alert.Input {
	return alert.Input{Now: now, Hosts: a.state.Hosts(), AppLabel: a.appLabel}
}

// onError is the sink's hook: it counts every occurrence for the burst rule
// and announces a group that is new or has come back.
func (a *alerting) onError(g store.ErrorGroup, change store.Change, st agentapi.Stream, at time.Time) {
	a.eval.RecordError(alert.GroupInfo{ID: g.ID, Title: g.Title, Project: g.Project, Service: st.Service}, at)
	if change == store.ChangeNone || time.Since(at) > staleErrorAge {
		return
	}
	who := a.appLabel(g.Project)
	if st.Service != "" {
		who += " · " + st.Service
	}
	ev := alert.Event{
		Rule: alert.RuleNewError, Severity: alert.Warning, Link: fmt.Sprintf("/errors/%d", g.ID),
		Key: fmt.Sprintf("new-error:%d", g.ID), Title: who + ": " + g.Title,
	}
	if change == store.ChangeRegressed {
		ev.Key = fmt.Sprintf("regressed:%d:%d", g.ID, at.Unix())
		ev.Title = who + ": " + g.Title + " (back after it was resolved)"
	}
	ctx, cancel := context.WithTimeout(context.Background(), settingsTimeout)
	defer cancel()
	a.engine.Event(ctx, ev)
}

// run evaluates the rules on an interval and sends the daily summary, until
// ctx ends.
func (a *alerting) run(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.engine.RunHeartbeat(ctx, a.store, a.cfg.HeartbeatOffset(), a.cfg.Location(),
			func(ctx context.Context) (alert.Input, alert.HeartbeatExtra) {
				now := time.Now()
				n, err := a.store.CountErrorGroupsSince(ctx, now.Add(-24*time.Hour))
				if err != nil {
					a.log.Error("count new errors", "err", err)
				}
				return a.input(now), alert.HeartbeatExtra{NewErrors24h: n}
			})
	}()
	t := time.NewTicker(alertEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			<-done
			return
		case <-t.C:
			a.engine.Tick(ctx, a.input(time.Now()))
		}
	}
}
