import { Badge, Button, Table } from "@sakaniui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useState } from "react";
import { actionsQuery, runQuery, startAction } from "../api/queries";
import { ApiError } from "../api/client";
import type { ActionView, HostActionsView, RunView } from "../api/types";
import {
  groupByProject,
  lastRunText,
  stateBadge,
  stateText,
  tookText,
} from "../actions";
import { ConfirmDialog } from "../components/ConfirmDialog";
import { PageHeader } from "../components/PageHeader";
import { PageState } from "../components/PageState";
import { Panel } from "../components/Panel";
import { overviewQuery } from "../api/queries";
import { copy, describeError } from "../copy";
import { dateTime } from "../format";
import { useHostContext } from "../hooks";

const a = copy.actions;

interface Pending {
  host: string;
  action: ActionView;
}

function ActionRow({
  action,
  now,
  onRun,
}: {
  action: ActionView;
  now: number;
  onRun: () => void;
}) {
  return (
    <li className="action-row">
      <div className="action-main">
        <div className="action-head">
          <span className="strong">{action.label}</span>
          <span className="muted mono">
            {action.project}/{action.service}
          </span>
        </div>
        {action.command && (
          <code className="action-command">{action.command}</code>
        )}
        <p className="muted">
          {action.last ? (
            <>
              <Badge variant={stateBadge(action.last.state)}>
                {stateText(action.last.state)}
              </Badge>{" "}
              <Link to="/actions/$id" params={{ id: String(action.last.id) }}>
                {lastRunText(action.last, now)
                  .replace(stateText(action.last.state), "")
                  .trim()}
              </Link>
            </>
          ) : (
            a.neverRun
          )}
        </p>
      </div>
      {action.running ? (
        <Link
          to="/actions/$id"
          params={{ id: String(action.runId) }}
          className="strong"
        >
          {a.running}
        </Link>
      ) : (
        <Button size="sm" variant="outline" onClick={onRun}>
          {a.run}
        </Button>
      )}
    </li>
  );
}

function HostPanels({
  host,
  appLabel,
  now,
  onRun,
}: {
  host: HostActionsView;
  appLabel: (project: string) => string;
  now: number;
  onRun: (p: Pending) => void;
}) {
  if (!host.reachable) {
    return (
      <Panel title={host.host}>
        <p className="muted">{a.hostDown(host.host)}</p>
      </Panel>
    );
  }
  return (
    <>
      {groupByProject(host).map((g) => (
        <Panel
          key={g.project}
          title={`${appLabel(g.project)} · ${host.host}`}
          flush
        >
          <ul className="action-list">
            {g.actions.map((x) => (
              <ActionRow
                key={x.id}
                action={x}
                now={now}
                onRun={() => onRun({ host: host.host, action: x })}
              />
            ))}
          </ul>
        </Panel>
      ))}
    </>
  );
}

function HistoryPanel({ runs }: { runs: RunView[] }) {
  const ctx = useHostContext();
  return (
    <Panel title={a.history} flush>
      {runs.length === 0 ? (
        <p className="muted pad">{a.noHistory}</p>
      ) : (
        <Table
          bordered={false}
          rowKey={(r: RunView) => String(r.id)}
          columns={[
            {
              key: "startedAt",
              header: a.columns.started,
              render: (r: RunView) => (
                <Link
                  to="/actions/$id"
                  params={{ id: String(r.id) }}
                  className="mono"
                >
                  {dateTime(r.startedAt)}
                </Link>
              ),
            },
            {
              key: "label",
              header: a.columns.action,
              render: (r: RunView) => r.label,
            },
            {
              key: "service",
              header: a.columns.target,
              render: (r: RunView) => (
                <span className="mono">{`${r.project}/${r.service}`}</span>
              ),
            },
            {
              key: "actor",
              header: a.columns.by,
              render: (r: RunView) => r.actor,
            },
            {
              key: "state",
              header: a.columns.result,
              render: (r: RunView) => (
                <Badge variant={stateBadge(r.state)}>
                  {stateText(r.state)}
                </Badge>
              ),
            },
            {
              key: "finishedAt",
              header: a.columns.took,
              render: (r: RunView) => tookText(r, ctx.now),
            },
          ]}
          rows={runs}
        />
      )}
    </Panel>
  );
}

export function ActionsPage() {
  const q = useQuery(actionsQuery);
  const overview = useQuery(overviewQuery);
  const ctx = useHostContext();
  const client = useQueryClient();
  const navigate = useNavigate();
  const [pending, setPending] = useState<Pending | undefined>();

  const start = useMutation({
    mutationFn: (p: Pending) => startAction(p.host, p.action.id),
    onSuccess: async (run) => {
      setPending(undefined);
      await client.invalidateQueries({ queryKey: ["actions"] });
      await navigate({ to: "/actions/$id", params: { id: String(run.id) } });
    },
  });
  const appLabel = (project: string) =>
    overview.data?.apps.find((x) => x.project === project)?.label ?? project;
  const close = () => {
    setPending(undefined);
    start.reset();
  };
  const hosts = q.data?.hosts ?? [];

  return (
    <>
      <PageHeader title={a.title} subtitle={a.hint} />
      <PageState query={q} />
      {q.data && hosts.length === 0 && <p className="muted">{a.none}</p>}
      {hosts.map((h) => (
        <HostPanels
          key={h.host}
          host={h}
          appLabel={appLabel}
          now={ctx.now}
          onRun={setPending}
        />
      ))}
      {q.data && hosts.length > 0 && <HistoryPanel runs={q.data.runs} />}
      <ConfirmDialog
        open={pending !== undefined}
        title={pending ? a.confirmTitle(pending.action.label) : ""}
        confirmLabel={start.isPending ? a.starting : a.confirmRun}
        cancelLabel={a.cancel}
        busy={start.isPending}
        error={start.isError ? describeError(start.error) : undefined}
        onConfirm={() => pending && start.mutate(pending)}
        onCancel={close}
      >
        {pending && (
          <>
            <p>{pending.action.confirm}</p>
            <p className="muted">
              {a.confirmHost(pending.host)} {a.confirmRecorded}
            </p>
          </>
        )}
      </ConfirmDialog>
    </>
  );
}

export function RunPage() {
  const { id } = useParams({ from: "/shell/actions/$id" });
  const num = Number(id);
  const q = useQuery({
    ...runQuery(num),
    enabled: Number.isInteger(num) && num > 0,
  });
  const ctx = useHostContext();
  const run = q.data;
  const missing = q.error instanceof ApiError && q.error.code === "not_found";
  return (
    <>
      <PageHeader
        crumbs={<Link to="/actions">{a.back}</Link>}
        title={run ? a.runTitle(run.label) : a.title}
        status={
          run && (
            <Badge variant={stateBadge(run.state)}>
              {stateText(run.state)}
            </Badge>
          )
        }
        subtitle={
          run
            ? `${a.startedBy(run.actor, dateTime(run.startedAt))} · ${run.project}/${run.service} on ${run.host}`
            : undefined
        }
        docTitle={a.title}
      />
      {missing ? (
        <p className="muted">{a.unknownRun}</p>
      ) : (
        <PageState query={q} />
      )}
      {run && (
        <Panel title={a.output}>
          <p className="muted">
            {[
              run.state === "running" ? "" : a.tookText(tookText(run, ctx.now)),
              run.state === "failed" && run.exitCode !== 0
                ? a.exitCode(run.exitCode)
                : "",
            ]
              .filter(Boolean)
              .join(" · ")}
          </p>
          {run.state === "lost" && <p className="form-error">{a.lostNote}</p>}
          {run.error && run.state !== "lost" && (
            <p className="form-error">{run.error}</p>
          )}
          {run.output ? (
            <pre className="run-output" tabIndex={0}>
              {run.output}
            </pre>
          ) : (
            <p className="muted">
              {run.state === "running" ? a.outputWaiting : a.noOutput}
            </p>
          )}
        </Panel>
      )}
    </>
  );
}
