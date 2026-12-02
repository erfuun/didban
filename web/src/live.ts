import { ApiError, clearMe, getMe, toError } from "./api/client";
import type { LogEvent } from "./api/types";

/** Live mode keeps this many events and drops the oldest. */
export const LIVE_CAP = 2000;
export const BACKOFF_START_MS = 1000;
export const BACKOFF_MAX_MS = 30_000;

/** Appends `incoming` to `prev` and keeps only the newest `cap` events. */
export function appendCapped(
  prev: LogEvent[],
  incoming: LogEvent[],
  cap = LIVE_CAP,
): LogEvent[] {
  if (incoming.length === 0) return prev;
  const all = prev.length === 0 ? incoming : [...prev, ...incoming];
  return all.length > cap ? all.slice(all.length - cap) : all;
}

export function nextBackoff(ms: number): number {
  return Math.min(ms * 2, BACKOFF_MAX_MS);
}

export type LiveState = {
  status: "connecting" | "open" | "retrying" | "failed";
  /** True once the stream came back after dropping: lines may be missing. */
  reconnected: boolean;
  /** Why the stream is not up, when the hub said (too many streams, bad filter). */
  error?: unknown;
};

/** The part of EventSource the wrapper uses, so tests can inject a fake. */
export interface EventSourceLike {
  addEventListener(type: string, fn: (e: { data: string }) => void): void;
  close(): void;
}

export type ProbeResult =
  { kind: "retry"; error?: unknown } | { kind: "stop"; error: unknown };

export interface LiveOptions {
  onState?: (s: LiveState) => void;
  createSource?: (url: string) => EventSourceLike;
  /** Runs `fn` after `ms` and returns a canceller. */
  schedule?: (fn: () => void, ms: number) => () => void;
  /** Finds out why a stream failed; EventSource itself never says. */
  probe?: (url: string) => Promise<ProbeResult>;
}

/**
 * After a failed stream: re-check the session through the normal client (a 401
 * then takes the login redirect and the stream stays down), then learn the
 * stream's own status, because EventSource hides it. The probe stream is
 * aborted as soon as its headers arrive.
 */
async function defaultProbe(url: string): Promise<ProbeResult> {
  clearMe();
  try {
    await getMe();
  } catch (e) {
    return e instanceof ApiError && e.status === 401
      ? { kind: "stop", error: e }
      : { kind: "retry" };
  }
  const abort = new AbortController();
  try {
    const res = await fetch(url, {
      credentials: "same-origin",
      signal: abort.signal,
    });
    if (res.ok) return { kind: "retry" };
    const err = await toError(res);
    // A bad filter will not fix itself; anything else (429, 5xx) might.
    return err.status === 400
      ? { kind: "stop", error: err }
      : { kind: "retry", error: err };
  } catch {
    return { kind: "retry" };
  } finally {
    abort.abort();
  }
}

function parseEvent(data: string): LogEvent | undefined {
  try {
    const v = JSON.parse(data) as Partial<LogEvent> | null;
    if (v && typeof v.text === "string" && typeof v.time === "string")
      return v as LogEvent;
  } catch {
    // An unparseable line is dropped; the next event is unaffected.
  }
  return undefined;
}

/**
 * Follows the live log stream. Native EventSource gives up for good on a non-200
 * answer, so this closes it on any error and reconnects itself with backoff.
 * Returns an unsubscribe function that closes the source and clears timers.
 */
export function subscribeLogs(
  params: URLSearchParams,
  onEvent: (e: LogEvent) => void,
  opts: LiveOptions = {},
): () => void {
  const url = `/api/live/logs?${params.toString()}`;
  const createSource = opts.createSource ?? ((u) => new EventSource(u));
  const schedule =
    opts.schedule ??
    ((fn, ms) => {
      const id = setTimeout(fn, ms);
      return () => clearTimeout(id);
    });
  const probe = opts.probe ?? defaultProbe;

  let closed = false;
  let source: EventSourceLike | undefined;
  let cancelTimer: (() => void) | undefined;
  let delay = BACKOFF_START_MS;
  let reconnected = false;
  let failedBefore = false;

  const emit = (status: LiveState["status"], error?: unknown) =>
    opts.onState?.({ status, reconnected, error });

  const fail = async (src: EventSourceLike) => {
    src.close();
    if (closed) return;
    emit("retrying");
    const result = await probe(url);
    if (closed) return;
    if (result.kind === "stop") {
      emit("failed", result.error);
      return;
    }
    emit("retrying", result.error);
    const wait = delay;
    delay = nextBackoff(delay);
    cancelTimer = schedule(() => {
      cancelTimer = undefined;
      if (!closed) open();
    }, wait);
  };

  const open = () => {
    emit("connecting");
    const src = createSource(url);
    source = src;
    let failed = false;
    src.addEventListener("open", () => {
      if (closed || source !== src) return;
      if (failedBefore) reconnected = true;
      delay = BACKOFF_START_MS;
      emit("open");
    });
    src.addEventListener("log", (e) => {
      if (closed || source !== src) return;
      const ev = parseEvent(e.data);
      if (ev) onEvent(ev);
    });
    src.addEventListener("error", () => {
      if (closed || source !== src || failed) return;
      failed = true;
      failedBefore = true;
      void fail(src);
    });
  };

  open();
  return () => {
    if (closed) return;
    closed = true;
    cancelTimer?.();
    source?.close();
  };
}
