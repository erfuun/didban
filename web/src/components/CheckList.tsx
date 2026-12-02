import { Link } from "@tanstack/react-router";
import type { CheckView } from "../api/types";
import { copy } from "../copy";
import { relative } from "../format";
import { type HostContext, findHost } from "../hooks";
import { checkShown } from "../status";
import { Panel } from "./Panel";
import { StatusMark } from "./StatusDot";

function shownFor(check: CheckView, ctx: HostContext) {
  return checkShown(check, findHost(ctx, check.host), ctx.old);
}

/** A check with a result that stopped arriving says so before its old text. */
function resultText(check: CheckView): string {
  return check.stale ? `${copy.checks.stale}. ${check.summary}` : check.summary;
}

/** The checks of an app as small links, shape plus name, for a table cell. */
export function CheckPills({
  checks,
  ctx,
  project,
}: {
  checks: CheckView[];
  ctx: HostContext;
  project: string;
}) {
  if (checks.length === 0)
    return <span className="muted">{copy.format.none}</span>;
  return (
    <span className="dots" role="group" aria-label={copy.checks.group}>
      {checks.map((c) => {
        const shown = shownFor(c, ctx);
        const status = copy.checks.status[shown];
        return (
          <Link
            key={c.id}
            to="/apps/$project"
            params={{ project }}
            className="svc-pill"
            title={copy.checks.dotTitle(c.label, status, c.summary)}
            aria-label={copy.checks.dotLabel(c.label, status)}
          >
            <span className={`sdot sdot-${shown}`} aria-hidden="true" />
            <bdi>{c.label}</bdi>
          </Link>
        );
      })}
    </span>
  );
}

/** A panel with each check's result and, one click away, its details. */
export function CheckList({
  checks,
  ctx,
}: {
  checks: CheckView[];
  ctx: HostContext;
}) {
  const c = copy.checks;
  return (
    <Panel title={c.title}>
      {checks.length === 0 ? (
        <p className="muted">{c.none}</p>
      ) : (
        <ul className="result-list">
          {checks.map((check) => {
            const shown = shownFor(check, ctx);
            return (
              <li key={check.id} className="result-row">
                <div className="result-head">
                  <StatusMark shown={shown} />
                  <strong>{check.label}</strong>
                  <span className="muted">{c.status[shown]}</span>
                  <span className="muted result-updated" title={check.updatedAt}>
                    {c.columns.updated}{" "}
                    {relative(check.updatedAt, ctx.now) ?? copy.format.none}
                  </span>
                </div>
                <p className="result-text">
                  <bdi>{resultText(check)}</bdi>
                </p>
                {check.detail && (
                  <details>
                    <summary>{c.details}</summary>
                    <pre className="result-detail">{check.detail}</pre>
                  </details>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Panel>
  );
}
