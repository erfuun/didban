import { memo, useLayoutEffect, useRef, useState } from "react";
import type { LogEvent } from "../api/types";
import { copy } from "../copy";
import { clock, count } from "../format";
import { eventKey, extraLines, firstLine, isErrorLevel } from "../logEvents";

/** How close to the bottom counts as "at the bottom" for auto-scroll. */
const BOTTOM_SLOP_PX = 24;

interface RowProps {
  event: LogEvent;
  /** Absent for rows inside the context panel. */
  onContext?: (e: LogEvent) => void;
  anchor?: boolean;
}

/** Log text is always rendered as React text nodes, never as HTML. */
export const LogRow = memo(function LogRow({
  event,
  onContext,
  anchor,
}: RowProps) {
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
export function LogList({
  events,
  live,
  compact,
  onContext,
  emptyText,
}: ListProps) {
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
