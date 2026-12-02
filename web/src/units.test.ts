import { expect, test } from "bun:test";
import type { BackupView, UnitView } from "./api/types";
import { copy } from "./copy";
import { isNever, shortVersion, timeUntil } from "./format";
import {
  backupResult,
  finishedText,
  nextText,
  unitResult,
  unitState,
} from "./units";

const NEVER = "0001-01-01T00:00:00Z";

const unit = (over: Partial<UnitView>): UnitView => ({
  name: "afraz-backup-full.service",
  kind: "service",
  description: "",
  active: "inactive",
  sub: "dead",
  result: "success",
  exitCode: 0,
  status: "ok",
  startedAt: NEVER,
  finishedAt: "2026-12-02T02:00:00Z",
  lastTrigger: NEVER,
  nextElapse: NEVER,
  triggers: "",
  logService: "afraz-backup-full",
  stale: false,
  ...over,
});

test("unitState shows the sub-state unless it repeats the state", () => {
  expect(unitState(unit({ active: "active", sub: "running" }))).toBe(
    "active (running)",
  );
  expect(unitState(unit({ active: "failed", sub: "failed" }))).toBe("failed");
  expect(unitState(unit({ active: "active", sub: "" }))).toBe("active");
});

test("unitResult words the last run", () => {
  expect(unitResult(unit({}))).toBe(copy.units.succeeded);
  expect(unitResult(unit({ result: "exit-code" }))).toBe(
    copy.units.failed("exit-code"),
  );
  expect(unitResult(unit({ active: "failed", result: "" }))).toBe(
    copy.units.failed(""),
  );
  expect(unitResult(unit({ active: "activating" }))).toBe(copy.units.running);
  expect(unitResult(unit({ finishedAt: NEVER }))).toBe(copy.units.neverRan);
  expect(
    unitResult(unit({ finishedAt: NEVER, active: "active", sub: "running" })),
  ).toBe(copy.format.none);
  expect(unitResult(unit({ kind: "timer" }))).toBe(copy.format.none);
});

test("isNever recognises the zero time", () => {
  expect(isNever(NEVER)).toBe(true);
  expect(isNever("not a date")).toBe(true);
  expect(isNever("2026-12-02T02:00:00Z")).toBe(false);
});

test("timeUntil counts forward and treats the past as due", () => {
  const now = new Date("2026-12-02T12:00:00Z");
  const at = (min: number) => new Date(now.getTime() + min * 60_000);
  expect(timeUntil(at(-5), now)).toBe(copy.format.due);
  expect(timeUntil(at(0), now)).toBe(copy.format.due);
  expect(timeUntil(at(0.5), now)).toBe(copy.format.inMin(1));
  expect(timeUntil(at(45), now)).toBe(copy.format.inMin(45));
  expect(timeUntil(at(180), now)).toBe(copy.format.inHours(3));
  expect(timeUntil(at(60 * 24 * 3), now)).toBe(copy.format.inDays(3));
});

test("finishedText and nextText show a dash for never", () => {
  const now = Date.parse("2026-12-02T12:00:00Z");
  expect(finishedText(NEVER, now)).toBe(copy.format.none);
  expect(finishedText("2026-12-02T10:00:00Z", now)).toBe(
    copy.format.hoursAgo(2),
  );
  expect(nextText(NEVER, now)).toBe(copy.format.none);
  expect(nextText("2026-12-02T15:00:00Z", now)).toBe(copy.format.inHours(3));
});

const backup = (over: Partial<BackupView>): BackupView => ({
  name: "afraz-backup-full.service",
  status: "ok",
  active: "inactive",
  result: "success",
  exitCode: 0,
  finishedAt: "2026-12-02T02:00:00Z",
  nextRun: NEVER,
  logService: "afraz-backup-full",
  ...over,
});

test("backupResult words each outcome", () => {
  expect(backupResult(backup({}))).toBe(copy.database.backupOk);
  expect(backupResult(backup({ active: "activating" }))).toBe(
    copy.database.backupRunning,
  );
  expect(backupResult(backup({ result: "exit-code", exitCode: 2 }))).toBe(
    copy.database.backupFailed("exit-code", 2),
  );
  expect(backupResult(backup({ finishedAt: NEVER }))).toBe(
    copy.database.backupUnknown,
  );
});

test("shortVersion keeps the number and drops the distro suffix", () => {
  expect(shortVersion("16.15 (Ubuntu 16.15-0ubuntu0.24.04.1)")).toBe("16.15");
  expect(shortVersion("16.4")).toBe("16.4");
  expect(shortVersion("")).toBe("");
});
