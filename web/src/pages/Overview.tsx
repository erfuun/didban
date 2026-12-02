import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import type { AppView } from "../api/types";
import { overviewQuery } from "../api/queries";
import { ErrorList } from "../components/ErrorList";
import { HostCard } from "../components/HostCard";
import { PageState } from "../components/PageState";
import { StatusDot } from "../components/StatusDot";
import { copy } from "../copy";
import { type HostContext, findHost, useHostContext } from "../hooks";
import { hostLevel } from "../hostStatus";
import { type DisplayStatus, displayStatus, worstStatus } from "../status";

const hostText = {
  ok: copy.hosts.ok,
  stale: copy.hosts.stale,
  down: copy.hosts.down,
};

function shownFor(app: AppView, ctx: HostContext): DisplayStatus[] {
  return app.services.map((s) =>
    displayStatus(s, findHost(ctx, s.host), ctx.old),
  );
}

function Problems({ apps, ctx }: { apps: AppView[]; ctx: HostContext }) {
  const downApps = apps.filter((a) => worstStatus(shownFor(a, ctx)) === "down");
  const badHosts = (ctx.hosts ?? [])
    .map((h) => ({ h, level: hostLevel(h, ctx.old) }))
    .filter((x) => x.level !== "ok");
  if (downApps.length === 0 && badHosts.length === 0) return null;
  return (
    <section className="problems" aria-labelledby="problems-title">
      <h2 id="problems-title">{copy.problems.title}</h2>
      <ul>
        {downApps.map((a) => (
          <li key={a.project}>
            <Link to="/apps/$project" params={{ project: a.project }}>
              {copy.problems.appDown(a.label)}
            </Link>
          </li>
        ))}
        {badHosts.map(({ h, level }) => (
          <li key={h.name}>
            <Link to="/hosts/$host" params={{ host: h.name }}>
              {copy.problems.hostNotOk(h.name, hostText[level])}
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
  return (
    <li className="card app-row">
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
            shown={shown[i] ?? "unknown"}
          />
        ))}
      </span>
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
