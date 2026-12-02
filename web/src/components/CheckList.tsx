import { Link } from "@tanstack/react-router";
import type { CheckView } from "../api/types";
import { copy } from "../copy";
import { relative } from "../format";
import { type HostContext, findHost } from "../hooks";
import { checkShown } from "../status";
import { StatusMark } from "./StatusDot";

function shownFor(check: CheckView, ctx: HostContext) {
  return checkShown(check, findHost(ctx, check.host), ctx.old);
}

/** A check with a result that stopped arriving says so instead of its old text. */
function resultText(check: CheckView): string {
  return check.stale ? `${copy.checks.stale}. ${check.summary}` : check.summary;
}

/** One dot per check, for rows that have no room for a table. */
export function CheckDots({
  checks,
  ctx,
  project,
}: {
  checks: CheckView[];
  ctx: HostContext;
  project: string;
}) {
  if (checks.length === 0) return null;
  return (
    <span
      className="dots check-dots"
      role="group"
      aria-label={copy.checks.group}
    >
      {checks.map((c) => {
        const shown = shownFor(c, ctx);
        const label = copy.checks.status[shown];
        return (
          <Link
            key={c.id}
            to="/apps/$project"
            params={{ project }}
            className={`sdot sdot-${shown}`}
            title={copy.checks.dotTitle(c.label, label, c.summary)}
            aria-label={copy.checks.dotLabel(c.label, label)}
          />
        );
      })}
    </span>
  );
}

/** The results of a list of checks, each with its details one click away. */
export function CheckList({
  checks,
  ctx,
}: {
  checks: CheckView[];
  ctx: HostContext;
}) {
  const c = copy.checks;
  if (checks.length === 0) return <p className="muted">{c.none}</p>;
  return (
    <ul className="plain-list check-list">
      {checks.map((check) => {
        const shown = shownFor(check, ctx);
        return (
          <li key={check.id} className="surface check-row">
            <div className="check-head">
              <StatusMark shown={shown} />
              <strong>{check.label}</strong>
              <span className="muted">{c.status[shown]}</span>
              <span className="muted check-updated" title={check.updatedAt}>
                {c.columns.updated}{" "}
                {relative(check.updatedAt, ctx.now) ?? copy.format.none}
              </span>
            </div>
            <p className="check-result">
              <bdi>{resultText(check)}</bdi>
            </p>
            {check.detail && (
              <details>
                <summary>{c.details}</summary>
                <pre className="check-detail">{check.detail}</pre>
              </details>
            )}
          </li>
        );
      })}
    </ul>
  );
}
