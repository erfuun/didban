import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { AppView } from "../api/types";
import { Alert } from "@sakaniui/react";
import { overviewQuery } from "../api/queries";
import { CheckDots } from "../components/CheckList";
import { ErrorList } from "../components/ErrorList";
import { HostCard } from "../components/HostCard";
import { PageState } from "../components/PageState";
import { StatusDot } from "../components/StatusDot";
import { copy } from "../copy";
import { type HostContext, findHost, useHostContext } from "../hooks";
import { hostLevel, hostLevelText } from "../hostStatus";
import {
  type DisplayStatus,
  checkShown,
  displayStatus,
  problemsFor,
  worstStatus,
} from "../status";

/** Services and checks together: an app is only as healthy as its worst part. */
function shownFor(app: AppView, ctx: HostContext): DisplayStatus[] {
  return [
    ...app.services.map((s) =>
      displayStatus(s, findHost(ctx, s.host), ctx.old),
    ),
    ...app.checks.map((c) => checkShown(c, findHost(ctx, c.host), ctx.old)),
  ];
}

function Problems({ apps, ctx }: { apps: AppView[]; ctx: HostContext }) {
  const problems = problemsFor(apps, ctx.hosts, ctx.old);
  if (
    problems.apps.length === 0 &&
    problems.hosts.length === 0 &&
    problems.checks.length === 0
  )
    return null;
  return (
    <section className="problems" aria-label={copy.problems.title}>
      <Alert color="danger" title={copy.problems.title} />
      <ul className="problems-list">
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
    </section>
  );
}

function AppRow({ app, ctx }: { app: AppView; ctx: HostContext }) {
  const shown = shownFor(app, ctx);
  const worst = worstStatus(shown);
  // The first entries of `shown` belong to the services, in the same order.
  const serviceShown = shown.slice(0, app.services.length);
  return (
    <li className="surface app-row">
      <span className={`sdot sdot-${worst}`} aria-hidden="true" />
      <Link
        to="/apps/$project"
        params={{ project: app.project }}
        className="app-name"
      >
        {app.label}
      </Link>
      <span
        className="dots"
        role="group"
        aria-label={copy.overview.servicesLabel}
      >
        {app.services.map((s, i) => (
          <StatusDot
            key={`${s.host}/${s.service}`}
            service={s}
            shown={serviceShown[i] ?? "unknown"}
            host={findHost(ctx, s.host)}
          />
        ))}
      </span>
      <CheckDots checks={app.checks} ctx={ctx} project={app.project} />
      <span className="muted app-revision">
        {copy.overview.revision}{" "}
        <bdi className="mono" title={app.revision}>
          {app.revision.slice(0, 8) || copy.overview.revisionUnknown}
        </bdi>
      </span>
    </li>
  );
}

export function Overview() {
  const q = useQuery(overviewQuery);
  const ctx = useHostContext();
  const data = q.data;
  return (
    <section>
      <h1>{copy.overview.title}</h1>
      <PageState query={q} />
      {data && (
        <>
          <Problems apps={data.apps} ctx={ctx} />
          <h2>{copy.overview.apps}</h2>
          {data.apps.length === 0 ? (
            <p className="muted">{copy.overview.noApps}</p>
          ) : (
            <ul className="plain-list">
              {data.apps.map((a) => (
                <AppRow key={a.project} app={a} ctx={ctx} />
              ))}
            </ul>
          )}
          <h2>{copy.overview.hosts}</h2>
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
          <h2>{copy.overview.errors}</h2>
          <ErrorList
            errors={data.topErrors}
            empty={copy.overview.noErrors}
            now={ctx.now}
          />
        </>
      )}
    </section>
  );
}
