package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"didban/internal/agentapi"
	"didban/internal/hub/auth"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
)

type bearerTransport struct {
	base  http.RoundTripper
	token string
}

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func newMCPEnv(t *testing.T, opts ...func(*Config)) (*env, string) {
	t.Helper()
	var st *store.Store
	allOpts := append([]func(*Config){func(c *Config) {
		st = c.Store.(*store.Store)
		c.Tokens = st
		c.Version = "0.1.2-test"
	}}, opts...)
	e := newEnv(t, allOpts...)
	plain, hash, err := auth.NewAPIToken()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAPIToken(context.Background(), "test-agent", hash, e.now); err != nil {
		t.Fatal(err)
	}
	return e, plain
}

func connectMCP(t *testing.T, e *env, token string) *mcp.ClientSession {
	t.Helper()
	httpClient := &http.Client{
		Transport: bearerTransport{base: e.srv.Client().Transport, token: token},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   e.srv.URL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("connect mcp: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func decodeToolResult[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool returned error: %+v", res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatal("empty tool content")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want *mcp.TextContent", res.Content[0])
	}
	var out T
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("unmarshal tool output: %v\nraw: %s", err, tc.Text)
	}
	return out
}

func TestMCPAuthAndPathGuards(t *testing.T) {
	e, _ := newMCPEnv(t)

	// Missing Authorization header -> 401 with WWW-Authenticate.
	resp, err := http.Post(e.srv.URL+"/mcp", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /mcp status = %d, want 401", resp.StatusCode)
	}
	if resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatal("expected WWW-Authenticate header on 401")
	}

	// Non-canonical path //mcp -> 404.
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"//mcp", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("//mcp status = %d, want 404", resp.StatusCode)
	}
}

func TestMCPReadOnlyToolsEndToEnd(t *testing.T) {
	e, token := newMCPEnv(t)
	ctx := context.Background()

	// Seed host, container, postgres, backup unit, metrics, error group, and Loki results.
	e.state.Set("risweb", agentapi.Snapshot{
		Host: agentapi.HostStats{CPUPercent: 42.5, Load1: 1.2, NumCPU: 4, MemTotal: 1000, MemAvailable: 400},
		Containers: []agentapi.Container{
			{Name: "afraz-web-1", Project: "afraz-prod", Service: "web", State: "running", Health: "healthy", CPUPercent: 12.5, MemBytes: 256 << 20, Revision: "abc1234", StartedAt: e.now.Add(-time.Hour)},
		},
	}, e.now)
	e.state.Set("risdb", agentapi.Snapshot{
		Host: agentapi.HostStats{CPUPercent: 10, Load1: 0.4, NumCPU: 4, MemTotal: 1000, MemAvailable: 700},
	}, e.now)
	e.state.SetPostgres("risdb", agentapi.Postgres{
		Up:             true,
		Version:        "16.4",
		MaxConnections: 100,
		Connections:    map[string]int{"active": 5, "idle": 10},
		CollectedAt:    e.now,
	}, e.now)
	e.state.SetUnits("risdb", []agentapi.Unit{
		{Name: "afraz-pgbackrest-full.service", Kind: "service", Backup: true, Active: "inactive", Result: "success", FinishedAt: e.now.Add(-2 * time.Hour)},
		{Name: "afraz-pgbackrest-full.timer", Kind: "timer", Active: "active", Triggers: "afraz-pgbackrest-full.service", NextElapse: e.now.Add(22 * time.Hour)},
	}, e.now)

	// Record 100 host samples to verify downsampling in get_host.
	for i := range 100 {
		ts := e.now.Add(-time.Duration(100-i) * 30 * time.Second)
		if err := e.store.SaveSnapshot(ctx, "risweb", agentapi.Snapshot{
			Time: ts,
			Host: agentapi.HostStats{CPUPercent: float64(i), Load1: 1.0, NumCPU: 4, MemTotal: 1000, MemAvailable: 500},
		}); err != nil {
			t.Fatal(err)
		}
	}

	errTime := e.now.Add(-5 * time.Minute)
	if _, _, err := e.store.RecordError(ctx, store.Occurrence{
		Key: "fp-1", Title: "ValueError: bad input", Project: "afraz-prod", Service: "web",
		Host: "risweb", Container: "afraz-web-1", Time: errTime,
	}); err != nil {
		t.Fatal(err)
	}

	e.logs.answer = func(q loki.LogQuery) ([]loki.Result, error) {
		return []loki.Result{
			{
				Labels: loki.Labels{
					Host: "risweb", Project: "afraz-prod", Service: "web", Container: "afraz-web-1", Source: "docker",
				},
				Time: errTime, Level: "error", Line: "ValueError: bad input", Fingerprint: "fp-1",
			},
		}, nil
	}

	session := connectMCP(t, e, token)

	// 1. ListTools: verify all 9 tools exist and are marked read-only.
	toolsRes, err := session.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	wantTools := map[string]bool{
		"get_overview":    false,
		"get_host":        false,
		"list_errors":     false,
		"get_error":       false,
		"query_logs":      false,
		"get_log_context": false,
		"get_performance": false,
		"get_database":    false,
		"list_alerts":     false,
	}
	for _, tool := range toolsRes.Tools {
		if _, ok := wantTools[tool.Name]; !ok {
			t.Errorf("unexpected tool %q", tool.Name)
		}
		wantTools[tool.Name] = true
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %q missing ReadOnlyHint=true", tool.Name)
		}
	}
	for name, seen := range wantTools {
		if !seen {
			t.Errorf("missing expected tool %q", name)
		}
	}

	// 2. get_overview
	ovRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_overview", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("get_overview: %v", err)
	}
	ov := decodeToolResult[Overview](t, ovRes)
	if len(ov.Hosts) != 2 || len(ov.TopErrors) != 1 {
		t.Fatalf("overview hosts=%d topErrors=%d", len(ov.Hosts), len(ov.TopErrors))
	}

	// 3. get_host (verifies downsampling <= 60)
	hostRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_host",
		Arguments: map[string]any{"host": "risweb", "range": "1h"},
	})
	if err != nil {
		t.Fatalf("get_host: %v", err)
	}
	hd := decodeToolResult[HostDetail](t, hostRes)
	if hd.Host.Name != "risweb" || len(hd.Series) > mcpMaxSeriesPoints || len(hd.Series) == 0 {
		t.Fatalf("host detail name=%q series=%d", hd.Host.Name, len(hd.Series))
	}

	// Invalid range returns IsError=true without crashing.
	badHost, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_host",
		Arguments: map[string]any{"host": "risweb", "range": "99d"},
	})
	if err != nil {
		t.Fatalf("get_host bad range protocol err: %v", err)
	}
	if !badHost.IsError {
		t.Fatal("expected IsError=true for invalid range")
	}

	// 4. list_errors + get_error
	errListRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_errors",
		Arguments: map[string]any{"project": "afraz-prod"},
	})
	if err != nil {
		t.Fatalf("list_errors: %v", err)
	}
	errList := decodeToolResult[listErrorsOutput](t, errListRes)
	if len(errList.Errors) != 1 {
		t.Fatalf("list_errors count = %d, want 1", len(errList.Errors))
	}
	errDetailRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_error",
		Arguments: map[string]any{"id": errList.Errors[0].ID},
	})
	if err != nil {
		t.Fatalf("get_error: %v", err)
	}
	ed := decodeToolResult[ErrorDetail](t, errDetailRes)
	if ed.Error.Title != "ValueError: bad input" || ed.Sample == nil || ed.Sample.Text != "ValueError: bad input" {
		t.Fatalf("get_error = %+v", ed)
	}

	// 5. query_logs
	logsRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "query_logs",
		Arguments: map[string]any{"host": "risweb", "project": "afraz-prod", "limit": 10},
	})
	if err != nil {
		t.Fatalf("query_logs: %v", err)
	}
	lr := decodeToolResult[LogsResult](t, logsRes)
	if len(lr.Events) != 1 || lr.Events[0].Text != "ValueError: bad input" {
		t.Fatalf("query_logs = %+v", lr)
	}

	// 6. get_log_context
	ctxRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "get_log_context",
		Arguments: map[string]any{
			"host":      "risweb",
			"container": "afraz-web-1",
			"time":      errTime.Format(time.RFC3339Nano),
		},
	})
	if err != nil {
		t.Fatalf("get_log_context: %v", err)
	}
	lc := decodeToolResult[LogContext](t, ctxRes)
	if len(lc.Before) != 1 || len(lc.After) != 1 {
		t.Fatalf("get_log_context before=%d after=%d", len(lc.Before), len(lc.After))
	}

	// 7. get_performance
	perfRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "get_performance",
		Arguments: map[string]any{"range": "24h"},
	})
	if err != nil {
		t.Fatalf("get_performance: %v", err)
	}
	perf := decodeToolResult[Performance](t, perfRes)
	if perf.Range != "24h" || len(perf.Hosts) != 2 {
		t.Fatalf("get_performance range=%q hosts=%d", perf.Range, len(perf.Hosts))
	}

	// 8. get_database
	dbRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "get_database", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("get_database: %v", err)
	}
	db := decodeToolResult[DatabaseResult](t, dbRes)
	if len(db.Hosts) != 1 || db.Hosts[0].Postgres == nil || db.Hosts[0].Postgres.Version != "16.4" || len(db.Hosts[0].Backups) != 1 {
		t.Fatalf("get_database = %+v", db)
	}

	// 9. list_alerts
	alertsRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_alerts", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("list_alerts: %v", err)
	}
	al := decodeToolResult[AlertsResult](t, alertsRes)
	if len(al.Rules) == 0 {
		t.Fatal("list_alerts returned no rules")
	}
}
