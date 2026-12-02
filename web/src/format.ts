const UNITS = ["B", "KB", "MB", "GB", "TB"];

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
  return `${Math.round(n)}%`;
}

const STEPS: [string, number][] = [
  ["d", 86400],
  ["h", 3600],
  ["m", 60],
  ["s", 1],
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
  return parts.length === 0 ? "0s" : parts.join(" ");
}

/** Formats how long before `now` the date `d` was, e.g. `5 min ago`. */
export function timeAgo(d: Date, now: Date): string {
  const sec = Math.floor((now.getTime() - d.getTime()) / 1000);
  if (sec < 60) return "just now";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min} min ago`;
  const hours = Math.floor(min / 60);
  if (hours < 24) return `${hours} h ago`;
  const days = Math.floor(hours / 24);
  return days === 1 ? "1 day ago" : `${days} days ago`;
}
