import type { Outage } from "./api/types";

export interface OutageSpan {
  host: string;
  from: string;
  to: string;
}

/**
 * Merges each host's overlapping or touching outages into one span, so one
 * host outage that hit several streams shows one notice. Times are compared
 * as instants: the server's RFC 3339 strings vary in fractional digits, so
 * string order is not time order. Spans with unreadable times are kept as is.
 */
export function mergeOutages(outages: Outage[]): OutageSpan[] {
  const timed = outages
    .map((o) => ({ o, from: Date.parse(o.from), to: Date.parse(o.to) }))
    .filter((t) => !Number.isNaN(t.from) && !Number.isNaN(t.to));
  const untimed = outages.filter(
    (o) => Number.isNaN(Date.parse(o.from)) || Number.isNaN(Date.parse(o.to)),
  );
  timed.sort((a, b) =>
    a.o.host === b.o.host ? a.from - b.from : a.o.host < b.o.host ? -1 : 1,
  );

  const out: OutageSpan[] = [];
  let open: { span: OutageSpan; to: number } | undefined;
  for (const t of timed) {
    if (open && open.span.host === t.o.host && t.from <= open.to) {
      if (t.to > open.to) {
        open.span.to = t.o.to;
        open.to = t.to;
      }
      continue;
    }
    open = { span: { host: t.o.host, from: t.o.from, to: t.o.to }, to: t.to };
    out.push(open.span);
  }
  return out.concat(
    untimed.map((o) => ({ host: o.host, from: o.from, to: o.to })),
  );
}
