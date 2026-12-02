const W = 100;
const H = 24;

/** Inline SVG line; attributes only, because the CSP forbids style attributes. */
export function Sparkline({
  values: raw,
  label,
  max,
}: {
  values: number[];
  label: string;
  /** Top of the scale; defaults to the largest value so flat data does not fill the box. */
  max?: number;
}) {
  // One sample has no slope; draw it as a flat line.
  const values = raw.length === 1 ? [raw[0] ?? 0, raw[0] ?? 0] : raw;
  const top = Math.max(max ?? Math.max(0, ...values), 1e-9);
  const step = values.length > 1 ? W / (values.length - 1) : 0;
  const points = values
    .map((v, i) => {
      const y = H - (Math.min(Math.max(v, 0), top) / top) * (H - 2) - 1;
      return `${(i * step).toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
  return (
    <svg
      className="spark"
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      role="img"
      aria-label={label}
    >
      {values.length > 1 && (
        <polyline
          points={points}
          fill="none"
          stroke="currentColor"
          strokeWidth="1.5"
          vectorEffect="non-scaling-stroke"
        />
      )}
    </svg>
  );
}
