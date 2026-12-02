import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { HostView } from "./api/types";
import { overviewQuery } from "./api/queries";
import { dataIsOld } from "./hostStatus";

/** A clock that ticks so staleness is re-evaluated even when no new data arrives. */
export function useNow(everyMs: number): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), everyMs);
    return () => clearInterval(id);
  }, [everyMs]);
  return now;
}

export interface HostContext {
  /** Undefined until the overview has loaded once. */
  hosts: HostView[] | undefined;
  /** True when the host data is too old to vouch for anything. */
  old: boolean;
  now: number;
}

/**
 * Host state shared by every page that shows service status: services carry only
 * the last status the API saw, so the page needs the hosts to know if it still holds.
 */
export function useHostContext(): HostContext {
  const q = useQuery(overviewQuery);
  const now = useNow(5000);
  return {
    hosts: q.data?.hosts,
    // A failed refresh keeps old data around, which then ages out like any other.
    old: dataIsOld(q.dataUpdatedAt, now),
    now,
  };
}

export function findHost(ctx: HostContext, name: string): HostView | undefined {
  return ctx.hosts?.find((h) => h.name === name);
}
