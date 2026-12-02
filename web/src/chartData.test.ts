import { describe, expect, test } from "bun:test";
import { CHART_POINTS, bucketSeries } from "./chartData";

const label = (t: number) => `t${t}`;

describe("bucketSeries", () => {
  test("no points gives no buckets", () => {
    expect(bucketSeries([], [[]], label)).toEqual([]);
  });

  test("keeps every point when there are few", () => {
    expect(bucketSeries([1, 2, 3], [[10, 20, 30]], label)).toEqual([
      { label: "t1", values: [10] },
      { label: "t2", values: [20] },
      { label: "t3", values: [30] },
    ]);
  });

  test("averages into at most `max` buckets and labels the middle", () => {
    const times = Array.from({ length: 20 }, (_, i) => i);
    const vals = times.map((i) => i);
    const out = bucketSeries(times, [vals], label, 4);
    expect(out).toHaveLength(4);
    // First bucket covers 0..4 (mean 2), labelled with its middle time.
    expect(out[0]).toEqual({ label: "t2", values: [2] });
    expect(out[3]).toEqual({ label: "t17", values: [17] });
  });

  test("buckets several series together", () => {
    const out = bucketSeries([1, 2, 3, 4], [[0, 10, 20, 30], [2, 2, 2, 2]], label, 2);
    expect(out.map((b) => b.values)).toEqual([
      [5, 2],
      [25, 2],
    ]);
  });

  test("defaults to CHART_POINTS", () => {
    const times = Array.from({ length: 100 }, (_, i) => i);
    expect(bucketSeries(times, [times], label)).toHaveLength(CHART_POINTS);
  });
});
