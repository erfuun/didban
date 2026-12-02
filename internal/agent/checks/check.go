// Package checks runs the compiled-in health checks of a host on their own
// schedule and keeps the latest result of each. The hub only reads results;
// it cannot start a check or change what one does.
package checks

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"didban/internal/agentapi"
)

const maxSummary = 200

// Outcome is what one run of a check found.
type Outcome struct {
	Status  string // agentapi.CheckOK, CheckWarn or CheckFail
	Summary string
	Detail  string
	Metrics map[string]float64
}

// Check is one health check with its schedule. Run must honour ctx.
type Check struct {
	ID       string
	Label    string
	Project  string
	Service  string
	Interval time.Duration
	Timeout  time.Duration
	Run      func(ctx context.Context) Outcome
}

// Runner schedules checks and holds their latest results. Each check runs in
// its own goroutine and never overlaps itself: the next run starts only after
// the previous one returned.
type Runner struct {
	checks []Check
	now    func() time.Time

	mu      sync.RWMutex
	results map[string]agentapi.CheckResult
}

// NewRunner returns a Runner for the given checks. A nil now means time.Now.
func NewRunner(checks []Check, now func() time.Time) *Runner {
	if now == nil {
		now = time.Now
	}
	return &Runner{checks: checks, now: now, results: map[string]agentapi.CheckResult{}}
}

// Run starts every check and blocks until ctx is cancelled and all runs ended.
func (r *Runner) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, c := range r.checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.loop(ctx, c)
		}()
	}
	wg.Wait()
}

func (r *Runner) loop(ctx context.Context, c Check) {
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		r.RunOnce(ctx, c)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// RunOnce runs c now and stores its result.
func (r *Runner) RunOnce(ctx context.Context, c Check) {
	start := r.now()
	out := safeRun(ctx, c)
	if ctx.Err() != nil {
		return // shutting down: the run was cut short, not a result
	}
	res := agentapi.CheckResult{
		ID: c.ID, Label: c.Label, Project: c.Project, Service: c.Service,
		Status:      out.Status,
		Summary:     cut(oneLine(out.Summary), maxSummary),
		Detail:      cut(out.Detail, agentapi.MaxCheckDetail),
		Metrics:     out.Metrics,
		At:          start.UTC(),
		DurationMS:  r.now().Sub(start).Milliseconds(),
		IntervalSec: int(c.Interval / time.Second),
	}
	if res.Metrics == nil {
		res.Metrics = map[string]float64{}
	}
	r.mu.Lock()
	r.results[c.ID] = res
	r.mu.Unlock()
}

// safeRun applies the check's timeout and turns a panic into a failed result,
// so one broken check cannot take the agent down.
func safeRun(ctx context.Context, c Check) (out Outcome) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("agent: check %s panicked: %v", c.ID, v)
			out = Outcome{Status: agentapi.CheckFail, Summary: "check crashed"}
		}
	}()
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	out = c.Run(ctx)
	switch out.Status {
	case agentapi.CheckOK, agentapi.CheckWarn, agentapi.CheckFail:
	default:
		out = Outcome{Status: agentapi.CheckFail, Summary: fmt.Sprintf("check returned status %q", out.Status)}
	}
	return out
}

// Results returns the latest result of every check that has run, in the order
// the checks were defined, each with its age.
func (r *Runner) Results() []agentapi.CheckResult {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]agentapi.CheckResult, 0, len(r.checks))
	now := r.now()
	for _, c := range r.checks {
		if res, ok := r.results[c.ID]; ok {
			res.AgeSec = max(0, int64(now.Sub(res.At)/time.Second))
			out = append(out, res)
		}
	}
	return out
}

// oneLine collapses all whitespace so a summary never spans lines.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cut truncates s to at most n bytes without splitting a UTF-8 character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}
