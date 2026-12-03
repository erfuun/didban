import type { ActionView, HostActionsView, RunView } from "./api/types";
import { copy } from "./copy";
import { duration, relative } from "./format";

/** What a run's state is called in the page. */
export function stateText(state: RunView["state"]): string {
  return copy.actions.state[state];
}

/** Badge colour of a run state: failures and lost runs are never green. */
export function stateBadge(
  state: RunView["state"],
): "success" | "danger" | "warning" | "info" {
  switch (state) {
    case "ok":
      return "success";
    case "failed":
      return "danger";
    case "lost":
      return "warning";
    default:
      return "info";
  }
}

/** Seconds a run took, up to `now` (epoch ms) while it is still going. */
export function tookSeconds(
  r: Pick<RunView, "startedAt" | "finishedAt">,
  now: number,
): number {
  const start = Date.parse(r.startedAt);
  const end = r.finishedAt ? Date.parse(r.finishedAt) : now;
  return Math.max(0, Math.round((end - start) / 1000));
}

export function tookText(
  r: Pick<RunView, "startedAt" | "finishedAt">,
  now: number,
): string {
  return duration(tookSeconds(r, now));
}

/** "Done 5 min ago", or "Never run". */
export function lastRunText(last: RunView | null, now: number): string {
  if (last === null) return copy.actions.neverRun;
  const when = relative(last.finishedAt ?? last.startedAt, now) ?? "";
  return copy.actions.lastRun(stateText(last.state), when);
}

export interface ProjectActions {
  project: string;
  actions: ActionView[];
}

/** Groups a host's actions by app, apps in the order the agent lists them. */
export function groupByProject(h: HostActionsView): ProjectActions[] {
  const out: ProjectActions[] = [];
  for (const a of h.actions) {
    let g = out.find((p) => p.project === a.project);
    if (!g) {
      g = { project: a.project, actions: [] };
      out.push(g);
    }
    g.actions.push(a);
  }
  return out;
}

/** The action a run belongs to, for its confirm text, in the list the page holds. */
export function findAction(
  hosts: HostActionsView[],
  host: string,
  id: string,
): ActionView | undefined {
  return hosts.find((h) => h.host === host)?.actions.find((a) => a.id === id);
}
