import { queryOptions } from "@tanstack/react-query";
import { api } from "./client";
import {
  toApiParams,
  toLiveParams,
  toOutageParams,
  type LogsSearch,
} from "../logsSearch";
import type { HostRange } from "../routeSearch";
import type {
  ActionsResult,
  AlertsResult,
  AppDetail,
  DatabaseResult,
  ErrorDetail,
  ErrorStatus,
  ErrorView,
  HostDetail,
  LogContext,
  LogEvent,
  LogsResult,
  MuteDuration,
  Overview,
  Performance,
  RunView,
  ServiceDetail,
  SettingsResult,
  TelegramTest,
  TelegramUpdate,
  TelegramSettings,
  Thresholds,
} from "./types";

export const OVERVIEW_POLL_MS = 15_000;

export const overviewQuery = queryOptions({
  queryKey: ["overview"],
  queryFn: () => api.get<Overview>("/api/overview"),
  refetchInterval: OVERVIEW_POLL_MS,
});

export const databaseQuery = queryOptions({
  queryKey: ["database"],
  queryFn: () => api.get<DatabaseResult>("/api/database"),
  refetchInterval: OVERVIEW_POLL_MS,
});

export const appQuery = (project: string) =>
  queryOptions({
    queryKey: ["app", project],
    queryFn: () =>
      api.get<AppDetail>(`/api/apps/${encodeURIComponent(project)}`),
    refetchInterval: OVERVIEW_POLL_MS,
  });

export const serviceQuery = (project: string, service: string) =>
  queryOptions({
    queryKey: ["service", project, service],
    queryFn: () =>
      api.get<ServiceDetail>(
        `/api/apps/${encodeURIComponent(project)}/${encodeURIComponent(service)}`,
      ),
    refetchInterval: OVERVIEW_POLL_MS,
  });

export const LOG_LIMIT = 500;

/**
 * Historical log lines. The key is the search itself, not the time: a preset
 * range is anchored at fetch time, so Refresh moves the window forward.
 */
export const logsQuery = (search: LogsSearch) =>
  queryOptions({
    queryKey: ["logs", search],
    queryFn: () =>
      api.get<LogsResult>(
        "/api/logs",
        toApiParams(search, new Date(), LOG_LIMIT),
      ),
    staleTime: 30_000,
  });

export const logContextQuery = (e: LogEvent) =>
  queryOptions({
    queryKey: ["logContext", e.host, e.container, e.time],
    queryFn: () =>
      api.get<LogContext>(
        "/api/logs/context",
        new URLSearchParams({
          host: e.host,
          container: e.container,
          time: e.time,
        }),
      ),
    staleTime: 30_000,
  });

export const OUTAGE_POLL_MS = 60_000;

/**
 * Collection gaps in the last hour for a live view, which has no history
 * response to carry them. One line is enough; only `outages` is read.
 */
export const outagesQuery = (search: LogsSearch) =>
  queryOptions({
    queryKey: ["outages", toLiveParams(search).toString()],
    queryFn: () =>
      api.get<LogsResult>("/api/logs", toOutageParams(search, new Date())),
    refetchInterval: OUTAGE_POLL_MS,
  });

/** Error groups with any of `statuses`, newest activity first as the hub orders them. */
export const errorsQuery = (statuses: readonly ErrorStatus[]) =>
  queryOptions({
    queryKey: ["errors", statuses],
    queryFn: () => {
      const p = new URLSearchParams();
      for (const s of statuses) p.append("status", s);
      return api.get<ErrorView[]>("/api/errors", p);
    },
    refetchInterval: OVERVIEW_POLL_MS,
  });

export const errorDetailQuery = (id: string) =>
  queryOptions({
    queryKey: ["error", id],
    queryFn: () =>
      api.get<ErrorDetail>(`/api/errors/${encodeURIComponent(id)}`),
    refetchInterval: OVERVIEW_POLL_MS,
  });

export const setErrorStatus = (id: string, status: ErrorStatus) =>
  api.post(`/api/errors/${encodeURIComponent(id)}/status`, { status });

/** Long ranges come from rollups that change slowly, so they are polled less often. */
const HOST_POLL_MS: Record<HostRange, number> = {
  "1h": OVERVIEW_POLL_MS,
  "24h": 60_000,
  "7d": 300_000,
  "30d": 300_000,
};

export const hostQuery = (host: string, range: HostRange) =>
  queryOptions({
    queryKey: ["host", host, range],
    queryFn: () =>
      api.get<HostDetail>(
        `/api/hosts/${encodeURIComponent(host)}`,
        new URLSearchParams({ range }),
      ),
    refetchInterval: HOST_POLL_MS[range],
  });

/** Percentiles over a range barely move between polls, so a slow poll is plenty. */
export const performanceQuery = (range: HostRange) =>
  queryOptions({
    queryKey: ["performance", range],
    queryFn: () =>
      api.get<Performance>("/api/performance", new URLSearchParams({ range })),
    refetchInterval: 60_000,
  });

export const alertsQuery = queryOptions({
  queryKey: ["alerts"],
  queryFn: () => api.get<AlertsResult>("/api/alerts"),
  refetchInterval: OVERVIEW_POLL_MS,
});

export const settingsQuery = queryOptions({
  queryKey: ["settings"],
  queryFn: () => api.get<SettingsResult>("/api/settings"),
});

export const muteAlert = (
  kind: "rule" | "alert",
  target: string,
  duration: MuteDuration,
) => api.post("/api/alerts/mute", { kind, target, duration });

export const unmuteAlert = (kind: "rule" | "alert", target: string) =>
  api.post("/api/alerts/unmute", { kind, target });

export const saveTelegram = (body: TelegramUpdate) =>
  api.send<TelegramSettings>("PUT", "/api/settings/telegram", body);

export const testTelegram = () =>
  api.send<TelegramTest>("POST", "/api/settings/telegram/test");

export const saveThresholds = (body: Thresholds) =>
  api.send<Thresholds>("PUT", "/api/settings/thresholds", body);

export const changePassword = (current: string, next: string) =>
  api.post("/api/settings/password", { current, new: next });

/** Polls quickly while something runs, so output and state keep up. */
export const ACTIONS_POLL_MS = 15_000;
export const ACTIONS_RUNNING_POLL_MS = 2_000;

export const actionsQuery = queryOptions({
  queryKey: ["actions"],
  queryFn: () => api.get<ActionsResult>("/api/actions"),
  refetchInterval: (q) =>
    q.state.data?.hosts.some((h) => h.actions.some((a) => a.running))
      ? ACTIONS_RUNNING_POLL_MS
      : ACTIONS_POLL_MS,
});

export const RUN_POLL_MS = 1_000;

export const runQuery = (id: number) =>
  queryOptions({
    queryKey: ["actions", "run", id],
    queryFn: () => api.get<RunView>(`/api/actions/runs/${id}`),
    refetchInterval: (q) =>
      q.state.data && q.state.data.state !== "running" ? false : RUN_POLL_MS,
  });

export const startAction = (host: string, id: string) =>
  api.send<RunView>(
    "POST",
    `/api/actions/${encodeURIComponent(host)}/${encodeURIComponent(id)}/run`,
  );
