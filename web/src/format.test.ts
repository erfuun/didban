import { expect, test } from "bun:test";
import { copy } from "./copy";
import {
  axisValuesFor,
  bytes,
  clock,
  count,
  decimal,
  duration,
  percent,
  relative,
  timeAgo,
  timeRange,
} from "./format";

test("bytes formats binary units", () => {
  expect(bytes(1536 * 1024 * 1024)).toBe("1.5 GB");
  expect(bytes(0)).toBe("0 B");
  expect(bytes(512)).toBe("512 B");
  expect(bytes(1024 * 1024)).toBe("1 MB");
  expect(bytes(12 * 1024 ** 3)).toBe("12 GB");
});

test("percent rounds to a whole number", () => {
  expect(percent(42.4)).toBe("42%");
  expect(percent(0)).toBe("0%");
  expect(percent(99.6)).toBe("100%");
});

test("duration picks two largest units", () => {
  expect(duration(3 * 86400 + 4 * 3600 + 59)).toBe("3d 4h");
  expect(duration(5 * 60)).toBe("5m");
  expect(duration(90)).toBe("1m 30s");
  expect(duration(3600)).toBe("1h");
  expect(duration(0)).toBe("0s");
  expect(duration(-5)).toBe("0s");
});

const now = Date.UTC(2026, 10, 30, 12, 0, 0);
const ago = (ms: number) => timeAgo(new Date(now - ms), new Date(now));

test("timeAgo", () => {
  expect(ago(5 * 60_000)).toBe("5 min ago");
  expect(ago(10_000)).toBe(copy.format.justNow);
  expect(ago(-10_000)).toBe("just now");
  expect(ago(3 * 3_600_000)).toBe("3 h ago");
  expect(ago(86_400_000)).toBe("1 day ago");
  expect(ago(2 * 86_400_000)).toBe("2 days ago");
});

test("decimal", () => {
  expect(decimal(1.254)).toBe("1.25");
  expect(decimal(2, 1)).toBe("2.0");
});

test("count groups thousands and rounds", () => {
  expect(count(1234567)).toBe("1,234,567");
  expect(count(0)).toBe("0");
  expect(count(2.6)).toBe("3");
});

test("percent uses the unit from copy", () => {
  expect(percent(41.6)).toBe(`42${copy.format.percent}`);
});

test("relative is undefined for unparseable and zero times", () => {
  const at = Date.parse("2026-11-30T12:10:00Z");
  expect(relative("2026-11-30T12:05:00Z", at)).toBe(copy.format.minAgo(5));
  expect(relative("not a date", at)).toBeUndefined();
  expect(relative("", at)).toBeUndefined();
  expect(relative("0001-01-01T00:00:00Z", now)).toBeUndefined();
});

test("clock shows a 24-hour time and falls back for bad input", () => {
  expect(clock("2026-11-27T10:05:09Z")).toMatch(/^\d\d:\d\d:\d\d$/);
  expect(clock("nope")).toBe(copy.format.none);
});

test("timeRange spans two times on one day or two days", () => {
  expect(timeRange("2026-11-27T10:00:00Z", "2026-11-27T10:30:00Z")).toMatch(
    /^\d\d:\d\d–\d\d:\d\d$/,
  );
  expect(timeRange("2026-11-20T10:00:00Z", "2026-11-27T10:30:00Z")).toContain(
    "–",
  );
  expect(timeRange("nope", "2026-11-27T10:30:00Z")).toBe(copy.format.none);
});

test("axisValuesFor words ticks to suit the range", () => {
  const at = (d: number, h: number) =>
    new Date(2026, 11, d, h, 0).getTime() / 1000;
  expect(axisValuesFor("1h")([at(2, 14)])).toEqual(["14:00"]);
  // 24 h: the first tick and the one that starts a new day carry the date.
  expect(
    axisValuesFor("24h")([at(1, 20), at(1, 23), at(2, 2), at(2, 5)]),
  ).toEqual(["1 Dec, 20:00", "23:00", "2 Dec, 02:00", "05:00"]);
  expect(axisValuesFor("7d")([at(2, 0), at(2, 12)])).toEqual([
    "2 Dec, 00:00",
    "2 Dec, 12:00",
  ]);
  expect(axisValuesFor("30d")([at(2, 0), at(3, 0)])).toEqual([
    "2 Dec",
    "3 Dec",
  ]);
});

test("axisValuesFor words ticks to suit the range", () => {
  const at = (d: number, h: number) =>
    new Date(2026, 11, d, h, 0).getTime() / 1000;
  expect(axisValuesFor("1h")([at(2, 14)])).toEqual(["14:00"]);
  // 24 h: the first tick and any tick that starts a new day carry the date.
  const day = axisValuesFor("24h")([at(1, 20), at(1, 23), at(2, 2), at(2, 5)]);
  expect(day[0]).toContain("Dec");
  expect(day[1]).toBe("23:00");
  expect(day[2]).toContain("Dec");
  expect(day[3]).toBe("05:00");
  expect(axisValuesFor("7d")([at(2, 0), at(2, 12)])).toEqual([
    expect.stringContaining("00:00"),
    expect.stringContaining("12:00"),
  ]);
  expect(axisValuesFor("7d")([at(2, 12)])[0]).toContain("Dec");
  expect(axisValuesFor("30d")([at(2, 0), at(3, 0)])).toEqual([
    "2 Dec",
    "3 Dec",
  ]);
});
