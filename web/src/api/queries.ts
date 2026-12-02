import { queryOptions } from "@tanstack/react-query";
import { api } from "./client";
import {
  toApiParams,
  toLiveParams,
  toOutageParams,
  type LogsSearch,
} from "../logsSearch";
import type {
  AppDetail,
  LogContext,
  LogEvent,
  LogsResult,
  Overview,
  ServiceDetail,
} from "./types";

export const OVERVIEW_POLL_MS = 15_000;

export const overviewQuery = queryOptions({
  queryKey: ["overview"],
  queryFn: () => api.get<Overview>("/api/overview"),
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
