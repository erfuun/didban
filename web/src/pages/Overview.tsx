import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { AppView } from "../api/types";
import { Badge, StatCard, Table } from "@sakaniui/react";
import {
  IconAlertTriangle,
  IconCircleCheck,
  IconActivity,
  IconApps,
  IconBoxMultiple,
  IconCpu,
} from "@sakaniui/react/icons";
import { overviewQuery } from "../api/queries";
import { Panel } from "../components/Panel";
import { PageHeader } from "../components/PageHeader";
import { CheckPills } from "../components/CheckList";
import { ErrorList } from "../components/ErrorList";
import { HostCard } from "../components/HostCard";
import { PageState } from "../components/PageState";
import { ServicePill } from "../components/StatusDot";
import { copy } from "../copy";
import { type HostContext, findHost, useHostContext } from "../hooks";
import { hostLevel, hostLevelText } from "../hostStatus";
import { percent } from "../format";
import {
  type DisplayStatus,
  checkShown,
  displayStatus,
  problemsFor,
  worstStatus,
} from "../status";

function serviceShown(app: AppView, ctx: HostContext): DisplayStatus[] {
  return app.services.map((s) =>
    displayStatus(s, findHost(ctx, s.host), ctx.old),
  );
}

/** Services and checks together: an app is only as healthy as its worst part. */
function shownFor(app: AppView, ctx: HostContext): DisplayStatus[] {
  return [
    ...serviceShown(app, ctx),
    ...app.checks.map((c) => checkShown(c, findHost(ctx, c.host), ctx.old)),
  ];
}

function StatusHero({
  apps,
  hosts,
  ctx,
}: {
  apps: AppView[];
  hosts: number;
  ctx: HostContext;
}) {
  const problems = problemsFor(apps, ctx.hosts, ctx.old);
  const n =
    problems.apps.length + problems.hosts.length + problems.checks.length;
  const h = copy.dashboard.hero;
  if (n === 0) {
    return (
      <section className="hero hero-ok" aria-label={h.okTitle}>
        <span className="hero-icon">
          <IconCircleCheck size={28} />
        </span>
        <div>
          <h2>{h.okTitle}</h2>
          <p className="muted">{h.okBody(apps.length, hosts)}</p>
        </div>
      </section>
    );
  }
  return (
    <section className="hero hero-bad" aria-label={copy.problems.title}>
      <span className="hero-icon">
        <IconAlertTriangle size={28} />
      </span>
      <div className="hero-main">
        <h2>{h.badTitle(n)}</h2>
        <ul className="hero-list">
          {problems.apps.map((a) => (
            <li key={a.project}>
              <Link to="/apps/$project" params={{ project: a.project }}>
                {copy.problems.appDown(a.label)}
              </Link>
            </li>
          ))}
          {problems.checks.map((c) => (
            <li key={`${c.host}/${c.id}`}>
              {c.project ? (
                <Link to="/apps/$project" params={{ project: c.project }}>
                  {copy.problems.checkFailing(c.label, c.summary)}
                </Link>
              ) : (
                <Link to="/hosts/$host" params={{ host: c.host }}>
                  {copy.problems.checkFailing(c.label, c.summary)}
                </Link>
              )}
            </li>
          ))}
          {problems.hosts.map(({ host, level }) => (
            <li key={host.name}>
              <Link to="/hosts/$host" params={{ host: host.name }}>
                {copy.problems.hostNotOk(host.name, hostLevelText(level))}
              </Link>
            </li>
          ))}
        </ul>
      </div>
    </section>
  );
}

const APP_BADGE = {
  ok: "success",
  warn: "warning",
  down: "danger",
  unknown: "neutral",
} as const;

/** The badge under a KPI: how many are not fine, or an all-clear. */
function delta(bad: number, text: (n: number) => string) {
  return bad > 0
    ? { delta: text(bad), trend: "down" as const }
    : { delta: copy.dashboard.kpi.allGood, trend: "up" as const };
}

export function Overview() {
  const q = useQuery(overviewQuery);
  const ctx = useHostContext();
  const data = q.data;

  const stats = (() => {
    if (!data) return undefined;
    const apps = data.apps.map((a) => worstStatus(shownFor(a, ctx)));
    const services = data.apps.flatMap((a) => serviceShown(a, ctx));
    const hostsOk = data.hosts.filter((h) => hostLevel(h, ctx.old) === "ok");
    const cpu =
      data.hosts.length === 0
        ? 0
        : data.hosts.reduce((t, h) => t + h.cpuPercent, 0) / data.hosts.length;
    const lens = data.hosts.map((h) => h.cpuSpark.length).filter((l) => l > 1);
    const len = lens.length === 0 ? 0 : Math.min(...lens);
    const spark = Array.from(
      { length: len },
      (_, i) =>
        data.hosts.reduce((t, h) => t + (h.cpuSpark[i] ?? 0), 0) /
        data.hosts.length,
    );
    return {
      spark,
      apps: { ok: apps.filter((s) => s === "ok").length, total: apps.length },
      services: {
        ok: services.filter((s) => s === "ok").length,
        total: services.length,
      },
      hosts: { ok: hostsOk.length, total: data.hosts.length },
      cpu,
    };
  })();
  const k = copy.dashboard.kpi;

  return (
    <>
      <PageHeader title={copy.overview.title} />
      <PageState query={q} />
      {data && stats && (
        <>
          <StatusHero apps={data.apps} hosts={data.hosts.length} ctx={ctx} />
          <div className="kpis">
            <StatCard
              variant="icon"
              icon={IconApps}
              title={k.apps}
              value={`${stats.apps.ok}/${stats.apps.total}`}
              {...delta(stats.apps.total - stats.apps.ok, k.appsDown)}
            />
            <StatCard
              variant="icon"
              icon={IconBoxMultiple}
              title={k.services}
              value={`${stats.services.ok}/${stats.services.total}`}
              {...delta(
                stats.services.total - stats.services.ok,
                k.servicesDown,
              )}
            />
            <StatCard
              variant="icon"
              icon={IconActivity}
              title={k.hosts}
              value={`${stats.hosts.ok}/${stats.hosts.total}`}
              {...delta(stats.hosts.total - stats.hosts.ok, k.hostsDown)}
            />
            <StatCard
              variant="icon"
              icon={IconCpu}
              title={k.cpu}
              value={percent(stats.cpu)}
              sparkline={stats.spark}
            />
          </div>
          <Panel title={copy.overview.apps} flush>
            {data.apps.length === 0 ? (
              <p className="muted pad">{copy.overview.noApps}</p>
            ) : (
              <Table
                bordered={false}
                rowKey={(a) => a.project}
                columns={[
                  {
                    key: "label",
                    header: copy.overview.columnApp,
                    render: (a) => (
                      <Link
                        to="/apps/$project"
                        params={{ project: a.project }}
                        className="strong"
                      >
                        {a.label}
                      </Link>
                    ),
                  },
                  {
                    key: "status",
                    header: copy.appPage.columns.status,
                    render: (a) => {
                      const worst = worstStatus(shownFor(a, ctx));
                      return (
                        <Badge variant={APP_BADGE[worst]}>
                          {copy.dashboard.appStatus[worst]}
                        </Badge>
                      );
                    },
                  },
                  {
                    key: "services",
                    header: copy.overview.servicesLabel,
                    render: (a) => {
                      const shown = serviceShown(a, ctx);
                      return (
                        <span
                          className="dots"
                          role="group"
                          aria-label={copy.overview.servicesLabel}
                        >
                          {a.services.map((s, i) => (
                            <ServicePill
                              key={`${s.host}/${s.service}`}
                              service={s}
                              shown={shown[i] ?? "unknown"}
                              host={findHost(ctx, s.host)}
                            />
                          ))}
                        </span>
                      );
                    },
                  },
                  {
                    key: "checks",
                    header: copy.checks.title,
                    render: (a) => (
                      <CheckPills
                        checks={a.checks}
                        ctx={ctx}
                        project={a.project}
                      />
                    ),
                  },
                  {
                    key: "revision",
                    header: copy.overview.revision,
                    render: (a) => (
                      <bdi className="mono muted" title={a.revision}>
                        {a.revision.slice(0, 8) ||
                          copy.overview.revisionUnknown}
                      </bdi>
                    ),
                  },
                ]}
                rows={data.apps}
              />
            )}
          </Panel>
          <Panel title={copy.overview.hosts}>
            {data.hosts.length === 0 ? (
              <p className="muted">{copy.overview.noHosts}</p>
            ) : (
              <div className="host-grid">
                {data.hosts.map((h) => (
                  <HostCard
                    key={h.name}
                    host={h}
                    level={hostLevel(h, ctx.old)}
                    now={ctx.now}
                  />
                ))}
              </div>
            )}
          </Panel>
          <Panel title={copy.overview.errors} flush>
            <ErrorList
              errors={data.topErrors}
              empty={copy.overview.noErrors}
              now={ctx.now}
            />
          </Panel>
        </>
      )}
    </>
  );
}
