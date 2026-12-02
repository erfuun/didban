package api

import (
	"net/http"
	"slices"
	"time"

	"didban/internal/hub/alert"
	"didban/internal/hub/settings"
	"didban/internal/hub/store"
)

const historyLimit = 100

var ruleLabels = func() map[string]string {
	m := make(map[string]string, len(alert.Rules))
	for _, r := range alert.Rules {
		m[r.ID] = r.Label
	}
	return m
}()

func ruleLabel(id string) string {
	if l, ok := ruleLabels[id]; ok {
		return l
	}
	return id
}

func (s *server) alertsList(w http.ResponseWriter, r *http.Request) {
	now := s.Now()
	out := AlertsResult{Firing: []FiringView{}, History: []HistoryView{}, Rules: []RuleView{}, Mutes: []MuteView{}, Delivery: "unset"}
	if s.Alerts != nil {
		for _, f := range s.Alerts.Snapshot(r.Context()) {
			out.Firing = append(out.Firing, FiringView{
				Key: f.Key, Rule: f.Rule, RuleLabel: ruleLabel(f.Rule), Title: f.Title, Link: f.Link,
				Severity: string(f.Severity), Since: f.Since, NotifiedAt: f.NotifiedAt, Muted: f.Muted,
			})
		}
	}
	recs, err := s.Store.ListAlertRecords(r.Context(), historyLimit)
	if err != nil {
		s.internalError(w, r, "list alert history", err)
		return
	}
	for _, h := range recs {
		out.History = append(out.History, HistoryView{
			ID: h.ID, Rule: h.Rule, RuleLabel: ruleLabel(h.Rule), Title: h.Title, Link: h.Link,
			Severity: h.Severity, Event: h.Event, FiredAt: h.FiredAt, ResolvedAt: h.ResolvedAt,
		})
	}
	mutes, err := s.Store.ListMutes(r.Context(), now)
	if err != nil {
		s.internalError(w, r, "list mutes", err)
		return
	}
	ruleMute := map[string]store.Mute{}
	for _, m := range mutes {
		out.Mutes = append(out.Mutes, MuteView{Kind: string(m.Kind), Target: m.Target, Until: m.Until, UntilResolved: m.UntilResolved})
		if m.Kind == store.MuteRule {
			ruleMute[m.Target] = m
		}
	}
	for _, ri := range alert.Rules {
		v := RuleView{ID: ri.ID, Label: ri.Label}
		if m, ok := ruleMute[ri.ID]; ok {
			v.Muted, v.MutedUntil = true, m.Until
		}
		out.Rules = append(out.Rules, v)
	}
	if s.Settings != nil {
		if tg, err := s.Settings.Telegram(r.Context()); err == nil {
			switch {
			case !tg.TokenSet || tg.ChatID == "":
				out.Delivery = "unset"
			case !tg.Enabled:
				out.Delivery = "off"
			default:
				out.Delivery = "on"
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

type muteBody struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Duration string `json:"duration"` // 1h, 1d or resolved
}

var muteDurations = map[string]time.Duration{"1h": time.Hour, "1d": 24 * time.Hour}

func (s *server) muteSet(w http.ResponseWriter, r *http.Request) {
	var b muteBody
	if !readJSON(w, r, &b) {
		return
	}
	m := store.Mute{Kind: store.MuteKind(b.Kind), Target: b.Target, CreatedAt: s.Now()}
	switch m.Kind {
	case store.MuteRule:
		if _, ok := ruleLabels[b.Target]; !ok {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
	case store.MuteAlert:
		// Only an alert that is firing can be muted: a made-up key would just
		// sit in the table.
		firing := s.Alerts != nil && slices.ContainsFunc(s.Alerts.Snapshot(r.Context()), func(f alert.Firing) bool { return f.Key == b.Target })
		if !firing {
			writeError(w, http.StatusNotFound, "not_found")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	switch d, ok := muteDurations[b.Duration]; {
	case ok:
		m.Until = m.CreatedAt.Add(d)
	case b.Duration == "resolved" && m.Kind == store.MuteAlert:
		m.UntilResolved = true
	default:
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.Store.SaveMute(r.Context(), m); err != nil {
		s.internalError(w, r, "save mute", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) muteClear(w http.ResponseWriter, r *http.Request) {
	var b muteBody
	if !readJSON(w, r, &b) {
		return
	}
	if b.Kind != string(store.MuteRule) && b.Kind != string(store.MuteAlert) || b.Target == "" {
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	if err := s.Store.DeleteMute(r.Context(), store.MuteKind(b.Kind), b.Target); err != nil {
		s.internalError(w, r, "delete mute", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) settingsGet(w http.ResponseWriter, r *http.Request) {
	if s.Settings == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	tg, err := s.Settings.Telegram(r.Context())
	if err != nil {
		s.internalError(w, r, "read telegram settings", err)
		return
	}
	writeJSON(w, http.StatusOK, SettingsResult{
		Telegram: tg, Thresholds: s.Settings.Thresholds(r.Context()), Defaults: alert.DefaultThresholds(),
		LinksEnabled: s.PublicURL != "",
	})
}

// telegramBody is the form of the Telegram settings. A missing or null token
// or proxyUrl keeps what is saved; an empty string clears it.
type telegramBody struct {
	Enabled  bool    `json:"enabled"`
	APIBase  string  `json:"apiBase"`
	ProxyURL *string `json:"proxyUrl"`
	Token    *string `json:"token"`
	ChatID   string  `json:"chatId"`
	ThreadID int     `json:"threadId"`
}

func (s *server) telegramPut(w http.ResponseWriter, r *http.Request) {
	if s.Settings == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	var b telegramBody
	if !readJSON(w, r, &b) {
		return
	}
	err := s.Settings.SaveTelegram(r.Context(), settings.TelegramUpdate{
		Enabled: b.Enabled, APIBase: b.APIBase, ProxyURL: b.ProxyURL, Token: b.Token, ChatID: b.ChatID, ThreadID: b.ThreadID,
	})
	if isInvalid(err) {
		writeInvalid(w, err)
		return
	}
	if err != nil {
		s.internalError(w, r, "save telegram settings", err)
		return
	}
	tg, err := s.Settings.Telegram(r.Context())
	if err != nil {
		s.internalError(w, r, "read telegram settings", err)
		return
	}
	writeJSON(w, http.StatusOK, tg)
}

func (s *server) telegramTest(w http.ResponseWriter, r *http.Request) {
	if s.Settings == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	// The result carries the failure as data: a message that did not arrive is
	// an answer, not a server error. It never contains the token.
	writeJSON(w, http.StatusOK, s.Settings.Test(r.Context()))
}

func (s *server) thresholdsPut(w http.ResponseWriter, r *http.Request) {
	if s.Settings == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	th := alert.DefaultThresholds()
	if !readJSON(w, r, &th) {
		return
	}
	if err := s.Settings.SaveThresholds(r.Context(), th); err != nil {
		if isInvalid(err) {
			writeInvalid(w, err)
			return
		}
		s.internalError(w, r, "save thresholds", err)
		return
	}
	writeJSON(w, http.StatusOK, s.Settings.Thresholds(r.Context()))
}
