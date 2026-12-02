import { queryOptions } from "@tanstack/react-query";
import { api } from "./client";
import type { Overview } from "./types";

export const OVERVIEW_POLL_MS = 15_000;

export const overviewQuery = queryOptions({
  queryKey: ["overview"],
  queryFn: () => api.get<Overview>("/api/overview"),
  refetchInterval: OVERVIEW_POLL_MS,
});
