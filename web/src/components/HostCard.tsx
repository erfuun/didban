import { Link } from "@tanstack/react-router";
import { Badge, Card } from "@sakaniui/react";
import type { HostView } from "../api/types";
import { copy } from "../copy";
import { decimal, exactTime, percent, seenText } from "../format";
import { type HostLevel, hostLevelText } from "../hostStatus";
import { Sparkline } from "./Sparkline";

const LEVEL_BADGE = {
  ok: "success",
  stale: "warning",
  down: "danger",
} as const;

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
    <Card className="host-card">
      <header className="host-card-head">
        <Link to="/hosts/$host" params={{ host: host.name }}>
          <bdi className="mono">{host.name}</bdi>
        </Link>
        <Badge variant={LEVEL_BADGE[level]}>{hostLevelText(level)}</Badge>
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
    </Card>
  );
}
