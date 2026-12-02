import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { errorDetailQuery, setErrorStatus } from "../api/queries";
import type { ErrorStatus } from "../api/types";
import { PageState } from "../components/PageState";
import { Traceback } from "../components/Traceback";
import { copy, describeError } from "../copy";
import { count, dateTime, relative } from "../format";
import { useNow } from "../hooks";
import { logsAround } from "../logsSearch";
import { ERROR_STATUSES } from "../routeSearch";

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
          <button
            key={st}
            type="button"
            className="btn"
            disabled={m.isPending}
            onClick={() => m.mutate(st)}
          >
            {copy.errorDetail.actions[st]}
          </button>
        ))}
      </div>
      {m.isPending && (
        <p role="status" className="muted">
          {copy.errorDetail.saving}
        </p>
      )}
      {m.isError && (
        <p role="alert" className="form-error">
          {describeError(m.error)}
        </p>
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
    <section>
      <p>
        <Link to="/errors">{m.back}</Link>
      </p>
      <PageState query={q} />
      {d && (
        <>
          <h1>{d.error.title}</h1>
          <p className="muted">
            <bdi className="mono">{d.error.project}</bdi>
            {d.error.services.length > 0 && (
              <>
                {copy.format.pathSeparator}
                <bdi className="mono">{d.error.services.join(", ")}</bdi>
              </>
            )}
          </p>
          <dl className="metrics">
            <div>
              <dt>{m.status}</dt>
              <dd>{copy.errorList.statuses[d.error.status]}</dd>
            </div>
            <div>
              <dt>{m.occurrences}</dt>
              <dd>{count(d.error.count)}</dd>
            </div>
            <div>
              <dt>{m.firstSeen}</dt>
              <dd>{dateTime(d.error.firstSeen)}</dd>
            </div>
            <div>
              <dt>{m.lastSeen}</dt>
              <dd>
                {dateTime(d.error.lastSeen)}
                {lastSeen && <span className="muted"> ({lastSeen})</span>}
              </dd>
            </div>
          </dl>
          <StatusButtons key={id} id={id} current={d.error.status} />
          <h2>{m.sample}</h2>
          {sample ? (
            <>
              <Traceback
                key={`${id}|${sample.container}|${sample.time}`}
                text={sample.text}
              />
              <dl className="metrics">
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
        </>
      )}
    </section>
  );
}
