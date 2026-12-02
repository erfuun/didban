import { expect, test } from "bun:test";
import type { CheckView, HostView, ServiceView } from "./api/types";
import { copy } from "./copy";
import {
  checkShown,
  displayLabel,
  displayStatus,
  problemsFor,
  statusLabel,
  worstFirst,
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
  checks: [],
  units: [],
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
  checks: [],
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

const check = (over: Partial<CheckView>): CheckView => ({
  id: "afraz-http",
  label: "Afraz health",
  host: "h1",
  project: "afraz",
  service: "web",
  status: "ok",
  summary: "HTTP 200",
  detail: "",
  metrics: {},
  updatedAt: "2026-12-02T10:00:00Z",
  stale: false,
  ...over,
});

test("checkShown trusts a result only while its host is fresh", () => {
  expect(checkShown(check({}), host({}), false)).toBe("ok");
  expect(checkShown(check({ status: "down" }), host({}), false)).toBe("down");
  expect(checkShown(check({}), host({ stale: true }), false)).toBe("unknown");
  expect(checkShown(check({}), host({}), true)).toBe("unknown");
  expect(checkShown(check({}), undefined, false)).toBe("unknown");
});

test("problemsFor lists failing checks of apps and hosts, not warnings", () => {
  const apps = [
    {
      ...app("afraz", [service({})]),
      checks: [
        check({ id: "b", label: "B", status: "down" }),
        check({ id: "w", label: "W", status: "warn" }),
        check({ id: "a", label: "A", status: "down" }),
      ],
    },
  ];
  const hostWithCheck = host({
    checks: [
      check({ id: "runner", label: "Runner", project: "", status: "down" }),
    ],
  });
  const p = problemsFor(apps, [hostWithCheck], false);
  expect(p.checks.map((c) => c.id)).toEqual(["a", "b", "runner"]);
  expect(p.apps).toEqual([]);
});

test("problemsFor does not list checks of a silent host; the host is listed", () => {
  const apps = [{ ...app("afraz", []), checks: [check({ status: "down" })] }];
  const p = problemsFor(apps, [host({ stale: true })], false);
  expect(p.checks).toEqual([]);
  expect(p.hosts.length).toBe(1);
});

test("worstFirst puts trouble before health", () => {
  const list: ("ok" | "warn" | "down" | "unknown")[] = ["ok", "down", "unknown", "warn"];
  expect([...list].sort(worstFirst)).toEqual(["down", "unknown", "warn", "ok"]);
});
