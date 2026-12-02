import { AreaChart, LineChart } from "@sakaniui/react";
import { useMemo } from "react";
import { bucketSeries, labelFor } from "../chartData";
import type { HostRange } from "../routeSearch";

const HEIGHT = 220;

/** One metric over time, drawn with SakaniUI's area chart. `times` are epoch seconds. */
export function AreaMetric({
  times,
  values,
  range,
  name,
  ariaLabel,
}: {
  times: number[];
  values: number[];
  range: HostRange;
  /** Names the series in the hover tooltip. */
  name: string;
  ariaLabel: string;
}) {
  const data = useMemo(
    () =>
      bucketSeries(times, [values], labelFor(range)).map((b) => ({
        label: b.label,
        value: Math.round((b.values[0] ?? 0) * 10) / 10,
      })),
    [times, values, range],
  );
  return (
    <div role="img" aria-label={ariaLabel}>
      <AreaChart
        data={data}
        seriesLabels={[name]}
        height={HEIGHT}
        appearance="rich"
      />
    </div>
  );
}

/** Several metrics on one time axis, drawn with SakaniUI's line chart. */
export function LineMetric({
  times,
  series,
  range,
  ariaLabel,
}: {
  times: number[];
  /** Series name to its values, parallel to `times`. */
  series: Record<string, number[]>;
  range: HostRange;
  ariaLabel: string;
}) {
  const names = useMemo(() => Object.keys(series), [series]);
  const data = useMemo(
    () =>
      bucketSeries(times, Object.values(series), labelFor(range)).map((b) => {
        const row: Record<string, string | number> = { label: b.label };
        names.forEach((n, i) => {
          row[n] = Math.round((b.values[i] ?? 0) * 100) / 100;
        });
        return row;
      }),
    [times, series, names, range],
  );
  return (
    <div role="img" aria-label={ariaLabel}>
      <LineChart
        data={data}
        series={names}
        height={HEIGHT}
        showLegend
        appearance="rich"
      />
    </div>
  );
}
