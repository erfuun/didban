import { Link } from "@tanstack/react-router";
import { Table } from "@sakaniui/react";
import type { UnitView } from "../api/types";
import { copy } from "../copy";
import { type HostContext, findHost } from "../hooks";
import { DEFAULT_LOGS_SEARCH, patchSearch } from "../logsSearch";
import { type DisplayStatus, unitShown } from "../status";
import { finishedText, nextText, unitResult, unitState } from "../units";
import { Panel } from "./Panel";
import { StatusMark } from "./StatusDot";

/** The link to a unit's journald logs, or its plain name when it has none. */
export function UnitName({
  unit,
  host,
}: {
  unit: Pick<UnitView, "name" | "logService">;
  host: string;
}) {
  if (!unit.logService) return <bdi className="mono">{unit.name}</bdi>;
  return (
    <Link
      to="/logs"
      search={patchSearch(DEFAULT_LOGS_SEARCH, {
        host,
        services: [unit.logService],
      })}
      title={copy.units.openLogs(unit.name)}
    >
      <bdi className="mono">{unit.name}</bdi>
    </Link>
  );
}

/** The systemd units of one host. */
export function UnitTable({
  units,
  host,
  ctx,
}: {
  units: UnitView[];
  host: string;
  ctx: HostContext;
}) {
  const c = copy.units.columns;
  const shown = (u: UnitView): DisplayStatus =>
    unitShown(u, findHost(ctx, host), ctx.old);
  return (
    <Panel title={copy.units.title} hint={copy.units.hint} flush>
      <Table
        bordered={false}
        rowKey={(u) => u.name}
        columns={[
          {
            key: "name",
            header: c.unit,
            render: (u) => <UnitName unit={u} host={host} />,
          },
          {
            key: "active",
            header: c.state,
            render: (u) => (
              <>
                <StatusMark shown={shown(u)} /> {unitState(u)}
              </>
            ),
          },
          { key: "result", header: c.result, render: (u) => unitResult(u) },
          {
            key: "finishedAt",
            header: c.finished,
            render: (u) =>
              u.kind === "service"
                ? finishedText(u.finishedAt, ctx.now)
                : copy.format.none,
          },
          {
            key: "nextElapse",
            header: c.next,
            render: (u) =>
              u.kind === "timer"
                ? nextText(u.nextElapse, ctx.now)
                : copy.format.none,
          },
        ]}
        rows={units}
      />
    </Panel>
  );
}
