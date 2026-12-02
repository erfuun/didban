import { Link } from "@tanstack/react-router";
import type { ErrorView } from "../api/types";
import { copy } from "../copy";
import { timeAgo } from "../format";
import { Sparkline } from "./Sparkline";

export function ErrorList({
  errors,
  empty,
  now,
}: {
  errors: ErrorView[];
  /** Shown when there are no errors; differs per page. */
  empty: string;
  now: number;
}) {
  if (errors.length === 0) return <p className="muted">{empty}</p>;
  return (
    <ul className="error-list">
      {errors.map((e) => {
        const last = new Date(e.lastSeen);
        return (
          <li key={e.id} className="card error-row">
            <div className="error-main">
              <Link to="/errors/$id" params={{ id: String(e.id) }}>
                {e.title}
              </Link>
              <p className="muted">
                <bdi className="mono">{e.project}</bdi>
                {e.services.length > 0 && (
                  <>
                    {copy.format.pathSeparator}
                    <bdi className="mono">{e.services.join(", ")}</bdi>
                  </>
                )}
              </p>
            </div>
            <Sparkline values={e.spark24h} label={copy.errorList.sparkLabel} />
            <div className="error-meta">
              <span>{copy.errorList.seen(e.count24h)}</span>
              <span className="muted">{copy.errorList.total(e.count)}</span>
              <span
                className="muted"
                title={
                  Number.isNaN(last.getTime())
                    ? undefined
                    : last.toLocaleString()
                }
              >
                {copy.errorList.lastSeen(timeAgo(last, new Date(now)))}
              </span>
              <span className="badge">{copy.errorList.statuses[e.status]}</span>
            </div>
          </li>
        );
      })}
    </ul>
  );
}
