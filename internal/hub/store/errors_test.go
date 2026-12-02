package store

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func occ(key, svc string, at time.Time) Occurrence {
	return Occurrence{Key: key, Title: "title " + key, Project: "p1", Service: svc, Host: "h1", Container: "c1", Time: at}
}

func TestRecordErrorCreatesThenCounts(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	t0 := time.Unix(1_700_000_000, 5).UTC()
	g, ch, err := s.RecordError(ctx, occ("k", "web", t0))
	if err != nil || ch != ChangeNew || g.Count != 1 || g.Status != StatusNew {
		t.Fatalf("first: %+v %v %v", g, ch, err)
	}
	t1 := t0.Add(time.Minute)
	o2 := occ("k", "worker", t1)
	o2.Title, o2.Host, o2.Container = "newer title", "h2", "c2"
	g, ch, err = s.RecordError(ctx, o2)
	if err != nil || ch != ChangeNone || g.Count != 2 {
		t.Fatalf("second: %+v %v %v", g, ch, err)
	}
	if len(g.Services) != 2 || g.Services[0] != "web" || g.Services[1] != "worker" {
		t.Fatalf("services %v", g.Services)
	}
	if !g.FirstSeen.Equal(t0) || !g.LastSeen.Equal(t1) || g.Title != "newer title" ||
		g.SampleHost != "h2" || g.SampleContainer != "c2" || !g.SampleTime.Equal(t1) {
		t.Fatalf("fields %+v", g)
	}
	// An older occurrence must not move last_seen backwards.
	g, _, err = s.RecordError(ctx, occ("k", "web", t0.Add(-time.Hour)))
	if err != nil || !g.LastSeen.Equal(t1) || g.Count != 3 {
		t.Fatalf("late: %+v %v", g, err)
	}
}

func TestResolvedGroupRegresses(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	g, _, _ := s.RecordError(ctx, occ("k", "web", now))
	if err := s.SetErrorStatus(ctx, g.ID, StatusResolved); err != nil {
		t.Fatal(err)
	}
	g, ch, err := s.RecordError(ctx, occ("k", "web", now.Add(time.Second)))
	if err != nil || ch != ChangeRegressed || g.Status != StatusNew {
		t.Fatalf("%+v %v %v", g, ch, err)
	}
	got, _ := s.GetError(ctx, g.ID)
	if got.Status != StatusNew {
		t.Fatalf("persisted status %q", got.Status)
	}
}

func TestIgnoredGroupStaysIgnored(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	g, _, _ := s.RecordError(ctx, occ("k", "web", now))
	if err := s.SetErrorStatus(ctx, g.ID, StatusIgnored); err != nil {
		t.Fatal(err)
	}
	g, ch, err := s.RecordError(ctx, occ("k", "web", now.Add(time.Second)))
	if err != nil || ch != ChangeNone || g.Status != StatusIgnored || g.Count != 2 {
		t.Fatalf("%+v %v %v", g, ch, err)
	}
}

func TestSeenGroupStaysSeen(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	g, _, _ := s.RecordError(ctx, occ("k", "web", now))
	if err := s.SetErrorStatus(ctx, g.ID, StatusSeen); err != nil {
		t.Fatal(err)
	}
	g, ch, err := s.RecordError(ctx, occ("k", "web", now))
	if err != nil || ch != ChangeNone || g.Status != StatusSeen {
		t.Fatalf("%+v %v %v", g, ch, err)
	}
}

func TestErrorHourlyBuckets(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC().Truncate(time.Hour).Add(30 * time.Minute)
	var id int64
	for _, at := range []time.Time{
		now.Add(-2 * time.Hour), now.Add(-2 * time.Hour), now,
		now.Add(-24 * time.Hour), // outside the window
		now.Add(-23 * time.Hour), // index 0
		now.Add(time.Hour),       // future, outside the window
	} {
		g, _, err := s.RecordError(ctx, occ("k", "web", at))
		if err != nil {
			t.Fatal(err)
		}
		id = g.ID
	}
	other, _, _ := s.RecordError(ctx, occ("quiet", "web", now.Add(-48*time.Hour)))
	got, err := s.ErrorHourly(ctx, []int64{id, other.ID, 9999}, now)
	if err != nil {
		t.Fatal(err)
	}
	h := got[id]
	if h[21] != 2 || h[23] != 1 || h[0] != 1 {
		t.Fatalf("buckets %v", h)
	}
	sum := 0
	for _, c := range h {
		sum += c
	}
	if sum != 4 {
		t.Fatalf("sum %d, buckets %v", sum, h)
	}
	if z, ok := got[other.ID]; !ok || z != [24]int{} {
		t.Fatalf("quiet group: %v %v", z, ok)
	}
	if _, ok := got[9999]; ok {
		t.Fatal("unknown id must be absent")
	}
	empty, err := s.ErrorHourly(ctx, nil, now)
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty: %v %v", empty, err)
	}
}

func TestListErrorsFiltersAndOrders(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	base := time.Unix(1_700_000_000, 0).UTC()
	mk := func(key, project, svc string, min int) ErrorGroup {
		o := occ(key, svc, base.Add(time.Duration(min)*time.Minute))
		o.Project = project
		g, _, err := s.RecordError(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	a := mk("a", "p1", "web", 1)
	b := mk("b", "p2", "web", 3)
	c := mk("c", "p1", "api", 2)
	mk("c", "p1", "web", 2) // same time again, adds a service
	if err := s.SetErrorStatus(ctx, a.ID, StatusResolved); err != nil {
		t.Fatal(err)
	}

	ids := func(f ErrorFilter) []int64 {
		t.Helper()
		gs, err := s.ListErrors(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, g := range gs {
			out = append(out, g.ID)
		}
		return out
	}
	eq := func(got []int64, want ...int64) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v want %v", got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("got %v want %v", got, want)
			}
		}
	}
	eq(ids(ErrorFilter{}), b.ID, c.ID, a.ID)
	eq(ids(ErrorFilter{Project: "p1"}), c.ID, a.ID)
	eq(ids(ErrorFilter{Statuses: []GroupStatus{StatusNew}}), b.ID, c.ID)
	eq(ids(ErrorFilter{Statuses: []GroupStatus{StatusNew, StatusResolved}, Project: "p1"}), c.ID, a.ID)
	eq(ids(ErrorFilter{Since: base.Add(2 * time.Minute)}), b.ID, c.ID)
	eq(ids(ErrorFilter{Limit: 1}), b.ID)

	gs, _ := s.ListErrors(ctx, ErrorFilter{Project: "p1"})
	if len(gs[0].Services) != 2 || gs[0].Services[0] != "api" || gs[0].Services[1] != "web" {
		t.Fatalf("services %v", gs[0].Services)
	}
	if _, err := s.ListErrors(ctx, ErrorFilter{Statuses: []GroupStatus{"bogus"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid, got %v", err)
	}
}

func TestErrorStatusValidationAndNotFound(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	if _, err := s.GetError(ctx, 42); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
	if err := s.SetErrorStatus(ctx, 42, StatusSeen); !errors.Is(err, ErrNotFound) {
		t.Fatalf("set missing: %v", err)
	}
	g, _, _ := s.RecordError(ctx, occ("k", "web", time.Unix(1_700_000_000, 0)))
	if err := s.SetErrorStatus(ctx, g.ID, "bogus"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("set invalid: %v", err)
	}
}

func TestRecordErrorRejectsInvalidOccurrence(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0)
	for name, o := range map[string]Occurrence{
		"no key":     {Project: "p", Service: "s", Time: now},
		"no project": {Key: "k", Service: "s", Time: now},
		"no service": {Key: "k", Project: "p", Time: now},
		"no time":    {Key: "k", Project: "p", Service: "s"},
	} {
		if _, _, err := s.RecordError(ctx, o); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
}

func TestRecordErrorConcurrentNewKey(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	now := time.Unix(1_700_000_000, 0).UTC()
	const n = 10
	var wg sync.WaitGroup
	changes := make(chan Change, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ch, err := s.RecordError(ctx, occ("k", "web", now))
			errs <- err
			changes <- ch
		}()
	}
	wg.Wait()
	close(errs)
	close(changes)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	news := 0
	for ch := range changes {
		if ch == ChangeNew {
			news++
		}
	}
	if news != 1 {
		t.Fatalf("ChangeNew count = %d, want 1", news)
	}
	gs, _ := s.ListErrors(ctx, ErrorFilter{})
	if len(gs) != 1 || gs[0].Count != n {
		t.Fatalf("groups %+v", gs)
	}
	h, _ := s.ErrorHourly(ctx, []int64{gs[0].ID}, now)
	if h[gs[0].ID][23] != n {
		t.Fatalf("hourly %v", h)
	}
}

func TestCountErrorGroupsSince(t *testing.T) {
	s, _ := openTemp(t)
	ctx := context.Background()
	base := time.Now().UTC().Truncate(time.Second)
	for i, age := range []time.Duration{48 * time.Hour, 25 * time.Hour, 2 * time.Hour, time.Minute} {
		if _, _, err := s.RecordError(ctx, Occurrence{Key: fmt.Sprint("k", i), Title: "t", Project: "p", Service: "web", Time: base.Add(-age)}); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.CountErrorGroupsSince(ctx, base.Add(-24*time.Hour))
	if err != nil || n != 2 {
		t.Errorf("count = %d, %v", n, err)
	}
	// A later occurrence of an old group does not make it new.
	if _, _, err := s.RecordError(ctx, Occurrence{Key: "k0", Title: "t", Project: "p", Service: "web", Time: base}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountErrorGroupsSince(ctx, base.Add(-24*time.Hour)); n != 2 {
		t.Errorf("count after a repeat = %d", n)
	}
}
