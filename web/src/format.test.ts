import { expect, test } from "bun:test";
import { copy } from "./copy";
import { bytes, decimal, duration, percent, timeAgo } from "./format";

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
