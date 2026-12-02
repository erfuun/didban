import { expect, test } from "bun:test";
import type { FiringView, HistoryView, RuleView } from "./api/types";
import {
  THRESHOLD_FIELDS,
  attentionCount,
  fieldProblem,
  firingNote,
  formatIgnore,
  historyState,
  parseIgnore,
  ruleMuteText,
  validIgnoreEntry,
} from "./alerts";
import { ApiError } from "./api/client";
import { copy, describeError } from "./copy";

const NEVER = "0001-01-01T00:00:00Z";

const firing = (over: Partial<FiringView>): FiringView => ({
  key: "k",
  rule: "disk",
  ruleLabel: "Disk nearly full",
  title: "risweb: / is 91% full",
  link: "/hosts/risweb",
  severity: "warning",
  since: "2026-12-02T10:00:00Z",
  notifiedAt: NEVER,
  muted: false,
  ...over,
});

test("parseIgnore accepts lines and commas, trims, drops blanks and repeats", () => {
  expect(
    parseIgnore("afraz-prod/migrate\n  scholaratlas-prod/init , afraz-prod/migrate\n\n"),
  ).toEqual(["afraz-prod/migrate", "scholaratlas-prod/init"]);
  expect(parseIgnore("")).toEqual([]);
  expect(formatIgnore(["a/b", "c/d"])).toBe("a/b\nc/d");
});

test("validIgnoreEntry matches the hub's rule", () => {
  expect(validIgnoreEntry("afraz-prod/migrate")).toBe(true);
  for (const bad of ["afraz-prod", "/svc", "p/", "a/b/c", "a b/c", "a/ b", "x".repeat(130) + "/y"]) {
    expect(validIgnoreEntry(bad)).toBe(false);
  }
});

test("fieldProblem checks type, wholeness and range", () => {
  const disk = THRESHOLD_FIELDS.find((f) => f.key === "diskPercent")!;
  const load = THRESHOLD_FIELDS.find((f) => f.key === "loadFactor")!;
  expect(fieldProblem(disk, "85")).toBeUndefined();
  expect(fieldProblem(disk, "")).toBe(copy.settings.needNumber);
  expect(fieldProblem(disk, "abc")).toBe(copy.settings.needNumber);
  expect(fieldProblem(disk, "85.5")).toBe(copy.settings.needWhole);
  expect(fieldProblem(disk, "100")).toBe(copy.settings.range(50, 99));
  expect(fieldProblem(disk, "49")).toBe(copy.settings.range(50, 99));
  expect(fieldProblem(load, "1.5")).toBeUndefined();
  expect(fieldProblem(load, "0")).toBe(copy.settings.range(0.1, 100));
});

test("every threshold the hub knows has a field and a label", () => {
  for (const f of THRESHOLD_FIELDS) {
    expect(copy.settings.fields[f.key]).toBeDefined();
  }
  expect(new Set(THRESHOLD_FIELDS.map((f) => f.key)).size).toBe(THRESHOLD_FIELDS.length);
});

test("historyState words how a row ended", () => {
  const h = (over: Partial<HistoryView>): HistoryView => ({
    id: 1,
    rule: "disk",
    ruleLabel: "Disk nearly full",
    title: "t",
    link: "/",
    severity: "warning",
    event: false,
    firedAt: "2026-12-02T10:00:00Z",
    resolvedAt: NEVER,
    ...over,
  });
  expect(historyState(h({}))).toBe(copy.alerts.stillFiring);
  expect(historyState(h({ event: true }))).toBe(copy.alerts.eventState);
  expect(historyState(h({ resolvedAt: "2026-12-02T10:05:00Z" }))).toBe(
    copy.alerts.resolvedAfter("5m"),
  );
});

test("ruleMuteText and firingNote say why a message is or is not coming", () => {
  const rule = (over: Partial<RuleView>): RuleView => ({
    id: "disk",
    label: "Disk",
    muted: false,
    mutedUntil: NEVER,
    ...over,
  });
  expect(ruleMuteText(rule({}))).toBe(copy.alerts.active);
  expect(ruleMuteText(rule({ muted: true }))).toBe(copy.alerts.muted);
  expect(ruleMuteText(rule({ muted: true, mutedUntil: "2026-12-02T14:05:00Z" }))).toContain(
    "Muted until",
  );
  const now = Date.parse("2026-12-02T12:00:00Z");
  expect(firingNote(firing({}), now)).toBe(copy.alerts.notAnnounced);
  expect(firingNote(firing({ muted: true }), now)).toBe(copy.alerts.mutedNote);
  expect(firingNote(firing({ notifiedAt: "2026-12-02T11:00:00Z" }), now)).toBe(
    copy.alerts.announced(copy.format.hoursAgo(1)),
  );
});

test("attentionCount leaves muted alerts out", () => {
  expect(attentionCount([firing({}), firing({ muted: true }), firing({ key: "b" })])).toBe(2);
  expect(attentionCount([])).toBe(0);
});

test("describeError shows the hub's reason for a rejected setting", () => {
  expect(describeError(new ApiError(400, "invalid", undefined, undefined, "diskPercent must be between 50 and 99"))).toBe(
    "diskPercent must be between 50 and 99",
  );
  expect(describeError(new ApiError(400, "invalid"))).toBe(copy.errors.unsupported);
  expect(describeError(new ApiError(400, "password_too_short"))).toBe(copy.settings.passwordShort);
  expect(describeError(new ApiError(400, "password_unchanged"))).toBe(copy.settings.passwordSame);
});
