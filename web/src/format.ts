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

/** Formats how long after `now` the date `d` is, e.g. `in 3 h`; a past date is "due now". */
export function timeUntil(d: Date, now: Date): string {
  const sec = Math.floor((d.getTime() - now.getTime()) / 1000);
  if (sec <= 0) return copy.format.due;
  const min = Math.max(1, Math.floor(sec / 60));
  if (min < 60) return copy.format.inMin(min);
  const hours = Math.floor(min / 60);
  if (hours < 48) return copy.format.inHours(hours);
  return copy.format.inDays(Math.floor(hours / 24));
}

/** True for the hub's zero time, which stands for "never", and for anything unparsable. */
export function isNever(iso: string): boolean {
  const t = Date.parse(iso);
  return Number.isNaN(t) || t < 0;
}

/** How long after `now` the RFC 3339 time `iso` is; undefined when it never happens. */
export function until(iso: string, now: number): string | undefined {
  const t = Date.parse(iso);
  if (Number.isNaN(t) || t < 0) return undefined;
  return timeUntil(new Date(t), new Date(now));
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

const CLOCK_SECONDS = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});
const CLOCK_MINUTES = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});
const DAY_MINUTES = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

function parse(iso: string): Date | undefined {
  const t = Date.parse(iso);
  return Number.isNaN(t) ? undefined : new Date(t);
}

/** Formats an RFC 3339 time as a local 24-hour clock time, `10:05:09`. */
export function clock(iso: string): string {
  const d = parse(iso);
  return d ? CLOCK_SECONDS.format(d) : copy.format.none;
}

/** Formats a span as `02:10–03:40`, adding the dates when it crosses midnight. */
export function timeRange(fromIso: string, toIso: string): string {
  const from = parse(fromIso);
  const to = parse(toIso);
  if (!from || !to) return copy.format.none;
  if (from.toDateString() === to.toDateString())
    return `${CLOCK_MINUTES.format(from)}–${CLOCK_MINUTES.format(to)}`;
  return `${DAY_MINUTES.format(from)}–${DAY_MINUTES.format(to)}`;
}

/** An RFC 3339 time as the value of a `datetime-local` input (local, to the minute). */
export function localInputValue(iso: string | undefined): string {
  const d = iso ? parse(iso) : undefined;
  if (!d) return "";
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** The inverse of localInputValue: a `datetime-local` value as an RFC 3339 UTC time. */
export function isoFromLocalInput(value: string): string | undefined {
  const d = value ? parse(value) : undefined;
  return d ? d.toISOString() : undefined;
}

const DAY_SECONDS = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hourCycle: "h23",
});
const DAY = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
});

/** Formats an RFC 3339 time as a local date and time, `27 Nov, 10:05:09`. */
export function dateTime(iso: string): string {
  const d = parse(iso);
  return d ? DAY_SECONDS.format(d) : copy.format.none;
}

/** Chart axis label for short ranges: epoch seconds as `14:00`. */
export function axisClock(epochSec: number): string {
  return CLOCK_MINUTES.format(new Date(epochSec * 1000));
}

/** Chart axis label for long ranges: epoch seconds as `27 Nov`. */
export function axisDay(epochSec: number): string {
  return DAY.format(new Date(epochSec * 1000));
}

/** Epoch seconds as `27 Nov, 14:00`. */
export function axisDayClock(epochSec: number): string {
  return DAY_MINUTES.format(new Date(epochSec * 1000));
}

/** Calendar day of an epoch-second time, in local time. */
function dayKey(epochSec: number): string {
  return new Date(epochSec * 1000).toDateString();
}

/**
 * Wording for the x-axis ticks of a host chart range. Short ranges show the
 * clock; 24 h adds the date to the first tick and to any tick that starts a new
 * day, so a window crossing midnight is unambiguous; 7 d shows the date at midnight and
 * the bare time between; 30 d shows the day.
 */
export function axisValuesFor(
  range: "1h" | "24h" | "7d" | "30d",
): (ticks: number[]) => string[] {
  switch (range) {
    case "1h":
      return (ticks) => ticks.map(axisClock);
    case "24h":
      return (ticks) =>
        ticks.map((t, i) => {
          const prev = ticks[i - 1];
          return prev === undefined || dayKey(prev) !== dayKey(t)
            ? axisDayClock(t)
            : axisClock(t);
        });
    case "7d":
      // Half-day ticks: a date at midnight and the bare time between keep labels short.
      return (ticks) =>
        ticks.map((t) => {
          const d = new Date(t * 1000);
          return d.getHours() === 0 && d.getMinutes() === 0
            ? axisDay(t)
            : axisClock(t);
        });
    case "30d":
      return (ticks) => ticks.map(axisDay);
  }
}

/** The hub sends Go's zero time for a host never seen; `relative` rejects it. */
export function seenText(lastSeen: string, now: number): string {
  const ago = relative(lastSeen, now);
  return ago === undefined
    ? copy.hostCard.neverSeen
    : copy.hostCard.lastSeen(ago);
}

/** The exact local time for a tooltip, or undefined for a never-seen host. */
export function exactTime(iso: string, now: number): string | undefined {
  return relative(iso, now) === undefined
    ? undefined
    : new Date(iso).toLocaleString();
}

/** `16.15 (Ubuntu 16.15-0ubuntu0.24.04.1)` is more than anyone needs to read. */
export function shortVersion(v: string): string {
  return v.split(" ")[0] ?? v;
}

/** Formats a latency in milliseconds: whole ms under a second, then seconds, e.g. `840 ms`, `1.2 s`. */
export function millis(ms: number): string {
  const v = Math.max(0, ms);
  if (v < 1000) return `${Math.round(v)} ${copy.format.ms}`;
  const sec = v / 1000;
  return `${sec.toFixed(sec < 10 ? 1 : 0)} ${copy.format.seconds}`;
}

/**
 * Formats an availability figure from 0 to 100. It is cut, not rounded: 99.996%
 * reads 99.99%, because only a run without a single failure may read 100%.
 */
export function availability(pct: number): string {
  if (pct >= 100) return `100${copy.format.percent}`;
  const cut = Math.floor(Math.max(0, pct) * 100) / 100;
  return `${cut.toFixed(2).replace(/\.?0+$/, "")}${copy.format.percent}`;
}
