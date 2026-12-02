import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { Table } from "@sakaniui/react";
import { appQuery } from "../api/queries";
import { CheckList } from "../components/CheckList";
import { ErrorList } from "../components/ErrorList";
import { PageState } from "../components/PageState";
import { StatusMark } from "../components/StatusDot";
import { copy } from "../copy";
import { bytes, count, duration, percent } from "../format";
import { findHost, useHostContext } from "../hooks";
import {
  checkShown,
  displayLabel,
  displayStatus,
  worstStatus,
} from "../status";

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
  const overall = rows
    ? worstStatus([
        ...rows.map((r) => r.shown),
        ...(app?.checks ?? []).map((k) =>
          checkShown(k, findHost(ctx, k.host), ctx.old),
        ),
      ])
    : "unknown";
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
            <Table
              rowKey={({ s }) => `${s.host}/${s.service}`}
              columns={[
                {
                  key: "s",
                  header: c.service,
                  render: ({ s }) => (
                    <Link
                      to="/apps/$project/$service"
                      params={{ project: s.project, service: s.service }}
                    >
                      <bdi className="mono">{s.service}</bdi>
                    </Link>
                  ),
                },
                {
                  key: "shown",
                  header: c.status,
                  render: ({ s, shown }) => (
                    <>
                      <StatusMark shown={shown} />{" "}
                      {displayLabel(s, shown, findHost(ctx, s.host))}
                    </>
                  ),
                },
                {
                  key: "s",
                  header: c.uptime,
                  render: ({ s, shown }) =>
                    shown === "unknown"
                      ? copy.format.none
                      : duration(s.uptimeSec),
                },
                {
                  key: "s",
                  header: c.restarts,
                  render: ({ s }) => count(s.restartCount),
                },
                {
                  key: "s",
                  header: c.cpu,
                  render: ({ s }) => percent(s.cpuPercent),
                },
                {
                  key: "s",
                  header: c.memory,
                  render: ({ s }) => bytes(s.memBytes),
                },
                {
                  key: "s",
                  header: c.revision,
                  render: ({ s }) => (
                    <bdi className="mono" title={s.revision}>
                      {s.revision.slice(0, 8) || copy.overview.revisionUnknown}
                    </bdi>
                  ),
                },
              ]}
              rows={rows}
            />
          )}
          <h2>{copy.checks.title}</h2>
          <CheckList checks={app.checks} ctx={ctx} />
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
