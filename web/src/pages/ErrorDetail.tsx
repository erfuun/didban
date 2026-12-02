import { Alert, Badge, Button, StatCard } from "@sakaniui/react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { errorDetailQuery, setErrorStatus } from "../api/queries";
import type { ErrorStatus } from "../api/types";
import { CrumbLink, PageHeader } from "../components/PageHeader";
import { Panel } from "../components/Panel";
import { PageState } from "../components/PageState";
import { Traceback } from "../components/Traceback";
import { copy, describeError } from "../copy";
import { count, dateTime, relative } from "../format";
import { useNow } from "../hooks";
import { logsAround } from "../logsSearch";
import { ERROR_STATUSES } from "../routeSearch";

const STATUS_BADGE = {
  new: "danger",
  seen: "warning",
  resolved: "success",
  ignored: "neutral",
} as const;

function StatusButtons({ id, current }: { id: string; current: ErrorStatus }) {
  const client = useQueryClient();
  const m = useMutation({
    mutationFn: (status: ErrorStatus) => setErrorStatus(id, status),
    onSuccess: () =>
      // The overview carries topErrors, and app and service pages carry their own lists.
      Promise.all(
        ["error", "errors", "overview", "app", "service"].map((key) =>
          client.invalidateQueries({ queryKey: [key] }),
        ),
      ),
  });
  return (
    <div>
      <div
        role="group"
        aria-label={copy.errorDetail.setStatus}
        className="chip-group"
      >
        {ERROR_STATUSES.filter((st) => st !== current).map((st) => (
          <Button
            variant="outline"
            key={st}
            disabled={m.isPending}
            onClick={() => m.mutate(st)}
          >
            {copy.errorDetail.actions[st]}
          </Button>
        ))}
      </div>
      {m.isPending && (
        <p role="status" className="muted">
          {copy.errorDetail.saving}
        </p>
      )}
      {m.isError && (
        <Alert color="danger" description={describeError(m.error)} />
      )}
    </div>
  );
}

export function ErrorDetailPage() {
  const { id } = useParams({ from: "/shell/errors/$id" });
  const q = useQuery(errorDetailQuery(id));
  const now = useNow(30_000);
  const m = copy.errorDetail;
  const d = q.data;
  const sample = d?.sample ?? null;
  const around = sample ? logsAround(sample) : undefined;
  const lastSeen = d ? relative(d.error.lastSeen, now) : undefined;
  return (
    <>
      <PageHeader
        crumbs={<CrumbLink to="/errors">{m.back}</CrumbLink>}
        title={d?.error.title ?? ""}
        status={
          d && (
            <Badge variant={STATUS_BADGE[d.error.status]}>
              {copy.errorList.statuses[d.error.status]}
            </Badge>
          )
        }
        subtitle={
          d && (
            <>
              <bdi className="mono">{d.error.project}</bdi>
              {d.error.services.length > 0 && (
                <>
                  {copy.format.pathSeparator}
                  <bdi className="mono">{d.error.services.join(", ")}</bdi>
                </>
              )}
            </>
          )
        }
        actions={
          d && <StatusButtons key={id} id={id} current={d.error.status} />
        }
      />
      <PageState query={q} />
      {d && (
        <>
          <div className="kpis">
            <StatCard
              variant="minimal"
              title={m.occurrences}
              value={count(d.error.count)}
            />
            <StatCard
              variant="minimal"
              title={m.firstSeen}
              value={dateTime(d.error.firstSeen)}
            />
            <StatCard
              variant="minimal"
              title={m.lastSeen}
              value={dateTime(d.error.lastSeen)}
              description={lastSeen}
            />
          </div>
          <Panel title={m.sample}>
            {sample ? (
              <>
                <Traceback
                  key={`${id}|${sample.container}|${sample.time}`}
                  text={sample.text}
                />
                <dl className="metrics sample-meta">
                  <div>
                    <dt>{m.sampleTime}</dt>
                    <dd>{dateTime(sample.time)}</dd>
                  </div>
                  <div>
                    <dt>{m.container}</dt>
                    <dd>
                      <bdi className="mono">{sample.container}</bdi>
                    </dd>
                  </div>
                  <div>
                    <dt>{m.host}</dt>
                    <dd>
                      <bdi className="mono">{sample.host}</bdi>
                    </dd>
                  </div>
                </dl>
                {around && (
                  <p>
                    <Link to="/logs" search={around}>
                      {m.openLogs}
                    </Link>
                  </p>
                )}
              </>
            ) : (
              <p className="muted">{m.noSample}</p>
            )}
          </Panel>
        </>
      )}
    </>
  );
}
