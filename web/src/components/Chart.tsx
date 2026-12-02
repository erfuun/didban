import { copy } from "../copy";
import { useEffect, useRef, useState } from "react";
import uPlot from "uplot";
import "uplot/dist/uPlot.min.css";

export interface ChartSeries {
  label: string;
  /** Name of a CSS custom property from styles.css, e.g. `--accent`. */
  color: string;
  /** Dash pattern for a reference line, e.g. `[6, 4]`. */
  dash?: number[];
}

export interface ChartProps {
  /** Pass a stable array (module constant or memo): a new identity rebuilds the chart. */
  series: ChartSeries[];
  /** `[times in epoch seconds, ...one array per series]`. */
  data: uPlot.AlignedData;
  /** Formats a y value for the axis and the hover readout; must be stable like `series`. */
  format: (n: number) => string;
  height: number;
  /** Fixes the top of the y scale (e.g. 100 for percentages); auto when omitted. */
  yMax?: number;
  /** Words the x ticks (epoch seconds); must be stable. uPlot picks the ticks, this picks the wording. */
  xValues?: (ticks: number[]) => string[];
  ariaLabel: string;
}

/** The custom properties use light-dark(), so they must be resolved by the browser. */
function resolveColor(host: HTMLElement, cssVar: string): string {
  const probe = document.createElement("span");
  probe.style.color = `var(${cssVar})`;
  host.append(probe);
  const color = getComputedStyle(probe).color;
  probe.remove();
  return color;
}

/** Changes whenever the light/dark theme changes, so colours are resolved again. */
function useThemeVersion(): number {
  const [v, setV] = useState(0);
  useEffect(() => {
    const bump = () => setV((n) => n + 1);
    const mq = globalThis.matchMedia?.("(prefers-color-scheme: dark)");
    mq?.addEventListener("change", bump);
    const mo = new MutationObserver(bump);
    mo.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => {
      mq?.removeEventListener("change", bump);
      mo.disconnect();
    };
  }, []);
  return v;
}

/**
 * uPlot wrapper: built on mount, fed with setData on updates, resized with its
 * container and destroyed on unmount. uPlot styles its elements through the CSSOM,
 * which the CSP allows; its stylesheet is bundled from the npm package.
 */
export function Chart(props: ChartProps) {
  // Remounting on a theme change is the simplest way to resolve the colours again.
  return <PlotView key={useThemeVersion()} {...props} />;
}

function PlotView({
  series,
  data,
  format,
  height,
  yMax,
  xValues,
  ariaLabel,
}: ChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const latest = useRef(data);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const text = resolveColor(el, "--muted");
    const grid = resolveColor(el, "--border");
    const axis = {
      stroke: text,
      grid: { stroke: grid, width: 1 },
      ticks: { stroke: grid, width: 1 },
    };
    const p = new uPlot(
      {
        width: el.clientWidth || 300,
        height,
        legend: { live: true },
        scales: {
          x: { time: true },
          y: { range: (_u, _min, max) => [0, yMax ?? Math.max(max * 1.1, 1)] },
        },
        axes: [
          xValues
            ? { ...axis, space: 90, values: (_u, vals) => xValues(vals) }
            : axis,
          { ...axis, size: 64, values: (_u, vals) => vals.map(format) },
        ],
        series: [
          {},
          ...series.map((s) => ({
            label: s.label,
            stroke: resolveColor(el, s.color),
            width: 2,
            dash: s.dash,
            points: { show: false },
            value: (_u: uPlot, v: number | null) =>
              v == null ? copy.format.none : format(v),
          })),
        ],
      },
      latest.current,
      el,
    );
    plot.current = p;
    const ro = new ResizeObserver(() => {
      p.setSize({ width: el.clientWidth, height });
    });
    ro.observe(el);
    return () => {
      ro.disconnect();
      p.destroy();
      plot.current = null;
    };
  }, [series, format, height, yMax, xValues]);

  useEffect(() => {
    latest.current = data;
    // The plot was just built from this very array on first commit.
    if (plot.current && plot.current.data !== data) plot.current.setData(data);
  }, [data]);

  return <div ref={box} className="chart" role="img" aria-label={ariaLabel} />;
}
