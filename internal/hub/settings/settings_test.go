package settings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"didban/internal/hub/alert"
	"didban/internal/hub/store"
)

const token = "123456789:AAH-secret_TOKEN-value-1234567890"

type memKV struct {
	mu sync.Mutex
	m  map[string]string
}

func newKV() *memKV { return &memKV{m: map[string]string{}} }

func (k *memKV) GetSetting(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.m[key]
	if !ok {
		return "", store.ErrNotFound
	}
	return v, nil
}

func (k *memKV) SetSetting(_ context.Context, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.m[key] = value
	return nil
}

func ptr(s string) *string { return &s }

func good() TelegramUpdate {
	return TelegramUpdate{Enabled: true, APIBase: "https://api.telegram.org", Token: ptr(token), ChatID: "-1001234567890", ThreadID: 7}
}

func TestDefaultsBeforeAnythingIsSaved(t *testing.T) {
	s := &Service{KV: newKV()}
	v, err := s.Telegram(context.Background())
	if err != nil || v.Enabled || v.TokenSet || v.APIBase != "https://api.telegram.org" || v.ChatID != "" {
		t.Errorf("defaults = %+v, %v", v, err)
	}
	if err := s.Send(context.Background(), "x"); !errors.Is(err, alert.ErrNotConfigured) {
		t.Errorf("Send = %v", err)
	}
	if r := s.Test(context.Background()); r.OK || !strings.Contains(r.Error, "not set up") {
		t.Errorf("Test = %+v", r)
	}
}

func TestSaveValidatesEverything(t *testing.T) {
	ctx := context.Background()
	for name, mutate := range map[string]func(*TelegramUpdate){
		"plain http base":       func(u *TelegramUpdate) { u.APIBase = "http://api.telegram.org" },
		"bad proxy":             func(u *TelegramUpdate) { u.ProxyURL = ptr("ftp://h") },
		"token with a slash":    func(u *TelegramUpdate) { u.Token = ptr("123:abc/../../x") },
		"short token":           func(u *TelegramUpdate) { u.Token = ptr("12:ab") },
		"chat that is text":     func(u *TelegramUpdate) { u.ChatID = "my chat" },
		"negative thread":       func(u *TelegramUpdate) { u.ThreadID = -1 },
		"enabled without chat":  func(u *TelegramUpdate) { u.ChatID = "" },
		"enabled without token": func(u *TelegramUpdate) { u.Token = ptr("") },
	} {
		s := &Service{KV: newKV()}
		up := good()
		mutate(&up)
		err := s.SaveTelegram(ctx, up)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), token) {
			t.Errorf("%s: the error repeats the token", name)
		}
	}
	// Channel names and an empty target are fine while alerts are off.
	s := &Service{KV: newKV()}
	if err := s.SaveTelegram(ctx, TelegramUpdate{APIBase: "https://tapi.bale.ai/", ChatID: "@mychannel"}); err != nil {
		t.Errorf("a channel with alerts off: %v", err)
	}
}

func TestViewNeverContainsTheTokenOrProxyCredentials(t *testing.T) {
	ctx := context.Background()
	s := &Service{KV: newKV()}
	up := good()
	up.ProxyURL = ptr("socks5://user:hunter2@proxy.example:1080")
	if err := s.SaveTelegram(ctx, up); err != nil {
		t.Fatal(err)
	}
	v, _ := s.Telegram(ctx)
	raw, _ := json.Marshal(v)
	for _, secret := range []string{token, "AAH", "hunter2", "user:"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the view %s contains %q", raw, secret)
		}
	}
	if !v.TokenSet || !v.ProxyAuth || v.ProxyURL != "socks5://proxy.example:1080" || v.ChatID != "-1001234567890" || v.ThreadID != 7 {
		t.Errorf("view = %+v", v)
	}
}

func TestOmittedSecretsAreKeptAndEmptyOnesClear(t *testing.T) {
	ctx := context.Background()
	s := &Service{KV: newKV()}
	up := good()
	up.ProxyURL = ptr("http://user:pw@proxy.example:3128")
	if err := s.SaveTelegram(ctx, up); err != nil {
		t.Fatal(err)
	}
	// The form is saved again without touching either secret.
	again := good()
	again.Token, again.ProxyURL, again.ChatID = nil, nil, "-1009999"
	if err := s.SaveTelegram(ctx, again); err != nil {
		t.Fatal(err)
	}
	st, _ := s.load(ctx)
	if st.Token != token || st.ProxyURL != "http://user:pw@proxy.example:3128" || st.ChatID != "-1009999" {
		t.Errorf("kept = %+v", st)
	}
	// An explicit empty string clears.
	clear := good()
	clear.Token, clear.ProxyURL = ptr(""), ptr("")
	clear.Enabled = false
	if err := s.SaveTelegram(ctx, clear); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Telegram(ctx); v.TokenSet || v.ProxyURL != "" || v.ProxyAuth {
		t.Errorf("cleared = %+v", v)
	}
}

// bot records the messages it receives.
func bot(t *testing.T, status int) (url string, got func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path+" "+string(b))
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), paths...) }
}

// withHTTPBase stores a target whose API base is plain HTTP, which SaveTelegram
// refuses by design, so the test can reach a local fake.
func withHTTPBase(t *testing.T, kv *memKV, base string, enabled bool, chat string) {
	t.Helper()
	b, _ := json.Marshal(stored{Enabled: enabled, APIBase: base, Token: token, ChatID: chat})
	_ = kv.SetSetting(context.Background(), telegramKey, string(b))
}

func TestSendUsesTheSavedSettingsAndPicksUpChanges(t *testing.T) {
	ctx := context.Background()
	base, got := bot(t, 200)
	kv := newKV()
	s := &Service{KV: kv}

	withHTTPBase(t, kv, base, false, "-100")
	if err := s.Send(ctx, "x"); !errors.Is(err, alert.ErrNotConfigured) {
		t.Errorf("alerts off: %v", err)
	}
	// "Send test message" works while alerts are off.
	if r := s.Test(ctx); !r.OK || r.Path != "direct" {
		t.Errorf("test = %+v", r)
	}
	withHTTPBase(t, kv, base, true, "-100")
	if err := s.Send(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	withHTTPBase(t, kv, base, true, "-200")
	if err := s.Send(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	calls := got()
	if len(calls) != 3 || !strings.Contains(calls[1], `"chat_id":"-100"`) || !strings.Contains(calls[2], `"chat_id":"-200"`) {
		t.Fatalf("calls = %v", calls)
	}
	if !strings.HasPrefix(calls[1], "/bot"+token+"/sendMessage") {
		t.Errorf("the token goes in the request path: %q", calls[1])
	}
}

func TestSendFailureNeverCarriesTheToken(t *testing.T) {
	ctx := context.Background()
	base, _ := bot(t, 200)
	kv := newKV()
	withHTTPBase(t, kv, "http://127.0.0.1:1", true, "-100") // nothing listens there
	s := &Service{KV: kv}
	err := s.Send(ctx, "x")
	if err == nil || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "AAH") {
		t.Errorf("err = %v", err)
	}
	if r := s.Test(ctx); r.OK || strings.Contains(r.Error, token) {
		t.Errorf("test = %+v", r)
	}
	_ = base
}

func TestThresholds(t *testing.T) {
	ctx := context.Background()
	kv := newKV()
	s := &Service{KV: kv}
	if th := s.Thresholds(ctx); th.DiskPercent != 85 || th.RepeatHours != 2 {
		t.Errorf("defaults = %+v", th)
	}
	th := alert.DefaultThresholds()
	th.DiskPercent, th.IgnoreServices = 90, []string{"afraz-prod/migrate"}
	if err := s.SaveThresholds(ctx, th); err != nil {
		t.Fatal(err)
	}
	got := s.Thresholds(ctx)
	if got.DiskPercent != 90 || len(got.IgnoreServices) != 1 || got.RestartCount != 3 {
		t.Errorf("saved = %+v", got)
	}
	// A value missing from older saved JSON takes its default.
	_ = kv.SetSetting(ctx, thresholdsKey, `{"diskPercent": 88}`)
	if got := s.Thresholds(ctx); got.DiskPercent != 88 || got.CertDays != 21 {
		t.Errorf("partial = %+v", got)
	}
	// Numbers that cannot be right are never used.
	_ = kv.SetSetting(ctx, thresholdsKey, `{"diskPercent": 5}`)
	if got := s.Thresholds(ctx); got.DiskPercent != 85 {
		t.Errorf("invalid saved value = %+v", got)
	}
	_ = kv.SetSetting(ctx, thresholdsKey, `not json`)
	if got := s.Thresholds(ctx); got.DiskPercent != 85 {
		t.Errorf("garbage = %+v", got)
	}
	bad := alert.DefaultThresholds()
	bad.RepeatHours = 0
	if err := s.SaveThresholds(ctx, bad); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "repeatHours") {
		t.Errorf("err = %v", err)
	}
}
