import { useQuery } from "@tanstack/react-query";
import { Badge, Table } from "@sakaniui/react";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useMemo } from "react";
import { hostQuery } from "../api/queries";
import type { ServiceView } from "../api/types";
import { Chart, type ChartSeries } from "../components/Chart";
import { CheckList } from "../components/CheckList";
import { PageState } from "../components/PageState";
import { copy } from "../copy";
import {
  axisValuesFor,
  bytes,
  decimal,
  exactTime,
  percent,
  seenText,
} from "../format";
import { findHost, useHostContext } from "../hooks";
import { hostLevel, hostLevelText } from "../hostStatus";
import { HOST_RANGES, type HostRange } from "../routeSearch";

const m = copy.hostPage;
const CPU_SERIES: ChartSeries[] = [{ label: m.cpuSeries, color: "--accent" }];
const LOAD_SERIES: ChartSeries[] = [{ label: m.loadSeries, color: "--accent" }];
// The vCPU count is a flat second series, drawn dashed so it reads as a limit.
const LOAD_VCPU_SERIES: ChartSeries[] = [
  ...LOAD_SERIES,
  { label: m.vcpuSeries, color: "--warn", dash: [6, 4] },
];
const MEM_SERIES: ChartSeries[] = [{ label: m.memSeries, color: "--chart-2" }];
const DISK_SERIES: ChartSeries[] = [{ label: m.diskSeries, color: "--ok" }];

// Not `decimal` itself: uPlot passes the tick index as a second argument.
const loadFormat = (n: number) => decimal(n);

const X_VALUES = {
  "1h": axisValuesFor("1h"),
  "24h": axisValuesFor("24h"),
  "7d": axisValuesFor("7d"),
  "30d": axisValuesFor("30d"),
} satisfies Record<HostRange, (ticks: number[]) => string[]>;

const LEVEL_BADGE = {
  ok: "success",
  stale: "warning",
  down: "danger",
} as const;

function TopTable({
  title,
  rows,
  value,
  valueLabel,
}: {
  title: string;
  rows: ServiceView[];
  value: (s: ServiceView) => string;
  valueLabel: string;
}) {
  return (
    <div>
      <h3>{title}</h3>
      {rows.length === 0 ? (
        <p className="muted">{m.noContainers}</p>
      ) : (
        <Table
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
    </div>
  );
}

export function HostPage() {
  const { host } = useParams({ from: "/shell/hosts/$host" });
  const search = useSearch({ from: "/shell/hosts/$host" });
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
    const times = pts.map((p) => Date.parse(p.time) / 1000);
    return {
      cpu: [times, pts.map((p) => p.cpuPercent)] as [number[], number[]],
      // A flat second series draws the vCPU count as a reference line.
      load: (numCpu > 0
        ? [times, pts.map((p) => p.load1), pts.map(() => numCpu)]
        : [times, pts.map((p) => p.load1)]) as [number[], ...number[][]],
      mem: [times, pts.map((p) => p.memUsedPercent)] as [number[], number[]],
      disk: [times, pts.map((p) => p.diskMaxPercent)] as [number[], number[]],
    };
  }, [series, numCpu]);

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
  const xValues = X_VALUES[range];
  return (
    <section>
      <p>
        <Link to="/">{m.back}</Link>
      </p>
      <h1>
        <bdi className="mono">{host}</bdi>
      </h1>
      <PageState query={q} />
      {h && seen && level && q.data && (
        <>
          <p>
            <Badge variant={pending ? "neutral" : LEVEL_BADGE[level]}>
              {pending ? copy.status.unknownPending : hostLevelText(level)}
            </Badge>{" "}
            <span className="muted" title={exactTime(seen.lastSeen, now)}>
              {seenText(seen.lastSeen, now)}
            </span>
          </p>
          {!pending && level !== "ok" && seen.lastError && (
            <p className="muted">
              {m.lastError}: <bdi className="mono">{seen.lastError}</bdi>
            </p>
          )}
          {h.checks.length > 0 && (
            <>
              <h2>{copy.checks.title}</h2>
              <CheckList checks={h.checks} ctx={ctx} />
            </>
          )}
          <nav aria-label={m.range} className="chip-group">
            {HOST_RANGES.map((r) => (
              <Link
                key={r}
                to="/hosts/$host"
                params={{ host }}
                search={{ range: r }}
                // Default ranges are stripped from the URL, so a subset match would light every tab.
                activeOptions={{ exact: true }}
                className="chip-toggle"
              >
                {m.ranges[r]}
              </Link>
            ))}
          </nav>
          {q.data.series.length === 0 ? (
            <p className="muted">{m.noSeries}</p>
          ) : (
            <>
              <h2>{m.cpuChart}</h2>
              <Chart
                series={CPU_SERIES}
                data={data.cpu}
                format={percent}
                height={200}
                yMax={100}
                xValues={xValues}
                ariaLabel={m.cpuChart}
              />
              <h2>{m.loadChart}</h2>
              <Chart
                series={numCpu > 0 ? LOAD_VCPU_SERIES : LOAD_SERIES}
                data={data.load}
                format={loadFormat}
                height={200}
                xValues={xValues}
                ariaLabel={m.loadChart}
              />
              <h2>{m.memChart}</h2>
              <Chart
                series={MEM_SERIES}
                data={data.mem}
                format={percent}
                height={200}
                yMax={100}
                xValues={xValues}
                ariaLabel={m.memChart}
              />
              <h2>{m.diskChart}</h2>
              <Chart
                series={DISK_SERIES}
                data={data.disk}
                format={percent}
                height={200}
                yMax={100}
                xValues={xValues}
                ariaLabel={m.diskChart}
              />
            </>
          )}
          <div className="top-tables">
            <TopTable
              title={m.topCpu}
              rows={q.data.topCpu}
              value={(s) => percent(s.cpuPercent)}
              valueLabel={m.columns.cpu}
            />
            <TopTable
              title={m.topMem}
              rows={q.data.topMem}
              value={(s) => bytes(s.memBytes)}
              valueLabel={m.columns.memory}
            />
          </div>
        </>
      )}
    </section>
  );
}
