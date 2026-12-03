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

export interface FiringView {
  key: string;
  rule: string;
  ruleLabel: string;
  title: string;
  /** A path on the hub. */
  link: string;
  severity: "critical" | "warning";
  since: string;
  /** "0001-01-01T00:00:00Z" until a message about it has been sent. */
  notifiedAt: string;
  muted: boolean;
}

export interface HistoryView {
  id: number;
  rule: string;
  ruleLabel: string;
  title: string;
  link: string;
  severity: "critical" | "warning";
  /** True for something that happened once, which has no resolution. */
  event: boolean;
  firedAt: string;
  /** The zero time while it is firing, and for events. */
  resolvedAt: string;
}

export interface RuleView {
  id: string;
  label: string;
  muted: boolean;
  mutedUntil: string;
}

export interface MuteView {
  kind: "rule" | "alert";
  target: string;
  until: string;
  untilResolved: boolean;
}

/** "on": messages go out. "off": alerts are switched off. "unset": no bot token or chat yet. */
export type Delivery = "on" | "off" | "unset";

export interface AlertsResult {
  firing: FiringView[];
  history: HistoryView[];
  rules: RuleView[];
  mutes: MuteView[];
  delivery: Delivery;
}

export type MuteDuration = "1h" | "1d" | "resolved";

export interface TelegramSettings {
  enabled: boolean;
  apiBase: string;
  /** Without credentials. */
  proxyUrl: string;
  proxyAuth: boolean;
  tokenSet: boolean;
  chatId: string;
  threadId: number;
}

/** A missing or null `token` or `proxyUrl` keeps the saved one; "" clears it. */
export interface TelegramUpdate {
  enabled: boolean;
  apiBase: string;
  proxyUrl?: string | null;
  token?: string | null;
  chatId: string;
  threadId: number;
}

export interface Thresholds {
  serviceDownMinutes: number;
  restartCount: number;
  restartWindowMinutes: number;
  errorBurstCount: number;
  errorBurstWindowMinutes: number;
  checkFailStreak: number;
  diskPercent: number;
  memAvailPercent: number;
  memMinutes: number;
  loadFactor: number;
  loadMinutes: number;
  agentLostMinutes: number;
  pgConnPercent: number;
  pgXactMinutes: number;
  backupMaxHours: number;
  certDays: number;
  repeatHours: number;
  ignoreServices: string[];
}

export interface SettingsResult {
  telegram: TelegramSettings;
  thresholds: Thresholds;
  defaults: Thresholds;
  /** Messages carry links; needs public_url in the hub config. */
  linksEnabled: boolean;
}

export interface TelegramTest {
  ok: boolean;
  /** "direct" or "via http://host:port". */
  path: string;
  error: string;
}

export type ActionKind = "restart" | "exec";
/** `lost`: the hub could no longer reach the agent that was running it. */
export type RunState = "running" | "ok" | "failed" | "lost";

export interface RunView {
  id: number;
  host: string;
  action: string;
  label: string;
  project: string;
  service: string;
  kind: ActionKind;
  actor: string;
  state: RunState;
  exitCode: number;
  error: string;
  /** Only set on the single-run endpoint. */
  output: string;
  startedAt: string;
  finishedAt: string | null;
}

export interface ActionView {
  id: string;
  label: string;
  project: string;
  service: string;
  kind: ActionKind;
  command: string;
  confirm: string;
  running: boolean;
  /** The run in progress, 0 when none. */
  runId: number;
  last: RunView | null;
}

export interface HostActionsView {
  host: string;
  reachable: boolean;
  actions: ActionView[];
}

export interface ActionsResult {
  hosts: HostActionsView[];
  runs: RunView[];
}

/** Percentiles of a set of samples; every figure is 0 when `n` is 0. */
export interface Summary {
  n: number;
  min: number;
  avg: number;
  p50: number;
  p90: number;
  p95: number;
  p99: number;
  max: number;
}

export interface LatencyPoint {
  time: string;
  p50: number;
  p95: number;
  p99: number;
}

/** Latency is in ms and covers only runs that measured one (`latency.n`); `runs` counts all. */
export interface CheckPerf {
  id: string;
  label: string;
  host: string;
  project: string;
  service: string;
  runs: number;
  failures: number;
  /** 0 to 100. */
  availability: number;
  latency: Summary;
  series: LatencyPoint[];
}

/** `basis` is "raw" for 15 s samples or "avg5m" for the 5-minute averages long ranges use. */
export interface HostPerf {
  host: string;
  reachable: boolean;
  numCpu: number;
  basis: "raw" | "avg5m";
  cpu: Summary;
  load1: Summary;
  mem: Summary;
  disk: Summary;
}

export interface Performance {
  range: string;
  from: string;
  to: string;
  checks: CheckPerf[];
  hosts: HostPerf[];
}
