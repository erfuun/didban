import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { appQuery } from "../api/queries";
import { ErrorList } from "../components/ErrorList";
import { PageState } from "../components/PageState";
import { StatusMark } from "../components/StatusDot";
import { copy } from "../copy";
import { bytes, count, duration, percent } from "../format";
import { findHost, useHostContext } from "../hooks";
import { displayLabel, displayStatus, worstStatus } from "../status";

export function AppPage() {
  const { project } = useParams({ from: "/shell/apps/$project" });
  const q = useQuery(appQuery(project));
  const ctx = useHostContext();
  const app = q.data?.app;
  const c = copy.appPage.columns;
  const rows = app?.services.map((s) => {
    const shown = displayStatus(s, findHost(ctx, s.host), ctx.old);
    return { s, shown };
  });
  const overall = rows ? worstStatus(rows.map((r) => r.shown)) : "unknown";
  return (
    <section>
      <p>
        <Link to="/">{copy.appPage.back}</Link>
      </p>
      <h1>
        {app && <StatusMark shown={overall} />} {app?.label ?? project}
      </h1>
      <PageState query={q} />
      {app && rows && q.data && (
        <>
          <h2>{copy.appPage.services}</h2>
          {rows.length === 0 ? (
            <p className="muted">{copy.appPage.noServices}</p>
          ) : (
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">{c.service}</th>
                    <th scope="col">{c.status}</th>
                    <th scope="col">{c.uptime}</th>
                    <th scope="col">{c.restarts}</th>
                    <th scope="col">{c.cpu}</th>
                    <th scope="col">{c.memory}</th>
                    <th scope="col">{c.revision}</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map(({ s, shown }) => (
                    <tr key={`${s.host}/${s.service}`}>
                      <th scope="row">
                        <Link
                          to="/apps/$project/$service"
                          params={{ project: s.project, service: s.service }}
                        >
                          <bdi className="mono">{s.service}</bdi>
                        </Link>
                      </th>
                      <td>
                        <StatusMark shown={shown} />{" "}
                        {displayLabel(s, shown, findHost(ctx, s.host))}
                      </td>
                      <td>
                        {shown === "unknown"
                          ? copy.format.none
                          : duration(s.uptimeSec)}
                      </td>
                      <td>{count(s.restartCount)}</td>
                      <td>{percent(s.cpuPercent)}</td>
                      <td>{bytes(s.memBytes)}</td>
                      <td>
                        <bdi className="mono" title={s.revision}>
                          {s.revision.slice(0, 8) ||
                            copy.overview.revisionUnknown}
                        </bdi>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <h2>{copy.appPage.errors}</h2>
          <ErrorList
            errors={q.data.errors}
            empty={copy.appPage.noErrors}
            now={ctx.now}
          />
        </>
      )}
    </section>
  );
}
