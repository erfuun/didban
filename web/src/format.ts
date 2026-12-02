import { copy } from "./copy";

const UNITS = copy.format.byteUnits;

/** Formats a byte count with binary units, e.g. `1.5 GB`. */
export function bytes(n: number): string {
  let v = Math.max(0, n);
  let i = 0;
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const text =
    i === 0
      ? String(Math.round(v))
      : v.toFixed(v < 10 ? 1 : 0).replace(/\.0$/, "");
  return `${text} ${UNITS[i]}`;
}

/** Formats a 0-100 figure as a whole percent, e.g. `42%`. */
export function percent(n: number): string {
  return `${Math.round(n)}${copy.format.percent}`;
}

const STEPS: [string, number][] = [
  [copy.format.days, 86400],
  [copy.format.hours, 3600],
  [copy.format.minutes, 60],
  [copy.format.seconds, 1],
];

/** Formats seconds using at most the two largest non-zero units, e.g. `3d 4h`. */
export function duration(sec: number): string {
  let rest = Math.floor(Math.max(0, sec));
  const parts: string[] = [];
  for (const [unit, size] of STEPS) {
    const n = Math.floor(rest / size);
    rest -= n * size;
    if (n > 0) parts.push(`${n}${unit}`);
    if (parts.length === 2) break;
  }
  return parts.length === 0 ? `0${copy.format.seconds}` : parts.join(" ");
}

/** Formats how long before `now` the date `d` was, e.g. `5 min ago`. */
export function timeAgo(d: Date, now: Date): string {
  const sec = Math.floor((now.getTime() - d.getTime()) / 1000);
  if (sec < 60) return copy.format.justNow;
  const min = Math.floor(sec / 60);
  if (min < 60) return copy.format.minAgo(min);
  const hours = Math.floor(min / 60);
  if (hours < 24) return copy.format.hoursAgo(hours);
  const days = Math.floor(hours / 24);
  return copy.format.daysAgo(days);
}

/** Formats a plain figure with a fixed number of decimals, e.g. a load average `1.25`. */
export function decimal(n: number, digits = 2): string {
  return n.toFixed(digits);
}

const COUNT = new Intl.NumberFormat("en-US", { maximumFractionDigits: 0 });

/** Formats a whole count with thousands separators, e.g. `1,234`. */
export function count(n: number): string {
  return COUNT.format(n);
}

/**
 * How long before `now` the RFC 3339 time `iso` was, or undefined when it cannot
 * be parsed or is the hub's zero time for "never" (a date before the Unix epoch).
 */
export function relative(iso: string, now: number): string | undefined {
  const t = Date.parse(iso);
  if (Number.isNaN(t) || t < 0) return undefined;
  return timeAgo(new Date(t), new Date(now));
}
