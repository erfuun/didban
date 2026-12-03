package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func newRun(host, id string, at time.Time) ActionRun {
	return ActionRun{Host: host, ActionID: id, Label: "Restart web", Project: "afraz-prod", Service: "web",
		Kind: "restart", Actor: "admin", AgentRun: "r-" + id, StartedAt: at}
}

func TestActionRunLifecycleSurvivesReopen(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	id, err := s.CreateActionRun(ctx, newRun("risweb", "afraz-restart-web", at0))
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.OpenActionRuns(ctx)
	if err != nil || len(open) != 1 || open[0].ID != id || open[0].State != "running" || !open[0].FinishedAt.IsZero() {
		t.Fatalf("open = %+v, %v", open, err)
	}
	r := open[0]
	r.State, r.ExitCode, r.Output, r.FinishedAt = "failed", 2, "boom\n", at0.Add(3*time.Second)
	r.Error = "exit 2"
	if err := s.UpdateActionRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	if open, _ = s.OpenActionRuns(ctx); len(open) != 0 {
		t.Errorf("finished run still open: %+v", open)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.GetActionRun(ctx, id)
	if err != nil || got.State != "failed" || got.ExitCode != 2 || got.Output != "boom\n" || got.Error != "exit 2" ||
		got.Actor != "admin" || got.Host != "risweb" || !got.StartedAt.Equal(at0) || !got.FinishedAt.Equal(at0.Add(3*time.Second)) {
		t.Errorf("got = %+v, %v", got, err)
	}
	if _, err := s2.GetActionRun(ctx, id+99); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing = %v", err)
	}
}

func TestListActionRunsNewestFirstWithoutOutput(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	var ids []int64
	for i, a := range []string{"a", "b", "c"} {
		id, err := s.CreateActionRun(ctx, newRun("risweb", a, at0.Add(time.Duration(i)*time.Minute)))
		if err != nil {
			t.Fatal(err)
		}
		r, _ := s.GetActionRun(ctx, id)
		r.State, r.Output = "ok", "secret-ish output"
		r.FinishedAt = r.StartedAt.Add(time.Second)
		if err := s.UpdateActionRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	list, err := s.ListActionRuns(ctx, 2)
	if err != nil || len(list) != 2 || list[0].ID != ids[2] || list[1].ID != ids[1] {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, r := range list {
		if r.Output != "" {
			t.Errorf("list carries output: %q", r.Output)
		}
	}
}

func TestActionRunAuditIsTrimmedButNeverARunningRun(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	first, _ := s.CreateActionRun(ctx, newRun("risweb", "first", at0)) // stays running
	for i := range maxActionRuns + 10 {
		id, err := s.CreateActionRun(ctx, newRun("risweb", "x", at0.Add(time.Duration(i+1)*time.Second)))
		if err != nil {
			t.Fatal(err)
		}
		r, _ := s.GetActionRun(ctx, id)
		r.State, r.FinishedAt = "ok", r.StartedAt
		if err := s.UpdateActionRun(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.ListActionRuns(ctx, maxActionRuns*2)
	if len(all) > maxActionRuns+1 {
		t.Errorf("%d rows kept", len(all))
	}
	if _, err := s.GetActionRun(ctx, first); err != nil {
		t.Errorf("a running run was trimmed: %v", err)
	}
}
