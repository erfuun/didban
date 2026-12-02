import { Link } from "@tanstack/react-router";
import type { HostView } from "../api/types";
import { copy } from "../copy";
import { decimal, percent, relative } from "../format";
import { type HostLevel, hostLevelText } from "../hostStatus";
import { Sparkline } from "./Sparkline";

/** The hub sends Go's zero time for a host never seen; `relative` rejects it. */
export function seenText(lastSeen: string, now: number): string {
  const ago = relative(lastSeen, now);
  return ago === undefined
    ? copy.hostCard.neverSeen
    : copy.hostCard.lastSeen(ago);
}

export function exactTime(iso: string, now: number): string | undefined {
  return relative(iso, now) === undefined
    ? undefined
    : new Date(iso).toLocaleString();
}

export function HostCard({
  host,
  level,
  now,
}: {
  host: HostView;
  level: HostLevel;
  now: number;
}) {
  const dim = level !== "ok";
  return (
    <article className="card host-card">
      <header className="host-card-head">
        <Link to="/hosts/$host" params={{ host: host.name }}>
          <bdi className="mono">{host.name}</bdi>
        </Link>
        <span className={`chip chip-${level}`}>
          <span className="dot" aria-hidden="true" />
          {hostLevelText(level)}
        </span>
      </header>
      {dim && (
        <p className="muted" title={exactTime(host.lastSeen, now)}>
          {seenText(host.lastSeen, now)}
        </p>
      )}
      <div className={dim ? "host-card-stale" : undefined}>
        <dl className="metrics">
          <div>
            <dt>{copy.hostCard.cpu}</dt>
            <dd>{percent(host.cpuPercent)}</dd>
          </div>
          <div>
            <dt>{copy.hostCard.memory}</dt>
            <dd>{percent(host.memUsedPercent)}</dd>
          </div>
          <div>
            <dt>{copy.hostCard.disk}</dt>
            <dd>{percent(host.diskMaxPercent)}</dd>
          </div>
          <div>
            <dt>{copy.hostCard.load}</dt>
            <dd>{copy.hostCard.loadValue(decimal(host.load1), host.numCpu)}</dd>
          </div>
        </dl>
        <Sparkline
          values={host.cpuSpark}
          label={copy.hostCard.sparkLabel}
          max={100}
        />
      </div>
    </article>
  );
}
