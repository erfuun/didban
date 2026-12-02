// Package settings holds what the operator configures in the UI: the Telegram
// target and the alert thresholds. It is the only place that holds the bot
// token, and nothing that leaves it contains the token.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"didban/internal/hub/alert"
	"didban/internal/hub/store"
	"didban/internal/hub/telegram"
)

const (
	telegramKey   = "telegram"
	thresholdsKey = "thresholds"
)

// KV is the key-value storage; *store.Store implements it.
type KV interface {
	GetSetting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// ErrInvalid wraps a rejected setting; its message is safe to show.
var ErrInvalid = errors.New("invalid setting")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

var (
	tokenRE = regexp.MustCompile(`^[A-Za-z0-9:_-]{10,200}$`)
	chatRE  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,63})$`)
)

// stored is what is kept in the database.
type stored struct {
	Enabled  bool   `json:"enabled"`
	APIBase  string `json:"apiBase"`
	ProxyURL string `json:"proxyUrl"`
	Token    string `json:"token"`
	ChatID   string `json:"chatId"`
	ThreadID int    `json:"threadId"`
}

// Telegram is the Telegram target as the UI sees it: the token is never part
// of it, only whether one is saved.
type Telegram struct {
	Enabled  bool   `json:"enabled"`
	APIBase  string `json:"apiBase"`
	ProxyURL string `json:"proxyUrl"` // without credentials
	// ProxyAuth says the saved proxy URL has a user name and password.
	ProxyAuth bool   `json:"proxyAuth"`
	TokenSet  bool   `json:"tokenSet"`
	ChatID    string `json:"chatId"`
	ThreadID  int    `json:"threadId"`
}

// TelegramUpdate is a change to the Telegram target. A nil Token or ProxyURL
// keeps the saved value, so the UI can resubmit the form without knowing either.
type TelegramUpdate struct {
	Enabled  bool
	APIBase  string
	ProxyURL *string
	Token    *string
	ChatID   string
	ThreadID int
}

// Service reads and writes the settings and sends messages with them.
type Service struct {
	KV KV

	mu       sync.Mutex
	clientOf stored // the config the cached client was built from
	client   *telegram.Client
}

func (s *Service) load(ctx context.Context) (stored, error) {
	raw, err := s.KV.GetSetting(ctx, telegramKey)
	if errors.Is(err, store.ErrNotFound) {
		return stored{APIBase: telegram.DefaultAPIBase}, nil
	}
	if err != nil {
		return stored{}, err
	}
	var st stored
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return stored{}, fmt.Errorf("the saved Telegram settings are unreadable: %w", err)
	}
	if st.APIBase == "" {
		st.APIBase = telegram.DefaultAPIBase
	}
	return st, nil
}

// Telegram returns the saved target without its secrets.
func (s *Service) Telegram(ctx context.Context) (Telegram, error) {
	st, err := s.load(ctx)
	if err != nil {
		return Telegram{}, err
	}
	v := Telegram{Enabled: st.Enabled, APIBase: st.APIBase, TokenSet: st.Token != "", ChatID: st.ChatID, ThreadID: st.ThreadID}
	if st.ProxyURL != "" {
		if u, err := url.Parse(st.ProxyURL); err == nil {
			v.ProxyAuth = u.User != nil
			u.User = nil
			v.ProxyURL = u.String()
		}
	}
	return v, nil
}

// SaveTelegram validates and stores a change. The error is safe to show.
func (s *Service) SaveTelegram(ctx context.Context, up TelegramUpdate) error {
	cur, err := s.load(ctx)
	if err != nil {
		// Unreadable settings are replaced rather than blocking the fix.
		cur = stored{}
	}
	base, err := telegram.ValidateAPIBase(strings.TrimSpace(up.APIBase))
	if err != nil {
		return invalid("%v", err)
	}
	next := stored{Enabled: up.Enabled, APIBase: base, Token: cur.Token, ProxyURL: cur.ProxyURL}
	if up.ProxyURL != nil {
		p := strings.TrimSpace(*up.ProxyURL)
		if err := telegram.ValidateProxy(p); err != nil {
			return invalid("%v", err)
		}
		next.ProxyURL = p
	}
	if up.Token != nil {
		t := strings.TrimSpace(*up.Token)
		if t != "" && !tokenRE.MatchString(t) {
			return invalid("the bot token has an unexpected format")
		}
		next.Token = t
	}
	next.ChatID = strings.TrimSpace(up.ChatID)
	if next.ChatID != "" && !chatRE.MatchString(next.ChatID) {
		return invalid("the chat ID must be a number such as -1001234567890, or @channelname")
	}
	if up.ThreadID < 0 {
		return invalid("the thread ID must not be negative")
	}
	next.ThreadID = up.ThreadID
	if next.Enabled && (next.Token == "" || next.ChatID == "") {
		return invalid("a bot token and a chat ID are needed to turn alerts on")
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return s.KV.SetSetting(ctx, telegramKey, string(b))
}

// errNotReady explains why nothing can be sent. It is shown to the operator.
var errNotReady = errors.New("Telegram is not set up: save a bot token and a chat ID first")

// clientFor returns a client for the saved settings, reusing the last one
// while the settings are unchanged so its connections are reused too.
func (s *Service) clientFor(ctx context.Context, requireEnabled bool) (*telegram.Client, error) {
	st, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	if st.Token == "" || st.ChatID == "" || (requireEnabled && !st.Enabled) {
		return nil, alert.ErrNotConfigured
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil && s.clientOf == st {
		return s.client, nil
	}
	c, err := telegram.New(telegram.Config{APIBase: st.APIBase, ProxyURL: st.ProxyURL, Token: st.Token, ChatID: st.ChatID, ThreadID: st.ThreadID})
	if err != nil {
		return nil, err
	}
	s.client, s.clientOf = c, st
	return c, nil
}

// Send implements alert.Notifier. It reads the settings on every call, so a
// change in the UI applies to the next message.
func (s *Service) Send(ctx context.Context, htmlText string) error {
	c, err := s.clientFor(ctx, true)
	if err != nil {
		return err
	}
	return c.Send(ctx, htmlText)
}

// Test sends a test message with the saved settings, whether or not alerts
// are turned on, and says which path it took and why it failed.
func (s *Service) Test(ctx context.Context) telegram.TestResult {
	c, err := s.clientFor(ctx, false)
	if errors.Is(err, alert.ErrNotConfigured) {
		return telegram.TestResult{Error: errNotReady.Error()}
	}
	if err != nil {
		return telegram.TestResult{Error: err.Error()}
	}
	return c.Test(ctx)
}

// Thresholds returns the saved thresholds. A value missing from what was
// saved takes its default, so adding a threshold later needs no migration.
func (s *Service) Thresholds(ctx context.Context) alert.Thresholds {
	th := alert.DefaultThresholds()
	raw, err := s.KV.GetSetting(ctx, thresholdsKey)
	if err != nil {
		return th
	}
	if err := json.Unmarshal([]byte(raw), &th); err != nil || th.Validate() != nil {
		return alert.DefaultThresholds() // never run on numbers that cannot be right
	}
	return th
}

// SaveThresholds validates and stores the thresholds.
func (s *Service) SaveThresholds(ctx context.Context, th alert.Thresholds) error {
	if th.IgnoreServices == nil {
		th.IgnoreServices = []string{}
	}
	if err := th.Validate(); err != nil {
		return invalid("%v", err)
	}
	b, err := json.Marshal(th)
	if err != nil {
		return err
	}
	return s.KV.SetSetting(ctx, thresholdsKey, string(b))
}
