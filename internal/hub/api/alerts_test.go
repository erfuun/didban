package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"didban/internal/hub/alert"
	"didban/internal/hub/auth"
	"didban/internal/hub/settings"
	"didban/internal/hub/store"
	"didban/internal/hub/telegram"
)

const secretToken = "123456789:AAH-very_secret-TOKEN-value-123"

type fakeAlerts struct{ firing []alert.Firing }

func (f fakeAlerts) Snapshot(context.Context) []alert.Firing { return f.firing }

// alertEnv is an env whose API serves alerts and settings backed by its store.
func alertEnv(t *testing.T, firing ...alert.Firing) *env {
	t.Helper()
	var e *env
	e = newEnv(t, func(c *Config) {
		c.Alerts = fakeAlerts{firing: firing}
		// The store is opened by newEnv; the settings service needs it too, and
		// the Config is built before it is returned, so wrap lazily.
		c.Settings = &lazySettings{get: func() *settings.Service { return &settings.Service{KV: e.store} }}
		c.PublicURL = "https://hub.example:8443"
	})
	return e
}

// lazySettings defers building the service until the first call, when the
// env's store exists.
type lazySettings struct {
	get func() *settings.Service
	svc *settings.Service
}

func (l *lazySettings) s() *settings.Service {
	if l.svc == nil {
		l.svc = l.get()
	}
	return l.svc
}

func (l *lazySettings) Telegram(ctx context.Context) (settings.Telegram, error) {
	return l.s().Telegram(ctx)
}
func (l *lazySettings) SaveTelegram(ctx context.Context, up settings.TelegramUpdate) error {
	return l.s().SaveTelegram(ctx, up)
}
func (l *lazySettings) Test(ctx context.Context) telegram.TestResult { return l.s().Test(ctx) }
func (l *lazySettings) Thresholds(ctx context.Context) alert.Thresholds {
	return l.s().Thresholds(ctx)
}
func (l *lazySettings) SaveThresholds(ctx context.Context, th alert.Thresholds) error {
	return l.s().SaveThresholds(ctx, th)
}

func firingAlert(key, rule string) alert.Firing {
	return alert.Firing{Key: key, Rule: rule, Title: "Afraz · web is not running (exited)", Link: "/apps/afraz-prod/web",
		Severity: alert.Critical, Since: time.Now().Add(-time.Hour).UTC().Truncate(time.Second)}
}

func TestAlertsListShapesAndEmptyArrays(t *testing.T) {
	e := alertEnv(t)
	body, _ := io.ReadAll(e.get("/api/alerts").Body)
	var r AlertsResult
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatal(err)
	}
	if r.Firing == nil || r.History == nil || r.Mutes == nil || len(r.Rules) != len(alert.Rules) || r.Delivery != "unset" {
		t.Errorf("empty = %+v", r)
	}
	for _, field := range []string{`"firing":[]`, `"history":[]`, `"mutes":[]`} {
		if !strings.Contains(string(body), field) {
			t.Errorf("%s missing from %s", field, body)
		}
	}
}

func TestAlertsListContent(t *testing.T) {
	f := firingAlert("service-down:risweb:afraz-prod-web-1", alert.RuleServiceDown)
	f.Muted = true
	e := alertEnv(t, f)
	ctx := context.Background()
	id, _ := e.store.AddAlertRecord(ctx, store.AlertRecord{Key: "k", Rule: alert.RuleDisk, Title: "risweb: / is 91% full", Link: "/hosts/risweb", Severity: "warning", FiredAt: e.now.Add(-2 * time.Hour)})
	_ = e.store.ResolveAlertRecord(ctx, id, e.now.Add(-time.Hour))
	_, _ = e.store.AddAlertRecord(ctx, store.AlertRecord{Key: "e", Rule: alert.RuleNewError, Title: "KeyError", Link: "/errors/1", Severity: "warning", Event: true, FiredAt: e.now.Add(-time.Minute)})
	_ = e.store.SaveMute(ctx, store.Mute{Kind: store.MuteRule, Target: alert.RuleDisk, Until: e.now.Add(time.Hour), CreatedAt: e.now})

	r := decode[AlertsResult](t, e.get("/api/alerts"), http.StatusOK)
	if len(r.Firing) != 1 || r.Firing[0].RuleLabel != "Service down" || !r.Firing[0].Muted || r.Firing[0].Severity != "critical" {
		t.Errorf("firing = %+v", r.Firing)
	}
	if len(r.History) != 2 || !r.History[0].Event || r.History[1].RuleLabel != "Disk nearly full" || r.History[1].ResolvedAt.IsZero() {
		t.Errorf("history = %+v", r.History)
	}
	var disk RuleView
	for _, rv := range r.Rules {
		if rv.ID == alert.RuleDisk {
			disk = rv
		}
	}
	if !disk.Muted || disk.MutedUntil.IsZero() || len(r.Mutes) != 1 {
		t.Errorf("rule = %+v, mutes = %+v", disk, r.Mutes)
	}
}

func TestAlertsDeliveryStates(t *testing.T) {
	e := alertEnv(t)
	want := func(w string) {
		t.Helper()
		if got := decode[AlertsResult](t, e.get("/api/alerts"), http.StatusOK).Delivery; got != w {
			t.Errorf("delivery = %q, want %q", got, w)
		}
	}
	want("unset")
	put := func(enabled bool) {
		t.Helper()
		body := `{"enabled":` + map[bool]string{true: "true", false: "false"}[enabled] + `,"apiBase":"https://api.telegram.org","token":"` + secretToken + `","chatId":"-100123"}`
		if resp := e.do("PUT", "/api/settings/telegram", body); resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("put: %d %s", resp.StatusCode, b)
		}
	}
	put(false)
	want("off")
	put(true)
	want("on")
}

func TestMutingRulesAndAlerts(t *testing.T) {
	key := "service-down:risweb:afraz-prod-web-1"
	e := alertEnv(t, firingAlert(key, alert.RuleServiceDown))
	post := func(path, body string) *http.Response { return e.do("POST", path, body) }
	status := func(resp *http.Response) int { return resp.StatusCode }

	if got := status(post("/api/alerts/mute", `{"kind":"rule","target":"disk","duration":"1h"}`)); got != http.StatusNoContent {
		t.Fatalf("mute rule = %d", got)
	}
	ms, _ := e.store.ListMutes(context.Background(), e.now)
	if len(ms) != 1 || ms[0].Kind != store.MuteRule || ms[0].UntilResolved || ms[0].Until.Sub(ms[0].CreatedAt) != time.Hour {
		t.Errorf("mutes = %+v", ms)
	}
	if got := status(post("/api/alerts/mute", `{"kind":"rule","target":"disk","duration":"1d"}`)); got != http.StatusNoContent {
		t.Fatalf("a longer mute replaces = %d", got)
	}
	if got := status(post("/api/alerts/mute", `{"kind":"alert","target":"`+key+`","duration":"resolved"}`)); got != http.StatusNoContent {
		t.Fatalf("mute until resolved = %d", got)
	}
	ms, _ = e.store.ListMutes(context.Background(), e.now)
	if len(ms) != 2 {
		t.Fatalf("mutes = %+v", ms)
	}

	for name, c := range map[string]struct {
		body string
		want int
	}{
		"unknown rule":                {`{"kind":"rule","target":"nope","duration":"1h"}`, 404},
		"an alert that is not firing": {`{"kind":"alert","target":"made-up","duration":"1h"}`, 404},
		"a rule until resolved":       {`{"kind":"rule","target":"disk","duration":"resolved"}`, 400},
		"bad duration":                {`{"kind":"rule","target":"disk","duration":"1w"}`, 400},
		"bad kind":                    {`{"kind":"x","target":"disk","duration":"1h"}`, 400},
		"unknown field":               {`{"kind":"rule","target":"disk","duration":"1h","x":1}`, 400},
	} {
		if got := status(post("/api/alerts/mute", c.body)); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}

	if got := status(post("/api/alerts/unmute", `{"kind":"alert","target":"`+key+`"}`)); got != http.StatusNoContent {
		t.Errorf("unmute = %d", got)
	}
	if got := status(post("/api/alerts/unmute", `{"kind":"rule"}`)); got != http.StatusBadRequest {
		t.Errorf("unmute without a target = %d", got)
	}
	ms, _ = e.store.ListMutes(context.Background(), e.now)
	if len(ms) != 1 || ms[0].Kind != store.MuteRule {
		t.Errorf("after unmute: %+v", ms)
	}
	if got := status(e.do("POST", "/api/alerts/mute", `{"kind":"rule","target":"disk","duration":"1h"}`, noCSRF)); got != http.StatusForbidden {
		t.Errorf("mute without CSRF = %d", got)
	}
}

func TestSettingsNeverReturnTheTokenOrProxyPassword(t *testing.T) {
	e := alertEnv(t)
	put := e.do("PUT", "/api/settings/telegram",
		`{"enabled":true,"apiBase":"https://api.telegram.org","proxyUrl":"socks5://user:hunter2@proxy.example:1080","token":"`+secretToken+`","chatId":"-100123","threadId":5}`)
	putBody, _ := io.ReadAll(put.Body)
	get, _ := io.ReadAll(e.get("/api/settings").Body)
	alerts, _ := io.ReadAll(e.get("/api/alerts").Body)
	for name, body := range map[string][]byte{"PUT response": putBody, "GET /api/settings": get, "GET /api/alerts": alerts} {
		for _, secret := range []string{secretToken, "AAH-very", "hunter2", "user:hunter2"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("%s contains %q:\n%s", name, secret, body)
			}
		}
	}
	var res SettingsResult
	_ = json.Unmarshal(get, &res)
	tg := res.Telegram
	if !tg.TokenSet || !tg.ProxyAuth || tg.ProxyURL != "socks5://proxy.example:1080" || tg.ChatID != "-100123" || tg.ThreadID != 5 || !tg.Enabled {
		t.Errorf("telegram = %+v", tg)
	}
	if !res.LinksEnabled || res.Thresholds.DiskPercent != 85 || res.Defaults.DiskPercent != 85 {
		t.Errorf("settings = %+v", res)
	}
}

func TestTelegramPutValidationAndKeepingSecrets(t *testing.T) {
	e := alertEnv(t)
	type bad struct{ Error, Message string }
	for name, body := range map[string]string{
		"plain http":    `{"enabled":false,"apiBase":"http://api.telegram.org","chatId":""}`,
		"bad token":     `{"enabled":false,"apiBase":"https://api.telegram.org","token":"x/y","chatId":""}`,
		"bad chat":      `{"enabled":false,"apiBase":"https://api.telegram.org","chatId":"my chat"}`,
		"enabled empty": `{"enabled":true,"apiBase":"https://api.telegram.org","chatId":""}`,
	} {
		b := decode[bad](t, e.do("PUT", "/api/settings/telegram", body), http.StatusBadRequest)
		if b.Error != "invalid" || b.Message == "" || strings.Contains(b.Message, "invalid setting") {
			t.Errorf("%s: %+v", name, b)
		}
	}
	if got := e.do("PUT", "/api/settings/telegram", `{"enabled":false,"bogus":1}`).StatusCode; got != http.StatusBadRequest {
		t.Errorf("unknown field = %d", got)
	}
	if got := e.do("PUT", "/api/settings/telegram", `x`, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }).StatusCode; got != http.StatusUnsupportedMediaType {
		t.Errorf("content type = %d", got)
	}

	decode[settings.Telegram](t, e.do("PUT", "/api/settings/telegram",
		`{"enabled":true,"apiBase":"https://api.telegram.org","token":"`+secretToken+`","chatId":"-100123"}`), http.StatusOK)
	// The form is saved again without the token: it is kept.
	tg := decode[settings.Telegram](t, e.do("PUT", "/api/settings/telegram",
		`{"enabled":true,"apiBase":"https://api.telegram.org","chatId":"-100999"}`), http.StatusOK)
	if !tg.TokenSet || tg.ChatID != "-100999" {
		t.Errorf("after resubmit = %+v", tg)
	}
	tg = decode[settings.Telegram](t, e.do("PUT", "/api/settings/telegram",
		`{"enabled":false,"apiBase":"https://api.telegram.org","token":"","chatId":"-100999"}`), http.StatusOK)
	if tg.TokenSet {
		t.Errorf("an empty token clears it: %+v", tg)
	}
}

func TestThresholdsPut(t *testing.T) {
	e := alertEnv(t)
	got := decode[alert.Thresholds](t, e.do("PUT", "/api/settings/thresholds", `{"diskPercent":90,"ignoreServices":["afraz-prod/migrate"]}`), http.StatusOK)
	if got.DiskPercent != 90 || got.RestartCount != 3 || len(got.IgnoreServices) != 1 {
		t.Errorf("a field left out keeps its default: %+v", got)
	}
	res := decode[SettingsResult](t, e.get("/api/settings"), http.StatusOK)
	if res.Thresholds.DiskPercent != 90 {
		t.Errorf("saved = %+v", res.Thresholds)
	}
	type bad struct{ Error, Message string }
	b := decode[bad](t, e.do("PUT", "/api/settings/thresholds", `{"diskPercent":100}`), http.StatusBadRequest)
	if b.Error != "invalid" || !strings.Contains(b.Message, "diskPercent") {
		t.Errorf("bad = %+v", b)
	}
	if got := e.do("PUT", "/api/settings/thresholds", `{"unknown":1}`).StatusCode; got != http.StatusBadRequest {
		t.Errorf("unknown field = %d", got)
	}
}

func TestTelegramTestMessage(t *testing.T) {
	e := alertEnv(t)
	r := decode[struct {
		OK    bool   `json:"ok"`
		Path  string `json:"path"`
		Error string `json:"error"`
	}](t, e.do("POST", "/api/settings/telegram/test", ""), http.StatusOK)
	if r.OK || !strings.Contains(r.Error, "not set up") {
		t.Errorf("unset = %+v", r)
	}

	var got []string
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		got = append(got, req.URL.Path+" "+string(b))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer bot.Close()
	// SaveTelegram insists on https, so the test stores a plain-HTTP fake directly.
	raw, _ := json.Marshal(map[string]any{"enabled": false, "apiBase": bot.URL, "token": secretToken, "chatId": "-100123"})
	_ = e.store.SetSetting(context.Background(), "telegram", string(raw))
	r2 := decode[struct {
		OK   bool   `json:"ok"`
		Path string `json:"path"`
	}](t, e.do("POST", "/api/settings/telegram/test", ""), http.StatusOK)
	if !r2.OK || r2.Path != "direct" || len(got) != 1 || !strings.Contains(got[0], "test message") {
		t.Errorf("test = %+v, calls %v", r2, got)
	}

	raw, _ = json.Marshal(map[string]any{"enabled": true, "apiBase": "http://127.0.0.1:1", "token": secretToken, "chatId": "-100123"})
	_ = e.store.SetSetting(context.Background(), "telegram", string(raw))
	resp := e.do("POST", "/api/settings/telegram/test", "")
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || strings.Contains(string(body), secretToken) || !strings.Contains(string(body), `"ok":false`) {
		t.Errorf("a failure is data, without the token: %d %s", resp.StatusCode, body)
	}
}

// relogin sets the admin password and opens a fresh session, since setting a
// password revokes every session.
func (e *env) relogin(password string) {
	e.t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.store.SetAdminPassword(context.Background(), hash); err != nil {
		e.t.Fatal(err)
	}
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	sum := sha256.Sum256(raw)
	if err := e.store.CreateSession(context.Background(), sum[:], e.csrf, e.now); err != nil {
		e.t.Fatal(err)
	}
	e.cookie = &http.Cookie{Name: "didban_session", Value: base64.RawURLEncoding.EncodeToString(raw)}
}

func TestChangePassword(t *testing.T) {
	e := alertEnv(t)
	e.relogin("the-old-password-1")
	change := func(cur, next string) *http.Response {
		return e.do("POST", "/api/settings/password", `{"current":"`+cur+`","new":"`+next+`"}`)
	}
	if got := decode[apiError](t, change("wrong-password-xx", "a-brand-new-password"), http.StatusUnauthorized); got.Error != "invalid_credentials" {
		t.Errorf("wrong current = %+v", got)
	}
	if got := decode[apiError](t, change("the-old-password-1", "short"), http.StatusBadRequest); got.Error != "password_too_short" {
		t.Errorf("short = %+v", got)
	}
	if got := decode[apiError](t, change("the-old-password-1", "the-old-password-1"), http.StatusBadRequest); got.Error != "password_unchanged" {
		t.Errorf("same = %+v", got)
	}
	if got := e.do("POST", "/api/settings/password", `{"current":"a","new":"b"}`, noCSRF).StatusCode; got != http.StatusForbidden {
		t.Errorf("no CSRF = %d", got)
	}
	resp := change("the-old-password-1", "a-brand-new-password")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("change = %d", resp.StatusCode)
	}
	// Every session is revoked, this one included.
	if got := e.get("/api/me").StatusCode; got != http.StatusUnauthorized {
		t.Errorf("the old session must end: %d", got)
	}
	login := func(pw string) int {
		return e.do("POST", "/api/login", `{"username":"admin","password":"`+pw+`"}`, noAuth).StatusCode
	}
	if got := login("the-old-password-1"); got != http.StatusUnauthorized {
		t.Errorf("old password still works: %d", got)
	}
	if got := login("a-brand-new-password"); got != http.StatusNoContent {
		t.Errorf("new password = %d", got)
	}
}

func TestChangePasswordIsRateLimitedApartFromLogin(t *testing.T) {
	e := alertEnv(t)
	e.relogin("the-old-password-1")
	for i := 0; i < 5; i++ {
		if got := e.do("POST", "/api/settings/password", `{"current":"wrong-password-xx","new":"a-brand-new-password"}`).StatusCode; got != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i+1, got)
		}
	}
	resp := e.do("POST", "/api/settings/password", `{"current":"the-old-password-1","new":"a-brand-new-password"}`)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("sixth attempt = %d", resp.StatusCode)
	}
	// Guessing the current password here does not lock the login page.
	if got := e.do("POST", "/api/login", `{"username":"admin","password":"the-old-password-1"}`, noAuth).StatusCode; got != http.StatusNoContent {
		t.Errorf("login = %d", got)
	}
}

func TestAlertWireNames(t *testing.T) {
	e := alertEnv(t, firingAlert("k", alert.RuleDisk))
	_, _ = e.store.AddAlertRecord(context.Background(), store.AlertRecord{Key: "k", Rule: alert.RuleDisk, Title: "t", Link: "/", Severity: "warning", FiredAt: e.now})
	_ = e.store.SaveMute(context.Background(), store.Mute{Kind: store.MuteRule, Target: "disk", Until: e.now.Add(time.Hour), CreatedAt: e.now})
	read := func(path string) []byte { b, _ := io.ReadAll(e.get(path).Body); return b }
	al, st := read("/api/alerts"), read("/api/settings")
	for _, c := range []struct {
		body []byte
		path []any
		want string
	}{
		{al, nil, "delivery firing history mutes rules"},
		{al, []any{"firing", 0}, "key link muted notifiedAt rule ruleLabel severity since title"},
		{al, []any{"history", 0}, "event firedAt id link resolvedAt rule ruleLabel severity title"},
		{al, []any{"rules", 0}, "id label muted mutedUntil"},
		{al, []any{"mutes", 0}, "kind target until untilResolved"},
		{st, nil, "defaults linksEnabled telegram thresholds"},
		{st, []any{"telegram"}, "apiBase chatId enabled proxyAuth proxyUrl threadId tokenSet"},
		{st, []any{"thresholds"}, "agentLostMinutes backupMaxHours certDays checkFailStreak diskPercent errorBurstCount errorBurstWindowMinutes ignoreServices loadFactor loadMinutes memAvailPercent memMinutes pgConnPercent pgXactMinutes repeatHours restartCount restartWindowMinutes serviceDownMinutes"},
	} {
		if got := keysOf(t, c.body, c.path...); got != c.want {
			t.Errorf("%v: keys %q, want %q", c.path, got, c.want)
		}
	}
}
