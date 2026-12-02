import { useQuery } from "@tanstack/react-query";
import { Alert } from "@sakaniui/react";
import { Link, useParams } from "@tanstack/react-router";
import { useMemo } from "react";
import { serviceQuery } from "../api/queries";
import { Chart, type ChartSeries } from "../components/Chart";
import { CheckList } from "../components/CheckList";
import { ErrorList } from "../components/ErrorList";
import { LogView } from "../components/LogView";
import { PageState } from "../components/PageState";
import { StatusMark } from "../components/StatusDot";
import { copy } from "../copy";
import { bytes, count, duration, percent } from "../format";
import { findHost, useHostContext } from "../hooks";
import { type LogsSearch, isLabel } from "../logsSearch";
import { displayLabel, displayStatus } from "../status";

const CPU_SERIES: ChartSeries[] = [
  { label: copy.servicePage.cpuSeries, color: "--accent" },
];
const MEM_SERIES: ChartSeries[] = [
  { label: copy.servicePage.memSeries, color: "--chart-2" },
];

export function ServicePage() {
  const { project, service } = useParams({
    from: "/shell/apps/$project/$service",
  });
  const q = useQuery(serviceQuery(project, service));
  const ctx = useHostContext();
  const series = q.data?.series;
  // A new array identity is what tells the chart to call setData.
  const { cpu, mem } = useMemo(() => {
    const times = (series ?? []).map((p) => Date.parse(p.time) / 1000);
    return {
      cpu: [times, (series ?? []).map((p) => p.cpuPercent)] as [
        number[],
        number[],
      ],
      mem: [times, (series ?? []).map((p) => p.memBytes)] as [
        number[],
        number[],
      ],
    };
  }, [series]);

  const s = q.data?.service;
  const host = s?.host;
  const logSearch = useMemo<LogsSearch | undefined>(
    () =>
      host && isLabel(project) && isLabel(service)
        ? {
            host,
            project,
            services: [service],
            levels: [],
            regex: false,
            range: "live",
          }
        : undefined,
    [host, project, service],
  );
  const shown = s
    ? displayStatus(s, findHost(ctx, s.host), ctx.old)
    : "unknown";
  const m = copy.servicePage;
  return (
    <section>
      <p>
        <Link to="/apps/$project" params={{ project }}>
          <bdi className="mono">{project}</bdi>
        </Link>
      </p>
      <h1>
        {s && <StatusMark shown={shown} />}{" "}
        <bdi className="mono">{service}</bdi>
      </h1>
      <PageState query={q} />
      {s && q.data && (
        <>
          <dl className="metrics">
            <div>
              <dt>{m.status}</dt>
              <dd>{displayLabel(s, shown, findHost(ctx, s.host))}</dd>
            </div>
            <div>
              <dt>{m.uptime}</dt>
              <dd>
                {shown === "unknown" ? copy.format.none : duration(s.uptimeSec)}
              </dd>
            </div>
            <div>
              <dt>{m.restarts}</dt>
              <dd>{count(s.restartCount)}</dd>
            </div>
            <div>
              <dt>{m.host}</dt>
              <dd>
                <bdi className="mono">{s.host}</bdi>
              </dd>
            </div>
            <div>
              <dt>{m.revision}</dt>
              <dd>
                <bdi className="mono" title={s.revision}>
                  {s.revision.slice(0, 8) || copy.overview.revisionUnknown}
                </bdi>
              </dd>
            </div>
          </dl>
          {q.data.checks.length > 0 && (
            <>
              <h2>{copy.checks.title}</h2>
              <CheckList checks={q.data.checks} ctx={ctx} />
            </>
          )}
          {q.data.series.length === 0 ? (
            <p className="muted">{m.noSeries}</p>
          ) : (
            <>
              <h2>{m.cpuChart}</h2>
              <Chart
                series={CPU_SERIES}
                data={cpu}
                format={percent}
                height={200}
                yMax={100}
                ariaLabel={m.cpuChart}
              />
              <h2>{m.memChart}</h2>
              <Chart
                series={MEM_SERIES}
                data={mem}
                format={bytes}
                height={200}
                ariaLabel={m.memChart}
              />
            </>
          )}
          <h2>{m.errors}</h2>
          <ErrorList errors={q.data.errors} empty={m.noErrors} now={ctx.now} />
          {logSearch && (
            <>
              <h2>{copy.logs.liveTitle}</h2>
              <LogView search={logSearch} compact />
            </>
          )}
          {!logSearch && (
            <Alert color="danger" description={copy.logs.invalidService} />
          )}
        </>
      )}
    </section>
  );
}
