import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { logContextQuery, logsQuery } from "../api/queries";
import type { LogEvent, Outage } from "../api/types";
import { copy, describeError } from "../copy";
import { clock, count, timeRange } from "../format";
import {
  downloadName,
  eventKey,
  extraLines,
  firstLine,
  isErrorLevel,
  logsToText,
  splitContext,
} from "../logEvents";
import { type LiveState, appendCapped, subscribeLogs } from "../live";
import { type LogsSearch, toLiveParams } from "../logsSearch";
import { PageState } from "./PageState";

/** Live events are applied to React state at most this often, not once per event. */
const FLUSH_MS = 100;
/** How close to the bottom counts as "at the bottom" for auto-scroll. */
const BOTTOM_SLOP_PX = 24;

type LiveLogs = { events: LogEvent[]; state: LiveState };

/** One live stream, batched into at most one state update per flush interval. */
function useLiveLogs(params: string, enabled: boolean): LiveLogs {
  const [events, setEvents] = useState<LogEvent[]>([]);
  const [state, setState] = useState<LiveState>({
    status: "connecting",
    reconnected: false,
  });
  useEffect(() => {
    if (!enabled) return;
    let buffer: LogEvent[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      timer = undefined;
      const batch = buffer;
      buffer = [];
      setEvents((prev) => appendCapped(prev, batch));
    };
    const stop = subscribeLogs(
      new URLSearchParams(params),
      (e) => {
        buffer.push(e);
        timer ??= setTimeout(flush, FLUSH_MS);
      },
      { onState: setState },
    );
    return () => {
      stop();
      if (timer) clearTimeout(timer);
    };
  }, [params, enabled]);
  return { events, state };
}

function downloadText(name: string, text: string) {
  const url = URL.createObjectURL(
    new Blob([text], { type: "text/plain;charset=utf-8" }),
  );
  const a = document.createElement("a");
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

interface RowProps {
  event: LogEvent;
  /** Absent for rows inside the context panel. */
  onContext?: (e: LogEvent) => void;
  anchor?: boolean;
}

/** Log text is always rendered as React text nodes, never as HTML. */
const LogRow = memo(function LogRow({ event, onContext, anchor }: RowProps) {
  const [open, setOpen] = useState(false);
  const extra = extraLines(event.text);
  const cls = ["log-row"];
  if (isErrorLevel(event.level)) cls.push("log-error");
  if (anchor) cls.push("log-anchor");
  return (
    <div className={cls.join(" ")} aria-current={anchor ? "true" : undefined}>
      <time className="log-time mono" dateTime={event.time} title={event.time}>
        {clock(event.time)}
      </time>
      <span className="log-level">
        {copy.logs.levelNames[event.level] ?? event.level}
      </span>
      <bdi className="log-service mono">{event.service}</bdi>
      <div className="log-body">
        {open ? (
          <pre className="log-text mono">{event.text}</pre>
        ) : (
          <span className="log-text mono">{firstLine(event.text)}</span>
        )}
        <div className="log-actions">
          {anchor && <span className="badge">{copy.logs.anchor}</span>}
          {extra > 0 && (
            <button
              type="button"
              className="btn btn-quiet btn-small"
              aria-expanded={open}
              onClick={() => setOpen((o) => !o)}
            >
              {open
                ? copy.logs.showLess
                : copy.logs.showMore(count(extra), extra === 1)}
            </button>
          )}
          {onContext && (
            <button
              type="button"
              className="btn btn-quiet btn-small"
              onClick={() => onContext(event)}
            >
              {copy.logs.showContext}
            </button>
          )}
        </div>
      </div>
    </div>
  );
});

interface ListProps {
  events: LogEvent[];
  live: boolean;
  compact: boolean;
  onContext: (e: LogEvent) => void;
  emptyText: string;
}

/** The scrolling list. It follows the newest line until the user scrolls up. */
function LogList({ events, live, compact, onContext, emptyText }: ListProps) {
  const ref = useRef<HTMLDivElement>(null);
  const [follow, setFollow] = useState(true);

  // Runs after every render: new events are the only thing that changes the height.
  useLayoutEffect(() => {
    const el = ref.current;
    if (follow && el) el.scrollTop = el.scrollHeight;
  });

  const onScroll = () => {
    const el = ref.current;
    if (!el) return;
    setFollow(
      el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_SLOP_PX,
    );
  };

  return (
    <div>
      <div
        ref={ref}
        className={compact ? "log-list log-compact" : "log-list"}
        role="log"
        aria-live={live ? "polite" : "off"}
        aria-label={live ? copy.logs.liveListLabel : copy.logs.listLabel}
        tabIndex={0}
        onScroll={onScroll}
      >
        {events.length === 0 ? (
          <p className="muted log-empty">{emptyText}</p>
        ) : (
          events.map((e) => (
            <LogRow key={eventKey(e)} event={e} onContext={onContext} />
          ))
        )}
      </div>
      {live && !follow && (
        <p className="log-paused" role="status">
          <span className="muted">{copy.logs.paused}</span>{" "}
          <button
            type="button"
            className="btn btn-small"
            onClick={() => setFollow(true)}
          >
            {copy.logs.jumpToLatest}
          </button>
        </p>
      )}
    </div>
  );
}

function ContextPanel({
  event,
  onClose,
}: {
  event: LogEvent;
  onClose: () => void;
}) {
  const q = useQuery(logContextQuery(event));
  const split = useMemo(
    () => (q.data ? splitContext(q.data, event) : undefined),
    [q.data, event],
  );
  return (
    <section className="log-context card" aria-label={copy.logs.contextTitle}>
      <div className="log-context-head">
        <h2>{copy.logs.contextTitle}</h2>
        <button type="button" className="btn btn-small" onClick={onClose}>
          {copy.logs.hideContext}
        </button>
      </div>
      <PageState query={q} />
      {split && (
        <div className="log-list log-compact">
          {split.before.map((e) => (
            <LogRow key={eventKey(e)} event={e} />
          ))}
          <LogRow event={event} anchor />
          {split.after.map((e) => (
            <LogRow key={eventKey(e)} event={e} />
          ))}
        </div>
      )}
    </section>
  );
}

function outageSpans(outages: Outage[]): { host: string; span: string }[] {
  const seen = new Set<string>();
  const out: { host: string; span: string }[] = [];
  for (const o of outages) {
    const span = timeRange(o.from, o.to);
    const key = `${o.host} ${span}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({ host: o.host, span });
  }
  return out;
}

function LiveNotices({ state }: { state: LiveState }) {
  const m = copy.logs;
  if (state.error !== undefined) {
    return (
      <p role="alert" className="form-error">
        {state.status === "failed" ? `${m.streamFailed} ` : ""}
        {describeError(state.error)}
      </p>
    );
  }
  return (
    <>
      {state.status === "connecting" && (
        <p role="status" className="muted">
          {m.connecting}
        </p>
      )}
      {state.status === "retrying" && (
        <p role="status" className="notice">
          {m.retrying}
        </p>
      )}
      {state.status === "open" && state.reconnected && (
        <p role="status" className="notice">
          {m.reconnected}
        </p>
      )}
    </>
  );
}

interface Props {
  search: LogsSearch;
  /** A small live tail without the toolbar, for the Service page. */
  compact?: boolean;
}

/**
 * The body is keyed by what it shows, so a new filter starts with fresh live
 * events, stream state and context panel instead of resetting them in effects.
 */
export function LogView(props: Props) {
  const { search } = props;
  const key = [
    toLiveParams(search).toString(),
    search.range,
    search.from,
    search.to,
  ].join("|");
  return <LogViewBody key={key} {...props} />;
}

function LogViewBody({ search, compact = false }: Props) {
  const live = search.range === "live";
  const ready = search.host !== "";
  const history = useQuery({ ...logsQuery(search), enabled: ready && !live });
  const liveParams = toLiveParams(search).toString();
  const stream = useLiveLogs(liveParams, ready && live);
  const [context, setContext] = useState<LogEvent | null>(null);
  const [copyNote, setCopyNote] = useState<string | null>(null);

  const events = useMemo(
    () => (live ? stream.events : [...(history.data?.events ?? [])].reverse()),
    [live, stream.events, history.data],
  );
  const openContext = useCallback((e: LogEvent) => setContext(e), []);

  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(location.href);
      setCopyNote(copy.logs.linkCopied);
    } catch {
      setCopyNote(copy.logs.copyFailed);
    }
  };

  const spans = outageSpans(history.data?.outages ?? []);
  const emptyText = live ? copy.logs.liveWaiting : copy.logs.empty;
  return (
    <div className="log-view">
      {compact ? (
        <p className="log-toolbar">
          <Link to="/logs" search={search}>
            {copy.logs.openInLogs}
          </Link>
        </p>
      ) : (
        <div className="log-toolbar">
          {!live && (
            <button
              type="button"
              className="btn"
              disabled={history.isFetching}
              onClick={() => void history.refetch()}
            >
              {history.isFetching ? copy.logs.refreshing : copy.logs.refresh}
            </button>
          )}
          <button type="button" className="btn" onClick={() => void copyLink()}>
            {copy.logs.copyLink}
          </button>
          <button
            type="button"
            className="btn"
            disabled={events.length === 0}
            onClick={() =>
              downloadText(downloadName(search, new Date()), logsToText(events))
            }
          >
            {copy.logs.download}
          </button>
          {copyNote && (
            <span role="status" className="muted">
              {copyNote}
            </span>
          )}
        </div>
      )}
      {ready && !live && <PageState query={history} />}
      {live && <LiveNotices state={stream.state} />}
      {spans.map((s) => (
        <p key={`${s.host} ${s.span}`} role="status" className="notice">
          {copy.logs.outage(s.host, s.span)}
        </p>
      ))}
      {history.data?.truncated && (
        <p role="status" className="muted">
          {copy.logs.truncated(count(history.data.events.length))}
        </p>
      )}
      {context && (
        <ContextPanel event={context} onClose={() => setContext(null)} />
      )}
      {ready && (live || history.data) && (
        <LogList
          events={events}
          live={live}
          compact={compact}
          onContext={openContext}
          emptyText={emptyText}
        />
      )}
    </div>
  );
}
