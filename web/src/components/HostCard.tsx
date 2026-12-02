import { Link } from "@tanstack/react-router";
import { Badge, Progress } from "@sakaniui/react";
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

function Meter({ label, value }: { label: string; value: number }) {
  return (
    <div
      className={`meter ${value >= 90 ? "meter-hot" : value >= 80 ? "meter-warm" : ""}`}
    >
      <div className="meter-row">
        <span className="muted">{label}</span>
        <strong>{percent(value)}</strong>
      </div>
      <Progress value={Math.min(100, Math.max(0, value))} size="sm" />
    </div>
  );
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
    <article className="host-card">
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
      <div className={dim ? "host-card-stale" : "host-card-body"}>
        <Meter label={copy.hostCard.cpu} value={host.cpuPercent} />
        <Meter label={copy.hostCard.memory} value={host.memUsedPercent} />
        <Meter label={copy.hostCard.disk} value={host.diskMaxPercent} />
        <div className="meter-row">
          <span className="muted">{copy.hostCard.load}</span>
          <strong>
            {copy.hostCard.loadValue(decimal(host.load1), host.numCpu)}
          </strong>
        </div>
        <Sparkline
          values={host.cpuSpark}
          label={copy.hostCard.sparkLabel}
          max={100}
        />
      </div>
    </article>
  );
}
