import { Link } from "@tanstack/react-router";
import type { HostView } from "../api/types";
import { copy } from "../copy";
import { decimal, percent, timeAgo } from "../format";
import type { HostLevel } from "../hostStatus";
import { Sparkline } from "./Sparkline";

const levelText: Record<HostLevel, string> = {
  ok: copy.hosts.ok,
  stale: copy.hosts.stale,
  down: copy.hosts.down,
};

/** The hub reports a host that was never seen with Go's zero time. */
function seenAgo(lastSeen: string, now: number): string {
  const t = Date.parse(lastSeen);
  if (Number.isNaN(t) || t <= 0 || new Date(t).getUTCFullYear() < 1971) {
    return copy.hostCard.neverSeen;
  }
  return copy.hostCard.lastSeen(timeAgo(new Date(t), new Date(now)));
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
    <article className={`card host-card${dim ? " host-card-stale" : ""}`}>
      <header className="host-card-head">
        <Link to="/hosts/$host" params={{ host: host.name }}>
          <bdi className="mono">{host.name}</bdi>
        </Link>
        <span className={`chip chip-${level}`}>
          <span className="dot" aria-hidden="true" />
          {levelText[level]}
        </span>
      </header>
      {dim && <p className="muted">{seenAgo(host.lastSeen, now)}</p>}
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
    </article>
  );
}
