import { expect, test } from "bun:test";
import type { ActionView, HostActionsView, RunView } from "./api/types";
import {
  findAction,
  groupByProject,
  lastRunText,
  stateBadge,
  stateText,
  tookSeconds,
  tookText,
} from "./actions";

const run = (over: Partial<RunView>): RunView => ({
  id: 1,
  host: "risweb",
  action: "afraz-restart-web",
  label: "Restart web",
  project: "afraz-prod",
  service: "web",
  kind: "restart",
  actor: "admin",
  state: "ok",
  exitCode: 0,
  error: "",
  output: "",
  startedAt: "2026-12-02T12:00:00Z",
  finishedAt: "2026-12-02T12:00:07Z",
  ...over,
});

const action = (id: string, project: string): ActionView => ({
  id,
  label: id,
  project,
  service: "web",
  kind: "restart",
  command: "",
  confirm: "",
  running: false,
  runId: 0,
  last: null,
});

test("state text and badge never show a lost or failed run as success", () => {
  expect(stateText("ok")).toBe("Done");
  expect(stateBadge("ok")).toBe("success");
  expect(stateBadge("failed")).toBe("danger");
  expect(stateBadge("lost")).toBe("warning");
  expect(stateBadge("running")).toBe("info");
});

test("tookSeconds counts to the end, or to now while running", () => {
  expect(tookSeconds(run({}), 0)).toBe(7);
  const now = Date.parse("2026-12-02T12:01:00Z");
  expect(tookSeconds(run({ finishedAt: null, state: "running" }), now)).toBe(
    60,
  );
  expect(
    tookSeconds(run({ finishedAt: null }), Date.parse("2026-12-02T11:00:00Z")),
  ).toBe(0);
  expect(tookText(run({}), 0)).toBe("7s");
});

test("lastRunText names the state and says when, or that it never ran", () => {
  expect(lastRunText(null, 0)).toBe("Never run");
  const now = Date.parse("2026-12-02T12:10:00Z");
  expect(lastRunText(run({ state: "failed" }), now)).toContain("Failed");
});

test("groupByProject keeps the agent's order of apps and actions", () => {
  const h: HostActionsView = {
    host: "risweb",
    reachable: true,
    actions: [
      action("a", "afraz-prod"),
      action("b", "scholaratlas-prod"),
      action("c", "afraz-prod"),
    ],
  };
  const g = groupByProject(h);
  expect(g.map((p) => p.project)).toEqual(["afraz-prod", "scholaratlas-prod"]);
  expect(g[0]?.actions.map((a) => a.id)).toEqual(["a", "c"]);
});

test("findAction looks in the right host", () => {
  const hosts: HostActionsView[] = [
    { host: "risweb", reachable: true, actions: [action("a", "p")] },
    { host: "other", reachable: true, actions: [action("a", "q")] },
  ];
  expect(findAction(hosts, "other", "a")?.project).toBe("q");
  expect(findAction(hosts, "risweb", "zz")).toBeUndefined();
});
