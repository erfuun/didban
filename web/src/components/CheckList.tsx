import { Link } from "@tanstack/react-router";
import { Badge } from "@sakaniui/react";
import type { CheckView } from "../api/types";
import { copy } from "../copy";
import { relative } from "../format";
import { type HostContext, findHost } from "../hooks";
import { type DisplayStatus, checkShown, worstFirst } from "../status";
import { Panel } from "./Panel";

const BADGE = {
  ok: "success",
  warn: "warning",
  down: "danger",
  unknown: "neutral",
} as const;

interface Row {
  check: CheckView;
  shown: DisplayStatus;
}

/** Each check with its trusted status, worst first and then by name. */
function rowsFor(checks: CheckView[], ctx: HostContext): Row[] {
  return checks
    .map((check) => ({
      check,
      shown: checkShown(check, findHost(ctx, check.host), ctx.old),
    }))
    .sort(
      (a, b) =>
        worstFirst(a.shown, b.shown) || a.check.label.localeCompare(b.check.label),
    );
}

/** A check with a result that stopped arriving says so before its old text. */
function resultText(check: CheckView): string {
  return check.stale ? `${copy.checks.stale}. ${check.summary}` : check.summary;
}

/** The numbers a check reports, as short chips, in a fixed order. */
function metricChips(check: CheckView): string[] {
  const m = copy.checks.metrics;
  return Object.keys(m)
    .filter((k) => typeof check.metrics[k] === "number")
    .map((k) => (m[k] as (n: number) => string)(Math.round(check.metrics[k] as number)));
}

/**
 * The checks of an app in a table cell: every check that needs a look gets its
 * own link, and the healthy ones fold into one calm line.
 */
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
    return <span className="muted">{copy.checks.noneShort}</span>;
  const rows = rowsFor(checks, ctx);
  const bad = rows.filter((r) => r.shown !== "ok");
  const okCount = rows.length - bad.length;
  return (
    <span className="dots" role="group" aria-label={copy.checks.group}>
      {bad.map(({ check, shown }) => {
        const status = copy.checks.status[shown];
        return (
          <Link
            key={check.id}
            to="/apps/$project"
            params={{ project }}
            className="svc-pill"
            title={copy.checks.dotTitle(check.label, status, check.summary)}
            aria-label={copy.checks.dotLabel(check.label, status)}
          >
            <span className={`sdot sdot-${shown}`} aria-hidden="true" />
            <bdi>{check.label}</bdi>
          </Link>
        );
      })}
      {okCount > 0 && (
        <Link
          to="/apps/$project"
          params={{ project }}
          className="ok-summary"
          aria-label={copy.checks.dotLabel(copy.checks.allOk(okCount), copy.checks.status.ok)}
        >
          <span className="sdot sdot-ok" aria-hidden="true" />
          {bad.length === 0 ? copy.checks.allOk(okCount) : copy.checks.moreOk(okCount)}
        </Link>
      )}
    </span>
  );
}

/** One line under an app's title that says which checks hold it back. */
export function CheckReasons({
  checks,
  ctx,
}: {
  checks: CheckView[];
  ctx: HostContext;
}) {
  const bad = rowsFor(checks, ctx).filter((r) => r.shown === "down" || r.shown === "warn");
  if (bad.length === 0) return null;
  return (
    <p className="check-reasons">
      {copy.checks.because(bad.map((r) => r.check.label).join(", "))}
    </p>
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
          {rowsFor(checks, ctx).map(({ check, shown }) => (
            <li key={check.id} className={`result-row is-${shown}`}>
              <div className="result-head">
                <span className={`sdot sdot-${shown}`} aria-hidden="true" />
                <strong>{check.label}</strong>
                <Badge variant={BADGE[shown]}>{c.status[shown]}</Badge>
                <span className="muted result-updated" title={check.updatedAt}>
                  {c.columns.updated}{" "}
                  {relative(check.updatedAt, ctx.now) ?? copy.format.none}
                </span>
              </div>
              <p className="result-text">
                <bdi>{resultText(check)}</bdi>
              </p>
              {metricChips(check).length > 0 && (
                <p className="metric-chips">
                  {metricChips(check).map((t) => (
                    <span key={t} className="metric-chip">
                      {t}
                    </span>
                  ))}
                </p>
              )}
              {check.detail && (
                <details>
                  <summary>{c.details}</summary>
                  <pre className="result-detail">{check.detail}</pre>
                </details>
              )}
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}
