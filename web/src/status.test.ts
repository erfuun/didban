import { expect, test } from "bun:test";
import type { HostView, ServiceView } from "./api/types";
import { copy } from "./copy";
import {
  displayLabel,
  displayStatus,
  problemsFor,
  statusLabel,
  worstStatus,
} from "./status";
import type { AppView } from "./api/types";

const service = (over: Partial<ServiceView>): ServiceView => ({
  host: "h1",
  project: "afraz",
  service: "web",
  container: "afraz-web-1",
  state: "running",
  health: "",
  status: "ok",
  uptimeSec: 100,
  restartCount: 0,
  cpuPercent: 1,
  memBytes: 1,
  memLimit: 0,
  revision: "abc",
  ...over,
});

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
  ...over,
});

test("statusLabel", () => {
  expect(statusLabel("down", "exited", "")).toBe("Stopped (exited)");
  expect(statusLabel("warn", "running", "unhealthy")).toBe("Unhealthy");
  expect(statusLabel("warn", "running", "starting")).toBe("Starting");
  expect(statusLabel("warn", "restarting", "")).toBe("Restarting");
  expect(statusLabel("ok", "running", "healthy")).toBe("Running");
  expect(statusLabel("ok", "running", "")).toBe("Running");
});

test("an unexpected down state still names the state", () => {
  expect(statusLabel("down", "dead", "")).toBe("Stopped (dead)");
});

test("a healthy service on a fresh host keeps its own status", () => {
  expect(displayStatus(service({}), host({}), false)).toBe("ok");
  expect(displayStatus(service({ status: "down" }), host({}), false)).toBe(
    "down",
  );
});

test("API status ok on a stale host is never ok", () => {
  expect(displayStatus(service({}), host({ stale: true }), false)).toBe(
    "unknown",
  );
});

test("an unreachable host, old data or a missing host is unknown", () => {
  const down = host({ stale: true, reachable: false });
  expect(displayStatus(service({}), down, false)).toBe("unknown");
  expect(displayStatus(service({}), host({}), true)).toBe("unknown");
  expect(displayStatus(service({}), undefined, false)).toBe("unknown");
});

test("unknown shows host-unreachable copy for a bad host", () => {
  const stale = host({ stale: true });
  expect(displayLabel(service({}), "unknown", stale)).toBe(copy.status.unknown);
  expect(
    displayLabel(
      service({ state: "exited", status: "down" }),
      "down",
      host({}),
    ),
  ).toBe("Stopped (exited)");
});

test("before the hosts load the label is a neutral Unknown, still not ok", () => {
  expect(displayStatus(service({}), undefined, false)).toBe("unknown");
  expect(displayLabel(service({}), "unknown", undefined)).toBe(
    copy.status.unknownPending,
  );
  expect(copy.status.unknownPending).not.toContain("unreachable");
});

test("an app is as bad as its worst service", () => {
  expect(worstStatus(["ok", "ok"])).toBe("ok");
  expect(worstStatus(["ok", "warn"])).toBe("warn");
  expect(worstStatus(["ok", "unknown"])).toBe("unknown");
  expect(worstStatus(["unknown", "down", "ok"])).toBe("down");
  expect(worstStatus(["warn", "unknown"])).toBe("unknown");
  expect(worstStatus([])).toBe("unknown");
});

const app = (project: string, services: ServiceView[]): AppView => ({
  project,
  label: project,
  revision: "r",
  status: "ok",
  services,
});

test("problemsFor lists a down app", () => {
  const p = problemsFor(
    [app("a", [service({ status: "down", state: "exited" })])],
    [host({})],
    false,
  );
  expect(p.apps.map((a) => a.project)).toEqual(["a"]);
  expect(p.hosts).toEqual([]);
});

test("problemsFor lists stale and down hosts", () => {
  const p = problemsFor(
    [],
    [
      host({ name: "s", stale: true }),
      host({ name: "d", stale: true, reachable: false }),
      host({ name: "g" }),
    ],
    false,
  );
  expect(p.hosts.map((h) => [h.host.name, h.level])).toEqual([
    ["s", "stale"],
    ["d", "down"],
  ]);
});

test("problemsFor is empty when everything is ok", () => {
  const p = problemsFor([app("a", [service({})])], [host({})], false);
  expect(p.apps).toEqual([]);
  expect(p.hosts).toEqual([]);
});

test("an app that is only unknown because of its host is listed via the host", () => {
  const p = problemsFor(
    [app("a", [service({ status: "down" })])],
    [host({ stale: true })],
    false,
  );
  expect(p.apps).toEqual([]);
  expect(p.hosts).toHaveLength(1);
});

test("old data lists every host and no app", () => {
  const p = problemsFor([app("a", [service({})])], [host({})], true);
  expect(p.apps).toEqual([]);
  expect(p.hosts).toHaveLength(1);
});
