import type { HostView } from "./api/types";
import { copy } from "./copy";

export type HostLevel = "ok" | "stale" | "down";

/** Overview data older than this is not trusted to say a host is fine (poll is 15s). */
export const MAX_DATA_AGE_MS = 45_000;

/** A host is only "ok" when the hub says it is fresh and the data itself is recent. */
export function hostLevel(host: HostView, old: boolean): HostLevel {
  if (!host.stale && !old) return "ok";
  return host.reachable ? "stale" : "down";
}

export function dataIsOld(updatedAt: number, now: number): boolean {
  return updatedAt === 0 || now - updatedAt > MAX_DATA_AGE_MS;
}

/** The one wording for a host level, used by every place that names it. */
export function hostLevelText(level: HostLevel): string {
  return copy.hosts[level];
}
