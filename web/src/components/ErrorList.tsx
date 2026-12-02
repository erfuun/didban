import { Badge, EmptyState } from "@sakaniui/react";
import { IconCircleCheck } from "@sakaniui/react/icons";
import { Link } from "@tanstack/react-router";
import type { ErrorView } from "../api/types";
import { copy } from "../copy";
import { count, relative } from "../format";
import { Sparkline } from "./Sparkline";

const STATUS_BADGE = {
  new: "danger",
  seen: "warning",
  resolved: "success",
  ignored: "neutral",
} as const;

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
  if (errors.length === 0)
    return (
      <EmptyState
        type="no-data"
        icon={<IconCircleCheck size={18} />}
        title={empty}
        description=""
      />
    );
  return (
    <ul className="error-list">
      {errors.map((e) => {
        const ago = relative(e.lastSeen, now);
        return (
          <li key={e.id} className="error-row">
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
              <span>{copy.errorList.seen(count(e.count24h))}</span>
              <span className="muted">
                {copy.errorList.total(count(e.count))}
              </span>
              <span
                className="muted"
                title={
                  ago === undefined
                    ? undefined
                    : new Date(e.lastSeen).toLocaleString()
                }
              >
                {ago === undefined
                  ? copy.errorList.lastSeenUnknown
                  : copy.errorList.lastSeen(ago)}
              </span>
              <Badge variant={STATUS_BADGE[e.status]}>
                {copy.errorList.statuses[e.status]}
              </Badge>
            </div>
          </li>
        );
      })}
    </ul>
  );
}
