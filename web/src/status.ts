import type { HostView, ServiceView, Status } from "./api/types";
import { copy } from "./copy";
import { hostLevel } from "./hostStatus";

/** What a dot shows: the API status, or "unknown" when it cannot be trusted. */
export type DisplayStatus = Status | "unknown";

/** Plain-language state of one container, e.g. `Unhealthy`. */
export function statusLabel(s: Status, state: string, health: string): string {
  const m = copy.status;
  if (state === "restarting") return m.restarting;
  if (s === "down") return m.stopped(state);
  if (health === "unhealthy") return m.unhealthy;
  if (health === "starting") return m.starting;
  return s === "ok" ? m.running : m.degraded;
}

/**
 * The status to show for a service. The API keeps the last status it saw from a
 * host, so a service on a silent host would otherwise stay green forever; when the
 * host (or the data about it) is not fresh, nothing may be reported as healthy.
 */
export function displayStatus(
  service: ServiceView,
  host: HostView | undefined,
  dataOld: boolean,
): DisplayStatus {
  if (!host || hostLevel(host, dataOld) !== "ok") return "unknown";
  return service.status;
}

export function displayLabel(
  service: ServiceView,
  shown: DisplayStatus,
): string {
  return shown === "unknown"
    ? copy.status.unknown
    : statusLabel(shown, service.state, service.health);
}

const SEVERITY: Record<DisplayStatus, number> = {
  ok: 0,
  warn: 1,
  unknown: 2,
  down: 3,
};

/** The worst of several statuses; no services at all cannot be vouched for. */
export function worstStatus(list: DisplayStatus[]): DisplayStatus {
  let worst: DisplayStatus | undefined;
  for (const s of list) {
    if (worst === undefined || SEVERITY[s] > SEVERITY[worst]) worst = s;
  }
  return worst ?? "unknown";
}
