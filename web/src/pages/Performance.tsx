import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Badge, SegmentedControl, Table } from "@sakaniui/react";
import { useMemo } from "react";
import { performanceQuery } from "../api/queries";
import type { CheckPerf, HostPerf, Summary } from "../api/types";
import { LineMetric } from "../components/MetricChart";
import { PageHeader } from "../components/PageHeader";
import { PageState } from "../components/PageState";
import { Panel } from "../components/Panel";
import { copy } from "../copy";
import { availability, decimal, millis, percent } from "../format";
import { DEFAULT_PERF_RANGE, HOST_RANGES, type HostRange } from "../routeSearch";

const p = copy.performance;

/** A latency figure, or a dash when the check measured none in this range. */
function latencyCell(c: CheckPerf, pick: (s: Summary) => number): string {
  return c.latency.n === 0 ? copy.format.none : millis(pick(c.latency));
}

/** `p50 / p95 / p99` of a percent figure, e.g. `12% / 40% / 71%`. */
function percentTriple(s: Summary): string {
  return s.n === 0
    ? copy.format.none
    : [s.p50, s.p95, s.p99].map(percent).join(" / ");
}

function CheckName({ c }: { c: CheckPerf }) {
  const label = <span>{c.label}</span>;
  return (
    <>
      {c.project && c.service ? (
        <Link
          to="/apps/$project/$service"
          params={{ project: c.project, service: c.service }}
        >
          {label}
        </Link>
      ) : (
        label
      )}
      <div className="muted">
        <bdi className="mono">{c.host}</bdi>
      </div>
    </>
  );
}

/** One check as the table shows it; the keys name the columns. */
interface CheckRow {
  check: CheckPerf;
  p50: string;
  p95: string;
  p99: string;
  max: string;
  availability: string;
  runs: string;
}

function checkRows(checks: CheckPerf[]): CheckRow[] {
  return checks.map((c) => ({
    check: c,
    p50: latencyCell(c, (s) => s.p50),
    p95: latencyCell(c, (s) => s.p95),
    p99: latencyCell(c, (s) => s.p99),
    max: latencyCell(c, (s) => s.max),
    availability: availability(c.availability),
    runs: p.runsText(c.runs, c.failures),
  }));
}

function ChecksTable({ checks }: { checks: CheckPerf[] }) {
  const col = p.columns;
  const rows = useMemo(() => checkRows(checks), [checks]);
  return (
    <Table
      bordered={false}
      rowKey={(r) => `${r.check.host}/${r.check.id}`}
      columns={[
        { key: "check", header: col.check, render: (r) => <CheckName c={r.check} /> },
        { key: "p50", header: col.p50 },
        { key: "p95", header: col.p95 },
        { key: "p99", header: col.p99 },
        { key: "max", header: col.max },
        {
          key: "availability",
          header: col.availability,
          render: (r) => (
            <Badge variant={r.check.failures === 0 ? "success" : "warning"}>
              {r.availability}
            </Badge>
          ),
        },
        { key: "runs", header: col.runs },
      ]}
      rows={rows}
    />
  );
}

function LatencyChart({ c, range }: { c: CheckPerf; range: HostRange }) {
  const series = useMemo(
    () => ({
      [p.seriesNames.p50]: c.series.map((s) => s.p50),
      [p.seriesNames.p95]: c.series.map((s) => s.p95),
      [p.seriesNames.p99]: c.series.map((s) => s.p99),
    }),
    [c.series],
  );
  const times = useMemo(
    () => c.series.map((s) => Date.parse(s.time) / 1000),
    [c.series],
  );
  return (
    <Panel title={p.chartTitle(c.label)} hint={c.host}>
      <LineMetric
        times={times}
        series={series}
        range={range}
        ariaLabel={p.chartTitle(c.label)}
      />
    </Panel>
  );
}

/** One host as the table shows it; the keys name the columns. */
interface HostRow {
  host: HostPerf;
  cpu: string;
  memory: string;
  load: string;
  samples: string;
}

function hostRows(hosts: HostPerf[]): HostRow[] {
  return hosts.map((h) => ({
    host: h,
    cpu: percentTriple(h.cpu),
    memory: percentTriple(h.mem),
    load:
      h.load1.n === 0
        ? copy.format.none
        : decimal(h.load1.p95) + (h.numCpu > 0 ? ` / ${h.numCpu}` : ""),
    samples: String(h.cpu.n),
  }));
}

function HostsTable({ hosts }: { hosts: HostPerf[] }) {
  const col = p.columns;
  const rows = useMemo(() => hostRows(hosts), [hosts]);
  return (
    <Table
      bordered={false}
      rowKey={(r) => r.host.host}
      columns={[
        {
          key: "host",
          header: col.host,
          render: (r) => (
            <>
              <Link to="/hosts/$host" params={{ host: r.host.host }}>
                <bdi className="mono">{r.host.host}</bdi>
              </Link>
              {!r.host.reachable && <div className="muted">{p.unreachable}</div>}
            </>
          ),
        },
        { key: "cpu", header: col.cpu },
        { key: "memory", header: col.memory },
        { key: "load", header: col.load },
        { key: "samples", header: col.samples },
      ]}
      rows={rows}
    />
  );
}

export function PerformancePage() {
  const search = useSearch({ from: "/shell/performance" });
  const navigate = useNavigate();
  const range: HostRange = search.range ?? DEFAULT_PERF_RANGE;
  const q = useQuery(performanceQuery(range));
  const data = q.data;
  const charted = (data?.checks ?? []).filter((c) => c.series.length > 0);
  const averaged = (data?.hosts ?? []).some((h) => h.basis === "avg5m");

  return (
    <>
      <PageHeader
        title={p.title}
        actions={
          <SegmentedControl
            aria-label={p.range}
            value={range}
            options={HOST_RANGES.map((r) => ({ value: r, label: p.ranges[r] }))}
            onChange={(r) =>
              void navigate({
                to: "/performance",
                search: { range: r as HostRange },
              })
            }
          />
        }
      />
      <PageState query={q} />
      {data && (
        <>
          <Panel title={p.checksTitle} hint={p.checksHint} flush>
            {data.checks.length === 0 ? (
              <p className="muted pad">{p.noChecks}</p>
            ) : (
              <ChecksTable checks={data.checks} />
            )}
          </Panel>
          {charted.length > 0 && (
            <div className="chart-grid">
              {charted.map((c) => (
                <LatencyChart key={`${c.host}/${c.id}`} c={c} range={range} />
              ))}
            </div>
          )}
          <Panel title={p.hostsTitle} hint={p.hostsHint} flush>
            {data.hosts.length === 0 ? (
              <p className="muted pad">{p.noHosts}</p>
            ) : (
              <HostsTable hosts={data.hosts} />
            )}
          </Panel>
          {averaged && <p className="muted">{p.averaged}</p>}
        </>
      )}
    </>
  );
}
