import type { FiringView, HistoryView, RuleView, Thresholds } from "./api/types";
import { copy } from "./copy";
import { clock, duration, isNever, relative } from "./format";

/** One number in the thresholds form. The ranges mirror the hub's validation. */
export interface ThresholdField {
  key: Exclude<keyof Thresholds, "ignoreServices">;
  min: number;
  max: number;
  step?: number;
}

export const THRESHOLD_FIELDS: ThresholdField[] = [
  { key: "serviceDownMinutes", min: 0, max: 1440 },
  { key: "restartCount", min: 2, max: 1000 },
  { key: "restartWindowMinutes", min: 1, max: 1440 },
  { key: "errorBurstCount", min: 2, max: 100000 },
  { key: "errorBurstWindowMinutes", min: 1, max: 60 },
  { key: "checkFailStreak", min: 1, max: 20 },
  { key: "diskPercent", min: 50, max: 99 },
  { key: "memAvailPercent", min: 1, max: 50 },
  { key: "memMinutes", min: 0, max: 1440 },
  { key: "loadFactor", min: 0.1, max: 100, step: 0.1 },
  { key: "loadMinutes", min: 0, max: 1440 },
  { key: "agentLostMinutes", min: 1, max: 1440 },
  { key: "pgConnPercent", min: 10, max: 100 },
  { key: "pgXactMinutes", min: 1, max: 10080 },
  { key: "backupMaxHours", min: 1, max: 720 },
  { key: "certDays", min: 1, max: 365 },
  { key: "repeatHours", min: 1, max: 168 },
];

/** The problem with a typed value, or undefined when it is fine. */
export function fieldProblem(f: ThresholdField, raw: string): string | undefined {
  const n = Number(raw);
  if (raw.trim() === "" || !Number.isFinite(n)) return copy.settings.needNumber;
  if (f.step === undefined && !Number.isInteger(n)) return copy.settings.needWhole;
  if (n < f.min || n > f.max) return copy.settings.range(f.min, f.max);
  return undefined;
}

/** `project/service` lines, one per row, as typed in the form. */
export function parseIgnore(text: string): string[] {
  const seen = new Set<string>();
  for (const part of text.split(/[\n,]/)) {
    const v = part.trim();
    if (v) seen.add(v);
  }
  return [...seen];
}

export function formatIgnore(list: string[]): string {
  return list.join("\n");
}

/** Whether `project/service` has the shape the hub accepts. */
export function validIgnoreEntry(entry: string): boolean {
  const [project, service, ...rest] = entry.split("/");
  return (
    rest.length === 0 &&
    !!project &&
    !!service &&
    entry.length <= 128 &&
    !/\s/.test(entry)
  );
}

/** How a history row ended, in words. */
export function historyState(h: HistoryView): string {
  if (h.event) return copy.alerts.eventState;
  if (isNever(h.resolvedAt)) return copy.alerts.stillFiring;
  const secs = Math.max(
    0,
    Math.round((Date.parse(h.resolvedAt) - Date.parse(h.firedAt)) / 1000),
  );
  return copy.alerts.resolvedAfter(duration(secs));
}

/** What the rules table says about a rule's mute. */
export function ruleMuteText(r: RuleView): string {
  if (!r.muted) return copy.alerts.active;
  return isNever(r.mutedUntil)
    ? copy.alerts.muted
    : copy.alerts.mutedUntil(clock(r.mutedUntil));
}

/** Whether a firing alert's own messages are on, and why not. */
export function firingNote(f: FiringView, now: number): string {
  if (f.muted) return copy.alerts.mutedNote;
  if (isNever(f.notifiedAt)) return copy.alerts.notAnnounced;
  return copy.alerts.announced(relative(f.notifiedAt, now) ?? copy.format.none);
}

/** How many firing alerts want attention: muted ones do not. */
export function attentionCount(firing: FiringView[]): number {
  return firing.filter((f) => !f.muted).length;
}
