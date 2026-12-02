import { Alert, Badge, Button, Table } from "@sakaniui/react";
import { IconCircleCheck } from "@sakaniui/react/icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { alertsQuery, muteAlert, unmuteAlert } from "../api/queries";
import type { FiringView, HistoryView, MuteDuration, RuleView } from "../api/types";
import { PageHeader } from "../components/PageHeader";
import { PageState } from "../components/PageState";
import { Panel } from "../components/Panel";
import { copy, describeError } from "../copy";
import { dateTime, relative } from "../format";
import { useHostContext } from "../hooks";
import { firingNote, historyState, ruleMuteText } from "../alerts";

const SEVERITY_BADGE = { critical: "danger", warning: "warning" } as const;

/** Mutations that change what the page shows reload it. */
function useAlertMutation<T>(fn: (v: T) => Promise<void>) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => client.invalidateQueries({ queryKey: ["alerts"] }),
  });
}

function MuteButtons({
  disabled,
  onMute,
  withResolved,
  title,
}: {
  disabled: boolean;
  onMute: (d: MuteDuration) => void;
  withResolved: boolean;
  title: string;
}) {
  const a = copy.alerts;
  return (
    <span className="mute-buttons" role="group" aria-label={a.muteLabel(title)}>
      <Button size="sm" variant="outline" disabled={disabled} onClick={() => onMute("1h")}>
        {a.mute1h}
      </Button>
      <Button size="sm" variant="outline" disabled={disabled} onClick={() => onMute("1d")}>
        {a.mute1d}
      </Button>
      {withResolved && (
        <Button size="sm" variant="outline" disabled={disabled} onClick={() => onMute("resolved")}>
          {a.muteResolved}
        </Button>
      )}
    </span>
  );
}

function FiringRow({
  f,
  ruleMuted,
  now,
}: {
  f: FiringView;
  ruleMuted: boolean;
  now: number;
}) {
  const a = copy.alerts;
  const mute = useAlertMutation((d: MuteDuration) => muteAlert("alert", f.key, d));
  const unmute = useAlertMutation(() => unmuteAlert("alert", f.key));
  const busy = mute.isPending || unmute.isPending;
  const error = mute.error ?? unmute.error;
  return (
    <li className={`alert-row is-${f.severity}${f.muted ? " is-muted" : ""}`}>
      <div className="alert-main">
        <div className="alert-head">
          <Badge variant={SEVERITY_BADGE[f.severity]}>{a.severity[f.severity]}</Badge>
          <Link to={f.link as "/"} className="strong">
            {f.title}
          </Link>
        </div>
        <p className="muted">
          {f.ruleLabel} · {a.since(relative(f.since, now) ?? copy.format.none)} ·{" "}
          {firingNote(f, now)}
        </p>
        {error && (
          <p role="alert" className="form-error">
            {describeError(error)}
          </p>
        )}
      </div>
      <div className="alert-actions">
        {ruleMuted ? (
          <span className="muted">{a.mutedNote}</span>
        ) : f.muted ? (
          <Button size="sm" variant="outline" disabled={busy} onClick={() => unmute.mutate()}>
            {a.unmute}
          </Button>
        ) : (
          <MuteButtons disabled={busy} withResolved title={f.title} onMute={(d) => mute.mutate(d)} />
        )}
      </div>
    </li>
  );
}

function RulesPanel({ rules }: { rules: RuleView[] }) {
  const a = copy.alerts;
  const mute = useAlertMutation((v: { id: string; d: MuteDuration }) => muteAlert("rule", v.id, v.d));
  const unmute = useAlertMutation((id: string) => unmuteAlert("rule", id));
  const busy = mute.isPending || unmute.isPending;
  const error = mute.error ?? unmute.error;
  return (
    <Panel title={a.rules} hint={a.rulesHint} flush>
      {error && (
        <p role="alert" className="form-error pad">
          {describeError(error)}
        </p>
      )}
      <Table
        bordered={false}
        rowKey={(r: RuleView) => r.id}
        columns={[
          { key: "label", header: a.columns.rule, render: (r: RuleView) => r.label },
          {
            key: "muted",
            header: a.columns.status,
            render: (r: RuleView) => (
              <Badge variant={r.muted ? "warning" : "success"}>{ruleMuteText(r)}</Badge>
            ),
          },
          {
            key: "id",
            header: "",
            render: (r: RuleView) =>
              r.muted ? (
                <Button size="sm" variant="outline" disabled={busy} onClick={() => unmute.mutate(r.id)}>
                  {a.unmute}
                </Button>
              ) : (
                <MuteButtons
                  disabled={busy}
                  withResolved={false}
                  title={r.label}
                  onMute={(d) => mute.mutate({ id: r.id, d })}
                />
              ),
          },
        ]}
        rows={rules}
      />
    </Panel>
  );
}

function HistoryPanel({ history }: { history: HistoryView[] }) {
  const a = copy.alerts;
  return (
    <Panel title={a.history} flush>
      {history.length === 0 ? (
        <p className="muted pad">{a.noHistory}</p>
      ) : (
        <Table
          bordered={false}
          rowKey={(h: HistoryView) => String(h.id)}
          columns={[
            {
              key: "firedAt",
              header: a.columns.fired,
              render: (h: HistoryView) => <span className="mono">{dateTime(h.firedAt)}</span>,
            },
            {
              key: "title",
              header: a.columns.alert,
              render: (h: HistoryView) => (
                <Link to={h.link as "/"}>{h.title}</Link>
              ),
            },
            { key: "ruleLabel", header: a.columns.rule, render: (h: HistoryView) => h.ruleLabel },
            {
              key: "resolvedAt",
              header: a.columns.outcome,
              render: (h: HistoryView) => historyState(h),
            },
          ]}
          rows={history}
        />
      )}
    </Panel>
  );
}

export function AlertsPage() {
  const q = useQuery(alertsQuery);
  const ctx = useHostContext();
  const data = q.data;
  const a = copy.alerts;
  const mutedRules = new Set((data?.rules ?? []).filter((r) => r.muted).map((r) => r.id));
  return (
    <>
      <PageHeader title={a.title} />
      <PageState query={q} />
      {data && (
        <>
          {data.delivery !== "on" && (
            <div className="delivery-note">
              <Alert
                color="warning"
                description={data.delivery === "unset" ? a.deliveryUnset : a.deliveryOff}
              />
              <Link to="/settings">{a.openSettings}</Link>
            </div>
          )}
          <Panel title={a.firingNow} flush>
            {data.firing.length === 0 ? (
              <p className="empty-line pad">
                <IconCircleCheck size={18} /> {a.nothingFiring}
              </p>
            ) : (
              <ul className="alert-list">
                {data.firing.map((f) => (
                  <FiringRow key={f.key} f={f} ruleMuted={mutedRules.has(f.rule)} now={ctx.now} />
                ))}
              </ul>
            )}
          </Panel>
          <HistoryPanel history={data.history} />
          <RulesPanel rules={data.rules} />
        </>
      )}
    </>
  );
}
