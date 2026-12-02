import type { LogEvent } from "./api/types";

// The URL is the state of the Logs page. Everything here is a plain value the
// hub validates again; the browser never builds a log query itself.

export const RANGES = ["live", "15m", "1h", "6h", "24h", "custom"] as const;
export type Range = (typeof RANGES)[number];

/** The level names the hub filters on (internal/logs). "unknown" is not filterable. */
export const LEVELS = [
  "debug",
  "info",
  "warning",
  "error",
  "critical",
] as const;

export type LogsSearch = {
  /** Empty until the Logs page has resolved the first host. */
  host: string;
  project?: string;
  services: string[];
  levels: string[];
  q?: string;
  regex: boolean;
  range: Range;
  from?: string;
  to?: string;
};

export const LABEL = /^[a-z0-9][a-z0-9_.-]{0,62}$/;
export const MAX_TEXT = 200;
const MAX_VALUES = 20;
const ISO = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/;

const PRESET_MS: Record<string, number> = {
  "15m": 15 * 60_000,
  "1h": 60 * 60_000,
  "6h": 6 * 60 * 60_000,
  "24h": 24 * 60 * 60_000,
};

function scalar(v: unknown): string | undefined {
  if (typeof v === "string") return v;
  // The router's JSON parsing turns `?host=123` into a number.
  if (typeof v === "number" && Number.isFinite(v)) return String(v);
  return undefined;
}

function list(v: unknown): string[] {
  const items = Array.isArray(v) ? v : [v];
  return items.flatMap((x) => scalar(x) ?? []);
}

function labels(v: unknown): string[] {
  return [...new Set(list(v).filter((s) => LABEL.test(s)))].slice(
    0,
    MAX_VALUES,
  );
}

function isoTime(v: unknown): string | undefined {
  const s = scalar(v);
  return s && ISO.test(s) && !Number.isNaN(Date.parse(s)) ? s : undefined;
}

/** True when `s` is a valid host, app or service label. */
export function isLabel(s: string): boolean {
  return LABEL.test(s);
}

function label(v: unknown): string | undefined {
  const s = scalar(v);
  return s && LABEL.test(s) ? s : undefined;
}

/** TanStack Router `validateSearch`: anything unknown or invalid becomes a default. */
export function validateLogsSearch(raw: Record<string, unknown>): LogsSearch {
  const out: LogsSearch = {
    host: label(raw.host) ?? "",
    services: labels(raw.services),
    levels: [
      ...new Set(
        list(raw.levels).filter((l) =>
          (LEVELS as readonly string[]).includes(l),
        ),
      ),
    ],
    regex: raw.regex === true || raw.regex === "1" || raw.regex === "true",
    range: "1h",
  };
  const project = label(raw.project);
  if (project) out.project = project;
  const q = scalar(raw.q)?.slice(0, MAX_TEXT);
  if (q) out.q = q;

  const range = scalar(raw.range);
  if (range === "custom") {
    const from = isoTime(raw.from);
    const to = isoTime(raw.to);
    if (from && to && Date.parse(from) < Date.parse(to)) {
      out.range = "custom";
      out.from = from;
      out.to = to;
    }
  } else if (RANGES.includes(range as Range)) {
    out.range = range as Range;
  }
  return out;
}

/**
 * The hub's query string for a search. A preset range is anchored at `now`; a
 * live tail has no time bounds. Services and levels are repeated keys.
 */
export function toApiParams(
  s: LogsSearch,
  now: Date,
  limit?: number,
): URLSearchParams {
  const p = new URLSearchParams();
  p.set("host", s.host);
  if (s.project) p.set("project", s.project);
  for (const svc of s.services) p.append("service", svc);
  for (const l of s.levels) p.append("level", l);
  if (s.q) {
    p.set("q", s.q);
    if (s.regex) p.set("regex", "1");
  }
  if (s.range === "custom" && s.from && s.to) {
    p.set("from", new Date(s.from).toISOString());
    p.set("to", new Date(s.to).toISOString());
  } else if (s.range !== "live") {
    const span = PRESET_MS[s.range] ?? PRESET_MS["1h"] ?? 0;
    p.set("from", new Date(now.getTime() - span).toISOString());
    p.set("to", now.toISOString());
  }
  if (limit !== undefined) p.set("limit", String(limit));
  return p;
}

/** The search a plain link to the Logs page starts from; the page fills in the host. */
export const DEFAULT_LOGS_SEARCH: LogsSearch = validateLogsSearch({});

const EPOCH = new Date(0);

/** The live stream's query string: it has no time bounds, so nothing depends on the clock. */
export function toLiveParams(s: LogsSearch): URLSearchParams {
  return toApiParams({ ...s, range: "live" }, EPOCH);
}

/** The latest search with `patch` applied; call it on the search the URL holds now. */
export function patchSearch(
  prev: LogsSearch,
  patch: Partial<LogsSearch>,
): LogsSearch {
  return { ...prev, ...patch };
}

/**
 * Only the keys that differ from what validateLogsSearch fills in, so URLs
 * stay short: no empty lists, no `regex=false`, no default range.
 */
export function stripDefaults(s: LogsSearch): Partial<LogsSearch> {
  const out: Partial<LogsSearch> = {};
  if (s.host) out.host = s.host;
  if (s.project) out.project = s.project;
  if (s.services.length > 0) out.services = s.services;
  if (s.levels.length > 0) out.levels = s.levels;
  if (s.q) out.q = s.q;
  if (s.regex) out.regex = true;
  if (s.range !== "1h") out.range = s.range;
  if (s.range === "custom") {
    out.from = s.from;
    out.to = s.to;
  }
  return out;
}

/** The outage lookup for a live view: same filters, the last hour, one line. */
export function toOutageParams(s: LogsSearch, now: Date): URLSearchParams {
  return toApiParams({ ...s, range: "1h" }, now, 1);
}

const AROUND_MS = 5 * 60_000;

/**
 * The Logs search for the lines around one event: its host, app and service,
 * five minutes either side. Undefined when the event cannot be placed (an
 * unparseable time or a host name the Logs page would reject), so the caller
 * shows no link rather than one that opens the wrong view.
 */
export function logsAround(
  e: Pick<LogEvent, "host" | "project" | "service" | "time">,
): LogsSearch | undefined {
  const t = Date.parse(e.time);
  if (Number.isNaN(t) || !isLabel(e.host)) return undefined;
  const s: LogsSearch = {
    host: e.host,
    services: isLabel(e.service) ? [e.service] : [],
    levels: [],
    regex: false,
    range: "custom",
    from: new Date(t - AROUND_MS).toISOString(),
    to: new Date(t + AROUND_MS).toISOString(),
  };
  if (isLabel(e.project)) s.project = e.project;
  return s;
}
