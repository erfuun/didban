package collect

import (
	"context"
	"log/slog"
	"time"

	"didban/internal/agentapi"
	"didban/internal/errgroup"
	"didban/internal/hub/live"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
	"didban/internal/logs"
)

// LogEvent is one assembled log event as served by the live view and log queries.
type LogEvent struct {
	Host, Project, Service, Container string
	// Source is "docker" or "journald".
	Source            string
	Time              time.Time
	Level             string
	Text, Fingerprint string
}

// LokiAdder buffers an entry for Loki; false means it was dropped.
type LokiAdder interface {
	Add(e loki.Entry) bool
}

// ErrorRecorder records one error occurrence in its group.
type ErrorRecorder interface {
	RecordError(ctx context.Context, o store.Occurrence) (store.ErrorGroup, store.Change, error)
}

// EventSink receives every assembled event of a followed stream.
type EventSink interface {
	Handle(ctx context.Context, host string, s agentapi.Stream, ev logs.Event)
}

// Sink sends assembled events to error groups, Loki and live subscribers.
// Loki, Errors and Live are required.
type Sink struct {
	Loki   LokiAdder
	Errors ErrorRecorder
	Live   *live.Fanout[LogEvent]
	Opt    errgroup.Options
	Log    *slog.Logger
	// OnError, when set, is called after an error occurrence was recorded in
	// its group, with what that did to the group's lifecycle.
	OnError func(g store.ErrorGroup, change store.Change, st agentapi.Stream, at time.Time)
}

func (s *Sink) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Handle groups an error event, then hands the event to Loki and the live
// view. No step skips a later one: a full Loki buffer must not hide an error
// group, and a failed RecordError (for example a busy database) must not stop
// collection.
func (s *Sink) Handle(ctx context.Context, host string, st agentapi.Stream, ev logs.Event) {
	fp, isErr := errgroup.Compute(st.Project, ev, s.Opt)
	// Containers outside compose have no project or service, which an error
	// group requires; their events still reach Loki and the live view.
	if isErr && st.Project != "" && st.Service != "" {
		g, change, err := s.Errors.RecordError(ctx, store.Occurrence{
			Key: fp.Key, Title: fp.Title, Project: st.Project, Service: st.Service,
			Host: host, Container: st.Container, Time: ev.Time,
		})
		if err != nil {
			// Never log the event text: it can carry request data.
			s.logger().Error("record error group", "host", host, "stream", st.ID, "err", err)
		} else if s.OnError != nil {
			s.OnError(g, change, st, ev.Time)
		}
	}

	text, level := ev.Text(), ev.Level.String()
	source := st.Source
	if source == "" {
		source = "docker" // an agent that predates the field
	}
	meta := map[string]string{"level": level}
	if isErr {
		meta["fingerprint"] = fp.Key
	}
	s.Loki.Add(loki.Entry{
		Labels: loki.Labels{Host: host, Project: st.Project, Service: st.Service, Container: st.Container, Source: source},
		Time:   ev.Time,
		Line:   text,
		Meta:   meta,
	})

	s.Live.Publish(LogEvent{
		Host: host, Project: st.Project, Service: st.Service, Container: st.Container, Source: source,
		Time: ev.Time, Level: level, Text: text, Fingerprint: fp.Key,
	})
}
