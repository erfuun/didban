import { expect, test } from "bun:test";
import type { HostView } from "./api/types";
import { MAX_DATA_AGE_MS, dataIsOld, hostLevel } from "./hostStatus";

const host = (over: Partial<HostView>): HostView => ({
  name: "h1",
  reachable: true,
  stale: false,
  lastSeen: "2026-11-30T12:00:00Z",
  lastError: "",
  cpuPercent: 0,
  memUsedPercent: 0,
  diskMaxPercent: 0,
  load1: 0,
  numCpu: 4,
  cpuSpark: [],
  checks: [],
  units: [],
  ...over,
});

test("only fresh data about a fresh host is ok", () => {
  expect(hostLevel(host({}), false)).toBe("ok");
  expect(hostLevel(host({ stale: true }), false)).toBe("stale");
  expect(hostLevel(host({ stale: true, reachable: false }), false)).toBe(
    "down",
  );
});

test("old data is never shown as ok", () => {
  expect(hostLevel(host({}), true)).toBe("stale");
});

test("data age threshold", () => {
  expect(dataIsOld(1000, 1000 + MAX_DATA_AGE_MS)).toBe(false);
  expect(dataIsOld(1000, 1001 + MAX_DATA_AGE_MS)).toBe(true);
  expect(dataIsOld(0, 5)).toBe(true);
});
