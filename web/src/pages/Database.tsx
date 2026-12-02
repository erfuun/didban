import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Badge, StatCard, Table } from "@sakaniui/react";
import {
  IconActivity,
  IconAlertTriangle,
  IconDatabase,
  IconLock,
  IconPlugConnected,
} from "@sakaniui/react/icons";
import { databaseQuery } from "../api/queries";
import type {
  ActivityView,
  BackupView,
  DatabaseHostView,
  PostgresView,
} from "../api/types";
import { CheckList } from "../components/CheckList";
import { PageHeader } from "../components/PageHeader";
import { PageState } from "../components/PageState";
import { Panel } from "../components/Panel";
import { StatusMark } from "../components/StatusDot";
import { UnitName } from "../components/UnitTable";
import { copy } from "../copy";
import { bytes, count, duration, percent, shortVersion } from "../format";
import { type HostContext, useHostContext } from "../hooks";
import { backupResult, finishedText, nextText } from "../units";
import { type DisplayStatus } from "../status";

/** What to show for something measured on a host: unknown unless the host is fresh. */
function trusted(status: DisplayStatus, host: DatabaseHostView, ctx: HostContext) {
  return host.stale || ctx.old ? "unknown" : status;
}

function Activity({ title, a }: { title: string; a: ActivityView | null }) {
  const d = copy.database;
  return (
    <Panel title={title}>
      {a === null ? (
        <p className="muted">{d.nothingRunning}</p>
      ) : (
        <>
          <p className="muted">
            {d.activityMeta(duration(Math.round(a.durationSec)), a.database, a.application)}
          </p>
          {a.query && <pre className="query-text">{a.query}</pre>}
        </>
      )}
    </Panel>
  );
}

function PostgresPanel({ pg, host, ctx }: { pg: PostgresView; host: DatabaseHostView; ctx: HostContext }) {
  const d = copy.database;
  const shown = trusted(pg.status, host, ctx);
  const states = Object.entries(pg.connections).sort(([a], [b]) => a.localeCompare(b));
  return (
    <>
      <div className="kpis">
        <StatCard
          variant="icon"
          icon={IconDatabase}
          title={d.postgres}
          value={shown === "unknown" ? copy.status.unknownPending : pg.up ? d.status.up : d.status.down}
          description={pg.up ? d.version(shortVersion(pg.version)) : pg.error}
        />
        <StatCard
          variant="icon"
          icon={IconPlugConnected}
          title={d.connections}
          value={d.connectionsOf(pg.connectionsTotal, pg.maxConnections)}
          description={percent(pg.connectionsPercent)}
        />
        <StatCard
          variant="icon"
          icon={IconActivity}
          title={d.idleInTx}
          value={count(pg.idleInTransaction)}
        />
        <StatCard
          variant="icon"
          icon={IconLock}
          title={d.waitingLocks}
          value={count(pg.waitingLocks)}
        />
      </div>
      {(pg.warning || pg.stale) && (
        <p className="pg-warning">
          <IconAlertTriangle size={16} /> {pg.warning || d.stale}
        </p>
      )}
      {states.length > 0 && (
        <p className="muted" aria-label={d.byState}>
          {states.map(([s, n]) => `${s}: ${n}`).join(" · ")}
        </p>
      )}
      <div className="chart-grid">
        <Activity title={d.longestQuery} a={pg.longestQuery} />
        <Activity title={d.longestXact} a={pg.longestXact} />
      </div>
      <Panel title={d.databases} flush>
        <Table
          bordered={false}
          rowKey={(x) => x.name}
          columns={[
            {
              key: "name",
              header: d.columns.name,
              render: (x) => <bdi className="mono">{x.name}</bdi>,
            },
            { key: "sizeBytes", header: d.columns.size, render: (x) => bytes(x.sizeBytes) },
            {
              key: "cacheHitRatio",
              header: d.columns.cache,
              render: (x) => percent(x.cacheHitRatio * 100),
            },
            { key: "deadlocks", header: d.columns.deadlocks, render: (x) => count(x.deadlocks) },
            { key: "tempBytes", header: d.columns.temp, render: (x) => bytes(x.tempBytes) },
          ]}
          rows={pg.databases}
        />
      </Panel>
    </>
  );
}

function BackupsPanel({ host, ctx }: { host: DatabaseHostView; ctx: HostContext }) {
  const d = copy.database;
  const c = d.backupColumns;
  return (
    <Panel title={d.backups} flush>
      {host.backups.length === 0 ? (
        <p className="muted pad">{d.noBackups}</p>
      ) : (
        <Table
          bordered={false}
          rowKey={(b: BackupView) => b.name}
          columns={[
            {
              key: "name",
              header: c.unit,
              render: (b: BackupView) => <UnitName host={host.host} unit={b} />,
            },
            {
              key: "status",
              header: c.status,
              render: (b: BackupView) => (
                <>
                  <StatusMark shown={trusted(b.status, host, ctx)} /> {backupResult(b)}
                </>
              ),
            },
            {
              key: "finishedAt",
              header: c.finished,
              render: (b: BackupView) => finishedText(b.finishedAt, ctx.now),
            },
            {
              key: "nextRun",
              header: c.next,
              render: (b: BackupView) => nextText(b.nextRun, ctx.now),
            },
          ]}
          rows={host.backups}
        />
      )}
    </Panel>
  );
}

function HostSection({ host, ctx }: { host: DatabaseHostView; ctx: HostContext }) {
  const d = copy.database;
  return (
    <section className="db-host" aria-label={host.host}>
      <h2 className="db-host-title">
        <Link to="/hosts/$host" params={{ host: host.host }}>
          <bdi className="mono">{host.host}</bdi>
        </Link>{" "}
        {host.stale && <Badge variant="warning">{d.hostStale}</Badge>}
      </h2>
      {host.postgres ? (
        <PostgresPanel pg={host.postgres} host={host} ctx={ctx} />
      ) : (
        <Panel title={d.postgres}>
          <p className="muted">{d.noPostgres}</p>
        </Panel>
      )}
      <BackupsPanel host={host} ctx={ctx} />
      {host.checks.length > 0 && <CheckList checks={host.checks} ctx={ctx} />}
    </section>
  );
}

export function DatabasePage() {
  const q = useQuery(databaseQuery);
  const ctx = useHostContext();
  const hosts = q.data?.hosts;
  const worst = hosts?.some(
    (h) => h.postgres?.status === "down" || h.checks.some((c) => c.status === "down"),
  );
  return (
    <>
      <PageHeader
        title={copy.database.title}
        status={
          hosts &&
          hosts.length > 0 && (
            <Badge variant={worst ? "danger" : "success"}>
              {worst ? copy.checks.status.down : copy.checks.status.ok}
            </Badge>
          )
        }
      />
      <PageState query={q} />
      {hosts && hosts.length === 0 && <p className="muted">{copy.database.none}</p>}
      {hosts?.map((h) => <HostSection key={h.host} host={h} ctx={ctx} />)}
    </>
  );
}
