import { queryOptions } from "@tanstack/react-query";
import { api } from "./client";
import type { AppDetail, Overview, ServiceDetail } from "./types";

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
