// URL state of the Errors list and the Host page. Both keep their defaults out
// of the URL: a missing key means the default.
import type { ErrorStatus } from "./api/types";

export const ERROR_STATUSES: readonly ErrorStatus[] = [
  "new",
  "seen",
  "resolved",
  "ignored",
];
export const DEFAULT_ERROR_STATUSES: readonly ErrorStatus[] = ["new", "seen"];

export interface ErrorsSearch {
  status?: ErrorStatus[];
}

function sameSet(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

/** Known statuses, once each, in the fixed display order. */
function normalizeStatuses(v: unknown): ErrorStatus[] {
  const items = Array.isArray(v) ? v : [v];
  return ERROR_STATUSES.filter((s) => items.includes(s));
}

export function stripErrorsDefaults(s: ErrorsSearch): ErrorsSearch {
  const status = normalizeStatuses(s.status);
  return status.length === 0 || sameSet(status, DEFAULT_ERROR_STATUSES)
    ? {}
    : { status };
}

/** TanStack Router `validateSearch`: anything unknown becomes the default. */
export function validateErrorsSearch(raw: Record<string, unknown>) {
  return stripErrorsDefaults({ status: normalizeStatuses(raw.status) });
}

export function effectiveStatuses(s: ErrorsSearch): readonly ErrorStatus[] {
  return s.status ?? DEFAULT_ERROR_STATUSES;
}

/** Adds or removes `st`; the last selected status stays, since none would mean all. */
export function toggleStatus(
  current: readonly ErrorStatus[],
  st: ErrorStatus,
): ErrorStatus[] {
  if (!current.includes(st)) return normalizeStatuses([...current, st]);
  return current.length === 1 ? [...current] : current.filter((s) => s !== st);
}

export const HOST_RANGES = ["1h", "24h", "7d", "30d"] as const;
export type HostRange = (typeof HOST_RANGES)[number];
export const DEFAULT_HOST_RANGE: HostRange = "1h";

export interface HostSearch {
  range?: HostRange;
}

export function stripHostDefaults(s: HostSearch): HostSearch {
  return s.range && s.range !== DEFAULT_HOST_RANGE ? { range: s.range } : {};
}

export function validateHostSearch(raw: Record<string, unknown>): HostSearch {
  const r = HOST_RANGES.find((x) => x === raw.range);
  return stripHostDefaults({ range: r });
}

/** Percentiles need enough samples to mean something, so the page opens on a day. */
export const DEFAULT_PERF_RANGE: HostRange = "24h";

export function stripPerfDefaults(s: HostSearch): HostSearch {
  return s.range && s.range !== DEFAULT_PERF_RANGE ? { range: s.range } : {};
}

export function validatePerfSearch(raw: Record<string, unknown>): HostSearch {
  const r = HOST_RANGES.find((x) => x === raw.range);
  return stripPerfDefaults({ range: r });
}
