// Mirrors the wire types of internal/hub/api/types.go. The JSON key names are
// pinned there by TestWireNames; times are RFC 3339 strings.

export type Status = "ok" | "warn" | "down";
export type ErrorStatus = "new" | "seen" | "resolved" | "ignored";

export interface Me {
  username: string;
  csrf: string;
}

export interface ServiceView {
  host: string;
  project: string;
  service: string;
  container: string;
  state: string;
  health: string;
  status: Status;
  uptimeSec: number;
  restartCount: number;
  cpuPercent: number;
  memBytes: number;
  memLimit: number;
  revision: string;
}

/**
 * The latest result of one agent check. `stale` means the result stopped
 * arriving; the API then reports at least "warn".
 */
export interface CheckView {
  id: string;
  label: string;
  host: string;
  /** Empty for a check about the host itself. */
  project: string;
  /** Empty when the check is about the whole app. */
  service: string;
  status: Status;
  summary: string;
  detail: string;
  metrics: Record<string, number>;
  updatedAt: string;
  stale: boolean;
}

export interface AppView {
  project: string;
  label: string;
  revision: string;
  status: Status;
  services: ServiceView[];
  checks: CheckView[];
}

export interface HostView {
  name: string;
  reachable: boolean;
  stale: boolean;
  /** "0001-01-01T00:00:00Z" for a host that was never seen. */
  lastSeen: string;
  lastError: string;
  cpuPercent: number;
  memUsedPercent: number;
  diskMaxPercent: number;
  load1: number;
  numCpu: number;
  cpuSpark: number[];
  /** The host's own checks: those that belong to no Compose project. */
  checks: CheckView[];
  /** The host's systemd units, for hosts whose agent reports them. */
  units: UnitView[];
}

/** A systemd unit. `logService` is the service label of its journald logs, empty for timers. */
export interface UnitView {
  name: string;
  kind: "service" | "timer" | "other";
  description: string;
  active: string;
  sub: string;
  result: string;
  exitCode: number;
  status: Status;
  /** "0001-01-01T00:00:00Z" for a time that never happened. */
  startedAt: string;
  finishedAt: string;
  lastTrigger: string;
  nextElapse: string;
  triggers: string;
  logService: string;
  stale: boolean;
}

export interface ActivityView {
  durationSec: number;
  state: string;
  database: string;
  application: string;
  /** At most 200 characters of the statement. */
  query: string;
}

export interface DatabaseView {
  name: string;
  sizeBytes: number;
  /** 0 to 1. */
  cacheHitRatio: number;
  deadlocks: number;
  tempBytes: number;
}

export interface PostgresView {
  status: Status;
  stale: boolean;
  up: boolean;
  error: string;
  version: string;
  maxConnections: number;
  connectionsTotal: number;
  connectionsPercent: number;
  connections: Record<string, number>;
  idleInTransaction: number;
  waitingLocks: number;
  longestQuery: ActivityView | null;
  longestXact: ActivityView | null;
  databases: DatabaseView[];
  updatedAt: string;
  /** Says why `status` is warn; empty otherwise. */
  warning: string;
}

export interface BackupView {
  /** The service unit. */
  name: string;
  status: Status;
  active: string;
  result: string;
  exitCode: number;
  finishedAt: string;
  nextRun: string;
  logService: string;
}

export interface DatabaseHostView {
  host: string;
  reachable: boolean;
  stale: boolean;
  postgres: PostgresView | null;
  backups: BackupView[];
  /** The postgres and backups checks of the host. */
  checks: CheckView[];
}

export interface DatabaseResult {
  hosts: DatabaseHostView[];
}

export interface ErrorView {
  id: number;
  title: string;
  project: string;
  services: string[];
  firstSeen: string;
  lastSeen: string;
  count: number;
  count24h: number;
  /** Always 24 entries; index 23 is the current hour. */
  spark24h: number[];
  status: ErrorStatus;
}

export interface LogEvent {
  host: string;
  project: string;
  service: string;
  container: string;
  time: string;
  level: string;
  text: string;
  fingerprint: string;
  /** "docker" or "journald". */
  source: string;
}

export interface Outage {
  host: string;
  stream: string;
  from: string;
  to: string;
}

export interface HostPoint {
  time: string;
  cpuPercent: number;
  load1: number;
  memUsedPercent: number;
  diskMaxPercent: number;
}

export interface ContainerPoint {
  time: string;
  cpuPercent: number;
  memBytes: number;
  restartCount: number;
}

export interface Overview {
  apps: AppView[];
  hosts: HostView[];
  topErrors: ErrorView[];
}

export interface AppDetail {
  app: AppView;
  errors: ErrorView[];
}

export interface ServiceDetail {
  service: ServiceView;
  series: ContainerPoint[];
  errors: ErrorView[];
  checks: CheckView[];
}

export interface HostDetail {
  host: HostView;
  series: HostPoint[];
  topCpu: ServiceView[];
  topMem: ServiceView[];
}

export interface LogsResult {
  events: LogEvent[];
  outages: Outage[];
  truncated: boolean;
}

/** Both lists are oldest first. */
export interface LogContext {
  before: LogEvent[];
  after: LogEvent[];
}

export interface ErrorDetail {
  error: ErrorView;
  /** Null when no matching log line could be found. */
  sample: LogEvent | null;
}
