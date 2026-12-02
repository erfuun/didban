package main

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
	"didban/internal/hub/alert"
	"didban/internal/hub/collect"
	"didban/internal/hub/store"
)

type recNotifier struct {
	mu   sync.Mutex
	sent []string
}

func (r *recNotifier) Send(_ context.Context, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, text)
	return nil
}

func newAlerting_(t *testing.T) (*alerting, *recNotifier, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := config.Hub{PublicURL: "https://hub.example:8443", Apps: []config.AppLabel{{Project: "afraz-prod", Label: "Afraz"}}}
	a := newAlerting(cfg, st, &collect.State{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	n := &recNotifier{}
	a.engine.Notify = n
	return a, n, st
}

var webStream = agentapi.Stream{ID: "c", Project: "afraz-prod", Service: "web"}

func TestNewErrorGroupIsAnnouncedWithAppLabelAndLink(t *testing.T) {
	a, n, st := newAlerting_(t)
	g := store.ErrorGroup{ID: 12, Title: "KeyError: 'org_unit'", Project: "afraz-prod"}
	a.onError(g, store.ChangeNew, webStream, time.Now())
	a.engine.Tick(context.Background(), a.input(time.Now()))
	if len(n.sent) != 1 {
		t.Fatalf("messages = %d", len(n.sent))
	}
	m := n.sent[0]
	if !strings.Contains(m, "Afraz · web: KeyError") || !strings.Contains(m, `href="https://hub.example:8443/errors/12"`) {
		t.Errorf("message:\n%s", m)
	}
	if recs, _ := st.ListAlertRecords(context.Background(), 5); len(recs) != 1 || !recs[0].Event {
		t.Errorf("history = %+v", recs)
	}

	g.Title = "KeyError: 'org_unit'"
	a.onError(g, store.ChangeRegressed, webStream, time.Now())
	a.engine.Tick(context.Background(), a.input(time.Now()))
	if len(n.sent) != 2 || !strings.Contains(n.sent[1], "back after it was resolved") {
		t.Errorf("a regression is announced again: %v", n.sent)
	}
}

func TestOldOccurrencesDoNotAnnounceNewErrors(t *testing.T) {
	a, n, _ := newAlerting_(t)
	g := store.ErrorGroup{ID: 1, Title: "t", Project: "afraz-prod"}
	// A backfill or a replay after an outage: the group is new to the hub, but not news.
	a.onError(g, store.ChangeNew, webStream, time.Now().Add(-time.Hour))
	a.onError(g, store.ChangeNone, webStream, time.Now())
	a.engine.Tick(context.Background(), a.input(time.Now()))
	if len(n.sent) != 0 {
		t.Errorf("messages = %v", n.sent)
	}
}

func TestErrorBurstFiresFromTheSinkHook(t *testing.T) {
	a, n, _ := newAlerting_(t)
	g := store.ErrorGroup{ID: 7, Title: "ValueError", Project: "afraz-prod"}
	now := time.Now()
	for i := 0; i < 20; i++ {
		a.onError(g, store.ChangeNone, webStream, now.Add(-time.Duration(i)*time.Second))
	}
	a.engine.Tick(context.Background(), a.input(now))
	if len(n.sent) != 1 || !strings.Contains(n.sent[0], "20 times in 5 min") || !strings.Contains(n.sent[0], "/errors/7") {
		t.Errorf("messages = %v", n.sent)
	}
	var _ alert.Notifier = n
}

func TestAlertInputUsesLiveStateAndLabels(t *testing.T) {
	a, _, _ := newAlerting_(t)
	a.state.Register("risweb")
	in := a.input(time.Now())
	if len(in.Hosts) != 1 || in.Hosts[0].Name != "risweb" || in.AppLabel("afraz-prod") != "Afraz" || in.AppLabel("other") != "other" {
		t.Errorf("input = %+v", in)
	}
}
