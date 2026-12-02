package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

var at0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func TestSettingsRoundTrip(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.GetSetting(ctx, "telegram"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing = %v", err)
	}
	if err := s.SetSetting(ctx, "telegram", `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, "telegram", `{"a":2}`); err != nil {
		t.Fatal(err)
	}
	if v, err := s.GetSetting(ctx, "telegram"); err != nil || v != `{"a":2}` {
		t.Errorf("setting = %q, %v", v, err)
	}
}

func TestAlertStateSurvivesReopen(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	a := AlertState{Key: "disk:risweb:/", Rule: "disk", Title: "risweb: / is 91% full", Link: "/hosts/risweb",
		Severity: "warn", Since: at0, NotifiedAt: at0.Add(time.Minute), ResolvedAt: at0.Add(2 * time.Minute), HistoryID: 7}
	if err := s.SaveAlertState(ctx, a); err != nil {
		t.Fatal(err)
	}
	b := a
	b.Key, b.Since = "agent:risdb", at0.Add(-time.Hour)
	if err := s.SaveAlertState(ctx, b); err != nil {
		t.Fatal(err)
	}
	a.NotifiedAt = at0.Add(3 * time.Hour)
	if err := s.SaveAlertState(ctx, a); err != nil { // upsert
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err := s2.ListAlertStates(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("states = %+v, %v", got, err)
	}
	if got[0].Key != "agent:risdb" || got[1] != a {
		t.Errorf("oldest first, with the upsert applied: %+v", got)
	}
	if err := s2.DeleteAlertState(ctx, "agent:risdb"); err != nil {
		t.Fatal(err)
	}
	if err := s2.DeleteAlertState(ctx, "absent"); err != nil {
		t.Errorf("deleting a missing key: %v", err)
	}
	if got, _ := s2.ListAlertStates(ctx); len(got) != 1 {
		t.Errorf("after delete: %+v", got)
	}
}

func TestAlertHistoryOrderResolveAndTrim(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	id1, err := s.AddAlertRecord(ctx, AlertRecord{Key: "k1", Rule: "disk", Title: "t1", Link: "/l", Severity: "warn", FiredAt: at0})
	if err != nil {
		t.Fatal(err)
	}
	id2, _ := s.AddAlertRecord(ctx, AlertRecord{Key: "k2", Rule: "new-error", Title: "t2", Link: "/e/1", Severity: "warn", Event: true, FiredAt: at0.Add(time.Hour)})
	if err := s.ResolveAlertRecord(ctx, id1, at0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Resolving twice keeps the first resolution; an unknown ID is harmless.
	_ = s.ResolveAlertRecord(ctx, id1, at0.Add(9*time.Hour))
	if err := s.ResolveAlertRecord(ctx, 99999, at0); err != nil {
		t.Errorf("unknown id: %v", err)
	}
	got, err := s.ListAlertRecords(ctx, 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("history = %+v, %v", got, err)
	}
	if got[0].ID != id2 || !got[0].Event || !got[0].ResolvedAt.IsZero() {
		t.Errorf("newest first: %+v", got[0])
	}
	if got[1].ID != id1 || !got[1].ResolvedAt.Equal(at0.Add(2*time.Hour)) {
		t.Errorf("resolved: %+v", got[1])
	}
	if one, _ := s.ListAlertRecords(ctx, 1); len(one) != 1 {
		t.Errorf("limit: %d", len(one))
	}

	for i := 0; i < maxHistory+20; i++ {
		if _, err := s.AddAlertRecord(ctx, AlertRecord{Key: fmt.Sprint("n", i), Rule: "r", Title: "t", Link: "/", Severity: "warn", FiredAt: at0.Add(time.Duration(i+10) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := s.ListAlertRecords(ctx, 0)
	if len(all) != maxHistory {
		t.Errorf("history has %d rows, want %d", len(all), maxHistory)
	}
	if all[len(all)-1].Key == "k1" {
		t.Error("the oldest rows must be trimmed first")
	}
}

func TestMutes(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := at0
	if err := s.SaveMute(ctx, Mute{Kind: MuteRule, Target: "disk", Until: now.Add(time.Hour), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMute(ctx, Mute{Kind: MuteAlert, Target: "check:afraz-http", UntilResolved: true, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMute(ctx, Mute{Kind: MuteRule, Target: "disk", Until: now.Add(24 * time.Hour), CreatedAt: now}); err != nil { // replace
		t.Fatal(err)
	}
	got, err := s.ListMutes(ctx, now)
	if err != nil || len(got) != 2 {
		t.Fatalf("mutes = %+v, %v", got, err)
	}
	if got[0].Kind != MuteAlert || !got[0].UntilResolved || got[1].Kind != MuteRule || !got[1].Until.Equal(now.Add(24*time.Hour)) {
		t.Errorf("mutes = %+v", got)
	}
	// A timed mute ends by itself; one that lasts until resolved does not.
	got, _ = s.ListMutes(ctx, now.Add(25*time.Hour))
	if len(got) != 1 || got[0].Kind != MuteAlert {
		t.Errorf("after expiry: %+v", got)
	}
	if err := s.DeleteMute(ctx, MuteAlert, "check:afraz-http"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.ListMutes(ctx, now); len(got) != 0 {
		t.Errorf("after delete: %+v", got)
	}
	for _, bad := range []Mute{
		{Kind: "x", Target: "t", Until: now},
		{Kind: MuteRule, Target: "", Until: now},
		{Kind: MuteRule, Target: "disk"},
		{Kind: MuteRule, Target: "disk", UntilResolved: true},
	} {
		if err := s.SaveMute(ctx, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: err = %v", bad, err)
		}
	}
}
