import { useQuery } from "@tanstack/react-query";
import { Badge, SegmentedControl, StatCard, Table } from "@sakaniui/react";
import {
  IconActivity,
  IconCpu,
  IconDatabase,
  IconServer,
} from "@sakaniui/react/icons";
import {
  Link,
  useNavigate,
  useParams,
  useSearch,
} from "@tanstack/react-router";
import { useMemo } from "react";
import { hostQuery } from "../api/queries";
import type { ServiceView } from "../api/types";
import { AreaMetric, LineMetric } from "../components/MetricChart";
import { CrumbLink, PageHeader } from "../components/PageHeader";
import { CheckList } from "../components/CheckList";
import { UnitTable } from "../components/UnitTable";
import { Panel } from "../components/Panel";
import { PageState } from "../components/PageState";
import { copy } from "../copy";
import { bytes, decimal, exactTime, percent, seenText } from "../format";
import { findHost, useHostContext } from "../hooks";
import { hostLevel, hostLevelText } from "../hostStatus";
import { HOST_RANGES, type HostRange } from "../routeSearch";

const m = copy.hostPage;

const LEVEL_BADGE = {
  ok: "success",
  stale: "warning",
  down: "danger",
} as const;

function TopTable({
  rows,
  value,
  valueLabel,
}: {
  rows: ServiceView[];
  value: (s: ServiceView) => string;
  valueLabel: string;
}) {
  return (
    <>
      {rows.length === 0 ? (
        <p className="muted pad">{m.noContainers}</p>
      ) : (
        <Table
                bordered={false}
          rowKey={(s) => s.container}
          columns={[
            {
              key: "service",
              header: m.columns.service,
              render: (s) => (
                <Link
                  to="/apps/$project/$service"
                  params={{ project: s.project, service: s.service }}
                >
                  <bdi className="mono">
                    {s.project}
                    {copy.format.pathSeparator}
                    {s.service}
                  </bdi>
                </Link>
              ),
            },
            {
              key: "container",
              header: valueLabel,
              render: (s) => value(s),
            },
          ]}
          rows={rows}
        />
      )}
    </>
  );
}

export function HostPage() {
  const { host } = useParams({ from: "/shell/hosts/$host" });
  const search = useSearch({ from: "/shell/hosts/$host" });
  const navigate = useNavigate();
  const range: HostRange = search.range ?? "1h";
  const q = useQuery(hostQuery(host, range));
  // Level and last-seen come from the overview poll, which stays fresh; this
  // page's own data may be minutes old on the long ranges.
  const ctx = useHostContext();
  const now = ctx.now;

  const series = q.data?.series;
  const numCpu = q.data?.host.numCpu ?? 0;
  const data = useMemo(() => {
    const pts = series ?? [];
    return {
      times: pts.map((p) => Date.parse(p.time) / 1000),
      cpu: pts.map((p) => p.cpuPercent),
      load: { [m.loadSeries]: pts.map((p) => p.load1) } as Record<
        string,
        number[]
      >,
      mem: pts.map((p) => p.memUsedPercent),
      disk: pts.map((p) => p.diskMaxPercent),
    };
  }, [series]);
  const loadSeries = useMemo(
    () =>
      numCpu > 0
        ? {
            ...data.load,
            [m.vcpuSeries]: data.times.map(() => numCpu),
          }
        : data.load,
    [data, numCpu],
  );

  const h = q.data?.host;
  // Without a fresh overview entry nothing vouches for the host, so it cannot read as ok.
  const live = findHost(ctx, host);
  const seen = live ?? h;
  // Until the overview has answered nothing is known yet: neutral, never "ok".
  const pending = ctx.hosts === undefined;
  const level = h
    ? live
      ? hostLevel(live, ctx.old)
      : hostLevel(h, true)
    : undefined;
  return (
    <>
      <PageHeader
        crumbs={<CrumbLink to="/">{m.back}</CrumbLink>}
        title={<bdi className="mono">{host}</bdi>}
        docTitle={host}
        status={
          level && (
            <Badge variant={pending ? "neutral" : LEVEL_BADGE[level]}>
              {pending ? copy.status.unknownPending : hostLevelText(level)}
            </Badge>
          )
        }
        subtitle={
          seen && (
            <span title={exactTime(seen.lastSeen, now)}>
              {seenText(seen.lastSeen, now)}
              {!pending && level !== "ok" && seen.lastError && (
                <>
                  {" · "}
                  {m.lastError}: <bdi className="mono">{seen.lastError}</bdi>
                </>
              )}
            </span>
          )
        }
        actions={
          <SegmentedControl
            aria-label={m.range}
            value={range}
            options={HOST_RANGES.map((r) => ({ value: r, label: m.ranges[r] }))}
            onChange={(r) =>
              void navigate({
                to: "/hosts/$host",
                params: { host },
                search: { range: r as HostRange },
              })
            }
          />
        }
      />
      <PageState query={q} />
      {h && seen && level && q.data && (
        <>
          <div className="kpis">
            <StatCard
              variant="icon"
              icon={IconCpu}
              title={copy.hostCard.cpu}
              value={percent(seen.cpuPercent)}
            />
            <StatCard
              variant="icon"
              icon={IconServer}
              title={copy.hostCard.memory}
              value={percent(seen.memUsedPercent)}
            />
            <StatCard
              variant="icon"
              icon={IconDatabase}
              title={copy.hostCard.disk}
              value={percent(seen.diskMaxPercent)}
            />
            <StatCard
              variant="icon"
              icon={IconActivity}
              title={copy.hostCard.load}
              value={decimal(seen.load1)}
              description={`${seen.numCpu} vCPU`}
            />
          </div>
          {h.checks.length > 0 && <CheckList checks={h.checks} ctx={ctx} />}
          {h.units.length > 0 && (
            <UnitTable units={h.units} host={host} ctx={ctx} />
          )}
          {q.data.series.length === 0 ? (
            <Panel title={copy.dashboard.charts}>
              <p className="muted">{m.noSeries}</p>
            </Panel>
          ) : (
            <div className="chart-grid">
              <Panel title={m.cpuChart} hint={copy.dashboard.units.percent}>
                <AreaMetric
                  times={data.times}
                  values={data.cpu}
                  range={range}
                  name={m.cpuSeries}
                  ariaLabel={m.cpuChart}
                />
              </Panel>
              <Panel title={m.loadChart} hint={copy.dashboard.units.load}>
                <LineMetric
                  times={data.times}
                  series={loadSeries}
                  range={range}
                  ariaLabel={m.loadChart}
                />
              </Panel>
              <Panel title={m.memChart} hint={copy.dashboard.units.percent}>
                <AreaMetric
                  times={data.times}
                  values={data.mem}
                  range={range}
                  name={m.memSeries}
                  ariaLabel={m.memChart}
                />
              </Panel>
              <Panel title={m.diskChart} hint={copy.dashboard.units.percent}>
                <AreaMetric
                  times={data.times}
                  values={data.disk}
                  range={range}
                  name={m.diskSeries}
                  ariaLabel={m.diskChart}
                />
              </Panel>
            </div>
          )}
          <div className="chart-grid">
            <Panel title={m.topCpu} flush>
              <TopTable
                rows={q.data.topCpu}
                value={(s) => percent(s.cpuPercent)}
                valueLabel={m.columns.cpu}
              />
            </Panel>
            <Panel title={m.topMem} flush>
              <TopTable
                rows={q.data.topMem}
                value={(s) => bytes(s.memBytes)}
                valueLabel={m.columns.memory}
              />
            </Panel>
          </div>
        </>
      )}
    </>
  );
}
