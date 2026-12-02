import type {
  AppView,
  CheckView,
  HostView,
  ServiceView,
  Status,
  UnitView,
} from "./api/types";
import { copy } from "./copy";
import { type HostLevel, hostLevel } from "./hostStatus";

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

/** `host` is undefined while the hosts have not loaded: unknown, but not "unreachable". */
export function displayLabel(
  service: ServiceView,
  shown: DisplayStatus,
  host: HostView | undefined,
): string {
  if (shown === "unknown") {
    return host ? copy.status.unknown : copy.status.unknownPending;
  }
  return statusLabel(shown, service.state, service.health);
}

/**
 * The status to show for a check. Like a service, a check lives on a host: when
 * that host is not fresh its last result proves nothing, so it reads unknown.
 */
export function checkShown(
  check: CheckView,
  host: HostView | undefined,
  dataOld: boolean,
): DisplayStatus {
  if (!host || hostLevel(host, dataOld) !== "ok") return "unknown";
  return check.status;
}

/** The status to show for a unit; like a check, it proves nothing on a silent host. */
export function unitShown(
  unit: UnitView,
  host: HostView | undefined,
  dataOld: boolean,
): DisplayStatus {
  if (!host || hostLevel(host, dataOld) !== "ok") return "unknown";
  return unit.status;
}

const SEVERITY: Record<DisplayStatus, number> = {
  ok: 0,
  warn: 1,
  unknown: 2,
  down: 3,
};

/** Orders statuses worst first, for sorting lists that should lead with trouble. */
export function worstFirst(a: DisplayStatus, b: DisplayStatus): number {
  return SEVERITY[b] - SEVERITY[a];
}

/** The worst of several statuses; no services at all cannot be vouched for. */
export function worstStatus(list: DisplayStatus[]): DisplayStatus {
  let worst: DisplayStatus | undefined;
  for (const s of list) {
    if (worst === undefined || SEVERITY[s] > SEVERITY[worst]) worst = s;
  }
  return worst ?? "unknown";
}

export interface Problems {
  apps: AppView[];
  hosts: { host: HostView; level: HostLevel }[];
  /** Checks that are failing on a host that is fresh, app and host checks alike. */
  checks: CheckView[];
}

/**
 * What the Problems strip lists: apps with a service that is really down, every
 * host that is not fresh, and every check that is failing. An app that is merely
 * unknown because its host is silent is not listed; its host is.
 */
export function problemsFor(
  apps: AppView[],
  hosts: HostView[] | undefined,
  dataOld: boolean,
): Problems {
  const list = hosts ?? [];
  const failing = (c: CheckView) =>
    checkShown(
      c,
      list.find((h) => h.name === c.host),
      dataOld,
    ) === "down";
  return {
    checks: [...apps.flatMap((a) => a.checks), ...list.flatMap((h) => h.checks)]
      .filter(failing)
      .sort((a, b) => a.label.localeCompare(b.label)),
    apps: apps.filter(
      (a) =>
        worstStatus(
          a.services.map((s) =>
            displayStatus(
              s,
              list.find((h) => h.name === s.host),
              dataOld,
            ),
          ),
        ) === "down",
    ),
    hosts: list
      .map((host) => ({ host, level: hostLevel(host, dataOld) }))
      .filter((x) => x.level !== "ok"),
  };
}
