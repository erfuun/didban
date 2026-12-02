import type { LogContext, LogEvent } from "./api/types";
import type { LogsSearch } from "./logsSearch";

const keys = new WeakMap<LogEvent, number>();
let nextKey = 0;

/** A stable React key per event object; events carry no id of their own. */
export function eventKey(e: LogEvent): number {
  let k = keys.get(e);
  if (k === undefined) {
    k = nextKey++;
    keys.set(e, k);
  }
  return k;
}

export function firstLine(text: string): string {
  const i = text.indexOf("\n");
  return i < 0 ? text : text.slice(0, i);
}

/** How many lines an event has beyond the first. */
export function extraLines(text: string): number {
  let n = 0;
  for (const ch of text) if (ch === "\n") n++;
  return n;
}

export function isErrorLevel(level: string): boolean {
  return level === "error" || level === "critical";
}

function slug(s: string): string {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9_.-]+/g, "-")
    .replace(/^[-.]+|-+$/g, "");
}

/** A download file name from host, app and time, safe on every file system. */
export function downloadName(s: LogsSearch, now: Date): string {
  const stamp = now.toISOString().replace(/[-:]/g, "").slice(0, 15);
  const parts = ["didban-logs", s.host, s.project, stamp].flatMap((p) =>
    p ? [slug(p)] : [],
  );
  return `${parts.filter(Boolean).join("_")}.txt`;
}

/** Plain text for a download: one event per entry, multi-line text kept intact. */
export function logsToText(events: LogEvent[]): string {
  return events
    .map((e) => `${e.time} ${e.level} ${e.service} ${e.text}\n`)
    .join("");
}

function same(a: LogEvent, b: LogEvent): boolean {
  return a.time === b.time && a.text === b.text && a.container === b.container;
}

/** The context lists without the anchor event itself, which the view shows between them. */
export function splitContext(
  ctx: LogContext,
  anchor: LogEvent,
): { before: LogEvent[]; after: LogEvent[] } {
  const drop = (list: LogEvent[]) => {
    const i = list.findIndex((e) => same(e, anchor));
    return i < 0 ? list : [...list.slice(0, i), ...list.slice(i + 1)];
  };
  return { before: drop(ctx.before), after: drop(ctx.after) };
}
