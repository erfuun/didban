import { useQuery } from "@tanstack/react-query";
import { Alert, Badge, StatCard } from "@sakaniui/react";
import {
  IconClockHour4,
  IconCpu,
  IconDatabase,
  IconRefresh,
} from "@sakaniui/react/icons";
import { Link, useParams } from "@tanstack/react-router";
import { useMemo } from "react";
import { serviceQuery } from "../api/queries";
import { AreaMetric } from "../components/MetricChart";
import { CheckList } from "../components/CheckList";
import { Panel } from "../components/Panel";
import { PageHeader } from "../components/PageHeader";
import { ErrorList } from "../components/ErrorList";
import { LogView } from "../components/LogView";
import { PageState } from "../components/PageState";
import { copy } from "../copy";
import { bytes, count, duration, percent } from "../format";
import { findHost, useHostContext } from "../hooks";
import { type LogsSearch, isLabel } from "../logsSearch";
import { displayLabel, displayStatus } from "../status";

export function ServicePage() {
  const { project, service } = useParams({
    from: "/shell/apps/$project/$service",
  });
  const q = useQuery(serviceQuery(project, service));
  const ctx = useHostContext();
  const series = q.data?.series;
  const data = useMemo(() => {
    const pts = series ?? [];
    return {
      times: pts.map((p) => Date.parse(p.time) / 1000),
      cpu: pts.map((p) => p.cpuPercent),
      mem: pts.map((p) => p.memBytes / (1024 * 1024)),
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
  const label = s ? displayLabel(s, shown, findHost(ctx, s.host)) : "";
  return (
    <>
      <PageHeader
        crumbs={
          <Link to="/apps/$project" params={{ project }}>
            <bdi className="mono">{project}</bdi>
          </Link>
        }
        title={<bdi className="mono">{service}</bdi>}
        docTitle={service}
        status={
          s && (
            <Badge
              variant={
                shown === "ok"
                  ? "success"
                  : shown === "warn"
                    ? "warning"
                    : shown === "down"
                      ? "danger"
                      : "neutral"
              }
            >
              {label}
            </Badge>
          )
        }
        subtitle={
          s && (
            <>
              {m.host} <bdi className="mono">{s.host}</bdi>
              {" · "}
              {m.revision}{" "}
              <bdi className="mono" title={s.revision}>
                {s.revision.slice(0, 8) || copy.overview.revisionUnknown}
              </bdi>
            </>
          )
        }
      />
      <PageState query={q} />
      {s && q.data && (
        <>
          <div className="kpis">
            <StatCard
              variant="icon"
              icon={IconClockHour4}
              title={m.uptime}
              value={
                shown === "unknown" ? copy.format.none : duration(s.uptimeSec)
              }
            />
            <StatCard
              variant="icon"
              icon={IconRefresh}
              title={m.restarts}
              value={count(s.restartCount)}
            />
            <StatCard
              variant="icon"
              icon={IconCpu}
              title={m.cpuChart}
              value={percent(s.cpuPercent)}
            />
            <StatCard
              variant="icon"
              icon={IconDatabase}
              title={m.memChart}
              value={bytes(s.memBytes)}
            />
          </div>
          {q.data.checks.length > 0 && (
            <CheckList checks={q.data.checks} ctx={ctx} />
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
                  range="1h"
                  name={m.cpuSeries}
                  ariaLabel={m.cpuChart}
                />
              </Panel>
              <Panel title={m.memChart} hint={copy.dashboard.units.megabytes}>
                <AreaMetric
                  times={data.times}
                  values={data.mem}
                  range="1h"
                  name={m.memSeries}
                  ariaLabel={m.memChart}
                />
              </Panel>
            </div>
          )}
          <Panel title={m.errors} flush>
            <ErrorList
              errors={q.data.errors}
              empty={m.noErrors}
              now={ctx.now}
            />
          </Panel>
          {logSearch ? (
            <Panel title={copy.logs.liveTitle}>
              <LogView search={logSearch} compact />
            </Panel>
          ) : (
            <Alert color="danger" description={copy.logs.invalidService} />
          )}
        </>
      )}
    </>
  );
}
