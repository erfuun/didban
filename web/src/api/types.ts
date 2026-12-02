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

export interface AppView {
  project: string;
  label: string;
  revision: string;
  status: Status;
  services: ServiceView[];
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
