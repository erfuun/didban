package alert

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"didban/internal/hub/store"
)

// ErrNotConfigured is returned by a Notifier that has no Telegram target. The
// engine then keeps what it has to say and says it once Telegram is set up.
var ErrNotConfigured = errors.New("telegram is not configured")

// Notifier delivers one message to the operator.
type Notifier interface {
	Send(ctx context.Context, htmlText string) error
}

// Persist is the storage the engine needs; *store.Store implements it.
type Persist interface {
	ListAlertStates(ctx context.Context) ([]store.AlertState, error)
	SaveAlertState(ctx context.Context, a store.AlertState) error
	DeleteAlertState(ctx context.Context, key string) error
	AddAlertRecord(ctx context.Context, r store.AlertRecord) (int64, error)
	ResolveAlertRecord(ctx context.Context, id int64, at time.Time) error
	ListMutes(ctx context.Context, now time.Time) ([]store.Mute, error)
	DeleteMute(ctx context.Context, kind store.MuteKind, target string) error
}

// Event is something that happened once, such as a new error group. It is
// announced and recorded, and never "recovers".
type Event struct {
	Key, Rule, Title, Link string
	Severity               Severity
}

const (
	maxQueuedEvents = 50
	minBackoff      = time.Minute
	maxBackoff      = 10 * time.Minute
)

// Engine keeps the set of firing alerts and tells Telegram about changes: one
// message when an alert fires, one when it recovers, and a reminder at most
// every RepeatHours while it still fires.
type Engine struct {
	Store      Persist
	Notify     Notifier
	Eval       *Evaluator
	Now        func() time.Time
	Thresholds func() Thresholds
	// BaseURL is where links in messages point, e.g. https://192.168.51.33:8443.
	BaseURL string
	Log     *slog.Logger

	mu       sync.Mutex
	loaded   bool
	states   map[string]*store.AlertState
	pending  map[string]time.Time // when a condition was first seen, until it has held long enough
	events   []Event
	nextSend time.Time
	failures int
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) logger() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

func (e *Engine) thresholds() Thresholds {
	if e.Thresholds != nil {
		return e.Thresholds()
	}
	return DefaultThresholds()
}

func (e *Engine) load(ctx context.Context) error {
	if e.loaded {
		return nil
	}
	rows, err := e.Store.ListAlertStates(ctx)
	if err != nil {
		return fmt.Errorf("load alert state: %w", err)
	}
	e.states = make(map[string]*store.AlertState, len(rows))
	e.pending = map[string]time.Time{}
	for i := range rows {
		e.states[rows[i].Key] = &rows[i]
	}
	e.loaded = true
	return nil
}

// Event records and announces something that happened once.
func (e *Engine) Event(ctx context.Context, ev Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.now()
	if _, err := e.Store.AddAlertRecord(ctx, store.AlertRecord{
		Key: ev.Key, Rule: ev.Rule, Title: ev.Title, Link: ev.Link, Severity: string(ev.Severity), Event: true, FiredAt: now,
	}); err != nil {
		e.logger().Error("record alert event", "rule", ev.Rule, "err", err)
	}
	e.events = append(e.events, ev)
	if len(e.events) > maxQueuedEvents {
		e.events = e.events[len(e.events)-maxQueuedEvents:]
	}
}

// Tick looks at in, moves alerts between pending, firing and recovered, and
// sends one message for whatever is due. Call it on a steady interval.
func (e *Engine) Tick(ctx context.Context, in Input) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.load(ctx); err != nil {
		e.logger().Error("alerts", "err", err)
		return
	}
	now := in.Now
	th := e.thresholds()
	// Mutes are read before anything resolves: "muted until resolved" must
	// still silence the recovery of the alert it was set on.
	ms := e.mutes(ctx, now)

	conds := e.Eval.Conditions(in, th, func(key string) bool {
		r := e.states[key]
		return r != nil && r.ResolvedAt.IsZero()
	})
	active := make(map[string]bool, len(conds))
	for _, c := range conds {
		active[c.Key] = true
		e.observe(ctx, c, now)
	}
	for key := range e.pending {
		if !active[key] {
			delete(e.pending, key)
		}
	}
	e.resolveGone(ctx, active, ms, now)
	e.send(ctx, ms, th, now)
}

// observe moves one condition towards firing, or refreshes it if it fires.
func (e *Engine) observe(ctx context.Context, c Condition, now time.Time) {
	row := e.states[c.Key]
	if row != nil && row.ResolvedAt.IsZero() {
		if row.Title != c.Title || row.Link != c.Link || row.Severity != string(c.Severity) {
			row.Title, row.Link, row.Severity = c.Title, c.Link, string(c.Severity)
			e.save(ctx, row)
		}
		return
	}
	first, ok := e.pending[c.Key]
	if !ok {
		first = now
		e.pending[c.Key] = first
	}
	if now.Sub(first) < c.Hold {
		return
	}
	delete(e.pending, c.Key)
	id, err := e.Store.AddAlertRecord(ctx, store.AlertRecord{
		Key: c.Key, Rule: c.Rule, Title: c.Title, Link: c.Link, Severity: string(c.Severity), FiredAt: now,
	})
	if err != nil {
		e.logger().Error("record alert", "key", c.Key, "err", err)
	}
	// An alert that came back before its "recovered" message went out starts
	// over: that message is dropped, and this firing is announced afresh.
	r := store.AlertState{Key: c.Key, Rule: c.Rule, Title: c.Title, Link: c.Link, Severity: string(c.Severity), Since: now, HistoryID: id}
	e.states[c.Key] = &r
	e.save(ctx, &r)
}

// resolveGone marks firing alerts whose condition has gone.
func (e *Engine) resolveGone(ctx context.Context, active map[string]bool, ms muteSet, now time.Time) {
	for key, row := range e.states {
		if !row.ResolvedAt.IsZero() || active[key] {
			continue
		}
		row.ResolvedAt = now
		if row.HistoryID != 0 {
			if err := e.Store.ResolveAlertRecord(ctx, row.HistoryID, now); err != nil {
				e.logger().Error("resolve alert history", "key", key, "err", err)
			}
		}
		// "Muted until resolved" ends here.
		if err := e.Store.DeleteMute(ctx, store.MuteAlert, key); err != nil {
			e.logger().Error("clear mute", "key", key, "err", err)
		}
		if row.NotifiedAt.IsZero() || ms.has(row.Rule, key) {
			// Nobody was told it fired, or it is muted: nobody needs to hear
			// that it recovered.
			e.drop(ctx, key)
			continue
		}
		e.save(ctx, row)
	}
}

func (e *Engine) save(ctx context.Context, r *store.AlertState) {
	if err := e.Store.SaveAlertState(ctx, *r); err != nil {
		e.logger().Error("save alert state", "key", r.Key, "err", err)
	}
}

func (e *Engine) drop(ctx context.Context, key string) {
	delete(e.states, key)
	if err := e.Store.DeleteAlertState(ctx, key); err != nil {
		e.logger().Error("delete alert state", "key", key, "err", err)
	}
}

// muteSet says what is muted at now.
type muteSet struct {
	rules  map[string]bool
	alerts map[string]bool
}

func (e *Engine) mutes(ctx context.Context, now time.Time) muteSet {
	ms := muteSet{rules: map[string]bool{}, alerts: map[string]bool{}}
	list, err := e.Store.ListMutes(ctx, now)
	if err != nil {
		e.logger().Error("list mutes", "err", err)
		return ms
	}
	for _, m := range list {
		on := m.UntilResolved || m.Until.After(now)
		if !on {
			continue
		}
		if m.Kind == store.MuteRule {
			ms.rules[m.Target] = true
		} else {
			ms.alerts[m.Target] = true
		}
	}
	return ms
}

func (ms muteSet) has(rule, key string) bool { return ms.rules[rule] || ms.alerts[key] }

// send builds the one message that is due and sends it.
func (e *Engine) send(ctx context.Context, ms muteSet, th Thresholds, now time.Time) {
	repeat := time.Duration(th.RepeatHours) * time.Hour

	var b batch
	var fired, repeated, recovered []*store.AlertState
	keys := make([]string, 0, len(e.states))
	for k := range e.states {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r := e.states[k]
		it := item{title: r.Title, link: r.Link, sev: Severity(r.Severity)}
		muted := ms.has(r.Rule, r.Key)
		switch {
		case !r.ResolvedAt.IsZero():
			if muted {
				e.drop(ctx, k) // muted while it recovered: stay quiet about it
				continue
			}
			b.recoveries = append(b.recoveries, it)
			recovered = append(recovered, r)
		case muted:
		case r.NotifiedAt.IsZero():
			b.fires = append(b.fires, it)
			fired = append(fired, r)
		case now.Sub(r.NotifiedAt) >= repeat:
			b.repeats = append(b.repeats, it)
			repeated = append(repeated, r)
		}
	}
	for _, ev := range e.events {
		if ms.rules[ev.Rule] {
			continue // a muted rule's events are dropped, not held back
		}
		b.events = append(b.events, item{title: ev.Title, link: ev.Link, sev: ev.Severity})
	}
	if len(b.events) == 0 {
		e.events = nil
	}
	if b.empty() || now.Before(e.nextSend) {
		return
	}

	err := e.Notify.Send(ctx, b.format(e.BaseURL))
	switch {
	case errors.Is(err, ErrNotConfigured):
		return // nothing is lost: it is all still pending
	case err != nil:
		e.failures++
		e.nextSend = now.Add(min(maxBackoff, minBackoff<<min(e.failures-1, 4)))
		// The error never holds the bot token; the Telegram client strips it.
		e.logger().Warn("send alert message", "err", err, "retry_after", e.nextSend.Sub(now).Round(time.Second))
		return
	}
	e.failures, e.nextSend = 0, time.Time{}
	for _, r := range append(fired, repeated...) {
		r.NotifiedAt = now
		e.save(ctx, r)
	}
	for _, r := range recovered {
		e.drop(ctx, r.Key)
	}
	e.events = nil
}

// Firing is an alert that is firing now, for the Alerts page.
type Firing struct {
	Key, Rule, Title, Link string
	Severity               Severity
	Since                  time.Time
	NotifiedAt             time.Time
	Muted                  bool
}

// Snapshot returns the alerts that are firing now, oldest first.
func (e *Engine) Snapshot(ctx context.Context) []Firing {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.load(ctx); err != nil {
		return nil
	}
	ms := e.mutes(ctx, e.now())
	var out []Firing
	for _, r := range e.states {
		if !r.ResolvedAt.IsZero() {
			continue
		}
		out = append(out, Firing{
			Key: r.Key, Rule: r.Rule, Title: r.Title, Link: r.Link, Severity: Severity(r.Severity),
			Since: r.Since, NotifiedAt: r.NotifiedAt, Muted: ms.has(r.Rule, r.Key),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Since.Equal(out[j].Since) {
			return out[i].Since.Before(out[j].Since)
		}
		return out[i].Key < out[j].Key
	})
	return out
}
