import { axisClock, axisDay } from "./format";
import type { HostRange } from "./routeSearch";

/** SakaniUI charts label every point on the x axis, so a series is averaged into this many buckets. */
export const CHART_POINTS = 10;

export interface Bucket {
  label: string;
  /** One average per input series, in the order they were given. */
  values: number[];
}

/**
 * Averages parallel series (all sharing `times`, epoch seconds) into at most `max`
 * evenly sized buckets, each labelled with the time at its middle. Fewer points
 * than `max` are kept as they are.
 */
export function bucketSeries(
  times: number[],
  series: number[][],
  label: (epochSec: number) => string,
  max = CHART_POINTS,
): Bucket[] {
  const n = times.length;
  if (n === 0) return [];
  const buckets = Math.min(max, n);
  const out: Bucket[] = [];
  for (let b = 0; b < buckets; b++) {
    const from = Math.floor((b * n) / buckets);
    const to = Math.max(from + 1, Math.floor(((b + 1) * n) / buckets));
    const mid = times[Math.floor((from + to - 1) / 2)] ?? 0;
    out.push({
      label: label(mid),
      values: series.map((s) => {
        let sum = 0;
        for (let i = from; i < to; i++) sum += s[i] ?? 0;
        return sum / (to - from);
      }),
    });
  }
  return out;
}

/** Clock times for the short ranges, dates for the long ones. */
export function labelFor(range: HostRange): (epochSec: number) => string {
  return range === "7d" || range === "30d" ? axisDay : axisClock;
}
