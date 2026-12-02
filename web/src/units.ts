import type { BackupView, UnitView } from "./api/types";
import { copy } from "./copy";
import { isNever, relative, until } from "./format";

/** `active (running)`, or just the state when there is no sub-state. */
export function unitState(u: UnitView): string {
  return u.sub && u.sub !== u.active ? `${u.active} (${u.sub})` : u.active;
}

/** The outcome of a service's last run, in words. Timers and other units have none. */
export function unitResult(u: UnitView): string {
  if (u.kind !== "service") return copy.format.none;
  if (u.active === "activating") return copy.units.running;
  if (u.active === "failed" || (u.result && u.result !== "success"))
    return copy.units.failed(u.result);
  // A service that is running and never exited has no last run to report.
  if (isNever(u.finishedAt))
    return u.active === "active" ? copy.format.none : copy.units.neverRan;
  return copy.units.succeeded;
}

/** When a unit last finished, or "—" if it never did since boot. */
export function finishedText(iso: string, now: number): string {
  return relative(iso, now) ?? copy.format.none;
}

/** When a timer fires next, or "—" for a unit without a schedule. */
export function nextText(iso: string, now: number): string {
  return until(iso, now) ?? copy.format.none;
}

/** The outcome of a backup's last run, in words. */
export function backupResult(b: BackupView): string {
  if (b.active === "activating") return copy.database.backupRunning;
  if (b.active === "failed" || (b.result && b.result !== "success"))
    return copy.database.backupFailed(b.result, b.exitCode);
  if (isNever(b.finishedAt))
    return copy.database.backupUnknown;
  return copy.database.backupOk;
}
