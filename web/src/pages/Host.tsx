import { useQuery } from "@tanstack/react-query";
import { Link, useParams, useSearch } from "@tanstack/react-router";
import { useMemo } from "react";
import { hostQuery } from "../api/queries";
import type { ServiceView } from "../api/types";
import { Chart, type ChartSeries } from "../components/Chart";
import { exactTime, seenText } from "../components/HostCard";
import { PageState } from "../components/PageState";
import { copy } from "../copy";
import { axisClock, axisDay, bytes, decimal, percent } from "../format";
import { useNow } from "../hooks";
import { dataIsOld, hostLevel, hostLevelText } from "../hostStatus";
import { HOST_RANGES, type HostRange } from "../routeSearch";

const m = copy.hostPage;
const CPU_SERIES: ChartSeries[] = [{ label: m.cpuSeries, color: "--accent" }];
const LOAD_SERIES: ChartSeries[] = [
  { label: m.loadSeries, color: "--accent" },
  { label: m.vcpuSeries, color: "--warn" },
];
const MEM_SERIES: ChartSeries[] = [{ label: m.memSeries, color: "--chart-2" }];
const DISK_SERIES: ChartSeries[] = [{ label: m.diskSeries, color: "--ok" }];

// Not `decimal` itself: uPlot passes the tick index as a second argument.
const loadFormat = (n: number) => decimal(n);

const X_FORMAT: Record<HostRange, (epochSec: number) => string> = {
  "1h": axisClock,
  "24h": axisClock,
  "7d": axisDay,
  "30d": axisDay,
};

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
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">{m.columns.service}</th>
                <th scope="col">{valueLabel}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((s) => (
                <tr key={s.container}>
                  <td>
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
                  </td>
                  <td>{value(s)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

export function HostPage() {
  const { host } = useParams({ from: "/shell/hosts/$host" });
  const search = useSearch({ from: "/shell/hosts/$host" });
  const range: HostRange = search.range ?? "1h";
  const q = useQuery(hostQuery(host, range));
  const now = useNow(5000);

  const series = q.data?.series;
  const numCpu = q.data?.host.numCpu ?? 0;
  const data = useMemo(() => {
    const pts = series ?? [];
    const times = pts.map((p) => Date.parse(p.time) / 1000);
    return {
      cpu: [times, pts.map((p) => p.cpuPercent)] as [number[], number[]],
      // A flat second series draws the vCPU count as a reference line.
      load: [times, pts.map((p) => p.load1), pts.map(() => numCpu)] as [
        number[],
        number[],
        number[],
      ],
      mem: [times, pts.map((p) => p.memUsedPercent)] as [number[], number[]],
      disk: [times, pts.map((p) => p.diskMaxPercent)] as [number[], number[]],
    };
  }, [series, numCpu]);

  const h = q.data?.host;
  // This page polls its own data, so its age decides whether "reporting" can be trusted.
  const level = h ? hostLevel(h, dataIsOld(q.dataUpdatedAt, now)) : undefined;
  const xFormat = X_FORMAT[range];
  return (
    <section>
      <p>
        <Link to="/">{m.back}</Link>
      </p>
      <h1>
        <bdi className="mono">{host}</bdi>
      </h1>
      <PageState query={q} />
      {h && level && q.data && (
        <>
          <p>
            <span className={`chip chip-${level}`}>
              <span className="dot" aria-hidden="true" />
              {hostLevelText(level)}
            </span>{" "}
            <span className="muted" title={exactTime(h.lastSeen, now)}>
              {seenText(h.lastSeen, now)}
            </span>
          </p>
          {level !== "ok" && h.lastError && (
            <p className="muted">
              {m.lastError}: <bdi className="mono">{h.lastError}</bdi>
            </p>
          )}
          <nav aria-label={m.range} className="chip-group">
            {HOST_RANGES.map((r) => (
              <Link
                key={r}
                to="/hosts/$host"
                params={{ host }}
                search={{ range: r }}
                className="chip-toggle"
                aria-current={r === range ? "page" : undefined}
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
                xFormat={xFormat}
                ariaLabel={m.cpuChart}
              />
              <h2>{m.loadChart}</h2>
              <Chart
                series={LOAD_SERIES}
                data={data.load}
                format={loadFormat}
                height={200}
                xFormat={xFormat}
                ariaLabel={m.loadChart}
              />
              <h2>{m.memChart}</h2>
              <Chart
                series={MEM_SERIES}
                data={data.mem}
                format={percent}
                height={200}
                yMax={100}
                xFormat={xFormat}
                ariaLabel={m.memChart}
              />
              <h2>{m.diskChart}</h2>
              <Chart
                series={DISK_SERIES}
                data={data.disk}
                format={percent}
                height={200}
                yMax={100}
                xFormat={xFormat}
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
